package users

import (
	"database/sql"
	"net"
	"testing"

	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/contacts"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	"github.com/stretchr/testify/require"
)

func TestUnusedUserRecheck(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool, err := sql.Open("postgres", config.LoadConfig("../..").PostgresDSN)
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	// Temporary IDs must not overlap any public contributions or subscriptions.
	_, err = pool.ExecContext(ctx, `
		CREATE TEMP TABLE users (LIKE public.users INCLUDING ALL);
		CREATE TEMP TABLE contact (LIKE public.contact INCLUDING ALL);
		INSERT INTO users (id,name,last_online) OVERRIDING SYSTEM VALUE VALUES
		(-101,'inactive',now()-interval '3 years'),(-102,'returned',now()-interval '3 years');`)
	require.NoError(t, err)

	db := goqu.New("postgres", pool)
	repo := &Repository{db: db}
	links := contacts.NewRepository(db)
	require.NoError(t, links.Create(ctx, -101, -102))
	require.NoError(t, links.Create(ctx, -102, -101))

	var candidates []int64

	err = unusedUsers(db.From(schema.UserTable).Select(schema.UserTableIDCol)).ScanValsContext(ctx, &candidates)
	require.NoError(t, err)
	require.ElementsMatch(t, []int64{-101, -102}, candidates)

	ip := net.ParseIP("192.0.2.1")
	require.NoError(t, repo.RegisterVisit(ctx, -102, ip))
	removed, err := repo.deleteUser(ctx, -102, 0, true)
	require.NoError(t, err)
	require.False(t, removed)
	require.NoError(t, repo.DeleteUnused(ctx))
	require.NoError(t, repo.AcceptTerms(ctx, -102))
	_, err = pool.ExecContext(ctx, "UPDATE users SET terms_accepted_at='2025-01-01' WHERE id=-102")
	require.NoError(t, err)
	require.NoError(t, repo.AcceptTerms(ctx, -102))

	var unchanged bool

	err = pool.QueryRowContext(ctx, "SELECT terms_accepted_at='2025-01-01' FROM users WHERE id=-102").Scan(&unchanged)
	require.NoError(t, err)
	require.True(t, unchanged)
	require.ErrorIs(t, repo.AcceptTerms(ctx, -101), ErrUserNotFound)
	require.NoError(t, repo.RegisterVisit(ctx, -101, ip))

	var anonymous bool

	err = pool.QueryRowContext(ctx, `SELECT deleted AND last_ip IS NULL AND terms_accepted_at IS NULL
		AND last_online < now()-interval '2 years' FROM users WHERE id=-101`).Scan(&anonymous)
	require.NoError(t, err)
	require.True(t, anonymous)
	require.ErrorIs(t, links.Create(ctx, -101, -102), sql.ErrNoRows)
	require.ErrorIs(t, links.Create(ctx, -102, -101), sql.ErrNoRows)
	count, err := db.From(schema.ContactTable).CountContext(ctx)
	require.NoError(t, err)
	require.Zero(t, count)
}
