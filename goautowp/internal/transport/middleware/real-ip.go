package middleware

import (
	"net/netip"

	"github.com/grpc-ecosystem/go-grpc-middleware/v2/interceptors/realip"
)

// ClientIPOptions trusts the ingress network and the local SSR process to forward
// client addresses. It skips those proxies from the right of X-Forwarded-For so
// visitors cannot spoof their address by prepending a value.
func ClientIPOptions(trustedNetwork string) []realip.Option {
	trusted := []netip.Prefix{
		netip.MustParsePrefix(trustedNetwork),
		netip.MustParsePrefix("127.0.0.0/8"),
		netip.MustParsePrefix("::1/128"),
	}

	return []realip.Option{
		realip.WithTrustedPeers(trusted),
		realip.WithTrustedProxies(trusted),
		realip.WithHeaders([]string{realip.XForwardedFor}),
	}
}
