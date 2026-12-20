package users_test

import (
	"context"
	"database/sql"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Nerzal/gocloak/v14"
	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/users"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestEnsureUserImportedCreatesAndSynchronizesUser(t *testing.T) {
	t.Parallel()

	db, database, logger := newUsersTestDB(t)
	_, err := database.ExecContext(t.Context(), `CREATE TEMP TABLE users
		(LIKE public.users INCLUDING DEFAULTS INCLUDING IDENTITY INCLUDING INDEXES)`)
	require.NoError(t, err)

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet {
			writeIdentity(t, writer, request)

			return
		}

		writer.Header().Set("Content-Type", "application/json")

		_, err := writer.Write([]byte(`{"access_token":"test-token"}`))
		if err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()

	repository := users.NewRepository(db, "", map[string]config.LanguageConfig{
		"en": {Timezone: "UTC"},
	}, gocloak.NewClient(server.URL), config.KeycloakConfig{Realm: "test"}, 0, nil)
	claims := users.Claims{
		Subject:    uuid.NewString(),
		Email:      uuid.NewString() + "@test.io",
		GivenName:  "First",
		FamilyName: "Imported",
		Locale:     "EN",
	}
	claims.ResourceAccess.Autowp.Roles = []string{users.RoleGreenUser}
	id, err := repository.EnsureUserImported(t.Context(), claims, net.ParseIP("192.0.2.1"))
	require.NoError(t, err)
	require.Positive(t, id)

	var (
		name        string
		email       string
		ip          string
		green       bool
		language    string
		timezone    string
		weight      float64
		votesPerDay int
		votesLeft   int
		online      sql.NullTime
	)

	err = database.QueryRowContext(t.Context(), `SELECT name, e_mail, HOST(last_ip), green,
		language, timezone, specs_weight, votes_per_day, votes_left, last_online FROM users WHERE id = $1`, id).
		Scan(&name, &email, &ip, &green, &language, &timezone, &weight, &votesPerDay, &votesLeft, &online)
	require.NoError(t, err)
	require.Equal(t, "First Imported", name)
	require.Equal(t, claims.Email, email)
	require.Equal(t, "192.0.2.1", ip)
	require.True(t, green)
	require.Equal(t, "en", language)
	require.Equal(t, "UTC", timezone)
	require.InDelta(t, 1.5, weight, 0.001)
	require.Equal(t, 10, votesPerDay)
	require.Equal(t, votesPerDay, votesLeft, "new users start with their full daily vote allowance")
	require.True(t, online.Valid)

	_, err = database.ExecContext(
		t.Context(),
		"UPDATE users SET votes_left = 1, last_online=now()-interval '3 years' WHERE id = $1",
		id,
	)
	require.NoError(t, err)
	logger.queries.Store(0)

	for range 100 {
		existingID, err := repository.EnsureUserImported(t.Context(), claims, net.ParseIP("192.0.2.1"))
		require.NoError(t, err)
		require.Equal(t, id, existingID)
	}

	require.Zero(t, logger.queries.Load(), "repeated imports with the same profile avoid the database")

	claims.GivenName = "Changed"
	claims.Email = uuid.NewString() + "@test.io"
	claims.ResourceAccess.Autowp.Roles = nil

	var active bool

	existingID, err := repository.EnsureUserImported(t.Context(), claims, net.ParseIP("2001:db8::1"))
	require.NoError(t, err)
	require.Equal(t, id, existingID)
	require.EqualValues(t, 1, logger.queries.Load())
	err = database.QueryRowContext(t.Context(), `SELECT name, e_mail, HOST(last_ip), green, votes_left,
		last_online > now() - interval '1 day'
		FROM users WHERE id = $1`, id).
		Scan(&name, &email, &ip, &green, &votesLeft, &active)
	require.NoError(t, err)
	require.True(t, active)
	require.Equal(t, "Changed Imported", name)
	require.Equal(t, claims.Email, email)
	require.Equal(t, "2001:db8::1", ip)
	require.False(t, green)
	require.Equal(t, 1, votesLeft, "existing users must not be initialized again")

	var count int

	err = database.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM users WHERE uuid = $1", claims.Subject).
		Scan(&count)
	require.NoError(t, err)
	require.Equal(t, 1, count)
	logger.queries.Store(0)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err = repository.EnsureUserImported(ctx, claims, net.ParseIP("192.0.2.1"))
	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, logger.queries.Load())
}
