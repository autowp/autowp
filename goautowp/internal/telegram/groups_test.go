package telegram

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/autowp/goautowp/internal/schema"
	"github.com/gin-gonic/gin"
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/require"
)

func telegramResponse(body string) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}
}

func TestGroupMigrationAndRemoval(t *testing.T) {
	t.Parallel()
	svc, pool := chatFixture(t)
	ctx := t.Context()
	pictureFixture(t, pool)
	_, err := pool.ExecContext(ctx, `
 CREATE TEMP TABLE telegram_subscription_update (LIKE public.telegram_subscription_update INCLUDING ALL);
 INSERT INTO telegram_chat(chat_id,user_id) VALUES(-1,7);
 INSERT INTO telegram_brand(chat_id,item_id,new,inbox) VALUES(-1,1,true,true),(-10000000001,1,false,false);
 INSERT INTO telegram_picture_delivery(chat_id,language,picture_identity,picture_id,event_status)
 VALUES(-1,'','old',7,'accepted');
 `)
	require.NoError(t, err)

	var destinations []string

	svc.botClient = telegramRequest(func(req *http.Request) (*http.Response, error) {
		if strings.HasSuffix(req.URL.Path, "/sendMessage") {
			require.NoError(t, req.ParseForm())
			chat := req.Form.Get("chat_id")

			destinations = append(destinations, chat)
			if chat == "-1" {
				return telegramResponse(
					`{"ok":false,"error_code":400,"parameters":{"migrate_to_chat_id":-10000000001}}`,
				), nil
			}
		}

		return telegramResponse(`{"ok":true,"result":{}}`), nil
	})
	job := amqp.Delivery{Body: []byte("1")}
	require.NoError(t, svc.deliverPicture(ctx, job))

	const supergroup int64 = -10000000001

	var chat int64
	require.NoError(
		t,
		pool.QueryRowContext(ctx, "SELECT chat_id FROM telegram_picture_delivery WHERE id=1").Scan(&chat),
	)
	require.Equal(t, supergroup, chat)

	for _, msg := range []*tgbotapi.Message{
		{Chat: &tgbotapi.Chat{ID: -1}, MigrateToChatID: supergroup},
		{Chat: &tgbotapi.Chat{ID: supergroup}, MigrateFromChatID: -1},
	} {
		require.NoError(t, svc.dispatchUpdate(ctx, &tgbotapi.Update{Message: msg}))
	}

	var enabled bool
	require.NoError(
		t,
		pool.QueryRowContext(ctx, "SELECT new AND inbox FROM telegram_brand WHERE chat_id=$1", supergroup).
			Scan(&enabled),
	)
	require.True(t, enabled)

	_, err = pool.ExecContext(ctx, "UPDATE telegram_picture_delivery SET lease_until=now()")
	require.NoError(t, err)
	require.NoError(t, svc.deliverPicture(ctx, job))
	require.Equal(t, []string{"-1", "-10000000001"}, destinations)

	removed := &tgbotapi.Update{UpdateID: 123, MyChatMember: &tgbotapi.ChatMemberUpdated{
		Chat: tgbotapi.Chat{ID: supergroup, Type: "supergroup"}, NewChatMember: tgbotapi.ChatMember{Status: "kicked"},
	}}
	require.NoError(t, svc.dispatchUpdate(ctx, removed))

	var count int
	require.NoError(t, pool.QueryRowContext(ctx, "SELECT count(*) FROM telegram_brand WHERE chat_id<0").Scan(&count))
	require.Zero(t, count)

	_, err = pool.ExecContext(ctx, "INSERT INTO telegram_brand(chat_id,item_id,new) VALUES($1,1,true)", supergroup)
	require.NoError(t, err)
	require.NoError(t, svc.dispatchUpdate(ctx, removed))
	require.NoError(t, pool.QueryRowContext(ctx, "SELECT count(*) FROM telegram_brand WHERE chat_id<0").Scan(&count))
	require.Equal(t, 1, count)
}

func TestCommandReplyStatus(t *testing.T) {
	t.Parallel()
	svc, pool := chatFixture(t)
	pictureFixture(t, pool)

	svc.mockModeEnabled = false
	svc.config.WebhookToken = "hook"
	response := ""
	svc.botClient = telegramRequest(func(req *http.Request) (*http.Response, error) {
		if strings.HasSuffix(req.URL.Path, "/getMe") {
			return telegramResponse(`{"ok":true,"result":{}}`), nil
		}

		return telegramResponse(response), nil
	})
	router := gin.New()
	svc.SetupRouter(router)

	for _, tc := range []struct {
		code        int
		description string
		status      int
	}{
		{400, "Bad Request: chat not found", 200},
		{429, "Too Many Requests", 500},
		{502, "Bad Gateway", 500},
		{403, "Forbidden: bot was kicked from the supergroup chat", 200},
	} {
		response = fmt.Sprintf(`{"ok":false,"error_code":%d,"description":"%s"}`, tc.code, tc.description)
		_, err := pool.ExecContext(
			t.Context(),
			"INSERT INTO telegram_brand(chat_id,item_id,new) VALUES(-5,1,true) ON CONFLICT DO NOTHING",
		)
		require.NoError(t, err)
		req := httptest.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"/telegram/webhook/token/hook",
			strings.NewReader(
				`{"message":{"chat":{"id":-5,"type":"supergroup"},"text":"/start",
 "entities":[{"type":"bot_command","offset":0,"length":6}]}}`,
			),
		)
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		require.Equal(t, tc.status, res.Code)

		var count int
		require.NoError(
			t,
			pool.QueryRowContext(t.Context(), "SELECT count(*) FROM telegram_brand WHERE chat_id=-5").Scan(&count),
		)
		require.Equal(t, tc.code != 403, count > 0)
	}
}

func TestWebhookRequestCancellation(t *testing.T) {
	t.Parallel()

	for _, method := range []func(*Service, context.Context) error{(*Service).RegisterWebhook, (*Service).WebhookInfo} {
		svc := &Service{}
		svc.config.WebHook = "https://example.test/telegram"
		ctx, cancel := context.WithCancel(t.Context())
		svc.botClient = telegramRequest(func(req *http.Request) (*http.Response, error) {
			if strings.HasSuffix(req.URL.Path, "/getMe") {
				return telegramResponse(`{"ok":true,"result":{}}`), nil
			}

			cancel()
			require.ErrorIs(t, req.Context().Err(), context.Canceled)

			return nil, context.Canceled
		})
		_, err := svc.getBotAPI(t.Context())
		require.NoError(t, err)
		require.ErrorIs(t, method(svc, ctx), context.Canceled)
		cancel()
	}
}

func TestMigrationWebhookPreservesDestinationAccount(t *testing.T) {
	t.Parallel()
	svc, pool := chatFixture(t)
	pictureFixture(t, pool)
	ctx := t.Context()
	_, err := pool.ExecContext(ctx, `
 INSERT INTO telegram_chat(chat_id,user_id) VALUES(-11,7),(-12,8);
 INSERT INTO telegram_brand(chat_id,item_id,inbox,new) VALUES(-11,1,true,true);
 INSERT INTO telegram_picture_delivery(chat_id,language,picture_identity,picture_id,event_status,lease_until)
 VALUES(-11,'','example',7,'accepted',now()+interval '10 minutes');`)
	require.NoError(t, err)

	svc.config.WebhookToken = "hook"
	svc.botClient = telegramRequest(func(*http.Request) (*http.Response, error) {
		return telegramResponse(`{"ok":true,"result":{}}`), nil
	})
	router := gin.New()
	svc.SetupRouter(router)

	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/telegram/webhook/token/hook", strings.NewReader(
		`{"message":{"chat":{"id":-12,"type":"supergroup"},"migrate_from_chat_id":-11}}`))
	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)
	require.Equal(t, http.StatusOK, res.Code)

	var correct bool
	require.NoError(t, pool.QueryRowContext(ctx, `
 SELECT b.new AND NOT b.inbox AND c.user_id=8 AND d.lease_until>now()+interval '9 minutes'
 FROM telegram_brand b JOIN telegram_chat c USING(chat_id) JOIN telegram_picture_delivery d USING(chat_id)
 WHERE b.chat_id=-12`).Scan(&correct))
	require.True(t, correct)
}

func TestDelayedGroupEvents(t *testing.T) {
	t.Parallel()
	svc, pool := chatFixture(t)
	pictureFixture(t, pool)
	ctx := t.Context()
	_, err := pool.ExecContext(ctx, `
 CREATE TEMP TABLE telegram_subscription_update (LIKE public.telegram_subscription_update INCLUDING ALL);
 INSERT INTO telegram_brand(chat_id,item_id,new) VALUES(-1,1,true);`)
	require.NoError(t, err)
	require.NoError(t, svc.migrateGroup(ctx, -1, -2))

	svc.mockModeEnabled = false
	svc.botClient = telegramRequest(func(req *http.Request) (*http.Response, error) {
		if strings.HasSuffix(req.URL.Path, "/sendMessage") {
			require.NoError(t, req.ParseForm())
			require.Equal(t, "-2", req.Form.Get("chat_id"))
		}

		return telegramResponse(`{"ok":true,"result":{}}`), nil
	})
	cmd := &tgbotapi.Update{UpdateID: 10, Message: &tgbotapi.Message{
		Date:     100,
		Chat:     &tgbotapi.Chat{ID: -1, Type: "group"},
		Text:     "/new #1",
		Entities: []tgbotapi.MessageEntity{{Type: "bot_command", Length: 4}},
	}}
	require.NoError(t, svc.dispatchUpdate(ctx, cmd))
	require.NoError(t, svc.dispatchUpdate(ctx, cmd))

	var enabled bool
	require.NoError(t, pool.QueryRowContext(ctx, "SELECT new FROM telegram_brand WHERE chat_id=-2").Scan(&enabled))
	require.False(t, enabled)

	var count int
	require.NoError(t, pool.QueryRowContext(ctx, "SELECT count(*) FROM telegram_brand WHERE chat_id=-1").Scan(&count))
	require.Zero(t, count)

	membership := func(status string, date, id int) {
		t.Helper()
		require.NoError(
			t,
			svc.dispatchUpdate(ctx, &tgbotapi.Update{UpdateID: id, MyChatMember: &tgbotapi.ChatMemberUpdated{
				Date:          date,
				Chat:          tgbotapi.Chat{ID: -2, Type: "supergroup"},
				NewChatMember: tgbotapi.ChatMember{Status: status},
			}}),
		)
	}
	cmd.UpdateID = 18
	cmd.Message.Date = 108
	require.NoError(t, svc.dispatchUpdate(ctx, cmd))
	membership("kicked", 107, 17)
	require.NoError(t, pool.QueryRowContext(ctx, "SELECT new FROM telegram_brand WHERE chat_id=-2").Scan(&enabled))
	require.True(t, enabled)
	membership("member", 110, 21)
	membership("kicked", 110, 20)
	require.NoError(t, pool.QueryRowContext(ctx, "SELECT count(*) FROM telegram_brand WHERE chat_id=-2").Scan(&count))
	require.Equal(t, 1, count)
	membership("left", 111, 22)
	require.NoError(t, pool.QueryRowContext(ctx, "SELECT count(*) FROM telegram_brand WHERE chat_id=-2").Scan(&count))
	require.Zero(t, count)
}

func TestMigratedPictureEvents(t *testing.T) {
	t.Parallel()
	svc, pool := chatFixture(t)
	ctx := t.Context()
	pictureFixture(t, pool)
	_, err := pool.ExecContext(ctx, `
 INSERT INTO telegram_picture_delivery(chat_id,language,picture_identity,picture_id,event_status,event_id)
 VALUES(-1,'en','test',7,'accepted','00000000-0000-0000-0000-000000000001'),
 (-2,'en','test',7,'accepted','00000000-0000-0000-0000-000000000001'),
 (-1,'en','test',7,'accepted','00000000-0000-0000-0000-000000000002'),
 (-1,'en','test',7,'accepted','00000000-0000-0000-0000-000000000003');
 INSERT INTO telegram_picture_group_recipient SELECT event_id,chat_id FROM telegram_picture_delivery;
 INSERT INTO telegram_picture_group_recipient VALUES('00000000-0000-0000-0000-000000000002',-2);`)
	require.NoError(t, err)
	require.NoError(t, svc.deliverChat(
		ctx,
		amqp.Delivery{Body: []byte("4")},
		svc.pictureOutbox(),
		[]any{
			schema.TelegramPictureDeliveryChatCol,
			schema.TelegramPictureDeliveryLeaseCol,
			schema.TelegramPictureDeliveryPictureCol,
		},
		func(ctx context.Context, _ deliveryJob) error {
			require.NoError(t, svc.migrateGroup(ctx, -1, -2))

			return errTelegramRejected
		},
	))

	var ids []int64
	require.NoError(t, svc.db.From(schema.TelegramPictureDelivery).Select(schema.TelegramPictureDeliveryIDCol).
		Where(schema.TelegramPictureDeliveryChatCol.Eq(-2)).
		Order(schema.TelegramPictureDeliveryIDCol.Asc()).ScanValsContext(ctx, &ids))
	require.Equal(t, []int64{2, 4}, ids)
}
