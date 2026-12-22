package jobqueue

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/util"
	amqp "github.com/rabbitmq/amqp091-go"
)

var errDeliveryClosed = errors.New("delivery channel closed")

// ErrRetryDelivery leaves the message unacknowledged for redelivery after reconnect.
var ErrRetryDelivery = errors.New("retry delivery after reconnect")

type Handler func(context.Context, amqp.Delivery) error

// Consume acknowledges a delivery only after success or confirmed publication to the failed queue.
func Consume(ctx context.Context, conn *amqp.Connection, name string, delay time.Duration, handle Handler) error {
	ch, err := Open(conn, name)
	if err != nil {
		return fmt.Errorf("open consumer: %w", err)
	}
	defer util.Close(ch)

	if err := ch.Qos(1, 0, false); err != nil {
		return fmt.Errorf("limit prefetch: %w", err)
	}

	failed, err := NewPublisher(conn, name+".failed")
	if err != nil {
		return fmt.Errorf("open failed queue: %w", err)
	}
	defer util.Close(failed)

	// The loop handles cancellation and closes this dedicated channel. Avoid a
	// concurrent basic.cancel RPC racing channel.close on the same AMQP channel.
	msgs, err := ch.Consume(name, "", false, false, false, false, nil)
	if err != nil {
		return fmt.Errorf("consume jobs: %w", err)
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		case msg, ok := <-msgs:
			if !ok {
				return errDeliveryClosed
			}

			if err := handleDelivery(ctx, msg, failed, handle, name); err != nil {
				return err
			}
		}

		if delay <= 0 {
			continue
		}

		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		}
	}
}

func handleDelivery(ctx context.Context, msg amqp.Delivery, failed *Publisher, handle Handler, name string) error {
	if err := handle(ctx, msg); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("interrupted: %w", ctx.Err())
		}

		if errors.Is(err, ErrRetryDelivery) {
			return fmt.Errorf("defer %s: %w", name, err)
		}

		logging.Errorf("parking failed %s job: %v", name, err)

		if err := failed.Publish(ctx, msg.Body); err != nil {
			return fmt.Errorf("park failed job: %w", err)
		}
	}

	return errutil.Wrap(msg.Ack(false), "acknowledge job")
}
