package integration

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/autowp/goautowp/api/pb"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/autowp/goautowp/internal/dbtx"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/testutil"
	pictureshttp "github.com/autowp/goautowp/internal/transport/http/pictures"
	"github.com/autowp/goautowp/internal/util"
	"github.com/doug-martin/goqu/v9"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
)

const featuredTestKey = "API_ITEM_OF_DAY_124_%d_en"

func hierarchyGroup(t *testing.T, name string) int64 {
	t.Helper()

	return createItem(t, &pb.Item{Name: name, IsGroup: true, ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE})
}

func TestHierarchyCycle(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, err := cnt.ItemsRepository(ctx)
	require.NoError(t, err)
	a, b := hierarchyGroup(t, "Group A"), hierarchyGroup(t, "Group B")
	start := make(chan struct{})
	results := make(chan error, 2)

	for _, pair := range [][2]int64{{a, b}, {b, a}} {
		go func() {
			<-start

			_, err := repo.CreateItemParent(ctx, pair[0], pair[1], schema.ItemParentTypeDefault, "group")
			results <- err
		}()
	}

	close(start)

	first, second := <-results, <-results
	if first == nil {
		first, second = second, first
	}

	require.NoError(t, second)
	require.ErrorContains(t, first, "cycle")
}

func TestHierarchyRollbackAndVehicleTypes(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, err := cnt.ItemsRepository(ctx)
	require.NoError(t, err)
	source, destination := hierarchyGroup(t, "Source"), hierarchyGroup(t, "Destination")
	child, grandchild := hierarchyGroup(t, "Child"), hierarchyGroup(t, "Grandchild")
	require.NoError(t, repo.AddItemVehicleType(ctx, source, 19))
	require.NoError(t, repo.AddItemVehicleType(ctx, destination, 39))
	_, err = repo.CreateItemParent(ctx, child, source, schema.ItemParentTypeDefault, "child")
	require.NoError(t, err)
	_, err = repo.CreateItemParent(ctx, grandchild, child, schema.ItemParentTypeDefault, "grandchild")
	require.NoError(t, err)

	check := func(want int64) {
		t.Helper()

		for _, id := range []int64{child, grandchild} {
			ids, err := repo.VehicleTypeIDs(ctx, id, true)
			require.NoError(t, err)
			require.Equal(t, []int64{want}, ids)
		}
	}
	check(19)

	move := items.ParentChange{ItemID: child, From: source, To: destination}

	work, cancel := context.WithCancel(ctx)
	defer cancel()

	changed, err := repo.ChangeParent(
		work,
		move,
		func(context.Context, *goqu.TxDatabase, int64) error {
			cancel()

			return nil
		},
	)
	require.ErrorIs(t, err, context.Canceled)
	require.False(t, changed)
	check(19)

	changed, err = repo.MoveItemParent(ctx, child, source, destination)
	require.NoError(t, err)
	require.True(t, changed)
	check(39)
}

func TestItemEditRollback(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, err := cnt.ItemsRepository(ctx)
	require.NoError(t, err)
	db, err := cnt.GoquDB(ctx)
	require.NoError(t, err)

	var created int64

	err = repo.WithEdit(ctx, 0, nil, func(edit *items.Edit) error {
		var createErr error

		created, createErr = edit.CreateItem(
			ctx,
			schema.ItemRow{ItemTypeID: schema.ItemTableItemTypeIDVehicle},
			"Rollback",
			0,
		)
		require.NoError(t, createErr)

		return context.Canceled
	})
	require.ErrorIs(t, err, context.Canceled)
	count, err := db.From(schema.ItemTable).Where(schema.ItemTableIDCol.Eq(created)).CountContext(ctx)
	require.NoError(t, err)
	require.Zero(t, count)

	id := hierarchyGroup(t, "Original")

	var userID int64

	found, err := db.From(schema.UserTable).Select(schema.UserTableIDCol).Limit(1).ScanValContext(ctx, &userID)
	require.NoError(t, err)
	require.True(t, found)

	work, cancel := context.WithCancel(ctx)
	defer cancel()

	err = repo.WithEdit(work, id, nil, func(edit *items.Edit) error {
		require.NoError(t, edit.UpdateItem(work, schema.ItemRow{ID: id, Body: "new"}, "", []string{"body"}, userID))
		_, updateErr := edit.UpdateItemLanguage(work, id, "en", "Changed", "short", "full", userID)
		require.NoError(t, updateErr)
		cancel()

		return nil
	})
	require.ErrorIs(t, err, context.Canceled)

	var body string

	found, err = db.From(schema.ItemTable).
		Select(schema.ItemTableBodyCol).
		Where(schema.ItemTableIDCol.Eq(id)).
		ScanValContext(ctx, &body)
	require.NoError(t, err)
	require.True(t, found)
	require.Empty(t, body)

	count, err = db.From(schema.ItemLanguageTable).
		Where(schema.ItemLanguageTableItemIDCol.Eq(id), schema.ItemLanguageTableNameCol.Eq("Changed")).
		CountContext(ctx)
	require.NoError(t, err)
	require.Zero(t, count)
}

func TestMissingParentTranslation(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db, err := cnt.GoquDB(ctx)
	require.NoError(t, err)

	repo := items.NewItemParentLanguageRepository(db, []string{"en"})
	parent, child := hierarchyGroup(t, "Missing"), hierarchyGroup(t, "Unrelated")
	require.ErrorIs(t, repo.SetItemParentLanguage(ctx, parent, child, "en", "missing", false), items.ErrItemNotFound)
}

func TestParentCacheRollback(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db, err := cnt.GoquDB(ctx)
	require.NoError(t, err)
	repo, err := cnt.ItemsRepository(ctx)
	require.NoError(t, err)
	parent, child := hierarchyGroup(t, "Parent"), hierarchyGroup(t, "Child")
	_, err = repo.CreateItemParent(ctx, child, parent, schema.ItemParentTypeDefault, "original")
	require.NoError(t, err)

	err = dbtx.Within(ctx, db, func(tx *goqu.TxDatabase) error {
		_, createErr := tx.ExecContext(ctx, `CREATE TEMP TABLE item_parent_cache
 (LIKE public.item_parent_cache INCLUDING ALL, CONSTRAINT reject_tuning CHECK (NOT tuning)) ON COMMIT DROP`)
		require.NoError(t, createErr)

		writer := items.NewRepository(dbtx.Database(tx), 0, nil, nil, nil)
		updateErr := writer.WithParentEdit(
			ctx,
			child,
			parent,
			true,
			func(edit *items.Edit, row *schema.ItemParentRow) error {
				_, err := edit.UpdateItemParent(ctx, row, schema.ItemParentTypeTuning, "changed")

				return errutil.Wrap(err, "change type")
			},
		)

		return errutil.Wrap(updateErr, "update parent")
	})
	require.ErrorContains(t, err, "reject_tuning")

	var catname string

	found, err := db.From(schema.ItemParentTable).Select(schema.ItemParentTableCatnameCol).
		Where(schema.ItemParentTableItemIDCol.Eq(child), schema.ItemParentTableParentIDCol.Eq(parent)).
		ScanValContext(ctx, &catname)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "original", catname)
}

func hierarchyAdmin(t *testing.T) context.Context {
	t.Helper()
	ctx := t.Context()
	db, err := cnt.GoquDB(ctx)
	require.NoError(t, err)
	_, token := testutil.UserWithCleanHistory(t, conn, cnt.Config().Keycloak, db, adminUsername, adminPassword)

	return metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token)
}

func TestHierarchyInvalidInput(t *testing.T) {
	t.Parallel()
	ctx := hierarchyAdmin(t)
	client := pb.NewItemsClient(conn)

	id := hierarchyGroup(t, "Invalid request")

	for _, bad := range []int64{0, -1} {
		_, treeErr := client.GetTree(ctx, &pb.GetTreeRequest{Id: bad})
		require.Equal(t, codes.InvalidArgument, status.Code(treeErr))

		_, sectionsErr := client.GetBrandSections(ctx, &pb.GetBrandSectionsRequest{ItemId: bad})
		require.Equal(t, codes.InvalidArgument, status.Code(sectionsErr))

		_, getErr := client.Item(ctx, &pb.ItemRequest{Id: bad})
		require.Equal(t, codes.InvalidArgument, status.Code(getErr))

		_, linkErr := client.GetItemLink(ctx, &pb.ItemLinksRequest{Options: &pb.ItemLinkListOptions{Id: bad}})
		require.Equal(t, codes.InvalidArgument, status.Code(linkErr))

		for _, pair := range [][2]int64{{bad, id}, {id, bad}} {
			_, parentErr := client.GetItemParent(
				ctx,
				&pb.ItemParentsRequest{Options: &pb.ItemParentListOptions{ItemId: pair[0], ParentId: pair[1]}},
			)
			require.Equal(t, codes.InvalidArgument, status.Code(parentErr))

			parent := &pb.ItemParent{ItemId: pair[0], ParentId: pair[1]}
			_, err := client.CreateItemParent(ctx, parent)
			require.Equal(t, codes.InvalidArgument, status.Code(err))
			_, err = client.UpdateItemParent(
				ctx,
				&pb.UpdateItemParentRequest{
					ItemParent: parent,
					Previous:   parent,
					UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"type"}},
				},
			)
			require.Equal(t, codes.InvalidArgument, status.Code(err))
			_, err = client.DeleteItemParent(ctx, &pb.DeleteItemParentRequest{ItemId: pair[0], ParentId: pair[1]})
			require.Equal(t, codes.InvalidArgument, status.Code(err))
		}
	}

	_, err := client.GetItemLink(ctx, &pb.ItemLinksRequest{})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = client.GetItemLink(ctx, &pb.ItemLinksRequest{Options: &pb.ItemLinkListOptions{Id: 1 << 40}})
	require.Equal(t, codes.NotFound, status.Code(err))
	_, err = client.GetItemParent(
		ctx,
		&pb.ItemParentsRequest{Options: &pb.ItemParentListOptions{ItemId: id, ParentId: id}},
	)
	require.Equal(t, codes.NotFound, status.Code(err))

	for _, lang := range []string{"", "zz", "xx"} {
		_, err := client.UpdateItemLanguage(ctx, &pb.ItemLanguage{ItemId: id, Language: lang, Name: "test"})
		require.Equal(t, codes.InvalidArgument, status.Code(err))
		_, err = client.SetItemParentLanguage(
			ctx,
			&pb.ItemParentLanguage{ItemId: id, ParentId: id, Language: lang, Name: "test"},
		)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}
}

func TestHierarchyMoveConflict(t *testing.T) {
	t.Parallel()
	ctx := hierarchyAdmin(t)
	client := pb.NewItemsClient(conn)
	source, target := hierarchyGroup(t, "Source"), hierarchyGroup(t, "Target")
	child, sibling := hierarchyGroup(t, "Moved"), hierarchyGroup(t, "Sibling")
	repo, err := cnt.ItemsRepository(ctx)
	require.NoError(t, err)
	_, err = repo.CreateItemParent(ctx, child, source, schema.ItemParentTypeDefault, "shared")
	require.NoError(t, err)
	_, err = repo.CreateItemParent(ctx, sibling, target, schema.ItemParentTypeDefault, "shared")
	require.NoError(t, err)
	cache, err := cnt.Redis()
	require.NoError(t, err)

	key := fmt.Sprintf(featuredTestKey, child)
	prime := func() {
		t.Helper()
		require.NoError(t, cache.Set(ctx, key, "stale", time.Minute).Err())
	}
	check := func() {
		t.Helper()

		n, err := cache.Exists(ctx, key).Result()
		require.NoError(t, err)
		require.Zero(t, n)
	}

	prime()

	_, err = client.MoveItemParent(
		ctx,
		&pb.MoveItemParentRequest{ItemId: child, ParentId: source, DestParentId: target},
	)
	require.NoError(t, err)
	check()

	row, err := repo.ItemParent(
		ctx,
		&query.ItemParentListOptions{ItemID: child, ParentID: target},
		items.ItemParentFields{},
	)
	require.NoError(t, err)
	require.Equal(t, "shared_1", row.Catname)
	require.True(t, row.ManualCatname)
	prime()

	_, err = client.UpdateItemParent(
		ctx,
		&pb.UpdateItemParentRequest{
			ItemParent: &pb.ItemParent{ItemId: child, ParentId: target, Catname: "renamed"},
			Previous:   &pb.ItemParent{ItemId: child, ParentId: target, Catname: "shared_1"},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"catname"}},
		},
	)
	require.NoError(t, err)
	check()
	prime()

	_, err = client.DeleteItemParent(ctx, &pb.DeleteItemParentRequest{ItemId: child, ParentId: target})
	require.NoError(t, err)
	check()
}

func TestHierarchyRefreshRollback(t *testing.T) {
	t.Parallel()
	ctx := hierarchyAdmin(t)
	repo, err := cnt.ItemsRepository(ctx)
	require.NoError(t, err)
	db, err := cnt.GoquDB(ctx)
	require.NoError(t, err)
	parent, child := hierarchyGroup(t, "Concept"), hierarchyGroup(t, "Variant")
	_, err = repo.CreateItemParent(ctx, child, parent, schema.ItemParentTypeDefault, "child")
	require.NoError(t, err)
	_, err = db.Update(schema.ItemTable).
		Set(goqu.Record{schema.ItemTableIsConceptInheritColName: true, schema.ItemTableIsConceptColName: true}).
		Where(schema.ItemTableIDCol.Eq(child)).
		Executor().
		ExecContext(ctx)
	require.NoError(t, err)

	check := func(want bool) {
		t.Helper()

		var actual bool

		found, err := db.From(schema.ItemTable).
			Select(schema.ItemTableIsConceptCol).
			Where(schema.ItemTableIDCol.Eq(child)).
			ScanValContext(ctx, &actual)
		require.NoError(t, err)
		require.True(t, found)
		require.Equal(t, want, actual)
	}

	require.NoError(t, repo.UpdateItem(ctx, schema.ItemRow{ID: parent, Body: "new"}, "", []string{"body"}, 0))
	check(true)

	err = repo.RefreshInheritance(
		ctx,
		parent,
		func(context.Context, *goqu.TxDatabase, int64) error { return context.Canceled },
	)
	require.ErrorIs(t, err, context.Canceled)
	check(true)

	_, err = pb.NewItemsClient(conn).RefreshInheritance(ctx, &pb.RefreshInheritanceRequest{ItemId: parent})
	require.NoError(t, err)
	check(false)
	require.NoError(t, repo.UpdateItem(ctx, schema.ItemRow{ID: parent, IsConcept: true}, "", []string{"is_concept"}, 0))
	check(true)
}

func cachedParent(t *testing.T, childID int64) func() {
	t.Helper()
	ctx := t.Context()
	repo, err := cnt.ItemsRepository(ctx)
	require.NoError(t, err)
	parent := hierarchyGroup(t, "Featured parent")
	_, err = repo.CreateItemParent(ctx, childID, parent, schema.ItemParentTypeDefault, "child")
	require.NoError(t, err)
	redis, err := cnt.Redis()
	require.NoError(t, err)

	key := fmt.Sprintf(featuredTestKey, parent)
	require.NoError(t, redis.Set(ctx, key, "stale", time.Minute).Err())

	return func() {
		t.Helper()

		count, err := redis.Exists(ctx, key).Result()
		require.NoError(t, err)
		require.Zero(t, count)
	}
}

func TestVehicleTypeInvalidInput(t *testing.T) {
	t.Parallel()
	ctx := hierarchyAdmin(t)
	client := pb.NewItemsClient(conn)

	for _, id := range []int32{0, -1} {
		_, err := client.GetBrandVehicleTypes(ctx, &pb.GetBrandVehicleTypesRequest{BrandId: id})
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}

	for _, pair := range [][2]int64{{0, 0}, {-1, 1}, {1, -1}, {0, 1}, {1, 0}} {
		req := &pb.ItemVehicleTypeRequest{ItemId: pair[0], VehicleTypeId: pair[1]}
		_, err := client.GetItemVehicleType(ctx, req)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
		_, err = client.DeleteItemVehicleType(ctx, req)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
		_, err = client.CreateItemVehicleType(ctx, &pb.ItemVehicleType{ItemId: pair[0], VehicleTypeId: pair[1]})
		require.Equal(t, codes.InvalidArgument, status.Code(err))

		_, err = client.GetItemVehicleTypes(
			ctx,
			&pb.GetItemVehicleTypesRequest{ItemId: pair[0], VehicleTypeId: pair[1]},
		)
		if pair[0] == 0 && pair[1] > 0 || pair[1] == 0 && pair[0] > 0 {
			require.NoError(t, err)
		} else {
			require.Equal(t, codes.InvalidArgument, status.Code(err))
		}
	}

	_, err := client.CreateItemVehicleType(ctx, &pb.ItemVehicleType{ItemId: 1, VehicleTypeId: 999999})
	require.Equal(t, codes.NotFound, status.Code(err))
}

func TestPictureItemInvalidInput(t *testing.T) {
	t.Parallel()
	ctx := hierarchyAdmin(t)
	client := pb.NewPicturesClient(conn)

	const content = pb.PictureItemType_PICTURE_ITEM_CONTENT

	for _, options := range []*pb.PictureItemListOptions{
		nil,
		{},
		{PictureId: 1, TypeId: content},
		{ItemId: 1, TypeId: content},
		{PictureId: 1, ItemId: 1},
		{PictureId: 1, ItemId: 1, TypeId: 999},
		{PictureId: -1, ItemId: 1, TypeId: content},
	} {
		_, err := client.GetPictureItem(ctx, &pb.PictureItemsRequest{Options: options})
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}

	_, err := client.GetPictureItem(ctx, &pb.PictureItemsRequest{Options: &pb.PictureItemListOptions{
		PictureId: 999999, ItemId: 999999, TypeId: content,
	}})
	require.Equal(t, codes.NotFound, status.Code(err))
}

func TestCreateItemAtomic(t *testing.T) {
	t.Parallel()
	ctx := hierarchyAdmin(t)
	client := pb.NewItemsClient(conn)
	parent := hierarchyGroup(t, "Atomic parent")
	vehicle := func(name string) *pb.Item { return &pb.Item{Name: name, ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE} }
	name := fmt.Sprintf("Atomic child %d", parent)
	req := &pb.CreateItemRequest{
		Item:           vehicle(name),
		ParentId:       parent,
		VehicleTypeIds: []int64{19, 999999999},
	}
	_, err := client.CreateItem(ctx, req)
	require.Equal(t, codes.NotFound, status.Code(err))
	db, err := cnt.GoquDB(ctx)
	require.NoError(t, err)
	exists, err := db.From(schema.ItemLanguageTable).Where(schema.ItemLanguageTableNameCol.Eq(name)).CountContext(ctx)
	require.NoError(t, err)
	require.Zero(t, exists)

	req.VehicleTypeIds = []int64{19}
	child, err := client.CreateItem(ctx, req)
	require.NoError(t, err)
	_, err = client.GetItemVehicleType(ctx, &pb.ItemVehicleTypeRequest{ItemId: child.GetId(), VehicleTypeId: 19})
	require.NoError(t, err)

	group := &pb.CreateItemRequest{
		Mode:     pb.CreateItemRequest_MODE_GROUP_CHILDREN,
		Item:     vehicle("New group"),
		ParentId: parent,
	}
	_, err = client.CreateItem(ctx, group)
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	group.ChildIds = []int64{child.GetId(), hierarchyGroup(t, "Unrelated")}
	_, err = client.CreateItem(ctx, group)
	require.Equal(t, codes.FailedPrecondition, status.Code(err))

	link := &pb.ItemParentsRequest{Options: &pb.ItemParentListOptions{ParentId: parent, ItemId: child.GetId()}}
	_, err = client.GetItemParent(ctx, link)
	require.NoError(t, err)

	group.ChildIds = group.GetChildIds()[:1]
	created, err := client.CreateItem(ctx, group)
	require.NoError(t, err)

	link.Options.ParentId = created.GetId()
	_, err = client.GetItemParent(ctx, link)
	require.NoError(t, err)
}

func TestCreateItemAtomicPictures(t *testing.T) {
	t.Parallel()
	ctx := hierarchyAdmin(t)
	client := pb.NewItemsClient(conn)
	parent := createItem(t, &pb.Item{Name: "Photo parent", ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE})
	token, err := cnt.Keycloak().
		Login(ctx, keycloakClientID, "", cnt.Config().Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)

	picture := func(id int64) int64 {
		return createPicture(
			t,
			"../testdata/images/test.jpg",
			pictureshttp.PicturePostForm{ItemID: id},
			token.AccessToken,
		)
	}
	first, other := picture(parent), picture(hierarchyGroup(t, "Unrelated photos"))
	req := &pb.CreateItemRequest{
		Mode: pb.CreateItemRequest_MODE_GROUP_PICTURES,
		Item: &pb.Item{
			Name:       "Picture child",
			ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
		},
		ParentId:   parent,
		PictureIds: []int64{first, other},
	}
	_, err = client.CreateItem(ctx, req)
	require.Equal(t, codes.NotFound, status.Code(err))
	row, err := client.Item(ctx, &pb.ItemRequest{Id: parent})
	require.NoError(t, err)
	require.False(t, row.GetIsGroup())

	req.PictureIds = req.GetPictureIds()[:1]
	child, err := client.CreateItem(ctx, req)
	require.NoError(t, err)
	row, err = client.Item(ctx, &pb.ItemRequest{Id: parent})
	require.NoError(t, err)
	require.True(t, row.GetIsGroup())

	links, err := pb.NewPicturesClient(conn).
		GetPictureItems(ctx, &pb.PictureItemsRequest{
			Options: &pb.PictureItemListOptions{ItemId: child.GetId(), TypeId: pb.PictureItemType_PICTURE_ITEM_CONTENT},
			Fields:  &pb.PictureItemFields{Picture: &pb.PicturesRequest{Fields: &pb.PictureFields{ThumbMedium: true}}},
		})
	require.NoError(t, err)
	require.Len(t, links.GetItems(), 1)
	require.NotEmpty(t, links.GetItems()[0].GetPicture().GetThumbMedium().GetSrc())
	require.Equal(t, first, links.GetItems()[0].GetPictureId())
}

func TestHierarchyModerationFilters(t *testing.T) {
	t.Parallel()
	ctx := hierarchyAdmin(t)
	client := pb.NewItemsClient(conn)
	parent := hierarchyGroup(t, "Filter parent")
	child, err := client.CreateItem(ctx, &pb.CreateItemRequest{
		Item:     &pb.Item{Name: "Bus", ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE},
		ParentId: parent, VehicleTypeIds: []int64{19},
	})
	require.NoError(t, err)
	result, err := client.List(ctx, &pb.ItemsRequest{
		Limit: 10, Options: &pb.ItemListOptions{Ancestor: &pb.ItemParentCacheListOptions{
			ParentId: parent, ExcludeSelf: true,
		}},
	})
	require.NoError(t, err)
	require.Len(t, result.GetItems(), 1)
	require.Equal(t, child.GetId(), result.GetItems()[0].GetId())
	result, err = client.List(ctx, &pb.ItemsRequest{
		Limit: 10, Options: &pb.ItemListOptions{
			Ids: []int64{parent, child.GetId()}, NoVehicleType: true,
			Descendant: &pb.ItemParentCacheListOptions{
				ExcludeSelf:             true,
				ItemVehicleTypeByItemId: &pb.ItemVehicleTypeListOptions{VehicleTypeId: 19},
			},
		},
	})
	require.NoError(t, err)
	require.Len(t, result.GetItems(), 1)
	require.Equal(t, parent, result.GetItems()[0].GetId())
}

func TestParentEditAtomic(t *testing.T) {
	t.Parallel()
	ctx := hierarchyAdmin(t)
	client := pb.NewItemsClient(conn)
	repo, err := cnt.ItemsRepository(ctx)
	require.NoError(t, err)
	child, parent := hierarchyGroup(t, "Custom child"), hierarchyGroup(t, "Atomic parent")
	_, err = repo.CreateItemParent(ctx, child, parent, schema.ItemParentTypeDefault, "original")
	require.NoError(t, err)

	read := func() *pb.ItemParent {
		t.Helper()

		row, err := client.GetItemParent(ctx, &pb.ItemParentsRequest{
			Options: &pb.ItemParentListOptions{ItemId: child, ParentId: parent},
			Fields: &pb.ItemParentFields{
				Item:   &pb.ItemFields{NameText: true},
				Parent: &pb.ItemFields{NameHtml: true},
			},
			Language: "fr",
		})
		require.NoError(t, err)
		require.Equal(t, child, row.GetItem().GetId())
		require.Equal(t, parent, row.GetParent().GetId())

		return row
	}
	initial := read()
	fr := &pb.ItemParentLanguage{Language: "fr", Name: "La voiture"}
	req := &pb.UpdateItemParentRequest{
		Previous: initial,
		ItemParent: &pb.ItemParent{
			ItemId:       child,
			ParentId:     parent,
			Catname:      "custom",
			Translations: []*pb.ItemParentLanguage{fr},
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"catname", "translations"}},
	}
	result, err := client.UpdateItemParent(ctx, req)
	require.NoError(t, err)
	require.Equal(t, "custom", result.GetItemParent().GetCatname())
	require.Equal(t, fr.GetName(), parentName(result.GetItemParent(), "fr"))

	req.Previous = nil
	req.ExpectedRevisions = map[string]string{"translations.de": util.TextRevision(parentName(initial, "de"))}
	req.UpdateMask.Paths = []string{"translations"}
	req.ItemParent.Translations = []*pb.ItemParentLanguage{{Language: "de", Name: "Das Auto"}}
	result, err = client.UpdateItemParent(ctx, req)
	require.NoError(t, err)
	require.Equal(t, "custom", result.GetItemParent().GetCatname())
	require.Equal(t, fr.GetName(), parentName(result.GetItemParent(), "fr"))

	req.ExpectedRevisions = map[string]string{
		"type":            util.TextRevision(initial.GetType().String()),
		"translations.fr": util.TextRevision(parentName(initial, "fr")),
	}
	req.ItemParent.Translations = []*pb.ItemParentLanguage{{Language: "fr", Name: "Stale"}}
	req.ItemParent.Type = pb.ItemParentType_ITEM_TYPE_SPORT
	req.UpdateMask.Paths = []string{"type", "translations"}
	_, err = client.UpdateItemParent(ctx, req)
	require.Equal(t, codes.Aborted, status.Code(err))

	current := read()
	require.Equal(t, pb.ItemParentType_ITEM_TYPE_DEFAULT, current.GetType())
	require.Equal(t, fr.GetName(), parentName(current, "fr"))
	require.Equal(t, "Das Auto", parentName(current, "de"))
}

func parentName(row *pb.ItemParent, language string) string {
	for _, name := range row.GetTranslations() {
		if name.GetLanguage() == language {
			return name.GetName()
		}
	}

	return ""
}

func TestParentEditValidation(t *testing.T) {
	t.Parallel()
	ctx := hierarchyAdmin(t)
	client := pb.NewItemsClient(conn)
	repo, err := cnt.ItemsRepository(ctx)
	require.NoError(t, err)
	parent, child, sibling := hierarchyGroup(t, "Group"), hierarchyGroup(t, "Child"), hierarchyGroup(t, "Sibling")
	_, err = repo.CreateItemParent(ctx, sibling, parent, schema.ItemParentTypeDefault, "taken")
	require.NoError(t, err)

	req := &pb.UpdateItemParentRequest{
		Previous:   &pb.ItemParent{ItemId: child, ParentId: parent, Catname: "child"},
		ItemParent: &pb.ItemParent{ItemId: child, ParentId: parent, Catname: "taken"},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"catname"}},
	}
	_, err = client.UpdateItemParent(ctx, req)
	require.Equal(t, codes.NotFound, status.Code(err))
	_, err = repo.CreateItemParent(ctx, child, parent, schema.ItemParentTypeDefault, "child")
	require.NoError(t, err)
	_, err = client.UpdateItemParent(ctx, req)
	require.Equal(t, codes.InvalidArgument, status.Code(err))

	req.ItemParent.Type = pb.ItemParentType(99)
	req.UpdateMask.Paths = []string{"type"}
	_, err = client.UpdateItemParent(ctx, req)
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = client.CreateItemParent(ctx, req.GetItemParent())
	require.Equal(t, codes.InvalidArgument, status.Code(err))

	for _, id := range []int64{-1, 0, 999999999} {
		_, err = client.SetUserItemSubscription(ctx, &pb.SetUserItemSubscriptionRequest{ItemId: id})
		if id <= 0 {
			require.Equal(t, codes.InvalidArgument, status.Code(err))
		} else {
			require.Equal(t, codes.NotFound, status.Code(err))
		}
	}
}

func TestParentEditCancellation(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	child, parent := hierarchyGroup(t, "Cancel child"), hierarchyGroup(t, "Cancel parent")
	repo, err := cnt.ItemsRepository(ctx)
	require.NoError(t, err)
	_, err = repo.CreateItemParent(ctx, child, parent, schema.ItemParentTypeDefault, "original")
	require.NoError(t, err)

	work, cancel := context.WithCancel(ctx)
	defer cancel()

	err = repo.WithParentEdit(work, child, parent, true, func(edit *items.Edit, row *schema.ItemParentRow) error {
		_, err := edit.UpdateItemParent(work, row, schema.ItemParentTypeDefault, "replaced")
		if err != nil {
			return errutil.Wrap(err, "rename relation")
		}

		cancel()

		return errutil.Wrap(edit.SetParentName(work, row, "fr", "Annulé"), "translate relation")
	})
	require.Error(t, err)
	row, err := repo.ItemParent(
		ctx,
		&query.ItemParentListOptions{ItemID: child, ParentID: parent},
		items.ItemParentFields{},
	)
	require.NoError(t, err)
	require.Equal(t, "original", row.Catname)
}

func TestHierarchyMoveState(t *testing.T) {
	t.Parallel()
	ctx := hierarchyAdmin(t)
	client := pb.NewItemsClient(conn)
	child, source, dest := hierarchyGroup(
		t,
		"Moved child",
	), hierarchyGroup(
		t,
		"First group",
	), hierarchyGroup(
		t,
		"Second group",
	)
	move := &pb.MoveItemParentRequest{ItemId: child, ParentId: source, DestParentId: dest}
	_, err := client.MoveItemParent(ctx, move)
	require.Equal(t, codes.NotFound, status.Code(err))

	for _, parent := range []int64{source, dest} {
		_, err = client.CreateItemParent(ctx, &pb.ItemParent{ItemId: child, ParentId: parent, Catname: "taken"})
		require.NoError(t, err)
	}

	_, err = client.MoveItemParent(ctx, move)
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
	_, err = client.CreateItemParent(ctx, &pb.ItemParent{ItemId: source, ParentId: dest, Catname: "taken"})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = client.CreateItemParent(ctx, &pb.ItemParent{ItemId: source, ParentId: child})
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
	_, err = client.CreateItemParent(ctx, &pb.ItemParent{ItemId: child, ParentId: child})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = client.DeleteItemParent(ctx, &pb.DeleteItemParentRequest{ItemId: child, ParentId: source})
	require.NoError(t, err)
	_, err = client.MoveItemParent(ctx, move)
	require.NoError(t, err)
}

func TestHierarchyNotifications(t *testing.T) {
	t.Parallel()
	ctx := hierarchyAdmin(t)
	db, err := cnt.GoquDB(ctx)
	require.NoError(t, err)

	client := pb.NewItemsClient(conn)
	repo, err := cnt.ItemsRepository(ctx)
	require.NoError(t, err)
	srv, err := cnt.ItemsGRPCServer(ctx)
	require.NoError(t, err)
	child, source, dest := hierarchyGroup(
		t,
		"Notification child",
	), hierarchyGroup(
		t,
		"Old group",
	), hierarchyGroup(
		t,
		"New group",
	)
	_, err = repo.CreateItemParent(ctx, child, source, schema.ItemParentTypeDefault, "moved")
	require.NoError(t, err)
	_, first := registerRandomUser(t)

	_, second := registerRandomUser(t)
	for _, id := range []int64{source, dest, child} {
		require.NoError(t, repo.UserItemSubscribe(ctx, id, first))
	}

	require.NoError(t, repo.UserItemSubscribe(ctx, dest, second))

	language := func(lang string) {
		t.Helper()

		_, updateErr := db.Update(schema.UserTable).Set(goqu.Record{schema.UserTableLanguageColName: lang}).
			Where(schema.UserTableIDCol.Eq(first)).Executor().ExecContext(ctx)
		require.NoError(t, updateErr)
	}
	language("xx")

	_, err = client.MoveItemParent(ctx, &pb.MoveItemParentRequest{ItemId: child, ParentId: source, DestParentId: dest})
	require.NoError(t, err)

	var ids []int64
	require.NoError(t, db.From(schema.ItemRecipient).Select(schema.ItemRecipientEventCol).
		Where(schema.ItemRecipientUserCol.In(first, second)).ScanValsContext(ctx, &ids))
	require.Len(t, ids, 2)
	require.Equal(t, ids[0], ids[1])

	count := func(user int64) int64 {
		t.Helper()

		n, countErr := db.From(schema.PersonalMessageTable).
			Where(schema.PersonalMessageTableToUserIDCol.Eq(user)).
			CountContext(ctx)
		require.NoError(t, countErr)

		return n
	}
	beforeFirst, beforeSecond := count(first), count(second)

	// A short remaining budget must leave the entire page available for another run.
	short, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()

	require.NoError(t, srv.NotificationDelivery().DeliverNotifications(short, ids[0]))
	require.Equal(t, beforeSecond, count(second))
	require.NoError(t, repo.UserItemUnsubscribe(ctx, dest, first))

	require.NoError(t, srv.NotificationDelivery().DeliverNotifications(ctx, ids[0]))
	require.Equal(t, beforeFirst, count(first))
	require.Equal(t, beforeSecond+1, count(second))
	language(schema.EnglishLanguageCode)
	require.NoError(t, srv.NotificationDelivery().DeliverNotifications(ctx, ids[0]))
	require.NoError(t, srv.NotificationDelivery().DeliverNotifications(ctx, ids[0]))
	require.Equal(t, beforeFirst+1, count(first))
	require.Equal(t, beforeSecond+1, count(second))

	_, err = client.MoveItemParent(ctx, &pb.MoveItemParentRequest{ItemId: child, ParentId: dest, DestParentId: source})
	require.NoError(t, err)

	ids = nil
	require.NoError(t, db.From(schema.ItemRecipient).Select(schema.ItemRecipientEventCol).
		Where(schema.ItemRecipientUserCol.In(first, second)).ScanValsContext(ctx, &ids))
	require.Len(t, ids, 2)
	require.NoError(t, repo.UserItemUnsubscribe(ctx, source, first))
	require.NoError(t, repo.UserItemUnsubscribe(ctx, child, first))
	require.NoError(t, repo.UserItemUnsubscribe(ctx, dest, second))
	require.NoError(t, repo.UserItemSubscribe(ctx, dest, second))
	require.NoError(t, srv.NotificationDelivery().DeliverNotifications(ctx, ids[0]))
	require.Equal(t, beforeFirst+1, count(first))
	require.Equal(t, beforeSecond+1, count(second))

	pending, err := db.From(schema.ItemNotification).Where(schema.ItemNotificationIDCol.Eq(ids[0])).CountContext(ctx)
	require.NoError(t, err)
	require.Zero(t, pending)
}

func TestHierarchyGroupCount(t *testing.T) {
	t.Parallel()
	ctx := hierarchyAdmin(t)
	repo, err := cnt.ItemsRepository(ctx)
	require.NoError(t, err)
	parent, group := hierarchyGroup(t, "Count groups"), hierarchyGroup(t, "Selectable")

	leaf := createItem(t, &pb.Item{Name: "Leaf", ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE})
	for _, child := range []int64{group, leaf} {
		_, err = repo.CreateItemParent(ctx, child, parent, schema.ItemParentTypeDefault, "")
		require.NoError(t, err)
	}

	client := pb.NewItemsClient(conn)
	fields := &pb.ItemFields{ChildsCount: true, ChildGroupsFor: pb.ItemType_ITEM_TYPE_VEHICLE, ChildGroupsExclude: leaf}
	req := &pb.ItemRequest{Id: parent, Fields: fields}
	row, err := client.Item(ctx, req)
	require.NoError(t, err)
	require.EqualValues(t, 1, row.GetChildsCount())

	fields.ChildGroupsExclude = group
	row, err = client.Item(ctx, req)
	require.NoError(t, err)
	require.Zero(t, row.GetChildsCount())

	fields.ChildGroupsFor = pb.ItemType_ITEM_TYPE_ENGINE
	fields.ChildGroupsExclude = 0
	row, err = client.Item(ctx, req)
	require.NoError(t, err)
	require.Zero(t, row.GetChildsCount())
}
