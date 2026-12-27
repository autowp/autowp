package integration

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/autowp/goautowp"
	"github.com/autowp/goautowp/api/pb"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	spb "google.golang.org/genproto/googleapis/rpc/status"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/encoding/protojson"
)

func TestContentReportsJSON(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	cfg := cnt.Config()
	cfg.Captcha = true
	app := goautowp.NewContainer(cfg)

	t.Cleanup(func() { require.NoError(t, app.Close()) })

	router, err := app.PublicRouter(ctx)
	require.NoError(t, err)

	send := func(method, path, body, token string, want int) string {
		t.Helper()

		req := httptest.NewRequestWithContext(ctx, method, "/api/v3/content-reports"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")

		if token != "" {
			req.Header.Set(authn.AuthorizationHeader, bearerPrefix+token)
		}

		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		require.Equal(t, want, res.Code, "%s %s: %s", method, path, res.Body.String())
		require.Equal(t, "private, no-store", res.Header().Get("Cache-Control"))

		return res.Body.String()
	}

	user, err := cnt.Keycloak().Login(ctx, keycloakClientID, "", cfg.Keycloak.Realm, testUsername, testPassword)
	require.NoError(t, err)
	moder, err := cnt.Keycloak().Login(ctx, keycloakClientID, "", cfg.Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)

	key := uuid.NewString()
	body := fmt.Sprintf(`{"entityType":"CONTENT_REPORT_ENTITY_TYPE_COMMENT","entityId":"%d",`+
		`"reason":"CONTENT_REPORT_REASON_SPAM","message":"%s","requestId":"%s"}`, int64(newFixtureRand().Int31())+1, key, key)
	captcha := send(http.MethodPost, "", body, "", http.StatusBadRequest)
	require.Contains(t, captcha, "type.googleapis.com/google.rpc.BadRequest")
	require.Contains(t, captcha, `"captcha"`)

	notice := fmt.Sprintf(
		`{"entityType":"CONTENT_REPORT_ENTITY_TYPE_OTHER","notice":{"appeal":true},"requestId":"%s"}`,
		key,
	)
	require.Contains(t, send(http.MethodPost, "", notice, "", http.StatusBadRequest), `"email"`)

	appeal := fmt.Sprintf(`{"entityType":"CONTENT_REPORT_ENTITY_TYPE_OTHER","requestId":"%s","notice":`+
		`{"appeal":true,"name":"Reporter","email":"reporter@example.org",`+
		`"material":"photo 7","details":"review","accurate":true}}`, uuid.NewString())
	send(http.MethodPost, "", appeal, user.AccessToken, http.StatusOK)
	send(http.MethodPost, "", appeal, user.AccessToken, http.StatusOK)
	send(http.MethodGet, "", "", "", http.StatusForbidden)
	send(http.MethodPost, "", body, user.AccessToken, http.StatusOK)
	send(http.MethodPost, "", body, user.AccessToken, http.StatusOK)
	duplicate := strings.Replace(body, `"requestId":"`+key, `"requestId":"`+uuid.NewString(), 1)
	assertReportPrecondition(t, send(http.MethodPost, "", duplicate, user.AccessToken, http.StatusBadRequest))

	const query = "?status=CONTENT_REPORT_STATUS_OPEN&entityType=CONTENT_REPORT_ENTITY_TYPE_COMMENT"

	list := send(http.MethodGet, query, "", moder.AccessToken, http.StatusOK)

	var reports pb.ContentReportsResponse
	require.NoError(t, protojson.Unmarshal([]byte(list), &reports))

	var ids []int64

	for _, report := range reports.GetItems() {
		if report.GetMessage() == key {
			ids = append(ids, report.GetId())
		}
	}

	require.Len(t, ids, 1)
	path := fmt.Sprintf("/%d/resolution", ids[0])

	const decision = `{"accepted":false,"resolution":"reviewed"}`
	send(http.MethodPut, path, decision, user.AccessToken, http.StatusForbidden)
	send(http.MethodPut, path, decision, moder.AccessToken, http.StatusOK)
	assertReportPrecondition(t, send(http.MethodPut, path, decision, moder.AccessToken, http.StatusBadRequest))
}

func assertReportPrecondition(t *testing.T, body string) {
	t.Helper()

	var failure spb.Status
	require.NoError(t, protojson.Unmarshal([]byte(body), &failure))
	require.EqualValues(t, codes.FailedPrecondition, failure.GetCode())
}
