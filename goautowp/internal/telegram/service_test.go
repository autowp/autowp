package telegram

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Nerzal/gocloak/v14"
	"github.com/autowp/goautowp/internal/compliance"
	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/hosts"
	"github.com/autowp/goautowp/internal/i18nbundle"
	"github.com/autowp/goautowp/internal/image/storage"
	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/messaging"
	"github.com/autowp/goautowp/internal/pictures"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/textstorage"
	"github.com/autowp/goautowp/internal/users"
	"github.com/doug-martin/goqu/v9"
	_ "github.com/doug-martin/goqu/v9/dialect/postgres" // enable postgres dialect
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	_ "github.com/golang-migrate/migrate/v4/database/postgres" // enable postgres migrations
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestInboxCommand(t *testing.T) {
	t.Parallel()

	if err := logging.SetLevel("debug"); err != nil {
		t.Fatal(err)
	}

	cfg := config.LoadConfig("../..")
	db, err := sql.Open("postgres", cfg.PostgresDSN)
	require.NoError(t, err)
	db.SetMaxOpenConns(2)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	goquDB := goqu.New("postgres", db)
	ctx := t.Context()

	client := gocloak.NewClient(cfg.Keycloak.URL)

	imageStorage, err := storage.NewStorage(goquDB, cfg.ImageStorage)
	require.NoError(t, err)

	usersRepo := users.NewRepository(
		goquDB,
		"",
		cfg.Languages,
		client,
		cfg.Keycloak,
		cfg.MessageInterval,
		imageStorage,
	)
	textStorageRepo := textstorage.New(goquDB)
	itemParentLanguageRepository := items.NewItemParentLanguageRepository(goquDB, cfg.ContentLanguages)
	itemRepo := items.NewRepository(
		goquDB,
		cfg.MostsMinCarsCount,
		itemParentLanguageRepository,
		textStorageRepo,
		imageStorage,
	)
	i18n, err := i18nbundle.New()
	require.NoError(t, err)

	messagingRepo := messaging.NewRepository(
		goquDB,
		func(_ context.Context, _, _ int64, _ string) error {
			return nil
		},
		func(_ context.Context, _ []int64) error {
			return nil
		},
		i18n,
	)
	complianceRepo := compliance.NewRepository(goquDB, textStorageRepo)

	picturesRepo := pictures.NewRepository(pictures.RepositoryDependencies{
		DB:                               goquDB,
		ImageStorage:                     imageStorage,
		TextStorageRepository:            textStorageRepo,
		ItemsRepository:                  itemRepo,
		ComplianceRepository:             complianceRepo,
		RabbitMQ:                         cfg.RabbitMQ,
		DuplicateFinderConfig:            cfg.DuplicateFinder,
		AfterPictureAccepted:             func(context.Context) error { return nil },
		AfterPictureAcceptedAchievements: func(context.Context, sql.NullInt64, int64) error { return nil },
		AfterPictureQueuedForRemoval:     func(context.Context, int64) error { return nil },
	})

	userID := createRandomUser(ctx, t, goquDB)

	repository := NewService(
		cfg.Telegram,
		goquDB,
		hosts.NewManager(cfg.Languages),
		usersRepo,
		itemRepo,
		messagingRepo,
		picturesRepo,
	)
	repository.enableMockMode()

	err = repository.handleMeCommand(ctx, &tgbotapi.Update{
		Message: &tgbotapi.Message{
			Chat:     &tgbotapi.Chat{},
			Text:     fmt.Sprintf("/%s %d", commandMe, userID),
			Entities: []tgbotapi.MessageEntity{{Type: "bot_command", Length: len(commandMe)}},
		},
	})
	require.NoError(t, err)

	err = repository.handleInboxCommand(ctx, &tgbotapi.Update{
		Message: &tgbotapi.Message{
			Chat: &tgbotapi.Chat{},
		},
	})
	require.NoError(t, err)
}

func createRandomUser(ctx context.Context, t *testing.T, db *goqu.Database) int64 {
	t.Helper()

	var id int64

	random := rand.New(rand.NewSource(time.Now().UnixNano())) //nolint:gosec // Fixture data only.

	emailAddr := "test" + strconv.Itoa(random.Int()) + "@example.com"
	name := "ivan"
	success, err := db.Insert(schema.UserTable).
		Rows(goqu.Record{
			schema.UserTableLoginColName:          nil,
			schema.UserTableEmailColName:          emailAddr,
			schema.UserTablePasswordColName:       nil,
			schema.UserTableEmailToCheckColName:   nil,
			schema.UserTableHideEmailColName:      true,
			schema.UserTableEmailCheckCodeColName: nil,
			schema.UserTableNameColName:           name,
			schema.UserTableRegDateColName:        goqu.Func("NOW"),
			schema.UserTableLastOnlineColName:     goqu.Func("NOW"),
			schema.UserTableTimezoneColName:       "Europe/Moscow",
			schema.UserTableLastIPColName:         goqu.Func("INET", "127.0.0.1"),
			schema.UserTableLanguageColName:       schema.EnglishLanguageCode,
			schema.UserTableUUIDColName:           uuid.New().String(),
		}).
		Returning(schema.UserTableIDCol).
		Executor().ScanValContext(ctx, &id)
	require.NoError(t, err)
	require.True(t, success)

	return id
}

func TestConcurrentBotInitialization(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	service := &Service{botClient: telegramRequest(func(*http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			return nil, context.DeadlineExceeded
		}

		return &http.Response{
			StatusCode: http.StatusOK,
			Body: io.NopCloser(
				strings.NewReader(`{"ok":true,"result":{"id":42,"is_bot":true,"first_name":"test"}}`),
			),
		}, nil
	})}
	_, err := service.getBotAPI()
	require.Error(t, err)

	const workers = 12

	result := make(chan *tgbotapi.BotAPI, workers)
	for range workers {
		go func() {
			bot, err := service.getBotAPI()
			if err != nil {
				t.Errorf("get bot: %v", err)
			}

			result <- bot
		}()
	}

	first := <-result
	require.NotNil(t, first)

	for range workers - 1 {
		require.Same(t, first, <-result)
	}

	require.EqualValues(t, 2, calls.Load())
}
