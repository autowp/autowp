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

const catalogueLinkPath = "/api/v3/catalogue/links/:id"

const attributeUserValuesPath = "/api/v3/attrs/user-values"

const itemParentPath = "/api/v3/items/:id/parents/:parent_id"

const pictureItemPath = "/api/v3/pictures/:id/items/:type/:item_id"

const maxJSONBodyBytes = 4 << 20 // Match the native gRPC receive limit.

type Services struct {
	Forums       pb.ForumsServer
	Contacts     pb.ContactsServer
	Users        pb.UsersServer
	Traffic      pb.TrafficServer
	Messaging    pb.MessagingServer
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
	if err := services.registerHandlers(ctx, mux); err != nil {
		return err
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
	router.GET("/api/v3/catalogue/vehicle-of-the-day", handle)
	router.GET("/api/v3/catalogue/top-specification-contributions", handle)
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

	router.GET("/api/v3/moderation/summary", withUser)
	router.GET("/api/v3/traffic/ip", withUser)
	router.GET("/api/v3/forums/me/summary", withUser)
	router.POST("/api/v3/forums/topics", jsonBody, withUser)
	router.PATCH("/api/v3/forums/topics/:id", jsonBody, withUser)
	router.GET("/api/v3/forums/sections/:id", withUser)
	router.GET("/api/v3/forums/sections", withUser)
	router.GET("/api/v3/forums/topics/:id", withUser)
	router.GET("/api/v3/forums/sections/:id/last-topic", withUser)
	router.GET("/api/v3/forums/topics/:id/last-message", withUser)
	router.GET("/api/v3/forums/topics", withUser)
	router.POST("/api/v3/traffic/blacklist", jsonBody, withUser)
	router.POST("/api/v3/traffic/whitelist", jsonBody, withUser)
	router.DELETE("/api/v3/traffic/blacklist/:id", withUser)
	router.DELETE("/api/v3/traffic/whitelist/:id", withUser)
	router.GET("/api/v3/traffic/top", withUser)
	router.GET("/api/v3/traffic/networks", withUser)
	router.GET("/api/v3/traffic/network-addresses", withUser)
	router.POST("/api/v3/traffic/network-bans", jsonBody, withUser)
	router.DELETE("/api/v3/traffic/network-bans", withUser)
	router.POST("/api/v3/traffic/sources", jsonBody, withUser)
	router.PATCH("/api/v3/traffic/sources/:id", jsonBody, withUser)
	router.DELETE("/api/v3/traffic/sources/:id", withUser)
	router.GET("/api/v3/traffic/sources", withUser)
	router.GET("/api/v3/traffic/sources/:id/addresses", withUser)
	router.GET("/api/v3/traffic/whitelist", withUser)
	router.POST("/api/v3/contacts", jsonBody, withUser)
	router.DELETE("/api/v3/contacts/:id", withUser)
	router.GET("/api/v3/contacts/:id", withUser)
	router.GET("/api/v3/contacts", withUser)
	router.POST("/api/v3/users/:user_id/deletion", jsonBody, withUser)
	router.GET("/api/v3/users/lookup", withUser)
	router.GET("/api/v3/users/:user_id", withUser)
	router.GET("/api/v3/users/me", withUser)
	router.PATCH("/api/v3/users/:user_id", jsonBody, withUser)
	router.GET("/api/v3/users/:user_id/preferences", withUser)
	router.DELETE("/api/v3/users/:user_id/comment-notifications", withUser)
	router.PUT("/api/v3/users/:user_id/comment-notifications", withUser)
	router.PUT("/api/v3/account/blacklist/:id", withUser)
	router.DELETE("/api/v3/account/blacklist/:id", withUser)
	router.GET("/api/v3/account/blacklist", withUser)
	router.GET(
		"/api/v3/users",
		userListHandler(withUser, handle), //nolint:contextcheck // Each Gin request supplies its own context.
	)
	router.GET("/api/v3/account/identities", withUser)
	router.DELETE("/api/v3/account/identities/:id", withUser)
	router.DELETE("/api/v3/users/:user_id/avatar", withUser)
	router.POST("/api/v3/account/consents", jsonBody, withUser)
	router.PUT("/api/v3/account/terms-acceptance", jsonBody, withUser)
	router.GET("/api/v3/ratings/users/:id/picture-brands", handle)
	router.GET("/api/v3/ratings/users/:id/comment-fans", handle)
	router.GET("/api/v3/ratings/users/:id/picture-fans", handle)
	router.GET("/api/v3/ratings/users/:id/specification-brands", handle)
	router.GET("/api/v3/items/:id/tree", withUser)
	router.GET("/api/v3/items/:id/vehicle-types", withUser)
	router.GET("/api/v3/brands/:brand_id/new-items", withUser)
	router.GET("/api/v3/items/:id/new-items", withUser)
	router.POST("/api/v3/categories/paths/resolve", jsonBody, withUser)
	router.GET("/api/v3/items/:id", withUser)
	router.POST("/api/v3/items/search", jsonBody, withUser)
	router.POST("/api/v3/items", jsonBody, withUser)
	router.PATCH("/api/v3/items/:id", jsonBody, withUser)
	router.GET(itemParentPath, withUser)
	router.POST("/api/v3/item-parents/search", jsonBody, withUser)
	router.POST("/api/v3/items/:id/parents", jsonBody, withUser)
	router.PATCH(itemParentPath, jsonBody, withUser)
	router.DELETE(itemParentPath, withUser)
	router.POST(itemParentPath+"/transfer", jsonBody, withUser)
	router.GET(itemParentPath+"/translations", withUser)
	router.PUT(itemParentPath+"/translations/:language", jsonBody, withUser)
	router.POST("/api/v3/catalogue/paths/resolve", jsonBody, withUser)
	router.GET(catalogueLinkPath, withUser)
	router.GET("/api/v3/catalogue/links", handle)
	router.DELETE(catalogueLinkPath, withUser)
	router.POST("/api/v3/catalogue/links", jsonBody, withUser)
	router.PUT(catalogueLinkPath, jsonBody, withUser)
	router.GET("/api/v3/items/:id/translations", withUser)
	router.PATCH("/api/v3/items/:id/translations", jsonBody, withUser)
	router.PATCH("/api/v3/items/:id/links", jsonBody, withUser)
	router.PUT("/api/v3/items/:id/translations/:language", jsonBody, withUser)
	router.POST("/api/v3/items/:id/inheritance-refresh", withUser)
	router.PUT("/api/v3/items/:id/subscription", jsonBody, withUser)
	router.POST("/api/v3/pictures/:id/views", withUser)
	router.PUT("/api/v3/pictures/:id/votes/me", jsonBody, withUser)
	router.POST("/api/v3/moderation/vote-templates", jsonBody, withUser)
	router.DELETE("/api/v3/moderation/vote-templates/:id", withUser)
	router.GET("/api/v3/moderation/vote-templates", withUser)
	router.DELETE("/api/v3/pictures/:id/moderator-votes/me", withUser)
	router.PUT("/api/v3/pictures/:id/moderator-votes/me", jsonBody, withUser)
	router.GET("/api/v3/account/picture-summary", withUser)
	router.POST("/api/v3/pictures/:id/normalization", withUser)
	router.POST("/api/v3/pictures/:id/horizontal-flip", withUser)
	router.POST("/api/v3/pictures/:id/filename-correction", withUser)
	router.DELETE("/api/v3/pictures/:id/similar/:similar_id", withUser)
	router.POST("/api/v3/pictures/:id/repair", withUser)
	router.GET("/api/v3/vehicle-rankings/items", withUser)
	router.POST("/api/v3/pictures/lookup", jsonBody, withUser)
	router.POST("/api/v3/pictures/search", jsonBody, withUser)
	router.POST("/api/v3/pictures/gallery", jsonBody, withUser)
	router.GET("/api/v3/pictures/newbox", withUser)
	router.POST("/api/v3/picture-items/search", jsonBody, withUser)
	router.GET(pictureItemPath, withUser)
	router.POST("/api/v3/pictures/:id/items", jsonBody, withUser)
	router.DELETE(pictureItemPath, withUser)
	router.POST("/api/v3/pictures/:id/items/:type/:item_id/transfer", jsonBody, withUser)
	router.PATCH(pictureItemPath, jsonBody, withUser)
	router.PATCH("/api/v3/pictures/:id", jsonBody, withUser)
	router.GET("/api/v3/pictures/:id", withUser)
	router.POST("/api/v3/pictures/pagination", jsonBody, withUser)
	router.DELETE("/api/v3/pictures/:id/replacement", withUser)
	router.PUT("/api/v3/pictures/:id/replacement/acceptance", withUser)
	router.GET("/api/v3/messaging/messages-new-count", withUser)
	router.GET("/api/v3/messaging/messages-summary", withUser)
	router.DELETE("/api/v3/messaging/messages/:id", withUser)
	router.DELETE("/api/v3/messaging/folders/:id/messages", withUser)
	router.POST("/api/v3/messaging/messages", jsonBody, withUser)
	router.GET("/api/v3/messaging/messages", withUser)
	router.GET("/api/v3/attrs/attributes/:id", withUser)
	router.GET("/api/v3/attrs/units", handle)
	router.GET(attributeUserValuesPath, withUser)
	router.PUT(attributeUserValuesPath, jsonBody, withUser)
	router.DELETE(attributeUserValuesPath, withUser)
	router.POST("/api/v3/attrs/user-value-transfers", jsonBody, withUser)
	router.GET("/api/v3/attrs/conflicts", withUser)

	return nil
}

func (services Services) registerHandlers(ctx context.Context, mux *runtime.ServeMux) error {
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

	if err := pb.RegisterForumsHandlerServer(ctx, mux, services.Forums); err != nil {
		return fmt.Errorf("register forums: %w", err)
	}

	if err := pb.RegisterContactsHandlerServer(ctx, mux, services.Contacts); err != nil {
		return fmt.Errorf("register contacts: %w", err)
	}

	if err := pb.RegisterUsersHandlerServer(ctx, mux, services.Users); err != nil {
		return fmt.Errorf("register users: %w", err)
	}

	if err := pb.RegisterTrafficHandlerServer(ctx, mux, services.Traffic); err != nil {
		return fmt.Errorf("register traffic: %w", err)
	}

	if err := pb.RegisterMessagingHandlerServer(ctx, mux, services.Messaging); err != nil {
		return fmt.Errorf("register messaging: %w", err)
	}

	return nil
}

func jsonBody(request *gin.Context) {
	if request.ContentType() != gin.MIMEJSON {
		request.AbortWithStatus(http.StatusUnsupportedMediaType)

		return
	}

	request.Request.Body = http.MaxBytesReader(request.Writer, request.Request.Body, maxJSONBodyBytes)
}

// SSR batches anonymous author previews by ID. The guest response can travel with
// the rendered page. All authenticated requests and custom field sets remain private.
func userListHandler(withUser, handle gin.HandlerFunc) gin.HandlerFunc {
	return func(request *gin.Context) {
		request.Writer.Header().Add("Vary", auth.AuthorizationHeader)

		query := request.Request.URL.Query()
		if request.GetHeader(auth.AuthorizationHeader) != "" || len(query) != 1 || len(query["id"]) == 0 {
			withUser(request)

			return
		}

		request.Header("Cache-Control", "public, max-age=0, must-revalidate")
		guest := auth.User{IP: net.ParseIP(request.ClientIP())}
		request.Request = request.Request.WithContext(auth.WithUser(request.Request.Context(), guest))
		handle(request)
	}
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
