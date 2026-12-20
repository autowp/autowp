package duplicatefinder

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/duplicatequeue"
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
		CREATE TEMP TABLE df_hash (LIKE public.df_hash INCLUDING ALL);
		CREATE TEMP TABLE df_distance (LIKE public.df_distance INCLUDING ALL);`)
	require.NoError(t, err)

	cfg := config.LoadConfig("../..")
	finder, err := New(db, cfg.RabbitMQ, config.DuplicateFinderConfig{Queue: uuid.NewString()})
	require.NoError(t, err)

	return finder
}

func TestIndexRetriedAndRolledBack(t *testing.T) {
	t.Parallel()
	finder := testFinder(t)
	ctx := t.Context()
	hash := bitString(hashFile(t, "large.jpg"))
	require.NoError(t, finder.storeHash(ctx, 1, hash))
	_, err := finder.db.ExecContext(ctx, "ALTER TABLE df_distance ADD CONSTRAINT force_failure CHECK (distance > 0)")
	require.NoError(t, err)
	require.Error(t, finder.storeHash(ctx, 2, hash))
	count, err := finder.db.From(schema.DfHashTable).CountContext(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, count)

	_, err = finder.db.ExecContext(ctx, "ALTER TABLE df_distance DROP CONSTRAINT force_failure")
	require.NoError(t, err)
	require.NoError(t, finder.storeHash(ctx, 2, hash))
	require.NoError(t, finder.HideSimilar(ctx, 1, 2))
	require.NoError(t, finder.storeHash(ctx, 2, hash))
	count, err = finder.db.From(schema.DfDistanceTable).Where(schema.DfDistanceTableHideCol.IsTrue()).CountContext(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 2, count)
}

func testQueue(t *testing.T, finder *Finder) (*amqp.Channel, *duplicatequeue.Publisher) {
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

	publisher, err := duplicatequeue.NewPublisher(conn, queue)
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

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		if requests.Add(1) == 1 {
			http.Error(writer, "unavailable", http.StatusServiceUnavailable)

			return
		}

		http.ServeFile(writer, req, "../../tests/testdata/images/large.jpg")
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	body, err := json.Marshal(pictures.DuplicateFinderInputMessage{PictureID: 1, URL: server.URL})
	require.NoError(t, err)
	require.NoError(t, publisher.Publish(ctx, body))
	require.NoError(t, publisher.Publish(ctx, []byte("malformed")))

	done := make(chan error, 1)
	go func() { done <- finder.consume(ctx) }()

	// Wait for the second delivery to be parked. Prefetch one means the first was acknowledged.
	require.Eventually(t, func() bool {
		result, err := ch.QueueDeclarePassive(queue, true, false, false, false, nil)

		return err == nil && result.Messages == 0 && requests.Load() >= 2
	}, 8*time.Second, 20*time.Millisecond)
	require.Eventually(t, func() bool {
		result, err := ch.QueueDeclarePassive(queue+".failed", true, false, false, false, nil)

		return err == nil && result.Messages == 1
	}, 3*time.Second, 20*time.Millisecond)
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

	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		started <- struct{}{}

		<-req.Context().Done()
	}))
	defer server.Close()

	body, err := json.Marshal(pictures.DuplicateFinderInputMessage{PictureID: 1, URL: server.URL})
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
