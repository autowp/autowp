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
	Text         pb.TextServer
	Log          pb.LogServer
	Comments     pb.CommentsServer
	Mosts        pb.MostsServer
	Rating       pb.RatingServer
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

	if err := pb.RegisterRatingHandlerServer(ctx, mux, services.Rating); err != nil {
		return fmt.Errorf("register rating: %w", err)
	}

	if err := pb.RegisterMostsHandlerServer(ctx, mux, services.Mosts); err != nil {
		return fmt.Errorf("register mosts: %w", err)
	}

	if err := pb.RegisterCommentsHandlerServer(ctx, mux, services.Comments); err != nil {
		return fmt.Errorf("register comments: %w", err)
	}

	if err := pb.RegisterLogHandlerServer(ctx, mux, services.Log); err != nil {
		return fmt.Errorf("register log: %w", err)
	}

	if err := pb.RegisterTextHandlerServer(ctx, mux, services.Text); err != nil {
		return fmt.Errorf("register text: %w", err)
	}

	// Only mount methods migrated to the JSON API.
	handle := gin.WrapH(http.StripPrefix("/api", mux))
	router.GET("/api/v3/brands/top", handle)
	router.GET("/api/v3/persons/top", handle)
	router.GET("/api/v3/brands", handle)
	router.GET("/api/v3/brands/:brand_id/sections", handle)
	router.GET("/api/v3/brands/icons", handle)
	router.GET("/api/v3/catalogue/languages", handle)
	router.GET("/api/v3/ratings/users/details", handle)
	router.GET("/api/v3/ratings/users/pictures", handle)
	router.GET("/api/v3/ratings/users/comments", handle)
	router.GET("/api/v3/ratings/users/picture-likes", handle)
	router.GET("/api/v3/ratings/users/specifications", handle)
	router.GET("/api/v3/vehicle-rankings/menu", handle)
	router.GET("/api/v3/attrs/attribute-types", handle)
	router.GET("/api/v3/attrs/zones/:id/attributes", handle)
	router.GET("/api/v3/attrs/zones", handle)
	router.GET("/api/v3/items/:id/specifications", handle)
	router.GET("/api/v3/items/:id/child-specifications", handle)
	router.GET("/api/v3/pictures/perspectives", handle)
	router.GET("/api/v3/map/pictures", handle)
	router.GET("/api/v3/comments/:id/page", handle)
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
	router.GET("/api/v3/catalogue/initials", withUser)
	router.GET("/api/v3/catalogue/vehicle-initials", withUser)
	router.GET("/api/v3/items/vehicle-types", withUser)
	router.GET("/api/v3/catalogue/statistics", withUser)
	router.GET("/api/v3/attrs/attributes", withUser)
	router.GET("/api/v3/attrs/list-options", withUser)
	router.GET("/api/v3/attrs/values", withUser)
	router.GET("/api/v3/pictures/:id/canonical-route", withUser)
	router.GET("/api/v3/pictures/inbox", withUser)
	router.GET("/api/v3/comments/:id/votes", withUser)
	router.PUT("/api/v3/discussions/:type_id/:item_id/subscription", withUser)
	router.DELETE("/api/v3/discussions/:type_id/:item_id/subscription", withUser)
	router.PUT("/api/v3/discussions/:type_id/:item_id/read-position", jsonBody, withUser)
	router.PUT("/api/v3/comments/:id/discussion", jsonBody, withUser)
	router.PUT("/api/v3/comments/:id/votes/me", jsonBody, withUser)
	router.POST("/api/v3/comments", jsonBody, withUser)
	router.GET("/api/v3/comments", withUser)
	router.GET("/api/v3/comments/:id", withUser)
	router.PATCH("/api/v3/comments/:id", jsonBody, withUser)
	router.GET("/api/v3/events", withUser)
	router.GET("/api/v3/texts/:id", withUser)
	router.GET("/api/v3/votings/:id", withUser)
	router.GET("/api/v3/voting-variants/:id/voters", handle)
	router.POST("/api/v3/votings/:id/votes", jsonBody, withUser)
	router.POST("/api/v3/content-reports", jsonBody, withUser)
	router.GET("/api/v3/content-reports", withUser)
	router.PUT("/api/v3/content-reports/:id/resolution", jsonBody, withUser)
	router.POST("/api/v3/gdpr/objections", jsonBody, withUser)
	router.GET("/api/v3/gdpr/objections", withUser)
	router.DELETE("/api/v3/gdpr/objections/:id", withUser)
	router.GET("/api/v3/gdpr/objections/:id/source-text", withUser)
	router.PUT("/api/v3/gdpr/objections/:id/hit-acknowledgement", jsonBody, withUser)
	router.GET("/api/v3/gdpr/objections/:id/affected-pictures", withUser)
	router.GET("/api/v3/gdpr/objections/:id/cleanup-candidates", withUser)
	router.POST("/api/v3/gdpr/objections/:id/cleanup-candidates", jsonBody, withUser)
	router.PUT("/api/v3/gdpr/cleanup-candidates/:id/resolution", jsonBody, withUser)
	router.POST("/api/v3/gdpr/authors/:item_id/suppression", jsonBody, withUser)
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
