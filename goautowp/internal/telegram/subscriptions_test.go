package telegram

import (
	"database/sql"
	"testing"

	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	"github.com/stretchr/testify/require"
)

func TestSubscriptionReplay(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool, err := sql.Open("postgres", config.LoadConfig("../..").PostgresDSN)
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })

	db := goqu.New("postgres", pool)
	_, err = pool.ExecContext(
		ctx,
		`CREATE TEMP TABLE telegram_subscription_update (LIKE public.telegram_subscription_update INCLUDING ALL);
		 CREATE TEMP TABLE telegram_picture_group_recipient (LIKE public.telegram_picture_group_recipient INCLUDING ALL);
 CREATE TEMP TABLE telegram_brand (LIKE public.telegram_brand INCLUDING ALL, CHECK (item_id > 0))`,
	)
	require.NoError(t, err)

	service := &Service{db: db}
	_, err = service.toggleSubscription(ctx, 1, 0, 1, -1, schema.TelegramBrandTableNewColName)
	require.Error(t, err)

	toggle := func(id int, column string, expected bool) {
		t.Helper()

		enabled, err := service.toggleSubscription(ctx, id, 0, 1, 1, column)
		require.NoError(t, err)
		require.Equal(t, expected, enabled)
	}
	toggle(1, schema.TelegramBrandTableNewColName, true)
	toggle(1, schema.TelegramBrandTableNewColName, true)
	toggle(2, schema.TelegramBrandTableInboxColName, true)
	toggle(3, schema.TelegramBrandTableNewColName, false)
	toggle(1, schema.TelegramBrandTableNewColName, true)

	var row schema.TelegramBrandRow

	found, err := db.From(schema.TelegramBrandTable).
		Select(schema.TelegramBrandTableNewCol, schema.TelegramBrandTableInboxCol).
		ScanStructContext(ctx, &row)
	require.NoError(t, err)
	require.True(t, found)
	require.False(t, row.New)
	require.True(t, row.Inbox)

	_, err = pool.ExecContext(
		ctx,
		"UPDATE telegram_subscription_update SET created_at = now() - interval '8 days' WHERE update_id = 1",
	)
	require.NoError(t, err)
	require.NoError(t, PurgeSubscriptionUpdates(ctx, db))
	count, err := db.From(schema.TelegramSubscriptionUpdateTable).CountContext(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 2, count)
}
