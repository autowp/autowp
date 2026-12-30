package middleware

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/grpc-ecosystem/go-grpc-middleware/v2/interceptors/realip"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
)

type forwardedIPCase struct {
	name      string
	peer      string
	forwarded string
	want      string
	internal  bool
}

func TestSSRForwardedClientIP(t *testing.T) {
	t.Parallel()

	for _, tc := range []forwardedIPCase{
		{name: "SSR IPv4", peer: "127.0.0.1", forwarded: "192.0.2.1", want: "192.0.2.1"},
		{name: "SSR IPv6", peer: "::1", forwarded: "2001:db8::1", want: "2001:db8::1"},
		{name: "SSR proxy chain", peer: "::1", forwarded: "203.0.113.9, 192.0.2.1, 10.244.0.5", want: "192.0.2.1"},
		{name: "direct forged header", peer: "198.51.100.1", forwarded: "192.0.2.1", want: "198.51.100.1"},
		{name: "ingress chain", peer: "10.244.0.5", forwarded: "203.0.113.9, 192.0.2.1", want: "192.0.2.1"},
		{name: "internal call", peer: "::1", want: "::1", internal: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			router := gin.New()
			require.NoError(t, router.SetTrustedProxies(TrustedProxyNetworks("10.244.0.0/16")))
			router.GET("/", func(c *gin.Context) { c.String(http.StatusOK, c.ClientIP()) })

			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
			req.RemoteAddr = net.JoinHostPort(tc.peer, "1000")

			if tc.forwarded != "" {
				req.Header.Set("X-Forwarded-For", tc.forwarded)
			}

			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			require.Equal(t, tc.want, rec.Body.String())

			for _, banned := range []bool{false, true} {
				checkForwardedGRPC(t, tc, banned)
			}
		})
	}
}

func checkForwardedGRPC(t *testing.T, tc forwardedIPCase, banned bool) {
	t.Helper()

	repository := &fakeBanRepository{banned: banned}
	checker := NewBanChecker(repository)
	recorder := &fakeRequestRecorder{}
	ctx := peer.NewContext(
		t.Context(),
		&peer.Peer{Addr: &net.TCPAddr{IP: net.ParseIP(tc.peer), Port: 1000}},
	)
	ctx = metadata.NewIncomingContext(ctx, metadata.Pairs("x-forwarded-for", tc.forwarded))
	info := &grpc.UnaryServerInfo{FullMethod: "/goautowp.Pictures/GetPicture"}
	resolve := realip.UnaryServerInterceptorOpts(ClientIPOptions("10.244.0.0/16")...)
	called := false

	ban := BanUnaryServerInterceptor(checker)
	monitor := MonitoringUnaryInterceptor(recorder, &fakeMonitoringAuth{})
	handler := func(ctx context.Context, req any) (any, error) {
		called = true

		return req, ctx.Err()
	}

	response, err := resolve(ctx, "request", info, func(ctx context.Context, req any) (any, error) {
		ip, ok := realip.FromContext(ctx)
		require.True(t, ok)
		require.Equal(t, tc.want, ip.String())

		return ban(ctx, req, info, func(ctx context.Context, req any) (any, error) {
			return monitor(ctx, req, info, handler)
		})
	})
	if banned && !tc.internal {
		require.Equal(t, codes.PermissionDenied, status.Code(err))
		require.False(t, called)
		require.Empty(t, recorder.ips)
	} else {
		require.NoError(t, err)
		require.True(t, called)
		require.Equal(t, "request", response)
		require.Equal(t, []string{tc.want}, recorder.ips)
	}

	if tc.internal {
		require.Zero(t, repository.callCount())
	} else {
		require.Equal(t, 1, repository.callCount())
	}
}
