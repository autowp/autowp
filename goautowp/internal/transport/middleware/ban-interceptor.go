package middleware

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/autowp/goautowp/internal/logging"
	"github.com/gin-gonic/gin"
	"github.com/grpc-ecosystem/go-grpc-middleware/v2/interceptors/realip"
	"golang.org/x/sync/singleflight"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const errBannedMessage = "banned"

// banExemptMethod stays reachable from a banned address so the Access denied page can call it to
// show the visitor why they were blocked. It only ever reports the caller's own ban status.
const banExemptMethod = "/goautowp.Autowp/GetIP"

const (
	// How long one address' ban lookup is reused before the database is asked again. This check
	// runs ahead of *every* gRPC call and REST request, and a single server-side rendered page
	// fans out into dozens of those, so uncached it spends dozens of ip_ban SELECTs - each one
	// taking a connection out of the bounded pool - re-learning what the previous request learned
	// milliseconds earlier. The price is that a fresh ban (or unban) takes up to this long to be
	// noticed by a pod that has already seen the address; bans are issued on a minutes-to-hours
	// scale (see the autoban worker), so that lag doesn't change what they accomplish.
	banCacheTTL      = 10 * time.Second
	banLookupTimeout = 5 * time.Second

	// Cap on cached addresses, so a flood of distinct client IPs can't grow the map without bound.
	// Reaching it drops the expired entries, and failing that the whole map - either way the next
	// request for a dropped address just pays for one lookup again.
	banCacheMaxEntries = 10000
)

type banCacheEntry struct {
	banned    bool
	expiresAt time.Time
}

// banRepository is the slice of ban.Repository BanChecker needs, named as an interface so tests
// can count how often the cache below actually reaches the database.
type banRepository interface {
	Exists(ctx context.Context, ip net.IP) (bool, error)
}

// BanChecker answers "is this address banned?" for the interceptors and middleware below, backed
// by ban.Repository and a short-lived per-address cache (see banCacheTTL). One instance is shared
// by the gRPC interceptors and the REST middleware so they share that cache.
type BanChecker struct {
	repository banRepository
	ttl        time.Duration
	mutex      sync.Mutex
	entries    map[string]banCacheEntry
	lookups    singleflight.Group
}

// NewBanChecker constructor.
func NewBanChecker(repository banRepository) *BanChecker {
	return &BanChecker{
		repository: repository,
		ttl:        banCacheTTL,
		entries:    make(map[string]banCacheEntry),
	}
}

// IsBanned reports whether requests from ip must be rejected. A lookup failure is reported as
// "not banned": the ban list is a spam control, not an authorization boundary, and failing closed
// would turn a database hiccup into a site-wide outage.
func (s *BanChecker) IsBanned(ctx context.Context, ip net.IP) bool {
	// Without a forwarded client address, loopback and unspecified peers are internal calls.
	// SSR calls carrying X-Forwarded-For have already been resolved to the visitor by realip.
	if ip == nil || ip.IsLoopback() || ip.IsUnspecified() {
		return false
	}

	key := ip.String()

	if banned, ok := s.cached(key); ok {
		return banned
	}

	if ctx.Err() != nil {
		return false
	}

	result := s.lookups.DoChan(key, func() (any, error) {
		// Another lookup may have populated the cache after the caller's first check.
		if banned, ok := s.cached(key); ok {
			return banned, nil
		}

		// Each waiter can leave independently. A canceled leader must not abort the
		// shared read for everyone else, but the read still has a bounded lifetime.
		lookupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), banLookupTimeout)
		defer cancel()

		banned, err := s.repository.Exists(lookupCtx, net.ParseIP(key))
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				logging.Errorf("ban check failed: %s", err.Error())
			}

			// A failed lookup is shared with current waiters, but never cached.
			return false, fmt.Errorf("middleware.IsBanned: Exists: %w", err)
		}

		s.store(key, banned)

		return banned, nil
	})

	select {
	case <-ctx.Done():
		return false
	case lookup := <-result:
		if lookup.Err != nil {
			return false
		}

		banned, ok := lookup.Val.(bool)

		return ok && banned
	}
}

func (s *BanChecker) cached(key string) (bool, bool) {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	entry, ok := s.entries[key]
	if !ok || time.Now().After(entry.expiresAt) {
		return false, false
	}

	return entry.banned, true
}

func (s *BanChecker) store(key string, banned bool) {
	now := time.Now()

	s.mutex.Lock()
	defer s.mutex.Unlock()

	if len(s.entries) >= banCacheMaxEntries {
		for cached, entry := range s.entries {
			if now.After(entry.expiresAt) {
				delete(s.entries, cached)
			}
		}

		if len(s.entries) >= banCacheMaxEntries {
			s.entries = make(map[string]banCacheEntry)
		}
	}

	s.entries[key] = banCacheEntry{banned: banned, expiresAt: now.Add(s.ttl)}
}

// BanUnaryServerInterceptor rejects gRPC calls coming from a banned IP address.
// It must be chained after the realip interceptor so realip.FromContext is populated.
func BanUnaryServerInterceptor(banChecker *BanChecker) grpc.UnaryServerInterceptor {
	return func(
		ctx context.Context,
		req any,
		info *grpc.UnaryServerInfo,
		handler grpc.UnaryHandler,
	) (any, error) {
		if info.FullMethod != banExemptMethod {
			if p, ok := realip.FromContext(ctx); ok && banChecker.IsBanned(ctx, net.ParseIP(p.String())) {
				return nil, status.Error(codes.PermissionDenied, errBannedMessage)
			}
		}

		return handler(ctx, req)
	}
}

// BanStreamServerInterceptor rejects gRPC streams coming from a banned IP address.
// It must be chained after the realip interceptor so realip.FromContext is populated.
func BanStreamServerInterceptor(banChecker *BanChecker) grpc.StreamServerInterceptor {
	return func(
		srv any,
		ss grpc.ServerStream,
		_ *grpc.StreamServerInfo,
		handler grpc.StreamHandler,
	) error {
		ctx := ss.Context()

		if p, ok := realip.FromContext(ctx); ok && banChecker.IsBanned(ctx, net.ParseIP(p.String())) {
			return status.Error(codes.PermissionDenied, errBannedMessage)
		}

		return handler(srv, ss)
	}
}

// Only the visitor's own ban details are available on the access-denied page.
func ownIPRequest(ctx *gin.Context) bool {
	if ctx.Request.Method != http.MethodGet || ctx.Request.URL.Path != "/api/v3/traffic/ip" {
		return false
	}

	for field := range ctx.Request.URL.Query() {
		if field != "fields" {
			return false
		}
	}

	return true
}

// BanGinMiddleware rejects REST requests coming from a banned IP address.
// It must be registered after ginEngine.SetTrustedProxies so ClientIP() is trusted-proxy-aware.
func BanGinMiddleware(banChecker *BanChecker) gin.HandlerFunc {
	return func(ctx *gin.Context) {
		ip := net.ParseIP(ctx.ClientIP())

		if !ownIPRequest(ctx) && banChecker.IsBanned(ctx.Request.Context(), ip) {
			if strings.HasPrefix(ctx.Request.URL.Path, "/api/v3/") {
				ctx.Header("Cache-Control", "private, no-store")
				ctx.AbortWithStatusJSON(
					http.StatusForbidden,
					gin.H{"code": int(codes.PermissionDenied), "message": errBannedMessage},
				)
			} else {
				ctx.AbortWithStatus(http.StatusForbidden)
			}

			return
		}

		ctx.Next()
	}
}
