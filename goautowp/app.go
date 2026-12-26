package goautowp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/attrsamqp"
	"github.com/autowp/goautowp/internal/brandssprite"
	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/image/storage"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/messaging"
	"github.com/autowp/goautowp/internal/pictures"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/transport/grpc/imagemapper"
	"github.com/autowp/goautowp/internal/util"
	_ "github.com/doug-martin/goqu/v9/dialect/postgres" // enable postgres dialect
	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/postgres" // enable postgres migrations
	_ "github.com/golang-migrate/migrate/v4/source/file"       // enable file migration source
	_ "github.com/lib/pq"                                      // enable postgres driver
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

const httpShutdownTimeout = 30 * time.Second

type ServeOptions struct {
	DuplicateFinderAMQP   bool
	MonitoringAMQP        bool
	GRPC                  bool
	Public                bool
	Autoban               bool
	AttrsUpdateValuesAMQP bool
}

// Application is Service Main Object.
type Application struct {
	container *Container
}

// NewApplication constructor.
func NewApplication(cfg config.Config) *Application {
	app := &Application{
		container: NewContainer(cfg),
	}

	return app
}

func (s *Application) ServeGRPC(ctx context.Context, quit chan bool) error {
	grpcServer, err := s.container.GRPCServerWithServices(ctx)
	if err != nil {
		return err
	}

	var lc net.ListenConfig

	lis, err := lc.Listen(ctx, "tcp", s.container.Config().GRPC.Listen)
	if err != nil {
		return fmt.Errorf("goautowp.ServeGRPC: Listen: %w", err)
	}

	done := make(chan struct{})

	stopped := make(chan struct{})
	go func() {
		defer close(stopped)

		select {
		case <-quit:
			timer := time.AfterFunc(httpShutdownTimeout, grpcServer.Stop)
			defer timer.Stop()

			grpcServer.GracefulStop()
		case <-done:
		}
	}()

	logging.Println("gRPC listener started")

	err = grpcServer.Serve(lis)

	close(done)
	<-stopped
	logging.Println("gRPC listener stopped")

	return errutil.Wrap(err, "serve gRPC")
}

func (s *Application) Serve(ctx context.Context, options ServeOptions, shutdown chan bool) error {
	workers := newServiceWorkers()
	listen := func(name string, serve func(context.Context, chan bool) error) {
		workers.run(&workers.listeners, name, func() error { return serve(ctx, workers.quit) })
	}

	workerCtx, stopWorkers := context.WithCancel(context.WithoutCancel(ctx))
	defer stopWorkers()

	if options.GRPC || options.Public {
		repository, err := s.container.PicturesRepository(ctx)
		if err != nil {
			return err
		}

		if options.GRPC {
			if err := s.startNotificationWorkers(ctx, workerCtx, workers, repository); err != nil {
				return err
			}
		}

		// Flush the last views only after the HTTP/gRPC workers have drained their requests.
		workers.run(&workers.background, "picture-views", func() error {
			repository.RunViewRecorder(workerCtx)

			return nil
		})
	}

	if options.DuplicateFinderAMQP {
		listen("duplicate-finder-amqp", s.ListenDuplicateFinderAMQP)
	}

	if options.MonitoringAMQP {
		listen("monitoring-amqp", s.ListenMonitoringAMQP)
	}

	if options.GRPC {
		listen("grpc", s.ServeGRPC)
	}

	if options.Public {
		listen("public-http", s.ServePublic)
		listen("messaging-ws-events", s.ListenMessagingWSEvents)
		listen("pictures-ws-events", s.ListenPicturesWSEvents)
	}

	if options.Autoban {
		listen("autoban", s.Autoban)
	}

	if options.AttrsUpdateValuesAMQP {
		listen("attrs-update-values-amqp", s.AttrsUpdateValuesAMQP)
	}

	listen("metrics-http", s.ServeMetrics)

	return workers.wait(ctx, shutdown, stopWorkers)
}

func (s *Application) ServeMetrics(ctx context.Context, quit chan bool) error {
	cfg := s.container.Config()

	httpServer := &http.Server{
		Addr:              cfg.Metrics.Listen,
		Handler:           promhttp.Handler(),
		ReadHeaderTimeout: readHeaderTimeout,
	}

	logging.Infoln("metrics HTTP listener started")

	if err := serveHTTPServer(ctx, httpServer, quit, httpServer.ListenAndServe); err != nil {
		return err
	}

	logging.Infoln("metrics HTTP listener stopped")

	return nil
}

func (s *Application) ServePublic(ctx context.Context, quit chan bool) error {
	httpServer, err := s.container.PublicHTTPServer(ctx)
	if err != nil {
		return fmt.Errorf("PublicHTTPServer(): %w", err)
	}

	logging.Infoln("public HTTP listener started")

	if err := serveHTTPServer(ctx, httpServer, quit, httpServer.ListenAndServe); err != nil {
		return err
	}

	logging.Infoln("public HTTP listener stopped")

	return nil
}

// serveHTTPServer joins shutdown before returning, so service workers cannot finish
// while HTTP handlers are still recording views. A listener failure also releases
// the shutdown goroutine without waiting for a future quit signal.
func serveHTTPServer(ctx context.Context, server *http.Server, quit <-chan bool, serve func() error) error {
	servingDone := make(chan struct{})
	shutdownDone := make(chan error, 1)

	go func() {
		select {
		case <-quit:
			// Shutdown must drain even if the service context was canceled by a signal.
			shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), httpShutdownTimeout)
			defer cancel()

			shutdownDone <- server.Shutdown(shutdownCtx)
		case <-servingDone:
			shutdownDone <- nil
		}
	}()

	err := serve()

	close(servingDone)

	shutdownErr := <-shutdownDone

	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}

	return shutdownErr
}

// ListenMessagingWSEvents fans out Redis-published "messages changed" events to this
// pod's local /ws/messages connections. Only meaningful while ServePublic is also
// running, since that's what owns the hub and accepts the connections.
func (s *Application) ListenMessagingWSEvents(ctx context.Context, quit chan bool) error {
	redisClient, err := s.container.Redis()
	if err != nil {
		return err
	}

	hub := s.container.MessagingHub()

	logging.Info("Messaging WS listener started")

	err = messaging.Subscribe(ctx, redisClient, hub, quit)
	if err != nil {
		return fmt.Errorf("goautowp.ListenMessagingWSEvents: Subscribe: %w", err)
	}

	logging.Info("Messaging WS listener stopped")

	return nil
}

// ListenPicturesWSEvents fans out Redis-published "picture accepted" events to this
// pod's local /ws/pictures connections. Only meaningful while ServePublic is also
// running, since that's what owns the hub and accepts the connections.
func (s *Application) ListenPicturesWSEvents(ctx context.Context, quit chan bool) error {
	redisClient, err := s.container.Redis()
	if err != nil {
		return err
	}

	hub := s.container.PicturesHub()

	logging.Info("Pictures WS listener started")

	err = pictures.Subscribe(ctx, redisClient, hub, quit)
	if err != nil {
		return fmt.Errorf("goautowp.ListenPicturesWSEvents: Subscribe: %w", err)
	}

	logging.Info("Pictures WS listener stopped")

	return nil
}

func (s *Application) ListenDuplicateFinderAMQP(ctx context.Context, quit chan bool) error {
	df, err := s.container.DuplicateFinder(ctx)
	if err != nil {
		return err
	}

	logging.Println("DuplicateFinder listener started")

	err = df.ListenAMQP(ctx, quit)
	if err != nil {
		return fmt.Errorf("goautowp.ListenDuplicateFinderAMQP: ListenAMQP: %w", err)
	}

	logging.Println("DuplicateFinder listener stopped")

	return nil
}

// Close Destructor.
func (s *Application) Close() error {
	logging.Println("Closing service")

	if err := s.container.Close(); err != nil {
		return err
	}

	logging.Println("Service closed")

	return nil
}

func applyMigrations(config config.MigrationsConfig) error {
	logging.Info("Apply migrations")

	dir := config.Dir
	if dir == "" {
		ex, err := os.Executable()
		if err != nil {
			return fmt.Errorf("goautowp.applyMigrations: Executable: %w", err)
		}

		exPath := filepath.Dir(ex)
		dir = exPath + "/migrations"
	}

	m, err := migrate.New("file://"+dir, config.DSN)
	if err != nil {
		return fmt.Errorf("goautowp.applyMigrations: New: %w", err)
	}

	err = m.Up()
	if err != nil {
		return fmt.Errorf("goautowp.applyMigrations: Up: %w", err)
	}

	logging.Info("Migrations applied")

	return nil
}

func (s *Application) MigratePostgres(ctx context.Context) error {
	_, err := s.container.GoquDB(ctx)
	if err != nil {
		return err
	}

	cfg := s.container.Config()

	err = applyMigrations(cfg.PostgresMigrations)
	if err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return err
	}

	return nil
}

func (s *Application) SchedulerHourly(ctx context.Context) error {
	traffic, err := s.container.Traffic(ctx)
	if err != nil {
		return err
	}

	deleted, err := traffic.Monitoring.GC(ctx)
	if err != nil {
		return fmt.Errorf("goautowp.SchedulerHourly: GC: %w", err)
	}

	logging.Infof("`%v` items of monitoring deleted", deleted)

	deleted, err = traffic.Ban.GC(ctx)
	if err != nil {
		return fmt.Errorf("goautowp.SchedulerHourly: GC: %w", err)
	}

	logging.Infof("`%v` items of ban deleted", deleted)

	err = traffic.AutoWhitelist(ctx)
	if err != nil {
		return fmt.Errorf("goautowp.SchedulerHourly: AutoWhitelist: %w", err)
	}

	return nil
}

// SpecsVolumeBackfill invalidates every non-deleted user's specs_volume and
// immediately recomputes it. One-off admin command for the bug where
// specs_volume froze after its first computation (attrs_user_values changes
// never invalidated it) — new writes are fixed going forward via
// users.Repository.InvalidateSpecsVolume, but already-affected users need
// this to catch up once.
func (s *Application) SpecsVolumeBackfill(ctx context.Context) error {
	usersRep, err := s.container.UsersRepository(ctx)
	if err != nil {
		return err
	}

	if err := usersRep.InvalidateAllSpecsVolumes(ctx); err != nil {
		return fmt.Errorf("goautowp.SpecsVolumeBackfill: InvalidateAllSpecsVolumes: %w", err)
	}

	return errutil.Wrap(usersRep.UpdateSpecsVolumes(ctx), "goautowp.SpecsVolumeBackfill: UpdateSpecsVolumes")
}

func (s *Application) SchedulerMidnight(ctx context.Context) error {
	ur, err := s.container.UsersRepository(ctx)
	if err != nil {
		return err
	}

	affected, err := ur.ResetDailyVotes(ctx)
	if err != nil {
		return fmt.Errorf("goautowp.SchedulerMidnight: ResetDailyVotes: %w", err)
	}

	logging.Infof("Updated %d users vote limits", affected)

	idr, err := s.container.ItemOfDayRepository(ctx)
	if err != nil {
		return err
	}

	success, err := idr.Pick(ctx)
	if err != nil {
		return fmt.Errorf("goautowp.SchedulerMidnight: Pick: %w", err)
	}

	logging.Infof("item of day status: `%v`", success)

	return nil
}

func (s *Application) Autoban(ctx context.Context, quit chan bool) error {
	traffic, err := s.container.Traffic(ctx)
	if err != nil {
		return err
	}

	client, err := s.container.Redis()
	if err != nil {
		return err
	}

	ctx, cancel := util.WithQuit(ctx, quit)
	defer cancel()

	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()

	logging.Info("AutoBan scheduler started")
	defer logging.Info("AutoBan scheduler stopped")

	for {
		select {
		case <-ticker.C:
			if err := runAutoban(ctx, client, "traffic:autoban", traffic.AutoBan); err != nil && ctx.Err() == nil {
				logging.Error(err.Error())
			}
		case <-ctx.Done():
			return nil
		}
	}
}

func (s *Application) GenerateIndexCache(ctx context.Context) error {
	idx, err := s.container.Index(ctx)
	if err != nil {
		return err
	}

	return generateIndexCaches(ctx, slices.Sorted(maps.Keys(s.container.Config().Languages)),
		cacheGenerator{"top brands", idx.GenerateTopBrandsCache},
		cacheGenerator{"brands", idx.GenerateBrandsCache},
		cacheGenerator{"twins", idx.GenerateTwinsCache},
		cacheGenerator{"categories", idx.GenerateCategoriesCache},
		cacheGenerator{"persons", func(ctx context.Context, lang string) error {
			return idx.GeneratePersonsCache(ctx, schema.PictureItemTypeContent, lang)
		}},
		cacheGenerator{"authors", func(ctx context.Context, lang string) error {
			return idx.GeneratePersonsCache(ctx, schema.PictureItemTypeAuthor, lang)
		}},
		cacheGenerator{"factories", idx.GenerateFactoriesCache},
	)
}

type cacheGenerator struct {
	name     string
	generate func(context.Context, string) error
}

func generateIndexCaches(ctx context.Context, languages []string, generators ...cacheGenerator) error {
	var failures []error

	for _, lang := range languages {
		for _, generator := range generators {
			if err := ctx.Err(); err != nil {
				return errors.Join(append(failures, err)...)
			}

			if err := generator.generate(ctx, lang); err != nil {
				failures = append(failures, fmt.Errorf("generate %s cache for %s: %w", generator.name, lang, err))
			}
		}
	}

	return errors.Join(failures...)
}

func (s *Application) SpecsRefreshConflictFlags(ctx context.Context) error {
	repository, err := s.container.AttrsRepository(ctx)
	if err != nil {
		return err
	}

	return errutil.Wrap(
		repository.RefreshConflictFlags(ctx),
		"goautowp.SpecsRefreshConflictFlags: RefreshConflictFlags",
	)
}

func (s *Application) SpecsRefreshActualValues(ctx context.Context) error {
	repository, err := s.container.AttrsRepository(ctx)
	if err != nil {
		return err
	}

	return errutil.Wrap(
		repository.UpdateAllActualValues(ctx),
		"goautowp.SpecsRefreshActualValues: UpdateAllActualValues",
	)
}

func (s *Application) RefreshItemParentLanguage(
	ctx context.Context, parentItemTypeID schema.ItemTableItemTypeID, limit uint,
) error {
	repository, err := s.container.ItemParentLanguageRepository(ctx)
	if err != nil {
		return err
	}

	return errutil.Wrap(
		repository.RefreshItemParentLanguage(ctx, parentItemTypeID, limit),
		"goautowp.RefreshItemParentLanguage",
	)
}

func (s *Application) RefreshItemParentAllAuto(ctx context.Context) error {
	repository, err := s.container.ItemsRepository(ctx)
	if err != nil {
		return err
	}

	return errutil.Wrap(repository.RefreshItemParentAllAuto(ctx), "goautowp.RefreshItemParentAllAuto")
}

func (s *Application) RebuildItemOrderCache(ctx context.Context) error {
	repository, err := s.container.ItemsRepository(ctx)
	if err != nil {
		return err
	}

	return errutil.Wrap(repository.RebuildItemOrderCache(ctx), "goautowp.RebuildItemOrderCache")
}

func (s *Application) PicturesDfIndex(ctx context.Context) error {
	repository, err := s.container.PicturesRepository(ctx)
	if err != nil {
		return err
	}

	return errutil.Wrap(repository.DfIndex(ctx), "goautowp.PicturesDfIndex: DfIndex")
}

func (s *Application) PicturesFixFilenames(ctx context.Context) error {
	repository, err := s.container.PicturesRepository(ctx)
	if err != nil {
		return err
	}

	return errutil.Wrap(repository.CorrectAllFileNames(ctx), "goautowp.PicturesFixFilenames: CorrectAllFileNames")
}

func (s *Application) PicturesClearQueue(ctx context.Context) error {
	picturesRepo, err := s.container.PicturesRepository(ctx)
	if err != nil {
		return err
	}

	return errutil.Wrap(picturesRepo.ClearQueue(ctx), "goautowp.PicturesClearQueue: ClearQueue")
}

// UsersBackfillContacts fills user_contact from the legacy users.url field and user_account.link
// for values that parse as a known platform profile link. See
// users.Repository.BackfillUserContacts.
func (s *Application) UsersBackfillContacts(ctx context.Context, dryRun bool) error {
	usersRepo, err := s.container.UsersRepository(ctx)
	if err != nil {
		return err
	}

	res, err := usersRepo.BackfillUserContacts(ctx, dryRun)
	if err != nil {
		return fmt.Errorf("goautowp.UsersBackfillContacts: BackfillUserContacts: %w", err)
	}

	logging.Infof(
		"backfill-contacts: scanned=%d matched=%d inserted=%d unmatched=%d dry-run=%t",
		res.Scanned, res.Matched, res.Inserted, res.Unmatched, dryRun,
	)

	return nil
}

func (s *Application) BuildBrandsSprite(ctx context.Context) error {
	imageStorage, err := s.container.ImageStorage(ctx)
	if err != nil {
		return err
	}

	repository, err := s.container.ItemsRepository(ctx)
	if err != nil {
		return err
	}

	cfg := s.container.Config()

	return errutil.Wrap(
		brandssprite.Build(ctx, repository, imageStorage, cfg.FileStorage),
		"goautowp.BuildBrandsSprite: Build",
	)
}

func (s *Application) TelegramWebhookInfo(ctx context.Context) error {
	telegram, err := s.container.TelegramService(ctx)
	if err != nil {
		return err
	}

	return errutil.Wrap(telegram.WebhookInfo(ctx), "goautowp.TelegramWebhookInfo: WebhookInfo")
}

func (s *Application) TelegramRegisterWebhook(ctx context.Context) error {
	telegram, err := s.container.TelegramService(ctx)
	if err != nil {
		return err
	}

	return errutil.Wrap(telegram.RegisterWebhook(ctx), "goautowp.TelegramRegisterWebhook: RegisterWebhook")
}

func (s *Application) SpecsRefreshUsersConflicts(ctx context.Context) error {
	repository, err := s.container.AttrsRepository(ctx)
	if err != nil {
		return err
	}

	return errutil.Wrap(
		repository.RefreshUserConflictsStat(ctx, nil, true),
		"goautowp.SpecsRefreshUsersConflicts: RefreshUserConflictsStat",
	)
}

func (s *Application) SpecsRefreshUserConflicts(ctx context.Context, userID int64) error {
	repository, err := s.container.AttrsRepository(ctx)
	if err != nil {
		return err
	}

	return errutil.Wrap(
		repository.RefreshUserConflictsStat(ctx, []int64{userID}, false),
		"goautowp.SpecsRefreshUserConflicts: RefreshUserConflictsStat",
	)
}

func (s *Application) SpecsRefreshItemConflictFlags(ctx context.Context, itemID int64) error {
	repository, err := s.container.AttrsRepository(ctx)
	if err != nil {
		return err
	}

	return errutil.Wrap(
		repository.RefreshItemConflictFlags(ctx, itemID),
		"goautowp.SpecsRefreshItemConflictFlags: RefreshItemConflictFlags",
	)
}

func (s *Application) ExportUsersToKeycloak(ctx context.Context) error {
	ur, err := s.container.UsersRepository(ctx)
	if err != nil {
		return err
	}

	return errutil.Wrap(ur.ExportUsersToKeycloak(ctx), "goautowp.ExportUsersToKeycloak")
}

func (s *Application) ListenMonitoringAMQP(ctx context.Context, quit chan bool) error {
	traffic, err := s.container.Traffic(ctx)
	if err != nil {
		return err
	}

	cfg := s.container.Config()

	logging.Info("Monitoring listener started")

	err = traffic.Monitoring.Listen(ctx, cfg.RabbitMQ, cfg.MonitoringQueue, quit)
	if err != nil {
		return fmt.Errorf("goautowp.ListenMonitoringAMQP: Listen: %w", err)
	}

	logging.Info("Monitoring listener stopped")

	return nil
}

func (s *Application) AttrsUpdateValuesAMQP(ctx context.Context, quit chan bool) error {
	repository, err := s.container.AttrsRepository(ctx)
	if err != nil {
		return err
	}

	listener := attrsamqp.NewAttrsAMQP(repository)

	cfg := s.container.Config()

	logging.Info("AttrsUpdateValuesAMQP listener started")

	err = listener.ListenUpdateValues(ctx, cfg.RabbitMQ, cfg.Attrs.AttrsUpdateValuesQueue, quit)
	if err != nil {
		return fmt.Errorf("goautowp.AttrsUpdateValuesAMQP: ListenUpdateValues: %w", err)
	}

	logging.Info("AttrsUpdateValuesAMQP listener stopped")

	return nil
}

func (s *Application) ImageStorageGetImage(ctx context.Context, imageID int) (*pb.Image, error) {
	is, err := s.container.ImageStorage(ctx)
	if err != nil {
		return nil, err
	}

	img, err := is.Image(ctx, imageID)
	if err != nil {
		return nil, fmt.Errorf("goautowp.ImageStorageGetImage: Image: %w", err)
	}

	return imagemapper.FromStorage(img), nil
}

func (s *Application) ImageStorageGetFormattedImage(
	ctx context.Context,
	imageID int,
	format string,
) (*pb.Image, error) {
	is, err := s.container.ImageStorage(ctx)
	if err != nil {
		return nil, err
	}

	img, err := is.FormattedImage(ctx, imageID, format)
	if err != nil {
		return nil, fmt.Errorf("goautowp.ImageStorageGetFormattedImage: FormattedImage: %w", err)
	}

	return imagemapper.FromStorage(img), nil
}

func (s *Application) ImageStorageFlushFormattedImages(
	ctx context.Context,
	options storage.FlushOptions,
) error {
	is, err := s.container.ImageStorage(ctx)
	if err != nil {
		return err
	}

	return errutil.Wrap(is.Flush(ctx, options), "goautowp.ImageStorageFlushFormattedImages: Flush")
}

func (s *Application) ImageStorageListBrokenImages(
	ctx context.Context,
	dir, offset string,
	out io.Writer,
) error {
	is, err := s.container.ImageStorage(ctx)
	if err != nil {
		return err
	}

	return errutil.Wrap(
		is.ListBrokenImages(ctx, dir, offset, out),
		"goautowp.ImageStorageListBrokenImages: ListBrokenImages",
	)
}

func (s *Application) ImageStorageListUnlinkedObjects(
	ctx context.Context, dir string, moveToLostAndFound bool, offset string,
	out io.Writer,
) error {
	is, err := s.container.ImageStorage(ctx)
	if err != nil {
		return err
	}

	return errutil.Wrap(
		is.ListUnlinkedObjects(ctx, dir, moveToLostAndFound, offset, out),
		"goautowp.ImageStorageListUnlinkedObjects: ListUnlinkedObjects",
	)
}

func (s *Application) AuditDuplicates(ctx context.Context, after int64, sample uint, out io.Writer) error {
	f, err := s.container.DuplicateFinder(ctx)
	if err != nil {
		return err
	}

	return errutil.Wrap(f.Audit(ctx, after, sample, out), "audit duplicates")
}

func (s *Application) MigrateFormatStorageClass(
	ctx context.Context,
	options storage.FormatMigrationOptions,
	out io.Writer,
) error {
	images, err := s.container.ImageStorage(ctx)
	if err != nil {
		return err
	}

	return errutil.Wrap(images.MigrateFormatStorageClass(ctx, options, out), "migrate thumbnail storage class")
}

func (s *Application) AuditImages(ctx context.Context, dir string, out io.Writer) error {
	images, err := s.container.ImageStorage(ctx)
	if err != nil {
		return err
	}

	return errutil.Wrap(images.Audit(ctx, dir, out), "audit images")
}

func (s *Application) startNotificationWorkers(
	ctx, workerCtx context.Context, workers *serviceWorkers, repository *pictures.Repository,
) error {
	commentsRepo, err := s.container.CommentsRepository(ctx)
	if err != nil {
		return err
	}

	messages, err := s.container.MessagingRepository(ctx)
	if err != nil {
		return err
	}

	catalogue, err := s.container.ItemsGRPCServer(ctx)
	if err != nil {
		return err
	}

	for name, publish := range map[string]bool{"item-notification-publisher": true, "item-notification-consumer": false} {
		workers.run(&workers.background, name, func() error {
			catalogue.NotificationDelivery().RunNotifications(workerCtx, s.container.Config().RabbitMQ, publish)

			return nil
		})
	}

	copyrights := pictures.CopyrightDelivery{
		Pictures: repository,
		Hosts:    s.container.HostsManager(),
		Messages: messages,
	}

	for name, publish := range map[string]bool{
		"copyright-notification-publisher": true,
		"copyright-notification-consumer":  false,
	} {
		workers.run(&workers.background, name, func() error {
			copyrights.Run(workerCtx, s.container.Config().RabbitMQ, publish)

			return nil
		})
	}

	workers.run(&workers.background, "comment-deletion-consumer", func() error {
		commentsRepo.RunDeletionNotifications(workerCtx, s.container.Config().RabbitMQ)

		return nil
	})

	for name, publish := range map[string]bool{
		"comment-notification-publisher": true,
		"comment-notification-consumer":  false,
	} {
		workers.run(&workers.background, name, func() error {
			commentsRepo.RunNotifications(workerCtx, s.container.Config().RabbitMQ, publish)

			return nil
		})
	}

	for name, publish := range map[string]bool{
		"achievement-notification-publisher": true,
		"achievement-notification-consumer":  false,
	} {
		workers.run(&workers.background, name, func() error {
			messages.RunAchievementDelivery(
				workerCtx,
				s.container.Config().RabbitMQ,
				publish,
				s.notifyAchievement,
			)

			return nil
		})
	}

	tg, err := s.container.TelegramService(ctx)
	if err != nil {
		return err
	}

	for name, publish := range map[string]bool{
		"picture-notification-publisher": true,
		"picture-notification-consumer":  false,
	} {
		workers.run(&workers.background, name, func() error {
			tg.RunPictureDelivery(workerCtx, s.container.Config().RabbitMQ, publish)

			return nil
		})
	}

	for name, publish := range map[string]bool{
		"message-notification-publisher": true,
		"message-notification-consumer":  false,
	} {
		workers.run(&workers.background, name, func() error {
			tg.RunMessageDelivery(workerCtx, s.container.Config().RabbitMQ, publish)

			return nil
		})
	}

	worker := pictures.CleanupWorker{Pictures: repository, Comments: commentsRepo, Queue: "author-cleanup"}

	workers.run(&workers.background, "author-cleanup-publisher", func() error {
		worker.Run(workerCtx, true)

		return nil
	})
	workers.run(&workers.background, "author-cleanup-consumer", func() error {
		worker.Run(workerCtx, false)

		return nil
	})

	return nil
}

func (s *Application) notifyAchievement(ctx context.Context, id, recipient int64, text string) error {
	tg, err := s.container.TelegramService(ctx)
	if err != nil {
		return err
	}

	return errutil.Wrap(tg.NotifyAchievement(ctx, id, recipient, text), "notify achievement chats")
}
