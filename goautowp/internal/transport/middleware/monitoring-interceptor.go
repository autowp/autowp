package middleware

import (
	"context"
	"net"
	"net/http"
	"slices"

	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/autowp/goautowp/internal/users"
	"github.com/gin-gonic/gin"
	grpcmiddleware "github.com/grpc-ecosystem/go-grpc-middleware/v2"
	"github.com/grpc-ecosystem/go-grpc-middleware/v2/interceptors/realip"
	"google.golang.org/grpc"
)

type requestRecorder interface{ Record(ip net.IP) }

type monitoringAuth interface {
	ValidateGRPC(ctx context.Context) (authn.User, error)
	ValidateREST(ctx *gin.Context) (authn.User, error)
}

func monitoringUser(ctx context.Context, auth monitoringAuth) (context.Context, bool) {
	user, err := auth.ValidateGRPC(ctx)
	if err != nil || user.UserID == 0 {
		return ctx, false
	}

	return authn.WithUser(ctx, user), isMonitoringExempt(user)
}

func isMonitoringExempt(user authn.User) bool {
	return user.UserID > 0 &&
		(slices.Contains(user.Roles, users.RoleModer) || slices.Contains(user.Roles, users.RoleAdmin))
}

func MonitoringUnaryInterceptor(recorder requestRecorder, auth monitoringAuth) grpc.UnaryServerInterceptor {
	return func(
		ctx context.Context,
		req any,
		info *grpc.UnaryServerInfo,
		handler grpc.UnaryHandler,
	) (any, error) {
		var exempt bool

		ctx, exempt = monitoringUser(ctx, auth)
		if !exempt && info.FullMethod != banExemptMethod {
			if ip, ok := realip.FromContext(ctx); ok {
				recorder.Record(net.ParseIP(ip.String()))
			}
		}

		return handler(ctx, req)
	}
}

func MonitoringStreamInterceptor(recorder requestRecorder, auth monitoringAuth) grpc.StreamServerInterceptor {
	return func(srv any, stream grpc.ServerStream, _ *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		ctx, exempt := monitoringUser(stream.Context(), auth)
		if !exempt {
			if ip, ok := realip.FromContext(ctx); ok {
				recorder.Record(net.ParseIP(ip.String()))
			}
		}

		return handler(srv, &grpcmiddleware.WrappedServerStream{ServerStream: stream, WrappedContext: ctx})
	}
}

func MonitoringGinMiddleware(recorder requestRecorder, auth monitoringAuth) gin.HandlerFunc {
	return func(ctx *gin.Context) {
		if ctx.Request.Method != http.MethodOptions && !ownIPRequest(ctx) {
			user, err := auth.ValidateREST(ctx)
			if err == nil && user.UserID > 0 {
				ctx.Request = ctx.Request.WithContext(
					authn.WithUser(ctx.Request.Context(), user),
				)
			}

			if err != nil || !isMonitoringExempt(user) {
				recorder.Record(net.ParseIP(ctx.ClientIP()))
			}
		}

		ctx.Next()
	}
}
