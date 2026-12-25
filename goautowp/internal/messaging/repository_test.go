package messaging

import (
	"context"
	"database/sql"
	"math/rand"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/i18nbundle"
	"github.com/autowp/goautowp/internal/jobqueue"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/util"
	"github.com/doug-martin/goqu/v9"
	_ "github.com/doug-martin/goqu/v9/dialect/postgres" // Register PostgreSQL placeholders for prepared queries.
	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/errgroup"
)

func createRepository(t *testing.T) *Repository {
	t.Helper()

	cfg := config.LoadConfig("../..")

	db, err := sql.Open("postgres", cfg.PostgresDSN)
	require.NoError(t, err)
	db.SetMaxOpenConns(2)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	goquDB := goqu.New("postgres", db)

	i18n, err := i18nbundle.New()
	require.NoError(t, err)

	repo := NewRepository(goquDB, func(_ context.Context, _ []int64) error {
		return nil
	}, i18n)

	return repo
}

func TestGetUserNewMessagesCount(t *testing.T) {
	t.Parallel()

	s := createRepository(t)
	_, err := s.GetUserNewMessagesCount(t.Context(), 1)
	require.NoError(t, err)
}

func TestGetDialogCount(t *testing.T) {
	t.Parallel()

	s := createRepository(t)
	_, err := s.GetDialogCount(t.Context(), 1, 2)
	require.NoError(t, err)
}

func TestDeleteMessage(t *testing.T) {
	t.Parallel()

	s := createRepository(t)
	err := s.DeleteMessage(t.Context(), 1, 1)
	require.NoError(t, err)
}

func TestClearSent(t *testing.T) {
	t.Parallel()

	s := createRepository(t)
	err := s.ClearSent(t.Context(), 1)
	require.NoError(t, err)
}

func TestClearSystem(t *testing.T) {
	t.Parallel()

	s := createRepository(t)
	err := s.ClearSystem(t.Context(), 1)
	require.NoError(t, err)
}

func TestGetInbox(t *testing.T) {
	t.Parallel()

	s := createRepository(t)
	_, _, err := s.GetInbox(t.Context(), 1, 1, false)
	require.NoError(t, err)
}

func TestGetSentbox(t *testing.T) {
	t.Parallel()

	s := createRepository(t)
	_, _, err := s.GetSentbox(t.Context(), 1, 1)
	require.NoError(t, err)
}

func TestGetSystembox(t *testing.T) {
	t.Parallel()

	s := createRepository(t)
	_, _, err := s.GetSystembox(t.Context(), 1, 1)
	require.NoError(t, err)
}

func TestGetDialogbox(t *testing.T) {
	t.Parallel()

	s := createRepository(t)
	_, _, err := s.GetDialogbox(t.Context(), 1, 2, 1)
	require.NoError(t, err)
}

func createRandomUser(t *testing.T, repository *Repository) int64 {
	t.Helper()

	var id int64

	emailAddr := "test" + strconv.Itoa(rand.Int()) + "@example.com" //nolint:gosec // Generate a fixture address.
	name := "ivan"
	success, err := repository.db.Insert(schema.UserTable).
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
		Executor().ScanValContext(t.Context(), &id)
	require.NoError(t, err)
	require.True(t, success)

	return id
}

func TestDialogCount(t *testing.T) { //nolint:paralleltest // Shares database state with other messaging tests.
	repo := createRepository(t)
	ctx := t.Context()

	user1 := createRandomUser(t, repo)
	user2 := createRandomUser(t, repo)

	countBefore, err := repo.GetDialogCount(ctx, user1, user2)
	require.NoError(t, err)

	err = repo.CreateMessage(ctx, user1, user2, "Test message")
	require.NoError(t, err)

	countAfter, err := repo.GetDialogCount(ctx, user1, user2)
	require.NoError(t, err)

	require.Greater(t, countAfter, countBefore)

	messages, _, err := repo.GetSentbox(ctx, user1, 1)
	require.NoError(t, err)
	require.Equal(t, countAfter, messages[0].DialogCount)
}

func TestIsBlacklisted(t *testing.T) { //nolint:paralleltest // Shares database state with other messaging tests.
	repo := createRepository(t)
	ctx := t.Context()

	user1 := createRandomUser(t, repo)
	user2 := createRandomUser(t, repo)

	blacklisted, err := repo.IsBlacklisted(ctx, user1, user2)
	require.NoError(t, err)
	require.False(t, blacklisted)

	_, err = repo.db.Insert(schema.UserUserPreferencesTable).Rows(goqu.Record{
		schema.UserUserPreferencesTableUserIDColName:    user1,
		schema.UserUserPreferencesTableToUserIDColName:  user2,
		schema.UserUserPreferencesTableBlacklistColName: true,
	}).Executor().ExecContext(ctx)
	require.NoError(t, err)

	blacklisted, err = repo.IsBlacklisted(ctx, user1, user2)
	require.NoError(t, err)
	require.True(t, blacklisted)

	// the relation is directional
	blacklisted, err = repo.IsBlacklisted(ctx, user2, user1)
	require.NoError(t, err)
	require.False(t, blacklisted)

	// a zero participant is never blacklisted (system messages)
	blacklisted, err = repo.IsBlacklisted(ctx, user1, 0)
	require.NoError(t, err)
	require.False(t, blacklisted)
}

func TestCreatedMessageSurvivesNotificationFailure(t *testing.T) {
	t.Parallel()
	repo := createRepository(t)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	from, to := createRandomUser(t, repo), createRandomUser(t, repo)

	var redis int

	repo.listChangedCallback = func(notify context.Context, ids []int64) error {
		redis++

		cancel()
		require.NoError(t, notify.Err())
		require.ElementsMatch(t, []int64{from, to}, ids)

		return context.DeadlineExceeded
	}
	text := strings.Repeat("Я🚗", MaxText/2)
	require.ErrorIs(t, repo.CreateMessage(ctx, from, to, text+"Ж"), errTooLongMessage)
	require.NoError(t, repo.CreateMessage(ctx, from, to, "  "+text+"  "))
	require.ErrorIs(t, repo.CreateMessage(ctx, from, to, text), context.Canceled)
	require.Equal(t, 1, redis)
	count, err := repo.GetDialogCount(t.Context(), from, to)
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
}

func TestRetryMessageSubmission(t *testing.T) {
	t.Parallel()
	repo := createRepository(t)
	from, to := createRandomUser(t, repo), createRandomUser(t, repo)
	opts := SendOptions{RequestID: uuid.NewString()}

	var notifications atomic.Int32

	repo.listChangedCallback = func(context.Context, []int64) error {
		notifications.Add(1)

		return nil
	}

	var group errgroup.Group
	for range 4 {
		group.Go(func() error { return repo.Send(t.Context(), from, to, "draft", opts) })
	}

	require.NoError(t, group.Wait())
	require.NoError(t, repo.Send(t.Context(), from, to, " draft ", opts))
	require.ErrorIs(t, repo.Send(t.Context(), from, to, "changed", opts), ErrSubmissionConflict)
	require.ErrorIs(t, repo.Send(t.Context(), from, from, "draft", opts), ErrSubmissionConflict)
	count, err := repo.GetDialogCount(t.Context(), from, to)
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
	require.EqualValues(t, 1, notifications.Load())
	require.NoError(t, repo.Send(t.Context(), from, to, "draft", SendOptions{RequestID: uuid.NewString()}))
	require.EqualValues(t, 2, notifications.Load())
}

func TestAchievementDelivery(t *testing.T) {
	t.Parallel()
	repo, pool := newDialogBatchRepository(t)
	ctx := t.Context()
	_, err := pool.ExecContext(ctx, `
 CREATE TEMP TABLE achievement_notification(
 message_id integer PRIMARY KEY, published boolean NOT NULL DEFAULT false, lease_until timestamptz);
 INSERT INTO personal_message(id,to_user_id,contents,deleted_by_to) VALUES (500,7,'award',false);
 INSERT INTO achievement_notification(message_id) VALUES(500);`)
	require.NoError(t, err)
	sent, err := repo.achievementOutbox().
		PublishNext(ctx, func(context.Context, []byte) error { return context.DeadlineExceeded })
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.False(t, sent)

	conn, err := amqp.Dial(config.LoadConfig("../..").RabbitMQ)
	require.NoError(t, err)

	defer util.Close(conn)

	queue := uuid.NewString()
	ch, err := jobqueue.Open(conn, queue)
	require.NoError(t, err)

	defer util.Close(ch)
	defer func() {
		_, deleteErr := ch.QueueDelete(queue, false, false, false)
		require.NoError(t, deleteErr)
	}()

	publisher, err := jobqueue.NewPublisher(conn, queue)
	require.NoError(t, err)

	defer util.Close(publisher)

	sent, err = repo.achievementOutbox().PublishNext(ctx, publisher.Publish)
	require.NoError(t, err)
	require.True(t, sent)

	// A second delivery of the same job must see the completed first delivery.
	require.NoError(t, publisher.Publish(ctx, []byte("500")))

	consumerCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	calls, handled := 0, 0
	handler := repo.achievementHandler(func(_ context.Context, id, recipient int64, text string) error {
		calls++
		if calls == 1 {
			return context.DeadlineExceeded
		}

		require.EqualValues(t, 500, id)
		require.EqualValues(t, 7, recipient)
		require.Equal(t, "award", text)

		return nil
	})
	err = jobqueue.Consume(consumerCtx, conn, queue, 0, func(ctx context.Context, d amqp.Delivery) error {
		if err := handler(ctx, d); err != nil {
			return err
		}

		handled++
		if handled == 2 {
			cancel()
		}

		return nil
	})
	require.NoError(t, err)
	require.Equal(t, 2, handled)
	require.Equal(t, 2, calls)

	_, err = ch.QueueDelete(queue+".failed", true, true, false)
	require.NoError(t, err)
}

func TestAchievementRateLimit(t *testing.T) {
	t.Parallel()
	repo, pool := newDialogBatchRepository(t)
	ctx := t.Context()
	_, err := pool.ExecContext(ctx, `
        CREATE TEMP TABLE achievement_notification (LIKE public.achievement_notification INCLUDING ALL);
        INSERT INTO personal_message(id,to_user_id,contents,deleted_by_to) VALUES (500,7,'award',false);
        INSERT INTO achievement_notification(message_id,published) VALUES(500,true);`)
	require.NoError(t, err)

	until := time.Now().UTC().Add(time.Hour).Truncate(time.Microsecond)
	calls := 0
	handler := repo.achievementHandler(func(context.Context, int64, int64, string) error {
		calls++

		return &jobqueue.RetryAfterError{Until: until}
	})
	msg := amqp.Delivery{Body: []byte("500")}
	require.NoError(t, handler(ctx, msg))
	require.NoError(t, handler(ctx, msg))
	require.Equal(t, 1, calls)

	var due time.Time
	require.NoError(
		t,
		pool.QueryRowContext(ctx, "SELECT lease_until FROM achievement_notification WHERE NOT published").Scan(&due),
	)
	require.True(t, until.Equal(due))

	sent, err := repo.achievementOutbox().
		PublishNext(ctx, func(context.Context, []byte) error { return context.Canceled })
	require.NoError(t, err)
	require.False(t, sent)
}

func TestPurgeMessageSubmissions(t *testing.T) {
	t.Parallel()
	repo, pool := newDialogBatchRepository(t)
	ctx := t.Context()
	_, err := pool.ExecContext(ctx, `
 CREATE TEMP TABLE message_submission (LIKE public.message_submission INCLUDING ALL);
 INSERT INTO message_submission(sender_id,request_id,recipient_id,text_hash,created_at)
 VALUES (1,gen_random_uuid(),2,'test',now()-interval '8 days'),
 (2,gen_random_uuid(),1,'test',now()-interval '6 days');`)
	require.NoError(t, err)
	require.NoError(t, repo.PurgeSubmissions(ctx))

	var sender int
	require.NoError(t, pool.QueryRowContext(ctx, "SELECT sender_id FROM message_submission").Scan(&sender))
	require.Equal(t, 2, sender)
}

func TestReadNotificationUsesWorkerLifetime(t *testing.T) {
	t.Parallel()

	sender := uuid.NewString()
	published := make(chan *origin, 1)
	finished := make(chan struct{})
	repo := NewRepository(nil, func(ctx context.Context, _ []int64) error {
		source, _ := ctx.Value(originKey{}).(*origin)
		published <- source

		<-ctx.Done()
		close(finished)

		return nil
	}, nil)
	stop := repo.StartListNotifications(t.Context())
	t.Cleanup(stop)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	repo.notifyLists(WithOrigin(ctx, 1, sender), []int64{1}, scopePersonal)

	select {
	case source := <-published:
		require.Equal(t, &origin{UserID: 1, ClientID: sender}, source)
	case <-time.After(testWaitTimeout):
		t.Fatal("missing read notification")
	}

	select {
	case <-finished:
		t.Fatal("worker inherited request cancellation")
	default:
	}

	stop()

	select {
	case <-finished:
	default:
		t.Fatal("notification still running")
	}
}
