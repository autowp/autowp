package integration

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/autowp/goautowp/api/pb"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/testutil"
	"github.com/autowp/goautowp/internal/util"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func SetItemLogoRequest(t *testing.T, itemID int64, file string) *http.Request {
	t.Helper()

	cfg := cnt.Config()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	// admin
	_, adminToken := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		adminUsername,
		adminPassword,
	)

	var (
		buf             = new(bytes.Buffer)
		multipartWriter = multipart.NewWriter(buf)
	)

	testutil.WriteUploadFixture(t, multipartWriter, file)

	err = multipartWriter.Close()
	require.NoError(t, err)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, fmt.Sprintf("/api/item/%d/logo", itemID), buf)
	require.NoError(t, err)

	req.Header.Add("Content-Type", multipartWriter.FormDataContentType())
	req.Header.Add(authn.AuthorizationHeader, bearerPrefix+adminToken)

	return req
}

func TestSetItemLogo(t *testing.T) {
	t.Parallel()

	random := newFixtureRand()

	brandID := createItem(t, &pb.Item{
		Name:       fmt.Sprintf("brand-%d", random.Int()),
		IsGroup:    true,
		ItemTypeId: pb.ItemType_ITEM_TYPE_BRAND,
		Catname:    fmt.Sprintf("brand-%d", random.Int()),
	})

	itemsREST, err := cnt.ItemsREST(t.Context())
	require.NoError(t, err)

	router := gin.New()

	itemsREST.SetupRouter(router)

	cancelled, cancel := context.WithCancel(t.Context())
	req := SetItemLogoRequest(t, brandID, "../testdata/images/png.png")

	cancel()
	router.ServeHTTP(httptest.NewRecorder(), req.WithContext(cancelled))
	requireNoLogo(t, brandID)

	req = SetItemLogoRequest(t, brandID, "../testdata/images/png.png")

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)

	client := pb.NewItemsClient(conn)

	brand, err := client.Item(t.Context(), &pb.ItemRequest{
		Id: brandID,
		Fields: &pb.ItemFields{
			Logo: true,
		},
	})
	require.NoError(t, err)
	require.NotEmpty(t, brand.GetLogo().GetSrc())
}

func TestSetItemLogoInvalidFile(t *testing.T) {
	t.Parallel()

	random := newFixtureRand()

	brandID := createItem(t, &pb.Item{
		Name:       fmt.Sprintf("brand-%d", random.Int()),
		IsGroup:    true,
		ItemTypeId: pb.ItemType_ITEM_TYPE_BRAND,
		Catname:    fmt.Sprintf("brand-%d", random.Int()),
	})

	itemsREST, err := cnt.ItemsREST(t.Context())
	require.NoError(t, err)

	router := gin.New()

	itemsREST.SetupRouter(router)

	req := SetItemLogoRequest(t, brandID, "../testdata/postgres/dump.sql")

	resRecorder := httptest.NewRecorder()
	router.ServeHTTP(resRecorder, req)

	require.Equal(t, http.StatusBadRequest, resRecorder.Code)
}

func TestSetItemLogoInvalidFile2(t *testing.T) {
	t.Parallel()

	random := newFixtureRand()

	brandID := createItem(t, &pb.Item{
		Name:       fmt.Sprintf("brand-%d", random.Int()),
		IsGroup:    true,
		ItemTypeId: pb.ItemType_ITEM_TYPE_BRAND,
		Catname:    fmt.Sprintf("brand-%d", random.Int()),
	})

	itemsREST, err := cnt.ItemsREST(t.Context())
	require.NoError(t, err)

	router := gin.New()

	itemsREST.SetupRouter(router)

	req := SetItemLogoRequest(t, brandID, "../testdata/images/small.jpg")

	resRecorder := httptest.NewRecorder()
	router.ServeHTTP(resRecorder, req)

	require.Equal(t, http.StatusBadRequest, resRecorder.Code)
}

func TestSetItemLogoInvalidFile3(t *testing.T) {
	t.Parallel()

	random := newFixtureRand()

	brandID := createItem(t, &pb.Item{
		Name:       fmt.Sprintf("brand-%d", random.Int()),
		IsGroup:    true,
		ItemTypeId: pb.ItemType_ITEM_TYPE_BRAND,
		Catname:    fmt.Sprintf("brand-%d", random.Int()),
	})

	itemsREST, err := cnt.ItemsREST(t.Context())
	require.NoError(t, err)

	router := gin.New()

	itemsREST.SetupRouter(router)

	req := SetItemLogoRequest(t, brandID, "../testdata/images/10x10.png")

	resRecorder := httptest.NewRecorder()
	router.ServeHTTP(resRecorder, req)

	body, err := io.ReadAll(resRecorder.Result().Body)
	require.NoError(t, err)

	require.Contains(t, string(body), "50x50")
	require.Equal(t, http.StatusBadRequest, resRecorder.Code)
}

func TestSetItemLogoRollsBackOnAuditFailure(t *testing.T) {
	t.Parallel()

	random := newFixtureRand()
	brandID := createItem(
		t,
		&pb.Item{
			Name:       fmt.Sprintf("brand-%d", random.Int()),
			IsGroup:    true,
			ItemTypeId: pb.ItemType_ITEM_TYPE_BRAND,
			Catname:    fmt.Sprintf("brand-%d", random.Int()),
		},
	)
	ctx := t.Context()
	repo, err := cnt.ItemsRepository(ctx)
	require.NoError(t, err)
	file, err := os.Open("../testdata/images/png.png")
	require.NoError(t, err)

	defer util.Close(file)
	// A nonexistent actor violates the audit event foreign key.
	err = repo.SetItemLogo(ctx, brandID, -1, file)
	require.ErrorContains(t, err, "record logo change")
	requireNoLogo(t, brandID)
}

func requireNoLogo(t *testing.T, brandID int64) {
	t.Helper()
	ctx := t.Context()
	db, err := cnt.GoquDB(ctx)
	require.NoError(t, err)
	count, err := db.From(schema.ItemTable).
		Where(schema.ItemTableIDCol.Eq(brandID), schema.ItemTable.Col(schema.ItemTableLogoIDColName).IsNull()).
		CountContext(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
}
