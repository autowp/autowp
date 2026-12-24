package items

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/autowp/goautowp/internal/dbtx"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/jobqueue"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/messaging"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	amqp "github.com/rabbitmq/amqp091-go"
)

type NotificationDelivery struct {
	Repository *Repository
	Messages   *messaging.Repository
	Render     func(context.Context, NotificationRow, Notification, string) (string, error)
}

const maxAttempts = 5

var (
	errInvalidJob = errors.New("invalid item notification")
	errExhausted  = errors.New("catalogue recipients exhausted retries")
)

func (s NotificationDelivery) RunNotifications(ctx context.Context, broker string, publish bool) {
	outbox := jobqueue.Outbox{
		DB:            s.Repository.db,
		Table:         schema.ItemNotification,
		Key:           schema.ItemNotificationIDCol,
		Queue:         "item-notifications",
		PublishedName: schema.ItemNotificationPublishedColName,
		LeaseName:     schema.ItemNotificationLeaseColName,
	}
	outbox.Run(ctx, broker, publish, s.handleNotification)
}

type NotificationRow struct {
	Editor   int64   `db:"editor_id"`
	Identity *string `db:"identity"`
	Payload  string  `db:"payload"`
}

type target struct {
	ID       int64  `db:"user_id"`
	Language string `db:"language"`
	Attempts int    `db:"attempts"`
}

// DeliverNotifications processes a bounded page, giving new recipients priority over retries.
func (s NotificationDelivery) DeliverNotifications(ctx context.Context, id int64) error {
	const pageSize = 100

	var row NotificationRow

	found, err := s.Repository.db.From(schema.ItemNotification).
		Join(schema.UserTable, goqu.On(schema.UserTableIDCol.Eq(schema.ItemNotificationEditorCol))).
		Select(schema.ItemNotificationEditorCol, schema.UserTableIdentityCol, schema.ItemNotificationPayloadCol).
		Where(schema.ItemNotificationIDCol.Eq(id)).
		ScanStructContext(ctx, &row)
	if err != nil {
		return fmt.Errorf("read catalogue notification: %w", err)
	}

	if !found {
		return nil
	}

	var payload notificationPayload
	if json.Unmarshal([]byte(row.Payload), &payload) != nil || payload.Item == nil {
		return errInvalidJob
	}

	event := payload.event()

	var targets []target

	err = s.Repository.db.From(schema.ItemRecipient).
		Join(schema.UserTable, goqu.On(schema.UserTableIDCol.Eq(schema.ItemRecipientUserCol))).
		Select(schema.ItemRecipientUserCol, schema.UserTableLanguageCol, schema.ItemRecipientAttemptsCol).
		Where(schema.ItemRecipientEventCol.Eq(id), schema.ItemRecipientAttemptsCol.Lt(maxAttempts)).
		Order(schema.ItemRecipientAttemptsCol.Asc(), schema.ItemRecipientUserCol.Asc()).
		Limit(pageSize).
		ScanStructsContext(ctx, &targets)
	if err != nil {
		return fmt.Errorf("read catalogue recipients: %w", err)
	}

	texts := make(map[string]string)

	render := func(ctx context.Context, lang string) (string, error) {
		if cached, ok := texts[lang]; ok {
			return cached, nil
		}

		text, err := s.Render(ctx, row, event, lang)
		if err == nil {
			texts[lang] = text
		}

		return text, err
	}
	for _, recipient := range targets {
		if err := s.deliverOne(ctx, id, recipient, render); err != nil {
			return err
		}
	}

	return s.finishNotification(ctx, id)
}

func (s NotificationDelivery) handleNotification(ctx context.Context, msg amqp.Delivery) error {
	var id int64
	if json.Unmarshal(msg.Body, &id) != nil || id <= 0 {
		return errInvalidJob
	}

	const timeout = 30 * time.Second

	deadline, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	err := s.DeliverNotifications(deadline, id)
	if err == nil || errors.Is(err, errExhausted) || errors.Is(err, errInvalidJob) {
		return err
	}

	return errors.Join(jobqueue.ErrRetryDelivery, err)
}

func (s NotificationDelivery) deliverOne(
	ctx context.Context,
	id int64,
	recipient target,
	render func(context.Context, string) (string, error),
) error {
	const timeout = 5 * time.Second

	sendCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	text, err := render(sendCtx, recipient.Language)
	if err == nil {
		err = s.storeNotification(sendCtx, id, recipient.ID, text)
	}

	if err == nil {
		return nil
	}

	logging.Warnf("catalogue notification %d user %d attempt %d: %s", id, recipient.ID, recipient.Attempts+1, err)
	_, err = s.Repository.db.Update(schema.ItemRecipient).
		Set(goqu.Record{schema.ItemRecipientAttemptsColName: recipient.Attempts + 1}).
		Where(
			schema.ItemRecipientEventCol.Eq(id),
			schema.ItemRecipientUserCol.Eq(recipient.ID),
			schema.ItemRecipientAttemptsCol.Eq(recipient.Attempts),
		).
		Executor().
		ExecContext(ctx)

	return errutil.Wrap(err, "record catalogue retry")
}

func (s NotificationDelivery) storeNotification(ctx context.Context, id, user int64, text string) error {
	var notify func()

	err := dbtx.Within(ctx, s.Repository.db, func(tx *goqu.TxDatabase) error {
		var claimed int64

		found, err := tx.Delete(schema.ItemRecipient).
			Where(schema.ItemRecipientEventCol.Eq(id), schema.ItemRecipientUserCol.Eq(user)).
			Returning(schema.ItemRecipientUserCol).
			Executor().
			ScanValContext(ctx, &claimed)
		if err != nil {
			return fmt.Errorf("claim catalogue recipient: %w", err)
		}

		if !found {
			return nil
		}

		notify, err = s.Messages.StoreNotificationTx(ctx, tx, user, text)
		if errors.Is(err, messaging.ErrParticipantNotFound) {
			return nil
		}

		return errutil.Wrap(err, "store catalogue message")
	})
	if err == nil && notify != nil {
		notify()
	}

	return errutil.Wrap(err, "deliver catalogue notification")
}

func (s NotificationDelivery) finishNotification(ctx context.Context, id int64) error {
	var attempts int

	found, err := s.Repository.db.From(schema.ItemRecipient).
		Select(schema.ItemRecipientAttemptsCol).
		Where(schema.ItemRecipientEventCol.Eq(id)).
		Order(schema.ItemRecipientAttemptsCol.Asc()).
		Limit(1).
		ScanValContext(ctx, &attempts)
	if err != nil {
		return fmt.Errorf("read remaining catalogue recipients: %w", err)
	}

	if attempts >= maxAttempts {
		return fmt.Errorf("%w: %d", errExhausted, id)
	}

	if !found {
		_, err = s.Repository.db.Delete(schema.ItemNotification).
			Where(schema.ItemNotificationIDCol.Eq(id)).
			Executor().
			ExecContext(ctx)

		return errutil.Wrap(err, "finish catalogue notification")
	}

	var next *time.Time

	if attempts > 0 {
		retry := time.Now().Add(time.Minute)
		next = &retry
	}

	_, err = s.Repository.db.Update(schema.ItemNotification).
		Set(goqu.Record{schema.ItemNotificationPublishedColName: false, schema.ItemNotificationLeaseColName: next}).
		Where(schema.ItemNotificationIDCol.Eq(id)).
		Executor().
		ExecContext(ctx)

	return errutil.Wrap(err, "resume catalogue notification")
}
