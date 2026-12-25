package comments

import (
	"database/sql"
	"testing"

	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/hosts"
	"github.com/autowp/goautowp/internal/i18nbundle"
	"github.com/autowp/goautowp/internal/jobqueue"
	"github.com/autowp/goautowp/internal/messaging"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/util"
	"github.com/doug-martin/goqu/v9"
	"github.com/google/uuid"
	"github.com/lib/pq"
	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/require"
)

func TestNotificationDelivery(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	cfg := config.LoadConfig("../..")
	pool, err := sql.Open("postgres", cfg.PostgresDSN)
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })

	_, err = pool.ExecContext(ctx, `
 CREATE TEMP TABLE forums_topics(id bigint,status text);
 INSERT INTO forums_topics VALUES (55,'normal');
 CREATE TEMP TABLE users(id int,identity text,language text default 'en',deleted boolean default false);
 CREATE TEMP TABLE comment_topic_view(LIKE public.comment_topic_view INCLUDING ALL);
 CREATE TEMP TABLE comment_message(id int,datetime timestamptz default now(),author_id int,
 item_id int default 55,type_id int default 5,
 deleted boolean default false);
 CREATE TEMP TABLE comment_notification(LIKE public.comment_notification INCLUDING ALL);
 CREATE TEMP TABLE comment_notification_recipient(LIKE public.comment_notification_recipient INCLUDING ALL);
 CREATE TEMP TABLE comment_topic_subscribe(LIKE public.comment_topic_subscribe INCLUDING ALL);
 CREATE TEMP TABLE user_user_preferences(user_id int,to_user_id int,blacklist boolean,
 disable_comments_notifications boolean);
 CREATE TEMP TABLE personal_message(LIKE public.personal_message INCLUDING ALL);
 CREATE TEMP TABLE telegram_chat(LIKE public.telegram_chat INCLUDING ALL);
 CREATE TEMP TABLE telegram_message_delivery(LIKE public.telegram_message_delivery INCLUDING ALL);
 INSERT INTO users(id) SELECT generate_series(1,9);

 INSERT INTO comment_topic_subscribe(type_id,item_id,user_id) SELECT 5,55,generate_series(1,9);
 INSERT INTO comment_message(id,author_id) VALUES(99,2),(100,1),(101,1),(102,3);
 INSERT INTO user_user_preferences VALUES(3,1,true,false),(4,1,false,true);
 ALTER TABLE personal_message ADD CONSTRAINT fail_one CHECK(to_user_id<>5);`)
	require.NoError(t, err)

	db := goqu.New("postgres", pool)
	bundle, err := i18nbundle.New()
	require.NoError(t, err)

	repo := NewRepository(db, nil, messaging.NewRepository(db, nil, bundle), hosts.NewManager(cfg.Languages), nil)
	queue := func(id, parent int64) {
		require.NoError(t, repo.withCommentTx(ctx, func(tx *goqu.TxDatabase) error {
			return queueNotifications(
				ctx,
				tx,
				id,
				AddOptions{TypeID: schema.CommentMessageTypeIDForums, ItemID: 55, UserID: 1, ParentID: parent},
			)
		}))
	}
	queue(100, 99)
	queue(101, 102)
	require.NoError(t, repo.View(ctx, 7, schema.CommentMessageTypeIDForums, 55, 101))
	require.NoError(t, repo.UnSubscribe(ctx, 8, schema.CommentMessageTypeIDForums, 55))
	require.NoError(t, repo.Subscribe(ctx, 8, schema.CommentMessageTypeIDForums, 55))
	// The first successful insert mutes a later recipient after the list was read.
	_, err = pool.ExecContext(ctx, `
 CREATE FUNCTION pg_temp.mute_later() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN
 INSERT INTO user_user_preferences VALUES(9,1,false,true);
 RETURN NEW;
 END; $$;
 CREATE TRIGGER mute_later AFTER INSERT ON personal_message FOR EACH ROW EXECUTE FUNCTION pg_temp.mute_later();`)
	require.NoError(t, err)
	_, err = pool.ExecContext(ctx, "UPDATE comment_notification SET attempts=5 WHERE comment_id=100")
	require.NoError(t, err)
	deliverFirstJob(t, repo, cfg.RabbitMQ)

	table := schema.CommentNotification
	retry, err := db.From(table).Where(
		schema.CommentNotificationIDCol.Eq(100),
		table.Col(schema.CommentNotificationPublishedColName).IsFalse(),
		table.Col(schema.CommentNotificationAttemptsColName).Eq(0),
		table.Col(schema.CommentNotificationLeaseColName).Gt(schema.Now()),
	).CountContext(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, retry)

	var recipients []int64

	read := func() []int64 {
		recipients = nil
		require.NoError(t, db.From(schema.PersonalMessageTable).Select(schema.PersonalMessageTableToUserIDCol).
			Order(schema.PersonalMessageTableToUserIDCol.Asc()).ScanValsContext(ctx, &recipients))

		return recipients
	}
	require.Equal(t, []int64{2, 6}, read())

	var failed []int64
	require.NoError(t, db.From(schema.CommentNotificationRecipient).Select(schema.CommentRecipientUserCol).
		Where(schema.CommentRecipientAttemptsCol.Eq(1)).ScanValsContext(ctx, &failed))
	require.Equal(t, []int64{5}, failed)

	var text string

	found, err := db.From(schema.PersonalMessageTable).Select(schema.PersonalMessageTableContentsCol).
		Where(schema.PersonalMessageTableToUserIDCol.Eq(2)).ScanValContext(ctx, &text)
	require.NoError(t, err)
	require.True(t, found)
	require.Contains(t, text, "/forums/message/100#msg100")
	require.Contains(t, text, "replies to you")

	_, err = pool.ExecContext(ctx, "ALTER TABLE personal_message DROP CONSTRAINT fail_one")
	require.NoError(t, err)
	require.NoError(t, repo.DeliverNotifications(ctx, 100))
	require.NoError(t, repo.DeliverNotifications(ctx, 100))
	require.NoError(t, repo.DeliverNotifications(ctx, 101))
	require.Equal(t, []int64{2, 5, 6}, read())

	// An exhausted recipient cannot prevent another recipient from retrying.
	_, err = pool.ExecContext(ctx, `
 INSERT INTO comment_message(id,author_id) VALUES(103,1);
 UPDATE comment_topic_subscribe SET sent=(user_id NOT IN (2,5));
 ALTER TABLE personal_message ADD CONSTRAINT fail_again CHECK(to_user_id<>5) NOT VALID;`)
	require.NoError(t, err)
	queue(103, 0)

	_, err = pool.ExecContext(ctx, `
 UPDATE comment_notification_recipient SET attempts=6 WHERE comment_id=103 AND user_id=2`)
	require.NoError(t, err)
	require.ErrorIs(t, repo.DeliverNotifications(ctx, 103), errRecipientsPending)
	_, err = pool.ExecContext(ctx, "ALTER TABLE personal_message DROP CONSTRAINT fail_again")
	require.NoError(t, err)
	require.ErrorIs(t, repo.DeliverNotifications(ctx, 103), errRecipientsExhausted)
	require.Equal(t, []int64{2, 5, 5, 6}, read())

	_, err = pool.ExecContext(ctx, `
 INSERT INTO comment_message(id,author_id) VALUES(104,1),(105,1);
 INSERT INTO users(id) SELECT generate_series(10,110);
 INSERT INTO comment_topic_subscribe(type_id,item_id,user_id) SELECT 5,55,generate_series(10,110);`)
	require.NoError(t, err)
	queue(104, 99)

	_, err = pool.ExecContext(ctx, "UPDATE forums_topics SET status='deleted'")
	require.NoError(t, err)
	require.NoError(t, repo.DeliverNotifications(ctx, 104))
	require.Len(t, read(), 4)

	_, err = pool.ExecContext(ctx, "UPDATE forums_topics SET status='closed'")
	require.NoError(t, err)
	queue(105, 99)
	require.NoError(t, repo.DeliverNotifications(ctx, 105))
	require.Len(t, read(), 106)

	// Deletion after the first delivery must suppress the remaining recipients.
	_, err = pool.ExecContext(ctx, `
 INSERT INTO comment_message(id,author_id) VALUES(106,1);
 UPDATE comment_topic_subscribe SET sent=false;
 CREATE FUNCTION pg_temp.delete_during_delivery() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN
 UPDATE comment_message SET deleted=true WHERE id=106;
 RETURN NEW;
 END; $$;
 CREATE TRIGGER delete_during_delivery AFTER INSERT ON personal_message
 FOR EACH ROW EXECUTE FUNCTION pg_temp.delete_during_delivery();`)
	require.NoError(t, err)
	queue(106, 0)
	require.NoError(t, repo.DeliverNotifications(ctx, 106))
	require.Len(t, read(), 107)

	_, err = pool.ExecContext(ctx, `ALTER TABLE comment_message ADD COLUMN deletion_notified boolean DEFAULT false,
 ADD COLUMN delete_reason text, ADD COLUMN delete_date timestamptz;
 UPDATE comment_message SET deleted=true,delete_reason='duplicate',delete_date='2026-01-01 00:00:00+00' WHERE id=99;`)
	require.NoError(t, err)

	for range 2 {
		require.NoError(
			t,
			repo.handleDeletion(
				ctx,
				amqp.Delivery{Body: []byte(`{"comment_id":99,"deleted_at":"2026-01-01T00:00:00Z"}`)},
			),
		)
	}

	require.Len(t, read(), 108)
}

func TestConcurrentCommentNotifications(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, db := createRepository(t)
	subscriber := createRandomUser(ctx, t, db)
	opts := AddOptions{
		TypeID: schema.CommentMessageTypeIDPictures, ItemID: createTestPicture(t, db),
		UserID: createRandomUser(ctx, t, db), Notify: true, Message: "Post", RemoteAddr: "127.0.0.1",
	}
	require.NoError(t, repo.Subscribe(ctx, subscriber, opts.TypeID, opts.ItemID))
	first, err := repo.Add(ctx, opts)
	require.NoError(t, err)
	second, err := repo.Add(ctx, opts)
	require.NoError(t, err)

	start := make(chan struct{})
	done := make(chan error, 3)

	for _, id := range []int64{first, second, first} {
		go func() {
			<-start

			done <- repo.DeliverNotifications(ctx, id)
		}()
	}

	close(start)

	for range 3 {
		require.NoError(t, <-done)
	}

	count, err := db.From(schema.PersonalMessageTable).
		Where(schema.PersonalMessageTableToUserIDCol.Eq(subscriber)).CountContext(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
}

func deliverFirstJob(t *testing.T, repo *Repository, broker string) {
	t.Helper()

	ctx := t.Context()
	conn, err := amqp.Dial(broker)
	require.NoError(t, err)

	defer util.Close(conn)

	outbox := repo.notificationOutbox()
	outbox.Queue = uuid.NewString()
	ch, err := jobqueue.Open(conn, outbox.Queue)
	require.NoError(t, err)

	defer util.Close(ch)
	defer func() {
		_, deleteErr := ch.QueueDelete(outbox.Queue, false, false, false)
		require.NoError(t, deleteErr)
	}()

	publisher, err := jobqueue.NewPublisher(conn, outbox.Queue)
	require.NoError(t, err)

	defer util.Close(publisher)

	sent, err := outbox.PublishNext(ctx, publisher.Publish)
	require.NoError(t, err)
	require.True(t, sent)

	msg, ok, err := ch.Get(outbox.Queue, false)
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, repo.handleNotification(ctx, msg))
	require.NoError(t, msg.Ack(false))
}

func TestCommentViewBoundary(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	cfg := config.LoadConfig("../..")
	pool, err := sql.Open("postgres", cfg.PostgresDSN)
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })

	_, err = pool.ExecContext(ctx, `
 CREATE TEMP TABLE comment_topic_view(LIKE public.comment_topic_view INCLUDING ALL);
 CREATE TEMP TABLE comment_topic_subscribe(LIKE public.comment_topic_subscribe INCLUDING ALL);
 INSERT INTO comment_topic_subscribe(type_id,item_id,user_id,sent,sent_message_id) VALUES(5,55,7,true,2);
 CREATE TEMP TABLE comment_message(id int,datetime timestamptz,type_id int,item_id int);
 INSERT INTO comment_message VALUES(1,'2026-01-01',5,55),(2,'2026-01-02',5,55),
 (3,'2026-01-03',5,55),(4,'2026-01-04',5,56);`)
	require.NoError(t, err)

	db := goqu.New("postgres", pool)
	repo := NewRepository(db, nil, nil, nil, nil)
	view := func(id int64) error { return repo.View(ctx, 7, schema.CommentMessageTypeIDForums, 55, id) }
	require.ErrorIs(t, view(4), ErrMessageNotFound)
	require.ErrorIs(t, view(999), ErrMessageNotFound)
	require.NoError(t, view(1))

	var sent bool
	require.NoError(t, pool.QueryRowContext(ctx, "SELECT sent FROM comment_topic_subscribe").Scan(&sent))
	require.True(t, sent)
	require.NoError(t, view(2))
	require.NoError(t, view(1))
	require.NoError(t, view(2))
	require.NoError(t, pool.QueryRowContext(ctx, "SELECT sent FROM comment_topic_subscribe").Scan(&sent))
	require.False(t, sent)

	var messages []*schema.CommentMessageRow
	require.NoError(t, db.From(schema.CommentMessageTable).Select(schema.CommentMessageTableIDCol,
		schema.CommentMessageTableDatetimeCol, schema.CommentMessageTableTypeIDCol,
		schema.CommentMessageTableItemIDCol).ScanStructsContext(ctx, &messages))
	unread, err := repo.NewMessages(ctx, 7, messages)
	require.NoError(t, err)
	require.Equal(t, map[int64]bool{1: false, 2: false, 3: true, 4: true}, unread)
}

func TestDeletionNoticeFailure(t *testing.T) {
	t.Parallel()
	repo, _ := maintenanceThread(t)
	ctx := t.Context()
	_, err := repo.db.ExecContext(ctx, "ALTER TABLE comment_message DROP COLUMN deletion_notified")
	require.NoError(t, err)

	msg := amqp.Delivery{Body: []byte(`{"comment_id":1,"deleted_at":"2026-01-01T00:00:00Z"}`)}
	require.ErrorIs(t, repo.handleDeletion(ctx, msg), jobqueue.ErrRetryDelivery)
	msg.Redelivered = true
	err = repo.handleDeletion(ctx, msg)
	require.Error(t, err)
	require.NotErrorIs(t, err, jobqueue.ErrRetryDelivery)
	require.True(t, databaseUnavailable(&pq.Error{Code: "57P03"}))
	require.False(t, databaseUnavailable(&pq.Error{Code: "23502"}))
}
