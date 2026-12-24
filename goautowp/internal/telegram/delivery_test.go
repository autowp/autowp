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
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/hosts"
	"github.com/autowp/goautowp/internal/jobqueue"
	"github.com/autowp/goautowp/internal/messaging"
	"github.com/autowp/goautowp/internal/pictures"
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
 CREATE TEMP TABLE telegram_group_migration (LIKE public.telegram_group_migration INCLUDING ALL);
 CREATE TEMP TABLE telegram_group_membership (LIKE public.telegram_group_membership INCLUDING ALL);
 CREATE TEMP TABLE telegram_picture_group_recipient (LIKE public.telegram_picture_group_recipient INCLUDING ALL);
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
	delay, ok := errors.AsType[*jobqueue.RetryAfterError](svc.NotifyAchievement(t.Context(), 42, 7, "award"))
	require.True(t, ok)
	require.True(t, delay.Until.After(time.Now()))
	require.NoError(t, svc.NotifyAchievement(t.Context(), 42, 7, "award"))
	require.NoError(t, svc.NotifyAchievement(t.Context(), 42, 7, "award"))
	require.EqualValues(t, 1, first.Load())
	require.EqualValues(t, 2, second.Load())
}

func pictureFixture(t *testing.T, pool *sql.DB) {
	t.Helper()
	_, err := pool.ExecContext(t.Context(), `
 CREATE TEMP TABLE telegram_picture_delivery (LIKE public.telegram_picture_delivery INCLUDING ALL);
 CREATE TEMP TABLE telegram_brand (LIKE public.telegram_brand INCLUDING ALL);
 CREATE TEMP TABLE picture (id bigint PRIMARY KEY,owner_id bigint,identity text,status text);
 CREATE TEMP TABLE item (id bigint PRIMARY KEY,item_type_id int);
 CREATE TEMP TABLE item_parent_cache (item_id bigint,parent_id bigint);
 CREATE TEMP TABLE picture_item (item_id bigint,picture_id bigint);
 INSERT INTO item VALUES(1,5),(2,5);
 INSERT INTO item_parent_cache VALUES(10,1),(10,2);
 INSERT INTO picture_item VALUES(10,7);
 INSERT INTO picture VALUES(7,NULL,'example','accepted');
 INSERT INTO telegram_brand(chat_id,item_id,inbox,new) VALUES
 (5000000000,1,true,true),(5000000000,2,true,true),(5000000002,2,true,true);`)
	require.NoError(t, err)
}

func TestDistinctPictureChats(t *testing.T) {
	t.Parallel()
	svc, pool := chatFixture(t)
	pictureFixture(t, pool)

	var ids []int64

	selectIDs := func(status schema.PictureStatus) {
		t.Helper()

		ids = nil
		require.NoError(
			t,
			pictures.PictureNotificationRecipients(svc.db, 7, status).
				Select(schema.TelegramBrandTableChatIDCol).
				ScanValsContext(t.Context(), &ids),
		)
	}
	selectIDs(schema.PictureStatusAccepted)
	require.ElementsMatch(t, []int64{5000000000, 5000000002}, ids)
	_, err := pool.ExecContext(t.Context(), "UPDATE picture SET status='inbox'")
	require.NoError(t, err)
	selectIDs(schema.PictureStatusInbox)
	require.Equal(t, []int64{5000000000}, ids)
}

func TestIdentityUpdateReplay(t *testing.T) {
	t.Parallel()
	svc, pool := chatFixture(t)
	ctx := t.Context()
	_, err := pool.ExecContext(ctx, `
        CREATE TEMP TABLE telegram_identity_update (LIKE public.telegram_identity_update INCLUDING ALL);
        CREATE TEMP TABLE telegram_message_delivery (LIKE public.telegram_message_delivery INCLUDING ALL);
        CREATE TEMP TABLE personal_message (LIKE public.personal_message INCLUDING ALL);
        ALTER TABLE users ADD COLUMN name text DEFAULT 'Driver';`)
	require.NoError(t, err)

	svc.messagingRepository = messaging.NewRepository(svc.db, nil, nil)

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

func TestStaleIdentityDeliveries(t *testing.T) {
	t.Parallel()
	svc, pool := chatFixture(t)
	ctx := t.Context()
	_, err := pool.ExecContext(ctx, `
 CREATE TEMP TABLE telegram_identity_update (LIKE public.telegram_identity_update INCLUDING ALL);
 CREATE TEMP TABLE telegram_message_delivery (LIKE public.telegram_message_delivery INCLUDING ALL);
 CREATE TEMP TABLE personal_message (LIKE public.personal_message INCLUDING ALL);
 ALTER TABLE users ADD COLUMN name text DEFAULT 'Driver';`)
	require.NoError(t, err)

	svc.messagingRepository = messaging.NewRepository(svc.db, nil, nil)

	const chat = 5000000000

	request := func(update int) int64 {
		t.Helper()

		_, err := svc.identityUpdate(ctx, update, chat, 7, nil)
		require.NoError(t, err)

		var id int64
		require.NoError(
			t,
			pool.QueryRowContext(ctx, "SELECT max(id) FROM telegram_message_delivery WHERE chat_id=$1", chat).Scan(&id),
		)

		return id
	}

	var sends int

	svc.botClient = telegramRequest(func(req *http.Request) (*http.Response, error) {
		if strings.HasSuffix(req.URL.Path, "/sendMessage") {
			sends++
		}

		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`{"ok":true,"result":{}}`)),
		}, nil
	})
	deliver := func(id int64) {
		t.Helper()
		require.NoError(t, svc.deliverMessage(ctx, amqp.Delivery{Body: []byte(strconv.FormatInt(id, 10))}))
	}
	oldID := request(201)
	currentID := request(202)

	deliver(oldID)
	require.Zero(t, sends)
	deliver(currentID)
	require.Equal(t, 1, sends)

	expiredID := request(203)
	_, err = pool.ExecContext(ctx, "UPDATE telegram_chat SET token_expires_at=now() WHERE chat_id=$1", chat)
	require.NoError(t, err)
	deliver(expiredID)
	require.Equal(t, 1, sends)
}

func TestPictureBroadcastContinuesAfterError(t *testing.T) {
	t.Parallel()

	var sent, attempts atomic.Int32

	svc, pool := chatFixture(t)
	svc.botClient = telegramRequest(func(req *http.Request) (*http.Response, error) {
		if !strings.HasSuffix(req.URL.Path, "/sendMessage") {
			return broadcastSuccess(), nil
		}

		if err := req.ParseForm(); err != nil {
			return nil, fmt.Errorf("read send: %w", err)
		}

		if _, err := pool.ExecContext(req.Context(), "SELECT 1"); err != nil {
			return nil, fmt.Errorf("database unavailable during send: %w", err)
		}

		if req.Form.Get("chat_id") == "1" {
			require.Contains(t, req.Form.Get("text"), "https://wheelsage.org/")
		}

		if !strings.Contains(req.Form.Get("text"), "example") {
			return nil, errUnexpectedChat
		}

		if req.Form.Get("chat_id") == "1" && attempts.Add(1) == 1 {
			return &http.Response{StatusCode: http.StatusTooManyRequests, Body: io.NopCloser(strings.NewReader(
				`{"ok":false,"error_code":429,"description":"rate limit","parameters":{"retry_after":600}}`))}, nil
		}

		if _, ok := req.Context().Deadline(); !ok {
			return nil, context.DeadlineExceeded
		}

		sent.Add(1)

		return broadcastSuccess(), nil
	})

	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()

	pictureFixture(t, pool)
	_, err := pool.ExecContext(ctx, `
 INSERT INTO telegram_chat(chat_id,user_id) VALUES(1,7); UPDATE users SET language='unknown' WHERE id=7;
 INSERT INTO telegram_brand(chat_id,item_id,new) VALUES(1,1,true),(-2,1,true),(3,1,true);
 INSERT INTO telegram_picture_delivery(chat_id,language,picture_identity,picture_id,event_status)
 VALUES(1,'','old',7,'accepted'),(-2,'','old',7,'accepted'),(3,'','old',7,'accepted');`)
	require.NoError(t, err)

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

func TestStalePictureJobs(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ name, change, status string }{
		{"unsubscribed", "UPDATE telegram_brand SET new=false", "accepted"},
		{"picture removed", "DELETE FROM picture", "accepted"},
		{"approval withdrawn", "UPDATE picture SET status='removing'", "accepted"},
		{"brand detached", "DELETE FROM item_parent_cache", "accepted"},
		{"account rebound", "UPDATE telegram_chat SET user_id=8", "inbox"},
		{"account deleted", "UPDATE users SET deleted=true", "inbox"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			svc, pool := chatFixture(t)
			pictureFixture(t, pool)
			ctx := t.Context()
			_, err := pool.ExecContext(ctx, "UPDATE picture SET status=$1", tc.status)
			require.NoError(t, err)
			_, err = pool.ExecContext(ctx, tc.change)
			require.NoError(t, err)

			var id int64
			require.NoError(t, pool.QueryRowContext(ctx, `INSERT INTO telegram_picture_delivery
 (chat_id,language,picture_identity,picture_id,event_status,recipient_user_id)
 VALUES(5000000000,'en','example',7,$1,7) RETURNING id`, tc.status).Scan(&id))
			require.NoError(t, svc.deliverPicture(ctx, amqp.Delivery{Body: []byte(strconv.FormatInt(id, 10))}))

			var count int
			require.NoError(t, pool.QueryRowContext(ctx, "SELECT count(*) FROM telegram_picture_delivery").Scan(&count))
			require.Zero(t, count)
		})
	}
}

func TestPictureDeliveryRetriesDatabaseWithoutResending(t *testing.T) {
	t.Parallel()
	svc, pool := chatFixture(t)
	pictureFixture(t, pool)
	ctx := t.Context()
	_, err := pool.ExecContext(ctx, `
 CREATE TEMP SEQUENCE notification_attempt;
 CREATE FUNCTION pg_temp.fail_once() RETURNS trigger LANGUAGE plpgsql AS
 $$ BEGIN IF nextval('pg_temp.notification_attempt')=1 THEN
 RAISE EXCEPTION 'temporary failure' USING ERRCODE='40001'; END IF; RETURN OLD; END $$;
 CREATE TRIGGER fail_once BEFORE DELETE ON telegram_picture_delivery FOR EACH ROW EXECUTE FUNCTION pg_temp.fail_once();
 INSERT INTO telegram_picture_delivery(chat_id,language,picture_identity,picture_id,event_status)
 VALUES(5000000000,'en','example',7,'accepted');`)
	require.NoError(t, err)

	var sends int

	svc.botClient = telegramRequest(func(req *http.Request) (*http.Response, error) {
		if strings.HasSuffix(req.URL.Path, "/sendMessage") {
			sends++
		}

		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`{"ok":true,"result":{}}`)),
		}, nil
	})
	require.NoError(t, svc.deliverPicture(ctx, amqp.Delivery{Body: []byte("1")}))
	require.Equal(t, 1, sends)

	var pending int
	require.NoError(t, pool.QueryRowContext(ctx, "SELECT count(*) FROM telegram_picture_delivery").Scan(&pending))
	require.Zero(t, pending)
}

func TestLegacyPictureJobIsParked(t *testing.T) {
	t.Parallel()
	svc, pool := chatFixture(t)
	pictureFixture(t, pool)
	ctx := t.Context()
	_, err := pool.ExecContext(ctx, `INSERT INTO telegram_picture_delivery(chat_id,language,picture_identity)
 VALUES (5000000000,'en','example')`)
	require.NoError(t, err)
	require.ErrorIs(t, svc.deliverPicture(ctx, amqp.Delivery{Body: []byte("1")}), errLegacyPictureJob)

	var parked bool
	require.NoError(
		t,
		pool.QueryRowContext(ctx, "SELECT published AND lease_until IS NULL FROM telegram_picture_delivery WHERE id=1").
			Scan(&parked),
	)
	require.True(t, parked)
}

func TestMessageDeliveryRetry(t *testing.T) {
	t.Parallel()
	svc, pool := chatFixture(t)
	ctx := t.Context()
	_, err := pool.ExecContext(ctx, `
 CREATE TEMP TABLE personal_message (LIKE public.personal_message INCLUDING ALL);
 CREATE TEMP TABLE telegram_message_delivery (LIKE public.telegram_message_delivery INCLUDING ALL);
 ALTER TABLE users ADD COLUMN name text DEFAULT 'Driver';`)
	require.NoError(t, err)

	repo := messaging.NewRepository(svc.db, nil, nil)
	require.NoError(t, repo.Send(ctx, 8, 7, "hello", messaging.SendOptions{Admin: true}))

	var ids []int64
	require.NoError(t, svc.db.From(schema.TelegramMessageDelivery).Select(schema.TelegramMessageDeliveryIDCol).
		Order(schema.TelegramMessageDeliveryChatCol.Asc()).ScanValsContext(ctx, &ids))
	require.Len(t, ids, 2)

	attempts := map[string]int{}
	svc.botClient = telegramRequest(func(req *http.Request) (*http.Response, error) {
		if strings.HasSuffix(req.URL.Path, "/sendMessage") {
			require.NoError(t, req.ParseForm())
			chat := req.Form.Get("chat_id")
			attempts[chat]++

			require.Contains(t, req.Form.Get("text"), "Driver: \nhello")
			require.NotContains(t, req.Form.Get("text"), "folder=system")

			if chat == "5000000000" && attempts[chat] == 1 {
				return nil, io.ErrUnexpectedEOF
			}
		}

		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`{"ok":true,"result":{}}`)),
		}, nil
	})
	deliver := func(id int64) {
		t.Helper()
		require.NoError(t, svc.deliverMessage(ctx, amqp.Delivery{Body: []byte(strconv.FormatInt(id, 10))}))
	}
	deliver(ids[0])
	deliver(ids[1])
	deliver(ids[0])
	deliver(ids[1])
	require.Equal(t, map[string]int{"5000000000": 1, "5000000001": 1}, attempts)

	_, err = pool.ExecContext(ctx, "UPDATE telegram_message_delivery SET lease_until=now()")
	require.NoError(t, err)
	deliver(ids[0])
	require.Equal(t, map[string]int{"5000000000": 2, "5000000001": 1}, attempts)

	count, err := svc.db.From(schema.TelegramMessageDelivery).CountContext(ctx)
	require.NoError(t, err)
	require.Zero(t, count)
}

func TestSubscriptionBrandResolution(t *testing.T) {
	t.Parallel()
	svc, pool := chatFixture(t)
	ctx := t.Context()
	_, err := pool.ExecContext(ctx, `
 CREATE TEMP TABLE item(id bigint PRIMARY KEY,item_type_id int);
 CREATE TEMP TABLE item_language(item_id bigint,name text);
 CREATE TEMP TABLE telegram_brand (LIKE public.telegram_brand INCLUDING ALL);
 CREATE TEMP TABLE telegram_subscription_update (LIKE public.telegram_subscription_update INCLUDING ALL);
 INSERT INTO item VALUES(1,5),(2,5),(3,1);
 INSERT INTO item_language VALUES(1,'A_B'),(1,'A_B'),(2,'AxB'),(1,'Shared'),(2,'Shared'),(3,'Vehicle');`)
	require.NoError(t, err)

	var reply string

	svc.mockModeEnabled = false
	svc.botClient = telegramRequest(func(req *http.Request) (*http.Response, error) {
		if strings.HasSuffix(req.URL.Path, "/sendMessage") {
			require.NoError(t, req.ParseForm())
			reply = req.Form.Get("text")
		}

		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`{"ok":true,"result":{}}`)),
		}, nil
	})

	for i, cmd := range []string{"new", "inbox"} {
		for j, arg := range []string{"Shared", "%", "#3", "a_b", "#2"} {
			update := &tgbotapi.Update{
				UpdateID: 10*i + j + 1,
				Message: &tgbotapi.Message{
					Chat:     &tgbotapi.Chat{ID: 5000000000},
					Text:     "/" + cmd + " " + arg,
					Entities: []tgbotapi.MessageEntity{{Type: "bot_command", Length: len(cmd) + 1}},
				},
			}
			require.NoError(t, svc.handleUpdate(ctx, update))

			var ids []int64

			col := schema.TelegramBrandTableNewCol
			if cmd == "inbox" {
				col = schema.TelegramBrandTableInboxCol
			}

			require.NoError(
				t,
				svc.db.From(schema.TelegramBrandTable).
					Select(schema.TelegramBrandTableItemIDCol).
					Where(col.IsTrue()).
					Order(schema.TelegramBrandTableItemIDCol.Asc()).
					ScanValsContext(ctx, &ids),
			)

			switch j {
			case 3:
				require.Equal(t, []int64{1}, ids)

				original := reply
				require.Contains(t, original, "subscribed to")

				_, err = pool.ExecContext(ctx, "UPDATE item_language SET name='Renamed' WHERE name='A_B'")
				require.NoError(t, err)
				require.NoError(t, svc.handleUpdate(ctx, update))
				require.Equal(t, original, reply)

				_, err = pool.ExecContext(ctx, "UPDATE item_language SET name='A_B' WHERE name='Renamed'")
				require.NoError(t, err)
			case 4:
				require.Equal(t, []int64{1, 2}, ids)
			default:
				require.Empty(t, ids)
			}
		}
	}
}

func broadcastSuccess() *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":{}}`))}
}
