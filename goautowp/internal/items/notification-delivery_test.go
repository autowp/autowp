package items_test

import (
	"context"
	"testing"

	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/messaging"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/testutil"
	"github.com/stretchr/testify/require"
)

func TestCatalogueDeliveryPages(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db, sqlDB, _ := testutil.NewPostgres(t, "../..")
	_, err := sqlDB.ExecContext(ctx, `
 CREATE TEMP TABLE users (id bigint,identity text,language text,deleted boolean DEFAULT false);
 CREATE TEMP TABLE user_item_subscribe (user_id bigint,item_id bigint,generation bigint GENERATED ALWAYS AS IDENTITY);
 CREATE TEMP TABLE item_notification (LIKE public.item_notification INCLUDING DEFAULTS INCLUDING IDENTITY);
 CREATE TEMP TABLE item_notification_recipient (LIKE public.item_notification_recipient INCLUDING DEFAULTS);
 CREATE TEMP TABLE telegram_chat (LIKE public.telegram_chat);
 CREATE TEMP TABLE telegram_message_delivery (LIKE public.telegram_message_delivery);
 CREATE TEMP TABLE personal_message (
   id bigint GENERATED ALWAYS AS IDENTITY,from_user_id bigint,to_user_id bigint UNIQUE,
   contents text,created_at timestamptz,readen boolean
 );
 INSERT INTO users (id,language) SELECT generate_series(1,102),'en';
 INSERT INTO user_item_subscribe (user_id,item_id) SELECT id,5 FROM users;
 `)
	require.NoError(t, err)

	repo := items.NewRepository(db, 0, nil, nil, nil)
	require.NoError(t, repo.QueueNotification(ctx, 1, items.Notification{Item: &items.Item{ID: 6}}))
	count, err := db.From(schema.ItemNotification).CountContext(ctx)
	require.NoError(t, err)
	require.Zero(t, count)
	require.NoError(t, repo.QueueNotification(ctx, 1, items.Notification{Item: &items.Item{ID: 5}}))

	var id int64

	found, err := db.From(schema.ItemNotification).Select(schema.ItemNotificationIDCol).ScanValContext(ctx, &id)
	require.NoError(t, err)
	require.True(t, found)

	var (
		batches []int
		renders int
	)

	delivery := items.NotificationDelivery{
		Repository: repo,
		Messages: messaging.NewRepository(db, func(_ context.Context, ids []int64) error {
			batches = append(batches, len(ids))

			return nil
		}, nil),
		Render: func(context.Context, items.NotificationRow, items.Notification, string) (string, error) {
			renders++

			return "changed", nil
		},
	}
	require.NoError(t, delivery.DeliverNotifications(ctx, id))
	require.NoError(t, delivery.DeliverNotifications(ctx, id))
	require.NoError(t, delivery.DeliverNotifications(ctx, id))
	require.Equal(t, 1, renders)
	require.Equal(t, []int{100, 1}, batches)

	count, err = db.From(schema.PersonalMessageTable).CountContext(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 101, count)
}
