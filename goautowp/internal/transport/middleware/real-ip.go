package middleware

import (
	"net/netip"

	"github.com/grpc-ecosystem/go-grpc-middleware/v2/interceptors/realip"
)

// TrustedProxyNetworks returns the ingress and loopback networks shared by HTTP and gRPC.
func TrustedProxyNetworks(trustedNetwork string) []string {
	return []string{trustedNetwork, "127.0.0.0/8", "::1/128"}
}

// ClientIPOptions trusts the ingress network and the local SSR process to forward
// client addresses. It skips those proxies from the right of X-Forwarded-For so
// visitors cannot spoof their address by prepending a value.
func ClientIPOptions(trustedNetwork string) []realip.Option {
	networks := TrustedProxyNetworks(trustedNetwork)
	trusted := make([]netip.Prefix, len(networks))

	for i, network := range networks {
		trusted[i] = netip.MustParsePrefix(network)
	}

	return []realip.Option{
		realip.WithTrustedPeers(trusted),
		realip.WithTrustedProxies(trusted),
		realip.WithHeaders([]string{realip.XForwardedFor}),
	}
}
