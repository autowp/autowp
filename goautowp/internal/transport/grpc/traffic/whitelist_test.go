package traffic

import (
	"context"
	"net"
	"testing"

	"github.com/autowp/goautowp/api/pb"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/autowp/goautowp/internal/users"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestManualWhitelist(t *testing.T) {
	t.Parallel()
	server, pool, _ := newTrafficTopTestServer(t)
	ctx := authn.WithUser(t.Context(), authn.User{Roles: []string{users.RoleModer}})
	ip := net.ParseIP("192.0.2.1")
	req := &pb.CreateTrafficWhitelistItemRequest{Item: &pb.TrafficWhitelistItem{IpAddress: ip.String()}}
	_, err := pool.ExecContext(ctx, "ALTER TABLE pg_temp.ip_ban RENAME COLUMN ip TO unavailable")
	require.NoError(t, err)
	_, err = server.CreateTrafficWhitelistItem(ctx, req)
	require.Equal(t, codes.Internal, status.Code(err))
	listed, err := server.traffic.Whitelist.Exists(ctx, ip)
	require.NoError(t, err)
	require.False(t, listed)

	_, err = pool.ExecContext(ctx, "ALTER TABLE pg_temp.ip_ban RENAME COLUMN unavailable TO ip")
	require.NoError(t, err)
	_, err = server.CreateTrafficWhitelistItem(ctx, req)
	require.NoError(t, err)
	listed, err = server.traffic.Whitelist.Exists(ctx, ip)
	require.NoError(t, err)
	require.True(t, listed)

	banned, err := server.traffic.Ban.Exists(ctx, ip)
	require.NoError(t, err)
	require.False(t, banned)
}

func TestManualWhitelistCancellation(t *testing.T) {
	t.Parallel()
	server, _, logger := newTrafficTopTestServer(t)

	ctx, cancel := context.WithCancel(authn.WithUser(t.Context(), authn.User{Roles: []string{users.RoleModer}}))
	defer cancel()
	// The whitelist insert uses the transaction adapter. The first logged query is the ban removal.
	logger.beforeQuery = cancel
	_, err := server.CreateTrafficWhitelistItem(ctx, &pb.CreateTrafficWhitelistItemRequest{
		Item: &pb.TrafficWhitelistItem{IpAddress: "192.0.2.1"},
	})
	require.Equal(t, codes.Canceled, status.Code(err))
}
