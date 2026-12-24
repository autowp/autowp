package pictures

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/frontend"
	"github.com/autowp/goautowp/internal/hosts"
	"github.com/autowp/goautowp/internal/jobqueue"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/messaging"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	amqp "github.com/rabbitmq/amqp091-go"
)

var errInvalidCopyrightJob = errors.New("invalid copyright notification")

// QueueCopyrights snapshots previous editors before another revision can change the audience.
func (e *Edit) QueueCopyrights(ctx context.Context, pictureID int64, textID int32, editorID int64) error {
	recipients := e.tx.From(schema.TextstorageRevisionTable).
		Select(goqu.V(pictureID), goqu.V(editorID), schema.TextstorageRevisionTableUserIDCol).Distinct().
		Where(schema.TextstorageRevisionTableTextIDCol.Eq(textID),
			schema.TextstorageRevisionTableUserIDCol.Neq(editorID), schema.TextstorageRevisionTableUserIDCol.Gt(0))
	_, err := e.tx.Insert(schema.CopyrightNotification).
		Cols(schema.CopyrightPictureCol.GetCol(), schema.CopyrightEditorCol.GetCol(), schema.CopyrightRecipientCol.GetCol()).
		FromQuery(recipients).Executor().ExecContext(ctx)

	return errutil.Wrap(err, "queue copyright notifications")
}

type CopyrightDelivery struct {
	Pictures *Repository
	Hosts    *hosts.Manager
	Messages *messaging.Repository
}

func (d CopyrightDelivery) Run(ctx context.Context, broker string, publish bool) {
	outbox := jobqueue.Outbox{
		DB:            d.Pictures.db,
		Table:         schema.CopyrightNotification,
		Key:           schema.CopyrightNotificationIDCol,
		Queue:         "picture-copyright-notifications",
		PublishedName: schema.CopyrightPublishedColName,
		LeaseName:     schema.CopyrightLeaseColName,
	}
	outbox.Run(ctx, broker, publish, d.handle)
}

type copyrightTarget struct {
	Recipient int64   `db:"recipient_id"`
	Editor    int64   `db:"editor_id"`
	Picture   string  `db:"picture_identity"`
	Identity  *string `db:"editor_identity"`
	Language  string  `db:"language"`
}

// Deliver removes the job in the same transaction as the message so redelivery is safe.
func (d CopyrightDelivery) Deliver(ctx context.Context, id int64) error {
	tx, err := d.Pictures.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin copyright delivery: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	editor := schema.UserTable.As("editor")

	var target copyrightTarget

	found, err := tx.From(schema.CopyrightNotification).
		Join(schema.PictureTable, goqu.On(schema.PictureTableIDCol.Eq(schema.CopyrightPictureCol))).
		Join(schema.UserTable, goqu.On(schema.UserTableIDCol.Eq(schema.CopyrightRecipientCol))).
		Join(editor, goqu.On(editor.Col(schema.UserTableIDColName).Eq(schema.CopyrightEditorCol))).
		Select(schema.CopyrightRecipientCol, schema.CopyrightEditorCol, schema.UserTableLanguageCol,
			schema.PictureTableIdentityCol.As("picture_identity"),
			editor.Col(schema.UserTableIdentityColName).As("editor_identity")).
		Where(schema.CopyrightNotificationIDCol.Eq(id), schema.UserTableDeletedCol.IsFalse()).
		ForUpdate(goqu.Wait, schema.CopyrightNotification).ScanStructContext(ctx, &target)
	if err != nil {
		return fmt.Errorf("read copyright notification: %w", err)
	}

	var notify func()
	if found {
		notify, err = d.store(ctx, tx, target)
		if err != nil && !errors.Is(err, messaging.ErrParticipantNotFound) {
			return err
		}
	}

	_, err = tx.Delete(schema.CopyrightNotification).
		Where(schema.CopyrightNotificationIDCol.Eq(id)).
		Executor().
		ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("delete copyright notification: %w", err)
	}

	if err = tx.Commit(); err != nil {
		return fmt.Errorf("commit copyright notification: %w", err)
	}

	if notify != nil {
		notify()
	}

	return nil
}

func (d CopyrightDelivery) handle(ctx context.Context, msg amqp.Delivery) error {
	const maxRetries = 5

	var id int64
	if json.Unmarshal(msg.Body, &id) != nil || id <= 0 {
		return errInvalidCopyrightJob
	}

	sendCtx, cancel := context.WithTimeout(ctx, pictureWriteTimeout)
	defer cancel()

	err := d.Deliver(sendCtx, id)
	if err == nil {
		return nil
	}

	var attempt int

	found, retryErr := d.Pictures.db.Update(schema.CopyrightNotification).
		Set(goqu.Record{
			schema.CopyrightPublishedColName: false, schema.CopyrightLeaseColName: time.Now().Add(time.Minute),
			schema.CopyrightAttemptsColName: goqu.L("? + 1", schema.CopyrightAttemptsCol),
		}).
		Where(schema.CopyrightNotificationIDCol.Eq(id), schema.CopyrightAttemptsCol.Lt(maxRetries)).
		Returning(schema.CopyrightAttemptsCol).Executor().ScanValContext(ctx, &attempt)
	if retryErr != nil {
		return fmt.Errorf("%w: %w", jobqueue.ErrRetryDelivery, retryErr)
	}

	if !found {
		return err
	}

	logging.Errorf("retry copyright notification %d attempt %d: %s", id, attempt, err)

	return nil
}

func (d CopyrightDelivery) store(ctx context.Context, tx *goqu.TxDatabase, target copyrightTarget) (func(), error) {
	uri, err := d.Hosts.URIByLanguage(target.Language)
	if err != nil {
		return nil, fmt.Errorf("copyright notification host: %w", err)
	}

	editorURL := frontend.UserURL(uri, target.Editor, target.Identity)
	notify, err := d.Messages.StoreTemplateTx(ctx, tx, target.Recipient, target.Language,
		"pm/user-%s-edited-picture-copyrights-%s-%s", map[string]any{
			"User": editorURL, "PictureURL": frontend.PictureURL(uri, target.Picture),
		})

	return notify, errutil.Wrap(err, "store copyright notification")
}
