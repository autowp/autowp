package attrsamqp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/autowp/goautowp/internal/attrs"
	"github.com/autowp/goautowp/internal/jobqueue"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/util"
)

var errChannelClosed = errors.New("attributes delivery channel closed")

type UpdateValuesMessage struct {
	ItemID int64  `json:"item_id"`
	Type   string `json:"type"`
}

type AttrsAMQP struct {
	repository *attrs.Repository
}

func NewAttrsAMQP(repository *attrs.Repository) *AttrsAMQP {
	return &AttrsAMQP{
		repository: repository,
	}
}

// ListenUpdateValues for incoming messages.
func (s *AttrsAMQP) ListenUpdateValues(
	ctx context.Context,
	url, queue string,
	quitChan chan bool,
) error {
	workerCtx, cancel := util.WithQuit(ctx, quitChan)
	defer cancel()

	conn, err := util.ConnectRabbitMQ(workerCtx, url)
	if err != nil {
		if workerCtx.Err() != nil {
			return nil
		}

		return fmt.Errorf("attrsamqp.ListenUpdateValues: ConnectRabbitMQ: %w", err)
	}

	defer util.Close(conn)

	ch, err := jobqueue.Open(conn, queue)
	if err != nil {
		return fmt.Errorf("open queue %s: %w", queue, err)
	}
	defer util.Close(ch)

	msgs, err := ch.Consume(
		queue, // queue
		"",    // consumer
		true,  // auto-ack
		false, // exclusive
		false, // no-local
		false, // no-wait
		nil,   // args
	)
	if err != nil {
		return fmt.Errorf("attrsamqp.ListenUpdateValues: Consume: %w", err)
	}

	quit := false
	for !quit {
		select {
		case msg, ok := <-msgs:
			if !ok {
				return errChannelClosed
			}

			if msg.ContentType != "application/json" {
				logging.Errorf("unexpected mime `%s`", msg.ContentType)

				continue
			}

			var message UpdateValuesMessage

			err = json.Unmarshal(msg.Body, &message)
			if err != nil {
				logging.Errorf("failed to parse json `%v`: %s", err, msg.Body)

				continue
			}

			switch message.Type {
			case "actual":
				logging.Infof("UpdateActualValues(%d)", message.ItemID)

				err = s.repository.UpdateActualValues(ctx, message.ItemID)
				if err != nil {
					logging.Error(err.Error())
				}
			case "inherited":
				logging.Infof("UpdateInheritedValues(%d)", message.ItemID)

				err = s.repository.UpdateInheritedValues(ctx, message.ItemID)
				if err != nil {
					logging.Error(err.Error())
				}
			default:
				logging.Warnf("unknown UpdateValuesMessage.Type = `%s`", message.Type)
			}

		case <-workerCtx.Done():
			quit = true
		}
	}

	logging.Info("Disconnecting RabbitMQ")

	return nil
}
