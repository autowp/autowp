package goautowp

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/autowp/goautowp/internal/jobqueue"
	"github.com/autowp/goautowp/internal/util"
	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/require"
)

func TestServiceWorkers(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name  string
		run   func() error
		cause error
	}{
		{"error", func() error { return io.ErrUnexpectedEOF }, io.ErrUnexpectedEOF},
		{"early return", func() error { return nil }, errWorkerExited},
		{"panic", func() error { panic("worker failure") }, errWorkerPanic},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			workers := newServiceWorkers()

			background, stop := context.WithCancel(ctx)
			defer stop()

			drained := make(chan struct{})

			workers.run(&workers.listeners, "listener", func() error {
				<-workers.quit
				close(drained)

				return nil
			})

			var flushed bool

			workers.run(&workers.background, "recorder", func() error {
				<-background.Done()

				select {
				case <-drained:
					flushed = true
				default:
				}

				return nil
			})
			workers.run(&workers.background, "consumer", tc.run)
			err := workers.wait(ctx, nil, stop)
			require.NoError(t, ctx.Err())
			require.ErrorContains(t, err, "consumer")

			require.ErrorIs(t, err, tc.cause)

			if errors.Is(err, errWorkerPanic) {
				require.ErrorContains(t, err, "worker failure")
			}

			require.True(t, flushed)
		})
	}
}

func TestServiceWorkersShutdown(t *testing.T) {
	t.Parallel()

	workers := newServiceWorkers()
	shutdown := make(chan bool)

	workers.run(&workers.listeners, "listener", func() error {
		<-workers.quit

		return nil
	})
	close(shutdown)

	background, stop := context.WithCancel(t.Context())
	defer stop()

	require.NoError(t, workers.wait(t.Context(), shutdown, stop))
	require.ErrorIs(t, background.Err(), context.Canceled)
}

func TestServeWorkerFailure(t *testing.T) {
	t.Parallel()

	cfg := cnt.Config()
	cfg.Metrics.Listen = "invalid address"
	app := NewApplication(cfg)

	t.Cleanup(func() { require.NoError(t, app.Close()) })

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	err := app.Serve(ctx, ServeOptions{}, nil)
	require.NoError(t, ctx.Err())
	require.ErrorContains(t, err, "metrics-http")
}

func TestServeLostConsumer(t *testing.T) {
	t.Parallel()

	cfg := cnt.Config()
	cfg.Metrics.Listen = "127.0.0.1:0"
	queue := uuid.NewString()
	cfg.Attrs.AttrsUpdateValuesQueue = queue
	conn, err := amqp.Dial(cfg.RabbitMQ)
	require.NoError(t, err)

	defer util.Close(conn)

	channel, err := jobqueue.Open(conn, queue)
	require.NoError(t, err)

	defer util.Close(channel)

	app := NewApplication(cfg)

	t.Cleanup(func() { require.NoError(t, app.Close()) })

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- app.Serve(ctx, ServeOptions{AttrsUpdateValuesAMQP: true}, nil) }()

	require.Eventually(t, func() bool {
		info, inspectErr := channel.QueueDeclarePassive(queue, true, false, false, false, nil)

		return inspectErr == nil && info.Consumers == 1
	}, 10*time.Second, 50*time.Millisecond)

	_, err = channel.QueueDelete(queue, false, false, false)
	require.NoError(t, err)

	select {
	case err = <-done:
		require.ErrorContains(t, err, "attrs-update-values-amqp")
	case <-ctx.Done():
		t.Fatal("service stayed up after losing the consumer")
	}
}
