package integration

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/autowp/goautowp/api/pb"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
)

func TestGDPRJSON(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	router, err := cnt.PublicRouter(ctx)
	require.NoError(t, err)

	login := func(user, password string) string {
		t.Helper()

		token, loginErr := cnt.Keycloak().Login(ctx, keycloakClientID, "", cnt.Config().Keycloak.Realm, user, password)
		require.NoError(t, loginErr)

		return token.AccessToken
	}
	send := func(method, path, body, token string, want int) []byte {
		t.Helper()

		req := httptest.NewRequestWithContext(ctx, method, "/api/v3/gdpr/"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")

		if token != "" {
			req.Header.Set(authn.AuthorizationHeader, bearerPrefix+token)
		}

		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, want, rec.Code, "%s %s: %s", method, path, rec.Body.String())
		require.Equal(t, "private, no-store", rec.Header().Get("Cache-Control"))

		return rec.Body.Bytes()
	}

	user := login(testUsername, testPassword)
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "objections"},
		{http.MethodPost, "objections"},
		{http.MethodDelete, "objections/0"},
		{http.MethodGet, "objections/0/source-text"},
		{http.MethodGet, "objections/0/affected-pictures"},
		{http.MethodPut, "objections/0/hit-acknowledgement"},
		{http.MethodGet, "objections/0/cleanup-candidates"},
		{http.MethodPost, "objections/0/cleanup-candidates"},
		{http.MethodPut, "cleanup-candidates/0/resolution"},
		{http.MethodPost, "authors/0/suppression"},
	} {
		send(route.method, route.path, "{}", user, http.StatusForbidden)
	}

	send(http.MethodGet, "objections", "", "", http.StatusForbidden)

	admin := login(adminUsername, adminPassword)
	reference := uuid.NewString()
	send(http.MethodPost, "objections",
		fmt.Sprintf(`{"reference":"%s","names":["%s"],"sourceText":"original notice"}`, reference, reference),
		admin, http.StatusOK)
	body := send(http.MethodGet, "objections?page=1", "", admin, http.StatusOK)
	require.NotContains(t, string(body), "original notice")

	var list pb.GdprObjectionsResponse
	require.NoError(t, protojson.Unmarshal(body, &list))

	var id int64

	for _, item := range list.GetItems() {
		if item.GetReference() == reference {
			id = item.GetId()

			break
		}
	}

	require.Positive(t, id)
	path := fmt.Sprintf("objections/%d", id)
	require.JSONEq(
		t,
		`{"text":"original notice"}`,
		string(send(http.MethodGet, path+"/source-text", "", admin, http.StatusOK)),
	)
	send(http.MethodGet, path+"/cleanup-candidates?beforeId=0", "", admin, http.StatusOK)
	send(http.MethodGet, path+"/affected-pictures", "", admin, http.StatusOK)
	send(http.MethodDelete, path, "", admin, http.StatusOK)
	send(http.MethodGet, path+"/affected-pictures", "", admin, http.StatusNotFound)
}
