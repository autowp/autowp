package traffic

import (
	"database/sql"
	"net"
	"testing"

	"github.com/autowp/goautowp/internal/config"
	"github.com/doug-martin/goqu/v9"
	"github.com/stretchr/testify/require"
)

func createWhitelistService(t *testing.T) *Whitelist {
	t.Helper()

	cfg := config.LoadConfig("../..")

	db, err := sql.Open("postgres", cfg.PostgresDSN)
	require.NoError(t, err)
	db.SetMaxOpenConns(2)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	goquDB := goqu.New("postgres", db)

	s, err := NewWhitelist(goquDB)
	require.NoError(t, err)

	return s
}

func TestContains(t *testing.T) {
	t.Parallel()

	svc := createWhitelistService(t)

	ctx := t.Context()

	ip := net.IPv4(66, 249, 73, 139)

	err := svc.Add(ctx, ip, "test")
	require.NoError(t, err)

	exists, err := svc.Exists(ctx, ip)
	require.NoError(t, err)
	require.True(t, exists)
}
