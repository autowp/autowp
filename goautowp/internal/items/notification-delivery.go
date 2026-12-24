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

const (
	maxAttempts      = 5
	recipientTimeout = 5 * time.Second
)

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
	Rendered string  `db:"rendered"`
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
		Select(schema.ItemNotificationEditorCol,
			schema.UserTableIdentityCol,
			schema.ItemNotificationPayloadCol,
			schema.ItemNotificationRenderedCol).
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

	batch := notificationBatch{id: id, items: event.IDs(), texts: make(map[string]string)}
	if json.Unmarshal([]byte(row.Rendered), &batch.texts) != nil || batch.texts == nil {
		return errInvalidJob
	}

	batch.render = func(ctx context.Context, lang string) (string, error) {
		if cached, ok := batch.texts[lang]; ok {
			return cached, nil
		}

		text, err := s.Render(ctx, row, event, lang)
		if err == nil {
			batch.texts[lang] = text
		}

		return text, err
	}
	defer func() { s.Messages.NotifyRecipients(ctx, batch.sent) }()

	const finishReserve = 2 * time.Second
	for _, recipient := range targets {
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < recipientTimeout+finishReserve {
			break
		}

		if err := s.deliverOne(ctx, &batch, recipient); err != nil {
			return err
		}
	}

	return s.finishNotification(ctx, id, batch.texts)
}

type notificationBatch struct {
	id     int64
	items  []int64
	sent   []int64
	texts  map[string]string
	render func(context.Context, string) (string, error)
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

func (s NotificationDelivery) deliverOne(ctx context.Context, batch *notificationBatch, recipient target) error {
	sendCtx, cancel := context.WithTimeout(ctx, recipientTimeout)
	defer cancel()

	id := batch.id

	sent, err := s.storeNotification(sendCtx, batch, recipient)
	if err == nil {
		if sent {
			batch.sent = append(batch.sent, recipient.ID)
		}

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

func (s NotificationDelivery) storeNotification(
	ctx context.Context,
	batch *notificationBatch,
	recipient target,
) (bool, error) {
	var sent bool

	err := dbtx.Within(ctx, s.Repository.db, func(tx *goqu.TxDatabase) error {
		// Lock one surviving subscription until the message commits. A new subscription
		// to the same item has a different generation and cannot revive an old event.
		active := tx.From(schema.UserItemSubscribeTable).Select(goqu.V(1)).
			Where(schema.UserItemSubscribeTableUserIDCol.Eq(recipient.ID),
				schema.UserItemSubscribeTableItemIDCol.In(batch.items),
				goqu.L("? = ANY(?)", schema.UserItemSubscribeTableGenerationCol, schema.ItemRecipientGenerationsCol)).
			ForKeyShare(goqu.Wait)

		var subscribed bool

		found, err := tx.Delete(schema.ItemRecipient).
			Where(schema.ItemRecipientEventCol.Eq(batch.id), schema.ItemRecipientUserCol.Eq(recipient.ID)).
			Returning(goqu.L("EXISTS ?", active)).Executor().ScanValContext(ctx, &subscribed)
		if err != nil {
			return fmt.Errorf("claim catalogue recipient: %w", err)
		}

		if !found || !subscribed {
			return nil
		}

		text, err := batch.render(ctx, recipient.Language)
		if err != nil {
			return errutil.Wrap(err, "render notification")
		}

		err = s.Messages.StoreNotificationTx(ctx, tx, recipient.ID, text)
		if errors.Is(err, messaging.ErrParticipantNotFound) {
			return nil
		}

		sent = err == nil

		return errutil.Wrap(err, "store catalogue message")
	})

	return sent, errutil.Wrap(err, "deliver catalogue notification")
}

func (s NotificationDelivery) finishNotification(ctx context.Context, id int64, texts map[string]string) error {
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

	data, err := json.Marshal(texts)
	if err != nil {
		return fmt.Errorf("cache notification texts: %w", err)
	}

	_, err = s.Repository.db.Update(schema.ItemNotification).
		Set(goqu.Record{
			schema.ItemNotificationRenderedColName:  string(data),
			schema.ItemNotificationPublishedColName: false,
			schema.ItemNotificationLeaseColName:     next,
		}).
		Where(schema.ItemNotificationIDCol.Eq(id)).
		Executor().
		ExecContext(ctx)

	return errutil.Wrap(err, "resume catalogue notification")
}
