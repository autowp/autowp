package telegram

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/hosts"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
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

		got, err := svc.confirmIdentity(ctx, chat, user, "sample")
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

	for _, tc := range []struct {
		arg     string
		enabled bool
	}{{"of", true}, {"", true}, {"OFF", false}, {"typo", false}, {"On", true}} {
		update := &tgbotapi.Update{Message: &tgbotapi.Message{
			Chat: &tgbotapi.Chat{ID: chatID}, Text: strings.TrimSpace("/messages " + tc.arg),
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
 INSERT INTO telegram_brand(chat_id,item_id,inbox,new) VALUES (5000000000,1,true,true),(5000000000,2,true,true);`)
	require.NoError(t, err)

	brands := svc.db.From(schema.TelegramBrandTable).Select(schema.TelegramBrandTableItemIDCol)
	ids, err := svc.newPictureChats(ctx, 1, brands)
	require.NoError(t, err)
	require.Equal(t, []int64{5000000000}, ids)
	ids, err = svc.inboxPictureChats(ctx, sql.NullInt64{}, []int64{1, 2})
	require.NoError(t, err)
	require.Equal(t, []int64{5000000000}, ids)
}
