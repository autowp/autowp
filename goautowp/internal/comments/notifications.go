package comments

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/jobqueue"
	"github.com/autowp/goautowp/internal/messaging"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	amqp "github.com/rabbitmq/amqp091-go"
)

var errInvalidNotification = errors.New("invalid comment notification")

// Snapshot recipients in the comment transaction. A direct reply takes
// precedence over the subscription, even if an earlier alert was sent.
func queueNotifications(ctx context.Context, tx *goqu.TxDatabase, id int64, opts AddOptions) error {
	_, err := tx.Insert(schema.CommentNotification).
		Cols(schema.CommentNotificationID.GetCol()).
		Vals(goqu.Vals{id}).
		Executor().
		ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("queue comment: %w", err)
	}

	parent := tx.From(schema.CommentMessageTable).
		Select(schema.CommentMessageTableAuthorIDCol).
		Where(schema.CommentMessageTableIDCol.Eq(opts.ParentID))
	subs := tx.From(schema.CommentTopicSubscribeTable).Select(schema.CommentTopicSubscribeTableUserIDCol).Where(
		schema.CommentTopicSubscribeTableTypeIDCol.Eq(opts.TypeID),
		schema.CommentTopicSubscribeTableItemIDCol.Eq(opts.ItemID),
		schema.CommentTopicSubscribeTableSentCol.IsFalse())
	user := schema.UserTableIDCol
	targets := tx.From(schema.UserTable).Select(goqu.V(id), user, goqu.COALESCE(user.Eq(parent), false)).
		Where(user.In(subs.Union(parent)), user.Neq(opts.UserID), schema.UserTableDeletedCol.IsFalse())

	res, err := tx.Insert(schema.CommentNotificationRecipient).
		Cols(schema.CommentRecipientComment.GetCol(), schema.CommentRecipientUser.GetCol(),
			schema.CommentRecipientReply.GetCol()).
		FromQuery(targets).
		Executor().
		ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("snapshot notification recipients: %w", err)
	}

	count, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("count recipients: %w", err)
	}

	if count == 0 {
		_, err = tx.Delete(schema.CommentNotification).
			Where(schema.CommentNotificationID.Eq(id)).
			Executor().
			ExecContext(ctx)
	}

	return errutil.Wrap(err, "discard empty notification")
}

func (s *Repository) RunNotifications(ctx context.Context, broker string, publish bool) {
	s.notificationOutbox().Run(ctx, broker, publish, s.handleNotification)
}

func (s *Repository) notificationOutbox() jobqueue.Outbox {
	return jobqueue.Outbox{
		DB:            s.db,
		Table:         schema.CommentNotification,
		Key:           schema.CommentNotificationID,
		Queue:         "comment-notifications",
		PublishedName: schema.CommentNotificationPublishedName,
		LeaseName:     schema.CommentNotificationLeaseName,
	}
}

func (s *Repository) handleNotification(ctx context.Context, msg amqp.Delivery) error {
	var id int64
	if json.Unmarshal(msg.Body, &id) != nil || id <= 0 {
		return errInvalidNotification
	}

	sendCtx, cancel := context.WithTimeout(ctx, commentFollowupTimeout)
	defer cancel()

	err := s.DeliverNotifications(sendCtx, id)
	if err == nil {
		return nil
	}

	const maxAttempts = 5

	table := schema.CommentNotification
	attempts := table.Col(schema.CommentNotificationAttemptsName)

	var next int

	found, retryErr := s.db.Update(table).Set(goqu.Record{
		schema.CommentNotificationAttemptsName:  goqu.L("? + 1", attempts),
		schema.CommentNotificationPublishedName: false,
		schema.CommentNotificationLeaseName:     time.Now().Add(time.Minute),
	}).Where(schema.CommentNotificationID.Eq(id), attempts.Lt(maxAttempts)).
		Returning(attempts).Executor().ScanValContext(ctx, &next)
	if retryErr != nil {
		return fmt.Errorf("%w: %w", jobqueue.ErrRetryDelivery, retryErr)
	}

	if !found {
		return err
	}

	return nil
}

type notification struct {
	schema.CommentMessageRow

	Identity sql.NullString `db:"identity"`
	Path     string         `db:"-"`
}

type recipient struct {
	ID       int64  `db:"user_id"`
	Language string `db:"language"`
	Reply    bool   `db:"reply"`
}

// DeliverNotifications commits each recipient separately. A redelivery sees
// only recipients whose message and subscription update did not commit.
func (s *Repository) DeliverNotifications(ctx context.Context, id int64) error {
	var post notification

	found, err := s.db.From(schema.CommentNotification).
		Join(schema.CommentMessageTable, goqu.On(schema.CommentMessageTableIDCol.Eq(schema.CommentNotificationID))).
		Join(schema.UserTable, goqu.On(schema.UserTableIDCol.Eq(schema.CommentMessageTableAuthorIDCol))).
		Select(schema.CommentMessageTableIDCol, schema.CommentMessageTableTypeIDCol,
			schema.CommentMessageTableItemIDCol, schema.CommentMessageTableAuthorIDCol, schema.UserTableIdentityCol).
		Where(schema.CommentNotificationID.Eq(id), schema.CommentMessageTableDeletedCol.IsFalse(),
			schema.UserTableDeletedCol.IsFalse()).
		ScanStructContext(ctx, &post)
	if err != nil {
		return fmt.Errorf("read notification: %w", err)
	}

	if found {
		if err := s.sendNotifications(ctx, &post); err != nil {
			return err
		}
	}

	_, err = s.db.Delete(schema.CommentNotification).
		Where(schema.CommentNotificationID.Eq(id)).
		Executor().
		ExecContext(ctx)

	return errutil.Wrap(err, "finish comment notifications")
}

func (s *Repository) sendNotifications(ctx context.Context, post *notification) error {
	var recipients []recipient

	err := s.db.From(schema.CommentNotificationRecipient).
		Join(schema.UserTable, goqu.On(schema.UserTableIDCol.Eq(schema.CommentRecipientUser))).
		LeftJoin(schema.UserUserPreferencesTable, goqu.On(
			schema.UserUserPreferencesTableUserIDCol.Eq(schema.CommentRecipientUser),
			schema.UserUserPreferencesTableToUserIDCol.Eq(post.AuthorID.Int64))).
		Select(schema.CommentRecipientUser, schema.CommentRecipientReply, schema.UserTableLanguageCol).
		Where(schema.CommentRecipientComment.Eq(post.ID), schema.UserTableDeletedCol.IsFalse(),
			schema.UserUserPreferencesTableBlacklistCol.IsNotTrue(), schema.UserUserPreferencesTableDCNCol.IsNotTrue()).
		Order(schema.CommentRecipientUser.Asc()).ScanStructsContext(ctx, &recipients)
	if err != nil {
		return fmt.Errorf("load recipients: %w", err)
	}

	if len(recipients) == 0 {
		return nil
	}

	route, err := s.MessageRowRoute(ctx, post.TypeID, post.ItemID, post.ID)
	if err != nil {
		return err
	}

	post.Path = strings.Join(route, "/")

	var failures []error

	for _, target := range recipients {
		if ctx.Err() != nil {
			return fmt.Errorf("interrupt notifications: %w", ctx.Err())
		}

		if err := s.sendNotification(ctx, post, target); err != nil {
			failures = append(failures, err)
		}
	}

	return errors.Join(failures...)
}

func (s *Repository) sendNotification(ctx context.Context, post *notification, target recipient) error {
	var notify func()

	err := s.withCommentTx(ctx, func(tx *goqu.TxDatabase) error {
		var claimed int64

		found, err := tx.Delete(schema.CommentNotificationRecipient).
			Where(schema.CommentRecipientComment.Eq(post.ID), schema.CommentRecipientUser.Eq(target.ID)).
			Returning(schema.CommentRecipientUser).
			Executor().
			ScanValContext(ctx, &claimed)
		if err != nil {
			return fmt.Errorf("claim recipient: %w", err)
		}

		if !found {
			return nil
		}

		changed, err := tx.Update(schema.CommentTopicSubscribeTable).
			Set(goqu.Record{schema.CommentTopicSubscribeTableSentColName: true}).
			Where(
				schema.CommentTopicSubscribeTableTypeIDCol.Eq(post.TypeID),
				schema.CommentTopicSubscribeTableItemIDCol.Eq(post.ItemID),
				schema.CommentTopicSubscribeTableUserIDCol.Eq(target.ID),
				schema.CommentTopicSubscribeTableSentCol.IsFalse()).
			Returning(schema.CommentTopicSubscribeTableUserIDCol).
			Executor().
			ScanValContext(ctx, &claimed)
		if err != nil {
			return fmt.Errorf("claim subscription: %w", err)
		}

		if !changed && !target.Reply {
			return nil
		}

		notify, err = s.storeNotification(ctx, tx, post, target)
		if errors.Is(err, messaging.ErrParticipantNotFound) {
			return nil
		}

		return err
	})
	if err == nil && notify != nil {
		notify()
	}

	return err
}

func (s *Repository) storeNotification(
	ctx context.Context,
	tx *goqu.TxDatabase,
	post *notification,
	target recipient,
) (func(), error) {
	author, err := s.userURL(post.AuthorID.Int64, &post.Identity.String, target.Language)
	if err != nil {
		return nil, err
	}

	uri, err := s.hostManager.URIByLanguage(target.Language)
	if err != nil {
		return nil, fmt.Errorf("notification host: %w", err)
	}

	uri.Path = post.Path
	uri.Fragment = "msg" + strconv.FormatInt(post.ID, 10)

	key := "pm/user-%s-post-new-message-%s"
	if target.Reply {
		key = "pm/user-%s-replies-to-you-%s"
	}

	notify, err := s.messageRepository.StoreTemplateTx(
		ctx,
		tx,
		target.ID,
		target.Language,
		key,
		map[string]any{"Name": author, "Message": uri.String()},
	)

	return notify, errutil.Wrap(err, "store comment notification")
}
