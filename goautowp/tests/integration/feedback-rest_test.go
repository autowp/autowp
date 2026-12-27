package integration

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/autowp/goautowp"
	"github.com/stretchr/testify/require"
)

func TestFeedbackJSON(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	cfg := cnt.Config()
	cfg.Captcha = true
	app := goautowp.NewContainer(cfg)

	t.Cleanup(func() { require.NoError(t, app.Close()) })

	router, err := app.PublicRouter(ctx)
	require.NoError(t, err)

	post := func(body, query, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v3/feedback"+query, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")

		if token != "" {
			req.Header.Set("Authorization", bearerPrefix+token)
		}

		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)

		return res
	}

	invalid := post("{}", "", "")
	require.Equal(t, http.StatusBadRequest, invalid.Code)

	var failure struct {
		Details []struct {
			Type            string `json:"@type"`
			FieldViolations []struct {
				Field string `json:"field"`
			} `json:"fieldViolations"`
		} `json:"details"`
	}
	require.NoError(t, json.Unmarshal(invalid.Body.Bytes(), &failure))
	require.Len(t, failure.Details, 1)
	require.Equal(t, "type.googleapis.com/google.rpc.BadRequest", failure.Details[0].Type)
	require.NotEmpty(t, failure.Details[0].FieldViolations)
	require.Equal(t, "name", failure.Details[0].FieldViolations[0].Field)

	const body = `{"name":"Tester","email":"tester@example.com","message":"Hello"}`

	badKey := post(body, "?requestId=invalid", "")
	require.Equal(t, http.StatusBadRequest, badKey.Code)
	require.Contains(t, badKey.Body.String(), "invalid feedback request ID")

	captcha := post(body, "", "")
	require.Equal(t, http.StatusBadRequest, captcha.Code)
	require.NoError(t, json.Unmarshal(captcha.Body.Bytes(), &failure))
	require.Len(t, failure.Details, 1)
	require.Len(t, failure.Details[0].FieldViolations, 1)
	require.Equal(t, "captcha", failure.Details[0].FieldViolations[0].Field)

	require.Equal(t, http.StatusUnauthorized, post("{}", "", "invalid-token").Code)

	config := httptest.NewRecorder()
	router.ServeHTTP(
		config,
		httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v3/autowp/recaptcha-config", nil),
	)
	require.Equal(t, http.StatusOK, config.Code)
	require.Contains(t, config.Body.String(), "publicKey")

	unpublished := httptest.NewRecorder()
	router.ServeHTTP(
		unpublished,
		httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v3/autowp/ip/127.0.0.1", nil),
	)
	require.Equal(t, http.StatusNotFound, unpublished.Code)
}
