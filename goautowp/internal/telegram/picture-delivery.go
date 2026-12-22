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
	"github.com/autowp/goautowp/internal/frontend"
	"github.com/autowp/goautowp/internal/jobqueue"
	"github.com/autowp/goautowp/internal/pictures"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	"github.com/lib/pq"
	amqp "github.com/rabbitmq/amqp091-go"
)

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

type pictureJob struct {
	Chat    int64          `db:"chat_id"`
	Picture sql.NullInt64  `db:"picture_id"`
	Status  sql.NullString `db:"event_status"`
	User    sql.NullInt64  `db:"recipient_user_id"`
	Lease   time.Time      `db:"lease_until"`
}

var errLegacyPictureJob = errors.New("picture delivery has no recorded event or account; review before replay")

// Retry only a database step. Repeating finalization must never repeat the HTTP send.
func retryPictureStore(ctx context.Context, action func() error) error {
	const attempts = 3

	var err error

	for attempt := range attempts {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return fmt.Errorf("picture delivery interrupted: %w", ctx.Err())
			case <-time.After(time.Second * time.Duration(attempt)):
			}
		}

		err = action()
		if err == nil || ctx.Err() != nil || !transientPictureStoreError(err) {
			return err
		}
	}

	return errors.Join(jobqueue.ErrRetryDelivery, err)
}

func transientPictureStoreError(err error) bool {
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

func (s *Service) deliverPicture(ctx context.Context, msg amqp.Delivery) error {
	var id int64
	if json.Unmarshal(msg.Body, &id) != nil || id <= 0 {
		return errInvalidPictureJob
	}

	const deliveryTimeout = 30 * time.Second
	// Finish the claim, eligibility check and send before the one-minute lease expires.
	work, cancelWork := context.WithTimeout(ctx, deliveryTimeout)
	defer cancelWork()

	var (
		job   pictureJob
		found bool
	)

	err := retryPictureStore(work, func() error {
		var err error

		found, err = s.db.Update(schema.TelegramPictureDelivery).Set(goqu.Record{
			schema.TelegramPictureDeliveryPublishedName: false,
			schema.TelegramPictureDeliveryLeaseName:     goqu.L("CURRENT_TIMESTAMP + INTERVAL '1 minute'"),
		}).Where(schema.TelegramPictureDeliveryID.Eq(id), goqu.Or(schema.TelegramPictureDeliveryLease.IsNull(),
			schema.TelegramPictureDeliveryLease.Lte(schema.Now()))).
			Returning(schema.TelegramPictureDeliveryChat, schema.TelegramPictureDeliveryPicture,
				schema.TelegramPictureDeliveryStatus, schema.TelegramPictureDeliveryUser, schema.TelegramPictureDeliveryLease).
			Executor().ScanStructContext(work, &job)

		return errutil.Wrap(err, "claim picture delivery")
	})
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.Join(jobqueue.ErrRetryDelivery, err)
	}

	if err != nil || !found {
		return err
	}

	sendErr := s.sendPictureJob(work, job)

	if ctx.Err() != nil && sendErr != nil {
		return fmt.Errorf("picture delivery stopped: %w", ctx.Err())
	}

	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), telegramTimeout)
	defer cancel()

	if err := retryPictureStore(
		finish,
		func() error { return s.finishPictureJob(finish, id, job, sendErr) },
	); err != nil {
		return err
	}

	if errors.Is(sendErr, errTelegramRejected) || errors.Is(sendErr, errLegacyPictureJob) {
		return sendErr
	}

	return nil
}

func (s *Service) sendPictureJob(ctx context.Context, job pictureJob) error {
	status := schema.PictureStatus(job.Status.String)
	if !job.Picture.Valid || (status != schema.PictureStatusInbox && status != schema.PictureStatusAccepted) {
		return errLegacyPictureJob
	}

	recipients := pictures.PictureNotificationRecipients(s.db, job.Picture.Int64, status).
		Where(schema.TelegramBrandTableChatIDCol.Eq(job.Chat)).
		Select(schema.PictureTableIdentityCol, goqu.COALESCE(schema.UserTableLanguageCol, "").As("language"))
	if status == schema.PictureStatusInbox {
		if !job.User.Valid {
			return errLegacyPictureJob
		}

		recipients = recipients.Where(schema.TelegramChatTableUserIDCol.Eq(job.User.Int64))
	}

	var (
		target struct {
			Identity string `db:"identity"`
			Language string `db:"language"`
		}
		found bool
	)

	err := retryPictureStore(ctx, func() error {
		var err error

		found, err = recipients.Executor().ScanStructContext(ctx, &target)

		return errutil.Wrap(err, "check current picture subscription")
	})
	if err != nil || !found {
		return err
	}

	uri, err := s.chatURI(target.Language)
	if err != nil {
		return err
	}

	sendCtx, cancel := context.WithTimeout(ctx, telegramTimeout)
	defer cancel()

	return s.sendToChat(sendCtx, frontend.PictureURL(uri, target.Identity), job.Chat)
}

func (s *Service) finishPictureJob(ctx context.Context, id int64, job pictureJob, sendErr error) error {
	owned := goqu.And(schema.TelegramPictureDeliveryID.Eq(id), schema.TelegramPictureDeliveryLease.Eq(job.Lease))

	if sendErr != nil && !errors.Is(sendErr, errBlockedChat) {
		var until any = time.Now().Add(time.Minute)

		parked := errors.Is(sendErr, errTelegramRejected) || errors.Is(sendErr, errLegacyPictureJob)
		if parked {
			until = nil
		} else if delay, ok := errors.AsType[*jobqueue.RetryAfterError](sendErr); ok {
			until = delay.Until
		}

		_, err := s.db.Update(schema.TelegramPictureDelivery).Set(goqu.Record{
			schema.TelegramPictureDeliveryPublishedName: parked, schema.TelegramPictureDeliveryLeaseName: until,
		}).Where(owned).Executor().ExecContext(ctx)

		return errutil.Wrap(err, "record deferred or parked picture delivery")
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin picture delivery completion: %w", err)
	}

	defer func() { _ = tx.Rollback() }()

	var deleted int64

	found, err := tx.Delete(schema.TelegramPictureDelivery).Where(owned).Returning(schema.TelegramPictureDeliveryID).
		Executor().ScanValContext(ctx, &deleted)
	if err != nil {
		return fmt.Errorf("remove finished picture job: %w", err)
	}

	if found && errors.Is(sendErr, errBlockedChat) {
		if err := unsubscribeChatTx(ctx, tx, job.Chat); err != nil {
			return err
		}
	}

	return errutil.Wrap(tx.Commit(), "commit picture delivery")
}
