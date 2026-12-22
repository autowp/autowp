package integration

import (
	"testing"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestGetCataloguePath(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	brand := "catalogue-" + uuid.NewString()
	brandID := createItem(
		t,
		&pb.Item{Name: "Path brand", Catname: brand, IsGroup: true, ItemTypeId: pb.ItemType_ITEM_TYPE_BRAND},
	)
	groupID := createItem(t, &pb.Item{Name: "Path group", IsGroup: true, ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE})
	leafID := createItem(t, &pb.Item{Name: "Path vehicle", ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE})
	repo, err := cnt.ItemsRepository(ctx)
	require.NoError(t, err)
	_, err = repo.CreateItemParent(ctx, groupID, brandID, schema.ItemParentTypeDefault, "model")
	require.NoError(t, err)
	_, err = repo.CreateItemParent(ctx, leafID, groupID, schema.ItemParentTypeDefault, "car")
	require.NoError(t, err)

	client := pb.NewItemsClient(conn)
	request := &pb.GetCataloguePathRequest{
		Brand:      brand,
		Path:       "model/car",
		Language:   "en",
		Fields:     &pb.ItemFields{NameText: true},
		LeafFields: &pb.ItemFields{NameHtml: true},
	}
	result, err := client.GetCataloguePath(ctx, request)
	require.NoError(t, err)
	require.Equal(t, brandID, result.GetBrand().GetId())
	require.Equal(t, brand, result.GetBrand().GetCatname())
	require.Len(t, result.GetPath(), 2)
	require.Equal(t, groupID, result.GetPath()[0].GetItemId())
	require.NotEmpty(t, result.GetPath()[0].GetItem().GetNameHtml())
	require.Equal(t, groupID, result.GetPath()[1].GetParentId())
	require.Equal(t, leafID, result.GetPath()[1].GetItem().GetId())
	require.Contains(t, result.GetPath()[1].GetItem().GetNameHtml(), "Path vehicle")

	request.Path = "model"
	result, err = client.GetCataloguePath(ctx, request)
	require.NoError(t, err)
	require.Len(t, result.GetPath(), 1)
	require.Contains(t, result.GetPath()[0].GetItem().GetNameText(), "Path group")

	for path, code := range map[string]codes.Code{
		"": codes.InvalidArgument, "model//car": codes.InvalidArgument,
		"car": codes.NotFound, "model/missing": codes.NotFound,
	} {
		request.Path = path
		_, err = client.GetCataloguePath(ctx, request)
		require.Equal(t, code, status.Code(err), path)
	}

	request.Path = "model/car"
	request.LeafFields.InboxPicturesCount = true
	_, err = client.GetCataloguePath(ctx, request)
	require.Equal(t, codes.PermissionDenied, status.Code(err))
}

func TestCategoryPathDetails(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	category := "cat-" + uuid.NewString()
	id := createItem(
		t,
		&pb.Item{Name: "Top category", Catname: category, IsGroup: true, ItemTypeId: pb.ItemType_ITEM_TYPE_CATEGORY},
	)
	leaf := createItem(t, &pb.Item{Name: "Category leaf", ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE})
	repo, err := cnt.ItemsRepository(ctx)
	require.NoError(t, err)
	_, err = repo.CreateItemParent(ctx, leaf, id, schema.ItemParentTypeDefault, "leaf")
	require.NoError(t, err)

	client := pb.NewItemsClient(conn)
	req := &pb.PathRequest{Catname: category, Language: "en", LeafFields: &pb.ItemFields{CanEditSpecs: true}}
	root, err := client.GetPath(ctx, req)
	require.NoError(t, err)
	require.Len(t, root.GetPath(), 1)
	require.EqualValues(t, 1, root.GetPath()[0].GetItem().GetChildsCount())

	req.Path = "leaf"
	response, err := client.GetPath(hierarchyAdmin(t), req)
	require.NoError(t, err)
	require.Len(t, response.GetPath(), 2)
	current := response.GetPath()[1]
	require.Equal(t, leaf, current.GetItem().GetId())
	require.Equal(t, "leaf", current.GetCatname())
	require.Equal(t, id, current.GetParentId())
	require.True(t, current.GetItem().GetCanEditSpecs())

	req.LeafFields.InboxPicturesCount = true
	_, err = client.GetPath(ctx, req)
	require.Equal(t, codes.PermissionDenied, status.Code(err))

	req.LeafFields = nil
	req.Path = "absent"
	_, err = client.GetPath(ctx, req)
	require.Equal(t, codes.NotFound, status.Code(err))
}
