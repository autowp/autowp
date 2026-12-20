package goautowp

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/Nerzal/gocloak/v14"
	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/achievements"
	"github.com/autowp/goautowp/internal/articles"
	"github.com/autowp/goautowp/internal/attrs"
	"github.com/autowp/goautowp/internal/audit"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/autowp/goautowp/internal/ban"
	"github.com/autowp/goautowp/internal/catalogue"
	"github.com/autowp/goautowp/internal/comments"
	"github.com/autowp/goautowp/internal/compliance"
	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/contacts"
	"github.com/autowp/goautowp/internal/contentreport"
	"github.com/autowp/goautowp/internal/donations"
	"github.com/autowp/goautowp/internal/duplicatefinder"
	"github.com/autowp/goautowp/internal/email"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/feedback"
	"github.com/autowp/goautowp/internal/forums"
	"github.com/autowp/goautowp/internal/hosts"
	"github.com/autowp/goautowp/internal/i18nbundle"
	"github.com/autowp/goautowp/internal/image/storage"
	"github.com/autowp/goautowp/internal/inboxbrands"
	"github.com/autowp/goautowp/internal/index"
	"github.com/autowp/goautowp/internal/itemofday"
	"github.com/autowp/goautowp/internal/itemofdaycache"
	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/log"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/maps"
	"github.com/autowp/goautowp/internal/messaging"
	"github.com/autowp/goautowp/internal/mosts"
	"github.com/autowp/goautowp/internal/pictures"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/statistics"
	"github.com/autowp/goautowp/internal/telegram"
	"github.com/autowp/goautowp/internal/textstorage"
	"github.com/autowp/goautowp/internal/traffic"
	achievementsgrpc "github.com/autowp/goautowp/internal/transport/grpc/achievements"
	articlesgrpc "github.com/autowp/goautowp/internal/transport/grpc/articles"
	attrsgrpc "github.com/autowp/goautowp/internal/transport/grpc/attrs"
	autowpgrpc "github.com/autowp/goautowp/internal/transport/grpc/autowp"
	"github.com/autowp/goautowp/internal/transport/grpc/commentextractor"
	commentsgrpc "github.com/autowp/goautowp/internal/transport/grpc/comments"
	contactsgrpc "github.com/autowp/goautowp/internal/transport/grpc/contacts"
	"github.com/autowp/goautowp/internal/transport/grpc/dfdistanceextractor"
	donationsgrpc "github.com/autowp/goautowp/internal/transport/grpc/donations"
	forumsgrpc "github.com/autowp/goautowp/internal/transport/grpc/forums"
	"github.com/autowp/goautowp/internal/transport/grpc/ipextractor"
	"github.com/autowp/goautowp/internal/transport/grpc/itemextractor"
	"github.com/autowp/goautowp/internal/transport/grpc/itemparentextractor"
	itemsgrpc "github.com/autowp/goautowp/internal/transport/grpc/items"
	loggrpc "github.com/autowp/goautowp/internal/transport/grpc/log"
	mapgrpc "github.com/autowp/goautowp/internal/transport/grpc/maps"
	messaginggrpc "github.com/autowp/goautowp/internal/transport/grpc/messaging"
	mostsgrpc "github.com/autowp/goautowp/internal/transport/grpc/mosts"
	"github.com/autowp/goautowp/internal/transport/grpc/parentcacheextractor"
	"github.com/autowp/goautowp/internal/transport/grpc/pictureextractor"
	"github.com/autowp/goautowp/internal/transport/grpc/pictureitemextractor"
	picturesgrpc "github.com/autowp/goautowp/internal/transport/grpc/pictures"
	ratinggrpc "github.com/autowp/goautowp/internal/transport/grpc/rating"
	statisticsgrpc "github.com/autowp/goautowp/internal/transport/grpc/statistics"
	textgrpc "github.com/autowp/goautowp/internal/transport/grpc/text"
	trafficgrpc "github.com/autowp/goautowp/internal/transport/grpc/traffic"
	"github.com/autowp/goautowp/internal/transport/grpc/userextractor"
	usersgrpc "github.com/autowp/goautowp/internal/transport/grpc/users"
	votingsgrpc "github.com/autowp/goautowp/internal/transport/grpc/votings"
	itemshttp "github.com/autowp/goautowp/internal/transport/http/items"
	pictureshttp "github.com/autowp/goautowp/internal/transport/http/pictures"
	usershttp "github.com/autowp/goautowp/internal/transport/http/users"
	yoomoneyhttp "github.com/autowp/goautowp/internal/transport/http/yoomoney"
	"github.com/autowp/goautowp/internal/transport/middleware"
	messagingws "github.com/autowp/goautowp/internal/transport/websocket/messaging"
	picturesws "github.com/autowp/goautowp/internal/transport/websocket/pictures"
	"github.com/autowp/goautowp/internal/users"
	"github.com/autowp/goautowp/internal/util"
	"github.com/autowp/goautowp/internal/votings"
	"github.com/doug-martin/goqu/v9"
	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	grpclogging "github.com/grpc-ecosystem/go-grpc-middleware/v2/interceptors/logging"
	"github.com/grpc-ecosystem/go-grpc-middleware/v2/interceptors/realip"
	"github.com/grpc-ecosystem/go-grpc-middleware/v2/interceptors/recovery"
	"github.com/improbable-eng/grpc-web/go/grpcweb"
	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"
)

const readHeaderTimeout = time.Second * 30

// Container Container.
type Container struct {
	mu sync.Mutex

	achievementsRepository       *achievements.Repository
	achievementsGrpcServer       *achievementsgrpc.Server
	articlesGRPCServer           *articlesgrpc.Server
	articlesRepository           *articles.Repository
	attrsRepository              *attrs.Repository
	autowpDB                     *sql.DB
	banRepository                *ban.Repository
	banChecker                   *middleware.BanChecker
	catalogue                    *catalogue.Service
	commentsRepository           *comments.Repository
	mostsRepository              *mosts.Repository
	config                       config.Config
	commentsGrpcServer           *commentsgrpc.Server
	mostsGrpcServer              *mostsgrpc.Server
	contactsGrpcServer           *contactsgrpc.Server
	contactsRepository           *contacts.Repository
	duplicateFinder              *duplicatefinder.Finder
	donationsGrpcServer          *donationsgrpc.Server
	donationsRepository          *donations.Repository
	contentReports               *contentreport.Repository
	complianceRepository         *compliance.Repository
	emailSender                  email.Sender
	events                       *audit.Recorder
	feedback                     *feedback.Repository
	forums                       *forums.Repository
	goquDB                       *goqu.Database
	grpcServer                   *autowpgrpc.Server
	hostsManager                 *hosts.Manager
	imageStorage                 *storage.Storage
	i18n                         *i18nbundle.I18n
	itemOfDayRepository          *itemofday.Repository
	itemsGrpcServer              *itemsgrpc.Server
	itemOfDayCached              *itemofdaycache.Cache
	inboxBrandsCached            *inboxbrands.Cache
	itemParentLanguageRepository *items.ItemParentLanguageRepository
	ratingGrpcServer             *ratinggrpc.Server
	votingsGrpcServer            *votingsgrpc.Server
	itemsRepository              *items.Repository
	keyCloak                     *gocloak.GoCloak
	messagingGrpcServer          *messaginggrpc.Server
	messagingRepository          *messaging.Repository
	messagingHub                 *messaging.Hub
	messagingWS                  *messagingws.Server
	publicHTTPServer             *http.Server
	publicRouter                 http.HandlerFunc
	grpcServerWithServices       *grpc.Server
	telegramService              *telegram.Service
	textGrpcServer               *textgrpc.Server
	traffic                      *traffic.Repository
	trafficRecorder              *traffic.Recorder
	trafficGrpcServer            *trafficgrpc.Server
	votingsRepository            *votings.Repository
	usersRepository              *users.Repository
	usersGrpcServer              *usersgrpc.Server
	redis                        *redis.Client
	auth                         *authn.Service
	mapRepository                *maps.Repository
	mapGrpcServer                *mapgrpc.Server
	picturesRepository           *pictures.Repository
	picturesGrpcServer           *picturesgrpc.Server
	picturesHub                  *pictures.Hub
	picturesWS                   *picturesws.Server
	statisticsGrpcServer         *statisticsgrpc.Server
	statisticsRepository         *statistics.Repository
	forumsGrpcServer             *forumsgrpc.Server
	attrsGRPCServer              *attrsgrpc.Server
	textStorageRepository        *textstorage.Repository
	yoomoneyHandler              *yoomoneyhttp.Server
	logRepository                *log.Repository
	LogGrpcServer                *loggrpc.Server
}

// NewContainer constructor.
func NewContainer(cfg config.Config) *Container {
	return &Container{
		config: cfg,
	}
}

func (s *Container) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.closeLocked()
}

func (s *Container) GoquDB(ctx context.Context) (*goqu.Database, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.goquDBLocked(ctx)
}

func (s *Container) BanRepository(ctx context.Context) (*ban.Repository, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.banRepositoryLocked(ctx)
}

// BanChecker returns the shared ban lookup used by the gRPC interceptors and the REST middleware -
// one instance, so they share its cache.
func (s *Container) BanChecker(ctx context.Context) (*middleware.BanChecker, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.banCheckerLocked(ctx)
}

func (s *Container) Catalogue(ctx context.Context) (*catalogue.Service, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.catalogueLocked(ctx)
}

func (s *Container) CommentsRepository(ctx context.Context) (*comments.Repository, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.commentsRepositoryLocked(ctx)
}

func (s *Container) MostsRepository(ctx context.Context) (*mosts.Repository, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.mostsRepositoryLocked(ctx)
}

func (s *Container) Config() config.Config {
	return s.config
}

func (s *Container) AttrsRepository(ctx context.Context) (*attrs.Repository, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.attrsRepositoryLocked(ctx)
}

func (s *Container) ContactsRepository(ctx context.Context) (*contacts.Repository, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.contactsRepositoryLocked(ctx)
}

func (s *Container) DuplicateFinder(ctx context.Context) (*duplicatefinder.Finder, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.duplicateFinderLocked(ctx)
}

func (s *Container) Feedback() (*feedback.Repository, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.feedbackLocked()
}

func (s *Container) IPExtractor(ctx context.Context) (*ipextractor.Extractor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.ipExtractorLocked(ctx)
}

func (s *Container) HostsManager() *hosts.Manager {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.hostsManagerLocked()
}

func (s *Container) LogRepository(ctx context.Context) (*log.Repository, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.logRepositoryLocked(ctx)
}

func (s *Container) PicturesRepository(ctx context.Context) (*pictures.Repository, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.picturesRepositoryLocked(ctx)
}

// PicturesHub is the in-process registry of live /ws/pictures connections for this pod.
func (s *Container) PicturesHub() *pictures.Hub {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.picturesHubLocked()
}

func (s *Container) PicturesWS() *picturesws.Server {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.picturesWSLocked()
}

func (s *Container) PublicHTTPServer(ctx context.Context) (*http.Server, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.publicHTTPServerLocked(ctx)
}

func (s *Container) ItemsREST(ctx context.Context) (*itemshttp.Server, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.itemsRESTLocked(ctx)
}

func (s *Container) UsersREST(ctx context.Context) (*usershttp.Server, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.usersRESTLocked(ctx)
}

func (s *Container) PicturesREST(ctx context.Context) (*pictureshttp.Server, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.picturesRESTLocked(ctx)
}

func (s *Container) PublicRouter(ctx context.Context) (http.HandlerFunc, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.publicRouterLocked(ctx)
}

func (s *Container) GRPCServerWithServices(ctx context.Context) (*grpc.Server, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.grpcServerWithServicesLocked(ctx)
}

func (s *Container) TelegramService(ctx context.Context) (*telegram.Service, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.telegramServiceLocked(ctx)
}

func (s *Container) Traffic(ctx context.Context) (*traffic.Repository, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.trafficLocked(ctx)
}

func (s *Container) CommentExtractor(ctx context.Context) (*commentextractor.Extractor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.commentExtractorLocked(ctx)
}

func (s *Container) UserExtractor(ctx context.Context) (*userextractor.Extractor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.userExtractorLocked(ctx)
}

func (s *Container) VotingsRepository(ctx context.Context) (*votings.Repository, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.votingsRepositoryLocked(ctx)
}

func (s *Container) UsersRepository(ctx context.Context) (*users.Repository, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.usersRepositoryLocked(ctx)
}

func (s *Container) I18n() (*i18nbundle.I18n, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.i18nLocked()
}

func (s *Container) ItemsRepository(ctx context.Context) (*items.Repository, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.itemsRepositoryLocked(ctx)
}

func (s *Container) ItemParentLanguageRepository(ctx context.Context) (*items.ItemParentLanguageRepository, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.itemParentLanguageRepositoryLocked(ctx)
}

func (s *Container) ItemExtractor() *itemextractor.Extractor {
	return itemextractor.New(itemextractor.Dependencies{
		ItemsRepository:      s.ItemsRepository,
		PicturesRepository:   s.PicturesRepository,
		AttrsRepository:      s.AttrsRepository,
		CommentsRepository:   s.CommentsRepository,
		ItemOfDayRepository:  s.ItemOfDayRepository,
		ImageStorage:         s.ImageStorage,
		I18n:                 s.I18n,
		PictureExtractor:     func() itemextractor.PictureExtractor { return s.PictureExtractor() },
		PictureItemExtractor: s.PictureItemExtractor,
		ItemParentExtractor:  s.ItemParentExtractor,
	})
}

func (s *Container) PictureItemExtractor() *pictureitemextractor.Extractor {
	return pictureitemextractor.New(
		s.ItemsRepository,
		s.PicturesRepository,
		s.ItemExtractor(),
		s.PictureExtractor(),
		s.ItemParentCacheExtractor,
	)
}

func (s *Container) PictureExtractor() *pictureextractor.Extractor {
	return pictureextractor.New(pictureextractor.Dependencies{
		PicturesRepository:    s.PicturesRepository,
		ItemsRepository:       s.ItemsRepository,
		CommentsRepository:    s.CommentsRepository,
		I18n:                  s.I18n,
		ImageStorage:          s.ImageStorage,
		TextStorageRepository: s.TextStorageRepository,
		DfDistanceExtractor:   s.DfDistanceExtractor,
		PictureItemExtractor:  s.PictureItemExtractor,
		ItemExtractor:         func() pictureextractor.ItemExtractor { return s.ItemExtractor() },
	})
}

func (s *Container) ItemParentCacheExtractor(ctx context.Context) (*parentcacheextractor.Extractor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	repository, err := s.itemsRepositoryLocked(ctx)
	if err != nil {
		return nil, err
	}

	return parentcacheextractor.New(repository, s.ItemExtractor()), nil
}

func (s *Container) DfDistanceExtractor(ctx context.Context) (*dfdistanceextractor.Extractor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	repository, err := s.picturesRepositoryLocked(ctx)
	if err != nil {
		return nil, err
	}

	return dfdistanceextractor.New(repository, s.PictureExtractor()), nil
}

func (s *Container) ItemParentExtractor() *itemparentextractor.Extractor {
	return itemparentextractor.New(
		s.ItemsRepository,
		s.PicturesRepository,
		s.ItemExtractor(),
		s.PictureExtractor(),
	)
}

func (s *Container) Auth(ctx context.Context) (*authn.Service, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.authLocked(ctx)
}

func (s *Container) GRPCServer(ctx context.Context) (*autowpgrpc.Server, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.grpcServerLocked(ctx)
}

func (s *Container) StatisticsGRPCServer(ctx context.Context) (*statisticsgrpc.Server, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.statisticsGRPCServerLocked(ctx)
}

func (s *Container) StatisticsRepository(ctx context.Context) (*statistics.Repository, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.statisticsRepositoryLocked(ctx)
}

func (s *Container) TextGRPCServer(ctx context.Context) (*textgrpc.Server, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.textGRPCServerLocked(ctx)
}

func (s *Container) TrafficGRPCServer(ctx context.Context) (*trafficgrpc.Server, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.trafficGRPCServerLocked(ctx)
}

func (s *Container) UsersGRPCServer(ctx context.Context) (*usersgrpc.Server, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.usersGRPCServerLocked(ctx)
}

func (s *Container) VotingsGRPCServer(ctx context.Context) (*votingsgrpc.Server, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.votingsGRPCServerLocked(ctx)
}

func (s *Container) RatingGRPCServer(ctx context.Context) (*ratinggrpc.Server, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.ratingGRPCServerLocked(ctx)
}

func (s *Container) ItemOfDayCached(ctx context.Context) (*itemofdaycache.Cache, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.itemOfDayCachedLocked(ctx)
}

func (s *Container) ItemsGRPCServer(ctx context.Context) (*itemsgrpc.Server, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.itemsGRPCServerLocked(ctx)
}

func (s *Container) MostsGRPCServer(ctx context.Context) (*mostsgrpc.Server, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.mostsGRPCServerLocked(ctx)
}

func (s *Container) CommentsGRPCServer(ctx context.Context) (*commentsgrpc.Server, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.commentsGRPCServerLocked(ctx)
}

func (s *Container) ArticlesGRPCServer(ctx context.Context) (*articlesgrpc.Server, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.articlesGRPCServerLocked(ctx)
}

func (s *Container) ArticlesRepository(ctx context.Context) (*articles.Repository, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.articlesRepositoryLocked(ctx)
}

func (s *Container) AttrsGRPCServer(ctx context.Context) (*attrsgrpc.Server, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.attrsGRPCServerLocked(ctx)
}

func (s *Container) ContactsGRPCServer(ctx context.Context) (*contactsgrpc.Server, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.contactsGRPCServerLocked(ctx)
}

func (s *Container) LogGRPCServer(ctx context.Context) (*loggrpc.Server, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.logGRPCServerLocked(ctx)
}

func (s *Container) PicturesGRPCServer(ctx context.Context) (*picturesgrpc.Server, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.picturesGRPCServerLocked(ctx)
}

func (s *Container) MapGRPCServer(ctx context.Context) (*mapgrpc.Server, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.mapGRPCServerLocked(ctx)
}

func (s *Container) MapRepository(ctx context.Context) (*maps.Repository, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.mapRepositoryLocked(ctx)
}

func (s *Container) DonationsGRPCServer(ctx context.Context) (*donationsgrpc.Server, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.donationsGRPCServerLocked(ctx)
}

func (s *Container) DonationsRepository(ctx context.Context) (*donations.Repository, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.donationsRepositoryLocked(ctx)
}

func (s *Container) ForumsGRPCServer(ctx context.Context) (*forumsgrpc.Server, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.forumsGRPCServerLocked(ctx)
}

func (s *Container) MessagingGRPCServer(ctx context.Context) (*messaginggrpc.Server, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.messagingGRPCServerLocked(ctx)
}

func (s *Container) Forums(ctx context.Context) (*forums.Repository, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.forumsLocked(ctx)
}

func (s *Container) ItemOfDayRepository(ctx context.Context) (*itemofday.Repository, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.itemOfDayRepositoryLocked(ctx)
}

func (s *Container) MessagingRepository(ctx context.Context) (*messaging.Repository, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.messagingRepositoryLocked(ctx)
}

func (s *Container) AchievementsRepository(ctx context.Context) (*achievements.Repository, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.achievementsRepositoryLocked(ctx)
}

func (s *Container) AchievementsGRPCServer(ctx context.Context) (*achievementsgrpc.Server, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.achievementsGRPCServerLocked(ctx)
}

// MessagingHub is the in-process registry of live /ws/messages connections for this pod.
func (s *Container) MessagingHub() *messaging.Hub {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.messagingHubLocked()
}

func (s *Container) MessagingWS(ctx context.Context) (*messagingws.Server, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.messagingWSLocked(ctx)
}

func (s *Container) Keycloak() *gocloak.GoCloak {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.keycloakLocked()
}

func (s *Container) EmailSender() email.Sender {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.emailSenderLocked()
}

func (s *Container) SetEmailSender(emailSender email.Sender) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.setEmailSenderLocked(emailSender)
}

func (s *Container) Events(ctx context.Context) (*audit.Recorder, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.eventsLocked(ctx)
}

func (s *Container) ImageStorage(ctx context.Context) (*storage.Storage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.imageStorageLocked(ctx)
}

func (s *Container) Redis() (*redis.Client, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.redisLocked()
}

func (s *Container) Index(ctx context.Context) (*index.Cache, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.indexLocked(ctx)
}

func (s *Container) TextStorageRepository(ctx context.Context) (*textstorage.Repository, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.textStorageRepositoryLocked(ctx)
}

func (s *Container) YoomoneyHandler(ctx context.Context) (*yoomoneyhttp.Server, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.yoomoneyHandlerLocked(ctx)
}

// --- lock-holding factory implementations (call these from other *Locked methods) ---

func (s *Container) closeLocked() error {
	s.banRepository = nil
	s.banChecker = nil
	s.catalogue = nil
	s.commentsRepository = nil
	s.contactsRepository = nil
	s.duplicateFinder = nil
	s.traffic = nil
	s.usersRepository = nil
	s.feedback = nil

	if s.autowpDB != nil {
		err := s.autowpDB.Close()
		if err != nil {
			logging.Error(err.Error())
		}

		s.autowpDB = nil
	}

	/*if s.goquDB != nil {
		s.goquDB.Close()
		s.goquDB = nil
	}*/

	return nil
}

func (s *Container) goquDBLocked(ctx context.Context) (*goqu.Database, error) {
	if s.goquDB != nil {
		return s.goquDB, nil
	}

	start := time.Now()

	const (
		connectionTimeout = 60 * time.Second
		reconnectDelay    = 100 * time.Millisecond
	)

	logging.Info("Waiting for postgres (goqu)")

	var (
		db  *sql.DB
		err error
	)

	for {
		db, err = sql.Open("postgres", s.config.PostgresDSN)
		if err != nil {
			return nil, fmt.Errorf("goautowp.goquDBLocked: Open: %w", err)
		}

		err = db.PingContext(ctx)
		if err == nil {
			logging.Info("Started.")

			break
		}

		if time.Since(start) > connectionTimeout {
			return nil, errutil.Wrap(err, "goautowp.goquDBLocked: PingContext")
		}

		logging.Info(".")
		time.Sleep(reconnectDelay)
	}

	// Left at database/sql's own default (MaxOpenConns unbounded, MaxIdleConns 2), a burst of
	// concurrent requests in this single process can open enough connections on its own to hit
	// Postgres' server-side max_connections, starving every other client - these bounds cap this
	// process' share instead.
	db.SetMaxOpenConns(s.config.PostgresPool.MaxOpenConns)
	db.SetMaxIdleConns(s.config.PostgresPool.MaxIdleConns)
	db.SetConnMaxLifetime(s.config.PostgresPool.ConnMaxLifetime)
	db.SetConnMaxIdleTime(s.config.PostgresPool.ConnMaxIdleTime)

	s.goquDB = goqu.New("postgres", db)

	return s.goquDB, nil
}

func (s *Container) banRepositoryLocked(ctx context.Context) (*ban.Repository, error) {
	if s.banRepository == nil {
		db, err := s.goquDBLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.banRepository, err = ban.NewRepository(db)
		if err != nil {
			return nil, fmt.Errorf("goautowp.banRepositoryLocked: NewRepository: %w", err)
		}
	}

	return s.banRepository, nil
}

func (s *Container) banCheckerLocked(ctx context.Context) (*middleware.BanChecker, error) {
	if s.banChecker == nil {
		banRepository, err := s.banRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.banChecker = middleware.NewBanChecker(banRepository)
	}

	return s.banChecker, nil
}

func (s *Container) catalogueLocked(ctx context.Context) (*catalogue.Service, error) {
	if s.catalogue == nil {
		db, err := s.goquDBLocked(ctx)
		if err != nil {
			return nil, err
		}

		pgDB, err := s.goquDBLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.catalogue, err = catalogue.New(db, pgDB)
		if err != nil {
			return nil, fmt.Errorf("goautowp.catalogueLocked: New: %w", err)
		}
	}

	return s.catalogue, nil
}

func (s *Container) commentsRepositoryLocked(ctx context.Context) (*comments.Repository, error) {
	if s.commentsRepository == nil {
		db, err := s.goquDBLocked(ctx)
		if err != nil {
			return nil, err
		}

		usersRepository, err := s.usersRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		messagingRepository, err := s.messagingRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.commentsRepository = comments.NewRepository(
			db,
			usersRepository,
			messagingRepository,
			s.hostsManagerLocked(),
			func(ctx context.Context, authorID int64) error {
				achievementsRepository, err := s.achievementsRepositoryLocked(ctx)
				if err != nil {
					return err
				}

				return achievementsRepository.GrantCommentPosted(ctx, authorID)
			},
		)
	}

	return s.commentsRepository, nil
}

func (s *Container) mostsRepositoryLocked(ctx context.Context) (*mosts.Repository, error) {
	if s.mostsRepository == nil {
		db, err := s.goquDBLocked(ctx)
		if err != nil {
			return nil, err
		}

		itemsRepository, err := s.itemsRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		attrsRepository, err := s.attrsRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.mostsRepository = mosts.NewRepository(db, itemsRepository, attrsRepository)
	}

	return s.mostsRepository, nil
}

func (s *Container) attrsRepositoryLocked(ctx context.Context) (*attrs.Repository, error) {
	if s.attrsRepository == nil {
		db, err := s.goquDBLocked(ctx)
		if err != nil {
			return nil, err
		}

		i18n, err := s.i18nLocked()
		if err != nil {
			return nil, err
		}

		itemsRepository, err := s.itemsRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		picturesRepository, err := s.picturesRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		is, err := s.imageStorageLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.attrsRepository = attrs.NewRepository(
			db, i18n, itemsRepository, picturesRepository, is,
			func(ctx context.Context, userID int64) error {
				achievementsRepository, err := s.achievementsRepositoryLocked(ctx)
				if err != nil {
					return err
				}

				return achievementsRepository.GrantSpecValueSet(ctx, userID)
			},
			func(ctx context.Context, userID int64) error {
				usersRepository, err := s.usersRepositoryLocked(ctx)
				if err != nil {
					return err
				}

				return usersRepository.InvalidateSpecsVolume(ctx, userID)
			},
		)
	}

	return s.attrsRepository, nil
}

func (s *Container) contactsRepositoryLocked(ctx context.Context) (*contacts.Repository, error) {
	if s.contactsRepository == nil {
		db, err := s.goquDBLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.contactsRepository = contacts.NewRepository(db)
	}

	return s.contactsRepository, nil
}

func (s *Container) duplicateFinderLocked(ctx context.Context) (*duplicatefinder.Finder, error) {
	if s.duplicateFinder == nil {
		db, err := s.goquDBLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.duplicateFinder, err = duplicatefinder.New(db, s.Config().RabbitMQ, s.Config().DuplicateFinder)
		if err != nil {
			return nil, fmt.Errorf("goautowp.duplicateFinderLocked: New: %w", err)
		}
	}

	return s.duplicateFinder, nil
}

func (s *Container) feedbackLocked() (*feedback.Repository, error) {
	if s.feedback == nil {
		s.feedback = feedback.NewRepository(s.Config().Feedback, s.emailSenderLocked())
	}

	return s.feedback, nil
}

func (s *Container) contentReportsRepositoryLocked(ctx context.Context) (*contentreport.Repository, error) {
	if s.contentReports == nil {
		db, err := s.goquDBLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.contentReports = contentreport.NewRepository(db)
	}

	return s.contentReports, nil
}

func (s *Container) ipExtractorLocked(ctx context.Context) (*ipextractor.Extractor, error) {
	banRepository, err := s.banRepositoryLocked(ctx)
	if err != nil {
		return nil, err
	}

	userRepository, err := s.usersRepositoryLocked(ctx)
	if err != nil {
		return nil, err
	}

	userExtractor, err := s.userExtractorLocked(ctx)
	if err != nil {
		return nil, err
	}

	return ipextractor.New(banRepository, userRepository, userExtractor), nil
}

func (s *Container) hostsManagerLocked() *hosts.Manager {
	if s.hostsManager == nil {
		s.hostsManager = hosts.NewManager(s.Config().Languages)
	}

	return s.hostsManager
}

func (s *Container) logRepositoryLocked(ctx context.Context) (*log.Repository, error) {
	if s.logRepository == nil {
		db, err := s.goquDBLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.logRepository = log.NewRepository(db)
	}

	return s.logRepository, nil
}

func (s *Container) complianceRepositoryLocked(ctx context.Context) (*compliance.Repository, error) {
	if s.complianceRepository == nil {
		db, err := s.goquDBLocked(ctx)
		if err != nil {
			return nil, err
		}

		textStorageRepository, err := s.textStorageRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.complianceRepository = compliance.NewRepository(db, textStorageRepository)
	}

	return s.complianceRepository, nil
}

func (s *Container) picturesRepositoryLocked(ctx context.Context) (*pictures.Repository, error) {
	if s.picturesRepository == nil {
		db, err := s.goquDBLocked(ctx)
		if err != nil {
			return nil, err
		}

		is, err := s.imageStorageLocked(ctx)
		if err != nil {
			return nil, err
		}

		textStorageRepository, err := s.textStorageRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		itemsRepository, err := s.itemsRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		complianceRepository, err := s.complianceRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		cfg := s.Config()

		redisClient, err := s.redisLocked()
		if err != nil {
			return nil, err
		}

		s.picturesRepository = pictures.NewRepository(pictures.RepositoryDependencies{
			DB:                    db,
			ImageStorage:          is,
			TextStorageRepository: textStorageRepository,
			ItemsRepository:       itemsRepository,
			ComplianceRepository:  complianceRepository,
			RabbitMQ:              cfg.RabbitMQ,
			DuplicateFinderConfig: cfg.DuplicateFinder,
			BeforePictureDeleted: func(id int64) error {
				commentsRepository, err := s.commentsRepositoryLocked(ctx)
				if err != nil {
					return err
				}

				return commentsRepository.DeleteTopic(ctx, schema.CommentMessageTypeIDPictures, id)
			},
			AfterPictureAccepted: func(ctx context.Context) error {
				// Best-effort: a missed live-reload ping isn't worth failing the accept.
				if err := pictures.PublishAccepted(ctx, redisClient); err != nil {
					logging.Error(err.Error())
				}

				return nil
			},
			AfterPictureAcceptedAchievements: func(ctx context.Context, ownerID sql.NullInt64, moderatorID int64) error {
				achievementsRepository, err := s.achievementsRepositoryLocked(ctx)
				if err != nil {
					return err
				}

				return achievementsRepository.GrantPictureAccepted(ctx, ownerID, moderatorID)
			},
			AfterPictureQueuedForRemoval: func(ctx context.Context, moderatorID int64) error {
				achievementsRepository, err := s.achievementsRepositoryLocked(ctx)
				if err != nil {
					return err
				}

				return achievementsRepository.GrantPictureQueuedForRemoval(ctx, moderatorID)
			},
		})
	}

	return s.picturesRepository, nil
}

func (s *Container) picturesHubLocked() *pictures.Hub {
	if s.picturesHub == nil {
		s.picturesHub = pictures.NewHub()
	}

	return s.picturesHub
}

func (s *Container) picturesWSLocked() *picturesws.Server {
	if s.picturesWS == nil {
		s.picturesWS = picturesws.NewServer(s.picturesHubLocked(), s.config.PublicRest.Cors.Origin)
	}

	return s.picturesWS
}

func (s *Container) publicHTTPServerLocked(ctx context.Context) (*http.Server, error) {
	if s.publicHTTPServer == nil {
		cfg := s.Config()

		handler, err := s.publicRouterLocked(ctx)
		if err != nil {
			return nil, fmt.Errorf("PublicRouter(): %w", err)
		}

		s.publicHTTPServer = &http.Server{
			Addr:              cfg.PublicRest.Listen,
			Handler:           handler,
			ReadHeaderTimeout: readHeaderTimeout,
		}
	}

	return s.publicHTTPServer, nil
}

func (s *Container) itemsRESTLocked(ctx context.Context) (*itemshttp.Server, error) {
	itemsRepo, err := s.itemsRepositoryLocked(ctx)
	if err != nil {
		return nil, err
	}

	auth, err := s.authLocked(ctx)
	if err != nil {
		return nil, err
	}

	events, err := s.eventsLocked(ctx)
	if err != nil {
		return nil, err
	}

	return itemshttp.NewServer(auth, itemsRepo, events), nil
}

func (s *Container) usersRESTLocked(ctx context.Context) (*usershttp.Server, error) {
	usersRepo, err := s.usersRepositoryLocked(ctx)
	if err != nil {
		return nil, err
	}

	auth, err := s.authLocked(ctx)
	if err != nil {
		return nil, err
	}

	return usershttp.NewServer(auth, usersRepo), nil
}

func (s *Container) picturesRESTLocked(ctx context.Context) (*pictureshttp.Server, error) {
	auth, err := s.authLocked(ctx)
	if err != nil {
		return nil, err
	}

	picturesRepo, err := s.picturesRepositoryLocked(ctx)
	if err != nil {
		return nil, err
	}

	imageStorage, err := s.imageStorageLocked(ctx)
	if err != nil {
		return nil, err
	}

	itemOfDayRepo, err := s.itemOfDayRepositoryLocked(ctx)
	if err != nil {
		return nil, err
	}

	itemsRepo, err := s.itemsRepositoryLocked(ctx)
	if err != nil {
		return nil, err
	}

	i18nBundle, err := s.i18nLocked()
	if err != nil {
		return nil, err
	}

	usersRepo, err := s.usersRepositoryLocked(ctx)
	if err != nil {
		return nil, err
	}

	commentsRepo, err := s.commentsRepositoryLocked(ctx)
	if err != nil {
		return nil, err
	}

	ts, err := s.telegramServiceLocked(ctx)
	if err != nil {
		return nil, err
	}

	pictureNameFormatter := pictures.NewPictureNameFormatter(
		items.NewItemNameFormatter(i18nBundle),
		i18nBundle,
	)

	itemOfDayCached, err := s.itemOfDayCachedLocked(ctx)
	if err != nil {
		return nil, err
	}

	inboxBrandsCached, err := s.inboxBrandsCachedLocked(ctx)
	if err != nil {
		return nil, err
	}

	return pictureshttp.NewServer(pictureshttp.ServerDependencies{
		Auth:                 auth,
		PicturesRepository:   picturesRepo,
		PictureNameFormatter: pictureNameFormatter,
		HostManager:          s.hostsManagerLocked(),
		ImageStorage:         imageStorage,
		ItemOfDay:            itemOfDayRepo,
		ItemsRepository:      itemsRepo,
		UsersRepository:      usersRepo,
		CommentsRepository:   commentsRepo,
		TelegramService:      ts,
		ItemOfDayCached:      itemOfDayCached,
		InboxBrandsCached:    inboxBrandsCached,
	}), nil
}

func (s *Container) publicRouterLocked(ctx context.Context) (http.HandlerFunc, error) {
	if s.publicRouter != nil {
		return s.publicRouter, nil
	}

	grpcServer, err := s.grpcServerWithServicesLocked(ctx)
	if err != nil {
		return nil, fmt.Errorf("GRPCServerWithServices(): %w", err)
	}

	originFunc := func(origin string) bool {
		return util.Contains(s.config.PublicRest.Cors.Origin, origin)
	}
	wrappedGrpc := grpcweb.WrapServer(grpcServer, grpcweb.WithOriginFunc(originFunc))

	yoomoney, err := s.yoomoneyHandlerLocked(ctx)
	if err != nil {
		return nil, err
	}

	tg, err := s.telegramServiceLocked(ctx)
	if err != nil {
		return nil, fmt.Errorf("TelegramService(): %w", err)
	}

	ginEngine := gin.New()
	ginEngine.Use(gin.Recovery())

	err = ginEngine.SetTrustedProxies([]string{s.Config().TrustedNetwork})
	if err != nil {
		return nil, fmt.Errorf("SetTrustedProxies(): %w", err)
	}

	if len(s.config.PublicRest.Cors.Origin) > 0 {
		corsConfig := cors.DefaultConfig()
		corsConfig.AllowOrigins = s.config.PublicRest.Cors.Origin
		corsConfig.AllowCredentials = true
		ginEngine.Use(cors.New(corsConfig))
	}

	banChecker, err := s.banCheckerLocked(ctx)
	if err != nil {
		return nil, fmt.Errorf("BanChecker(): %w", err)
	}

	ginEngine.Use(middleware.BanGinMiddleware(banChecker)) //nolint:contextcheck // Gin supplies the request context.

	monitoringAuth, err := s.authLocked(ctx)
	if err != nil {
		return nil, err
	}

	//nolint:contextcheck // Gin owns the context.
	ginEngine.Use(middleware.MonitoringGinMiddleware(s.trafficRecorder, monitoringAuth))

	yoomoney.SetupRouter(ctx, ginEngine)

	tg.SetupRouter(ginEngine) //nolint:contextcheck // Gin supplies the request context.

	picturesREST, err := s.picturesRESTLocked(ctx)
	if err != nil {
		return nil, fmt.Errorf("PicturesREST(): %w", err)
	}

	picturesREST.SetupRouter(ginEngine) //nolint:contextcheck // Gin supplies the request context.

	itemsREST, err := s.itemsRESTLocked(ctx)
	if err != nil {
		return nil, fmt.Errorf("ItemsREST(): %w", err)
	}

	itemsREST.SetupRouter(ginEngine) //nolint:contextcheck // Gin supplies the request context.

	usersREST, err := s.usersRESTLocked(ctx)
	if err != nil {
		return nil, fmt.Errorf("UsersREST(): %w", err)
	}

	usersREST.SetupRouter(ginEngine) //nolint:contextcheck // Gin supplies the request context.

	messagingWS, err := s.messagingWSLocked(ctx)
	if err != nil {
		return nil, fmt.Errorf("MessagingWS(): %w", err)
	}

	messagingWS.SetupRouter(ginEngine)

	s.picturesWSLocked().SetupRouter(ginEngine)

	s.publicRouter = func(resp http.ResponseWriter, req *http.Request) {
		if wrappedGrpc.IsAcceptableGrpcCorsRequest(req) || wrappedGrpc.IsGrpcWebRequest(req) {
			wrappedGrpc.ServeHTTP(resp, req)

			return
		}

		// Fall back to gRPC+h2c server
		ginEngine.ServeHTTP(resp, req)
	}

	s.grpcServerWithServices = grpcServer

	return s.publicRouter, nil
}

func (s *Container) grpcServerWithServicesLocked(ctx context.Context) (*grpc.Server, error) {
	if s.grpcServerWithServices != nil {
		return s.grpcServerWithServices, nil
	}

	srv, err := s.grpcServerLocked(ctx)
	if err != nil {
		return nil, err
	}

	articlesSrv, err := s.articlesGRPCServerLocked(ctx)
	if err != nil {
		return nil, err
	}

	attrsSrv, err := s.attrsGRPCServerLocked(ctx)
	if err != nil {
		return nil, err
	}

	commentsSrv, err := s.commentsGRPCServerLocked(ctx)
	if err != nil {
		return nil, err
	}

	contactsSrv, err := s.contactsGRPCServerLocked(ctx)
	if err != nil {
		return nil, err
	}

	donationsSrv, err := s.donationsGRPCServerLocked(ctx)
	if err != nil {
		return nil, err
	}

	forumsSrv, err := s.forumsGRPCServerLocked(ctx)
	if err != nil {
		return nil, err
	}

	itemsSrv, err := s.itemsGRPCServerLocked(ctx)
	if err != nil {
		return nil, err
	}

	logSrv, err := s.logGRPCServerLocked(ctx)
	if err != nil {
		return nil, err
	}

	mapSrv, err := s.mapGRPCServerLocked(ctx)
	if err != nil {
		return nil, err
	}

	mostsSrv, err := s.mostsGRPCServerLocked(ctx)
	if err != nil {
		return nil, err
	}

	textSrv, err := s.textGRPCServerLocked(ctx)
	if err != nil {
		return nil, err
	}

	trafficSrv, err := s.trafficGRPCServerLocked(ctx)
	if err != nil {
		return nil, err
	}

	picturesSrv, err := s.picturesGRPCServerLocked(ctx)
	if err != nil {
		return nil, err
	}

	messagingSrv, err := s.messagingGRPCServerLocked(ctx)
	if err != nil {
		return nil, err
	}

	usersSrv, err := s.usersGRPCServerLocked(ctx)
	if err != nil {
		return nil, err
	}

	statSrv, err := s.statisticsGRPCServerLocked(ctx)
	if err != nil {
		return nil, err
	}

	ratingSrv, err := s.ratingGRPCServerLocked(ctx)
	if err != nil {
		return nil, err
	}

	votingSrv, err := s.votingsGRPCServerLocked(ctx)
	if err != nil {
		return nil, err
	}

	achievementsSrv, err := s.achievementsGRPCServerLocked(ctx)
	if err != nil {
		return nil, err
	}

	opts := middleware.ClientIPOptions(s.Config().TrustedNetwork)

	logger := slog.Default()
	loggerOpts := []grpclogging.Option{
		grpclogging.WithLogOnEvents(grpclogging.StartCall, grpclogging.FinishCall),
	}

	banChecker, err := s.banCheckerLocked(ctx)
	if err != nil {
		return nil, err
	}

	traf, err := s.trafficLocked(ctx)
	if err != nil {
		return nil, err
	}

	monitoringAuth, err := s.authLocked(ctx)
	if err != nil {
		return nil, err
	}

	s.trafficRecorder = traffic.NewRecorder(ctx, traf.Monitoring)

	grpcServer := grpc.NewServer(
		grpc.ChainUnaryInterceptor(
			// Outermost, so what it times is the whole call - ban check and all - the same span the
			// caller waits on.
			middleware.SlowCallUnaryServerInterceptor(s.config.GRPC.SlowCallThreshold),
			grpclogging.UnaryServerInterceptor(middleware.InterceptorLogger(logger), loggerOpts...),
			middleware.RequestContextUnaryServerInterceptor(),
			realip.UnaryServerInterceptorOpts(opts...),
			middleware.BanUnaryServerInterceptor(banChecker),
			middleware.MonitoringUnaryInterceptor(s.trafficRecorder, monitoringAuth),
			// Innermost, so it wraps the handler itself: a panic that escapes becomes a logged
			// codes.Internal for that one call instead of unwinding the serving goroutine.
			recovery.UnaryServerInterceptor(middleware.RecoveryOptions()...),
		),
		grpc.ChainStreamInterceptor(
			grpclogging.StreamServerInterceptor(middleware.InterceptorLogger(logger), loggerOpts...),
			middleware.RequestContextStreamServerInterceptor(),
			realip.StreamServerInterceptorOpts(opts...),
			middleware.BanStreamServerInterceptor(banChecker), //nolint:contextcheck // The stream owns the RPC context.
			//nolint:contextcheck // Context comes from grpc.ServerStream.
			middleware.MonitoringStreamInterceptor(
				s.trafficRecorder,
				monitoringAuth,
			),
			recovery.StreamServerInterceptor(middleware.RecoveryOptions()...),
		),
	)
	pb.RegisterArticlesServer(grpcServer, articlesSrv)
	pb.RegisterAttrsServer(grpcServer, attrsSrv)
	pb.RegisterAutowpServer(grpcServer, srv)
	pb.RegisterCommentsServer(grpcServer, commentsSrv)
	pb.RegisterContactsServer(grpcServer, contactsSrv)
	pb.RegisterDonationsServer(grpcServer, donationsSrv)
	pb.RegisterForumsServer(grpcServer, forumsSrv)
	pb.RegisterItemsServer(grpcServer, itemsSrv)
	pb.RegisterLogServer(grpcServer, logSrv)
	pb.RegisterMapServer(grpcServer, mapSrv)
	pb.RegisterMostsServer(grpcServer, mostsSrv)
	pb.RegisterMessagingServer(grpcServer, messagingSrv)
	pb.RegisterPicturesServer(grpcServer, picturesSrv)
	pb.RegisterStatisticsServer(grpcServer, statSrv)
	pb.RegisterTextServer(grpcServer, textSrv)
	pb.RegisterTrafficServer(grpcServer, trafficSrv)
	pb.RegisterUsersServer(grpcServer, usersSrv)
	pb.RegisterRatingServer(grpcServer, ratingSrv)
	pb.RegisterVotingsServer(grpcServer, votingSrv)
	pb.RegisterAchievementsServer(grpcServer, achievementsSrv)

	reflection.Register(grpcServer)

	s.grpcServerWithServices = grpcServer

	return s.grpcServerWithServices, nil
}

func (s *Container) telegramServiceLocked(ctx context.Context) (*telegram.Service, error) {
	if s.telegramService == nil {
		db, err := s.goquDBLocked(ctx)
		if err != nil {
			return nil, err
		}

		userRepository, err := s.usersRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		itemRepository, err := s.itemsRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		messagingRepository, err := s.messagingRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		picturesRepository, err := s.picturesRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.telegramService = telegram.NewService(
			s.Config().Telegram,
			db,
			s.hostsManagerLocked(),
			userRepository,
			itemRepository,
			messagingRepository,
			picturesRepository,
		)
	}

	return s.telegramService, nil
}

func (s *Container) trafficLocked(ctx context.Context) (*traffic.Repository, error) {
	if s.traffic == nil {
		db, err := s.goquDBLocked(ctx)
		if err != nil {
			return nil, err
		}

		banRepository, err := s.banRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		traf, err := traffic.NewRepository(db, banRepository)
		if err != nil {
			logging.Error(err.Error())

			return nil, fmt.Errorf("goautowp.trafficLocked: NewRepository: %w", err)
		}

		s.traffic = traf
	}

	return s.traffic, nil
}

func (s *Container) userExtractorLocked(ctx context.Context) (*userextractor.Extractor, error) {
	is, err := s.imageStorageLocked(ctx)
	if err != nil {
		return nil, err
	}

	picRepository, err := s.picturesRepositoryLocked(ctx)
	if err != nil {
		return nil, err
	}

	return userextractor.New(is, picRepository), nil
}

func (s *Container) votingsRepositoryLocked(ctx context.Context) (*votings.Repository, error) {
	if s.votingsRepository == nil {
		db, err := s.goquDBLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.votingsRepository = votings.NewRepository(db)
	}

	return s.votingsRepository, nil
}

func (s *Container) usersRepositoryLocked(ctx context.Context) (*users.Repository, error) {
	if s.usersRepository == nil {
		db, err := s.goquDBLocked(ctx)
		if err != nil {
			return nil, err
		}

		cfg := s.Config()

		is, err := s.imageStorageLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.usersRepository = users.NewRepository(
			db,
			cfg.UsersSalt,
			cfg.Languages,
			s.keycloakLocked(),
			cfg.Keycloak,
			cfg.MessageInterval,
			is,
		)
	}

	return s.usersRepository, nil
}

func (s *Container) i18nLocked() (*i18nbundle.I18n, error) {
	if s.i18n == nil {
		i, err := i18nbundle.New()
		if err != nil {
			return nil, fmt.Errorf("goautowp.i18nLocked: New: %w", err)
		}

		s.i18n = i
	}

	return s.i18n, nil
}

func (s *Container) itemsRepositoryLocked(ctx context.Context) (*items.Repository, error) {
	if s.itemsRepository == nil {
		db, err := s.goquDBLocked(ctx)
		if err != nil {
			return nil, err
		}

		cfg := s.Config()

		textStorageRepository, err := s.textStorageRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		imageStorage, err := s.imageStorageLocked(ctx)
		if err != nil {
			return nil, err
		}

		itemParentLanguageRepository, err := s.itemParentLanguageRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.itemsRepository = items.NewRepository(
			db,
			cfg.MostsMinCarsCount,
			itemParentLanguageRepository,
			textStorageRepository,
			imageStorage,
		)
	}

	return s.itemsRepository, nil
}

func (s *Container) itemParentLanguageRepositoryLocked(
	ctx context.Context,
) (*items.ItemParentLanguageRepository, error) {
	if s.itemsRepository == nil {
		db, err := s.goquDBLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.itemParentLanguageRepository = items.NewItemParentLanguageRepository(
			db,
			s.Config().ContentLanguages,
		)
	}

	return s.itemParentLanguageRepository, nil
}

func (s *Container) authLocked(ctx context.Context) (*authn.Service, error) {
	if s.auth == nil {
		cfg := s.Config()

		rep, err := s.usersRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.auth = authn.New(s.keycloakLocked(), cfg.Keycloak, rep)
	}

	return s.auth, nil
}

func (s *Container) grpcServerLocked(ctx context.Context) (*autowpgrpc.Server, error) {
	if s.grpcServer == nil {
		cfg := s.Config()

		commentsRepository, err := s.commentsRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		fb, err := s.feedbackLocked()
		if err != nil {
			return nil, err
		}

		auth, err := s.authLocked(ctx)
		if err != nil {
			return nil, err
		}

		ipExtractor, err := s.ipExtractorLocked(ctx)
		if err != nil {
			return nil, err
		}

		contentReports, err := s.contentReportsRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		complianceRepository, err := s.complianceRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		picturesRepository, err := s.picturesRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		events, err := s.eventsLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.grpcServer = autowpgrpc.NewServer(autowpgrpc.ServerDependencies{
			Auth:                 auth,
			RecaptchaConfig:      cfg.Recaptcha,
			Comments:             commentsRepository,
			IPExtractor:          ipExtractor,
			Feedback:             fb,
			ContentReports:       contentReports,
			ComplianceRepository: complianceRepository,
			PicturesRepository:   picturesRepository,
			Events:               events,
			CaptchaEnabled:       cfg.Captcha,
		})
	}

	return s.grpcServer, nil
}

func (s *Container) statisticsGRPCServerLocked(ctx context.Context) (*statisticsgrpc.Server, error) {
	if s.statisticsGrpcServer == nil {
		repository, err := s.statisticsRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.statisticsGrpcServer = statisticsgrpc.NewServer(repository, s.Config().About)
	}

	return s.statisticsGrpcServer, nil
}

func (s *Container) statisticsRepositoryLocked(ctx context.Context) (*statistics.Repository, error) {
	if s.statisticsRepository == nil {
		db, err := s.goquDBLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.statisticsRepository = statistics.NewRepository(db)
	}

	return s.statisticsRepository, nil
}

func (s *Container) textGRPCServerLocked(ctx context.Context) (*textgrpc.Server, error) {
	if s.textGrpcServer == nil {
		repository, err := s.textStorageRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		auth, err := s.authLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.textGrpcServer = textgrpc.NewServer(auth, repository)
	}

	return s.textGrpcServer, nil
}

func (s *Container) trafficGRPCServerLocked(ctx context.Context) (*trafficgrpc.Server, error) {
	if s.trafficGrpcServer == nil {
		traf, err := s.trafficLocked(ctx)
		if err != nil {
			return nil, err
		}

		auth, err := s.authLocked(ctx)
		if err != nil {
			return nil, err
		}

		usersRepo, err := s.usersRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		userExtractor, err := s.userExtractorLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.trafficGrpcServer = trafficgrpc.NewServer(auth, usersRepo, userExtractor, traf)
	}

	return s.trafficGrpcServer, nil
}

func (s *Container) usersGRPCServerLocked(ctx context.Context) (*usersgrpc.Server, error) {
	if s.usersGrpcServer == nil {
		cfg := s.Config()

		contactsRepository, err := s.contactsRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		userRepository, err := s.usersRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		events, err := s.eventsLocked(ctx)
		if err != nil {
			return nil, err
		}

		auth, err := s.authLocked(ctx)
		if err != nil {
			return nil, err
		}

		userExtractor, err := s.userExtractorLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.usersGrpcServer = usersgrpc.NewServer(
			auth,
			contactsRepository,
			userRepository,
			events,
			cfg.Languages,
			cfg.Captcha,
			userExtractor,
		)
	}

	return s.usersGrpcServer, nil
}

func (s *Container) votingsGRPCServerLocked(ctx context.Context) (*votingsgrpc.Server, error) {
	if s.votingsGrpcServer == nil {
		auth, err := s.authLocked(ctx)
		if err != nil {
			return nil, err
		}

		votingsRepo, err := s.votingsRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.votingsGrpcServer = votingsgrpc.NewServer(votingsRepo, auth)
	}

	return s.votingsGrpcServer, nil
}

func (s *Container) ratingGRPCServerLocked(ctx context.Context) (*ratinggrpc.Server, error) {
	if s.ratingGrpcServer == nil {
		commentsRepository, err := s.commentsRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		itemsRepository, err := s.itemsRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		userRepository, err := s.usersRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		picturesRepository, err := s.picturesRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		attrsRepository, err := s.attrsRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.ratingGrpcServer = ratinggrpc.NewServer(
			picturesRepository,
			userRepository,
			itemsRepository,
			commentsRepository,
			attrsRepository,
		)
	}

	return s.ratingGrpcServer, nil
}

func (s *Container) itemOfDayCachedLocked(ctx context.Context) (*itemofdaycache.Cache, error) {
	if s.itemOfDayCached == nil {
		itemOfDayRepo, err := s.itemOfDayRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		itemsRepo, err := s.itemsRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		picturesRepo, err := s.picturesRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		redisClient, err := s.redisLocked()
		if err != nil {
			return nil, err
		}

		s.itemOfDayCached = itemofdaycache.New(
			itemOfDayRepo,
			itemsRepo,
			picturesRepo,
			s.Config().ContentLanguages,
			redisClient,
			s.ItemExtractor(),
		)
	}

	return s.itemOfDayCached, nil
}

func (s *Container) inboxBrandsCachedLocked(ctx context.Context) (*inboxbrands.Cache, error) {
	if s.inboxBrandsCached == nil {
		itemsRepo, err := s.itemsRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		redisClient, err := s.redisLocked()
		if err != nil {
			return nil, err
		}

		s.inboxBrandsCached = inboxbrands.New(itemsRepo, s.Config().ContentLanguages, redisClient)
	}

	return s.inboxBrandsCached, nil
}

func (s *Container) itemsGRPCServerLocked(ctx context.Context) (*itemsgrpc.Server, error) {
	if s.itemsGrpcServer != nil {
		return s.itemsGrpcServer, nil
	}

	repo, err := s.itemsRepositoryLocked(ctx)
	if err != nil {
		return nil, err
	}

	auth, err := s.authLocked(ctx)
	if err != nil {
		return nil, err
	}

	textStorageRepository, err := s.textStorageRepositoryLocked(ctx)
	if err != nil {
		return nil, err
	}

	extractor := s.ItemExtractor()

	i18n, err := s.i18nLocked()
	if err != nil {
		return nil, err
	}

	attrsRepository, err := s.attrsRepositoryLocked(ctx)
	if err != nil {
		return nil, err
	}

	picturesRepository, err := s.picturesRepositoryLocked(ctx)
	if err != nil {
		return nil, err
	}

	idx, err := s.indexLocked(ctx)
	if err != nil {
		return nil, err
	}

	events, err := s.eventsLocked(ctx)
	if err != nil {
		return nil, err
	}

	usersRepository, err := s.usersRepositoryLocked(ctx)
	if err != nil {
		return nil, err
	}

	messagingRepository, err := s.messagingRepositoryLocked(ctx)
	if err != nil {
		return nil, err
	}

	redisClient, err := s.redisLocked()
	if err != nil {
		return nil, err
	}

	catalogue, err := s.catalogueLocked(ctx)
	if err != nil {
		return nil, err
	}

	itemOfDayCached, err := s.itemOfDayCachedLocked(ctx)
	if err != nil {
		return nil, err
	}

	itemParentLanguageRepository, err := s.itemParentLanguageRepositoryLocked(ctx)
	if err != nil {
		return nil, err
	}

	complianceRepository, err := s.complianceRepositoryLocked(ctx)
	if err != nil {
		return nil, err
	}

	commentsRepository, err := s.commentsRepositoryLocked(ctx)
	if err != nil {
		return nil, err
	}

	s.itemsGrpcServer = itemsgrpc.NewServer(itemsgrpc.ServerDependencies{
		Repository:            repo,
		ItemParentLanguage:    itemParentLanguageRepository,
		Auth:                  auth,
		ContentLanguages:      s.Config().ContentLanguages,
		TextStorageRepository: textStorageRepository,
		Extractor:             extractor,
		I18n:                  i18n,
		AttrsRepository:       attrsRepository,
		PicturesRepository:    picturesRepository,
		Index:                 idx,
		Events:                events,
		UsersRepository:       usersRepository,
		MessagingRepository:   messagingRepository,
		HostManager:           s.hostsManagerLocked(),
		ItemParentExtractor:   s.ItemParentExtractor(),
		Redis:                 redisClient,
		Catalogue:             catalogue,
		FileStorageConfig:     s.Config().FileStorage,
		ItemOfDayCached:       itemOfDayCached,
		ComplianceRepository:  complianceRepository,
		CommentsRepository:    commentsRepository,
	})

	return s.itemsGrpcServer, nil
}

func (s *Container) mostsGRPCServerLocked(ctx context.Context) (*mostsgrpc.Server, error) {
	if s.mostsGrpcServer == nil {
		mostsRepository, err := s.mostsRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		auth, err := s.authLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.mostsGrpcServer = mostsgrpc.NewServer(
			auth,
			s.ItemExtractor(),
			mostsRepository,
		)
	}

	return s.mostsGrpcServer, nil
}

func (s *Container) commentsGRPCServerLocked(ctx context.Context) (*commentsgrpc.Server, error) {
	if s.commentsGrpcServer == nil {
		commentsRepository, err := s.commentsRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		usersRepository, err := s.usersRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		messageExtractor, err := s.commentExtractorLocked(ctx)
		if err != nil {
			return nil, err
		}

		auth, err := s.authLocked(ctx)
		if err != nil {
			return nil, err
		}

		userExtractor, err := s.userExtractorLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.commentsGrpcServer = commentsgrpc.NewServer(
			auth,
			commentsRepository,
			usersRepository,
			messageExtractor,
			userExtractor,
		)
	}

	return s.commentsGrpcServer, nil
}

func (s *Container) articlesGRPCServerLocked(ctx context.Context) (*articlesgrpc.Server, error) {
	if s.articlesGRPCServer == nil {
		repository, err := s.articlesRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.articlesGRPCServer = articlesgrpc.NewServer(repository)
	}

	return s.articlesGRPCServer, nil
}

func (s *Container) articlesRepositoryLocked(ctx context.Context) (*articles.Repository, error) {
	if s.articlesRepository == nil {
		db, err := s.goquDBLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.articlesRepository = articles.NewRepository(db)
	}

	return s.articlesRepository, nil
}

func (s *Container) attrsGRPCServerLocked(ctx context.Context) (*attrsgrpc.Server, error) {
	if s.attrsGRPCServer == nil {
		repository, err := s.attrsRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		auth, err := s.authLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.attrsGRPCServer = attrsgrpc.NewServer(repository, auth)
	}

	return s.attrsGRPCServer, nil
}

func (s *Container) contactsGRPCServerLocked(ctx context.Context) (*contactsgrpc.Server, error) {
	if s.contactsGrpcServer == nil {
		contactsRepository, err := s.contactsRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		userRepository, err := s.usersRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		auth, err := s.authLocked(ctx)
		if err != nil {
			return nil, err
		}

		userExtractor, err := s.userExtractorLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.contactsGrpcServer = contactsgrpc.NewServer(
			auth,
			contactsRepository,
			userRepository,
			userExtractor,
		)
	}

	return s.contactsGrpcServer, nil
}

func (s *Container) logGRPCServerLocked(ctx context.Context) (*loggrpc.Server, error) {
	if s.LogGrpcServer == nil {
		repository, err := s.logRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		auth, err := s.authLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.LogGrpcServer = loggrpc.NewServer(repository, auth)
	}

	return s.LogGrpcServer, nil
}

func (s *Container) picturesGRPCServerLocked(ctx context.Context) (*picturesgrpc.Server, error) {
	if s.picturesGrpcServer == nil {
		repository, err := s.picturesRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		auth, err := s.authLocked(ctx)
		if err != nil {
			return nil, err
		}

		events, err := s.eventsLocked(ctx)
		if err != nil {
			return nil, err
		}

		messagingRepository, err := s.messagingRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		userRepository, err := s.usersRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		duplicateFinder, err := s.duplicateFinderLocked(ctx)
		if err != nil {
			return nil, err
		}

		textStorageRepository, err := s.textStorageRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		tg, err := s.telegramServiceLocked(ctx)
		if err != nil {
			return nil, err
		}

		itemRepository, err := s.itemsRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		commentsRepository, err := s.commentsRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		catalogue, err := s.catalogueLocked(ctx)
		if err != nil {
			return nil, err
		}

		itemOfDayCached, err := s.itemOfDayCachedLocked(ctx)
		if err != nil {
			return nil, err
		}

		inboxBrandsCached, err := s.inboxBrandsCachedLocked(ctx)
		if err != nil {
			return nil, err
		}

		complianceRepository, err := s.complianceRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.picturesGrpcServer = picturesgrpc.NewServer(picturesgrpc.ServerDependencies{
			Repository:            repository,
			Auth:                  auth,
			Events:                events,
			HostManager:           s.hostsManagerLocked(),
			MessagingRepository:   messagingRepository,
			UserRepository:        userRepository,
			DuplicateFinder:       duplicateFinder,
			TextStorageRepository: textStorageRepository,
			TelegramService:       tg,
			ItemRepository:        itemRepository,
			CommentRepository:     commentsRepository,
			PictureExtractor:      s.PictureExtractor(),
			PictureItemExtractor:  s.PictureItemExtractor(),
			ItemExtractor:         s.ItemExtractor(),
			Catalogue:             catalogue,
			ItemOfDayCached:       itemOfDayCached,
			InboxBrandsCached:     inboxBrandsCached,
			ComplianceRepository:  complianceRepository,
		})
	}

	return s.picturesGrpcServer, nil
}

func (s *Container) mapGRPCServerLocked(ctx context.Context) (*mapgrpc.Server, error) {
	if s.mapGrpcServer == nil {
		repository, err := s.mapRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		imageStorage, err := s.imageStorageLocked(ctx)
		if err != nil {
			return nil, err
		}

		i18n, err := s.i18nLocked()
		if err != nil {
			return nil, err
		}

		s.mapGrpcServer = mapgrpc.NewServer(repository, imageStorage, i18n)
	}

	return s.mapGrpcServer, nil
}

func (s *Container) mapRepositoryLocked(ctx context.Context) (*maps.Repository, error) {
	if s.mapRepository == nil {
		db, err := s.goquDBLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.mapRepository = maps.NewRepository(db)
	}

	return s.mapRepository, nil
}

func (s *Container) donationsGRPCServerLocked(ctx context.Context) (*donationsgrpc.Server, error) {
	if s.donationsGrpcServer == nil {
		itemOfDay, err := s.itemOfDayRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		repository, err := s.donationsRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.donationsGrpcServer = donationsgrpc.NewServer(itemOfDay, s.Config().DonationsVodPrice, repository)
	}

	return s.donationsGrpcServer, nil
}

func (s *Container) donationsRepositoryLocked(ctx context.Context) (*donations.Repository, error) {
	if s.donationsRepository == nil {
		db, err := s.goquDBLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.donationsRepository = donations.NewRepository(db)
	}

	return s.donationsRepository, nil
}

func (s *Container) forumsGRPCServerLocked(ctx context.Context) (*forumsgrpc.Server, error) {
	if s.forumsGrpcServer == nil {
		auth, err := s.authLocked(ctx)
		if err != nil {
			return nil, err
		}

		forums, err := s.forumsLocked(ctx)
		if err != nil {
			return nil, err
		}

		commentsRepo, err := s.commentsRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		usersRepo, err := s.usersRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		messageExtractor, err := s.commentExtractorLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.forumsGrpcServer = forumsgrpc.NewServer(auth, forums, commentsRepo, usersRepo, messageExtractor)
	}

	return s.forumsGrpcServer, nil
}

func (s *Container) messagingGRPCServerLocked(ctx context.Context) (*messaginggrpc.Server, error) {
	if s.messagingGrpcServer == nil {
		repository, err := s.messagingRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		auth, err := s.authLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.messagingGrpcServer = messaginggrpc.NewServer(repository, auth)
	}

	return s.messagingGrpcServer, nil
}

func (s *Container) forumsLocked(ctx context.Context) (*forums.Repository, error) {
	if s.forums == nil {
		db, err := s.goquDBLocked(ctx)
		if err != nil {
			return nil, err
		}

		commentsRepository, err := s.commentsRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.forums = forums.NewRepository(db, commentsRepository)
	}

	return s.forums, nil
}

func (s *Container) itemOfDayRepositoryLocked(ctx context.Context) (*itemofday.Repository, error) {
	if s.itemOfDayRepository == nil {
		db, err := s.goquDBLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.itemOfDayRepository = itemofday.NewRepository(db)
	}

	return s.itemOfDayRepository, nil
}

func (s *Container) messagingRepositoryLocked(ctx context.Context) (*messaging.Repository, error) {
	if s.messagingRepository == nil {
		db, err := s.goquDBLocked(ctx)
		if err != nil {
			return nil, err
		}

		i18n, err := s.i18nLocked()
		if err != nil {
			return nil, err
		}

		redisClient, err := s.redisLocked()
		if err != nil {
			return nil, err
		}

		s.messagingRepository = messaging.NewRepository(
			db,
			func(ctx context.Context, fromUserID, toUserID int64, text string) error {
				tg, err := s.telegramServiceLocked(ctx)
				if err != nil {
					return err
				}

				return tg.NotifyMessage(ctx, fromUserID, toUserID, text)
			},
			func(ctx context.Context, userIDs []int64) error {
				// Best-effort: a missed live-reload ping isn't worth failing the
				// underlying message operation over.
				if err := messaging.PublishEvent(ctx, redisClient, userIDs); err != nil {
					logging.Error(err.Error())
				}

				return nil
			},
			i18n,
		)
	}

	return s.messagingRepository, nil
}

func (s *Container) achievementsRepositoryLocked(ctx context.Context) (*achievements.Repository, error) {
	if s.achievementsRepository == nil {
		db, err := s.goquDBLocked(ctx)
		if err != nil {
			return nil, err
		}

		usersRepository, err := s.usersRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		messagingRepository, err := s.messagingRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		i18n, err := s.i18nLocked()
		if err != nil {
			return nil, err
		}

		s.achievementsRepository = achievements.NewRepository(
			db, usersRepository, messagingRepository, s.hostsManagerLocked(), i18n,
		)
	}

	return s.achievementsRepository, nil
}

func (s *Container) achievementsGRPCServerLocked(ctx context.Context) (*achievementsgrpc.Server, error) {
	if s.achievementsGrpcServer == nil {
		repository, err := s.achievementsRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.achievementsGrpcServer = achievementsgrpc.NewServer(repository)
	}

	return s.achievementsGrpcServer, nil
}

func (s *Container) messagingHubLocked() *messaging.Hub {
	if s.messagingHub == nil {
		s.messagingHub = messaging.NewHub()
	}

	return s.messagingHub
}

func (s *Container) messagingWSLocked(ctx context.Context) (*messagingws.Server, error) {
	if s.messagingWS == nil {
		auth, err := s.authLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.messagingWS = messagingws.NewServer(s.messagingHubLocked(), auth, s.config.PublicRest.Cors.Origin)
	}

	return s.messagingWS, nil
}

func (s *Container) keycloakLocked() *gocloak.GoCloak {
	if s.keyCloak == nil {
		client := gocloak.NewClient(s.Config().Keycloak.URL)

		s.keyCloak = client
	}

	return s.keyCloak
}

func (s *Container) emailSenderLocked() email.Sender {
	if s.emailSender == nil {
		cfg := s.Config()

		if s.config.MockEmailSender {
			s.emailSender = &email.MockSender{}
		} else {
			s.emailSender = &email.SMTPSender{Config: cfg.SMTP}
		}
	}

	return s.emailSender
}

func (s *Container) setEmailSenderLocked(emailSender email.Sender) {
	s.emailSender = emailSender
}

func (s *Container) eventsLocked(ctx context.Context) (*audit.Recorder, error) {
	if s.events == nil {
		db, err := s.goquDBLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.events = audit.New(db)
	}

	return s.events, nil
}

func (s *Container) imageStorageLocked(ctx context.Context) (*storage.Storage, error) {
	if s.imageStorage == nil {
		db, err := s.goquDBLocked(ctx)
		if err != nil {
			return nil, err
		}

		imageStorage, err := storage.NewStorage(db, s.Config().ImageStorage)
		if err != nil {
			return nil, fmt.Errorf("goautowp.imageStorageLocked: NewStorage: %w", err)
		}

		s.imageStorage = imageStorage
	}

	return s.imageStorage, nil
}

func (s *Container) redisLocked() (*redis.Client, error) {
	if s.redis == nil {
		opts, err := redis.ParseURL(s.Config().Redis)
		if err != nil {
			return nil, fmt.Errorf("goautowp.redisLocked: ParseURL: %w", err)
		}

		s.redis = redis.NewClient(opts)
	}

	return s.redis, nil
}

func (s *Container) indexLocked(ctx context.Context) (*index.Cache, error) {
	redisClient, err := s.redisLocked()
	if err != nil {
		return nil, err
	}

	repository, err := s.itemsRepositoryLocked(ctx)
	if err != nil {
		return nil, err
	}

	return index.NewCache(redisClient, repository), nil
}

func (s *Container) textStorageRepositoryLocked(ctx context.Context) (*textstorage.Repository, error) {
	if s.textStorageRepository == nil {
		db, err := s.goquDBLocked(ctx)
		if err != nil {
			return nil, err
		}

		s.textStorageRepository = textstorage.New(db)
	}

	return s.textStorageRepository, nil
}

func (s *Container) yoomoneyHandlerLocked(ctx context.Context) (*yoomoneyhttp.Server, error) {
	if s.yoomoneyHandler == nil {
		repository, err := s.itemOfDayRepositoryLocked(ctx)
		if err != nil {
			return nil, err
		}

		cfg := s.Config().YoomoneyConfig

		s.yoomoneyHandler, err = yoomoneyhttp.NewServer(cfg.Price, cfg.Secret, repository)
		if err != nil {
			return nil, fmt.Errorf("goautowp.yoomoneyHandlerLocked: NewServer: %w", err)
		}
	}

	return s.yoomoneyHandler, nil
}

func (s *Container) commentExtractorLocked(ctx context.Context) (*commentextractor.Extractor, error) {
	repository, err := s.commentsRepositoryLocked(ctx)
	if err != nil {
		return nil, err
	}

	picturesRepository, err := s.picturesRepositoryLocked(ctx)
	if err != nil {
		return nil, err
	}

	return commentextractor.New(repository, picturesRepository), nil
}
