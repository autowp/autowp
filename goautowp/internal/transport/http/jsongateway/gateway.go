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

const maxJSONBodyBytes = 4 << 20 // Match the native gRPC receive limit.

type Services struct {
	Articles     pb.ArticlesServer
	Attrs        pb.AttrsServer
	Items        pb.ItemsServer
	Map          pb.MapServer
	Pictures     pb.PicturesServer
	Common       pb.AutowpServer
	Achievements pb.AchievementsServer
	Donations    pb.DonationsServer
	Statistics   pb.StatisticsServer
	Votings      pb.VotingsServer
}

// Register exposes the opted-in public methods behind the normal HTTP middleware.
func Register(ctx context.Context, router *gin.Engine, services Services, authentication *auth.Service) error {
	mux := runtime.NewServeMux()
	if err := pb.RegisterArticlesHandlerServer(ctx, mux, services.Articles); err != nil {
		return fmt.Errorf("register articles: %w", err)
	}

	if err := pb.RegisterAttrsHandlerServer(ctx, mux, services.Attrs); err != nil {
		return fmt.Errorf("register specification charts: %w", err)
	}

	if err := pb.RegisterItemsHandlerServer(ctx, mux, services.Items); err != nil {
		return fmt.Errorf("register catalogue specifications: %w", err)
	}

	if err := pb.RegisterMapHandlerServer(ctx, mux, services.Map); err != nil {
		return fmt.Errorf("register map objects: %w", err)
	}

	if err := pb.RegisterPicturesHandlerServer(ctx, mux, services.Pictures); err != nil {
		return fmt.Errorf("register perspective pages: %w", err)
	}

	if err := pb.RegisterAutowpHandlerServer(ctx, mux, services.Common); err != nil {
		return fmt.Errorf("register feedback: %w", err)
	}

	if err := pb.RegisterAchievementsHandlerServer(ctx, mux, services.Achievements); err != nil {
		return fmt.Errorf("register achievements: %w", err)
	}

	if err := pb.RegisterDonationsHandlerServer(ctx, mux, services.Donations); err != nil {
		return fmt.Errorf("register donations: %w", err)
	}

	if err := pb.RegisterStatisticsHandlerServer(ctx, mux, services.Statistics); err != nil {
		return fmt.Errorf("register project statistics: %w", err)
	}

	if err := pb.RegisterVotingsHandlerServer(ctx, mux, services.Votings); err != nil {
		return fmt.Errorf("register votings: %w", err)
	}

	// Only mount methods migrated to the JSON API.
	handle := gin.WrapH(http.StripPrefix("/api", mux))
	router.GET("/api/v3/achievements/statistics", handle)
	router.GET("/api/v3/users/:user_id/achievements", handle)
	router.GET("/api/v3/specification-charts", handle)
	router.GET("/api/v3/specification-charts/:id", handle)
	router.GET("/api/v3/items/specs", handle)
	router.GET("/api/v3/brands/:brand_id/vehicle-types", handle)
	router.GET("/api/v3/twins/brands", handle)
	router.GET("/api/v3/twins/brands/top", handle)
	router.GET("/api/v3/categories/top", handle)
	router.GET("/api/v3/factories/top", handle)
	router.GET("/api/v3/map/objects", handle)
	router.GET("/api/v3/pictures/perspective-pages", handle)
	router.GET("/api/v3/timezones", handle)
	router.GET("/api/v3/project", handle)
	router.GET("/api/v3/statistics/pulse", handle)
	router.GET("/api/v3/donations/transactions", handle)
	router.GET("/api/v3/donations/vehicle-of-the-day", handle)
	router.GET("/api/v3/articles", handle)
	router.GET("/api/v3/articles/:catname", handle)
	router.GET("/api/v3/autowp/recaptcha-config", handle)
	withUser := authenticatedHandler(authentication, handle) //nolint:contextcheck // Gin supplies the request context.
	router.GET("/api/v3/votings/:id", withUser)
	router.GET("/api/v3/voting-variants/:id/voters", handle)
	router.POST("/api/v3/votings/:id/votes", jsonBody, withUser)
	router.POST("/api/v3/feedback", jsonBody, withUser)

	return nil
}

func jsonBody(request *gin.Context) {
	if request.ContentType() != gin.MIMEJSON {
		request.AbortWithStatus(http.StatusUnsupportedMediaType)

		return
	}

	request.Request.Body = http.MaxBytesReader(request.Writer, request.Request.Body, maxJSONBodyBytes)
}

func authenticatedHandler(authentication *auth.Service, handle gin.HandlerFunc) gin.HandlerFunc {
	return func(request *gin.Context) {
		request.Header("Cache-Control", "private, no-store")

		user, err := authentication.ValidateREST(request)
		if err != nil {
			authentication.RESTError(request, err)

			return
		}

		user.IP = net.ParseIP(request.ClientIP())
		request.Request = request.Request.WithContext(auth.WithUser(request.Request.Context(), user))
		handle(request)
	}
}
