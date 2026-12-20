package duplicatefinder

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/jobqueue"
	"github.com/autowp/goautowp/internal/pictures"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/testutil"
	"github.com/autowp/goautowp/internal/util"
	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/require"
)

func testFinder(t *testing.T) *Finder {
	t.Helper()

	db, pool, _ := testutil.NewPostgres(t, "../..")
	_, err := pool.ExecContext(t.Context(), `
		CREATE TEMP TABLE image (id integer primary key);
		CREATE TEMP TABLE picture (id integer primary key, image_id integer);
		INSERT INTO image VALUES (1), (2);
		INSERT INTO picture VALUES (1,1),(2,2);
		CREATE TEMP TABLE log_event (LIKE public.log_event INCLUDING ALL);
 CREATE TEMP TABLE log_event_picture (LIKE public.log_event_picture INCLUDING ALL);
 CREATE TEMP TABLE df_hash (LIKE public.df_hash INCLUDING ALL);
		CREATE TEMP TABLE df_distance (LIKE public.df_distance INCLUDING ALL);`)
	require.NoError(t, err)

	cfg := config.LoadConfig("../..")
	finder, err := New(
		db,
		cfg.RabbitMQ,
		config.DuplicateFinderConfig{Queue: uuid.NewString()},
		func(context.Context, int) (io.ReadCloser, error) {
			return os.Open("../../tests/testdata/images/large.jpg")
		},
	)
	require.NoError(t, err)

	return finder
}

func snapshot(t *testing.T, f *Finder, id int64) source {
	t.Helper()

	var src source

	ok, err := sourceQuery(f.db.Select(), id).ScanStructContext(t.Context(), &src)
	require.NoError(t, err)
	require.True(t, ok)

	return src
}

func TestIndexRetriedAndRolledBack(t *testing.T) {
	t.Parallel()
	finder := testFinder(t)
	ctx := t.Context()
	hash := bitString(hashFile(t, "large.jpg"))
	require.NoError(t, finder.storeHash(ctx, 1, hash, snapshot(t, finder, 1)))
	_, err := finder.db.ExecContext(ctx, "ALTER TABLE df_distance ADD CONSTRAINT force_failure CHECK (distance > 0)")
	require.NoError(t, err)
	require.Error(t, finder.storeHash(ctx, 2, hash, snapshot(t, finder, 2)))
	count, err := finder.db.From(schema.DfHashTable).CountContext(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, count)

	_, err = finder.db.ExecContext(ctx, "ALTER TABLE df_distance DROP CONSTRAINT force_failure")
	require.NoError(t, err)
	require.NoError(t, finder.storeHash(ctx, 2, hash, snapshot(t, finder, 2)))
	_, err = finder.db.ExecContext(ctx, "ALTER TABLE log_event_picture ADD CONSTRAINT stop_hide CHECK(false)")
	require.NoError(t, err)
	require.ErrorContains(t, finder.HideSimilar(ctx, 1, 2, 9), "stop_hide")
	count, err = finder.db.From(schema.DfDistanceTable).Where(schema.DfDistanceTableHideCol.IsFalse()).CountContext(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 2, count)

	_, err = finder.db.ExecContext(ctx, "ALTER TABLE log_event_picture DROP CONSTRAINT stop_hide")
	require.NoError(t, err)
	require.NoError(t, finder.HideSimilar(ctx, 1, 2, 9))
	require.NoError(t, finder.HideSimilar(ctx, 2, 1, 9))
	count, err = finder.db.From(schema.LogEventTable).CountContext(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
	require.NoError(t, finder.storeHash(ctx, 2, hash, snapshot(t, finder, 2)))
	count, err = finder.db.From(schema.DfDistanceTable).Where(schema.DfDistanceTableHideCol.IsTrue()).CountContext(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 2, count)
}

func testQueue(t *testing.T, finder *Finder) (*amqp.Channel, *jobqueue.Publisher) {
	t.Helper()

	conn, err := amqp.Dial(finder.rabbitMQ)
	require.NoError(t, err)

	t.Cleanup(func() { util.Close(conn) })

	ch, err := conn.Channel()
	require.NoError(t, err)

	t.Cleanup(func() { util.Close(ch) })

	queue := finder.config.Queue

	t.Cleanup(func() {
		_, err := ch.QueueDelete(queue, false, false, false)
		require.NoError(t, err)
		_, err = ch.QueueDelete(queue+".failed", false, false, false)
		require.NoError(t, err)
	})

	publisher, err := jobqueue.NewPublisher(conn, queue)
	require.NoError(t, err)

	t.Cleanup(func() { util.Close(publisher) })

	return ch, publisher
}

func TestIndexQueue(t *testing.T) {
	t.Parallel()

	finder := testFinder(t)
	ch, publisher := testQueue(t, finder)
	queue := finder.config.Queue

	var requests atomic.Int32

	read := finder.readImage
	finder.readImage = func(ctx context.Context, id int) (io.ReadCloser, error) {
		if requests.Add(1) == 1 {
			return nil, io.ErrUnexpectedEOF
		}

		return read(ctx, id)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	body, err := json.Marshal(pictures.DuplicateFinderInputMessage{PictureID: 1, URL: "obsolete"})
	require.NoError(t, err)
	require.NoError(t, publisher.Publish(ctx, []byte("malformed")))
	require.NoError(t, publisher.Publish(ctx, body))

	done := make(chan error, 1)
	go func() { done <- finder.consume(ctx) }()

	// The second job cannot start until the broker confirms parking the first
	// and the worker acknowledges it. Queue visibility alone races the confirm.
	require.Eventually(t, func() bool {
		count, err := finder.db.From(schema.DfHashTable).CountContext(ctx)

		return err == nil && count == 1
	}, 8*time.Second, 20*time.Millisecond)
	cancel()
	require.NoError(t, <-done)
	require.EqualValues(t, 2, requests.Load())
	count, err := finder.db.From(schema.DfHashTable).CountContext(t.Context())
	require.NoError(t, err)
	require.EqualValues(t, 1, count)

	msg, ok, err := ch.Get(queue+".failed", true)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, "malformed", string(msg.Body))
}

func TestInterruptedIndexRedelivered(t *testing.T) {
	t.Parallel()

	finder := testFinder(t)
	ch, publisher := testQueue(t, finder)
	queue := finder.config.Queue

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	started := make(chan struct{}, 1)

	finder.readImage = func(ctx context.Context, _ int) (io.ReadCloser, error) {
		started <- struct{}{}

		<-ctx.Done()

		return nil, ctx.Err()
	}

	body, err := json.Marshal(pictures.DuplicateFinderInputMessage{PictureID: 1, URL: "obsolete"})
	require.NoError(t, err)
	require.NoError(t, publisher.Publish(ctx, body))

	done := make(chan error, 1)
	go func() { done <- finder.consume(ctx) }()

	select {
	case <-started:
		cancel()
	case <-ctx.Done():
		t.Fatal("indexing did not start")
	}

	require.ErrorIs(t, <-done, context.Canceled)
	require.Eventually(t, func() bool {
		msg, ok, err := ch.Get(queue, true)

		return err == nil && ok && msg.Redelivered && string(msg.Body) == string(body)
	}, 3*time.Second, 20*time.Millisecond)
}

func TestChangedSourceRejected(t *testing.T) {
	t.Parallel()
	finder := testFinder(t)
	ctx := t.Context()
	src := snapshot(t, finder, 1)
	_, err := finder.db.ExecContext(ctx, "UPDATE image SET id=id WHERE id=1")
	require.NoError(t, err)
	require.ErrorIs(t, finder.storeHash(ctx, 1, bitString(hashFile(t, "test.jpg")), src), errSourceChanged)
	require.NoError(t, finder.Index(ctx, 1))
}

func TestIndexRespectsContextDeadline(t *testing.T) {
	t.Parallel()
	finder := testFinder(t)
	finder.readImage = func(ctx context.Context, _ int) (io.ReadCloser, error) {
		<-ctx.Done()

		return nil, ctx.Err()
	}

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()

	require.ErrorIs(t, finder.Index(ctx, 1), context.DeadlineExceeded)
}

func TestAuditIndex(t *testing.T) {
	t.Parallel()
	finder := testFinder(t)
	ctx := t.Context()
	require.NoError(t, finder.Index(ctx, 1))
	require.NoError(t, finder.Index(ctx, 2))
	_, err := finder.db.ExecContext(ctx, `
 INSERT INTO picture VALUES (3,1),(4,NULL);
 UPDATE df_distance SET distance=42 WHERE src_picture_id=1;
 INSERT INTO df_distance VALUES(3,4,50,true);
 `)
	require.NoError(t, err)

	finder.readImage = func(context.Context, int) (io.ReadCloser, error) {
		return os.Open("../../tests/testdata/images/test.jpg")
	}

	var out bytes.Buffer
	require.NoError(t, finder.Audit(ctx, 1, 1, &out))

	var got indexReport
	require.NoError(t, json.Unmarshal(out.Bytes(), &got))
	require.Equal(t, indexReport{
		Eligible: 3, MissingHashes: 1,
		Visible: 2, Hidden: 1, MissingReverse: 1, Asymmetric: 2, IncorrectDistance: 1,
		Checked: 1, LastID: 2, StaleHashes: 1,
	}, got)

	n, err := finder.db.From(schema.DfDistanceTable).CountContext(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 3, n)

	_, err = finder.db.Delete(schema.DfDistanceTable).
		Where(schema.DfDistanceTableHideCol.IsFalse()).
		Executor().
		ExecContext(ctx)
	require.NoError(t, err)
	missing, err := finder.missingMatches(ctx, 1)
	require.NoError(t, err)
	require.EqualValues(t, 1, missing)
}
