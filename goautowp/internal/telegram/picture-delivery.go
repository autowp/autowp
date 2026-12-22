package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/frontend"
	"github.com/autowp/goautowp/internal/jobqueue"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	amqp "github.com/rabbitmq/amqp091-go"
)

func (s *Service) enqueuePicture(ctx context.Context, recipients *goqu.SelectDataset, identity string) error {
	_, err := s.db.Insert(schema.TelegramPictureDelivery).
		Cols(
			schema.TelegramPictureDeliveryChat.GetCol(), schema.TelegramPictureDeliveryLanguage.GetCol(),
			schema.TelegramPictureDeliveryIdentity.GetCol(),
		).
		FromQuery(recipients.SelectAppend(goqu.V(identity))).Executor().ExecContext(ctx)

	return errutil.Wrap(err, "enqueue picture recipients")
}

func (s *Service) RunPictureDelivery(ctx context.Context, broker string, publish bool) {
	outbox := jobqueue.Outbox{
		DB:            s.db,
		Table:         schema.TelegramPictureDelivery,
		Key:           schema.TelegramPictureDeliveryID,
		Queue:         "telegram-picture-notifications",
		PublishedName: schema.TelegramPictureDeliveryPublishedName, LeaseName: schema.TelegramPictureDeliveryLeaseName,
	}
	outbox.Run(ctx, broker, publish, s.deliverPicture)
}

var errInvalidPictureJob = errors.New("invalid picture delivery ID")

func (s *Service) deliverPicture(ctx context.Context, msg amqp.Delivery) error {
	var id int64
	if json.Unmarshal(msg.Body, &id) != nil || id <= 0 {
		return errInvalidPictureJob
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin picture delivery: %w", err)
	}

	defer func() { _ = tx.Rollback() }()

	var recipient struct {
		Chat     int64  `db:"chat_id"`
		Language string `db:"language"`
		Identity string `db:"picture_identity"`
	}

	table := schema.TelegramPictureDelivery
	key := schema.TelegramPictureDeliveryID.Eq(id)

	found, err := tx.From(table).
		Select(
			schema.TelegramPictureDeliveryChat, schema.TelegramPictureDeliveryLanguage, schema.TelegramPictureDeliveryIdentity,
		).
		Where(
			key, goqu.Or(schema.TelegramPictureDeliveryLease.IsNull(), schema.TelegramPictureDeliveryLease.Lte(schema.Now())),
		).
		ForUpdate(goqu.Wait).
		ScanStructContext(ctx, &recipient)
	if err != nil {
		return fmt.Errorf("read picture delivery: %w", err)
	}

	if !found {
		return nil
	}

	uri, err := s.chatURI(recipient.Language)
	if err != nil {
		return err
	}

	sendCtx, cancel := context.WithTimeout(ctx, telegramTimeout)
	err = s.sendToChat(sendCtx, frontend.PictureURL(uri, recipient.Identity), recipient.Chat)

	cancel()

	if ctx.Err() != nil {
		return fmt.Errorf("picture delivery stopped: %w", ctx.Err())
	}

	switch {
	case errors.Is(err, errBlockedChat):
		if err := unsubscribeChatTx(ctx, tx, recipient.Chat); err != nil {
			return err
		}
	case errors.Is(err, errTelegramRejected):
		return err
	case err != nil:
		until := time.Now().Add(time.Minute)
		if delay, ok := errors.AsType[*jobqueue.RetryAfterError](err); ok {
			until = delay.Until
		}

		_, err = tx.Update(table).
			Set(goqu.Record{schema.TelegramPictureDeliveryPublishedName: false, schema.TelegramPictureDeliveryLeaseName: until}).
			Where(key).
			Executor().
			ExecContext(ctx)
		if err != nil {
			return fmt.Errorf("reschedule picture delivery: %w", err)
		}

		return errutil.Wrap(tx.Commit(), "commit deferred picture delivery")
	}

	_, err = tx.Delete(table).Where(key).Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("remove delivered picture: %w", err)
	}

	return errutil.Wrap(tx.Commit(), "commit picture delivery")
}
