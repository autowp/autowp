package pictures

import (
	"context"
	"database/sql"
	"testing"

	"github.com/autowp/goautowp/internal/comments"
	"github.com/autowp/goautowp/internal/compliance"
	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/jobqueue"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/textstorage"
	"github.com/autowp/goautowp/internal/util"
	"github.com/doug-martin/goqu/v9"
	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/require"
)

func cleanupFixture(t *testing.T) *Repository {
	t.Helper()

	cfg := config.LoadConfig("../..")
	pool, err := sql.Open("postgres", cfg.PostgresDSN)
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	_, err = pool.ExecContext(
		t.Context(),
		"CREATE TEMP TABLE author_cleanup_outbox (LIKE public.author_cleanup_outbox INCLUDING ALL)",
	)
	require.NoError(t, err)

	db := goqu.New("postgres", pool)

	return &Repository{
		db:                   db,
		rabbitMQ:             cfg.RabbitMQ,
		complianceRepository: compliance.NewRepository(db, textstorage.New(db)),
	}
}

func TestSuppressAuthorRollback(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo := cleanupFixture(t)
	db := repo.db
	user := createRandomUser(t, db)
	ref := uuid.NewString()
	person := createPerson(t, db, ref)
	pic := createTestPicture(t, db, sql.NullInt64{})
	linkPictureAuthor(t, db, pic, person)
	_, err := db.ExecContext(ctx, `CREATE TEMP TABLE log_event_picture
 (LIKE public.log_event_picture INCLUDING ALL,CONSTRAINT stop_suppression CHECK(false))`)
	require.NoError(t, err)

	opts := compliance.CreateOptions{Reference: ref, AuthorUserID: user}
	_, err = repo.SuppressAuthor(ctx, person, opts)
	require.ErrorContains(t, err, "stop_suppression")
	require.True(t, hasAuthorPictureItem(t, db, pic, person))
	suppressed, err := repo.PictureAuthorSuppressed(ctx, pic)
	require.NoError(t, err)
	require.False(t, suppressed)

	count, err := db.From(schema.AuthorCleanupTable).CountContext(ctx)
	require.NoError(t, err)
	require.Zero(t, count)
	count, err = db.From(schema.GdprObjectionTable).
		Where(schema.GdprObjectionTableReferenceCol.Eq(ref)).
		CountContext(ctx)
	require.NoError(t, err)
	require.Zero(t, count)

	_, err = db.ExecContext(ctx, "DROP TABLE pg_temp.log_event_picture")
	require.NoError(t, err)
	result, err := repo.SuppressAuthor(ctx, person, opts)
	require.NoError(t, err)
	require.EqualValues(t, 1, result.Count)

	count, err = db.From(schema.AuthorCleanupTable).CountContext(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 3, count)
}

func TestCleanupOutboxAndDelivery(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo := cleanupFixture(t)
	name := uuid.NewString()
	id, err := repo.complianceRepository.Create(ctx, compliance.CreateOptions{Names: []string{name}, Reference: name})
	require.NoError(t, err)
	tx, err := repo.db.BeginTx(ctx, nil)
	require.NoError(t, err)

	defer func() { _ = tx.Rollback() }()

	require.NoError(t, enqueueCleanup(ctx, tx, id, []int64{2147483647}))
	require.NoError(t, tx.Commit())

	sent, err := repo.publishCleanup(ctx, func(context.Context, []byte) error { return context.DeadlineExceeded })
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.False(t, sent)

	conn, err := amqp.Dial(repo.rabbitMQ)
	require.NoError(t, err)

	defer util.Close(conn)

	publisher, err := jobqueue.NewPublisher(conn, name)
	require.NoError(t, err)

	defer util.Close(publisher)

	ch, err := conn.Channel()
	require.NoError(t, err)

	defer util.Close(ch)
	defer func() { _, err := ch.QueueDelete(name, false, false, false); require.NoError(t, err) }()

	for range 3 {
		sent, err = repo.publishCleanup(ctx, publisher.Publish)
		require.NoError(t, err)
		require.True(t, sent)
	}

	sent, err = repo.publishCleanup(ctx, publisher.Publish)
	require.NoError(t, err)
	require.False(t, sent)

	// A worker disconnects after delivery but before acknowledging the task.
	interrupted, err := conn.Channel()
	require.NoError(t, err)
	_, ok, err := interrupted.Get(name, false)
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, interrupted.Close())

	worker := CleanupWorker{Pictures: repo, Comments: comments.NewRepository(repo.db, nil, nil, nil, nil), Queue: name}
	redelivered := false

	for range 3 {
		msg, ok, err := ch.Get(name, false)
		require.NoError(t, err)
		require.True(t, ok)

		redelivered = redelivered || msg.Redelivered
		require.NotContains(t, string(msg.Body), name)
		require.Equal(t, amqp.Persistent, msg.DeliveryMode)
		require.NoError(t, worker.handle(ctx, msg))
		require.NoError(t, msg.Ack(false))
	}

	require.True(t, redelivered)
}
