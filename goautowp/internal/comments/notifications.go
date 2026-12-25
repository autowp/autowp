package comments

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/jobqueue"
	"github.com/autowp/goautowp/internal/messaging"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/util"
	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
	"github.com/lib/pq"
	amqp "github.com/rabbitmq/amqp091-go"
)

const (
	maxNotificationRetries = 5
	errorLogKey            = "error"
	recipientTimeout       = 5 * time.Second
	commentIDLogKey        = "comment_id"
)

var (
	errRecipientsPending   = errors.New("comment recipients pending")
	errRecipientsExhausted = errors.New("comment recipients exhausted retries")
	errInvalidNotification = errors.New("invalid comment notification")
)

// Snapshot recipients in the comment transaction. A direct reply takes
// precedence over the subscription, even if an earlier alert was sent.
func queueNotifications(ctx context.Context, tx *goqu.TxDatabase, id int64, opts AddOptions) error {
	_, err := tx.Insert(schema.CommentNotification).
		Cols(schema.CommentNotificationIDCol.GetCol()).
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
		Cols(schema.CommentRecipientCommentCol.GetCol(), schema.CommentRecipientUserCol.GetCol(),
			schema.CommentRecipientReplyCol.GetCol()).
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
			Where(schema.CommentNotificationIDCol.Eq(id)).
			Executor().
			ExecContext(ctx)
	}

	return errutil.Wrap(err, "discard empty notification")
}

func (s *Repository) RunNotifications(ctx context.Context, broker string, publish bool) {
	s.notificationOutbox().Run(ctx, broker, publish, s.handleNotification)
}

func (s *Repository) RunDeletionNotifications(ctx context.Context, broker string) {
	jobqueue.RunConsumer(ctx, broker, deletionQueue, s.handleDeletion)
}

func (s *Repository) notificationOutbox() jobqueue.Outbox {
	return jobqueue.Outbox{
		DB:            s.db,
		Table:         schema.CommentNotification,
		Key:           schema.CommentNotificationIDCol,
		Queue:         "comment-notifications",
		PublishedName: schema.CommentNotificationPublishedColName,
		LeaseName:     schema.CommentNotificationLeaseColName,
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

	if errors.Is(err, errRecipientsExhausted) {
		return err
	}

	table := schema.CommentNotification
	attempts := table.Col(schema.CommentNotificationAttemptsColName)

	var next int

	// Only failures before recipient processing use the job retry budget.
	updates := goqu.Record{
		schema.CommentNotificationAttemptsColName:  0,
		schema.CommentNotificationPublishedColName: false,
		schema.CommentNotificationLeaseColName:     time.Now().Add(time.Minute),
	}
	retry := s.db.Update(table).Where(schema.CommentNotificationIDCol.Eq(id))

	if !errors.Is(err, errRecipientsPending) {
		updates[schema.CommentNotificationAttemptsColName] = goqu.L(incrementSQL, attempts)
		retry = retry.Where(attempts.Lt(maxNotificationRetries))
	}

	found, retryErr := retry.Set(updates).Returning(attempts).Executor().ScanValContext(ctx, &next)
	if retryErr != nil {
		return fmt.Errorf("%w: %w", jobqueue.ErrRetryDelivery, retryErr)
	}

	if !found {
		return err
	}

	slog.WarnContext(ctx, "retry comment notification", commentIDLogKey, id, "job_failures", next, errorLogKey, err)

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
	Attempts int    `db:"attempts"`
	Reply    bool   `db:"reply"`
}

// DeliverNotifications commits each recipient separately. A redelivery sees
// only recipients whose message and subscription update did not commit.
func (s *Repository) DeliverNotifications(ctx context.Context, id int64) error {
	var post notification

	found, err := s.db.From(schema.CommentNotification).
		Join(schema.CommentMessageTable, goqu.On(schema.CommentMessageTableIDCol.Eq(schema.CommentNotificationIDCol))).
		Join(schema.UserTable, goqu.On(schema.UserTableIDCol.Eq(schema.CommentMessageTableAuthorIDCol))).
		Select(schema.CommentMessageTableIDCol, schema.CommentMessageTableDatetimeCol, schema.CommentMessageTableTypeIDCol,
			schema.CommentMessageTableItemIDCol, schema.CommentMessageTableAuthorIDCol, schema.UserTableIdentityCol).
		Where(schema.CommentNotificationIDCol.Eq(id), schema.CommentMessageTableDeletedCol.IsFalse(),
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
		Where(schema.CommentNotificationIDCol.Eq(id)).
		Executor().
		ExecContext(ctx)

	return errutil.Wrap(err, "finish comment notifications")
}

const recipientBatchSize = 100

func (s *Repository) sendNotifications(ctx context.Context, post *notification) error {
	recipients, err := s.recipientBatch(ctx, post.ID, 0)
	if err != nil || len(recipients) == 0 {
		return err
	}

	route, err := s.MessageRowRoute(ctx, post.TypeID, post.ItemID, post.ID)
	if err != nil {
		return err
	}

	post.Path = strings.Join(route, "/")

	var delivery deliveryProgress
	for {
		if err := s.deliverRecipients(ctx, post, recipients, &delivery); err != nil {
			return err
		}

		if len(recipients) < recipientBatchSize {
			break
		}

		if ctx.Err() != nil {
			return errRecipientsPending
		}

		after := recipients[len(recipients)-1].ID

		recipients, err = s.recipientBatch(ctx, post.ID, after)
		if err != nil {
			return err
		}
	}

	if delivery.pending {
		return errRecipientsPending
	}

	if delivery.exhausted {
		return errRecipientsExhausted
	}

	return nil
}

type deliveryProgress struct{ pending, exhausted bool }

func (s *Repository) recipientBatch(ctx context.Context, id, after int64) ([]recipient, error) {
	var recipients []recipient

	err := s.db.From(schema.CommentNotificationRecipient).
		Join(schema.UserTable, goqu.On(schema.UserTableIDCol.Eq(schema.CommentRecipientUserCol))).
		Select(schema.CommentRecipientUserCol, schema.CommentRecipientAttemptsCol,
			schema.CommentRecipientReplyCol, schema.UserTableLanguageCol).
		Where(schema.CommentRecipientCommentCol.Eq(id), schema.CommentRecipientUserCol.Gt(after),
			schema.UserTableDeletedCol.IsFalse()).
		Order(schema.CommentRecipientUserCol.Asc()).Limit(recipientBatchSize).
		ScanStructsContext(ctx, &recipients)
	if err != nil {
		return nil, fmt.Errorf("load recipients: %w", err)
	}

	return recipients, nil
}

func (s *Repository) deliverRecipients(
	ctx context.Context,
	post *notification,
	recipients []recipient,
	delivery *deliveryProgress,
) error {
	for _, target := range recipients {
		if ctx.Err() != nil {
			return errors.Join(errRecipientsPending, ctx.Err())
		}

		if target.Attempts > maxNotificationRetries {
			delivery.exhausted = true

			continue
		}

		err := s.deliverRecipient(ctx, post, target)
		if err == nil {
			continue
		}

		if ctx.Err() != nil {
			return errors.Join(errRecipientsPending, err)
		}

		attempt, recordErr := s.recordFailure(ctx, post.ID, target)
		if recordErr != nil {
			return recordErr
		}

		slog.WarnContext(
			ctx,
			"comment delivery failed",
			commentIDLogKey,
			post.ID,
			"user_id",
			target.ID,
			"attempt",
			attempt,
			errorLogKey,
			err,
		)

		if attempt > maxNotificationRetries {
			delivery.exhausted = true
		} else {
			delivery.pending = true
		}
	}

	return nil
}

func (s *Repository) recordFailure(ctx context.Context, id int64, target recipient) (int, error) {
	var attempt int

	_, err := s.db.Update(schema.CommentNotificationRecipient).Set(goqu.Record{
		schema.CommentRecipientAttemptsColName: target.Attempts + 1,
	}).Where(schema.CommentRecipientCommentCol.Eq(id), schema.CommentRecipientUserCol.Eq(target.ID),
		schema.CommentRecipientAttemptsCol.Eq(target.Attempts)).
		Returning(schema.CommentRecipientAttemptsCol).Executor().ScanValContext(ctx, &attempt)

	return attempt, errutil.Wrap(err, "record notification failure")
}

func (s *Repository) deliverRecipient(ctx context.Context, post *notification, target recipient) error {
	sendCtx, cancel := context.WithTimeout(ctx, recipientTimeout)
	defer cancel()

	return s.sendNotification(sendCtx, post, target)
}

// Evaluate preferences and the read timestamp when claiming the recipient,
// including direct replies and recipients of a redelivered job.
func shouldNotify(tx *goqu.TxDatabase, post *notification, userID int64) exp.LiteralExpression {
	active := tx.From(schema.CommentMessageTable).Select(goqu.V(1)).
		Where(schema.CommentMessageTableIDCol.Eq(post.ID), schema.CommentMessageTableDeletedCol.IsFalse(),
			schema.CommentMessageTableTypeIDCol.Eq(post.TypeID), schema.CommentMessageTableItemIDCol.Eq(post.ItemID)).
		ForShare(goqu.Wait)
	muted := tx.From(schema.UserUserPreferencesTable).Select(goqu.V(1)).Where(
		schema.UserUserPreferencesTableUserIDCol.Eq(userID),
		schema.UserUserPreferencesTableToUserIDCol.Eq(post.AuthorID.Int64),
		goqu.Or(schema.UserUserPreferencesTableBlacklistCol.IsTrue(), schema.UserUserPreferencesTableDCNCol.IsTrue()))
	read := tx.From(schema.CommentTopicViewTable).Select(goqu.V(1)).Where(
		schema.CommentTopicViewTableUserIDCol.Eq(userID), schema.CommentTopicViewTableTypeIDCol.Eq(post.TypeID),
		schema.CommentTopicViewTableItemIDCol.Eq(post.ItemID),
		schema.CommentTopicViewTableTimestampCol.Gte(post.CreatedAt))

	if post.TypeID == schema.CommentMessageTypeIDForums {
		topic := tx.From(schema.ForumsTopicsTable).
			Select(goqu.V(1)).
			Where(schema.ForumsTopicsTableIDCol.Eq(post.ItemID),
				schema.ForumsTopicsTableStatusCol.Neq(schema.ForumsTopicStatusDeleted)).
			ForShare(goqu.Wait)

		return goqu.L("EXISTS ? AND NOT EXISTS ? AND NOT EXISTS ? AND EXISTS ?", active, muted, read, topic)
	}

	return goqu.L("EXISTS ? AND NOT EXISTS ? AND NOT EXISTS ?", active, muted, read)
}

func (s *Repository) sendNotification(ctx context.Context, post *notification, target recipient) error {
	var notify func()

	err := s.withCommentTx(ctx, func(tx *goqu.TxDatabase) error {
		var eligible bool

		found, err := tx.Delete(schema.CommentNotificationRecipient).
			Where(schema.CommentRecipientCommentCol.Eq(post.ID), schema.CommentRecipientUserCol.Eq(target.ID)).
			Returning(shouldNotify(tx, post, target.ID)).
			Executor().
			ScanValContext(ctx, &eligible)
		if err != nil {
			return fmt.Errorf("claim recipient: %w", err)
		}

		if !found || !eligible {
			return nil
		}

		var claimed int64

		changed, err := tx.Update(schema.CommentTopicSubscribeTable).
			Set(goqu.Record{
				schema.CommentTopicSubscribeTableSentColName:          true,
				schema.CommentTopicSubscribeTableSentMessageIDColName: post.ID,
			}).
			Where(
				schema.CommentTopicSubscribeTableTypeIDCol.Eq(post.TypeID),
				schema.CommentTopicSubscribeSinceCol.Lte(post.CreatedAt),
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

const deletionQueue = "comment-deletion-notices"

type deletionNotice struct {
	CommentID int64     `json:"comment_id"`
	DeletedAt time.Time `json:"deleted_at"`
}

type deletionPublisher struct {
	mu        sync.Mutex
	conn      *amqp.Connection
	publisher *jobqueue.Publisher
	closed    bool
}

func (s *Repository) CloseDeletionPublisher() {
	p := &s.deletionPublisher
	p.mu.Lock()
	defer p.mu.Unlock()

	p.closed = true
	p.reset()
}

func (p *deletionPublisher) reset() {
	if p.publisher != nil {
		util.Close(p.publisher)
		p.publisher = nil
	}

	if p.conn != nil {
		util.Close(p.conn)
		p.conn = nil
	}
}

func (p *deletionPublisher) publish(ctx context.Context, broker string, notice deletionNotice) error {
	body, err := json.Marshal(notice)
	if err != nil {
		return fmt.Errorf("encode comment deletion: %w", err)
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if p.closed {
		return context.Canceled
	}

	if err := ctx.Err(); err != nil {
		return fmt.Errorf("wait for deletion publisher: %w", err)
	}

	if p.conn == nil || p.conn.IsClosed() {
		p.reset()

		p.conn, err = util.DialRabbitMQ(ctx, broker)
		if err != nil {
			return fmt.Errorf("connect for comment deletion: %w", err)
		}

		p.publisher, err = jobqueue.NewPublisher(p.conn, deletionQueue)
		if err != nil {
			p.reset()

			return fmt.Errorf("open deletion publisher: %w", err)
		}
	}

	if err := p.publisher.Publish(ctx, body); err != nil {
		p.reset()

		return fmt.Errorf("publish comment deletion: %w", err)
	}

	return nil
}

func (s *Repository) handleDeletion(ctx context.Context, msg amqp.Delivery) error {
	var notice deletionNotice
	if json.Unmarshal(msg.Body, &notice) != nil || notice.CommentID <= 0 || notice.DeletedAt.IsZero() {
		return errInvalidNotification
	}

	// A database outage can span many reconnects. Other failures get one
	// broker redelivery before the consumer parks the original body in .failed.
	err := s.deliverDeletion(ctx, notice)
	if err != nil && (!msg.Redelivered || databaseUnavailable(err)) {
		return fmt.Errorf("%w: %w", jobqueue.ErrRetryDelivery, err)
	}

	return err
}

func databaseUnavailable(err error) bool {
	if pg, ok := errors.AsType[*pq.Error](err); ok {
		switch pg.Code.Class() {
		case "08", "40", "53":
			return true
		}

		return pg.Code == "57P01" || pg.Code == "57P02" || pg.Code == "57P03"
	}

	_, network := errors.AsType[*net.OpError](err)

	return network || errors.Is(err, driver.ErrBadConn)
}

func (s *Repository) deliverDeletion(ctx context.Context, notice deletionNotice) error {
	ctx, cancel := context.WithTimeout(ctx, recipientTimeout)
	defer cancel()

	var notify func()

	err := s.withCommentTx(ctx, func(tx *goqu.TxDatabase) error {
		// A restore or a new deletion invalidates the previous delivery.
		var row struct {
			AuthorID sql.NullInt64  `db:"author_id"`
			Reason   sql.NullString `db:"delete_reason"`
		}

		found, err := tx.Update(schema.CommentMessageTable).
			Set(goqu.Record{schema.CommentMessageTableDeletionNotifiedColName: true}).
			Where(schema.CommentMessageTableIDCol.Eq(notice.CommentID), schema.CommentMessageTableDeletedCol.IsTrue(),
				schema.CommentMessageTableDeleteDateCol.Eq(notice.DeletedAt),
				schema.CommentMessageTableDeletionNotifiedCol.IsFalse()).
			Returning(schema.CommentMessageTableAuthorIDCol, schema.CommentMessageTableDeleteReasonCol).
			Executor().ScanStructContext(ctx, &row)
		if err != nil || !found || !row.AuthorID.Valid {
			return errutil.Wrap(err, "claim deletion notice")
		}

		var lang string

		found, err = tx.From(schema.UserTable).Select(schema.UserTableLanguageCol).
			Where(schema.UserTableIDCol.Eq(row.AuthorID.Int64), schema.UserTableDeletedCol.IsFalse()).
			ScanValContext(ctx, &lang)
		if err != nil || !found {
			return errutil.Wrap(err, "read notice language")
		}

		notify, err = s.messageRepository.StoreModerationTx(ctx, tx, row.AuthorID.Int64, lang, "pm/comment-deleted",
			map[string]any{"Reason": row.Reason.String})
		if errors.Is(err, messaging.ErrParticipantNotFound) {
			return nil
		}

		return errutil.Wrap(err, "save deletion notice")
	})
	if err != nil {
		return err
	}

	if notify != nil {
		notify()
	}

	return nil
}
