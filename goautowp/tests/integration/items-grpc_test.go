package integration

import (
	"database/sql"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/autowp/goautowp/api/pb"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/pictures"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/testutil"
	"github.com/autowp/goautowp/internal/topspecscache"
	pictureshttp "github.com/autowp/goautowp/internal/transport/http/pictures"
	"github.com/autowp/goautowp/internal/util"
	"github.com/doug-martin/goqu/v9"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/type/latlng"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

const tokenWithInvalidSignature = "eyJhbGciOiJIUzUxMiIsInR5cCI6IkpXVCJ9." +
	"eyJhdWQiOiJkZWZhdWx0Iiwic3ViIjoiMSJ9." +
	"yuzUurjlDfEKchYseIrHQ1D5_RWnSuMxM-iK9FDNlQBBw8kCz3H-94xHvyd9pAA6Ry2-YkGi1v6Y3AHIpkDpcQ"

func TestModerationSummaryAndObjectionValidation(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	autowpClient := pb.NewAutowpClient(conn)
	_, err := autowpClient.GetModerationSummary(ctx, &pb.GetModerationSummaryRequest{})
	require.Equal(t, codes.PermissionDenied, status.Code(err))
	token, err := cnt.Keycloak().
		Login(ctx, keycloakClientID, "", cnt.Config().Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)

	apiCtx := metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken)
	_, err = autowpClient.GetModerationSummary(apiCtx, &pb.GetModerationSummaryRequest{})
	require.NoError(t, err)
	_, err = autowpClient.CreateGdprObjection(
		apiCtx,
		&pb.CreateGdprObjectionRequest{
			Names:        []string{"test"},
			Reference:    "test",
			ContactEmail: strings.Repeat("я", 256),
		},
	)
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = autowpClient.GetGdprObjectionAffectedPictures(
		apiCtx,
		&pb.GetGdprObjectionAffectedPicturesRequest{Id: math.MaxInt64},
	)
	require.Equal(t, codes.NotFound, status.Code(err))
	_, err = autowpClient.GetGdprObjectionCleanupCandidates(
		apiCtx,
		&pb.GetGdprObjectionCleanupCandidatesRequest{ObjectionId: -1},
	)
	require.Equal(t, codes.InvalidArgument, status.Code(err))

	_, err = autowpClient.GetGdprObjections(apiCtx, &pb.GetGdprObjectionsRequest{Page: 1})
	require.NoError(t, err)
}

// TestSuppressAuthor exercises the GDPR erasure/objection flow end to end: unlink the author from
// every picture, record the suppression case, and delete the person item itself (so it can't be
// found in person-search and relinked by a moderator who doesn't know about the case).
func TestSuppressAuthor(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	cfg := cnt.Config()
	kc := cnt.Keycloak()

	adminToken, err := kc.Login(ctx, keycloakClientID, "", cfg.Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)

	random := newFixtureRand()

	personName := fmt.Sprintf("Suppress Author %d", random.Int())
	personID := createItem(t, &pb.Item{
		Name:       personName,
		ItemTypeId: pb.ItemType_ITEM_TYPE_PERSON,
	})
	vehicleID := createItem(t, &pb.Item{
		Name:       fmt.Sprintf("vehicle-%d", random.Int()),
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	pictureID := createPicture(
		t, "../testdata/images/test.jpg", pictureshttp.PicturePostForm{ItemID: vehicleID}, adminToken.AccessToken,
	)

	apiCtx := metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken.AccessToken)

	picturesClient := pb.NewPicturesClient(conn)
	_, err = picturesClient.CreatePictureItem(apiCtx, &pb.CreatePictureItemRequest{
		PictureId: pictureID,
		ItemId:    personID,
		Type:      pb.PictureItemType_PICTURE_ITEM_AUTHOR,
	})
	require.NoError(t, err)

	itemsClient := pb.NewItemsClient(conn)

	reference := fmt.Sprintf("TEST-%d", random.Int())

	_, err = itemsClient.SuppressAuthor(
		apiCtx,
		&pb.SuppressAuthorRequest{ItemId: personID, Reference: reference, ContactEmail: strings.Repeat("я", 256)},
	)
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	res, err := itemsClient.SuppressAuthor(apiCtx, &pb.SuppressAuthorRequest{
		ItemId:       personID,
		Reference:    reference,
		ContactEmail: "requester@example.com",
		Note:         "test note",
	})
	require.NoError(t, err)
	require.Equal(t, int64(1), res.GetUnlinkedPicturesCount())
	require.NotZero(t, res.GetGdprObjectionId())

	db, err := cnt.GoquDB(ctx)
	require.NoError(t, err)

	// The AUTHOR link is gone.
	pictureItemExists, err := db.Select(goqu.V(true)).
		From(schema.PictureItemTable).
		Where(
			schema.PictureItemTablePictureIDCol.Eq(pictureID),
			schema.PictureItemTableItemIDCol.Eq(personID),
			schema.PictureItemTableTypeCol.Eq(schema.PictureItemTypeAuthor),
		).
		ScanValContext(ctx, new(bool))
	require.NoError(t, err)
	require.False(t, pictureItemExists)

	// The picture is flagged as author-suppressed, pointing at the case just created.
	var authorSuppressionID sql.NullInt32

	found, err := db.Select(schema.PictureTableAuthorSuppressionIDCol).
		From(schema.PictureTable).
		Where(schema.PictureTableIDCol.Eq(pictureID)).
		ScanValContext(ctx, &authorSuppressionID)
	require.NoError(t, err)
	require.True(t, found)
	require.True(t, authorSuppressionID.Valid)
	require.Equal(t, res.GetGdprObjectionId(), int64(authorSuppressionID.Int32))

	// The case itself, and the person's name, were recorded.
	var gotReference string

	found, err = db.Select(schema.GdprObjectionTableReferenceCol).
		From(schema.GdprObjectionTable).
		Where(schema.GdprObjectionTableIDCol.Eq(res.GetGdprObjectionId())).
		ScanValContext(ctx, &gotReference)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, reference, gotReference)

	nameExists, err := db.Select(goqu.V(true)).
		From(schema.GdprObjectionNameTable).
		Where(
			schema.GdprObjectionNameTableObjectionIDCol.Eq(res.GetGdprObjectionId()),
			schema.GdprObjectionNameTableNameCol.Eq(personName),
		).
		ScanValContext(ctx, new(bool))
	require.NoError(t, err)
	require.True(t, nameExists)

	// The person item itself is gone - it must not be findable/relinkable afterwards.
	itemExists, err := db.Select(goqu.V(true)).
		From(schema.ItemTable).
		Where(schema.ItemTableIDCol.Eq(personID)).
		ScanValContext(ctx, new(bool))
	require.NoError(t, err)
	require.False(t, itemExists)

	// The affected-pictures lookup used to answer GDPR Art. 15 access requests returns the
	// picture's identity, not just its id - the public route is /picture/:identity, and an
	// id-based link there 404s.
	pic, err := picturesClient.GetPicture(apiCtx, &pb.PicturesRequest{Options: &pb.PictureListOptions{Id: pictureID}})
	require.NoError(t, err)
	require.NotEmpty(t, pic.GetIdentity())

	// The public picture page shows "Author information withheld ..." instead of no credit at
	// all when author_suppression_id is set - Picture.author_withheld must reflect that.
	require.True(t, pic.GetAuthorWithheld())

	autowpClient := pb.NewAutowpClient(conn)
	affected, err := autowpClient.GetGdprObjectionAffectedPictures(
		apiCtx, &pb.GetGdprObjectionAffectedPicturesRequest{Id: res.GetGdprObjectionId()},
	)
	require.NoError(t, err)
	require.Equal(t, []int64{pictureID}, affected.GetPictureIds())
	require.Empty(t, affected.GetPictureIdentities())

	_, err = db.Update(schema.PictureTable).
		Set(goqu.Record{schema.PictureTableStatusColName: schema.PictureStatusAccepted}).
		Where(schema.PictureTableIDCol.Eq(pictureID)).
		Executor().
		ExecContext(ctx)
	require.NoError(t, err)
	affected, err = autowpClient.GetGdprObjectionAffectedPictures(
		apiCtx,
		&pb.GetGdprObjectionAffectedPicturesRequest{Id: res.GetGdprObjectionId()},
	)
	require.NoError(t, err)
	require.Equal(t, []string{pic.GetIdentity()}, affected.GetPictureIdentities())

	// A moderator can manually attach a picture the SuppressAuthor-time site-wide search missed
	// (e.g. spotted by hand in the inbox with the name in its copyrights text) to the same case.
	extraPictureID := createPicture(
		t, "../testdata/images/test.jpg", pictureshttp.PicturePostForm{ItemID: vehicleID}, adminToken.AccessToken,
	)

	_, err = autowpClient.AddGdprObjectionCleanupCandidate(apiCtx, &pb.AddGdprObjectionCleanupCandidateRequest{
		ObjectionId: res.GetGdprObjectionId(),
		PictureId:   extraPictureID,
	})
	require.NoError(t, err)

	candidates, err := autowpClient.GetGdprObjectionCleanupCandidates(
		apiCtx, &pb.GetGdprObjectionCleanupCandidatesRequest{ObjectionId: res.GetGdprObjectionId()},
	)
	require.NoError(t, err)

	found = false

	for _, candidate := range candidates.GetItems() {
		if candidate.GetEntityId() == extraPictureID &&
			candidate.GetEntityType() ==
				pb.GdprObjectionCleanupCandidateEntityType_GDPR_OBJECTION_CLEANUP_CANDIDATE_ENTITY_TYPE_COPYRIGHTS_TEXT_PICTURE {
			found = true

			break
		}
	}

	require.True(t, found, "manually attached picture should appear as a cleanup candidate")

	// Re-adding the same picture is a no-op, not a duplicate row.
	_, err = autowpClient.AddGdprObjectionCleanupCandidate(apiCtx, &pb.AddGdprObjectionCleanupCandidateRequest{
		ObjectionId: res.GetGdprObjectionId(),
		PictureId:   extraPictureID,
	})
	require.NoError(t, err)

	candidates, err = autowpClient.GetGdprObjectionCleanupCandidates(
		apiCtx, &pb.GetGdprObjectionCleanupCandidatesRequest{ObjectionId: res.GetGdprObjectionId()},
	)
	require.NoError(t, err)

	matches := 0

	for _, candidate := range candidates.GetItems() {
		if candidate.GetEntityId() == extraPictureID {
			matches++
		}
	}

	require.Equal(t, 1, matches)

	// A nonexistent picture is rejected.
	_, err = autowpClient.AddGdprObjectionCleanupCandidate(apiCtx, &pb.AddGdprObjectionCleanupCandidateRequest{
		ObjectionId: res.GetGdprObjectionId(),
		PictureId:   0,
	})
	require.Error(t, err)
}

func TestDatelessItemBatch(t *testing.T) {
	t.Parallel()

	random := newFixtureRand()
	vehicle := createItem(
		t,
		&pb.Item{Name: fmt.Sprintf("dateless-%d", random.Int()), ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE},
	)
	brand := createItem(t, &pb.Item{
		Name: fmt.Sprintf("brand-%d", random.Int()), Catname: fmt.Sprintf("brand-%d", random.Int()),
		ItemTypeId: pb.ItemType_ITEM_TYPE_BRAND, IsGroup: true,
	})

	client := pb.NewItemsClient(conn)
	request := &pb.ItemsRequest{
		Options:       &pb.ItemListOptions{Ids: []int64{vehicle, brand, vehicle}},
		Fields:        &pb.ItemFields{NameHtml: true},
		Language:      schema.EnglishLanguageCode,
		SkipPaginator: true,
		Limit:         3,
	}
	result, err := client.List(t.Context(), request)
	require.NoError(t, err)
	require.Nil(t, result.GetPaginator())
	require.Len(t, result.GetItems(), 2)
	require.ElementsMatch(
		t,
		[]int64{vehicle, brand},
		[]int64{result.GetItems()[0].GetId(), result.GetItems()[1].GetId()},
	)

	request.Options.Dateless = true
	request.Options.TypeId = pb.ItemType_ITEM_TYPE_VEHICLE
	result, err = client.List(t.Context(), request)
	require.NoError(t, err)
	require.Len(t, result.GetItems(), 1)
	require.Equal(t, vehicle, result.GetItems()[0].GetId())
}

func checkTopListJSON(t *testing.T, path string, want, got proto.Message) {
	t.Helper()

	ctx := t.Context()
	router, err := cnt.PublicRouter(ctx)
	require.NoError(t, err)

	res := httptest.NewRecorder()
	router.ServeHTTP(res, httptest.NewRequestWithContext(ctx, http.MethodGet, path+"?language=ru", nil))
	require.Equal(t, http.StatusOK, res.Code)
	require.NoError(t, protojson.Unmarshal(res.Body.Bytes(), got))
	require.True(t, proto.Equal(want, got))
}

func TestTopCategoriesList(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	client := pb.NewItemsClient(conn)

	idx, cacheErr := cnt.Index(ctx)
	require.NoError(t, cacheErr)
	require.NoError(t, idx.GenerateCategoriesCache(ctx, schema.RussianLanguageCode))

	r, err := client.GetTopCategoriesList(ctx, &pb.GetTopCategoriesListRequest{
		Language: schema.RussianLanguageCode,
	})
	require.NoError(t, err)
	checkTopListJSON(t, "/api/v3/categories/top", r, &pb.TopCategoriesList{})
}

func TestGetTwinsBrandsList(t *testing.T) {
	t.Parallel()

	cfg := cnt.Config()
	ctx := t.Context()
	random := newFixtureRand()

	brand1 := createItem(t, &pb.Item{
		Name:       fmt.Sprintf("brand1-%d", random.Int()),
		IsGroup:    true,
		ItemTypeId: pb.ItemType_ITEM_TYPE_BRAND,
		Catname:    fmt.Sprintf("brand1-%d", random.Int()),
	})

	brand2 := createItem(t, &pb.Item{
		Name:       fmt.Sprintf("brand2-%d", random.Int()),
		IsGroup:    true,
		ItemTypeId: pb.ItemType_ITEM_TYPE_BRAND,
		Catname:    fmt.Sprintf("brand2-%d", random.Int()),
	})

	vehicle1 := createItem(t, &pb.Item{
		Name:       fmt.Sprintf("vehicle1-%d", random.Int()),
		IsGroup:    false,
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	vehicle2 := createItem(t, &pb.Item{
		Name:       fmt.Sprintf("vehicle2-%d", random.Int()),
		IsGroup:    false,
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	twins := createItem(t, &pb.Item{
		Name:       fmt.Sprintf("twins-%d", random.Int()),
		IsGroup:    true,
		ItemTypeId: pb.ItemType_ITEM_TYPE_TWINS,
	})

	client := pb.NewItemsClient(conn)

	kc := cnt.Keycloak()

	// admin
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	_, err = client.CreateItemParent(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.ItemParent{
			ItemId: vehicle1, ParentId: brand1, Catname: "vehicle1",
		},
	)
	require.NoError(t, err)

	_, err = client.CreateItemParent(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.ItemParent{
			ItemId: vehicle2, ParentId: brand2, Catname: "vehicle2",
		},
	)
	require.NoError(t, err)

	_, err = client.CreateItemParent(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.ItemParent{
			ItemId: vehicle1, ParentId: twins, Catname: "vehicle1",
		},
	)
	require.NoError(t, err)

	_, err = client.CreateItemParent(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.ItemParent{
			ItemId: vehicle2, ParentId: twins, Catname: "vehicle2",
		},
	)
	require.NoError(t, err)

	idx, cacheErr := cnt.Index(ctx)
	require.NoError(t, cacheErr)
	require.NoError(t, idx.GenerateTwinsCache(ctx, schema.RussianLanguageCode))

	res, err := client.GetTopTwinsBrandsList(ctx, &pb.GetTopTwinsBrandsListRequest{
		Language: schema.RussianLanguageCode,
	})
	require.NoError(t, err)
	require.NotEmpty(t, res)

	r6, err := client.GetTwinsBrandsList(ctx, &pb.GetTwinsBrandsListRequest{
		Language: schema.RussianLanguageCode,
	})
	require.NoError(t, err)
	require.NotEmpty(t, r6)
	require.NotEmpty(t, r6.GetItems())

	router, err := cnt.PublicRouter(ctx)
	require.NoError(t, err)

	getJSON := func(path string, target proto.Message) {
		t.Helper()

		recorder := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(ctx, http.MethodGet, path+"?language=ru", nil)
		router.ServeHTTP(recorder, req)
		require.Equal(t, http.StatusOK, recorder.Code)
		require.NoError(t, protojson.Unmarshal(recorder.Body.Bytes(), target))
	}

	var top pb.TopTwinsBrandsList
	getJSON("/api/v3/twins/brands/top", &top)
	require.True(t, proto.Equal(res, &top))

	var all pb.TwinsBrandsList
	getJSON("/api/v3/twins/brands", &all)

	// Other tests can add brands concurrently. Compare the two fixture brands in response order.
	fixtureBrands := func(list *pb.TwinsBrandsList) *pb.TwinsBrandsList {
		result := new(pb.TwinsBrandsList)

		for _, brand := range list.GetItems() {
			if brand.GetId() == brand1 || brand.GetId() == brand2 {
				result.Items = append(result.Items, brand)
			}
		}

		return result
	}
	got := fixtureBrands(&all)
	require.Len(t, got.GetItems(), 2)
	require.True(t, proto.Equal(fixtureBrands(r6), got))
}

func TestTopBrandsList(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	client := pb.NewItemsClient(conn)

	idx, cacheErr := cnt.Index(ctx)
	require.NoError(t, cacheErr)
	require.NoError(t, idx.GenerateTopBrandsCache(ctx, schema.RussianLanguageCode))

	res, err := client.GetTopBrandsList(ctx, &pb.GetTopBrandsListRequest{
		Language: schema.RussianLanguageCode,
	})
	require.NoError(t, err)
	require.NotEmpty(t, res)
}

func TestTopPersonsAuthorList(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	client := pb.NewItemsClient(conn)

	idx, cacheErr := cnt.Index(ctx)
	require.NoError(t, cacheErr)
	require.NoError(t, idx.GeneratePersonsCache(ctx, schema.PictureItemTypeAuthor, schema.RussianLanguageCode))

	r, err := client.GetTopPersonsList(ctx, &pb.GetTopPersonsListRequest{
		Language:        schema.RussianLanguageCode,
		PictureItemType: pb.PictureItemType_PICTURE_ITEM_AUTHOR,
	})
	require.NoError(t, err)
	require.NotEmpty(t, r)
}

func TestTopPersonsContentList(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	client := pb.NewItemsClient(conn)

	idx, cacheErr := cnt.Index(ctx)
	require.NoError(t, cacheErr)
	require.NoError(t, idx.GeneratePersonsCache(ctx, schema.PictureItemTypeContent, schema.RussianLanguageCode))

	r, err := client.GetTopPersonsList(ctx, &pb.GetTopPersonsListRequest{
		Language:        schema.RussianLanguageCode,
		PictureItemType: pb.PictureItemType_PICTURE_ITEM_CONTENT,
	})
	require.NoError(t, err)
	require.NotEmpty(t, r)
}

func TestTopFactoriesList(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	client := pb.NewItemsClient(conn)

	idx, cacheErr := cnt.Index(ctx)
	require.NoError(t, cacheErr)
	require.NoError(t, idx.GenerateFactoriesCache(ctx, schema.RussianLanguageCode))

	r, err := client.GetTopFactoriesList(ctx, &pb.GetTopFactoriesListRequest{
		Language: schema.RussianLanguageCode,
	})
	require.NoError(t, err)
	require.NotEmpty(t, r)
	checkTopListJSON(t, "/api/v3/factories/top", r, &pb.TopFactoriesList{})
}

func TestContentLanguages(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	client := pb.NewItemsClient(conn)

	r, err := client.GetContentLanguages(ctx, &emptypb.Empty{})
	require.NoError(t, err)
	require.NotEmpty(t, r)
	require.Greater(t, len(r.GetLanguages()), 1)
}

func TestItemLinks(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	cfg := cnt.Config()

	kc := cnt.Keycloak()

	// admin
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	client := pb.NewItemsClient(conn)

	r1, err := client.CreateItemLink(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.ItemLink{
			Name:   "Link 1 ",
			Url:    " https://example.org",
			Type:   " club",
			ItemId: 1,
		},
	)
	require.NoError(t, err)
	require.NotEmpty(t, r1.GetId())

	r2, err := client.GetItemLink(ctx, &pb.ItemLinksRequest{
		Options: &pb.ItemLinkListOptions{
			Id: r1.GetId(),
		},
	})
	require.NoError(t, err)
	require.NotEmpty(t, r1.GetId())

	require.Equal(t, r1.GetId(), r2.GetId())
	require.Equal(t, "Link 1", r2.GetName())
	require.Equal(t, "https://example.org", r2.GetUrl())
	require.Equal(t, "club", r2.GetType())
	require.Equal(t, int64(1), r2.GetItemId())

	_, err = client.UpdateItemLink(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.ItemLink{
			Id:     r1.GetId(),
			Name:   "Link 2",
			Url:    "https://example2.org",
			Type:   "default",
			ItemId: 2,
		},
	)
	require.NoError(t, err)

	r3, err := client.GetItemLink(ctx, &pb.ItemLinksRequest{
		Options: &pb.ItemLinkListOptions{
			Id: r1.GetId(),
		},
	})
	require.NoError(t, err)
	require.NotEmpty(t, r1.GetId())

	require.Equal(t, r1.GetId(), r3.GetId())
	require.Equal(t, "Link 2", r3.GetName())
	require.Equal(t, "https://example2.org", r3.GetUrl())
	require.Equal(t, "default", r3.GetType())
	require.Equal(t, int64(2), r3.GetItemId())

	r4, err := client.GetItemLinks(ctx, &pb.ItemLinksRequest{
		Options: &pb.ItemLinkListOptions{
			ItemId: r3.GetItemId(),
		},
	})
	require.NoError(t, err)
	require.NotEmpty(t, r4.GetItems())
}

func TestItemVehicleTypes(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	cfg := cnt.Config()

	kc := cnt.Keycloak()

	// admin
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	client := pb.NewItemsClient(conn)

	_, err = client.CreateItemVehicleType(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.ItemVehicleType{
			ItemId:        1,
			VehicleTypeId: 1,
		},
	)
	require.NoError(t, err)

	r2, err := client.GetItemVehicleType(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.ItemVehicleTypeRequest{
			ItemId:        1,
			VehicleTypeId: 1,
		},
	)
	require.NoError(t, err)
	require.Equal(t, int64(1), r2.GetItemId())
	require.Equal(t, int64(1), r2.GetVehicleTypeId())

	_, err = client.CreateItemVehicleType(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.ItemVehicleType{
			ItemId:        1,
			VehicleTypeId: 2,
		},
	)
	require.NoError(t, err)

	r4, err := client.GetItemVehicleTypes(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.GetItemVehicleTypesRequest{
			ItemId: 1,
		},
	)
	require.NoError(t, err)
	require.Len(t, r4.GetItems(), 2)

	_, err = client.DeleteItemVehicleType(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.ItemVehicleTypeRequest{
			ItemId:        1,
			VehicleTypeId: 1,
		},
	)
	require.NoError(t, err)

	r6, err := client.GetItemVehicleType(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.ItemVehicleTypeRequest{
			ItemId:        1,
			VehicleTypeId: 2,
		},
	)
	require.NoError(t, err)
	require.Equal(t, int64(1), r6.GetItemId())
	require.Equal(t, int64(2), r6.GetVehicleTypeId())

	_, err = client.GetItemVehicleType(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.ItemVehicleTypeRequest{
			ItemId:        1,
			VehicleTypeId: 1,
		},
	)
	require.ErrorContains(t, err, "NotFound")

	r8, err := client.GetItemVehicleTypes(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.GetItemVehicleTypesRequest{
			ItemId: 1,
		},
	)
	require.NoError(t, err)
	require.Len(t, r8.GetItems(), 1)
}

func TestItemParentLanguages(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	cfg := cnt.Config()

	kc := cnt.Keycloak()

	// admin
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	client := pb.NewItemsClient(conn)

	_, err = client.GetItemParentLanguages(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.GetItemParentLanguagesRequest{
			ItemId:   1,
			ParentId: 1,
		},
	)
	require.NoError(t, err)
}

func TestItemLanguages(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	cfg := cnt.Config()

	kc := cnt.Keycloak()

	// admin
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	client := pb.NewItemsClient(conn)

	_, err = client.GetItemLanguages(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.GetItemLanguagesRequest{
			ItemId: 1,
		},
	)
	require.NoError(t, err)
}

func TestCatalogueMenuList(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	random := newFixtureRand()

	createItem(t, &pb.Item{
		Name:            fmt.Sprintf("category-%d", random.Int()),
		IsGroup:         false,
		ItemTypeId:      pb.ItemType_ITEM_TYPE_CATEGORY,
		Catname:         fmt.Sprintf("category-%d", random.Int()),
		Body:            "",
		ProducedExactly: false,
	})

	client := pb.NewItemsClient(conn)

	res, err := client.List(ctx, &pb.ItemsRequest{
		Language: schema.RussianLanguageCode,
		Fields: &pb.ItemFields{
			NameText:         true,
			DescendantsCount: true,
		},
		Limit: 20,
		Options: &pb.ItemListOptions{
			NoParent: true,
			TypeId:   pb.ItemType_ITEM_TYPE_CATEGORY,
		},
	})
	require.NoError(t, err)
	require.NotEmpty(t, res)
	require.NotEmpty(t, res.GetItems())
}

func TestStats(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	client := pb.NewItemsClient(conn)

	cfg := cnt.Config()

	goquDB, err := cnt.GoquDB(ctx)
	require.NoError(t, err)

	_, adminToken := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		adminUsername,
		adminPassword,
	)

	r, err := client.GetStats(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&emptypb.Empty{},
	)
	require.NoError(t, err)
	require.NotEmpty(t, r.GetValues())
}

func TestSetItemParentLanguage(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	client := pb.NewItemsClient(conn)
	cfg := cnt.Config()

	goquDB, err := cnt.GoquDB(ctx)
	require.NoError(t, err)

	cases := []struct {
		ParentName           string
		ParentBeginYear      int32
		ParentEndYear        int32
		ParentBeginModelYear int32
		ParentEndModelYear   int32
		ParentSpecID         int32
		ChildName            string
		ChildBeginYear       int32
		ChildEndYear         int32
		ChildBeginModelYear  int32
		ChildEndModelYear    int32
		ChildSpecID          int32
		Result               string
	}{
		{
			"Peugeot %d",
			2000,
			2010,
			0,
			0,
			0,
			"Peugeot %d",
			2000,
			2005,
			0,
			0,
			0,
			"2000–05",
		},
		{
			"Peugeot %d",
			2000,
			2010,
			0,
			0,
			0,
			"Peugeot %d Coupe",
			2000,
			2010,
			0,
			0,
			0,
			"Coupe",
		},
		{
			"Peugeot %d",
			2000,
			2010,
			0,
			0,
			0,
			"Peugeot %d",
			2000,
			2010,
			0,
			0,
			schema.SpecIDWorldwide,
			"Worldwide",
		},
		{
			"Peugeot %d",
			2000,
			2010,
			2001,
			2010,
			0,
			"Peugeot %d",
			2000,
			2010,
			2001,
			2005,
			0,
			"2001–05",
		},
	}

	random := newFixtureRand()

	// admin
	_, adminToken := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		adminUsername,
		adminPassword,
	)

	for i, testCase := range cases {
		// random is a shared *rand.Rand (not safe for concurrent use); draw on the parent
		// goroutine before the parallel subtest starts.
		randomInt := random.Int()

		t.Run(strconv.Itoa(i), func(t *testing.T) {
			t.Parallel()

			childName := fmt.Sprintf(testCase.ChildName, randomInt)
			parentName := fmt.Sprintf(testCase.ParentName, randomInt)

			itemID := createItem(t, &pb.Item{ //nolint:contextcheck // createItem uses the subtest context.
				Name:           childName,
				ItemTypeId:     pb.ItemType_ITEM_TYPE_VEHICLE,
				BeginYear:      testCase.ChildBeginYear,
				EndYear:        testCase.ChildEndYear,
				BeginModelYear: testCase.ChildBeginModelYear,
				EndModelYear:   testCase.ChildEndModelYear,
				SpecId:         testCase.ChildSpecID,
			})

			parentID := createItem(t, &pb.Item{ //nolint:contextcheck // createItem uses the subtest context.
				Name:           parentName,
				IsGroup:        true,
				ItemTypeId:     pb.ItemType_ITEM_TYPE_VEHICLE,
				BeginYear:      testCase.ParentBeginYear,
				EndYear:        testCase.ParentEndYear,
				BeginModelYear: testCase.ParentBeginModelYear,
				EndModelYear:   testCase.ParentEndModelYear,
				SpecId:         testCase.ParentSpecID,
			})

			_, err := client.CreateItemParent(
				metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
				&pb.ItemParent{
					ItemId:   itemID,
					ParentId: parentID,
					Catname:  "child-item",
					Type:     pb.ItemParentType_ITEM_TYPE_DEFAULT,
				},
			)
			require.NoError(t, err)

			_, err = client.SetItemParentLanguage(
				metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
				&pb.ItemParentLanguage{
					ItemId:   itemID,
					ParentId: parentID,
					Language: schema.EnglishLanguageCode,
					Name:     "",
				},
			)
			require.NoError(t, err)

			r3, err := client.GetItemParentLanguages(
				metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
				&pb.GetItemParentLanguagesRequest{
					ItemId:   itemID,
					ParentId: parentID,
				},
			)
			require.NoError(t, err)

			var itemParentLanguageRow *pb.ItemParentLanguage

			for _, row := range r3.GetItems() {
				if row.GetLanguage() == schema.EnglishLanguageCode {
					itemParentLanguageRow = row

					break
				}
			}

			require.NotNil(t, itemParentLanguageRow)
			require.Equal(t, testCase.Result, itemParentLanguageRow.GetName())
		})
	}
}

func TestBrandNewItems(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	random := newFixtureRand()

	itemID := createItem(t, &pb.Item{
		Name:       fmt.Sprintf("brand-%d", random.Int()),
		IsGroup:    false,
		ItemTypeId: pb.ItemType_ITEM_TYPE_BRAND,
		Catname:    fmt.Sprintf("brand-%d", random.Int()),
	})

	client := pb.NewItemsClient(conn)

	result, err := client.GetBrandNewItems(ctx, &pb.NewItemsRequest{
		ItemId:   itemID,
		Language: schema.RussianLanguageCode,
	})
	require.NoError(t, err)
	require.Equal(t, itemID, result.GetBrand().GetId())
	require.Empty(t, result.GetItems())
}

func TestNewItems(t *testing.T) {
	t.Parallel()
	ctx := hierarchyAdmin(t)
	random := newFixtureRand()
	client := pb.NewItemsClient(conn)

	for _, kind := range []pb.ItemType{pb.ItemType_ITEM_TYPE_CATEGORY, pb.ItemType_ITEM_TYPE_FACTORY} {
		name := fmt.Sprintf("new-items-%d", random.Int())

		parent := &pb.Item{Name: name, ItemTypeId: kind}
		if kind == pb.ItemType_ITEM_TYPE_CATEGORY {
			parent.Catname = name
			parent.IsGroup = true
		}

		itemID := createItem(t, parent)
		childID := createItem(
			t,
			&pb.Item{Name: fmt.Sprintf("vehicle-%d", random.Int()), ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE},
		)
		_, err := client.CreateItemParent(ctx, &pb.ItemParent{
			ItemId: childID, ParentId: itemID, Catname: "child-item", Type: pb.ItemParentType_ITEM_TYPE_DEFAULT,
		})
		require.NoError(t, err)
		result, err := client.GetNewItems(
			ctx,
			&pb.NewItemsRequest{ItemId: itemID, Language: schema.EnglishLanguageCode},
		)
		require.NoError(t, err)
		require.Equal(t, itemID, result.GetBrand().GetId())
		require.Len(t, result.GetItems(), 1)
		require.Equal(t, childID, result.GetItems()[0].GetId())
		require.NotEmpty(t, result.GetItems()[0].GetNameHtml())

		if kind == pb.ItemType_ITEM_TYPE_CATEGORY {
			for _, path := range []string{"", "child-item"} {
				response, err := client.GetPath(
					ctx,
					&pb.PathRequest{Catname: name, Path: path, Language: schema.EnglishLanguageCode},
				)
				require.NoError(t, err)
				require.NotEmpty(t, response.GetPath())
				require.Equal(t, itemID, response.GetPath()[0].GetItem().GetId())
			}
		}
	}
}

func TestInvalidCatalogueRequests(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	client := pb.NewItemsClient(conn)

	for _, id := range []int64{0, -1} {
		req := &pb.NewItemsRequest{ItemId: id}
		_, err := client.GetNewItems(ctx, req)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
		_, err = client.GetBrandNewItems(ctx, req)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}

	for _, req := range []*pb.PathRequest{
		{},
		{Catname: " "},
		{Catname: "cars", Path: "x/"},
		{Catname: "cars", Path: "/x"},
		{Catname: "cars", Path: "x//y"},
		{Catname: "cars", Path: "x/ /y"},
	} {
		_, err := client.GetPath(ctx, req)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}
}

func TestInvalidItemLinks(t *testing.T) {
	t.Parallel()
	ctx := hierarchyAdmin(t)
	client := pb.NewItemsClient(conn)

	_, lookupErr := client.GetItemLinks(ctx, &pb.ItemLinksRequest{Options: &pb.ItemLinkListOptions{
		ItemParentCacheDescendant: &pb.ItemParentCacheListOptions{},
	}})
	require.Equal(t, codes.PermissionDenied, status.Code(lookupErr))

	link := &pb.ItemLink{Type: "club", Url: "https://example.org", Name: "Test link"}
	for _, id := range []int64{0, -1} {
		link.ItemId = id
		_, err := client.CreateItemLink(ctx, link)
		require.Equal(t, codes.InvalidArgument, status.Code(err))

		link.ItemId, link.Id = 1, id
		_, err = client.UpdateItemLink(ctx, link)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}

	link.Id = 999999
	_, err := client.UpdateItemLink(ctx, link)
	require.Equal(t, codes.NotFound, status.Code(err))

	link.ItemId = 999999
	_, err = client.CreateItemLink(ctx, link)
	require.Equal(t, codes.NotFound, status.Code(err))
}

func TestInboxPicturesCount(t *testing.T) {
	t.Parallel()

	cfg := cnt.Config()
	ctx := t.Context()
	kc := cnt.Keycloak()

	random := newFixtureRand()

	// create brand
	brandID := createItem(t, &pb.Item{
		Name:            fmt.Sprintf("brand-%d", random.Int()),
		IsGroup:         true,
		ItemTypeId:      pb.ItemType_ITEM_TYPE_BRAND,
		Catname:         fmt.Sprintf("brand-%d", random.Int()),
		Body:            "",
		ProducedExactly: false,
	})

	// create vehicle
	childID := createItem(t, &pb.Item{
		Name:       fmt.Sprintf("vehicle-%d", random.Int()),
		IsGroup:    false,
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	client := pb.NewItemsClient(conn)
	picturesClient := pb.NewPicturesClient(conn)

	// login with admin
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	_, err = client.CreateItemParent(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.ItemParent{
			ItemId: childID, ParentId: brandID, Catname: "child-item", Type: pb.ItemParentType_ITEM_TYPE_DEFAULT,
		},
	)
	require.NoError(t, err)

	// create inbox pictures
	for i := range 10 {
		pictureID := createPicture(t, "../testdata/images/test.jpg", pictureshttp.PicturePostForm{
			ItemID: childID,
		}, adminToken.AccessToken)

		if i >= 5 {
			_, err = picturesClient.UpdatePicture(
				metadata.AppendToOutgoingContext(
					ctx,
					authn.AuthorizationHeader,
					bearerPrefix+adminToken.AccessToken,
				),
				&pb.UpdatePictureRequest{
					Picture: &pb.Picture{
						Id:     pictureID,
						Status: pb.PictureStatus_PICTURE_STATUS_ACCEPTED,
					},
					UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"status"}},
				},
			)
			require.NoError(t, err)
		}
	}

	_, err = client.List(ctx, &pb.ItemsRequest{
		Fields: &pb.ItemFields{
			InboxPicturesCount: true,
		},
		Options: &pb.ItemListOptions{
			Id: brandID,
		},
		Language: schema.EnglishLanguageCode,
	})
	require.ErrorContains(t, err, "PermissionDenied")

	_, err = client.Item(ctx, &pb.ItemRequest{
		Id: brandID,
		Fields: &pb.ItemFields{
			InboxPicturesCount: true,
		},
		Language: schema.EnglishLanguageCode,
	})
	require.ErrorContains(t, err, "PermissionDenied")

	for _, fields := range []*pb.ItemParentFields{
		{Item: &pb.ItemFields{InboxPicturesCount: true}},
		{Parent: &pb.ItemFields{CommentsAttentionsCount: true}},
	} {
		_, err = client.GetItemParents(ctx, &pb.ItemParentsRequest{
			Options: &pb.ItemParentListOptions{ParentId: brandID},
			Fields:  fields,
		})
		require.Equal(t, codes.PermissionDenied, status.Code(err))
	}

	relations, err := client.GetItemParents(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken.AccessToken),
		&pb.ItemParentsRequest{
			Options: &pb.ItemParentListOptions{ParentId: brandID},
			Fields:  &pb.ItemParentFields{Item: &pb.ItemFields{InboxPicturesCount: true}},
		},
	)
	require.NoError(t, err)
	require.Len(t, relations.GetItems(), 1)
	require.Equal(t, int32(5), relations.GetItems()[0].GetItem().GetInboxPicturesCount())

	list, err := client.List(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.ItemsRequest{
			Fields: &pb.ItemFields{
				InboxPicturesCount: true,
			},
			Options: &pb.ItemListOptions{
				Id: brandID,
			},
			Language: schema.EnglishLanguageCode,
		},
	)
	require.NoError(t, err)
	require.Len(t, list.GetItems(), 1)
	require.Equal(t, int32(5), list.GetItems()[0].GetInboxPicturesCount())

	item, err := client.Item(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.ItemRequest{
			Id: brandID,
			Fields: &pb.ItemFields{
				InboxPicturesCount: true,
			},
			Language: schema.EnglishLanguageCode,
		},
	)
	require.NoError(t, err)
	require.Equal(t, int32(5), item.GetInboxPicturesCount())
}

func TestCreateMoveDeleteItemParent(t *testing.T) {
	t.Parallel()

	cfg := cnt.Config()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	ctx := t.Context()

	random := newFixtureRand()

	parentID1 := createItem(t, &pb.Item{
		Name:            fmt.Sprintf("category-%d", random.Int()),
		IsGroup:         true,
		ItemTypeId:      pb.ItemType_ITEM_TYPE_CATEGORY,
		Catname:         fmt.Sprintf("category-%d", random.Int()),
		Body:            "",
		ProducedExactly: false,
	})

	parentID2 := createItem(t, &pb.Item{
		Name:            fmt.Sprintf("category-%d", random.Int()),
		IsGroup:         true,
		ItemTypeId:      pb.ItemType_ITEM_TYPE_CATEGORY,
		Catname:         fmt.Sprintf("category-%d", random.Int()),
		Body:            "",
		ProducedExactly: false,
	})

	childID := createItem(t, &pb.Item{
		Name:       fmt.Sprintf("vehicle-%d", random.Int()),
		IsGroup:    false,
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	client := pb.NewItemsClient(conn)

	// admin
	_, adminToken := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		adminUsername,
		adminPassword,
	)

	// attach to first parent
	_, err = client.CreateItemParent(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.ItemParent{
			ItemId: childID, ParentId: parentID1, Catname: "child-item", Type: pb.ItemParentType_ITEM_TYPE_DEFAULT,
		},
	)
	require.NoError(t, err)

	// check child in parent 1
	res, err := client.List(ctx, &pb.ItemsRequest{
		Options: &pb.ItemListOptions{
			Parent: &pb.ItemParentListOptions{
				ParentId: parentID1,
			},
		},
		Language: schema.EnglishLanguageCode,
	})
	require.NoError(t, err)
	require.Len(t, res.GetItems(), 1)

	resItem := res.GetItems()[0]
	require.Equal(t, childID, resItem.GetId())

	// move to second parent
	_, err = client.MoveItemParent(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.MoveItemParentRequest{
			ItemId: childID, ParentId: parentID1, DestParentId: parentID2,
		},
	)
	require.NoError(t, err)

	// check no childs in parent 1
	res, err = client.List(ctx, &pb.ItemsRequest{
		Options: &pb.ItemListOptions{
			Parent: &pb.ItemParentListOptions{
				ParentId: parentID1,
			},
		},
		Language: schema.EnglishLanguageCode,
	})
	require.NoError(t, err)
	require.Empty(t, res.GetItems())

	// check child in parent 2
	res, err = client.List(ctx, &pb.ItemsRequest{
		Options: &pb.ItemListOptions{
			Parent: &pb.ItemParentListOptions{
				ParentId: parentID2,
			},
		},
		Language: schema.EnglishLanguageCode,
	})
	require.NoError(t, err)
	require.Len(t, res.GetItems(), 1)

	resItem = res.GetItems()[0]
	require.Equal(t, childID, resItem.GetId())

	// delete
	_, err = client.DeleteItemParent(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.DeleteItemParentRequest{
			ItemId:   childID,
			ParentId: parentID2,
		},
	)
	require.NoError(t, err)

	// check no childs in parent 2
	res, err = client.List(ctx, &pb.ItemsRequest{
		Options: &pb.ItemListOptions{
			Parent: &pb.ItemParentListOptions{
				ParentId: parentID2,
			},
		},
		Language: schema.EnglishLanguageCode,
	})
	require.NoError(t, err)
	require.Empty(t, res.GetItems())
}

func TestDeleteItemParentNotDeletesSecondChild(t *testing.T) {
	t.Parallel()

	cfg := cnt.Config()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	ctx := t.Context()

	random := newFixtureRand()

	parentID := createItem(t, &pb.Item{
		Name:       fmt.Sprintf("category-%d", random.Int()),
		IsGroup:    true,
		ItemTypeId: pb.ItemType_ITEM_TYPE_CATEGORY,
		Catname:    fmt.Sprintf("category-%d", random.Int()),
	})

	childID1 := createItem(t, &pb.Item{
		Name:       fmt.Sprintf("vehicle-%d", random.Int()),
		IsGroup:    false,
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	childID2 := createItem(t, &pb.Item{
		Name:       fmt.Sprintf("vehicle-%d", random.Int()),
		IsGroup:    false,
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	client := pb.NewItemsClient(conn)

	// admin
	_, adminToken := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		adminUsername,
		adminPassword,
	)

	// attach first to parent
	_, err = client.CreateItemParent(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.ItemParent{
			ItemId: childID1, ParentId: parentID, Catname: "child-item-1", Type: pb.ItemParentType_ITEM_TYPE_DEFAULT,
		},
	)
	require.NoError(t, err)

	// attach second to parent
	_, err = client.CreateItemParent(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.ItemParent{
			ItemId: childID2, ParentId: parentID, Catname: "child-item-2", Type: pb.ItemParentType_ITEM_TYPE_DEFAULT,
		},
	)
	require.NoError(t, err)

	// check childs in parent
	res, err := client.List(ctx, &pb.ItemsRequest{
		Options: &pb.ItemListOptions{
			Parent: &pb.ItemParentListOptions{
				ParentId: parentID,
			},
		},
		Language: schema.EnglishLanguageCode,
	})
	require.NoError(t, err)
	require.Len(t, res.GetItems(), 2)

	// delete
	_, err = client.DeleteItemParent(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.DeleteItemParentRequest{
			ItemId:   childID1,
			ParentId: parentID,
		},
	)
	require.NoError(t, err)

	// check child 2 in parent
	res, err = client.List(ctx, &pb.ItemsRequest{
		Options: &pb.ItemListOptions{
			Parent: &pb.ItemParentListOptions{
				ParentId: parentID,
			},
		},
		Language: schema.EnglishLanguageCode,
	})
	require.NoError(t, err)
	require.Len(t, res.GetItems(), 1)

	resItem := res.GetItems()[0]
	require.Equal(t, childID2, resItem.GetId())
}

func TestUpdateItemParent(t *testing.T) {
	t.Parallel()

	cfg := cnt.Config()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	ctx := t.Context()

	client := pb.NewItemsClient(conn)

	// admin
	_, adminToken := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		adminUsername,
		adminPassword,
	)

	random := newFixtureRand()
	randomInt := random.Int()

	parentName := fmt.Sprintf("Peugeot-%d", randomInt)
	parentID := createItem(t, &pb.Item{
		Name:            parentName,
		IsGroup:         true,
		ItemTypeId:      pb.ItemType_ITEM_TYPE_CATEGORY,
		Catname:         fmt.Sprintf("peugeot-%d", randomInt),
		Body:            "",
		ProducedExactly: false,
	})

	childName := fmt.Sprintf("Peugeot-%d 407", randomInt)
	childID := createItem(t, &pb.Item{
		Name:       childName,
		IsGroup:    false,
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	// attach first to parent
	_, err = client.CreateItemParent(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.ItemParent{
			ItemId: childID, ParentId: parentID,
		},
	)
	require.NoError(t, err)

	rep, err := cnt.ItemsRepository(t.Context())
	require.NoError(t, err)

	row, err := rep.ItemParent(ctx, &query.ItemParentListOptions{
		ItemID:   childID,
		ParentID: parentID,
	}, items.ItemParentFields{})
	require.NoError(t, err)
	require.Equal(t, "407", row.Catname)
	require.Equal(t, schema.ItemParentTypeDefault, row.Type)
	require.False(t, row.ManualCatname)

	// update
	_, err = client.UpdateItemParent(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.UpdateItemParentRequest{
			ItemParent: &pb.ItemParent{
				ItemId: childID, ParentId: parentID, Type: pb.ItemParentType_ITEM_TYPE_DESIGN, Catname: "custom",
			},
			Previous: &pb.ItemParent{
				ItemId: childID, ParentId: parentID, Catname: "407", Type: pb.ItemParentType_ITEM_TYPE_DEFAULT,
			},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"catname", "type"}},
		},
	)
	require.NoError(t, err)

	// check child in parent
	res, err := client.List(ctx, &pb.ItemsRequest{
		Options: &pb.ItemListOptions{
			Parent: &pb.ItemParentListOptions{
				ParentId: parentID,
			},
		},
		Language: schema.EnglishLanguageCode,
	})
	require.NoError(t, err)
	require.Len(t, res.GetItems(), 1)

	resItem := res.GetItems()[0]
	require.Equal(t, childID, resItem.GetId())

	// check row
	row, err = rep.ItemParent(ctx, &query.ItemParentListOptions{
		ItemID:   childID,
		ParentID: parentID,
	}, items.ItemParentFields{})
	require.NoError(t, err)
	require.Equal(t, "custom", row.Catname)
	require.Equal(t, schema.ItemParentTypeDesign, row.Type)
	require.True(t, row.ManualCatname)

	// update
	_, err = client.UpdateItemParent(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.UpdateItemParentRequest{
			ItemParent: &pb.ItemParent{
				ItemId: childID, ParentId: parentID, Type: pb.ItemParentType_ITEM_TYPE_TUNING, Catname: "",
			},
			Previous: &pb.ItemParent{
				ItemId: childID, ParentId: parentID, Catname: "custom", Type: pb.ItemParentType_ITEM_TYPE_DESIGN,
			},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"catname", "type"}},
		},
	)
	require.NoError(t, err)

	// check row
	row, err = rep.ItemParent(ctx, &query.ItemParentListOptions{
		ItemID:   childID,
		ParentID: parentID,
	}, items.ItemParentFields{})
	require.NoError(t, err)
	require.Equal(t, "407", row.Catname)
	require.Equal(t, schema.ItemParentTypeTuning, row.Type)
	require.False(t, row.ManualCatname)
}

func TestUpdateItemLanguage(t *testing.T) {
	t.Parallel()

	cfg := cnt.Config()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	ctx := t.Context()

	client := pb.NewItemsClient(conn)

	// admin
	_, adminToken := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		adminUsername,
		adminPassword,
	)

	random := newFixtureRand()
	randomInt := random.Int()

	itemName := fmt.Sprintf("Peugeot-%d", randomInt)
	itemID := createItem(t, &pb.Item{
		Name:            itemName,
		IsGroup:         true,
		ItemTypeId:      pb.ItemType_ITEM_TYPE_CATEGORY,
		Catname:         fmt.Sprintf("peugeot-%d", randomInt),
		Body:            "",
		ProducedExactly: false,
	})

	_, err = client.UpdateItemLanguage(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.ItemLanguage{
			ItemId:   itemID,
			Language: schema.FrenchLanguageCode,
			Name:     itemName,
		},
	)
	require.NoError(t, err)

	res, err := client.GetItemLanguages(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.GetItemLanguagesRequest{
			ItemId: itemID,
		},
	)
	require.NoError(t, err)

	rows := res.GetItems()
	require.Len(t, rows, 1)

	row := rows[0]
	require.Equal(t, itemID, row.GetItemId())
	require.Equal(t, schema.FrenchLanguageCode, row.GetLanguage())
	require.Equal(t, itemName, row.GetName())
	require.Zero(t, row.GetTextId())
	require.Zero(t, row.GetFullTextId())

	// setup text
	_, err = client.UpdateItemLanguage(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.ItemLanguage{
			ItemId:   itemID,
			Language: schema.FrenchLanguageCode,
			Name:     itemName,
			Text:     "a text",
		},
	)
	require.NoError(t, err)

	res, err = client.GetItemLanguages(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.GetItemLanguagesRequest{
			ItemId: itemID,
		},
	)
	require.NoError(t, err)

	rows = res.GetItems()
	require.Len(t, rows, 1)

	row = rows[0]
	require.Equal(t, itemID, row.GetItemId())
	require.Equal(t, schema.FrenchLanguageCode, row.GetLanguage())
	require.Equal(t, itemName, row.GetName())
	require.NotZero(t, row.GetTextId())
	require.Equal(t, "a text", row.GetText())
	require.Zero(t, row.GetFullTextId())

	lastTextID := row.GetTextId()

	// update text
	_, err = client.UpdateItemLanguage(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.ItemLanguage{
			ItemId:   itemID,
			Language: schema.FrenchLanguageCode,
			Name:     itemName,
			Text:     "a second text",
		},
	)
	require.NoError(t, err)

	res, err = client.GetItemLanguages(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.GetItemLanguagesRequest{
			ItemId: itemID,
		},
	)
	require.NoError(t, err)

	rows = res.GetItems()
	require.Len(t, rows, 1)

	row = rows[0]
	require.Equal(t, itemID, row.GetItemId())
	require.Equal(t, schema.FrenchLanguageCode, row.GetLanguage())
	require.Equal(t, itemName, row.GetName())
	require.Equal(t, lastTextID, row.GetTextId())
	require.Equal(t, "a second text", row.GetText())
	require.Zero(t, row.GetFullTextId())

	// setup full text
	_, err = client.UpdateItemLanguage(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.ItemLanguage{
			ItemId:   itemID,
			Language: schema.FrenchLanguageCode,
			Name:     itemName,
			Text:     "a second text",
			FullText: "a full text",
		},
	)
	require.NoError(t, err)

	res, err = client.GetItemLanguages(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.GetItemLanguagesRequest{
			ItemId: itemID,
		},
	)
	require.NoError(t, err)

	rows = res.GetItems()
	require.Len(t, rows, 1)

	row = rows[0]
	require.Equal(t, itemID, row.GetItemId())
	require.Equal(t, schema.FrenchLanguageCode, row.GetLanguage())
	require.Equal(t, itemName, row.GetName())
	require.Equal(t, lastTextID, row.GetTextId())
	require.Equal(t, "a second text", row.GetText())
	require.Equal(t, "a full text", row.GetFullText())
	require.NotZero(t, row.GetFullTextId())

	lastFullTextID := row.GetFullTextId()

	// clear texts
	_, err = client.UpdateItemLanguage(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.ItemLanguage{
			ItemId:   itemID,
			Language: schema.FrenchLanguageCode,
			Name:     itemName,
		},
	)
	require.NoError(t, err)

	res, err = client.GetItemLanguages(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.GetItemLanguagesRequest{
			ItemId: itemID,
		},
	)
	require.NoError(t, err)

	rows = res.GetItems()
	require.Len(t, rows, 1)

	row = rows[0]
	require.Equal(t, itemID, row.GetItemId())
	require.Equal(t, schema.FrenchLanguageCode, row.GetLanguage())
	require.Equal(t, itemName, row.GetName())
	require.Equal(t, lastTextID, row.GetTextId())
	require.Empty(t, row.GetText())
	require.Empty(t, row.GetFullText())
	require.Equal(t, lastFullTextID, row.GetFullTextId())
}

func TestSetUserItemSubscription(t *testing.T) {
	t.Parallel()

	cfg := cnt.Config()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	ctx := t.Context()

	client := pb.NewItemsClient(conn)

	// admin
	_, adminToken := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		adminUsername,
		adminPassword,
	)

	random := newFixtureRand()
	randomInt := random.Int()

	itemName := fmt.Sprintf("Peugeot-%d", randomInt)
	itemID := createItem(t, &pb.Item{
		Name:            itemName,
		IsGroup:         true,
		ItemTypeId:      pb.ItemType_ITEM_TYPE_CATEGORY,
		Catname:         fmt.Sprintf("peugeot-%d", randomInt),
		Body:            "",
		ProducedExactly: false,
	})

	_, err = client.SetUserItemSubscription(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.SetUserItemSubscriptionRequest{
			ItemId:     itemID,
			Subscribed: true,
		},
	)
	require.NoError(t, err)

	_, err = client.SetUserItemSubscription(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.SetUserItemSubscriptionRequest{
			ItemId:     itemID,
			Subscribed: true,
		},
	)
	require.NoError(t, err)

	_, err = client.SetUserItemSubscription(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.SetUserItemSubscriptionRequest{
			ItemId:     itemID,
			Subscribed: false,
		},
	)
	require.NoError(t, err)
}

func TestSetItemEngine(t *testing.T) {
	t.Parallel()

	cfg := cnt.Config()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	ctx := t.Context()

	client := pb.NewItemsClient(conn)

	// admin
	_, adminToken := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		adminUsername,
		adminPassword,
	)

	random := newFixtureRand()
	randomInt := random.Int()

	itemName := fmt.Sprintf("Peugeot-%d", randomInt)
	itemID := createItem(t, &pb.Item{
		Name:       itemName,
		IsGroup:    true,
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	engineName := fmt.Sprintf("Peugeot-%d-Engine", randomInt)
	engineID := createItem(t, &pb.Item{
		Name:       engineName,
		IsGroup:    true,
		ItemTypeId: pb.ItemType_ITEM_TYPE_ENGINE,
	})

	_, err = client.UpdateItem(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.UpdateItemRequest{
			Item: &pb.Item{
				Id:            itemID,
				EngineItemId:  engineID,
				EngineInherit: false,
			},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"engine_item_id", "engine_inherit"}},
		},
	)
	require.NoError(t, err)

	res, err := client.Item(ctx, &pb.ItemRequest{
		Id: itemID,
	})
	require.NoError(t, err)
	require.Equal(t, engineID, res.GetEngineItemId())

	apiCtx := metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken)
	for _, invalidID := range []int64{-1, itemID} {
		_, err = client.UpdateItem(apiCtx, &pb.UpdateItemRequest{
			Item:       &pb.Item{Id: itemID, EngineItemId: invalidID},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"engine_item_id"}},
		})
		require.Equal(t, codes.InvalidArgument, status.Code(err))

		res, err = client.Item(ctx, &pb.ItemRequest{Id: itemID})
		require.NoError(t, err)
		require.Equal(t, engineID, res.GetEngineItemId())
	}

	_, err = client.UpdateItem(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.UpdateItemRequest{
			Item: &pb.Item{
				Id:            itemID,
				EngineItemId:  engineID,
				EngineInherit: true,
			},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"engine_item_id", "engine_inherit"}},
		},
	)
	require.NoError(t, err)

	res, err = client.Item(ctx, &pb.ItemRequest{
		Id: itemID,
	})
	require.NoError(t, err)
	require.Zero(t, res.GetEngineItemId())

	_, err = client.UpdateItem(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.UpdateItemRequest{
			Item: &pb.Item{
				Id:            itemID,
				EngineItemId:  engineID,
				EngineInherit: false,
			},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"engine_item_id", "engine_inherit"}},
		},
	)
	require.NoError(t, err)

	res, err = client.Item(ctx, &pb.ItemRequest{
		Id: itemID,
	})
	require.NoError(t, err)
	require.Equal(t, engineID, res.GetEngineItemId())

	_, err = client.UpdateItem(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.UpdateItemRequest{
			Item: &pb.Item{
				Id:            itemID,
				EngineItemId:  0,
				EngineInherit: false,
			},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"engine_item_id", "engine_inherit"}},
		},
	)
	require.NoError(t, err)

	res, err = client.Item(ctx, &pb.ItemRequest{
		Id: itemID,
	})
	require.NoError(t, err)
	require.Zero(t, res.GetEngineItemId())
}

func TestSetItemEngineInheritance(t *testing.T) {
	t.Parallel()

	cfg := cnt.Config()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	ctx := t.Context()

	client := pb.NewItemsClient(conn)

	// admin
	_, adminToken := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		adminUsername,
		adminPassword,
	)

	random := newFixtureRand()
	randomInt := random.Int()

	itemName := fmt.Sprintf("Peugeot-%d", randomInt)
	itemID := createItem(t, &pb.Item{
		Name:       itemName,
		IsGroup:    true,
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	engineName := fmt.Sprintf("Peugeot-%d-Engine", randomInt)
	engineID := createItem(t, &pb.Item{
		Name:       engineName,
		IsGroup:    true,
		ItemTypeId: pb.ItemType_ITEM_TYPE_ENGINE,
	})

	// test inheritance
	parentItemID := createItem(t, &pb.Item{
		Name:       fmt.Sprintf("Peugeot-%d-Parent", randomInt),
		IsGroup:    true,
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	_, err = client.CreateItemParent(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.ItemParent{
			ItemId: itemID, ParentId: parentItemID, Catname: "vehicle1",
		},
	)
	require.NoError(t, err)

	authorized := metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken)
	_, err = pb.NewAttrsClient(conn).SetUserValues(authorized, &pb.AttrSetUserValuesRequest{Items: []*pb.AttrUserValue{
		{
			ItemId:      engineID,
			AttributeId: schema.EngineTypeAttr,
			Value:       &pb.AttrValueValue{Valid: true, ListValue: []int64{104}},
		},
	}})
	require.NoError(t, err)
	attrsRepo, err := cnt.AttrsRepository(ctx)
	require.NoError(t, err)

	// set parent engine
	_, err = client.UpdateItem(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.UpdateItemRequest{
			Item: &pb.Item{
				Id:            parentItemID,
				EngineItemId:  engineID,
				EngineInherit: false,
			},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"engine_item_id", "engine_inherit"}},
		},
	)
	require.NoError(t, err)

	res, err := client.Item(ctx, &pb.ItemRequest{
		Id: itemID,
	})
	require.NoError(t, err)
	require.Zero(t, res.GetEngineItemId())

	_, err = client.UpdateItem(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.UpdateItemRequest{
			Item: &pb.Item{
				Id:            itemID,
				EngineInherit: true,
			},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"engine_item_id", "engine_inherit"}},
		},
	)
	require.NoError(t, err)

	res, err = client.Item(ctx, &pb.ItemRequest{
		Id: itemID,
	})
	require.NoError(t, err)
	require.Equal(t, engineID, res.GetEngineItemId())

	value, err := attrsRepo.ActualValue(ctx, schema.EngineTypeAttr, itemID)
	require.NoError(t, err)
	require.Equal(t, []int64{104}, value.ListValue)

	// reset parent engine
	_, err = client.UpdateItem(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.UpdateItemRequest{
			Item: &pb.Item{
				Id:            parentItemID,
				EngineItemId:  0,
				EngineInherit: false,
			},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"engine_item_id", "engine_inherit"}},
		},
	)
	require.NoError(t, err)

	res, err = client.Item(ctx, &pb.ItemRequest{
		Id: itemID,
	})
	require.NoError(t, err)
	require.Zero(t, res.GetEngineItemId())

	value, err = attrsRepo.ActualValue(ctx, schema.EngineTypeAttr, itemID)
	require.NoError(t, err)
	require.False(t, value.Valid)
}

func TestGetBrands(t *testing.T) {
	t.Parallel()

	cfg := cnt.Config()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	ctx := t.Context()

	client := pb.NewItemsClient(conn)
	random := newFixtureRand()
	randomInt := random.Int()

	// admin
	_, adminToken := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		adminUsername,
		adminPassword,
	)

	testCases := []struct {
		Name      string
		Catname   string
		Language  string
		Category  pb.BrandsListLine_Category
		Character string
	}{
		{
			Name:      "123",
			Catname:   "numeric",
			Language:  schema.EnglishLanguageCode,
			Category:  pb.BrandsListLine_NUMBER,
			Character: "1",
		},
		{
			Name:      "Бренд",
			Catname:   "cyrillic",
			Language:  schema.EnglishLanguageCode,
			Category:  pb.BrandsListLine_CYRILLIC,
			Character: "Б",
		},
		{
			Name:      "Latin Brand",
			Catname:   "latin",
			Language:  schema.EnglishLanguageCode,
			Category:  pb.BrandsListLine_LATIN,
			Character: "L",
		},
		{
			Name:      "所有",
			Catname:   "han",
			Language:  schema.EnglishLanguageCode,
			Category:  pb.BrandsListLine_LATIN,
			Character: "S",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.Character, func(t *testing.T) {
			t.Parallel()

			brandName := fmt.Sprintf("%s-%d", testCase.Name, randomInt)
			brandID := createItem(t, &pb.Item{ //nolint:contextcheck // createItem uses the subtest context.
				Name:       brandName,
				IsGroup:    true,
				ItemTypeId: pb.ItemType_ITEM_TYPE_BRAND,
				Catname:    fmt.Sprintf("%s-%d", testCase.Catname, randomInt),
			})

			// setup text
			_, err := client.UpdateItemLanguage(
				metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
				&pb.ItemLanguage{
					ItemId:   brandID,
					Language: testCase.Language,
					Name:     brandName,
				},
			)
			require.NoError(t, err)

			idx, err := cnt.Index(t.Context()) //nolint:contextcheck // Use the subtest lifetime for the index.
			require.NoError(t, err)

			err = idx.GenerateBrandsCache(ctx, testCase.Language)
			require.NoError(t, err)

			res, err := client.GetBrands(ctx, &pb.GetBrandsRequest{Language: testCase.Language})
			require.NoError(t, err)

			lineIndex := slices.IndexFunc(res.GetLines(), func(line *pb.BrandsListLine) bool {
				return testCase.Category == line.GetCategory()
			})
			require.GreaterOrEqual(t, lineIndex, 0)

			line := res.GetLines()[lineIndex]

			characterIndex := slices.IndexFunc(
				line.GetCharacters(),
				func(character *pb.BrandsListCharacter) bool {
					return testCase.Character == character.GetCharacter()
				},
			)
			require.GreaterOrEqual(t, characterIndex, 0)

			character := line.GetCharacters()[characterIndex]

			require.True(t,
				slices.ContainsFunc(character.GetItems(), func(item *pb.BrandsListItem) bool {
					return item.GetId() == brandID
				}),
			)
		})
	}
}

func TestGetItemsFirstChars(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	cfg := cnt.Config()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	client := pb.NewItemsClient(conn)
	random := newFixtureRand()

	_, adminToken := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		adminUsername,
		adminPassword,
	)

	personName := fmt.Sprintf("Zeta-%d", random.Int())

	personID := createItem(t, &pb.Item{
		Name:       personName,
		ItemTypeId: pb.ItemType_ITEM_TYPE_PERSON,
	})

	// name is only set for English; requests below use Russian, which does not have a
	// direct item_language row and must fall back to English via NameOnly's priority chain.
	_, err = client.UpdateItemLanguage(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.ItemLanguage{
			ItemId:   personID,
			Language: schema.EnglishLanguageCode,
			Name:     personName,
		},
	)
	require.NoError(t, err)

	charsRes, err := client.GetItemsFirstChars(ctx, &pb.ItemsFirstCharsRequest{
		Options:  &pb.ItemListOptions{Id: personID},
		Language: schema.RussianLanguageCode,
	})
	require.NoError(t, err)
	require.Contains(t, charsRes.GetLatin(), "Z")

	listRes, err := client.List(ctx, &pb.ItemsRequest{
		Language: schema.RussianLanguageCode,
		Options: &pb.ItemListOptions{
			Id:            personID,
			NameFirstChar: "Z",
		},
	})
	require.NoError(t, err)
	require.Len(t, listRes.GetItems(), 1)
	require.Equal(t, personID, listRes.GetItems()[0].GetId())

	emptyRes, err := client.List(ctx, &pb.ItemsRequest{
		Language: schema.RussianLanguageCode,
		Options: &pb.ItemListOptions{
			Id:            personID,
			NameFirstChar: "A",
		},
	})
	require.NoError(t, err)
	require.Empty(t, emptyRes.GetItems())

	_, err = client.UpdateItemLanguage(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.ItemLanguage{ItemId: personID, Language: schema.RussianLanguageCode, Name: "Александр"},
	)
	require.NoError(t, err)
	checkPersonInitials(t, client, personID)
}

func checkPersonInitials(t *testing.T, client pb.ItemsClient, personID int64) {
	t.Helper()
	ctx := t.Context()
	alphabet, err := client.GetItemsFirstChars(ctx, &pb.ItemsFirstCharsRequest{
		Options: &pb.ItemListOptions{Id: personID}, Language: schema.RussianLanguageCode,
	})
	require.NoError(t, err)
	require.Equal(t, []string{"А"}, alphabet.GetCyrillic())
	require.Empty(t, alphabet.GetLatin())

	for _, test := range []struct {
		initial     string
		anyLanguage bool
		count       int
	}{{"А", false, 1}, {"Z", false, 0}, {"Z", true, 1}, {"%", false, 0}, {"_", false, 0}} {
		response, err := client.List(ctx, &pb.ItemsRequest{
			Language:      schema.RussianLanguageCode,
			Limit:         1,
			SkipPaginator: true,
			Options: &pb.ItemListOptions{
				Id:                       personID,
				NameFirstChar:            test.initial,
				NameFirstCharAnyLanguage: test.anyLanguage,
			},
		})
		require.NoError(t, err)
		require.Nil(t, response.GetPaginator())
		require.Len(t, response.GetItems(), test.count, test.initial)
	}

	_, err = client.List(ctx, &pb.ItemsRequest{Options: &pb.ItemListOptions{Id: personID, NameFirstChar: "AB"}})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
}

func TestBrandSections(t *testing.T) {
	t.Parallel()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	ctx := t.Context()

	client := pb.NewItemsClient(conn)

	var ids []int64

	err = goquDB.Select(schema.ItemTableIDCol).
		From(schema.ItemTable).
		Where(schema.ItemTableItemTypeIDCol.Eq(schema.ItemTableItemTypeIDBrand)).
		ScanValsContext(ctx, &ids)
	require.NoError(t, err)

	for _, id := range ids {
		_, err = client.GetBrandSections(
			ctx,
			&pb.GetBrandSectionsRequest{Language: schema.EnglishLanguageCode, ItemId: id},
		)
		require.NoError(t, err)
	}
}

func TestBrandSections2(t *testing.T) {
	t.Parallel()

	cfg := cnt.Config()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	ctx := t.Context()

	client := pb.NewItemsClient(conn)

	// admin
	_, adminToken := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		adminUsername,
		adminPassword,
	)

	random := newFixtureRand()
	randomInt := random.Int()

	// create brand
	brandName := fmt.Sprintf("Opel-%d", randomInt)
	brandID := createItem(t, &pb.Item{
		Name:       brandName,
		IsGroup:    true,
		ItemTypeId: pb.ItemType_ITEM_TYPE_BRAND,
		Catname:    fmt.Sprintf("opel-%d", randomInt),
	})

	// setup text
	_, err = client.UpdateItemLanguage(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.ItemLanguage{
			ItemId:   brandID,
			Language: schema.EnglishLanguageCode,
			Name:     brandName,
		},
	)
	require.NoError(t, err)

	testCases := []struct {
		ItemTypeID    pb.ItemType
		Name          string
		Catname       string
		SectionNames  []string
		VehicleTypeID []int64
	}{
		{
			ItemTypeID:   pb.ItemType_ITEM_TYPE_VEHICLE,
			Name:         "Calibra",
			Catname:      "calibra",
			SectionNames: []string{""},
		},
		{
			ItemTypeID:    pb.ItemType_ITEM_TYPE_VEHICLE,
			Name:          "Insignia",
			Catname:       "Insignia",
			SectionNames:  []string{""},
			VehicleTypeID: []int64{items.VehicleTypeIDCar},
		},
		{
			ItemTypeID:    pb.ItemType_ITEM_TYPE_VEHICLE,
			Name:          "Motoclub",
			Catname:       "motoclub",
			SectionNames:  []string{"catalogue/section/moto"},
			VehicleTypeID: []int64{items.VehicleTypeIDMoto},
		},
		{
			ItemTypeID:    pb.ItemType_ITEM_TYPE_VEHICLE,
			Name:          "Blitz",
			Catname:       "blitz",
			SectionNames:  []string{"catalogue/section/trucks", "catalogue/section/buses"},
			VehicleTypeID: []int64{items.VehicleTypeIDTruck, items.VehicleTypeIDBus},
		},
		{
			ItemTypeID:   pb.ItemType_ITEM_TYPE_ENGINE,
			Name:         "Engine",
			Catname:      "engine",
			SectionNames: []string{"catalogue/section/engines"},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.Name, func(t *testing.T) {
			t.Parallel()

			// create child vehicle
			childName := fmt.Sprintf("Opel-%d %s", randomInt, testCase.Name)
			childID := createItem(t, &pb.Item{ //nolint:contextcheck // createItem uses the subtest context.
				Name:       childName,
				IsGroup:    true,
				ItemTypeId: testCase.ItemTypeID,
			})

			// setup text
			_, err := client.UpdateItemLanguage(
				metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
				&pb.ItemLanguage{
					ItemId:   childID,
					Language: schema.EnglishLanguageCode,
					Name:     childName,
				},
			)
			require.NoError(t, err)

			for _, vehicleTypeID := range testCase.VehicleTypeID {
				_, err = client.CreateItemVehicleType(
					metadata.AppendToOutgoingContext(
						ctx,
						authn.AuthorizationHeader,
						bearerPrefix+adminToken,
					),
					&pb.ItemVehicleType{
						ItemId:        childID,
						VehicleTypeId: vehicleTypeID,
					},
				)
				require.NoError(t, err)
			}

			_, err = client.CreateItemParent(
				metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
				&pb.ItemParent{
					ItemId: childID, ParentId: brandID, Type: pb.ItemParentType_ITEM_TYPE_DEFAULT,
				},
			)
			require.NoError(t, err)

			res, err := client.GetBrandSections(
				ctx,
				&pb.GetBrandSectionsRequest{Language: schema.EnglishLanguageCode, ItemId: brandID},
			)
			require.NoError(t, err)

			for _, sectionName := range testCase.SectionNames {
				idx := slices.IndexFunc(res.GetSections(), func(section *pb.BrandSection) bool {
					return section.GetName() == sectionName
				})
				require.GreaterOrEqual(
					t,
					idx,
					0,
					"section `%s` not present in results",
					sectionName,
				)

				section := res.GetSections()[idx]

				require.True(
					t,
					slices.ContainsFunc(section.GetGroups(), func(a *pb.BrandSection) bool {
						return a.GetName() == testCase.Name
					}),
					"item `%s` not found in section `%s`",
					testCase.Name,
					sectionName,
				)
			}
		})
	}
}

func TestTwinsGroupBrands(t *testing.T) {
	t.Parallel()

	cfg := cnt.Config()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	ctx := t.Context()

	client := pb.NewItemsClient(conn)

	// admin
	_, adminToken := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		adminUsername,
		adminPassword,
	)

	random := newFixtureRand()
	randomInt := random.Int()

	groupName := fmt.Sprintf("Twins-Group-%d", randomInt)
	groupID := createItem(t, &pb.Item{
		Name:       groupName,
		IsGroup:    true,
		ItemTypeId: pb.ItemType_ITEM_TYPE_TWINS,
	})

	brandName := fmt.Sprintf("Brand-%d", randomInt)
	brandID := createItem(t, &pb.Item{
		Name:       brandName,
		IsGroup:    true,
		ItemTypeId: pb.ItemType_ITEM_TYPE_BRAND,
		Catname:    fmt.Sprintf("brand-%d", randomInt),
	})

	vehicleName := fmt.Sprintf("Vehicle-%d", randomInt)
	vehicleID := createItem(t, &pb.Item{
		Name:       vehicleName,
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	_, err = client.CreateItemParent(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.ItemParent{
			ItemId: vehicleID, ParentId: groupID,
		},
	)
	require.NoError(t, err)

	_, err = client.CreateItemParent(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.ItemParent{
			ItemId: vehicleID, ParentId: brandID,
		},
	)
	require.NoError(t, err)

	res, err := client.List(
		ctx,
		&pb.ItemsRequest{
			Options: &pb.ItemListOptions{
				TypeId: pb.ItemType_ITEM_TYPE_BRAND,
				Child: &pb.ItemParentListOptions{
					ItemParentParentByChild: &pb.ItemParentListOptions{
						ParentId: groupID,
					},
				},
			},
		},
	)
	require.NoError(t, err)
	require.NotEmpty(t, res)

	list := res.GetItems()

	require.Len(t, list, 1)

	var found bool

	for _, item := range list {
		if item.GetId() == brandID {
			found = true

			break
		}
	}

	require.True(t, found)
}

func TestAutocomplete(t *testing.T) {
	t.Parallel()

	cfg := cnt.Config()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	ctx := t.Context()

	// admin
	_, adminToken := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		adminUsername,
		adminPassword,
	)

	client := pb.NewItemsClient(conn)

	_, err = client.List(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.ItemsRequest{
			Options: &pb.ItemListOptions{
				ParentTypesOf:        pb.ItemType_ITEM_TYPE_BRAND,
				IsGroup:              true,
				ExcludeSelfAndChilds: 3,
				Autocomplete:         "Test",
			},
		},
	)
	require.NoError(t, err)
}

func TestTooBig(t *testing.T) {
	t.Parallel()

	cfg := cnt.Config()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	ctx := t.Context()

	// admin
	_, adminToken := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		adminUsername,
		adminPassword,
	)

	client := pb.NewItemsClient(conn)

	_, err = client.List(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.ItemsRequest{
			Order: pb.ItemsRequest_CHILDS_COUNT,
			Fields: &pb.ItemFields{
				ChildsCount: true,
			},
			Limit: 100,
		},
	)
	require.NoError(t, err)
}

func TestSuggestionsTo(t *testing.T) {
	t.Parallel()

	cfg := cnt.Config()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	ctx := t.Context()

	// admin
	_, adminToken := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		adminUsername,
		adminPassword,
	)

	client := pb.NewItemsClient(conn)

	_, err = client.List(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.ItemsRequest{
			Options: &pb.ItemListOptions{
				SuggestionsTo: 1,
			},
			Limit: 1,
		},
	)
	require.NoError(t, err)
}

func TestGetItemParents(t *testing.T) {
	t.Parallel()

	cfg := cnt.Config()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	ctx := t.Context()

	client := pb.NewItemsClient(conn)

	// admin
	_, adminToken := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		adminUsername,
		adminPassword,
	)

	random := newFixtureRand()
	randomInt := random.Int()

	parentName := fmt.Sprintf("Parent-%d", randomInt)
	parentID := createItem(t, &pb.Item{
		Name:       parentName,
		IsGroup:    true,
		ItemTypeId: pb.ItemType_ITEM_TYPE_CATEGORY,
		Catname:    fmt.Sprintf("parent-%d", randomInt),
	})

	child1Name := fmt.Sprintf("Child1-%d", randomInt)
	child1ID := createItem(t, &pb.Item{
		Name:       child1Name,
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	child2Name := fmt.Sprintf("Child2-%d", randomInt)
	child2ID := createItem(t, &pb.Item{
		Name:       child2Name,
		ItemTypeId: pb.ItemType_ITEM_TYPE_CATEGORY,
		Catname:    fmt.Sprintf("child2-%d", randomInt),
	})

	_, err = client.CreateItemParent(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.ItemParent{
			ItemId: child1ID, ParentId: parentID,
		},
	)
	require.NoError(t, err)

	_, err = client.CreateItemParent(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.ItemParent{
			ItemId: child2ID, ParentId: parentID,
		},
	)
	require.NoError(t, err)

	res, err := client.GetItemParents(t.Context(), &pb.ItemParentsRequest{
		Options: &pb.ItemParentListOptions{
			ParentId: parentID,
		},
		Order: pb.ItemParentsRequest_AUTO,
	})
	require.NoError(t, err)
	require.Len(t, res.GetItems(), 2)

	for _, row := range res.GetItems() {
		require.Equal(t, parentID, row.GetParentId())
		require.Contains(t, []int64{child1ID, child2ID}, row.GetItemId())
	}

	res, err = client.GetItemParents(t.Context(), &pb.ItemParentsRequest{
		Options: &pb.ItemParentListOptions{
			ParentId: parentID,
		},
		Order: pb.ItemParentsRequest_CATEGORIES_FIRST,
		Limit: 1,
	})
	require.NoError(t, err)
	require.Len(t, res.GetItems(), 1)
	require.Equal(t, int32(2), res.GetPaginator().GetTotalItemCount())
	require.Equal(t, int32(2), res.GetPaginator().GetPageCount())
	require.Equal(t, int32(1), res.GetPaginator().GetCurrent())
	require.Equal(t, parentID, res.GetItems()[0].GetParentId())
	require.Equal(t, child2ID, res.GetItems()[0].GetItemId())
}

// Regression test for a moderator-picker UX bug: ModerPicturesItemMoveComponent's vehicle/engine
// pickers used Order_AUTO (see items/repository.go's ItemParentOrderByAuto), which sorts primarily
// by production year - fine for a public model list, but confusing for a picker where a moderator
// is searching for a specific model by name. Order_NAME wires up the same
// items.ItemParentOrderByName the public GetBrandSections path already uses (sorted by
// item_parent_language name with item.name fallback), which is a plain alphabetical sort.
//
// "Zebra" is given an earlier production year than "Alpha" specifically so the two orders are
// forced to disagree - Order_AUTO must put Zebra first (year ascending) while Order_NAME must put
// Alpha first (alphabetical) - rather than asserting against Order_NAME alone, which could pass
// coincidentally: item_parent rows have no explicit ORDER BY at all under Order_NONE, and a plain
// unordered scan for a given parent_id was observed (empirically, against this suite's Postgres)
// to consistently come back in descending item_id order - so "Alpha" is deliberately created
// *first* here (giving it the lower item_id) specifically so that coincidental descending-id
// fallback would put "Zebra" first instead, correctly failing the alphabetical assertion below if
// Order_NAME's mapping to items.ItemParentOrderByName were ever accidentally removed or broken.
func TestGetItemParentsOrderByName(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	random := newFixtureRand()
	randomInt := random.Int()

	parentID := createItem(t, &pb.Item{
		Name:       fmt.Sprintf("OrderByNameParent-%d", randomInt),
		IsGroup:    true,
		ItemTypeId: pb.ItemType_ITEM_TYPE_BRAND,
		Catname:    fmt.Sprintf("order-by-name-parent-%d", randomInt),
	})

	alphaID := createItem(t, &pb.Item{
		Name:       fmt.Sprintf("Alpha-%d", randomInt),
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
		BeginYear:  2020,
		EndYear:    2020,
	})
	zebraID := createItem(t, &pb.Item{
		Name:       fmt.Sprintf("Zebra-%d", randomInt),
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
		IsConcept:  true,
		BeginYear:  1990,
		EndYear:    1990,
	})

	kc := cnt.Keycloak()
	cfg := cnt.Config()
	adminToken, err := kc.Login(ctx, keycloakClientID, "", cfg.Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)

	client := pb.NewItemsClient(conn)
	apiCtx := metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken.AccessToken)

	_, err = client.CreateItemParent(apiCtx, &pb.ItemParent{ItemId: zebraID, ParentId: parentID})
	require.NoError(t, err)

	_, err = client.CreateItemParent(apiCtx, &pb.ItemParent{ItemId: alphaID, ParentId: parentID})
	require.NoError(t, err)

	for _, translation := range []*pb.ItemParentLanguage{
		{ParentId: parentID, ItemId: alphaID, Language: schema.EnglishLanguageCode, Name: "Alpha"},
		{ParentId: parentID, ItemId: zebraID, Language: schema.EnglishLanguageCode, Name: "Zebra"},
		{ParentId: parentID, ItemId: alphaID, Language: schema.RussianLanguageCode, Name: "Зебра"},
		{ParentId: parentID, ItemId: zebraID, Language: schema.RussianLanguageCode, Name: "Альфа"},
	} {
		_, err = client.SetItemParentLanguage(apiCtx, translation)
		require.NoError(t, err)
	}

	localized, err := client.GetItemParents(ctx, &pb.ItemParentsRequest{
		Language: schema.RussianLanguageCode,
		Options: &pb.ItemParentListOptions{
			ParentId: parentID,
			Parent:   &pb.ItemListOptions{TypeId: pb.ItemType_ITEM_TYPE_BRAND},
			Item:     &pb.ItemListOptions{TypeId: pb.ItemType_ITEM_TYPE_VEHICLE},
		},
		Fields: &pb.ItemParentFields{
			Item: &pb.ItemFields{ChildsCount: true, NameHtml: true, IsCompilesItemOfDay: true},
		},
		Order: pb.ItemParentsRequest_NAME,
	})
	require.NoError(t, err)
	require.Len(t, localized.GetItems(), 2)
	require.Equal(t, zebraID, localized.GetItems()[0].GetItem().GetId())
	require.True(t, localized.GetItems()[0].GetItem().GetIsConcept())
	require.False(t, localized.GetItems()[1].GetItem().GetIsConcept())
	require.NotEmpty(t, localized.GetItems()[0].GetItem().GetNameHtml())
	require.Equal(t, alphaID, localized.GetItems()[1].GetItem().GetId())

	nameRes, err := client.GetItemParents(ctx, &pb.ItemParentsRequest{
		Options: &pb.ItemParentListOptions{ParentId: parentID},
		Order:   pb.ItemParentsRequest_NAME,
	})
	require.NoError(t, err)
	require.Len(t, nameRes.GetItems(), 2)
	require.Equal(t, alphaID, nameRes.GetItems()[0].GetItemId(), "alphabetical: Alpha should sort before Zebra")
	require.Equal(t, zebraID, nameRes.GetItems()[1].GetItemId(), "alphabetical: Zebra should sort after Alpha")

	autoRes, err := client.GetItemParents(ctx, &pb.ItemParentsRequest{
		Options: &pb.ItemParentListOptions{ParentId: parentID},
		Order:   pb.ItemParentsRequest_AUTO,
	})
	require.NoError(t, err)
	require.Len(t, autoRes.GetItems(), 2)
	require.Equal(t, zebraID, autoRes.GetItems()[0].GetItemId(), "by year: 1990 Zebra should sort before 2020 Alpha")
	require.Equal(t, alphaID, autoRes.GetItems()[1].GetItemId(), "by year: 2020 Alpha should sort after 1990 Zebra")
}

func TestItemFields(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	client := pb.NewItemsClient(conn)
	kc := cnt.Keycloak()
	cfg := cnt.Config()

	// admin
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	res, err := client.List(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.ItemsRequest{
			Language: schema.RussianLanguageCode,
			Fields: &pb.ItemFields{
				// AltNames:                   true,
				// AcceptedPicturesCount:      true,
				// AttrZoneId:                 true,
				// Brandicon:                  true,
				// ChildsCounts:               true,
				// ChildsCount:                true,
				// CommentsAttentionsCount:    true,
				// HasChildSpecs:              true,
				// HasSpecs:                   true,
				// InboxPicturesCount:         true,
				// IsCompilesItemOfDay:        true,
				// Location:                   true,
				// Links:                      &ItemLinksRequest{},
				// Logo120:                    true,
				// MostsActive:                true,
				// OtherNames:                 true,
				// PictureItems:               &PictureItemsRequest{},
				// PreviewPictures:            &PreviewPicturesRequest{},
				// PublicRoutes:               true,
				// Route:                      true,
				// SpecsRoute:                 true,
				// NameHtml:                   true,
				// NameDefault:                true,
				// NameOnly:                   true,
				// NameText:                   true,
				// DescendantsCount:           true,
				// Description:                true,
				// HasText:                    true,
				// DescendantTwinsGroupsCount: true,
				// Design:                     true,
				// RelatedGroupPictures:       true,
				// ItemOfDayPictures:          true,
				// ParentsCount:               true,
				// ExactPicturesCount:         true,
				// Logo:                       true,
				// EngineVehiclesCount:        true,
				// ItemLanguageCount:          true,
				// LinksCount:                 true,
				SpecificationsCount: true,
				// Subscription:               true,
			},
			Limit: 200,
		},
	)
	require.NoError(t, err)
	require.NotEmpty(t, res)
}

func TestItemParentFields(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	client := pb.NewItemsClient(conn)
	kc := cnt.Keycloak()
	cfg := cnt.Config()

	// admin
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	res, err := client.GetItemParents(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.ItemParentsRequest{
			Language: schema.RussianLanguageCode,
			Fields: &pb.ItemParentFields{
				Item: &pb.ItemFields{
					AcceptedPicturesCount:   true,
					ChildsCounts:            true,
					CommentsAttentionsCount: true,
					Description:             true,
					Design:                  true,
					FullText:                true,
					InboxPicturesCount:      true,
					NameDefault:             true,
					NameHtml:                true,
					NameText:                true,
					OtherNames:              true,
					SpecsRoute:              true,
					EngineVehicles:          &pb.ItemsRequest{},
				},
				Parent:          &pb.ItemFields{},
				DuplicateParent: &pb.ItemFields{},
				DuplicateChild:  &pb.ItemFields{},
			},
			Limit: 200,
		},
	)
	require.NoError(t, err)
	require.NotEmpty(t, res)
}

func TestTwinsGroupPictures(t *testing.T) {
	t.Parallel()

	cfg := cnt.Config()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	ctx := t.Context()

	client := pb.NewItemsClient(conn)

	// admin
	_, adminToken := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		adminUsername,
		adminPassword,
	)

	random := newFixtureRand()
	randomInt := random.Int()

	groupName := fmt.Sprintf("Twins-Group-%d", randomInt)
	groupID := createItem(t, &pb.Item{
		Name:       groupName,
		IsGroup:    true,
		ItemTypeId: pb.ItemType_ITEM_TYPE_TWINS,
	})

	vehicleName := fmt.Sprintf("Vehicle-%d", randomInt)
	vehicleID := createItem(t, &pb.Item{
		Name:       vehicleName,
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	_, err = client.CreateItemParent(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.ItemParent{
			ItemId: vehicleID, ParentId: groupID,
		},
	)
	require.NoError(t, err)

	ids := make([]int64, 2)
	for i := range ids {
		ids[i] = addPicture(t, "../testdata/images/test.jpg", pictureshttp.PicturePostForm{ItemID: vehicleID},
			pb.PictureStatus_PICTURE_STATUS_ACCEPTED, adminToken)
	}

	res2, err := client.GetItemParents(ctx, &pb.ItemParentsRequest{
		Options: &pb.ItemParentListOptions{
			ParentId: groupID,
			ItemId:   vehicleID,
		},
		Fields: &pb.ItemParentFields{
			ChildDescendantPictures: &pb.PicturesRequest{
				Limit: 1,
				Options: &pb.PictureListOptions{
					Status: pb.PictureStatus_PICTURE_STATUS_ACCEPTED,
				},
				Order: pb.PicturesRequest_ORDER_FRONT_PERSPECTIVES,
			},
		},
	})
	require.NoError(t, err)
	require.Len(t, res2.GetItems(), 1)
	previews := res2.GetItems()[0].GetChildDescendantPictures().GetItems()
	require.Len(t, previews, 1)
	require.Contains(t, ids, previews[0].GetId())
}

func TestAcceptedPictureContentCount(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	token, err := cnt.Keycloak().
		Login(ctx, keycloakClientID, "", cnt.Config().Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)
	personID := createItem(t, &pb.Item{Name: "Photo author", ItemTypeId: pb.ItemType_ITEM_TYPE_PERSON})
	carID := createItem(t, &pb.Item{Name: "Photo subject", ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE})
	addPicture(t, "../testdata/images/test.jpg", pictureshttp.PicturePostForm{ItemID: personID},
		pb.PictureStatus_PICTURE_STATUS_ACCEPTED, token.AccessToken)
	id := addPicture(t, "../testdata/images/test.jpg", pictureshttp.PicturePostForm{ItemID: carID},
		pb.PictureStatus_PICTURE_STATUS_ACCEPTED, token.AccessToken)
	apiCtx := metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken)
	_, err = pb.NewPicturesClient(conn).CreatePictureItem(apiCtx, &pb.CreatePictureItemRequest{
		PictureId: id, ItemId: personID, Type: pb.PictureItemType_PICTURE_ITEM_AUTHOR,
	})
	require.NoError(t, err)

	for contentOnly, expected := range map[bool]int32{false: 2, true: 1} {
		item, err := pb.NewItemsClient(conn).Item(ctx, &pb.ItemRequest{
			Id: personID, Language: schema.EnglishLanguageCode,
			Fields: &pb.ItemFields{AcceptedPicturesCount: true, AcceptedPicturesContentOnly: contentOnly},
		})
		require.NoError(t, err)
		require.Equal(t, expected, item.GetAcceptedPicturesCount())
	}
}

func TestPersonPreviewPictures(t *testing.T) {
	t.Parallel()

	cfg := cnt.Config()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	ctx := t.Context()

	client := pb.NewItemsClient(conn)
	picturesClient := pb.NewPicturesClient(conn)

	// admin
	_, adminToken := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		adminUsername,
		adminPassword,
	)

	random := newFixtureRand()
	randomInt := random.Int()

	personName := fmt.Sprintf("Person-%d", randomInt)
	personID := createItem(t, &pb.Item{
		Name:       personName,
		IsGroup:    false,
		ItemTypeId: pb.ItemType_ITEM_TYPE_PERSON,
	})

	pictureID := createPicture(t, "../testdata/images/test.jpg", pictureshttp.PicturePostForm{
		ItemID: personID,
	}, adminToken)

	_, err = picturesClient.UpdatePicture(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.UpdatePictureRequest{
			Picture: &pb.Picture{
				Id:     pictureID,
				Status: pb.PictureStatus_PICTURE_STATUS_ACCEPTED,
			},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"status"}},
		},
	)
	require.NoError(t, err)

	res2, err := client.List(ctx, &pb.ItemsRequest{
		Fields: &pb.ItemFields{
			Description: true,
			HasText:     true,
			NameDefault: true,
			NameHtml:    true,
			PreviewPictures: &pb.PreviewPicturesRequest{
				Pictures: &pb.PicturesRequest{
					Options: &pb.PictureListOptions{
						PictureItem: &pb.PictureItemListOptions{
							TypeId: pb.PictureItemType_PICTURE_ITEM_CONTENT,
						},
					},
				},
			},
		},
		Language: schema.EnglishLanguageCode,
		Limit:    10,
		Options: &pb.ItemListOptions{
			Id: personID,
			Descendant: &pb.ItemParentCacheListOptions{
				PictureItemsByItemId: &pb.PictureItemListOptions{
					Pictures: &pb.PictureListOptions{Status: pb.PictureStatus_PICTURE_STATUS_ACCEPTED},
					TypeId:   pb.PictureItemType_PICTURE_ITEM_CONTENT,
				},
			},
			TypeId: pb.ItemType_ITEM_TYPE_PERSON,
		},
		Order: pb.ItemsRequest_NAME,
		Page:  1,
	})
	require.NoError(t, err)
	require.NotEmpty(t, res2.GetItems())
	require.NotEmpty(t, res2.GetItems()[0].GetPreviewPictures())
	require.EqualValues(t, 1, res2.GetItems()[0].GetPreviewPictures().GetTotalPictures())

	previewPicture := res2.GetItems()[0].GetPreviewPictures().GetPictures()[0]
	require.Equal(t, pictureID, previewPicture.GetPicture().GetId())
	// The thumbnail must be extracted for an anonymous caller too - it is what the catalogue and
	// its server-rendered pages actually display.
	require.NotEmpty(t, previewPicture.GetPicture().GetThumbMedium().GetSrc())
}

func TestCutawayAuthorsWithPreviewPictures(t *testing.T) {
	t.Parallel()

	cfg := cnt.Config()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	ctx := t.Context()

	client := pb.NewItemsClient(conn)
	picturesClient := pb.NewPicturesClient(conn)

	// admin
	_, adminToken := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		adminUsername,
		adminPassword,
	)

	random := newFixtureRand()
	randomInt := random.Int()

	personName := fmt.Sprintf("Person-%d", randomInt)
	personID := createItem(t, &pb.Item{
		Name:       personName,
		IsGroup:    false,
		ItemTypeId: pb.ItemType_ITEM_TYPE_PERSON,
	})

	vehicleName := fmt.Sprintf("Vehicle-%d", randomInt)
	vehicleID := createItem(t, &pb.Item{
		Name:       vehicleName,
		IsGroup:    false,
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	pictureID := createPicture(t, "../testdata/images/test.jpg", pictureshttp.PicturePostForm{
		ItemID:        vehicleID,
		PerspectiveID: schema.PerspectiveCutaway,
	}, adminToken)

	_, err = picturesClient.UpdatePicture(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.UpdatePictureRequest{
			Picture: &pb.Picture{
				Id:     pictureID,
				Status: pb.PictureStatus_PICTURE_STATUS_ACCEPTED,
			},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"status"}},
		},
	)
	require.NoError(t, err)

	_, err = picturesClient.CreatePictureItem(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.CreatePictureItemRequest{
			PictureId: pictureID,
			ItemId:    personID,
			Type:      pb.PictureItemType_PICTURE_ITEM_AUTHOR,
		},
	)
	require.NoError(t, err)

	res2, err := client.List(ctx, &pb.ItemsRequest{
		Fields: &pb.ItemFields{
			Description: true,
			HasText:     true,
			NameDefault: true,
			NameHtml:    true,
			PreviewPictures: &pb.PreviewPicturesRequest{
				OnlyExactlyPictures: true,
				Pictures: &pb.PicturesRequest{
					Options: &pb.PictureListOptions{
						PictureItem: &pb.PictureItemListOptions{
							PictureItemByPictureId: &pb.PictureItemListOptions{
								PerspectiveId: schema.PerspectiveCutaway,
							},
							TypeId: pb.PictureItemType_PICTURE_ITEM_AUTHOR,
						},
						Status: pb.PictureStatus_PICTURE_STATUS_ACCEPTED,
					},
				},
			},
		},
		Language: schema.EnglishLanguageCode,
		Limit:    12,
		Options: &pb.ItemListOptions{
			Id: personID,
			PictureItems: &pb.PictureItemListOptions{
				Pictures: &pb.PictureListOptions{
					PictureItem: &pb.PictureItemListOptions{PerspectiveId: schema.PerspectiveCutaway},
					Status:      pb.PictureStatus_PICTURE_STATUS_ACCEPTED,
				},
				TypeId: pb.PictureItemType_PICTURE_ITEM_AUTHOR,
			},
			TypeId: pb.ItemType_ITEM_TYPE_PERSON,
		},
		Order: pb.ItemsRequest_AGE,
	})
	require.NoError(t, err)
	require.NotEmpty(t, res2.GetItems())
	require.NotEmpty(t, res2.GetItems()[0].GetPreviewPictures())
	require.EqualValues(t, 1, res2.GetItems()[0].GetPreviewPictures().GetTotalPictures())
	require.Equal(
		t,
		pictureID,
		res2.GetItems()[0].GetPreviewPictures().GetPictures()[0].GetPicture().GetId(),
	)
}

func TestItemOfDayPicture(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	client := pb.NewItemsClient(conn)
	kc := cnt.Keycloak()
	cfg := cnt.Config()

	// admin
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	random := newFixtureRand()
	randomInt := random.Int()

	vehicleName := fmt.Sprintf("Vehicle-%d", randomInt)
	vehicleID := createItem(t, &pb.Item{
		Name:       vehicleName,
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	pictureID := addPicture(t, "../testdata/images/test.jpg",
		pictureshttp.PicturePostForm{ItemID: vehicleID, PerspectiveID: schema.PerspectiveFrontStrict},
		pb.PictureStatus_PICTURE_STATUS_ACCEPTED, adminToken.AccessToken)

	secondID := addPicture(t, "../testdata/images/test.jpg",
		pictureshttp.PicturePostForm{ItemID: vehicleID, PerspectiveID: schema.PerspectiveFrontStrict},
		pb.PictureStatus_PICTURE_STATUS_ACCEPTED, adminToken.AccessToken)

	require.Less(t, pictureID, secondID)

	// Exercise perspective selection directly: the fallback by resolution could mask a missing vote summary.
	db, err := cnt.GoquDB(ctx)
	require.NoError(t, err)

	var groupID int32

	found, err := db.From(schema.PerspectiveGroupPerspectiveTable).
		Select(schema.PerspectiveGroupPerspectiveTableGroupIDCol).
		Where(schema.PerspectiveGroupPerspectiveTablePerspectiveIDCol.Eq(schema.PerspectiveFrontStrict)).
		Limit(1).ScanValContext(ctx, &groupID)
	require.NoError(t, err)
	require.True(t, found)

	repo, err := cnt.PicturesRepository(ctx)
	require.NoError(t, err)
	selected, err := repo.Picture(ctx, &query.PictureListOptions{
		Status: schema.PictureStatusAccepted,
		PictureItem: &query.PictureItemListOptions{
			TypeID:                      schema.PictureItemTypeContent,
			ItemParentCacheAncestor:     &query.ItemParentCacheListOptions{ParentID: vehicleID},
			PerspectiveGroupPerspective: &query.PerspectiveGroupPerspectiveListOptions{GroupID: groupID},
		},
	}, nil, pictures.OrderByVotesAndPerspectivesGroupPerspectives)
	require.NoError(t, err)
	require.Equal(t, pictureID, selected.ID)

	res, err := client.Item(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.ItemRequest{
			Language: schema.RussianLanguageCode,
			Fields:   &pb.ItemFields{ItemOfDayPictures: true},
			Id:       vehicleID,
		},
	)
	require.NoError(t, err)
	require.NotEmpty(t, res)
	require.NotEmpty(t, res.GetItemOfDayPictures())
	require.NotEmpty(t, res.GetItemOfDayPictures()[0].GetThumb().GetSrc())

	_, err = db.Update(schema.PictureItemTable).Set(goqu.Record{
		schema.PictureItemTableTypeColName: schema.PictureItemTypeAuthor,
	}).Where(
		schema.PictureItemTablePictureIDCol.In(pictureID, secondID),
		schema.PictureItemTableItemIDCol.Eq(vehicleID),
	).Executor().ExecContext(ctx)
	require.NoError(t, err)

	res, err = client.Item(ctx, &pb.ItemRequest{
		Language: schema.RussianLanguageCode,
		Fields:   &pb.ItemFields{ItemOfDayPictures: true},
		Id:       vehicleID,
	})
	require.NoError(t, err)
	require.Empty(t, res.GetItemOfDayPictures())
}

func TestGetTopSpecsContributions(t *testing.T) {
	t.Parallel()

	client := pb.NewItemsClient(conn)
	attsClient := pb.NewAttrsClient(conn)
	ctx := t.Context()
	cfg := cnt.Config()

	kc := cnt.Keycloak()
	token, err := kc.Login(ctx, keycloakClientID, "", cfg.Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)
	require.NotNil(t, token)

	itemID := createItem(t, &pb.Item{
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
		Name:       "Test",
		Body:       "E31",
		IsGroup:    true,
	})

	_, err = attsClient.SetUserValues(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
		&pb.AttrSetUserValuesRequest{
			Items: []*pb.AttrUserValue{
				{
					AttributeId: schema.FuelSupplySystemAttr,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:      pb.AttrAttributeType_LIST,
						Valid:     true,
						ListValue: []int64{25},
					},
				},
				{
					AttributeId: schema.EngineCylinderDiameter,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:    pb.AttrAttributeType_FLOAT,
						Valid:   true,
						IsEmpty: true,
					},
				},
				{
					AttributeId: schema.WidthAttr,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:    pb.AttrAttributeType_INTEGER,
						Valid:   true,
						IsEmpty: true,
					},
				},
				{
					AttributeId: schema.ABSAttr,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:    pb.AttrAttributeType_BOOLEAN,
						Valid:   true,
						IsEmpty: true,
					},
				},
				{
					AttributeId: schema.EngineTypeAttr,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:      pb.AttrAttributeType_TREE,
						Valid:     true,
						IsEmpty:   false,
						ListValue: []int64{105},
					},
				},
				{
					AttributeId: schema.EnginePlacementOrientationAttr,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:      pb.AttrAttributeType_LIST,
						Valid:     true,
						IsEmpty:   true,
						ListValue: []int64{},
					},
				},
				{
					AttributeId: schema.DriveUnitAttr,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:      pb.AttrAttributeType_LIST,
						Valid:     true,
						IsEmpty:   true,
						ListValue: []int64{},
					},
				},
				{
					AttributeId: schema.TurningDiameterAttr,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:       pb.AttrAttributeType_FLOAT,
						Valid:      true,
						FloatValue: 7.091,
					},
				},
				{
					AttributeId: schema.LengthAttr,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:     pb.AttrAttributeType_INTEGER,
						Valid:    true,
						IntValue: 6,
					},
				},
				{
					AttributeId: schema.FrontSuspensionTypeAttr,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:        pb.AttrAttributeType_STRING,
						Valid:       true,
						StringValue: "suspension test",
					},
				},
			},
		},
	)
	require.NoError(t, err)

	photo := pictureshttp.PicturePostForm{ItemID: itemID, PerspectiveID: schema.PerspectiveFrontStrict}
	createPicture(t, "../testdata/images/test.jpg", photo, token.AccessToken)
	accepted := addPicture(
		t,
		"../testdata/images/test.jpg",
		photo,
		pb.PictureStatus_PICTURE_STATUS_ACCEPTED,
		token.AccessToken,
	)

	request := &pb.TopSpecsContributionsRequest{Language: schema.RussianLanguageCode}
	signedIn, err := client.GetTopSpecsContributions(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken), request,
	)
	require.NoError(t, err)
	require.NotEmpty(t, signedIn.GetItems())

	for _, item := range signedIn.GetItems() {
		require.False(t, item.GetCanEditSpecs())
	}

	anonymous, err := client.GetTopSpecsContributions(ctx, request)
	require.NoError(t, err)
	require.True(t, proto.Equal(signedIn, anonymous))

	previewIDs := func(response *pb.TopSpecsContributions, count int32) []int64 {
		t.Helper()

		for _, car := range response.GetItems() {
			if car.GetId() != itemID {
				continue
			}

			previews := car.GetPreviewPictures()
			require.Equal(t, count, previews.GetTotalPictures())

			ids := make([]int64, 0)

			for _, slot := range previews.GetPictures() {
				if picture := slot.GetPicture(); picture != nil {
					ids = append(ids, picture.GetId())
				}
			}

			return ids
		}

		t.Fatal("vehicle missing from contributions")

		return nil
	}
	require.Equal(t, []int64{accepted}, previewIDs(anonymous, 1))

	// Simulate an older fill completing after the moderation transaction commits.
	cache, err := cnt.Redis()
	require.NoError(t, err)
	oldData, err := proto.Marshal(anonymous)
	require.NoError(t, err)

	generation, _, _, err := topspecscache.Load(ctx, cache, request.GetLanguage())
	require.NoError(t, err)

	_, err = pb.NewPicturesClient(conn).UpdatePicture(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
		&pb.UpdatePictureRequest{
			Picture:    &pb.Picture{Id: accepted, Status: pb.PictureStatus_PICTURE_STATUS_INBOX},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"status"}},
		},
	)
	require.NoError(t, err)

	require.NoError(t, topspecscache.Store(ctx, cache, generation, request.GetLanguage(), oldData))

	router, err := cnt.PublicRouter(ctx)
	require.NoError(t, err)

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequestWithContext(ctx, http.MethodGet,
		"/api/v3/catalogue/top-specification-contributions?language=ru", nil))
	require.Equal(t, http.StatusOK, recorder.Code)

	var refreshed pb.TopSpecsContributions
	require.NoError(t, protojson.Unmarshal(recorder.Body.Bytes(), &refreshed))
	require.Empty(t, previewIDs(&refreshed, 0))
}

func TestVehiclesOnEnginesMerge(t *testing.T) {
	t.Parallel()

	client := pb.NewItemsClient(conn)
	ctx := t.Context()
	cfg := cnt.Config()
	kc := cnt.Keycloak()
	token, err := kc.Login(ctx, keycloakClientID, "", cfg.Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)
	require.NotNil(t, token)

	itemID := createItem(t, &pb.Item{
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
		Name:       "5 Series",
		Body:       "",
		IsGroup:    true,
	})

	childID := createItem(t, &pb.Item{
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
		Name:       "5 Series",
		Body:       "E31",
		IsGroup:    true,
	})

	_, err = client.CreateItemParent(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
		&pb.ItemParent{
			ItemId: childID, ParentId: itemID, Catname: "vehicle1",
		},
	)
	require.NoError(t, err)

	random := newFixtureRand()
	randomInt := random.Int()

	engineName := fmt.Sprintf("Peugeot-%d-Engine", randomInt)
	engineID := createItem(t, &pb.Item{
		Name:       engineName,
		IsGroup:    true,
		ItemTypeId: pb.ItemType_ITEM_TYPE_ENGINE,
	})

	_, err = client.UpdateItem(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
		&pb.UpdateItemRequest{
			Item: &pb.Item{
				Id:            itemID,
				EngineItemId:  engineID,
				EngineInherit: false,
			},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"engine_item_id", "engine_inherit"}},
		},
	)
	require.NoError(t, err)

	res, err := client.Item(ctx, &pb.ItemRequest{
		Id: itemID,
	})
	require.NoError(t, err)
	require.Equal(t, engineID, res.GetEngineItemId())

	_, err = client.UpdateItem(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
		&pb.UpdateItemRequest{
			Item: &pb.Item{
				Id:            childID,
				EngineItemId:  engineID,
				EngineInherit: false,
			},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"engine_item_id", "engine_inherit"}},
		},
	)
	require.NoError(t, err)

	res, err = client.Item(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
		&pb.ItemRequest{
			Id: engineID,
			Fields: &pb.ItemFields{
				EngineVehicles:      &pb.ItemsRequest{},
				EngineVehiclesCount: true,
			},
			Language: schema.EnglishLanguageCode,
		},
	)
	require.NoError(t, err)
	require.Len(t, res.GetEngineVehicles(), 1)
	require.EqualValues(t, 2, res.GetEngineVehiclesCount())

	for i := range 10 {
		childChildID := createItem(t, &pb.Item{
			ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
			Name:       "5 Series",
			Body:       fmt.Sprintf("E31-%d", i),
			IsGroup:    false,
		})

		_, err = client.CreateItemParent(
			metadata.AppendToOutgoingContext(
				ctx,
				authn.AuthorizationHeader,
				bearerPrefix+token.AccessToken,
			),
			&pb.ItemParent{
				ItemId: childChildID, ParentId: childID, Catname: fmt.Sprintf("vehicle-%d", i),
			},
		)
		require.NoError(t, err)

		_, err = client.UpdateItem(
			metadata.AppendToOutgoingContext(
				ctx,
				authn.AuthorizationHeader,
				bearerPrefix+token.AccessToken,
			),
			&pb.UpdateItemRequest{
				Item: &pb.Item{
					Id:            childChildID,
					EngineItemId:  engineID,
					EngineInherit: false,
				},
				UpdateMask: &fieldmaskpb.FieldMask{
					Paths: []string{"engine_item_id", "engine_inherit"},
				},
			},
		)
		require.NoError(t, err)
	}

	res, err = client.Item(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
		&pb.ItemRequest{
			Id: engineID,
			Fields: &pb.ItemFields{
				EngineVehicles:      &pb.ItemsRequest{},
				EngineVehiclesCount: true,
			},
			Language: schema.EnglishLanguageCode,
		},
	)
	require.NoError(t, err)
	require.Len(t, res.GetEngineVehicles(), 1)
	require.EqualValues(t, 12, res.GetEngineVehiclesCount())
}

func TestBrandSectionLanguageName(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	cfg := cnt.Config()
	client := pb.NewItemsClient(conn)

	// admin
	kc := cnt.Keycloak()
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	random := newFixtureRand()
	randomInt := random.Int()

	brandID := createItem(t, &pb.Item{
		Name:       fmt.Sprintf("brand-%d", random.Int()),
		IsGroup:    true,
		ItemTypeId: pb.ItemType_ITEM_TYPE_BRAND,
		Catname:    fmt.Sprintf("brand-%d", randomInt),
	})

	vehicleID := createItem(t, &pb.Item{
		Name:       fmt.Sprintf("vehicle-%d", random.Int()),
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	_, err = client.CreateItemParent(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.ItemParent{
			ItemId: vehicleID, ParentId: brandID, Catname: "vehicle1",
		},
	)
	require.NoError(t, err)

	_, err = client.SetItemParentLanguage(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.ItemParentLanguage{
			ItemId:   vehicleID,
			ParentId: brandID,
			Language: schema.RussianLanguageCode,
			Name:     "Azazaza",
		},
	)
	require.NoError(t, err)

	_, err = client.SetItemParentLanguage(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.ItemParentLanguage{
			ItemId:   vehicleID,
			ParentId: brandID,
			Language: schema.EnglishLanguageCode,
			Name:     "Custom name",
		},
	)
	require.NoError(t, err)

	_, err = client.CreateItemVehicleType(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.ItemVehicleType{
			ItemId:        vehicleID,
			VehicleTypeId: 19,
		},
	)
	require.NoError(t, err)

	res, err := client.GetBrandSections(
		ctx,
		&pb.GetBrandSectionsRequest{Language: schema.EnglishLanguageCode, ItemId: brandID},
	)
	require.NoError(t, err)
	require.NotEmpty(t, res.GetSections()[2].GetGroups())
	require.Equal(t, "Custom name", res.GetSections()[2].GetGroups()[0].GetName())
}

func TestAlpha(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	cfg := cnt.Config()
	client := pb.NewItemsClient(conn)

	// admin
	kc := cnt.Keycloak()
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	_, err = client.GetAlpha(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&emptypb.Empty{},
	)
	require.NoError(t, err)
}

func TestUpdateItemName(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	cfg := cnt.Config()
	client := pb.NewItemsClient(conn)
	random := newFixtureRand()
	randomInt := random.Int()

	// admin
	kc := cnt.Keycloak()
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	apiCtx := metadata.AppendToOutgoingContext(
		ctx,
		authn.AuthorizationHeader,
		bearerPrefix+adminToken.AccessToken,
	)

	name := fmt.Sprintf("vehicle-%d", randomInt)
	newName := fmt.Sprintf("vehicle-%d-2", randomInt)

	itemID := createItem(t, &pb.Item{
		Name:       name,
		Body:       "Body",
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	item, err := client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.Equal(t, name, item.GetName())
	require.Equal(t, "Body", item.GetBody())

	_, err = client.UpdateItem(apiCtx, &pb.UpdateItemRequest{
		Item: &pb.Item{
			Id:   itemID,
			Name: newName,
			Body: "IgnoreMe",
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}},
	})
	require.NoError(t, err)

	item, err = client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.Equal(t, newName, item.GetName())
	require.Equal(t, "Body", item.GetBody())
}

// Regression test for a latitude/longitude axis swap: goautowp.ru/wheelsage.org once stored
// item_point with X=latitude, Y=longitude (backwards from the PostGIS/WKT standard), while
// pictures.point used the correct X=longitude, Y=latitude convention throughout. Every pair below
// uses distinct, non-zero latitude and longitude values so a swap flips which assertion fails,
// instead of silently passing on symmetric or zero coordinates.
func TestUpdateItemLocationAxisOrder(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	cfg := cnt.Config()
	client := pb.NewItemsClient(conn)
	random := newFixtureRand()
	randomInt := random.Int()

	kc := cnt.Keycloak()
	adminToken, err := kc.Login(ctx, keycloakClientID, "", cfg.Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	apiCtx := metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken.AccessToken)

	itemID := createItem(t, &pb.Item{
		Name:       fmt.Sprintf("factory-%d", randomInt),
		ItemTypeId: pb.ItemType_ITEM_TYPE_FACTORY,
	})

	testCases := []struct {
		latitude  float64
		longitude float64
	}{
		{latitude: 0, longitude: 0},
		{latitude: 10, longitude: 0},
		{latitude: 0, longitude: 10},
		{latitude: -10, longitude: 20},
		// Moscow: a swap would put the point in the ocean south of Ghana, in either direction.
		{latitude: 55.7520, longitude: 37.6175},
	}

	for _, testCase := range testCases {
		_, err = client.UpdateItem(apiCtx, &pb.UpdateItemRequest{
			Item: &pb.Item{
				Id: itemID,
				Location: &latlng.LatLng{
					Latitude:  testCase.latitude,
					Longitude: testCase.longitude,
				},
			},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"location"}},
		})
		require.NoError(t, err)

		item, err := client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Location: true}})
		require.NoError(t, err)
		require.NotNil(t, item.GetLocation())
		require.InDelta(t, testCase.latitude, item.GetLocation().GetLatitude(), 0.0001)
		require.InDelta(t, testCase.longitude, item.GetLocation().GetLongitude(), 0.0001)
	}

	_, err = client.UpdateItem(apiCtx, &pb.UpdateItemRequest{
		Item:       &pb.Item{Id: itemID},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"location"}},
	})
	require.NoError(t, err)

	item, err := client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Location: true}})
	require.NoError(t, err)
	require.Nil(t, item.GetLocation())
}

func TestUpdateItemInvalidLocation(t *testing.T) {
	t.Parallel()
	ctx := hierarchyAdmin(t)
	client := pb.NewItemsClient(conn)

	id := createItem(t, &pb.Item{Name: "Museum location", ItemTypeId: pb.ItemType_ITEM_TYPE_MUSEUM})
	for _, point := range []*latlng.LatLng{
		{Latitude: 91}, {Longitude: -181}, {Latitude: math.NaN()}, {Longitude: math.Inf(1)},
	} {
		_, err := client.UpdateItem(ctx, &pb.UpdateItemRequest{
			Item:       &pb.Item{Id: id, Location: point},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"location"}},
		})
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}
}

func TestUpdateItemBody(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	cfg := cnt.Config()
	client := pb.NewItemsClient(conn)
	random := newFixtureRand()
	randomInt := random.Int()

	// admin
	kc := cnt.Keycloak()
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	apiCtx := metadata.AppendToOutgoingContext(
		ctx,
		authn.AuthorizationHeader,
		bearerPrefix+adminToken.AccessToken,
	)

	name := fmt.Sprintf("vehicle-%d", randomInt)
	body := "Body"
	newBody := "New Body"

	itemID := createItem(t, &pb.Item{
		Name:       name,
		Body:       body,
		BeginYear:  2000,
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	item, err := client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.Equal(t, name, item.GetName())
	require.Equal(t, body, item.GetBody())

	_, err = client.UpdateItem(apiCtx, &pb.UpdateItemRequest{
		Item: &pb.Item{
			Id:        itemID,
			Body:      newBody,
			BeginYear: 2001,
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"body"}},
	})
	require.NoError(t, err)

	item, err = client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.Equal(t, newBody, item.GetBody())
	require.EqualValues(t, 2000, item.GetBeginYear())
}

func TestUpdateItemBeginYear(t *testing.T) { //nolint:dupl // Exercise each update mask independently.
	t.Parallel()

	ctx := t.Context()
	cfg := cnt.Config()
	client := pb.NewItemsClient(conn)
	random := newFixtureRand()
	randomInt := random.Int()

	// admin
	kc := cnt.Keycloak()
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	apiCtx := metadata.AppendToOutgoingContext(
		ctx,
		authn.AuthorizationHeader,
		bearerPrefix+adminToken.AccessToken,
	)

	name := fmt.Sprintf("vehicle-%d", randomInt)

	const (
		beginYear    = 2000
		newBeginYear = 2001
	)

	itemID := createItem(t, &pb.Item{
		Name:       name,
		BeginYear:  beginYear,
		EndYear:    2000,
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	item, err := client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.Equal(t, name, item.GetName())
	require.EqualValues(t, beginYear, item.GetBeginYear())

	_, err = client.UpdateItem(apiCtx, &pb.UpdateItemRequest{
		Item: &pb.Item{
			Id:        itemID,
			BeginYear: newBeginYear,
			EndYear:   2001,
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"begin_year"}},
	})
	require.NoError(t, err)

	item, err = client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.EqualValues(t, newBeginYear, item.GetBeginYear())
	require.EqualValues(t, 2000, item.GetEndYear())
}

func TestUpdateItemEndYear(t *testing.T) { //nolint:dupl // Exercise each update mask independently.
	t.Parallel()

	ctx := t.Context()
	cfg := cnt.Config()
	client := pb.NewItemsClient(conn)
	random := newFixtureRand()
	randomInt := random.Int()

	// admin
	kc := cnt.Keycloak()
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	apiCtx := metadata.AppendToOutgoingContext(
		ctx,
		authn.AuthorizationHeader,
		bearerPrefix+adminToken.AccessToken,
	)

	name := fmt.Sprintf("vehicle-%d", randomInt)

	const (
		endYear    = 2000
		newEndYear = 2001
	)

	itemID := createItem(t, &pb.Item{
		Name:           name,
		EndYear:        endYear,
		BeginModelYear: 2000,
		ItemTypeId:     pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	item, err := client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.Equal(t, name, item.GetName())
	require.EqualValues(t, endYear, item.GetEndYear())

	_, err = client.UpdateItem(apiCtx, &pb.UpdateItemRequest{
		Item: &pb.Item{
			Id:             itemID,
			EndYear:        newEndYear,
			BeginModelYear: 2001,
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"end_year"}},
	})
	require.NoError(t, err)

	item, err = client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.EqualValues(t, newEndYear, item.GetEndYear())
	require.EqualValues(t, 2000, item.GetBeginModelYear())
}

func TestUpdateItemBeginModelYear(t *testing.T) { //nolint:dupl // Exercise each update mask independently.
	t.Parallel()

	ctx := t.Context()
	cfg := cnt.Config()
	client := pb.NewItemsClient(conn)
	random := newFixtureRand()
	randomInt := random.Int()

	// admin
	kc := cnt.Keycloak()
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	apiCtx := metadata.AppendToOutgoingContext(
		ctx,
		authn.AuthorizationHeader,
		bearerPrefix+adminToken.AccessToken,
	)

	name := fmt.Sprintf("vehicle-%d", randomInt)

	const (
		beginModelYear    = 2000
		newBeginModelYear = 2001
	)

	itemID := createItem(t, &pb.Item{
		Name:           name,
		BeginModelYear: beginModelYear,
		EndModelYear:   2000,
		ItemTypeId:     pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	item, err := client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.Equal(t, name, item.GetName())
	require.EqualValues(t, beginModelYear, item.GetBeginModelYear())

	_, err = client.UpdateItem(apiCtx, &pb.UpdateItemRequest{
		Item: &pb.Item{
			Id:             itemID,
			BeginModelYear: newBeginModelYear,
			EndModelYear:   2001,
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"begin_model_year"}},
	})
	require.NoError(t, err)

	item, err = client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.EqualValues(t, newBeginModelYear, item.GetBeginModelYear())
	require.EqualValues(t, 2000, item.GetEndModelYear())
}

func TestUpdateItemEndModelYear(t *testing.T) { //nolint:dupl // Exercise each update mask independently.
	t.Parallel()

	ctx := t.Context()
	cfg := cnt.Config()
	client := pb.NewItemsClient(conn)
	random := newFixtureRand()
	randomInt := random.Int()

	// admin
	kc := cnt.Keycloak()
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	apiCtx := metadata.AppendToOutgoingContext(
		ctx,
		authn.AuthorizationHeader,
		bearerPrefix+adminToken.AccessToken,
	)

	name := fmt.Sprintf("vehicle-%d", randomInt)

	const (
		endModelYear    = 2000
		newEndModelYear = 2001
	)

	itemID := createItem(t, &pb.Item{
		Name:         name,
		EndModelYear: endModelYear,
		BeginMonth:   1,
		ItemTypeId:   pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	item, err := client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.Equal(t, name, item.GetName())
	require.EqualValues(t, endModelYear, item.GetEndModelYear())

	_, err = client.UpdateItem(apiCtx, &pb.UpdateItemRequest{
		Item: &pb.Item{
			Id:           itemID,
			EndModelYear: newEndModelYear,
			BeginMonth:   3,
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"end_model_year"}},
	})
	require.NoError(t, err)

	item, err = client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.EqualValues(t, newEndModelYear, item.GetEndModelYear())
	require.EqualValues(t, 1, item.GetBeginMonth())
}

func TestUpdateItemBeginMonth(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	cfg := cnt.Config()
	client := pb.NewItemsClient(conn)
	random := newFixtureRand()
	randomInt := random.Int()

	// admin
	kc := cnt.Keycloak()
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	apiCtx := metadata.AppendToOutgoingContext(
		ctx,
		authn.AuthorizationHeader,
		bearerPrefix+adminToken.AccessToken,
	)

	name := fmt.Sprintf("vehicle-%d", randomInt)

	const (
		beginMonth    = time.January
		newBeginMonth = time.May
	)

	itemID := createItem(t, &pb.Item{
		Name:       name,
		BeginMonth: int32(beginMonth),
		EndMonth:   int32(time.February),
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	item, err := client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.Equal(t, name, item.GetName())
	require.EqualValues(t, beginMonth, item.GetBeginMonth())

	_, err = client.UpdateItem(apiCtx, &pb.UpdateItemRequest{
		Item: &pb.Item{
			Id:         itemID,
			BeginMonth: int32(newBeginMonth),
			EndMonth:   int32(time.December),
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"begin_month"}},
	})
	require.NoError(t, err)

	item, err = client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.EqualValues(t, newBeginMonth, item.GetBeginMonth())
	require.EqualValues(t, time.February, item.GetEndMonth())
}

func TestUpdateItemEndMonth(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	cfg := cnt.Config()
	client := pb.NewItemsClient(conn)
	random := newFixtureRand()
	randomInt := random.Int()

	// admin
	kc := cnt.Keycloak()
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	apiCtx := metadata.AppendToOutgoingContext(
		ctx,
		authn.AuthorizationHeader,
		bearerPrefix+adminToken.AccessToken,
	)

	name := fmt.Sprintf("vehicle-%d", randomInt)

	const (
		endMonth    = time.January
		newEndMonth = time.May
	)

	itemID := createItem(t, &pb.Item{
		Name:                   name,
		EndMonth:               int32(endMonth),
		BeginModelYearFraction: "¼",
		ItemTypeId:             pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	item, err := client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.Equal(t, name, item.GetName())
	require.EqualValues(t, endMonth, item.GetEndMonth())

	_, err = client.UpdateItem(apiCtx, &pb.UpdateItemRequest{
		Item: &pb.Item{
			Id:                     itemID,
			EndMonth:               int32(newEndMonth),
			BeginModelYearFraction: "½",
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"end_month"}},
	})
	require.NoError(t, err)

	item, err = client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.EqualValues(t, newEndMonth, item.GetEndMonth())
	require.Equal(t, "¼", item.GetBeginModelYearFraction())
}

func TestUpdateItemBeginModelYearFraction(t *testing.T) { //nolint:dupl // Exercise each update mask independently.
	t.Parallel()

	ctx := t.Context()
	cfg := cnt.Config()
	client := pb.NewItemsClient(conn)
	random := newFixtureRand()
	randomInt := random.Int()

	// admin
	kc := cnt.Keycloak()
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	apiCtx := metadata.AppendToOutgoingContext(
		ctx,
		authn.AuthorizationHeader,
		bearerPrefix+adminToken.AccessToken,
	)

	name := fmt.Sprintf("vehicle-%d", randomInt)

	const (
		beginModelYearFraction    = "¼"
		newBeginModelYearFraction = "½"
	)

	itemID := createItem(t, &pb.Item{
		Name:                   name,
		BeginModelYearFraction: beginModelYearFraction,
		EndModelYearFraction:   "¼",
		ItemTypeId:             pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	item, err := client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.Equal(t, name, item.GetName())
	require.Equal(t, beginModelYearFraction, item.GetBeginModelYearFraction())

	_, err = client.UpdateItem(apiCtx, &pb.UpdateItemRequest{
		Item: &pb.Item{
			Id:                     itemID,
			BeginModelYearFraction: newBeginModelYearFraction,
			EndModelYearFraction:   "½",
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"begin_model_year_fraction"}},
	})
	require.NoError(t, err)

	item, err = client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.Equal(t, newBeginModelYearFraction, item.GetBeginModelYearFraction())
	require.Equal(t, "¼", item.GetEndModelYearFraction())
}

func TestUpdateItemEndModelYearFraction(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	cfg := cnt.Config()
	client := pb.NewItemsClient(conn)
	random := newFixtureRand()
	randomInt := random.Int()

	// admin
	kc := cnt.Keycloak()
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	apiCtx := metadata.AppendToOutgoingContext(
		ctx,
		authn.AuthorizationHeader,
		bearerPrefix+adminToken.AccessToken,
	)

	name := fmt.Sprintf("vehicle-%d", randomInt)

	const (
		endModelYearFraction    = "¼"
		newEndModelYearFraction = "½"
	)

	itemID := createItem(t, &pb.Item{
		Name:                 name,
		EndModelYearFraction: endModelYearFraction,
		SpecId:               schema.SpecIDWorldwide,
		ItemTypeId:           pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	item, err := client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.Equal(t, name, item.GetName())
	require.Equal(t, endModelYearFraction, item.GetEndModelYearFraction())

	_, err = client.UpdateItem(apiCtx, &pb.UpdateItemRequest{
		Item: &pb.Item{
			Id:                   itemID,
			EndModelYearFraction: newEndModelYearFraction,
			SpecId:               schema.SpecIDNorthAmerica,
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"end_model_year_fraction"}},
	})
	require.NoError(t, err)

	item, err = client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.Equal(t, newEndModelYearFraction, item.GetEndModelYearFraction())
	require.EqualValues(t, schema.SpecIDWorldwide, item.GetSpecId())
}

func TestUpdateItemSpecID(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	cfg := cnt.Config()
	client := pb.NewItemsClient(conn)
	random := newFixtureRand()
	randomInt := random.Int()

	// admin
	kc := cnt.Keycloak()
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	apiCtx := metadata.AppendToOutgoingContext(
		ctx,
		authn.AuthorizationHeader,
		bearerPrefix+adminToken.AccessToken,
	)

	name := fmt.Sprintf("vehicle-%d", randomInt)

	const (
		specID    = schema.SpecIDWorldwide
		newSpecID = schema.SpecIDNorthAmerica
	)

	itemID := createItem(t, &pb.Item{
		Name:       name,
		SpecId:     specID,
		IsConcept:  true,
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	item, err := client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.Equal(t, name, item.GetName())
	require.EqualValues(t, specID, item.GetSpecId())

	_, err = client.UpdateItem(apiCtx, &pb.UpdateItemRequest{
		Item: &pb.Item{
			Id:        itemID,
			SpecId:    newSpecID,
			IsConcept: false,
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"spec_id"}},
	})
	require.NoError(t, err)

	item, err = client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.EqualValues(t, newSpecID, item.GetSpecId())
	require.True(t, item.GetIsConcept())
}

func TestUpdateItemIsConcept(t *testing.T) { //nolint:dupl // Exercise each update mask independently.
	t.Parallel()

	ctx := t.Context()
	cfg := cnt.Config()
	client := pb.NewItemsClient(conn)
	random := newFixtureRand()
	randomInt := random.Int()

	// admin
	kc := cnt.Keycloak()
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	apiCtx := metadata.AppendToOutgoingContext(
		ctx,
		authn.AuthorizationHeader,
		bearerPrefix+adminToken.AccessToken,
	)

	name := fmt.Sprintf("vehicle-%d", randomInt)

	const (
		isConcept    = true
		newIsConcept = false
	)

	itemID := createItem(t, &pb.Item{
		Name:        name,
		IsConcept:   isConcept,
		SpecInherit: true,
		ItemTypeId:  pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	item, err := client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.Equal(t, name, item.GetName())
	require.Equal(t, isConcept, item.GetIsConcept())

	_, err = client.UpdateItem(apiCtx, &pb.UpdateItemRequest{
		Item: &pb.Item{
			Id:          itemID,
			IsConcept:   newIsConcept,
			SpecInherit: false,
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"is_concept"}},
	})
	require.NoError(t, err)

	item, err = client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.Equal(t, newIsConcept, item.GetIsConcept())
	require.True(t, item.GetSpecInherit())
}

func TestUpdateItemSpecInherit(t *testing.T) { //nolint:dupl // Exercise each update mask independently.
	t.Parallel()

	ctx := t.Context()
	cfg := cnt.Config()
	client := pb.NewItemsClient(conn)
	random := newFixtureRand()
	randomInt := random.Int()

	// admin
	kc := cnt.Keycloak()
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	apiCtx := metadata.AppendToOutgoingContext(
		ctx,
		authn.AuthorizationHeader,
		bearerPrefix+adminToken.AccessToken,
	)

	name := fmt.Sprintf("vehicle-%d", randomInt)

	const (
		specInherit    = true
		newSpecInherit = false
	)

	itemID := createItem(t, &pb.Item{
		Name:             name,
		SpecInherit:      specInherit,
		IsConceptInherit: true,
		ItemTypeId:       pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	item, err := client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.Equal(t, name, item.GetName())
	require.Equal(t, specInherit, item.GetSpecInherit())

	_, err = client.UpdateItem(apiCtx, &pb.UpdateItemRequest{
		Item: &pb.Item{
			Id:               itemID,
			SpecInherit:      newSpecInherit,
			IsConceptInherit: false,
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"spec_inherit"}},
	})
	require.NoError(t, err)

	item, err = client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.Equal(t, newSpecInherit, item.GetSpecInherit())
	require.True(t, item.GetIsConceptInherit())
}

func TestUpdateItemIsConceptInherit(t *testing.T) { //nolint:dupl // Exercise each update mask independently.
	t.Parallel()

	ctx := t.Context()
	cfg := cnt.Config()
	client := pb.NewItemsClient(conn)
	random := newFixtureRand()
	randomInt := random.Int()

	// admin
	kc := cnt.Keycloak()
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	apiCtx := metadata.AppendToOutgoingContext(
		ctx,
		authn.AuthorizationHeader,
		bearerPrefix+adminToken.AccessToken,
	)

	name := fmt.Sprintf("vehicle-%d", randomInt)

	const (
		isConceptInherit    = true
		newIsConceptInherit = false
	)

	itemID := createItem(t, &pb.Item{
		Name:             name,
		IsConceptInherit: isConceptInherit,
		IsGroup:          true,
		ItemTypeId:       pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	item, err := client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.Equal(t, name, item.GetName())
	require.Equal(t, isConceptInherit, item.GetIsConceptInherit())

	_, err = client.UpdateItem(apiCtx, &pb.UpdateItemRequest{
		Item: &pb.Item{
			Id:               itemID,
			IsConceptInherit: newIsConceptInherit,
			IsGroup:          false,
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"is_concept_inherit"}},
	})
	require.NoError(t, err)

	item, err = client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.Equal(t, newIsConceptInherit, item.GetIsConceptInherit())
	require.True(t, item.GetIsGroup())
}

func TestUpdateItemIsGroup(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	cfg := cnt.Config()
	client := pb.NewItemsClient(conn)
	random := newFixtureRand()
	randomInt := random.Int()

	// admin
	kc := cnt.Keycloak()
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	apiCtx := metadata.AppendToOutgoingContext(
		ctx,
		authn.AuthorizationHeader,
		bearerPrefix+adminToken.AccessToken,
	)

	name := fmt.Sprintf("vehicle-%d", randomInt)

	const (
		isGroup    = true
		newIsGroup = false
	)

	itemID := createItem(t, &pb.Item{
		Name:       name,
		IsGroup:    isGroup,
		Produced:   &wrapperspb.Int32Value{Value: 10},
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	item, err := client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.Equal(t, name, item.GetName())
	require.Equal(t, isGroup, item.GetIsGroup())

	_, err = client.UpdateItem(apiCtx, &pb.UpdateItemRequest{
		Item: &pb.Item{
			Id:       itemID,
			IsGroup:  newIsGroup,
			Produced: &wrapperspb.Int32Value{Value: 30},
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"is_group"}},
	})
	require.NoError(t, err)

	item, err = client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.Equal(t, newIsGroup, item.GetIsGroup())
	require.EqualValues(t, 10, item.GetProduced().GetValue())
}

func TestUpdateItemProduced(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	cfg := cnt.Config()
	client := pb.NewItemsClient(conn)
	random := newFixtureRand()
	randomInt := random.Int()

	// admin
	kc := cnt.Keycloak()
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	apiCtx := metadata.AppendToOutgoingContext(
		ctx,
		authn.AuthorizationHeader,
		bearerPrefix+adminToken.AccessToken,
	)

	name := fmt.Sprintf("vehicle-%d", randomInt)

	const (
		produced    = 10
		newProduced = 30
	)

	itemID := createItem(t, &pb.Item{
		Name:            name,
		Produced:        &wrapperspb.Int32Value{Value: produced},
		ProducedExactly: true,
		ItemTypeId:      pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	item, err := client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.Equal(t, name, item.GetName())
	require.EqualValues(t, produced, item.GetProduced().GetValue())

	_, err = client.UpdateItem(apiCtx, &pb.UpdateItemRequest{
		Item: &pb.Item{
			Id:              itemID,
			Produced:        &wrapperspb.Int32Value{Value: newProduced},
			ProducedExactly: false,
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"produced"}},
	})
	require.NoError(t, err)

	item, err = client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.EqualValues(t, newProduced, item.GetProduced().GetValue())
	require.True(t, item.GetProducedExactly())
}

func TestUpdateItemProducedExactly(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	cfg := cnt.Config()
	client := pb.NewItemsClient(conn)
	random := newFixtureRand()
	randomInt := random.Int()

	// admin
	kc := cnt.Keycloak()
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	apiCtx := metadata.AppendToOutgoingContext(
		ctx,
		authn.AuthorizationHeader,
		bearerPrefix+adminToken.AccessToken,
	)

	name := fmt.Sprintf("vehicle-%d", randomInt)

	const (
		producedExactly    = true
		newProducedExactly = false
	)

	itemID := createItem(t, &pb.Item{
		Name:            name,
		ProducedExactly: producedExactly,
		Today:           &wrapperspb.BoolValue{Value: true},
		ItemTypeId:      pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	item, err := client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.Equal(t, name, item.GetName())
	require.Equal(t, producedExactly, item.GetProducedExactly())

	_, err = client.UpdateItem(apiCtx, &pb.UpdateItemRequest{
		Item: &pb.Item{
			Id:              itemID,
			ProducedExactly: newProducedExactly,
			Today:           &wrapperspb.BoolValue{Value: false},
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"produced_exactly"}},
	})
	require.NoError(t, err)

	item, err = client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.Equal(t, newProducedExactly, item.GetProducedExactly())
	require.True(t, item.GetToday().GetValue())
}

func TestUpdateItemToday(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	cfg := cnt.Config()
	client := pb.NewItemsClient(conn)
	random := newFixtureRand()
	randomInt := random.Int()

	// admin
	kc := cnt.Keycloak()
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	apiCtx := metadata.AppendToOutgoingContext(
		ctx,
		authn.AuthorizationHeader,
		bearerPrefix+adminToken.AccessToken,
	)

	name := fmt.Sprintf("vehicle-%d", randomInt)
	catname := fmt.Sprintf("vehicle-%d", randomInt)

	const (
		today    = true
		newToday = false
	)

	itemID := createItem(t, &pb.Item{
		Name:       name,
		Today:      &wrapperspb.BoolValue{Value: today},
		Catname:    catname,
		ItemTypeId: pb.ItemType_ITEM_TYPE_BRAND,
	})

	item, err := client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.Equal(t, name, item.GetName())
	require.Equal(t, today, item.GetToday().GetValue())

	_, err = client.UpdateItem(apiCtx, &pb.UpdateItemRequest{
		Item: &pb.Item{
			Id:      itemID,
			Today:   &wrapperspb.BoolValue{Value: newToday},
			Catname: fmt.Sprintf("vehicle-%d-new", randomInt),
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"today"}},
	})
	require.NoError(t, err)

	item, err = client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.Equal(t, newToday, item.GetToday().GetValue())
	require.Equal(t, catname, item.GetCatname())
}

func TestUpdateItemCatname(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	cfg := cnt.Config()
	client := pb.NewItemsClient(conn)
	random := newFixtureRand()
	randomInt := random.Int()

	// admin
	kc := cnt.Keycloak()
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	apiCtx := metadata.AppendToOutgoingContext(
		ctx,
		authn.AuthorizationHeader,
		bearerPrefix+adminToken.AccessToken,
	)

	name := fmt.Sprintf("vehicle-%d", randomInt)
	catname := fmt.Sprintf("vehicle-%d", randomInt)
	newCatname := fmt.Sprintf("vehicle-%d-new", randomInt)

	itemID := createItem(t, &pb.Item{
		Name:       name,
		Catname:    catname,
		FullName:   "FullName",
		ItemTypeId: pb.ItemType_ITEM_TYPE_BRAND,
	})

	item, err := client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.Equal(t, name, item.GetName())
	require.Equal(t, catname, item.GetCatname())

	_, err = client.UpdateItem(apiCtx, &pb.UpdateItemRequest{
		Item: &pb.Item{
			Id:       itemID,
			Catname:  newCatname,
			FullName: "FullName New",
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"catname"}},
	})
	require.NoError(t, err)

	item, err = client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.Equal(t, newCatname, item.GetCatname())
	require.Equal(t, "FullName", item.GetFullName())
}

func TestUpdateItemFullname(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	cfg := cnt.Config()
	client := pb.NewItemsClient(conn)
	random := newFixtureRand()
	randomInt := random.Int()

	// admin
	kc := cnt.Keycloak()
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	apiCtx := metadata.AppendToOutgoingContext(
		ctx,
		authn.AuthorizationHeader,
		bearerPrefix+adminToken.AccessToken,
	)

	name := fmt.Sprintf("vehicle-%d", randomInt)

	itemID := createItem(t, &pb.Item{
		FullName:   "FullName",
		Catname:    fmt.Sprintf("vehicle-%d", randomInt),
		Name:       name,
		ItemTypeId: pb.ItemType_ITEM_TYPE_BRAND,
	})

	item, err := client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.Equal(t, name, item.GetName())
	require.Equal(t, "FullName", item.GetFullName())

	_, err = client.UpdateItem(apiCtx, &pb.UpdateItemRequest{
		Item: &pb.Item{
			Id:       itemID,
			FullName: "FullName New",
			Name:     "New name",
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"full_name"}},
	})
	require.NoError(t, err)

	item, err = client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.Equal(t, "FullName New", item.GetFullName())
	require.Equal(t, name, item.GetName())
}

func TestUpdateBeginOrderCache(t *testing.T) {
	t.Parallel()

	random := newFixtureRand()
	randomInt := random.Int()

	createItem(t, &pb.Item{
		Name:                   fmt.Sprintf("engine-%d", randomInt),
		ItemTypeId:             pb.ItemType_ITEM_TYPE_ENGINE,
		BeginModelYear:         1999,
		BeginModelYearFraction: "¼",
		EndModelYear:           2000,
		EndModelYearFraction:   "¼",
	})
}

func TestGetTree(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	cfg := cnt.Config()
	client := pb.NewItemsClient(conn)

	// admin
	kc := cnt.Keycloak()
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	apiCtx := metadata.AppendToOutgoingContext(
		ctx,
		authn.AuthorizationHeader,
		bearerPrefix+adminToken.AccessToken,
	)

	random := newFixtureRand()
	randomInt := random.Int()

	itemID := createItem(t, &pb.Item{
		Name:       fmt.Sprintf("person-%d", randomInt),
		ItemTypeId: pb.ItemType_ITEM_TYPE_PERSON,
		BeginYear:  1999,
		EndYear:    2000,
	})

	res, err := client.GetTree(apiCtx, &pb.GetTreeRequest{Id: itemID, Language: schema.EnglishLanguageCode})
	require.NoError(t, err)
	require.NotEmpty(t, res)
}

func TestCreatedBrandIsGroup(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	cfg := cnt.Config()
	client := pb.NewItemsClient(conn)

	// admin
	kc := cnt.Keycloak()
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	apiCtx := metadata.AppendToOutgoingContext(
		ctx,
		authn.AuthorizationHeader,
		bearerPrefix+adminToken.AccessToken,
	)

	random := newFixtureRand()
	randomInt := random.Int()

	itemID := createItem(t, &pb.Item{
		Name:       fmt.Sprintf("brand-%d", randomInt),
		Catname:    fmt.Sprintf("brand-%d", randomInt),
		ItemTypeId: pb.ItemType_ITEM_TYPE_BRAND,
	})

	res, err := client.Item(apiCtx, &pb.ItemRequest{Id: itemID, Language: schema.EnglishLanguageCode})
	require.NoError(t, err)
	require.NotEmpty(t, res)
	require.True(t, res.GetIsGroup())
}

func TestGetBrandVehicleTypes(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	client := pb.NewItemsClient(conn)
	admin := hierarchyAdmin(t)
	brandID := testutil.CreateItem(
		admin,
		t,
		client,
		&pb.Item{
			Name:       "Vehicle type filter",
			Catname:    fmt.Sprintf("vehicle-types-%d", newFixtureRand().Int()),
			ItemTypeId: pb.ItemType_ITEM_TYPE_BRAND,
		},
	)
	router, err := cnt.PublicRouter(ctx)
	require.NoError(t, err)

	get := func(id string) *httptest.ResponseRecorder {
		res := httptest.NewRecorder()
		path := "/api/v3/brands/" + id + "/vehicle-types"
		router.ServeHTTP(res, httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil))

		return res
	}

	id := strconv.FormatInt(brandID, 10)
	res := get(id)
	require.Equal(t, http.StatusOK, res.Code)

	var list pb.BrandVehicleTypeItems
	require.NoError(t, protojson.Unmarshal(res.Body.Bytes(), &list))
	require.Empty(t, list.GetItems())

	_, err = client.CreateItem(admin, &pb.CreateItemRequest{
		Item:     &pb.Item{Name: "Vehicle", ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE, BeginYear: 2001},
		ParentId: brandID, VehicleTypeIds: []int64{19},
	})
	require.NoError(t, err)

	requestID, err := util.Count32(brandID)
	require.NoError(t, err)

	types, err := client.GetBrandVehicleTypes(ctx, &pb.GetBrandVehicleTypesRequest{BrandId: requestID})
	require.NoError(t, err)
	require.Len(t, types.GetItems(), 1)

	res = get(id)
	require.Equal(t, http.StatusOK, res.Code)
	require.NoError(t, protojson.Unmarshal(res.Body.Bytes(), &list))
	require.True(t, proto.Equal(types, &list))
	require.Equal(t, http.StatusBadRequest, get("0").Code)
}

func TestGetSpecs(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	grpcClient := pb.NewItemsClient(conn)

	cfg := cnt.Config()

	kc := cnt.Keycloak()

	// tester
	testerToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		testUsername,
		testPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, testerToken)

	specs, err := grpcClient.GetSpecs(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+testerToken.AccessToken,
		),
		&emptypb.Empty{},
	)
	require.NoError(t, err)

	router, err := cnt.PublicRouter(ctx)
	require.NoError(t, err)

	res := httptest.NewRecorder()
	router.ServeHTTP(res, httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v3/items/specs", nil))
	require.Equal(t, http.StatusOK, res.Code)

	var tree pb.SpecsItems
	require.NoError(t, protojson.Unmarshal(res.Body.Bytes(), &tree))
	require.True(t, proto.Equal(specs, &tree))
}

func TestGetVehicleTypes(t *testing.T) {
	t.Parallel()

	cfg := cnt.Config()

	ctx := t.Context()

	kc := cnt.Keycloak()
	token, err := kc.Login(ctx, keycloakClientID, "", cfg.Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)
	require.NotNil(t, token)

	srv, err := cnt.ItemsGRPCServer(t.Context())
	require.NoError(t, err)

	result, err := srv.GetVehicleTypes(
		metadata.NewIncomingContext(
			ctx,
			metadata.New(map[string]string{authn.AuthorizationHeader: bearerPrefix + token.AccessToken}),
		),
		&emptypb.Empty{},
	)
	require.NoError(t, err)
	require.NotEmpty(t, result.GetItems())
}

func TestGetVehicleTypesInaccessibleAnonymously(t *testing.T) {
	t.Parallel()

	srv, err := cnt.ItemsGRPCServer(t.Context())
	require.NoError(t, err)

	_, err = srv.GetVehicleTypes(t.Context(), &emptypb.Empty{})
	require.Error(t, err)
}

func TestGetVehicleTypesInaccessibleWithEmptyToken(t *testing.T) {
	t.Parallel()

	srv, err := cnt.ItemsGRPCServer(t.Context())
	require.NoError(t, err)

	ctx := metadata.NewIncomingContext(
		t.Context(),
		metadata.New(map[string]string{authn.AuthorizationHeader: bearerPrefix}),
	)

	_, err = srv.GetVehicleTypes(ctx, &emptypb.Empty{})
	require.Error(t, err)
}

func TestGetVehicleTypesInaccessibleWithInvalidToken(t *testing.T) {
	t.Parallel()

	srv, err := cnt.ItemsGRPCServer(t.Context())
	require.NoError(t, err)

	ctx := metadata.NewIncomingContext(
		t.Context(),
		metadata.New(map[string]string{authn.AuthorizationHeader: bearerPrefix + "abc"}),
	)

	_, err = srv.GetVehicleTypes(ctx, &emptypb.Empty{})
	require.Error(t, err)
}

func TestGetVehicleTypesInaccessibleWithWronglySignedToken(t *testing.T) {
	t.Parallel()

	srv, err := cnt.ItemsGRPCServer(t.Context())
	require.NoError(t, err)

	ctx := metadata.NewIncomingContext(
		t.Context(),
		metadata.New(map[string]string{
			authn.AuthorizationHeader: bearerPrefix + tokenWithInvalidSignature,
		}),
	)

	_, err = srv.GetVehicleTypes(ctx, &emptypb.Empty{})
	require.Error(t, err)
}

func TestGetVehicleTypesInaccessibleWithoutModeratePrivilege(t *testing.T) {
	t.Parallel()

	cfg := cnt.Config()

	ctx := t.Context()

	kc := cnt.Keycloak()
	token, err := kc.Login(ctx, keycloakClientID, "", cfg.Keycloak.Realm, testUsername, testPassword)
	require.NoError(t, err)
	require.NotNil(t, token)

	srv, err := cnt.ItemsGRPCServer(t.Context())
	require.NoError(t, err)

	_, err = srv.GetVehicleTypes(
		metadata.NewIncomingContext(
			ctx,
			metadata.New(map[string]string{authn.AuthorizationHeader: bearerPrefix + token.AccessToken}),
		),
		&emptypb.Empty{},
	)
	require.Error(t, err)
}

func TestItemParentLanguageAutoUpdates(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	cfg := cnt.Config()
	client := pb.NewItemsClient(conn)
	random := newFixtureRand()
	randomInt := random.Int()

	// admin
	kc := cnt.Keycloak()
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	apiCtx := metadata.AppendToOutgoingContext(
		ctx,
		authn.AuthorizationHeader,
		bearerPrefix+adminToken.AccessToken,
	)

	ruName := fmt.Sprintf("Лада %d Калина", randomInt)
	ruBrandName := fmt.Sprintf("Лада %d", randomInt)

	testCases := []struct {
		Name               string
		Language           string
		NewName            string
		FullName           string
		NewFullName        string
		BrandName          string
		CheckNewRouterLink bool
	}{
		{
			Language:           schema.EnglishLanguageCode,
			BrandName:          fmt.Sprintf("Lada %d", randomInt),
			FullName:           fmt.Sprintf("Lada %d Kalina", randomInt),
			Name:               "Kalina",
			NewFullName:        fmt.Sprintf("Lada %d Granta", randomInt),
			NewName:            "Granta",
			CheckNewRouterLink: true,
		},
		{
			Language:           schema.RussianLanguageCode,
			BrandName:          ruBrandName,
			FullName:           ruName,
			Name:               "Калина",
			NewFullName:        fmt.Sprintf("Лада %d Гранта", randomInt),
			NewName:            "Гранта",
			CheckNewRouterLink: false,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.Name, func(t *testing.T) {
			t.Parallel()

			// Each language case gets its own brand/vehicle pair: the auto-derived
			// item_parent catname is language-neutral (taken from the English name),
			// so sharing one vehicle across parallel cases lets the "Granta" rename in
			// one case race the "Kalina" assertions in the other.
			brandCatname := fmt.Sprintf("lada-%d-%s", randomInt, testCase.Language)

			itemID := createItem(t, &pb.Item{ //nolint:contextcheck // createItem uses the subtest context.
				Name:       ruName,
				ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
			})

			brandID := createItem(t, &pb.Item{ //nolint:contextcheck // createItem uses the subtest context.
				Name:       ruBrandName,
				Catname:    brandCatname,
				ItemTypeId: pb.ItemType_ITEM_TYPE_BRAND,
				IsGroup:    true,
			})

			_, err := client.CreateItemParent(
				apiCtx,
				&pb.ItemParent{ItemId: itemID, ParentId: brandID},
			)
			require.NoError(t, err)

			_, err = client.UpdateItemLanguage(
				apiCtx,
				&pb.ItemLanguage{ItemId: brandID, Language: testCase.Language, Name: testCase.BrandName},
			)
			require.NoError(t, err)

			_, err = client.UpdateItemLanguage(
				apiCtx,
				&pb.ItemLanguage{ItemId: itemID, Language: testCase.Language, Name: testCase.FullName},
			)
			require.NoError(t, err)

			sections, err := client.GetBrandSections(ctx, &pb.GetBrandSectionsRequest{
				Language: testCase.Language, ItemId: brandID,
			})
			require.NoError(t, err)
			requireBrandGroups(t, sections, testCase.Name, []string{"/", brandCatname, "kalina"})

			_, err = client.UpdateItemLanguage(
				apiCtx,
				&pb.ItemLanguage{
					ItemId:   itemID,
					Language: testCase.Language,
					Name:     testCase.NewFullName,
				},
			)
			require.NoError(t, err)

			sections, err = client.GetBrandSections(ctx, &pb.GetBrandSectionsRequest{
				Language: testCase.Language, ItemId: brandID,
			})
			require.NoError(t, err)

			var expectedRoute []string
			if testCase.CheckNewRouterLink {
				expectedRoute = []string{"/", brandCatname, "granta"}
			}

			requireBrandGroups(t, sections, testCase.NewName, expectedRoute)
		})
	}
}

func requireBrandGroups(t *testing.T, sections *pb.BrandSections, name string, route []string) {
	t.Helper()
	require.NotEmpty(t, sections.GetSections())

	for _, section := range sections.GetSections() {
		for _, group := range section.GetGroups() {
			require.Equal(t, name, group.GetName())

			if route != nil {
				require.Equal(t, route, group.GetRouterLink())
			}
		}
	}
}

func TestSaveItemMetadata(t *testing.T) {
	t.Parallel()
	ctx := hierarchyAdmin(t)
	client := pb.NewItemsClient(conn)
	id := hierarchyGroup(t, "Atomic metadata")
	req := &pb.UpdateItemRequest{
		Item:       &pb.Item{Id: id, Body: "new", VehicleTypeIds: []int64{19, 999999999}},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"body", "vehicle_type_ids"}},
	}
	_, err := client.UpdateItem(ctx, req)
	require.Error(t, err)
	result, err := client.Item(ctx, &pb.ItemRequest{Id: id, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.Empty(t, result.GetBody())

	req.Item.VehicleTypeIds = []int64{19}
	_, err = client.UpdateItem(ctx, req)
	require.NoError(t, err)

	req.Item.Body = "stale"
	_, err = client.UpdateItem(ctx, req)
	require.Equal(t, codes.Aborted, status.Code(err))
	result, err = client.Item(ctx, &pb.ItemRequest{Id: id, Fields: &pb.ItemFields{Meta: true}})
	require.NoError(t, err)
	require.Equal(t, "new", result.GetBody())

	req.PreviousVehicleTypeIds = []int64{19}
	req.Item.VehicleTypeIds = []int64{39, 19}
	req.UpdateMask.Paths = []string{"vehicle_type_ids"}
	_, err = client.UpdateItem(ctx, req)
	require.NoError(t, err)

	req.PreviousVehicleTypeIds = req.GetItem().GetVehicleTypeIds()
	req.Item.VehicleTypeIds = nil
	_, err = client.UpdateItem(ctx, req)
	require.NoError(t, err)
	types, err := client.GetItemVehicleTypes(ctx, &pb.GetItemVehicleTypesRequest{ItemId: id})
	require.NoError(t, err)
	require.Empty(t, types.GetItems())
}

func TestSaveItemLanguages(t *testing.T) {
	t.Parallel()
	ctx := hierarchyAdmin(t)
	client := pb.NewItemsClient(conn)
	id := hierarchyGroup(t, "Atomic languages")
	change := func(lang string) *pb.SaveItemLanguagesRequest_Change {
		return &pb.SaveItemLanguagesRequest_Change{
			Previous: &pb.ItemLanguage{ItemId: id, Language: lang},
			Value:    &pb.ItemLanguage{ItemId: id, Language: lang, Text: "Example description"},
		}
	}
	req := &pb.SaveItemLanguagesRequest{ItemId: id, Changes: []*pb.SaveItemLanguagesRequest_Change{change("fr")}}
	saved, err := client.SaveItemLanguages(ctx, req)
	require.NoError(t, err)
	require.Len(t, saved.GetItems(), 1)
	require.Positive(t, saved.GetItems()[0].GetTextId())

	req.Changes = []*pb.SaveItemLanguagesRequest_Change{change("de"), change("fr")}
	_, err = client.SaveItemLanguages(ctx, req)
	require.Equal(t, codes.Aborted, status.Code(err))
	current, err := client.GetItemLanguages(ctx, &pb.GetItemLanguagesRequest{ItemId: id})
	require.NoError(t, err)
	require.True(t, proto.Equal(&pb.ItemLanguages{Items: saved.GetItems()}, current))
}

func TestSaveItemLinks(t *testing.T) {
	t.Parallel()
	ctx := hierarchyAdmin(t)
	client := pb.NewItemsClient(conn)
	id := hierarchyGroup(t, "Atomic links")
	link := &pb.ItemLink{ItemId: id, Type: "default", Url: "https://example.org/"}
	req := &pb.SaveItemLinksRequest{ItemId: id, Changes: []*pb.SaveItemLinksRequest_Change{{Value: link}}}
	saved, err := client.SaveItemLinks(ctx, req)
	require.NoError(t, err)
	require.Len(t, saved.GetItems(), 1)
	row := saved.GetItems()[0]
	require.Positive(t, row.GetId())
	req.Changes = []*pb.SaveItemLinksRequest_Change{{Previous: row}, {Value: &pb.ItemLink{ItemId: id, Url: "invalid"}}}
	_, err = client.SaveItemLinks(ctx, req)
	require.Equal(t, codes.InvalidArgument, status.Code(err))

	changed := proto.CloneOf(row)
	changed.Name = "updated"
	req.Changes = []*pb.SaveItemLinksRequest_Change{{Previous: row, Value: changed}}
	saved, err = client.SaveItemLinks(ctx, req)
	require.NoError(t, err)
	require.True(t, proto.Equal(changed, saved.GetItems()[0]))

	req.Changes = []*pb.SaveItemLinksRequest_Change{{Previous: row}}
	_, err = client.SaveItemLinks(ctx, req)
	require.Equal(t, codes.Aborted, status.Code(err))

	req.Changes[0].Previous = changed
	saved, err = client.SaveItemLinks(ctx, req)
	require.NoError(t, err)
	require.Empty(t, saved.GetItems())
}
