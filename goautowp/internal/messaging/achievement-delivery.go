package messaging

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/jobqueue"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/util"
	"github.com/doug-martin/goqu/v9"
	amqp "github.com/rabbitmq/amqp091-go"
)

const (
	achievementQueue = "achievement-notifications"
	deliveryTimeout  = 30 * time.Second
	notificationPoll = 5 * time.Second
)

var (
	errInvalidNotification = errors.New("invalid achievement notification")
	errNotificationFailed  = errors.New("notification failed")
)

type AchievementDelivery func(context.Context, int64, int64, string) error

func (s *Repository) RunAchievementDelivery(
	ctx context.Context,
	broker string,
	publish bool,
	notify AchievementDelivery,
) {
	for ctx.Err() == nil {
		err := s.connectDelivery(ctx, broker, publish, notify)
		if ctx.Err() != nil {
			break
		}

		logging.Errorf("achievement notifications disconnected (publisher=%t): %v", publish, err)

		select {
		case <-ctx.Done():
			return
		case <-time.After(notificationPoll):
		}
	}
}

func (s *Repository) connectDelivery(
	ctx context.Context,
	broker string,
	publish bool,
	notify AchievementDelivery,
) error {
	conn, err := util.DialRabbitMQ(ctx, broker)
	if err != nil {
		return fmt.Errorf("dial achievement notifications: %w", err)
	}
	defer util.Close(conn)

	if !publish {
		return errutil.Wrap(
			jobqueue.Consume(ctx, conn, achievementQueue, 0, s.achievementHandler(notify)),
			"consume achievement notifications",
		)
	}

	sender, err := jobqueue.NewPublisher(conn, achievementQueue)
	if err != nil {
		return fmt.Errorf("open achievement publisher: %w", err)
	}
	defer util.Close(sender)

	for ctx.Err() == nil {
		sent, err := s.publishAchievement(ctx, sender.Publish)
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

func (s *Repository) publishAchievement(
	ctx context.Context,
	publish func(context.Context, []byte) error,
) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin notification publish: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var id int64

	table := schema.AchievementNotificationTable
	key := schema.AchievementNotificationMessage

	found, err := tx.From(table).Select(key).Where(schema.AchievementNotificationPublished.IsFalse()).
		Order(key.Asc()).Limit(1).ForUpdate(goqu.SkipLocked).ScanValContext(ctx, &id)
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
		Set(goqu.Record{schema.AchievementNotificationPublishedColName: true}).
		Where(key.Eq(id)).
		Executor().
		ExecContext(ctx)
	if err != nil {
		return false, fmt.Errorf("mark notification published: %w", err)
	}

	return true, errutil.Wrap(tx.Commit(), "commit notification publish")
}

func (s *Repository) achievementHandler(notify AchievementDelivery) jobqueue.Handler {
	const attempts = 3

	return func(ctx context.Context, msg amqp.Delivery) error {
		var err error

		for attempt := range attempts {
			if attempt > 0 {
				select {
				case <-ctx.Done():
					return fmt.Errorf("retry canceled: %w", ctx.Err())
				case <-time.After(time.Second * time.Duration(attempt)):
				}
			}

			err = s.deliverAchievement(ctx, msg, notify)
			if err == nil || errors.Is(err, errInvalidNotification) || ctx.Err() != nil {
				return err
			}
		}

		return err
	}
}

func (s *Repository) deliverAchievement(ctx context.Context, msg amqp.Delivery, notify AchievementDelivery) error {
	var id int64
	if json.Unmarshal(msg.Body, &id) != nil || id <= 0 {
		return errInvalidNotification
	}

	// The callback reads Telegram subscriptions from the same pool. Release the
	// database connection before delivery, including when the pool has a single slot.
	expires, err := s.claimDelivery(ctx, id)
	if err != nil || expires.IsZero() {
		return err
	}

	owned := goqu.And(schema.AchievementNotificationMessage.Eq(id), schema.AchievementNotificationLease.Eq(expires))

	sendCtx, cancel := context.WithTimeout(ctx, deliveryTimeout)
	defer cancel()

	var row schema.PersonalMessageRow

	found, err := s.db.From(schema.PersonalMessageTable).
		Select(schema.PersonalMessageTableToUserIDCol, schema.PersonalMessageTableContentsCol).
		Where(schema.PersonalMessageTableIDCol.Eq(id), schema.PersonalMessageTableDeletedByToCol.IsFalse()).
		ScanStructContext(sendCtx, &row)
	if err != nil {
		return fmt.Errorf("read achievement message: %w", err)
	}

	if found {
		if err := notify(sendCtx, id, row.ToUserID, row.Contents); err != nil {
			// Telegram transport errors may contain the bot token. The lease
			// expires automatically if this process stops before releasing it.
			_, releaseErr := s.db.Update(schema.AchievementNotificationTable).
				Set(goqu.Record{schema.AchievementNotificationLeaseColName: nil}).
				Where(owned).Executor().ExecContext(ctx)
			if releaseErr != nil {
				return fmt.Errorf("release achievement delivery: %w", releaseErr)
			}

			return fmt.Errorf("deliver achievement notification %d (%T): %w", id, err, errNotificationFailed)
		}
	}

	_, err = s.db.Delete(schema.AchievementNotificationTable).Where(owned).Executor().ExecContext(ctx)

	return errutil.Wrap(err, "remove delivered notification")
}

func (s *Repository) claimDelivery(ctx context.Context, id int64) (time.Time, error) {
	table := schema.AchievementNotificationTable
	key := schema.AchievementNotificationMessage
	lease := schema.AchievementNotificationLease

	for {
		var expires time.Time

		found, err := s.db.Update(table).
			Set(goqu.Record{schema.AchievementNotificationLeaseColName: goqu.L("CURRENT_TIMESTAMP + INTERVAL '1 minute'")}).
			Where(key.Eq(id), goqu.Or(lease.IsNull(), lease.Lt(schema.Now()))).
			Returning(lease).
			Executor().
			ScanValContext(ctx, &expires)
		if err != nil {
			return time.Time{}, fmt.Errorf("claim achievement delivery: %w", err)
		}

		if found {
			return expires, nil
		}

		exists, err := s.db.From(table).Where(key.Eq(id)).CountContext(ctx)
		if err != nil {
			return time.Time{}, fmt.Errorf("check pending delivery: %w", err)
		}

		if exists == 0 {
			return time.Time{}, nil
		}

		select {
		case <-ctx.Done():
			return time.Time{}, fmt.Errorf("wait for notification lease: %w", ctx.Err())
		case <-time.After(notificationPoll):
		}
	}
}
