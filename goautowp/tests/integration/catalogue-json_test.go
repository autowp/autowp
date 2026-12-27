package integration

import (
	"net/http"
	"net/http/httptest"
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
