package integration

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Nerzal/gocloak/v14"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"
)

// Exercise Keycloak's browser flow. A password grant need not include auth_time.
func browserLogin(t *testing.T, username, password string) string {
	t.Helper()

	const redirect = "http://en.localhost/account/delete"

	cfg := cnt.Config().Keycloak
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	query := url.Values{
		"client_id":     {keycloakClientID},
		"redirect_uri":  {redirect},
		"response_type": {"code"},
		"scope":         {"openid"},
		"max_age":       {"0"},
		"prompt":        {"login"},
	}
	base := strings.TrimSuffix(cfg.URL, "/") + "/realms/" + cfg.Realm
	endpoint := base + "/protocol/openid-connect/auth?" + query.Encode()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, endpoint, nil)
	require.NoError(t, err)
	resp, err := client.Do(req)
	require.NoError(t, err)

	defer func() { require.NoError(t, resp.Body.Close()) }()

	require.Equal(t, http.StatusOK, resp.StatusCode)
	doc, err := html.Parse(resp.Body)
	require.NoError(t, err)

	action := loginFormAction(doc)
	require.NotEmpty(t, action)

	fields := url.Values{"username": {username}, "password": {password}}
	post, err := http.NewRequestWithContext(t.Context(), http.MethodPost, action, strings.NewReader(fields.Encode()))
	require.NoError(t, err)
	// Use the test service address even when Keycloak advertises localhost.
	post.URL.Scheme, post.URL.Host = req.URL.Scheme, req.URL.Host
	// The local HTTP test realm marks its session cookies Secure on loopback.
	for _, cookie := range resp.Cookies() {
		post.AddCookie(cookie)
	}

	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := client.Do(post)
	require.NoError(t, err)

	defer func() { require.NoError(t, res.Body.Close()) }()

	location, err := res.Location()
	require.NoError(t, err)

	code := location.Query().Get("code")
	require.NotEmpty(t, code)
	token, err := cnt.Keycloak().GetToken(t.Context(), cfg.Realm, gocloak.TokenOptions{
		ClientID: new(keycloakClientID), GrantType: new("authorization_code"), RedirectURI: new(redirect), Code: &code,
	})
	require.NoError(t, err)

	return token.AccessToken
}

func loginFormAction(doc *html.Node) string {
	for node := range doc.Descendants() {
		if node.Type != html.ElementNode || node.Data != "form" {
			continue
		}

		for _, attr := range node.Attr {
			if attr.Key == "action" {
				return attr.Val
			}
		}
	}

	return ""
}
