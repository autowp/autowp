package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	_ "time/tzdata" // Embed time zone data for deployments without a system zoneinfo database.

	"github.com/autowp/goautowp"
	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/image/storage"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/util"
	"github.com/gin-gonic/gin"
	"github.com/urfave/cli/v3"
	"gopkg.in/gographics/imagick.v3/imagick"
)

const (
	defaultFormatMigrationWorkers = 4
	itemIDFlag                    = "item_id"
	userIDFlag                    = "user_id"
	parentItemTypeIDFlag          = "parent_item_type_id"
)

const (
	attrsUpdateValuesAMQPFlag = "attrs-update-values-amqp"
	imageStorageFormatFlag    = "format"
	imageStorageImageIDFlag   = "image_id"
	imageStorageRecreateFlag  = "recreate"
	imageStorageExtFlag       = "ext"
	limitFlag                 = "limit"
	afterFlag                 = "after"
	dryRunFlag                = "dry-run"
	loglevelFlag              = "loglevel"
	ginmodeFlag               = "ginmode"
	dirFlag                   = "dir"
	offsetFlag                = "offset"
)

var autowpApp *goautowp.Application

func captureOsInterrupt() chan bool {
	quit := make(chan bool)

	go func() {
		c := make(chan os.Signal, 2)
		signal.Notify(c, os.Interrupt, syscall.SIGTERM)

		for sig := range c {
			logging.Infof("captured %v, stopping and exiting.", sig)

			close(quit)

			break
		}
	}()

	return quit
}

func main() { os.Exit(mainReturnWithCode()) }

func mainReturnWithCode() int { //nolint:maintidx // Keep CLI dispatch and exit codes together.
	if err := logging.SetLevel("warn"); err != nil {
		panic(err)
	}

	imagick.Initialize()

	defer imagick.Terminate()

	cfg := config.LoadConfig(".")

	config.ValidateConfig(cfg)

	// Before the CLI runs, so an explicitly passed --ginmode still wins (its flag Action fires
	// only when the flag is actually given, and that happens later).
	if cfg.GinMode != "" {
		gin.SetMode(cfg.GinMode)
	}

	autowpApp = goautowp.NewApplication(cfg)
	defer util.Close(autowpApp)

	app := &cli.Command{
		Name:        "goautowp",
		Description: "autowp cli interface",
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:     loglevelFlag,
				Value:    "info",
				Usage:    "trace|debug|info|warn|error|fatal|panic",
				Required: false,
				Action: func(_ context.Context, _ *cli.Command, value string) error {
					if value == "" {
						return nil
					}

					if err := logging.SetLevel(value); err != nil {
						logging.Fatal(err)
					}

					return nil
				},
			},
			&cli.StringFlag{
				Name:     ginmodeFlag,
				Value:    "release",
				Usage:    gin.DebugMode + "|" + gin.TestMode + "|" + gin.ReleaseMode,
				Required: false,
				Action: func(_ context.Context, _ *cli.Command, value string) error {
					gin.SetMode(value)

					return nil
				},
			},
		},
		Commands: []*cli.Command{
			{
				Name:    "image-storage",
				Aliases: []string{"images"},
				Commands: []*cli.Command{
					{
						Name:  "migrate-format-storage-class",
						Usage: "Apply the configured S3 storage class to existing thumbnails",
						Flags: []cli.Flag{
							&cli.StringFlag{Name: "prefix", Usage: "Only scan keys starting with this prefix"},
							&cli.StringFlag{Name: afterFlag, Usage: "Resume after this object key (exclusive)"},
							&cli.UintFlag{Name: limitFlag, Usage: "Maximum keys to scan (zero scans all)"},
							&cli.IntFlag{
								Name: "workers", Value: defaultFormatMigrationWorkers,
								Usage: "Maximum simultaneous thumbnail migrations",
							},
							&cli.BoolFlag{Name: dryRunFlag, Usage: "Count candidates without copying objects"},
						},
						Action: func(ctx context.Context, cmd *cli.Command) error {
							ctx, cancel := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
							defer cancel()

							return autowpApp.MigrateFormatStorageClass(ctx, storage.FormatMigrationOptions{
								Workers: cmd.Int("workers"),
								Prefix:  cmd.String("prefix"),
								After:   cmd.String(afterFlag),
								Limit:   cmd.Uint(limitFlag),
								DryRun:  cmd.Bool(dryRunFlag),
							}, cmd.Writer)
						},
					},
					{
						Name: "audit", Usage: "Compare one image directory with its S3 inventory (read only)",
						Flags: []cli.Flag{&cli.StringFlag{Name: dirFlag, Required: true}},
						Action: func(ctx context.Context, command *cli.Command) error {
							return autowpApp.AuditImages(ctx, command.String(dirFlag), command.Writer)
						},
					},
					{
						Name: "get-image",
						Flags: []cli.Flag{
							&cli.StringFlag{
								Name:     imageStorageImageIDFlag,
								Value:    "english",
								Usage:    "Image ID",
								Required: true,
							},
						},
						Action: func(ctx context.Context, command *cli.Command) error {
							i, err := autowpApp.ImageStorageGetImage(
								ctx,
								command.Int(imageStorageImageIDFlag),
							)
							if err != nil {
								return fmt.Errorf("main.mainReturnWithCode: ImageStorageGetImage: %w", err)
							}

							logging.Printf("%v", i)

							return nil
						},
					},
					{
						Name: "get-formatted-image",
						Flags: []cli.Flag{
							&cli.StringFlag{
								Name:     imageStorageImageIDFlag,
								Usage:    "Image ID",
								Required: true,
							},
							&cli.StringFlag{
								Name:     imageStorageFormatFlag,
								Usage:    "Format",
								Required: true,
							},
						},
						Action: func(ctx context.Context, command *cli.Command) error {
							img, err := autowpApp.ImageStorageGetFormattedImage(
								ctx,
								command.Int(imageStorageImageIDFlag),
								command.String(imageStorageFormatFlag),
							)
							if err != nil {
								return fmt.Errorf("main.mainReturnWithCode: ImageStorageGetFormattedImage: %w", err)
							}

							logging.Printf("%v", img)

							return nil
						},
					},
					{
						Name: "flush-formatted-images",
						Flags: []cli.Flag{
							&cli.StringFlag{
								Name:     imageStorageFormatFlag,
								Value:    "",
								Usage:    "Format",
								Required: true,
							},
							&cli.StringFlag{
								Name:     imageStorageExtFlag,
								Value:    "",
								Usage:    "jpg",
								Required: false,
							},
							&cli.UintFlag{
								Name:     limitFlag,
								Value:    0,
								Usage:    "limit",
								Required: false,
							},
							&cli.BoolFlag{
								Name:     imageStorageRecreateFlag,
								Required: false,
							},
						},
						Action: func(ctx context.Context, command *cli.Command) error {
							err := autowpApp.ImageStorageFlushFormattedImages(
								ctx,
								storage.FlushOptions{
									Format:   command.String(imageStorageFormatFlag),
									Ext:      command.String(imageStorageExtFlag),
									Recreate: command.Bool(imageStorageRecreateFlag),
									Limit:    command.Uint(limitFlag),
								},
							)
							if err != nil {
								return fmt.Errorf("main.mainReturnWithCode: ImageStorageFlushFormattedImages: %w", err)
							}

							return nil
						},
					},
					{
						Name: "list-broken-images",
						Flags: []cli.Flag{
							&cli.StringFlag{
								Name:     dirFlag,
								Value:    "",
								Usage:    "dir",
								Required: true,
							},
							&cli.StringFlag{
								Name:     offsetFlag,
								Value:    "",
								Usage:    "offset",
								Required: false,
							},
						},
						Action: func(ctx context.Context, command *cli.Command) error {
							return autowpApp.ImageStorageListBrokenImages(
								ctx,
								command.String(dirFlag),
								command.String(offsetFlag),
								command.Writer,
							)
						},
					},
					{
						Name: "list-unlinked-objects",
						Flags: []cli.Flag{
							&cli.StringFlag{
								Name:     dirFlag,
								Value:    "",
								Usage:    "dir",
								Required: true,
							},
							&cli.BoolFlag{
								Name:     "move-to-lost-and-found",
								Value:    false,
								Usage:    "true",
								Required: false,
							},
							&cli.StringFlag{
								Name:     offsetFlag,
								Value:    "",
								Usage:    "offset",
								Required: false,
							},
						},
						Action: func(ctx context.Context, command *cli.Command) error {
							return autowpApp.ImageStorageListUnlinkedObjects(ctx,
								command.String(dirFlag),
								command.Bool("move-to-lost-and-found"),
								command.String(offsetFlag),
								command.Writer,
							)
						},
					},
				},
			},
			{
				Name: "serve",
				Flags: []cli.Flag{
					&cli.BoolFlag{
						Name:     "df-amqp",
						Required: false,
					},
					&cli.BoolFlag{
						Name:     "monitoring-amqp",
						Required: false,
					},
					&cli.BoolFlag{
						Name:     "grpc",
						Required: false,
					},
					&cli.BoolFlag{
						Name:     "public",
						Required: false,
					},
					&cli.BoolFlag{
						Name:     "autoban",
						Required: false,
					},
					&cli.BoolFlag{
						Name:     attrsUpdateValuesAMQPFlag,
						Required: false,
					},
				},
				Action: func(ctx context.Context, cli *cli.Command) error {
					err := autowpApp.MigratePostgres(ctx)
					if err != nil {
						return fmt.Errorf("main.mainReturnWithCode: MigratePostgres: %w", err)
					}

					quit := captureOsInterrupt()

					return autowpApp.Serve(ctx, goautowp.ServeOptions{
						DuplicateFinderAMQP:   cli.Bool("df-amqp"),
						MonitoringAMQP:        cli.Bool("monitoring-amqp"),
						GRPC:                  cli.Bool("grpc"),
						Public:                cli.Bool("public"),
						Autoban:               cli.Bool("autoban"),
						AttrsUpdateValuesAMQP: cli.Bool(attrsUpdateValuesAMQPFlag),
					}, quit)
				},
			},
			{
				Name: "migrate-postgres",
				Action: func(ctx context.Context, _ *cli.Command) error {
					return autowpApp.MigratePostgres(ctx)
				},
			},
			{
				Name: "scheduler-hourly",
				Action: func(ctx context.Context, _ *cli.Command) error {
					return autowpApp.SchedulerHourly(ctx)
				},
			},
			{
				Name: "scheduler-daily",
				Action: func(ctx context.Context, _ *cli.Command) error {
					return autowpApp.SchedulerDaily(ctx)
				},
			},
			{
				Name: "scheduler-midnight",
				Action: func(ctx context.Context, _ *cli.Command) error {
					return autowpApp.SchedulerMidnight(ctx)
				},
			},
			{
				Name: "export-users-to-keycloak",
				Action: func(ctx context.Context, _ *cli.Command) error {
					return autowpApp.ExportUsersToKeycloak(ctx)
				},
			},
			{
				Name: "scheduler-generate-index-cache",
				Action: func(ctx context.Context, _ *cli.Command) error {
					return autowpApp.GenerateIndexCache(ctx)
				},
			},
			{
				Name: "specs-refresh-conflict-flags",
				Action: func(ctx context.Context, _ *cli.Command) error {
					return autowpApp.SpecsRefreshConflictFlags(ctx)
				},
			},
			{
				Name: "specs-refresh-item-conflict-flags",
				Flags: []cli.Flag{
					&cli.Int64Flag{
						Name:     itemIDFlag,
						Value:    0,
						Usage:    itemIDFlag,
						Required: true,
					},
				},
				Action: func(ctx context.Context, command *cli.Command) error {
					return autowpApp.SpecsRefreshItemConflictFlags(ctx, command.Int64(itemIDFlag))
				},
			},
			{
				Name: "specs-refresh-user-stat",
				Flags: []cli.Flag{
					&cli.Int64Flag{
						Name:     userIDFlag,
						Value:    0,
						Usage:    userIDFlag,
						Required: true,
					},
				},
				Action: func(ctx context.Context, command *cli.Command) error {
					return autowpApp.SpecsRefreshUserConflicts(ctx, command.Int64(userIDFlag))
				},
			},
			{
				Name: "specs-refresh-users-stat",
				Action: func(ctx context.Context, _ *cli.Command) error {
					return autowpApp.SpecsRefreshUsersConflicts(ctx)
				},
			},
			{
				Name: "specs-refresh-actual-values",
				Action: func(ctx context.Context, _ *cli.Command) error {
					return autowpApp.SpecsRefreshActualValues(ctx)
				},
			},
			{
				Name:  "specs-volume-backfill",
				Usage: "Recompute users.specs_volume for every user; one-off fix for values frozen by a bug",
				Action: func(ctx context.Context, _ *cli.Command) error {
					return autowpApp.SpecsVolumeBackfill(ctx)
				},
			},
			{
				Name: "refresh-item-parent-language",
				Flags: []cli.Flag{
					&cli.UintFlag{
						Name:     limitFlag,
						Value:    0,
						Usage:    "limit",
						Required: true,
					},
					&cli.IntFlag{
						Name:     parentItemTypeIDFlag,
						Value:    int(schema.ItemTableItemTypeIDBrand),
						Usage:    parentItemTypeIDFlag,
						Required: false,
					},
				},
				Action: func(ctx context.Context, command *cli.Command) error {
					parentItemTypeID := command.Int(parentItemTypeIDFlag)

					return autowpApp.RefreshItemParentLanguage(ctx,
						schema.ItemTableItemTypeID(parentItemTypeID),
						command.Uint(limitFlag),
					)
				},
			},
			{
				Name: "catalogue-refresh-brand-vehicle",
				Action: func(ctx context.Context, _ *cli.Command) error {
					return autowpApp.RefreshItemParentAllAuto(ctx)
				},
			},
			{
				Name: "catalogue-rebuild-item-order-cache",
				Action: func(ctx context.Context, _ *cli.Command) error {
					return autowpApp.RebuildItemOrderCache(ctx)
				},
			},
			{
				Name: "df",
				Commands: []*cli.Command{
					{
						Name:  "audit",
						Usage: "Check duplicate index coverage and directed pairs (read only)",
						Flags: []cli.Flag{
							&cli.UintFlag{Name: "sample", Usage: "Maximum originals to download and hash"},
							&cli.Int64Flag{Name: afterFlag, Usage: "Sample picture IDs after this ID"},
						},
						Action: func(ctx context.Context, command *cli.Command) error {
							return autowpApp.AuditDuplicates(
								ctx,
								command.Int64(afterFlag),
								command.Uint("sample"),
								command.Writer,
							)
						},
					},
				},
			},
			{
				Name: "pictures",
				Commands: []*cli.Command{
					{
						Name: "df-index",
						Action: func(ctx context.Context, _ *cli.Command) error {
							return autowpApp.PicturesDfIndex(ctx)
						},
					},
					{
						Name: "fix-filenames",
						Action: func(ctx context.Context, _ *cli.Command) error {
							return autowpApp.PicturesFixFilenames(ctx)
						},
					},
					{
						Name: "clear-queue",
						Action: func(ctx context.Context, _ *cli.Command) error {
							return autowpApp.PicturesClearQueue(ctx)
						},
					},
				},
			},
			{
				Name: "build-brands-sprite",
				Action: func(ctx context.Context, _ *cli.Command) error {
					return autowpApp.BuildBrandsSprite(ctx)
				},
			},
			{
				Name: "users",
				Commands: []*cli.Command{
					{
						Name:  "backfill-contacts",
						Usage: "Move social-network links out of the legacy users.url field into user_contact",
						Flags: []cli.Flag{
							&cli.BoolFlag{
								Name:  dryRunFlag,
								Usage: "only report what would change",
							},
						},
						Action: func(ctx context.Context, cmd *cli.Command) error {
							return autowpApp.UsersBackfillContacts(ctx, cmd.Bool(dryRunFlag))
						},
					},
				},
			},
			{
				Name: "telegram",
				Commands: []*cli.Command{
					{
						Name: "webhook-info",
						Action: func(ctx context.Context, _ *cli.Command) error {
							return autowpApp.TelegramWebhookInfo(ctx)
						},
					},
					{
						Name: "register-webhook",
						Action: func(ctx context.Context, _ *cli.Command) error {
							return autowpApp.TelegramRegisterWebhook(ctx)
						},
					},
				},
			},
		},
	}

	if err := app.Run(context.Background(), os.Args); err != nil {
		logging.Error(err)

		return 1
	}

	return 0
}
