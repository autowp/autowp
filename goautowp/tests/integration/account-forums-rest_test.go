package integration

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/autowp/goautowp/api/pb"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
)

func TestAccountJSONIdentityAndAccess(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	router, err := cnt.PublicRouter(ctx)
	require.NoError(t, err)

	get := func(path, token string, want int) []byte {
		t.Helper()

		req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v3/"+path, nil)
		if token != "" {
			req.Header.Set(authn.AuthorizationHeader, bearerPrefix+token)
		}

		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		require.Equal(t, want, res.Code, "%s: %s", path, res.Body.String())
		require.Equal(t, "private, no-store", res.Header().Get("Cache-Control"))

		return res.Body.Bytes()
	}

	get("messaging/messages", "", http.StatusUnauthorized)

	token, err := cnt.Keycloak().
		Login(ctx, keycloakClientID, "", cnt.Config().Keycloak.Realm, testUsername, testPassword)
	require.NoError(t, err)

	var me, lookup pb.User
	require.NoError(t, protojson.Unmarshal(get("users/me?fields.email=true", token.AccessToken, http.StatusOK), &me))
	require.Positive(t, me.GetId())
	require.NotEmpty(t, me.GetEmail())
	require.NoError(t, protojson.Unmarshal(get(fmt.Sprintf("users/%d", me.GetId()), "", http.StatusOK), &lookup))
	require.Equal(t, me.GetId(), lookup.GetId())
	require.Empty(t, lookup.GetEmail())

	get("messaging/messages-summary", token.AccessToken, http.StatusOK)
	get("users/lookup", "", http.StatusBadRequest)
}

func TestForumJSONPatchRequiresOriginalState(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	router, err := cnt.PublicRouter(ctx)
	require.NoError(t, err)

	token, err := cnt.Keycloak().
		Login(ctx, keycloakClientID, "", cnt.Config().Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)

	req := httptest.NewRequestWithContext(
		ctx,
		http.MethodPatch,
		"/api/v3/forums/topics/1",
		strings.NewReader(`{"status":"closed"}`),
	)
	req.Header.Set(authn.AuthorizationHeader, bearerPrefix+token.AccessToken)
	req.Header.Set("Content-Type", "application/json")

	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)
	require.Equal(t, http.StatusBadRequest, res.Code, res.Body.String())
	require.Contains(t, res.Body.String(), "missing mask or original topic state")
}
