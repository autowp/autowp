package jsongateway

import (
	"context"
	"fmt"
	"net"
	"net/http"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/auth"
	"github.com/gin-gonic/gin"
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
)

const maxFeedbackBodyBytes = 4 << 20 // Match the native gRPC receive limit.

// Register exposes the opted-in public services behind the normal HTTP middleware.
func Register(
	ctx context.Context,
	router *gin.Engine,
	articles pb.ArticlesServer,
	common pb.AutowpServer,
	authentication *auth.Service,
) error {
	mux := runtime.NewServeMux()
	if err := pb.RegisterArticlesHandlerServer(ctx, mux, articles); err != nil {
		return fmt.Errorf("register articles: %w", err)
	}

	if err := pb.RegisterAutowpHandlerServer(ctx, mux, common); err != nil {
		return fmt.Errorf("register feedback: %w", err)
	}

	// Autowp also has unrelated annotated methods. Only mount the migrated routes.
	handle := gin.WrapH(http.StripPrefix("/api", mux))
	router.GET("/api/v3/articles", handle)
	router.GET("/api/v3/articles/:catname", handle)
	router.GET("/api/v3/autowp/recaptcha-config", handle)
	send := feedbackHandler(authentication, handle) //nolint:contextcheck // Gin supplies the request context.
	router.POST("/api/v3/feedback", send)

	return nil
}

func feedbackHandler(authentication *auth.Service, handle gin.HandlerFunc) gin.HandlerFunc {
	return func(request *gin.Context) {
		if request.ContentType() != gin.MIMEJSON {
			request.Status(http.StatusUnsupportedMediaType)

			return
		}

		user, err := authentication.ValidateREST(request)
		if err != nil {
			authentication.RESTError(request, err)

			return
		}

		user.IP = net.ParseIP(request.ClientIP())
		request.Request = request.Request.WithContext(auth.WithUser(request.Request.Context(), user))
		request.Request.Body = http.MaxBytesReader(request.Writer, request.Request.Body, maxFeedbackBodyBytes)
		handle(request)
	}
}
