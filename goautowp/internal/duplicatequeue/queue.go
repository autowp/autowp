// Package duplicatequeue shares RabbitMQ routing and publisher confirmations between indexing and uploads.
package duplicatequeue

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/autowp/goautowp/internal/util"
	amqp "github.com/rabbitmq/amqp091-go"
)

const confirmTimeout = 10 * time.Second

var (
	errUnconfirmed = errors.New("broker did not confirm indexing job")
	errUnrouted    = errors.New("indexing job was not routed")
)

// Open preserves existing queues and their backlogs. New queues survive broker restarts.
func Open(conn *amqp.Connection, name string) (*amqp.Channel, error) {
	ch, err := conn.Channel()
	if err != nil {
		return nil, fmt.Errorf("open indexing channel: %w", err)
	}

	if _, err := ch.QueueDeclarePassive(name, true, false, false, false, nil); err == nil {
		return ch, nil
	} else if broker, ok := errors.AsType[*amqp.Error](err); !ok || broker.Code != amqp.NotFound {
		util.Close(ch)

		return nil, fmt.Errorf("inspect indexing queue: %w", err)
	}

	// A passive declaration of a missing queue closes its channel.
	ch, err = conn.Channel()
	if err != nil {
		return nil, fmt.Errorf("open queue declaration channel: %w", err)
	}

	if _, err := ch.QueueDeclare(name, true, false, false, false, nil); err != nil {
		util.Close(ch)

		return nil, fmt.Errorf("declare indexing queue: %w", err)
	}

	return ch, nil
}

// Publisher sends one job at a time on its own channel.
type Publisher struct {
	ch      *amqp.Channel
	name    string
	returns <-chan amqp.Return
}

func NewPublisher(conn *amqp.Connection, name string) (*Publisher, error) {
	ch, err := Open(conn, name)
	if err != nil {
		return nil, err
	}

	if err := ch.Confirm(false); err != nil {
		util.Close(ch)

		return nil, fmt.Errorf("enable indexing confirmations: %w", err)
	}

	return &Publisher{ch: ch, name: name, returns: ch.NotifyReturn(make(chan amqp.Return, 1))}, nil
}

func (p *Publisher) Close() error {
	if err := p.ch.Close(); err != nil {
		return fmt.Errorf("close indexing publisher: %w", err)
	}

	return nil
}

func (p *Publisher) Publish(ctx context.Context, body []byte) error {
	ctx, cancel := context.WithTimeout(ctx, confirmTimeout)
	defer cancel()

	confirm, err := p.ch.PublishWithDeferredConfirmWithContext(ctx, "", p.name, true, false, amqp.Publishing{
		DeliveryMode: amqp.Persistent,
		ContentType:  "application/json",
		Body:         body,
	})
	if err != nil {
		return fmt.Errorf("publish indexing job: %w", err)
	}

	ack, err := confirm.WaitContext(ctx)
	if err != nil {
		return fmt.Errorf("wait for indexing confirmation: %w", err)
	}

	if !ack {
		return errUnconfirmed
	}

	// RabbitMQ returns unroutable mandatory messages before confirming them.
	select {
	case <-p.returns:
		return errUnrouted
	default:
		return nil
	}
}
