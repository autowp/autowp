package duplicatefinder

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/jobqueue"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/pictures"
	"github.com/autowp/goautowp/internal/util"
	amqp "github.com/rabbitmq/amqp091-go"
)

const (
	indexAttempts  = 3
	reconnectDelay = 5 * time.Second
)

var errInvalidJob = errors.New("invalid indexing job")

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

	return errutil.Wrap(jobqueue.Consume(ctx, conn, s.config.Queue, indexDelay, s.indexJob), "consume indexing jobs")
}

func (s *Finder) indexJob(ctx context.Context, msg amqp.Delivery) error {
	var job pictures.DuplicateFinderInputMessage
	if msg.ContentType != "application/json" || json.Unmarshal(msg.Body, &job) != nil || job.PictureID <= 0 {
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

		err = s.Index(ctx, job.PictureID)
		if err == nil {
			return nil
		}
	}

	return fmt.Errorf("index picture %d: %w", job.PictureID, err)
}
