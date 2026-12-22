package telegram

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/hosts"
	"github.com/autowp/goautowp/internal/messaging"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	"github.com/gin-gonic/gin"
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/require"
)

var errUnexpectedChat = errors.New("unexpected chat")

func chatFixture(t *testing.T) (*Service, *sql.DB) {
	t.Helper()

	cfg := config.LoadConfig("../..")
	pool, err := sql.Open("postgres", cfg.PostgresDSN)
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	_, err = pool.ExecContext(t.Context(), `
 CREATE TEMP TABLE telegram_chat (LIKE public.telegram_chat INCLUDING ALL);
 CREATE TEMP TABLE users(id bigint PRIMARY KEY, deleted boolean, language text);
 CREATE TEMP TABLE achievement_chat_delivery (LIKE public.achievement_chat_delivery INCLUDING ALL);
 INSERT INTO users VALUES (7,false,'en'),(8,false,'en');
 INSERT INTO telegram_chat(chat_id,user_id,messages) VALUES (5000000000,7,true),(5000000001,7,true);`)
	require.NoError(t, err)

	return &Service{
		db:              goqu.New("postgres", pool),
		hostsManager:    hosts.NewManager(cfg.Languages),
		mockModeEnabled: true,
	}, pool
}

func TestChatConfirmationAndSettings(t *testing.T) {
	t.Parallel()
	svc, pool := chatFixture(t)
	ctx := t.Context()

	const chatID int64 = 5000000000

	_, err := pool.ExecContext(
		ctx,
		"UPDATE telegram_chat SET pending_user_id=7,token='sample',token_expires_at=now()-interval '1 minute'",
	)
	require.NoError(t, err)

	confirm := func(chat, user int64, want bool) {
		t.Helper()

		tx, err := svc.db.BeginTx(ctx, nil)
		require.NoError(t, err)
		got, err := confirmIdentity(ctx, tx, chat, user, "sample")
		require.NoError(t, tx.Commit())
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
	confirm(chatID, 7, false)
	_, err = pool.ExecContext(
		ctx,
		"UPDATE telegram_chat SET token_expires_at=now()+interval '1 minute' WHERE chat_id=$1",
		chatID,
	)
	require.NoError(t, err)
	confirm(chatID, 8, false)
	confirm(chatID+1, 7, false)
	confirm(chatID, 7, true)
	confirm(chatID, 7, false)

	for i, tc := range []struct {
		arg     string
		enabled bool
	}{{"of", true}, {"", true}, {"OFF", false}, {"typo", false}, {"On", true}} {
		update := &tgbotapi.Update{Message: &tgbotapi.Message{
			MessageID: i + 1, Chat: &tgbotapi.Chat{ID: chatID}, Text: strings.TrimSpace("/messages " + tc.arg),
			Entities: []tgbotapi.MessageEntity{{Type: "bot_command", Length: len("/messages")}},
		}}
		require.NoError(t, svc.handleMessagesCommand(ctx, update))

		var enabled bool
		require.NoError(
			t,
			pool.QueryRowContext(ctx, "SELECT messages FROM telegram_chat WHERE chat_id=$1", chatID).Scan(&enabled),
		)
		require.Equal(t, tc.enabled, enabled)
	}

	replay := &tgbotapi.Update{
		Message: &tgbotapi.Message{
			MessageID: 3,
			Chat:      &tgbotapi.Chat{ID: chatID},
			Text:      "/messages off",
			Entities:  []tgbotapi.MessageEntity{{Type: "bot_command", Length: len("/messages")}},
		},
	}
	require.NoError(t, svc.handleMessagesCommand(ctx, replay))

	var enabled bool
	require.NoError(
		t,
		pool.QueryRowContext(ctx, "SELECT messages FROM telegram_chat WHERE chat_id=$1", chatID).Scan(&enabled),
	)
	require.True(t, enabled)
}

func TestRetryRemainingAchievementChats(t *testing.T) {
	t.Parallel()
	svc, _ := chatFixture(t)

	var first, second atomic.Int32

	svc.botClient = telegramRequest(func(req *http.Request) (*http.Response, error) {
		if strings.HasSuffix(req.URL.Path, "/getMe") {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(`{"ok":true,"result":{"id":1}}`)),
			}, nil
		}

		if err := req.ParseForm(); err != nil {
			return nil, fmt.Errorf("parse send: %w", err)
		}

		switch req.Form.Get("chat_id") {
		case "5000000000":
			first.Add(1)
		case "5000000001":
			if second.Add(1) == 1 {
				return nil, io.ErrUnexpectedEOF
			}
		default:
			return nil, errUnexpectedChat
		}

		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`{"ok":true,"result":{}}`)),
		}, nil
	})
	require.Error(t, svc.NotifyAchievement(t.Context(), 42, 7, "award"))
	require.NoError(t, svc.NotifyAchievement(t.Context(), 42, 7, "award"))
	require.NoError(t, svc.NotifyAchievement(t.Context(), 42, 7, "award"))
	require.EqualValues(t, 1, first.Load())
	require.EqualValues(t, 2, second.Load())
}

func TestDistinctPictureChats(t *testing.T) {
	t.Parallel()
	svc, pool := chatFixture(t)
	ctx := t.Context()
	_, err := pool.ExecContext(ctx, `
 CREATE TEMP TABLE telegram_brand (LIKE public.telegram_brand INCLUDING ALL);
 CREATE TEMP TABLE picture (id bigint PRIMARY KEY, owner_id bigint);
 INSERT INTO telegram_brand(chat_id,item_id,inbox,new) VALUES
 (5000000000,1,true,true),(5000000000,2,true,true),(5000000002,2,true,true);`)
	require.NoError(t, err)

	brands := svc.db.From(schema.TelegramBrandTable).Select(schema.TelegramBrandTableItemIDCol)

	var ids []notificationChat

	err = svc.newPictureChats(1, brands).ScanStructsContext(ctx, &ids)
	require.NoError(t, err)
	require.ElementsMatch(t, []notificationChat{{ID: 5000000000, Language: "en"}, {ID: 5000000002}}, ids)
	ids = nil
	err = svc.inboxPictureChats(sql.NullInt64{}, []int64{1, 2}).ScanStructsContext(ctx, &ids)
	require.NoError(t, err)
	require.Equal(t, []notificationChat{{ID: 5000000000, Language: "en"}}, ids)
}

func TestIdentityUpdateReplay(t *testing.T) {
	t.Parallel()
	svc, pool := chatFixture(t)
	ctx := t.Context()
	_, err := pool.ExecContext(ctx, `
        CREATE TEMP TABLE telegram_identity_update (LIKE public.telegram_identity_update INCLUDING ALL);
        CREATE TEMP TABLE personal_message (LIKE public.personal_message INCLUDING ALL);
        ALTER TABLE users ADD COLUMN name text DEFAULT 'Driver';`)
	require.NoError(t, err)

	svc.messagingRepository = messaging.NewRepository(svc.db, nil, nil, nil)

	const chat = 5000000000

	reply, err := svc.identityUpdate(ctx, 101, chat, 7, nil)
	require.NoError(t, err)

	var token string
	require.NoError(t, pool.QueryRowContext(ctx, "SELECT token FROM telegram_chat WHERE chat_id=$1", chat).Scan(&token))
	replay, err := svc.identityUpdate(ctx, 101, chat, 7, nil)
	require.NoError(t, err)
	require.Equal(t, reply, replay)

	var messages int
	require.NoError(t, pool.QueryRowContext(ctx, "SELECT count(*) FROM personal_message").Scan(&messages))
	require.Equal(t, 1, messages)

	reply, err = svc.identityUpdate(ctx, 102, chat, 7, []string{token})
	require.NoError(t, err)
	require.Contains(t, reply, "Complete.")

	replay, err = svc.identityUpdate(ctx, 102, chat, 7, []string{token})
	require.NoError(t, err)
	require.Equal(t, reply, replay)
	reply, err = svc.identityUpdate(ctx, 103, chat, 7, []string{token})
	require.NoError(t, err)
	require.Contains(t, reply, "Token not matched")
}

func TestPictureBroadcastContinuesAfterError(t *testing.T) {
	t.Parallel()

	var sent, attempts atomic.Int32

	svc, pool := chatFixture(t)
	svc.botClient = telegramRequest(func(req *http.Request) (*http.Response, error) {
		if strings.HasSuffix(req.URL.Path, "/sendMessage") {
			if err := req.ParseForm(); err != nil {
				return nil, fmt.Errorf("read send: %w", err)
			}

			if req.Form.Get("chat_id") == "1" && attempts.Add(1) == 1 {
				return &http.Response{StatusCode: http.StatusTooManyRequests, Body: io.NopCloser(strings.NewReader(
					`{"ok":false,"error_code":429,"description":"rate limit","parameters":{"retry_after":600}}`))}, nil
			}

			if _, ok := req.Context().Deadline(); !ok {
				return nil, context.DeadlineExceeded
			}

			sent.Add(1)
		}

		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`{"ok":true,"result":{}}`)),
		}, nil
	})

	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()

	_, err := pool.ExecContext(
		ctx,
		"CREATE TEMP TABLE telegram_picture_delivery (LIKE public.telegram_picture_delivery INCLUDING ALL)",
	)
	require.NoError(t, err)

	recipients := svc.db.From(goqu.L("(VALUES (1,''),(-2,''),(3,'')) AS c(chat_id,language)")).
		Select(goqu.C("chat_id"), goqu.C("language"))
	require.NoError(t, svc.enqueuePicture(ctx, recipients, "example"))

	for _, body := range []string{"1", "2", "3", "2", "1"} {
		require.NoError(t, svc.deliverPicture(ctx, amqp.Delivery{Body: []byte(body)}))
	}

	require.EqualValues(t, 2, sent.Load())

	var pending int
	require.NoError(
		t,
		pool.QueryRowContext(ctx, `SELECT count(*) FROM telegram_picture_delivery
 WHERE lease_until>now()+interval '9 minutes' AND NOT published`).
			Scan(&pending),
	)
	require.Equal(t, 1, pending)

	_, err = pool.ExecContext(ctx, "UPDATE telegram_picture_delivery SET lease_until=now()")
	require.NoError(t, err)
	require.NoError(t, svc.deliverPicture(ctx, amqp.Delivery{Body: []byte("1")}))
	require.EqualValues(t, 3, sent.Load())
}

func TestWebhookTransportError(t *testing.T) {
	t.Parallel()

	secret := t.Name()

	svc := &Service{
		config: config.TelegramConfig{AccessToken: secret, WebhookToken: "hook"},
		botClient: telegramRequest(func(req *http.Request) (*http.Response, error) {
			return nil, &url.Error{Op: "POST", URL: req.URL.String(), Err: io.ErrUnexpectedEOF}
		}),
	}
	_, err := svc.getBotAPI(t.Context())
	require.ErrorIs(t, err, errTelegramRequest)
	require.NotContains(t, err.Error(), secret)

	router := gin.New()
	svc.SetupRouter(router)

	res := httptest.NewRecorder()
	router.ServeHTTP(
		res,
		httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/telegram/webhook/token/hook", nil),
	)
	require.Equal(t, http.StatusInternalServerError, res.Code)
	require.Empty(t, res.Body.String())
}

func TestUnsubscribeRollback(t *testing.T) {
	t.Parallel()
	svc, pool := chatFixture(t)
	ctx := t.Context()
	_, err := pool.ExecContext(ctx, `
        CREATE TEMP TABLE telegram_brand (LIKE public.telegram_brand INCLUDING ALL);
        CREATE TEMP TABLE keep_chat(chat_id bigint REFERENCES telegram_chat(chat_id));
        INSERT INTO keep_chat VALUES(5000000000);
        INSERT INTO telegram_brand(chat_id,item_id,new) VALUES(5000000000,1,true);`)
	require.NoError(t, err)
	require.Error(t, svc.unsubscribeChat(ctx, 5000000000))

	var count int
	require.NoError(t, pool.QueryRowContext(ctx, "SELECT count(*) FROM telegram_brand").Scan(&count))
	require.Equal(t, 1, count)
}
