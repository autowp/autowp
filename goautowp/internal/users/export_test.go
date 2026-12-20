package users_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Nerzal/gocloak/v14"
	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/users"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestExportCompensatesFailedBinding(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	requestCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	guid := uuid.NewString()

	var created, deleted atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch {
		case strings.HasSuffix(request.URL.Path, "/token"):
			writer.Header().Set("Content-Type", "application/json")

			_, err := writer.Write([]byte(`{"access_token":"test-token"}`))
			if err != nil {
				t.Error(err)
			}
		case request.Method == http.MethodPost && strings.HasSuffix(request.URL.Path, "/users"):
			created.Add(1)
			cancel()
			writer.Header().Set("Location", "http://keycloak.test/admin/realms/test/users/"+guid)
			writer.WriteHeader(http.StatusCreated)
		case request.Method == http.MethodDelete && strings.HasSuffix(request.URL.Path, "/users/"+guid):
			deleted.Add(1)
			writer.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected Keycloak request %s %s", request.Method, request.URL.Path)
			writer.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()

	db, pool, _ := newUsersTestDB(t)
	_, err := pool.ExecContext(ctx, `
		CREATE TEMP TABLE users (LIKE public.users INCLUDING ALL, CONSTRAINT fail_binding CHECK(uuid IS NULL));
		INSERT INTO users (name, e_mail,last_online) VALUES ('export','example@example.org',now());`)
	require.NoError(t, err)

	repo := users.NewRepository(
		db,
		"",
		nil,
		gocloak.NewClient(server.URL),
		config.KeycloakConfig{Realm: "test"},
		0,
		nil,
	)
	require.Error(t, repo.ExportUsersToKeycloak(requestCtx))
	require.ErrorIs(t, requestCtx.Err(), context.Canceled)
	require.EqualValues(t, 1, deleted.Load())

	// Fail at COMMIT as well, after the update has returned success.
	_, err = pool.ExecContext(ctx, `
		ALTER TABLE pg_temp.users DROP CONSTRAINT fail_binding;
		CREATE TEMP TABLE identities (id uuid PRIMARY KEY);
		ALTER TABLE pg_temp.users ADD CONSTRAINT delayed_binding FOREIGN KEY (uuid)
		REFERENCES identities (id) DEFERRABLE INITIALLY DEFERRED;`)
	require.NoError(t, err)
	require.Error(t, repo.ExportUsersToKeycloak(ctx))
	require.EqualValues(t, 2, deleted.Load())

	_, err = pool.ExecContext(ctx, "ALTER TABLE pg_temp.users DROP CONSTRAINT delayed_binding")
	require.NoError(t, err)
	require.NoError(t, repo.ExportUsersToKeycloak(ctx))
	require.NoError(t, repo.ExportUsersToKeycloak(ctx))
	require.EqualValues(t, 3, created.Load())
	require.EqualValues(t, 2, deleted.Load())

	var stored string
	require.NoError(t, pool.QueryRowContext(ctx, "SELECT uuid FROM users").Scan(&stored))
	require.Equal(t, guid, stored)
}
