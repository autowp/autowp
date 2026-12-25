package jobqueue

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/util"
	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
)

const (
	notificationPoll = 5 * time.Second
)

// Outbox publishes committed database rows to RabbitMQ after their retry deadline.
type Outbox struct {
	DB            *goqu.Database
	Table         exp.IdentifierExpression
	Key           exp.IdentifierExpression
	Queue         string
	PublishedName string
	LeaseName     string
}

// RunConsumer reconnects a direct RabbitMQ consumer without a database publisher.
func RunConsumer(ctx context.Context, broker, queue string, handle Handler) {
	Outbox{Queue: queue}.Run(ctx, broker, false, handle)
}

func (o Outbox) Run(ctx context.Context, broker string, publish bool, handle Handler) {
	for ctx.Err() == nil {
		err := o.connect(ctx, broker, publish, handle)
		if ctx.Err() != nil {
			break
		}

		logging.Errorf("%s disconnected (publisher=%t): %v", o.Queue, publish, err)

		select {
		case <-ctx.Done():
			return
		case <-time.After(notificationPoll):
		}
	}
}

func (o Outbox) PublishNext(
	ctx context.Context,
	publish func(context.Context, []byte) error,
) (bool, error) {
	tx, err := o.DB.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin notification publish: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var id int64

	table := o.Table
	key := o.Key

	found, err := tx.From(table).
		Select(key).
		Where(
			table.Col(o.PublishedName).IsFalse(),
			goqu.Or(table.Col(o.LeaseName).IsNull(), table.Col(o.LeaseName).Lte(schema.Now())),
		).
		Order(key.Asc()).
		Limit(1).
		ForUpdate(goqu.SkipLocked).
		ScanValContext(ctx, &id)
	if err != nil {
		return false, fmt.Errorf("claim notification: %w", err)
	}

	if !found {
		return false, nil
	}

	body, err := json.Marshal(id)
	if err != nil {
		return false, fmt.Errorf("encode notification: %w", err)
	}

	if err := publish(ctx, body); err != nil {
		return false, fmt.Errorf("publish notification: %w", err)
	}

	_, err = tx.Update(table).
		Set(goqu.Record{o.PublishedName: true}).
		Where(key.Eq(id)).
		Executor().
		ExecContext(ctx)
	if err != nil {
		return false, fmt.Errorf("mark notification published: %w", err)
	}

	return true, errutil.Wrap(tx.Commit(), "commit notification publish")
}

func (o Outbox) connect(
	ctx context.Context,
	broker string,
	publish bool,
	handle Handler,
) error {
	conn, err := util.DialRabbitMQ(ctx, broker)
	if err != nil {
		return fmt.Errorf("dial notification queue: %w", err)
	}
	defer util.Close(conn)

	if !publish {
		return errutil.Wrap(
			Consume(ctx, conn, o.Queue, 0, handle),
			"consume notifications",
		)
	}

	sender, err := NewPublisher(conn, o.Queue)
	if err != nil {
		return fmt.Errorf("open notification publisher: %w", err)
	}
	defer util.Close(sender)

	for ctx.Err() == nil {
		sent, err := o.PublishNext(ctx, sender.Publish)
		if err != nil {
			return err
		}

		if !sent {
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(notificationPoll):
			}
		}
	}

	return nil
}

// RetryAfterError carries only the safe timestamp supplied by the transport.
type RetryAfterError struct{ Until time.Time }

func (e *RetryAfterError) Error() string { return "notification rate limit reached" }
