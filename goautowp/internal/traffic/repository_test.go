package traffic

import (
	"database/sql"
	"net"
	"testing"
	"time"

	"github.com/autowp/goautowp/internal/ban"
	"github.com/autowp/goautowp/internal/config"
	"github.com/doug-martin/goqu/v9"
	"github.com/stretchr/testify/require"
)

func createTrafficService(t *testing.T) *Repository {
	t.Helper()

	cfg := config.LoadConfig("../..")

	db, err := sql.Open("postgres", cfg.PostgresDSN)
	require.NoError(t, err)
	db.SetMaxOpenConns(2)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	goquPostgresDB := goqu.New("postgres", db)

	banRepository, err := ban.NewRepository(goquPostgresDB)
	require.NoError(t, err)

	traf, err := NewRepository(goquPostgresDB, banRepository)
	require.NoError(t, err)

	return traf
}

func TestAutoWhitelist(t *testing.T) { //nolint:paralleltest // Changes shared whitelist state.
	svc := createTrafficService(t)

	ctx := t.Context()

	ip := net.IPv4(66, 249, 73, 139) // google

	require.NoError(t, svc.Whitelist.Remove(ctx, ip))

	err := svc.Ban.Add(ctx, ip, time.Hour, 0, "test")
	require.NoError(t, err)

	exists, err := svc.Ban.Exists(ctx, ip)
	require.NoError(t, err)
	require.True(t, exists)

	err = svc.Monitoring.Add(ctx, ip, time.Now())
	require.NoError(t, err)

	exists, err = svc.Monitoring.ExistsIP(ctx, ip)
	require.NoError(t, err)
	require.True(t, exists)

	require.NoError(t, svc.Whitelist.Add(ctx, ip, "known crawler for cleanup test"))

	err = svc.AutoWhitelistIP(ctx, ip)
	require.NoError(t, err)

	exists, err = svc.Ban.Exists(ctx, ip)
	require.NoError(t, err)
	require.False(t, exists)

	exists, err = svc.Monitoring.ExistsIP(ctx, ip)
	require.NoError(t, err)
	require.True(t, exists)

	exists, err = svc.Whitelist.Exists(ctx, ip)
	require.NoError(t, err)
	require.True(t, exists)
}

// func TestAutoBanByProfile(t *testing.T) {
//	svc := createTrafficService(t)
//
//	ctx := t.Context()
//
//	profile := AutobanProfile{
//		Limit:  3,
//		Reason: "Test",
//		Group: []interface{}{
//			schema.IPMonitoringTableHourCol, schema.IPMonitoringTableTenminuteCol, schema.IPMonitoringTableMinuteCol,
//		},
//		Time: time.Hour,
//	}
//
//	ip1 := net.IPv4(127, 0, 0, 11)
//	ip2 := net.IPv4(127, 0, 0, 12)
//
//	err := svc.Monitoring.ClearIP(ctx, ip1)
//	require.NoError(t, err)
//	err = svc.Monitoring.ClearIP(ctx, ip2)
//	require.NoError(t, err)
//
//	err = svc.Ban.Remove(ctx, ip1)
//	require.NoError(t, err)
//	err = svc.Ban.Remove(ctx, ip2)
//	require.NoError(t, err)
//
//	err = svc.Monitoring.Add(ctx, ip1, time.Now())
//	require.NoError(t, err)
//
//	for range 4 {
//		err = svc.Monitoring.Add(ctx, ip2, time.Now())
//		require.NoError(t, err)
//	}
//
//	err = svc.AutoBanByProfile(ctx, profile)
//	require.NoError(t, err)
//
//	exists, err := svc.Ban.Exists(ctx, ip1)
//	require.NoError(t, err)
//	require.False(t, exists)
//
//	exists, err = svc.Ban.Exists(ctx, ip2)
//	require.NoError(t, err)
//	require.True(t, exists)
//}

// func TestWhitelistedNotBanned(t *testing.T) {
//	t.Parallel()
//
//	svc := createTrafficService(t)
//
//	ctx := t.Context()
//
//	profile := AutobanProfile{
//		Limit:  3,
//		Reason: "TestWhitelistedNotBanned",
//		Group: []interface{}{
//			schema.IPMonitoringTableHourCol,
//			schema.IPMonitoringTableTenminuteCol,
//			schema.IPMonitoringTableMinuteCol,
//		},
//		Time: time.Hour,
//	}
//
//	ip := net.IPv4(178, 154, 244, 21)
//
//	err := svc.Whitelist.Add(ctx, ip, "TestWhitelistedNotBanned")
//	require.NoError(t, err)
//
//	for range 4 {
//		err = svc.Monitoring.Add(ctx, ip, time.Now())
//		require.NoError(t, err)
//	}
//
//	err = svc.AutoWhitelistIP(ctx, ip)
//	require.NoError(t, err)
//
//	err = svc.AutoBanByProfile(ctx, profile)
//	require.NoError(t, err)
//
//	exists, err := svc.Ban.Exists(ctx, ip)
//	require.NoError(t, err)
//	require.False(t, exists)
//}

func TestTop(t *testing.T) {
	t.Parallel()

	svc := createTrafficService(t)

	ctx := t.Context()

	// Only Monitoring is exercised here - don't wipe ip_ban. `go test ./...` runs this package
	// concurrently with `goautowp`'s TestHttpBanPost against the shared database, and an
	// unconditional `DELETE FROM ip_ban` races that test regardless of which IP it bans.
	err := svc.Monitoring.Clear(ctx)
	require.NoError(t, err)

	err = svc.Monitoring.Add(ctx, net.IPv4(192, 168, 0, 1), time.Now())
	require.NoError(t, err)

	now := time.Now()
	for range 10 {
		err = svc.Monitoring.Add(ctx, net.IPv6loopback, now)
		require.NoError(t, err)
	}
}
