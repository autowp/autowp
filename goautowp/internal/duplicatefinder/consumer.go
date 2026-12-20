package duplicatefinder

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/autowp/goautowp/internal/duplicatequeue"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/pictures"
	"github.com/autowp/goautowp/internal/util"
	amqp "github.com/rabbitmq/amqp091-go"
)

const (
	indexAttempts  = 3
	reconnectDelay = 5 * time.Second
)

var (
	errDeliveryClosed = errors.New("indexing delivery channel closed")
	errInvalidJob     = errors.New("invalid indexing job")
)

// ListenAMQP reconnects on transport failure. Closing a channel returns unacknowledged jobs to the queue.
func (s *Finder) ListenAMQP(ctx context.Context, quitChan chan bool) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	go func() {
		select {
		case <-ctx.Done():
		case <-quitChan:
			cancel()
		}
	}()

	for ctx.Err() == nil {
		err := s.consume(ctx)
		if ctx.Err() != nil {
			break
		}

		logging.Errorf("duplicate finder disconnected: %v", err)

		select {
		case <-ctx.Done():
		case <-time.After(reconnectDelay):
		}
	}

	return nil
}

func (s *Finder) consume(ctx context.Context) error {
	conn, err := amqp.Dial(s.rabbitMQ)
	if err != nil {
		return fmt.Errorf("connect duplicate finder: %w", err)
	}
	defer util.Close(conn)

	ch, err := duplicatequeue.Open(conn, s.config.Queue)
	if err != nil {
		return fmt.Errorf("open duplicate finder: %w", err)
	}
	defer util.Close(ch)

	if err := ch.Qos(1, 0, false); err != nil {
		return fmt.Errorf("limit indexing prefetch: %w", err)
	}

	failed, err := duplicatequeue.NewPublisher(conn, s.config.Queue+".failed")
	if err != nil {
		return fmt.Errorf("open failed indexing queue: %w", err)
	}
	defer util.Close(failed)

	msgs, err := ch.ConsumeWithContext(ctx, s.config.Queue, "", false, false, false, false, nil)
	if err != nil {
		return fmt.Errorf("consume indexing jobs: %w", err)
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		case msg, ok := <-msgs:
			if !ok {
				return errDeliveryClosed
			}

			if err := s.handleDelivery(ctx, msg, failed); err != nil {
				return err
			}
		}

		select {
		case <-ctx.Done():
			return nil
		case <-time.After(indexDelay):
		}
	}
}

func (s *Finder) handleDelivery(ctx context.Context, msg amqp.Delivery, failed *duplicatequeue.Publisher) error {
	if err := s.indexJob(ctx, msg); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("indexing interrupted: %w", ctx.Err())
		}

		logging.Errorf("parking failed duplicate finder job: %v", err)

		if err := failed.Publish(ctx, msg.Body); err != nil {
			return fmt.Errorf("park failed indexing job: %w", err)
		}
	}

	return errutil.Wrap(msg.Ack(false), "acknowledge indexing job")
}

func (s *Finder) indexJob(ctx context.Context, msg amqp.Delivery) error {
	var job pictures.DuplicateFinderInputMessage
	if msg.ContentType != "application/json" || json.Unmarshal(msg.Body, &job) != nil || job.PictureID <= 0 ||
		job.URL == "" {
		return errInvalidJob
	}

	var err error

	for attempt := range indexAttempts {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return fmt.Errorf("wait to retry indexing: %w", ctx.Err())
			case <-time.After(time.Second * time.Duration(attempt)):
			}
		}

		err = s.Index(ctx, job.PictureID, job.URL)
		if err == nil {
			return nil
		}
	}

	return fmt.Errorf("index picture %d: %w", job.PictureID, err)
}
