package telegram

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/jobqueue"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
	"github.com/lib/pq"
	amqp "github.com/rabbitmq/amqp091-go"
)

var errInvalidDeliveryJob = errors.New("invalid notification delivery ID")

type deliveryJob struct {
	Message int64          `db:"message_id"`
	Chat    int64          `db:"chat_id"`
	Picture sql.NullInt64  `db:"picture_id"`
	Status  sql.NullString `db:"event_status"`
	User    sql.NullInt64  `db:"recipient_user_id"`
	Lease   time.Time      `db:"lease_until"`
}

var errLegacyPictureJob = errors.New("picture delivery has no recorded event or account; review before replay")

// Retry only a database step. Repeating finalization must never repeat the HTTP send.
func retryDeliveryStore(ctx context.Context, action func() error) error {
	const attempts = 3

	var err error

	for attempt := range attempts {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return fmt.Errorf("notification delivery interrupted: %w", ctx.Err())
			case <-time.After(time.Second * time.Duration(attempt)):
			}
		}

		err = action()
		if err == nil || ctx.Err() != nil || !transientDeliveryStoreError(err) {
			return err
		}
	}

	return errors.Join(jobqueue.ErrRetryDelivery, err)
}

func transientDeliveryStoreError(err error) bool {
	if pg, ok := errors.AsType[*pq.Error](err); ok {
		switch pg.Code.Class() {
		case "08", "40", "53", "58":
			return true
		}

		switch pg.Code {
		case "55P03", "57014", "57P01", "57P02", "57P03":
			return true
		}
	}

	_, network := errors.AsType[net.Error](err)

	return network || errors.Is(err, driver.ErrBadConn) || errors.Is(err, sql.ErrConnDone) || errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF)
}

func (s *Service) deliverChat(
	ctx context.Context,
	msg amqp.Delivery,
	outbox jobqueue.Outbox,
	fields []any,
	send func(context.Context, deliveryJob) error,
) error {
	var id int64
	if json.Unmarshal(msg.Body, &id) != nil || id <= 0 {
		return errInvalidDeliveryJob
	}

	const deliveryTimeout = 30 * time.Second
	// Finish the claim, eligibility check and send before the one-minute lease expires.
	work, cancelWork := context.WithTimeout(ctx, deliveryTimeout)
	defer cancelWork()

	var (
		job   deliveryJob
		found bool
	)

	err := retryDeliveryStore(work, func() error {
		var err error

		found, err = s.db.Update(outbox.Table).Set(goqu.Record{
			outbox.PublishedName: false,
			outbox.LeaseName:     goqu.L("CURRENT_TIMESTAMP + INTERVAL '1 minute'"),
		}).Where(outbox.Key.Eq(id), goqu.Or(outbox.Table.Col(outbox.LeaseName).IsNull(),
			outbox.Table.Col(outbox.LeaseName).Lte(schema.Now()))).
			Returning(fields...).
			Executor().ScanStructContext(work, &job)

		return errutil.Wrap(err, "claim notification delivery")
	})
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.Join(jobqueue.ErrRetryDelivery, err)
	}

	if err != nil || !found {
		return err
	}

	sendErr := send(work, job)

	if ctx.Err() != nil && sendErr != nil {
		return fmt.Errorf("notification delivery stopped: %w", ctx.Err())
	}

	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), telegramTimeout)
	defer cancel()

	return retryDeliveryStore(
		finish,
		func() error { return s.finishDelivery(finish, outbox, id, job, sendErr) },
	)
}

func (s *Service) finishDelivery(
	ctx context.Context,
	outbox jobqueue.Outbox,
	id int64,
	job deliveryJob,
	sendErr error,
) error {
	owned := goqu.And(outbox.Key.Eq(id), outbox.Table.Col(outbox.LeaseName).Eq(job.Lease))

	// A webhook or another worker may have moved this picture to a new chat.
	if outbox.Table.GetTable() == schema.TelegramPictureDeliveryTableName {
		owned = goqu.And(owned, schema.TelegramPictureDeliveryChatCol.Eq(job.Chat))
	}

	if sendErr != nil && !errors.Is(sendErr, errBlockedChat) {
		return s.deferDelivery(ctx, outbox, owned, sendErr)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin notification completion: %w", err)
	}

	defer func() { _ = tx.Rollback() }()

	var deleted int64

	found, err := tx.Delete(outbox.Table).Where(owned).Returning(outbox.Key).
		Executor().ScanValContext(ctx, &deleted)
	if err != nil {
		return fmt.Errorf("remove finished notification: %w", err)
	}

	if found && errors.Is(sendErr, errBlockedChat) {
		if err := unsubscribeChatTx(ctx, tx, job.Chat); err != nil {
			return err
		}
	}

	return errutil.Wrap(tx.Commit(), "commit notification delivery")
}

func (s *Service) deferDelivery(
	ctx context.Context,
	outbox jobqueue.Outbox,
	owned exp.Expression,
	sendErr error,
) error {
	parked, until := notificationRetry(sendErr)

	result, err := s.db.Update(outbox.Table).Set(goqu.Record{
		outbox.PublishedName: parked, outbox.LeaseName: until,
	}).Where(owned).Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("record deferred or parked notification: %w", err)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count owned notification updates: %w", err)
	}

	if parked && affected > 0 {
		return sendErr
	}

	return nil
}

func notificationRetry(sendErr error) (bool, *time.Time) {
	if errors.Is(sendErr, errTelegramRejected) || errors.Is(sendErr, errLegacyPictureJob) {
		return true, nil
	}

	if delay, ok := errors.AsType[*jobqueue.RetryAfterError](sendErr); ok {
		return false, &delay.Until
	}

	until := time.Now().Add(time.Minute)

	return false, &until
}
