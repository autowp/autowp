package integration

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/autowp/goautowp/api/pb"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
)

func TestCatalogueJSONReads(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	router, err := cnt.PublicRouter(ctx)
	require.NoError(t, err)

	for _, tc := range []struct {
		path    string
		code    int
		private bool
	}{
		{"/api/v3/catalogue/initials?language=en&options.typeId=ITEM_TYPE_PERSON" +
			"&options.descendant.pictureItemsByItemId.typeId=1" +
			"&options.descendant.pictureItemsByItemId.pictures.status=PICTURE_STATUS_ACCEPTED", http.StatusOK, true},
		{"/api/v3/ratings/users/details?kind=1&userIds=1&userIds=1", http.StatusBadRequest, false},
		{"/api/v3/catalogue/top-specification-contributions?language=en", http.StatusOK, false},
		{"/api/v3/items/0", http.StatusBadRequest, true},
		{"/api/v3/items/1?fields.inboxPicturesCount=true", http.StatusForbidden, true},
		{"/api/v3/items/0/new-items", http.StatusBadRequest, true},
		{"/api/v3/brands/0/new-items", http.StatusBadRequest, true},
		{"/api/v3/items/0/child-specifications", http.StatusBadRequest, false},
		{"/api/v3/comments/1/page?perPage=0", http.StatusBadRequest, false},
		{"/api/v3/catalogue/initials?options.descendant.pictureItemsByItemId.typeId=bad", http.StatusBadRequest, true},
		{"/api/v3/events", http.StatusForbidden, true},
		{"/api/v3/catalogue/statistics", http.StatusForbidden, true},
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, tc.path, nil))
		require.Equal(t, tc.code, rec.Code, "%s: %s", tc.path, rec.Body.String())
		require.Contains(t, rec.Header().Get("Content-Type"), "application/json")

		if tc.private {
			require.Equal(t, "private, no-store", rec.Header().Get("Cache-Control"))
		}
	}
}

func TestCatalogueJSONModeratorReads(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	router, err := cnt.PublicRouter(ctx)
	require.NoError(t, err)
	token, err := cnt.Keycloak().
		Login(ctx, keycloakClientID, "", cnt.Config().Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)

	req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v3/items/vehicle-types", nil)
	req.Header.Set("Authorization", bearerPrefix+token.AccessToken)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "private, no-store", rec.Header().Get("Cache-Control"))

	var got pb.VehicleTypeItems
	require.NoError(t, protojson.Unmarshal(rec.Body.Bytes(), &got))
	require.NotEmpty(t, got.GetItems())
}

func TestCatalogueJSONItemSearch(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	router, err := cnt.PublicRouter(ctx)
	require.NoError(t, err)

	id := createItem(t, &pb.Item{Name: "JSON search fixture", ItemTypeId: pb.ItemType_ITEM_TYPE_PERSON})
	get := httptest.NewRecorder()
	router.ServeHTTP(get, httptest.NewRequestWithContext(ctx, http.MethodGet,
		"/api/v3/items/"+strconv.FormatInt(id, 10)+"?fields.nameText=true&language=en", nil))
	require.Equal(t, http.StatusOK, get.Code, get.Body.String())

	var item pb.Item
	require.NoError(t, protojson.Unmarshal(get.Body.Bytes(), &item))
	require.Equal(t, id, item.GetId())
	require.NotEmpty(t, item.GetNameText())

	// A large ID filter must travel entirely in the body, including its final matching ID.
	ids := make([]int64, 1025)
	for i := range ids[:len(ids)-1] {
		ids[i] = 9000000000000 + int64(i)
	}

	ids[len(ids)-1] = id

	body, err := protojson.Marshal(&pb.ItemsRequest{
		Language:      "en",
		Fields:        &pb.ItemFields{NameText: true},
		Options:       &pb.ItemListOptions{Ids: ids},
		SkipPaginator: true,
	})
	require.NoError(t, err)
	require.Greater(t, len(body), 8192)

	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v3/items/search", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var list pb.ItemList
	require.NoError(t, protojson.Unmarshal(rec.Body.Bytes(), &list))
	require.Len(t, list.GetItems(), 1)
	require.Equal(t, item.GetNameText(), list.GetItems()[0].GetNameText())
	require.Equal(t, id, list.GetItems()[0].GetId())
	require.Nil(t, list.GetPaginator())
}
