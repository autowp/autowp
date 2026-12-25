package pictures

import (
	"context"
	"database/sql"
	"testing"

	"github.com/autowp/goautowp/internal/audit"
	"github.com/autowp/goautowp/internal/comments"
	"github.com/autowp/goautowp/internal/compliance"
	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/errutil"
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

func TestCleanupMentions(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo := cleanupFixture(t)
	_, err := repo.db.ExecContext(ctx, `
 CREATE TEMP TABLE comment_message(id integer PRIMARY KEY,message text,deleted boolean DEFAULT false);
 CREATE TEMP TABLE picture(id integer PRIMARY KEY,copyrights_text_id integer);
 CREATE TEMP TABLE textstorage_text(id integer PRIMARY KEY,text text);
 CREATE TEMP TABLE gdpr_objection_cleanup_candidate (LIKE public.gdpr_objection_cleanup_candidate INCLUDING ALL);
 INSERT INTO comment_message(id,message) SELECT i,'by A_!%B' FROM generate_series(1,501) i;
 INSERT INTO comment_message VALUES(502,'by ax!xxb',false),(503,'a_!%b',true),(504,'a_!b',false);
 INSERT INTO textstorage_text SELECT id,message FROM comment_message WHERE NOT deleted;
 INSERT INTO picture SELECT id,id FROM textstorage_text`)
	require.NoError(t, err)
	id, err := repo.complianceRepository.Create(
		ctx,
		compliance.CreateOptions{Names: []string{"a_!%b"}, Reference: uuid.NewString()},
	)
	require.NoError(t, err)

	worker := CleanupWorker{Pictures: repo, Comments: comments.NewRepository(repo.db, nil, nil, nil, nil)}

	for _, kind := range []string{cleanupComments, cleanupCopyrights} {
		for range 2 {
			require.NoError(t, worker.process(ctx, cleanupTask{Kind: kind, ObjectionID: id}))
		}
	}

	var (
		rows   []schema.GdprObjectionCleanupCandidateRow
		before int64
	)
	for {
		batch, next, err := repo.complianceRepository.CleanupCandidates(ctx, id, before)
		require.NoError(t, err)
		require.LessOrEqual(t, len(batch), 50)

		if before != 0 {
			require.NotEmpty(t, batch)
			require.Less(t, batch[0].ID, before)
		}

		rows = append(rows, batch...)

		if next == 0 {
			break
		}

		before = next
	}

	require.Len(t, rows, 1002)

	for _, row := range rows {
		require.LessOrEqual(t, row.EntityID, int64(501))
	}
}

func TestObjectionAuditRollback(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo := cleanupFixture(t)
	user := createRandomUser(t, repo.db)
	ref := uuid.NewString()
	opts := compliance.CreateOptions{Names: []string{ref}, Reference: ref, SourceText: ref, AuthorUserID: user}
	_, err := repo.db.ExecContext(
		ctx,
		"CREATE TEMP TABLE log_event (LIKE public.log_event INCLUDING ALL,CONSTRAINT stop_event CHECK(false))",
	)
	require.NoError(t, err)

	event := audit.Event{Message: ref, UserID: user}
	err = repo.complianceRepository.WithAudit(ctx, func(tx *compliance.Repository) (audit.Event, error) {
		_, err := tx.Create(ctx, opts)

		return event, errutil.Wrap(err, "create test objection")
	})
	require.ErrorContains(t, err, "stop_event")
	_, found, err := repo.complianceRepository.FindExact(ctx, ref)
	require.NoError(t, err)
	require.False(t, found)

	count, err := repo.db.From(schema.TextstorageTextTable).
		Where(schema.TextstorageTextTableTextCol.Eq(ref)).
		CountContext(ctx)
	require.NoError(t, err)
	require.Zero(t, count)

	id, err := repo.complianceRepository.Create(ctx, opts)
	require.NoError(t, err)
	err = repo.complianceRepository.WithAudit(ctx, func(tx *compliance.Repository) (audit.Event, error) {
		_, err := tx.Delete(ctx, id)

		return event, errutil.Wrap(err, "delete test objection")
	})
	require.ErrorContains(t, err, "stop_event")
	names, err := repo.complianceRepository.Names(ctx, id)
	require.NoError(t, err)
	require.Equal(t, opts.Names, names)

	_, err = repo.db.ExecContext(ctx, "ALTER TABLE pg_temp.log_event DROP CONSTRAINT stop_event")
	require.NoError(t, err)

	cancelCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	err = repo.complianceRepository.WithAudit(cancelCtx, func(tx *compliance.Repository) (audit.Event, error) {
		_, err := tx.Delete(cancelCtx, id)

		cancel()

		return event, errutil.Wrap(err, "cancel objection deletion")
	})
	require.Error(t, err)
	names, err = repo.complianceRepository.Names(ctx, id)
	require.NoError(t, err)
	require.Equal(t, opts.Names, names)
}

func TestMoveCredit(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo := cleanupFixture(t)
	user := createRandomUser(t, repo.db)
	name := uuid.NewString()
	src, dst := createPerson(t, repo.db, uuid.NewString()), createPerson(t, repo.db, name)
	pic := createTestPicture(t, repo.db, sql.NullInt64{})
	linkPictureAuthor(t, repo.db, pic, src)
	id, err := repo.complianceRepository.Create(ctx, compliance.CreateOptions{Names: []string{name}, Reference: name})
	require.NoError(t, err)

	move := func() error {
		return repo.WithItemEdit(ctx, pic, []int64{dst, src}, func(edit *Edit) error {
			_, moveErr := edit.SetPictureItemItemID(ctx, pic, src, schema.PictureItemTypeAuthor, dst, user)

			return moveErr
		})
	}
	_, err = repo.db.ExecContext(
		ctx,
		"CREATE TEMP TABLE log_event (LIKE public.log_event INCLUDING ALL,CONSTRAINT stop_move CHECK(false))",
	)
	require.NoError(t, err)
	require.ErrorContains(t, move(), "stop_move")
	require.True(t, hasAuthorPictureItem(t, repo.db, pic, src))
	_, err = repo.db.ExecContext(ctx, "DROP TABLE pg_temp.log_event")
	require.NoError(t, err)
	require.NoError(t, move())
	require.NoError(t, move())
	require.True(t, hasAuthorPictureItem(t, repo.db, pic, dst))
	row, found, err := repo.complianceRepository.Get(ctx, id)
	require.NoError(t, err)
	require.True(t, found)
	require.EqualValues(t, 1, row.HitCount)
}

func TestReviewGDPRMentions(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	fixture := cleanupFixture(t)
	repo := fixture.complianceRepository
	user := createRandomUser(t, fixture.db)
	picture := createTestPicture(t, fixture.db, sql.NullInt64{})
	names := []string{uuid.NewString(), uuid.NewString()}

	ids := make([]int64, 0, len(names))
	for _, name := range names {
		id, err := repo.Create(ctx, compliance.CreateOptions{Names: []string{name, "© " + name}, Reference: name})
		require.NoError(t, err)

		ids = append(ids, id)
	}

	text := names[0] + " and " + names[1]
	matched, err := repo.RecordTextMatches(ctx, text, picture)
	require.NoError(t, err)
	require.True(t, matched)

	for _, id := range ids {
		row, found, err := repo.Get(ctx, id)
		require.NoError(t, err)
		require.True(t, found)
		require.EqualValues(t, 1, row.HitCount)
	}

	id := ids[0]
	candidates, _, err := repo.CleanupCandidates(ctx, id, 0)
	require.NoError(t, err)
	require.Len(t, candidates, 1)
	first := candidates[0]
	require.NoError(t, repo.ResolveCleanupCandidate(ctx, first.ID, user, first.FoundAt))
	require.NoError(t, repo.ResolveCleanupCandidate(ctx, first.ID, user+1, first.FoundAt))
	require.NoError(t, repo.AddCleanupCandidates(ctx, id, first.EntityType, []int64{picture}))
	candidates, _, err = repo.CleanupCandidates(ctx, id, 0)
	require.NoError(t, err)
	require.Equal(t, user, candidates[0].ResolvedBy.Int64)
	require.True(t, candidates[0].ResolvedAt.Valid)

	_, err = repo.RecordTextMatches(ctx, "new "+text, picture)
	require.NoError(t, err)
	require.ErrorIs(t, repo.ResolveCleanupCandidate(ctx, first.ID, user, first.FoundAt), compliance.ErrReviewChanged)
	candidates, _, err = repo.CleanupCandidates(ctx, id, 0)
	require.NoError(t, err)
	require.Len(t, candidates, 1)
	require.False(t, candidates[0].ResolvedAt.Valid)
	require.False(t, candidates[0].ResolvedBy.Valid)
}

func TestReviewGDPRAudit(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	fixture := cleanupFixture(t)
	repo := fixture.complianceRepository
	user := createRandomUser(t, fixture.db)
	picture := createTestPicture(t, fixture.db, sql.NullInt64{})
	name := uuid.NewString()
	id, err := repo.Create(ctx, compliance.CreateOptions{Names: []string{name}, Reference: name})
	require.NoError(t, err)
	require.NoError(t, repo.RecordHit(ctx, id))
	before, _, err := repo.Get(ctx, id)
	require.NoError(t, err)
	_, err = fixture.db.ExecContext(ctx, `
 CREATE TEMP TABLE log_event (LIKE public.log_event INCLUDING ALL,CONSTRAINT stop_review CHECK(false));
 CREATE TEMP TABLE log_event_picture (LIKE public.log_event_picture INCLUDING ALL)`)
	require.NoError(t, err)

	ack := func() error { return errutil.Wrap(repo.Acknowledge(ctx, id, user, 1, before.LastHitAt.Time), "review") }
	require.ErrorContains(t, ack(), "stop_review")
	require.ErrorContains(t, repo.AddPictureCandidate(ctx, id, picture, user), "stop_review")
	after, _, err := repo.Get(ctx, id)
	require.NoError(t, err)
	require.EqualValues(t, 1, after.HitCount)

	candidates, _, err := repo.CleanupCandidates(ctx, id, 0)
	require.NoError(t, err)
	require.Empty(t, candidates)

	_, err = fixture.db.ExecContext(ctx, "ALTER TABLE pg_temp.log_event DROP CONSTRAINT stop_review")
	require.NoError(t, err)

	for range 2 {
		require.NoError(t, ack())
		require.NoError(t, repo.AddPictureCandidate(ctx, id, picture, user))
	}

	count, err := fixture.db.From(schema.LogEventTable).CountContext(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 2, count)
	require.NoError(t, repo.RecordHit(ctx, id))
	require.ErrorIs(t, ack(), compliance.ErrReviewChanged)

	after, _, err = repo.Get(ctx, id)
	require.NoError(t, err)
	require.EqualValues(t, 1, after.HitCount)
}
