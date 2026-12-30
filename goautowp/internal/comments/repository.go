package comments

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/autowp/goautowp/internal/errutil"
	forumstats "github.com/autowp/goautowp/internal/forums/stats"
	"github.com/autowp/goautowp/internal/frontend"
	"github.com/autowp/goautowp/internal/hosts"
	"github.com/autowp/goautowp/internal/messaging"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/users"
	"github.com/autowp/goautowp/internal/util"
	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
)

const (
	commentFollowupTimeout = 30 * time.Second
	incrementSQL           = "? + 1"
	notExistsSQL           = "NOT EXISTS (?)"
)

var (
	ErrInvalidPageSize   = errors.New("invalid page size")
	ErrMessageChanged    = errors.New("comment changed since editing began")
	ErrMessageNotFound   = errors.New("message not found")
	ErrMessageIsDeleted  = errors.New("message is deleted")
	ErrInvalidVote       = errors.New("vote must be -1 or 1")
	ErrVoteLimit         = errors.New("today vote limit reached")
	errInvalidType       = errors.New("invalid type")
	ErrSelfVote          = errors.New("self-vote forbidden")
	errFailedToBuildURL  = errors.New("failed to build URL")
	errNoRowsReturned    = errors.New("no rows returned")
	ErrPictureRemoved    = errors.New("picture is removed")
	ErrForumsTopicClosed = errors.New("forum topic is closed")
	ErrNotMessageAuthor  = errors.New("not the message author")
	ErrMessageLocked     = errors.New("message is locked by a moderator")
)

// commentEditGracePeriod is how long after posting an author can still edit silently. A later
// edit sets updated_at and the "edited" marker shows.
const commentEditGracePeriod = 5 * time.Minute

const CommentMessagePreviewLength = 60

const deleteTTLDays = 300

const MaxMessageLength = 16 * 1024

type RatingFan struct {
	UserID int64 `db:"user_id"`
	Volume int64 `db:"volume"`
}

type GetVotesResult struct {
	PositiveVotes []schema.UsersRow
	NegativeVotes []schema.UsersRow
}

type Request struct {
	SkipPaginator      bool
	IDs                []int64
	ItemID             int64
	TypeID             schema.CommentMessageType
	ParentID           int64
	NoParents          bool
	ExcludeDeleted     bool
	UserID             int64
	Order              []exp.OrderedExpression
	OrderBy            OrderBy
	ModeratorAttention schema.CommentMessageModeratorAttention
	PicturesOfItemID   int64
	FetchMessage       bool
	FetchVote          bool
	FetchIP            bool
	PerPage            int32
	Page               int32
}

type RatingUser struct {
	AuthorID int64 `db:"author_id"`
	Volume   int64 `db:"volume"`
}

// AwardComment records progress and returns a notification to run after commit.
type AwardComment func(context.Context, *goqu.TxDatabase, int64) (func(), error)

type Repository struct {
	deletionPublisher deletionPublisher
	db                *goqu.Database
	userRepository    *users.Repository
	messageRepository *messaging.Repository
	hostManager       *hosts.Manager
	awardComment      AwardComment
}

// NewRepository constructor.
func NewRepository(
	db *goqu.Database,
	userRepository *users.Repository,
	messageRepository *messaging.Repository,
	hostManager *hosts.Manager,
	awardComment AwardComment,
) *Repository {
	return &Repository{
		db:                db,
		userRepository:    userRepository,
		messageRepository: messageRepository,
		hostManager:       hostManager,
		awardComment:      awardComment,
	}
}

func (s *Repository) GetVotes(ctx context.Context, id int64) (*GetVotesResult, error) {
	rows, err := s.db.Select(
		schema.UserTableIDCol,
		schema.UserTableNameCol,
		schema.UserTableDeletedCol,
		schema.UserTableIdentityCol,
		schema.UserTableLastOnlineCol,
		schema.UserTableGreenCol,
		schema.UserTableSpecsWeightCol,
		schema.CommentVoteTableVoteCol,
	).
		From(schema.CommentVoteTable).
		Join(schema.UserTable, goqu.On(schema.CommentVoteTableUserIDCol.Eq(schema.UserTableIDCol))).
		Where(schema.CommentVoteTableCommentIDCol.Eq(id)).Order(schema.UserTableIDCol.Asc()).
		Executor().QueryContext(ctx) //nolint:sqlclosecheck // Deferred util.Close handles rows.
	if err != nil {
		return nil, fmt.Errorf("comments.GetVotes: query rows: %w", err)
	}

	defer util.Close(rows)

	positiveVotes := make([]schema.UsersRow, 0)
	negativeVotes := make([]schema.UsersRow, 0)

	for rows.Next() {
		var (
			rUser schema.UsersRow
			vote  int
		)

		err = rows.Scan(
			&rUser.ID,
			&rUser.Name,
			&rUser.Deleted,
			&rUser.Identity,
			&rUser.LastOnline,
			&rUser.Green,
			&rUser.SpecsWeight,
			&vote,
		)
		if err != nil {
			return nil, fmt.Errorf("comments.GetVotes: scan row: %w", err)
		}

		if vote > 0 {
			positiveVotes = append(positiveVotes, rUser)
		} else {
			negativeVotes = append(negativeVotes, rUser)
		}
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("comments.GetVotes: iterate rows: %w", err)
	}

	if len(positiveVotes) == 0 && len(negativeVotes) == 0 {
		found, err := s.db.From(schema.CommentMessageTable).Select(schema.CommentMessageTableIDCol).
			Where(schema.CommentMessageTableIDCol.Eq(id)).ScanValContext(ctx, new(int64))
		if err != nil {
			return nil, fmt.Errorf("comments.GetVotes: check comment: %w", err)
		}

		if !found {
			return nil, fmt.Errorf("comments.GetVotes: %w", sql.ErrNoRows)
		}
	}

	return &GetVotesResult{
		PositiveVotes: positiveVotes,
		NegativeVotes: negativeVotes,
	}, nil
}

func (s *Repository) IsSubscribed(
	ctx context.Context, userID int64, commentsType schema.CommentMessageType, itemID int64,
) (bool, error) {
	var result bool

	success, err := s.db.Select(goqu.L("1")).
		From(schema.CommentTopicSubscribeTable).
		Where(
			schema.CommentTopicSubscribeTableTypeIDCol.Eq(commentsType),
			schema.CommentTopicSubscribeTableItemIDCol.Eq(itemID),
			schema.CommentTopicSubscribeTableUserIDCol.Eq(userID),
		).ScanValContext(ctx, &result)

	return success && result, errutil.Wrap(err, "comments.IsSubscribed: scan result")
}

// SubscribedTopics returns subscriptions for a set of topics without one query per topic.
func (s *Repository) SubscribedTopics(
	ctx context.Context, userID int64, typeID schema.CommentMessageType, itemIDs []int64,
) (map[int64]bool, error) {
	result := make(map[int64]bool, len(itemIDs))
	if len(itemIDs) == 0 {
		return result, nil
	}

	var ids []int64

	err := s.db.Select(schema.CommentTopicSubscribeTableItemIDCol).From(schema.CommentTopicSubscribeTable).
		Where(schema.CommentTopicSubscribeTableUserIDCol.Eq(userID),
			schema.CommentTopicSubscribeTableTypeIDCol.Eq(typeID),
			schema.CommentTopicSubscribeTableItemIDCol.In(itemIDs)).ScanValsContext(ctx, &ids)
	if err != nil {
		return nil, fmt.Errorf("comments.SubscribedTopics: scan rows: %w", err)
	}

	for _, id := range ids {
		result[id] = true
	}

	return result, nil
}

func (s *Repository) Subscribe(
	ctx context.Context, userID int64, commentsType schema.CommentMessageType, itemID int64,
) error {
	return subscribe(ctx, s.db.Insert(schema.CommentTopicSubscribeTable), userID, commentsType, itemID)
}

func subscribe(
	ctx context.Context,
	insert *goqu.InsertDataset,
	userID int64,
	commentsType schema.CommentMessageType,
	itemID int64,
) error {
	_, err := insert.Rows(goqu.Record{
		schema.CommentTopicSubscribeTableTypeIDColName: commentsType,
		schema.CommentTopicSubscribeTableItemIDColName: itemID,
		schema.CommentTopicSubscribeTableUserIDColName: userID,
		schema.CommentTopicSubscribeTableSentColName:   false,
	}).OnConflict(goqu.DoNothing()).Executor().ExecContext(ctx)

	return errutil.Wrap(err, "comments.Subscribe: execute statement")
}

func (s *Repository) UnSubscribe(
	ctx context.Context, userID int64, commentsType schema.CommentMessageType, itemID int64,
) error {
	_, err := s.db.Delete(schema.CommentTopicSubscribeTable).Where(
		schema.CommentTopicSubscribeTableTypeIDCol.Eq(commentsType),
		schema.CommentTopicSubscribeTableItemIDCol.Eq(itemID),
		schema.CommentTopicSubscribeTableUserIDCol.Eq(userID),
	).Executor().ExecContext(ctx)

	return errutil.Wrap(err, "comments.UnSubscribe: execute statement")
}

func (s *Repository) View(
	ctx context.Context,
	userID int64,
	kind schema.CommentMessageType,
	itemID, throughID int64,
) error {
	return s.withCommentTx(ctx, func(tx *goqu.TxDatabase) error {
		var boundary time.Time

		found, err := tx.From(schema.CommentMessageTable).Select(schema.CommentMessageTableDatetimeCol).
			Where(schema.CommentMessageTableIDCol.Eq(throughID), schema.CommentMessageTableTypeIDCol.Eq(kind),
				schema.CommentMessageTableItemIDCol.Eq(itemID)).ForShare(goqu.Wait).ScanValContext(ctx, &boundary)
		if err != nil {
			return fmt.Errorf("validate viewed message: %w", err)
		}

		if !found {
			return ErrMessageNotFound
		}

		if err = updateTopicView(ctx, tx, kind, itemID, userID, boundary); err != nil {
			return err
		}

		outstanding := tx.From(schema.CommentMessageTable).Select(goqu.V(1)).Where(
			schema.CommentMessageTableIDCol.Eq(schema.CommentTopicSubscribeTableSentMessageIDCol),
			schema.CommentMessageTableDatetimeCol.Gt(boundary), schema.CommentMessageTableTypeIDCol.Eq(kind),
			schema.CommentMessageTableItemIDCol.Eq(itemID))
		_, err = tx.Update(schema.CommentTopicSubscribeTable).Set(goqu.Record{
			schema.CommentTopicSubscribeTableSentColName:          false,
			schema.CommentTopicSubscribeTableSentMessageIDColName: nil,
		}).Where(schema.CommentTopicSubscribeTableTypeIDCol.Eq(kind),
			schema.CommentTopicSubscribeTableItemIDCol.Eq(itemID),
			schema.CommentTopicSubscribeTableUserIDCol.Eq(userID),
			schema.CommentTopicSubscribeTableSentCol.IsTrue(),
			goqu.L(notExistsSQL, outstanding)).
			Executor().ExecContext(ctx)

		return errutil.Wrap(err, "acknowledge subscription")
	})
}

func (s *Repository) QueueDeleteMessage(
	ctx context.Context,
	commentID, byUserID int64,
	reason, broker string,
) (time.Time, error) {
	var (
		deletedAt time.Time
		notify    bool
	)

	err := s.withCommentTx(ctx, func(tx *goqu.TxDatabase) error {
		var row schema.CommentMessageRow

		found, err := tx.Select(
			schema.CommentMessageTableModeratorAttentionCol,
			schema.CommentMessageTableAuthorIDCol,
			schema.CommentMessageTableDeletedCol,
			schema.CommentMessageTableDeleteDateCol,
		).From(schema.CommentMessageTable).
			Where(schema.CommentMessageTableIDCol.Eq(commentID)).ForUpdate(goqu.Wait).ScanStructContext(ctx, &row)
		if err != nil {
			return fmt.Errorf("lock comment for deletion: %w", err)
		}

		if !found {
			return ErrMessageNotFound
		}

		if row.Deleted {
			deletedAt = row.DeleteDate.Time

			return nil
		}

		if row.ModeratorAttention == schema.CommentMessageModeratorAttentionRequired {
			return ErrMessageLocked
		}

		notify = row.AuthorID.Valid && row.AuthorID.Int64 != byUserID
		_, err = tx.Update(schema.CommentMessageTable).Set(goqu.Record{
			schema.CommentMessageTableDeletionNotifiedColName: false,
			schema.CommentMessageTableDeletedColName:          true,
			schema.CommentMessageTableDeletedByColName:        byUserID,
			schema.CommentMessageTableDeleteDateColName:       schema.Now(),
			schema.CommentMessageTableDeleteReasonColName:     sql.NullString{String: reason, Valid: reason != ""},
		}).Where(schema.CommentMessageTableIDCol.Eq(commentID)).
			Returning(schema.CommentMessageTableDeleteDateCol).Executor().ScanValContext(ctx, &deletedAt)

		return errutil.Wrap(err, "mark comment deleted")
	})
	if err != nil || !notify {
		return deletedAt, err
	}

	followup, cancel := context.WithTimeout(context.WithoutCancel(ctx), recipientTimeout)
	defer cancel()

	if err := s.deletionPublisher.publish(
		followup,
		broker,
		deletionNotice{CommentID: commentID, DeletedAt: deletedAt},
	); err != nil {
		slog.ErrorContext(followup, "publish comment deletion", commentIDLogKey, commentID, errorLogKey, err)
	}

	return deletedAt, nil
}

func (s *Repository) RestoreMessage(ctx context.Context, commentID int64, expected time.Time) error {
	version := schema.CommentMessageTableDeleteDateCol.Eq(expected)
	if expected.IsZero() {
		version = schema.CommentMessageTableDeleteDateCol.IsNull()
	}

	result, err := s.db.Update(schema.CommentMessageTable).Set(goqu.Record{
		schema.CommentMessageTableDeletedColName:      false,
		schema.CommentMessageTableDeleteDateColName:   nil,
		schema.CommentMessageTableDeletedByColName:    nil,
		schema.CommentMessageTableDeleteReasonColName: nil,
	}).
		Where(schema.CommentMessageTableIDCol.Eq(commentID), schema.CommentMessageTableDeletedCol.IsTrue(), version).
		Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("restore comment: %w", err)
	}

	count, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count restored comments: %w", err)
	}

	if count != 0 {
		return nil
	}

	var deleted bool

	found, err := s.db.From(schema.CommentMessageTable).
		Select(schema.CommentMessageTableDeletedCol).
		Where(schema.CommentMessageTableIDCol.Eq(commentID)).
		ScanValContext(ctx, &deleted)
	if err != nil {
		return fmt.Errorf("check comment version: %w", err)
	}

	if !found {
		return ErrMessageNotFound
	}

	if deleted {
		return ErrMessageChanged
	}

	return nil
}

// UpdateMessage lets the author rewrite their own comment. Fails if the caller isn't the author,
// the comment is deleted, or a moderator has flagged it. Edits within commentEditGracePeriod of
// posting stay silent; later ones set updated_at, which drives the "edited" marker.
func (s *Repository) UpdateMessage(
	ctx context.Context,
	commentID, byUserID int64,
	message, expectedRevision string,
) (sql.NullTime, error) {
	var updated sql.NullTime

	err := s.withCommentTx(ctx, func(tx *goqu.TxDatabase) error {
		var row schema.CommentMessageRow

		found, err := tx.Select(schema.CommentMessageTableMessageCol, schema.CommentMessageTableUpdatedAtCol,
			schema.CommentMessageTableAuthorIDCol,
			schema.CommentMessageTableDeletedCol,
			schema.CommentMessageTableModeratorAttentionCol,
			schema.CommentMessageTableDatetimeCol,
		).
			From(schema.CommentMessageTable).
			Where(schema.CommentMessageTableIDCol.Eq(commentID)).
			ForUpdate(goqu.Wait).
			ScanStructContext(ctx, &row)
		if err != nil {
			return fmt.Errorf("comments.UpdateMessage: scan result: %w", err)
		}

		if !found {
			return ErrMessageNotFound
		}

		if err := validateMessageAuthorEdit(&row, byUserID); err != nil {
			return err
		}

		if row.Message == message {
			updated = row.UpdatedAt

			return nil
		}

		if util.TextRevision(row.Message) != expectedRevision {
			return ErrMessageChanged
		}

		set := goqu.Record{schema.CommentMessageTableMessageColName: message}
		if time.Since(row.CreatedAt) > commentEditGracePeriod {
			set[schema.CommentMessageTableUpdatedAtColName] = schema.Now()
		}

		_, err = tx.Update(schema.CommentMessageTable).
			Set(set).
			Where(schema.CommentMessageTableIDCol.Eq(commentID)).
			Returning(schema.CommentMessageTableUpdatedAtCol).
			Executor().
			ScanValContext(ctx, &updated)

		return errutil.Wrap(err, "comments.UpdateMessage: execute statement")
	})

	return updated, err
}

func validateMessageAuthorEdit(row *schema.CommentMessageRow, userID int64) error {
	if !row.AuthorID.Valid || row.AuthorID.Int64 != userID {
		return ErrNotMessageAuthor
	}

	if row.Deleted {
		return ErrMessageIsDeleted
	}

	if row.ModeratorAttention == schema.CommentMessageModeratorAttentionRequired {
		return ErrMessageLocked
	}

	return nil
}

type Deletion struct{ Removed, TopicDeleted bool }

// DeleteMessageByAuthor removes the author's own comment: a hard delete when nothing hangs off
// it, a tombstone (deleted flag, no reason, no PM) when it has replies so the thread stays
// readable. Idempotent if already deleted.
func (s *Repository) DeleteMessageByAuthor(ctx context.Context, commentID, byUserID int64) (Deletion, error) {
	var result Deletion

	err := s.withCommentTx(
		ctx,
		func(tx *goqu.TxDatabase) error { return deleteByAuthor(ctx, tx, commentID, byUserID, &result) },
	)

	return result, err
}

func (s *Repository) UserVote(ctx context.Context, userID, commentID int64) (int32, error) {
	var vote int32

	success, err := s.db.Select(schema.CommentVoteTableVoteCol).
		From(schema.CommentVoteTable).
		Where(schema.CommentVoteTableCommentIDCol.Eq(commentID), schema.CommentVoteTableUserIDCol.Eq(userID)).
		ScanValContext(ctx, &vote)
	if err != nil {
		return 0, fmt.Errorf("comments.UserVote: scan result: %w", err)
	}

	if !success {
		return 0, nil
	}

	return vote, errutil.Wrap(err, "comments.UserVote: scan result")
}

func (s *Repository) VoteComment(ctx context.Context, userID, commentID int64, vote int32) (int32, error) {
	if vote != 1 && vote != -1 {
		return 0, ErrInvalidVote
	}

	var total int32

	err := s.withCommentTx(ctx, func(tx *goqu.TxDatabase) error {
		var row schema.CommentMessageRow

		found, err := tx.Select(schema.CommentMessageTableAuthorIDCol, schema.CommentMessageTableVoteCol).
			From(schema.CommentMessageTable).
			Where(schema.CommentMessageTableIDCol.Eq(commentID), schema.CommentMessageTableDeletedCol.IsFalse()).
			ForUpdate(goqu.Wait).ScanStructContext(ctx, &row)
		if err != nil {
			return fmt.Errorf("lock comment for voting: %w", err)
		}

		if !found {
			return sql.ErrNoRows
		}

		if row.AuthorID.Int64 == userID {
			return ErrSelfVote
		}

		// Read after taking the comment lock so the previous vote includes any
		// transaction we waited for.
		var previous int32

		_, err = tx.From(schema.CommentVoteTable).Select(schema.CommentVoteTableVoteCol).
			Where(schema.CommentVoteTableCommentIDCol.Eq(commentID), schema.CommentVoteTableUserIDCol.Eq(userID)).
			ScanValContext(ctx, &previous)
		if err != nil {
			return fmt.Errorf("read previous vote: %w", err)
		}

		if previous == vote {
			total = row.Vote

			return nil
		}

		if err := saveVote(ctx, tx, userID, commentID, vote); err != nil {
			return err
		}

		_, err = tx.Update(schema.CommentMessageTable).Set(goqu.Record{
			schema.CommentMessageTableVoteColName: goqu.L(
				"? + ?",
				schema.CommentMessageTableVoteCol,
				int64(vote)-int64(previous),
			),
		}).Where(schema.CommentMessageTableIDCol.Eq(commentID)).Returning(schema.CommentMessageTableVoteCol).
			Executor().ScanValContext(ctx, &total)

		return errutil.Wrap(err, "apply comment vote delta")
	})
	if err != nil {
		return 0, err
	}

	return total, nil
}

func saveVote(ctx context.Context, tx *goqu.TxDatabase, userID, commentID int64, vote int32) error {
	_, err := tx.Insert(schema.CommentVoteTable).Rows(goqu.Record{
		schema.CommentVoteTableCommentIDColName: commentID,
		schema.CommentVoteTableUserIDColName:    userID,
		schema.CommentVoteTableVoteColName:      vote,
	}).OnConflict(goqu.DoUpdate(
		schema.CommentVoteTableCommentIDColName+","+schema.CommentVoteTableUserIDColName,
		goqu.Record{
			schema.CommentVoteTableVoteColName: vote,
		},
	)).Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("save vote: %w", err)
	}

	var remaining int

	found, err := tx.Update(schema.UserTable).
		Set(goqu.Record{schema.UserTableVotesLeftColName: goqu.L("? - 1", schema.UserTableVotesLeftCol)}).
		Where(schema.UserTableIDCol.Eq(userID), schema.UserTableVotesLeftCol.Gt(0)).
		Returning(schema.UserTableVotesLeftCol).
		Executor().
		ScanValContext(ctx, &remaining)
	if err != nil {
		return fmt.Errorf("charge vote: %w", err)
	}

	if !found {
		return ErrVoteLimit
	}

	return nil
}

func completeMessage(ctx context.Context, tx *goqu.TxDatabase, id int64) error {
	result, err := tx.Update(schema.CommentMessageTable).
		Set(goqu.Record{
			schema.CommentMessageTableModeratorAttentionColName: schema.CommentMessageModeratorAttentionCompleted,
		}).
		Where(
			schema.CommentMessageTableIDCol.Eq(id),
			schema.CommentMessageTableModeratorAttentionCol.Eq(schema.CommentMessageModeratorAttentionRequired),
		).
		Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("complete comment: %w", err)
	}

	count, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count resolved comments: %w", err)
	}

	if count == 0 {
		return ErrMessageChanged
	}

	return nil
}

type AddOptions struct {
	CheckInterval      bool
	RequestID          string
	TypeID             schema.CommentMessageType
	ItemID             int64
	ParentID           int64
	UserID             int64
	Message            string
	RemoteAddr         string
	ModeratorAttention bool
	ResolveParent      bool
	RecordActivity     bool
	Notify             bool
}

func (s *Repository) Add(ctx context.Context, opts AddOptions) (int64, error) {
	var (
		messageID int64
		notify    func()
	)

	err := s.withCommentTx(ctx, func(tx *goqu.TxDatabase) error {
		var err error

		messageID, err = s.Reserve(ctx, tx, opts, "", false)
		if err != nil || messageID != 0 {
			return err
		}

		messageID, err = insertComment(ctx, tx, opts)
		if err != nil {
			return err
		}

		if opts.ResolveParent && opts.ParentID > 0 {
			if err := completeMessage(ctx, tx, opts.ParentID); err != nil {
				return err
			}
		}

		if err := updateForumMessages(ctx, tx, opts.TypeID, opts.ItemID, true); err != nil {
			return err
		}

		if opts.RecordActivity {
			if err := users.RecordMessageTx(
				ctx,
				tx,
				opts.UserID,
				opts.TypeID == schema.CommentMessageTypeIDForums,
			); err != nil {
				return fmt.Errorf("record comment activity: %w", err)
			}
		}

		if opts.Notify {
			if err := queueNotifications(ctx, tx, messageID, opts); err != nil {
				return err
			}
		}

		if err := opts.SaveResult(ctx, tx, messageID); err != nil {
			return err
		}

		notify, err = s.AwardCommentTx(ctx, tx, opts.UserID)

		return err
	})
	if err != nil {
		return 0, err
	}

	if notify != nil {
		notify()
	}

	return messageID, nil
}

func (s *Repository) AwardCommentTx(ctx context.Context, tx *goqu.TxDatabase, id int64) (func(), error) {
	if s.awardComment == nil {
		return func() {
			// Without an award provider there is no notification to send after commit.
		}, nil
	}

	notify, err := s.awardComment(ctx, tx, id)
	if err != nil {
		return nil, fmt.Errorf("award comment: %w", err)
	}

	return notify, nil
}

func AddFirstPostTx(ctx context.Context, tx *goqu.TxDatabase, opts AddOptions, subscribeAuthor bool) error {
	if _, err := insertComment(ctx, tx, opts); err != nil {
		return err
	}

	if subscribeAuthor {
		return subscribe(ctx, tx.Insert(schema.CommentTopicSubscribeTable), opts.UserID, opts.TypeID, opts.ItemID)
	}

	return nil
}

func SubscribeUploaderTx(ctx context.Context, tx *goqu.TxDatabase, opts AddOptions) error {
	opts.TypeID = schema.CommentMessageTypeIDPictures
	if opts.Message != "" {
		if _, err := insertComment(ctx, tx, opts); err != nil {
			return err
		}
	}

	return subscribe(ctx, tx.Insert(schema.CommentTopicSubscribeTable), opts.UserID, opts.TypeID, opts.ItemID)
}

func insertComment(ctx context.Context, tx *goqu.TxDatabase, opts AddOptions) (int64, error) {
	if err := lockCommentTarget(ctx, tx, opts); err != nil {
		return 0, err
	}

	ma := schema.CommentMessageModeratorAttentionNone
	if opts.ModeratorAttention {
		ma = schema.CommentMessageModeratorAttentionRequired
	}

	var messageID int64

	success, err := tx.Insert(schema.CommentMessageTable).
		Cols(schema.CommentMessageTableDatetimeColName, schema.CommentMessageTableTypeIDColName,
			schema.CommentMessageTableItemIDColName, schema.CommentMessageTableParentIDColName,
			schema.CommentMessageTableAuthorIDColName, schema.CommentMessageTableMessageColName,
			schema.CommentMessageTableIPColName, schema.CommentMessageTableModeratorAttentionColName).
		Vals(goqu.Vals{
			schema.Now(),
			opts.TypeID,
			opts.ItemID,
			sql.NullInt64{
				Int64: opts.ParentID,
				Valid: opts.ParentID > 0,
			},
			opts.UserID,
			opts.Message,
			goqu.Func("INET", opts.RemoteAddr),
			ma,
		}).
		Returning(schema.CommentMessageTableIDCol).
		Executor().ScanValContext(ctx, &messageID)
	if err != nil {
		return 0, fmt.Errorf("comments.Add: scan result: %w", err)
	}

	if !success {
		return 0, errNoRowsReturned
	}

	if opts.ParentID > 0 {
		_, err = tx.Update(schema.CommentMessageTable).Set(goqu.Record{
			schema.CommentMessageTableRepliesCountColName: goqu.L(
				incrementSQL,
				schema.CommentMessageTableRepliesCountCol,
			),
		}).Where(schema.CommentMessageTableIDCol.Eq(opts.ParentID)).Executor().ExecContext(ctx)
		if err != nil {
			return 0, fmt.Errorf("increment replies: %w", err)
		}
	}

	err = incrementTopic(ctx, tx, opts.TypeID, opts.ItemID)
	if err != nil {
		return 0, err
	}

	err = updateTopicView(ctx, tx, opts.TypeID, opts.ItemID, opts.UserID, schema.Now())
	if err != nil {
		return 0, err
	}

	return messageID, nil
}

func updateMessageRepliesCount(ctx context.Context, tx *goqu.TxDatabase, messageID int64) error {
	count := tx.Select(goqu.COUNT(goqu.Star())).From(schema.CommentMessageTable).
		Where(schema.CommentMessageTableParentIDCol.Eq(messageID))

	_, err := tx.Update(schema.CommentMessageTable).
		Set(goqu.Record{schema.CommentMessageTableRepliesCountColName: count}).
		Where(schema.CommentMessageTableIDCol.Eq(messageID)).
		Executor().ExecContext(ctx)

	return errutil.Wrap(err, "update comment reply count")
}

func (s *Repository) AssertItem(
	ctx context.Context,
	typeID schema.CommentMessageType,
	itemID int64,
) error {
	return checkTarget(ctx, s.db.Select(goqu.V(1)), typeID, itemID)
}

func checkTarget(ctx context.Context, target *goqu.SelectDataset, kind schema.CommentMessageType, id int64) error {
	switch kind {
	case schema.CommentMessageTypeIDPictures:
		return checkPicture(ctx, target.From(schema.PictureTable), id)
	case schema.CommentMessageTypeIDForums:
		var topicStatus schema.ForumsTopicStatus

		success, err := target.Select(schema.ForumsTopicsTableStatusCol).From(schema.ForumsTopicsTable).
			Where(schema.ForumsTopicsTableIDCol.Eq(id)).ScanValContext(ctx, &topicStatus)
		if err != nil {
			return fmt.Errorf("comments.AssertItem: scan result: %w", err)
		}

		if !success {
			return sql.ErrNoRows
		}

		if topicStatus == schema.ForumsTopicStatusDeleted {
			return sql.ErrNoRows
		}

		if topicStatus != schema.ForumsTopicStatusNormal {
			return ErrForumsTopicClosed
		}

		return nil

	case schema.CommentMessageTypeIDItems:
		target = target.From(schema.ItemTable).Where(schema.ItemTableIDCol.Eq(id))
	case schema.CommentMessageTypeIDVotings:
		target = target.From(schema.VotingTable).Where(schema.VotingTableIDCol.Eq(id))
	case schema.CommentMessageTypeIDArticles:
		target = target.From(schema.ArticleTable).Where(schema.ArticleTableIDCol.Eq(id), schema.ArticleTableEnabledCol)
	default:
		return errInvalidType
	}

	var val int

	success, err := target.ScanValContext(ctx, &val)
	if err == nil && !success {
		return sql.ErrNoRows
	}

	return errutil.Wrap(err, "comments.AssertItem: scan result")
}

func (s *Repository) CleanupDeleted(ctx context.Context) (int64, error) {
	const batchSize = 200

	replies := schema.CommentMessageTable.As("replies")
	id := schema.CommentMessageTableIDCol
	child := s.db.Select(goqu.V(true)).
		From(replies).
		Where(replies.Col(schema.CommentMessageTableParentIDColName).Eq(id))
	query := s.db.Select(id).
		From(schema.CommentMessageTable).
		Where(expiredComment(), goqu.L(notExistsSQL, child)).
		Order(id.Asc()).
		Limit(batchSize)

	var (
		affected, after int64
		failures        []error
	)

	for {
		var ids []int64
		if err := query.Where(id.Gt(after)).ScanValsContext(ctx, &ids); err != nil {
			return affected, errors.Join(append(failures, fmt.Errorf("list expired comments: %w", err))...)
		}

		for _, commentID := range ids {
			if err := ctx.Err(); err != nil {
				return affected, errors.Join(append(failures, err)...)
			}

			var removed bool

			err := s.withCommentTx(ctx, func(tx *goqu.TxDatabase) error {
				var err error

				removed, err = removeExpiredComment(ctx, tx, commentID)

				return err
			})
			if err != nil {
				failures = append(failures, fmt.Errorf("clean expired comment %d: %w", commentID, err))
			} else if removed {
				affected++
			}

			after = commentID
		}

		if len(ids) < batchSize {
			return affected, errors.Join(failures...)
		}
	}
}

func (s *Repository) RefreshRepliesCount(ctx context.Context) (int64, error) {
	parent := schema.CommentMessageTable.As("parent")
	child := schema.CommentMessageTable.As("child")
	parentID := parent.Col(schema.CommentMessageTableIDColName)
	previous := parent.Col(schema.CommentMessageTableRepliesCountColName)
	query := s.db.Select(
		parentID, previous, goqu.COUNT(child.Col(schema.CommentMessageTableIDColName)).As(schema.CountAlias),
	).From(parent).
		LeftJoin(child, goqu.On(
			child.Col(schema.CommentMessageTableParentIDColName).Eq(parentID),
			child.Col(schema.CommentMessageTableTypeIDColName).Eq(parent.Col(schema.CommentMessageTableTypeIDColName)),
			child.Col(schema.CommentMessageTableItemIDColName).Eq(parent.Col(schema.CommentMessageTableItemIDColName)),
		)).GroupBy(parentID, previous).As("counts")

	// Do not overwrite a count updated by a concurrent reply or deletion since the scan.
	counts := query.GetAs()
	count := counts.Col(schema.CountAlias)

	res, err := s.db.Update(schema.CommentMessageTable).From(query).
		Set(goqu.Record{schema.CommentMessageTableRepliesCountColName: count}).
		Where(
			schema.CommentMessageTableIDCol.Eq(counts.Col(schema.CommentMessageTableIDColName)),
			schema.CommentMessageTableRepliesCountCol.Eq(counts.Col(schema.CommentMessageTableRepliesCountColName)),
			schema.CommentMessageTableRepliesCountCol.Neq(count),
		).Executor().ExecContext(ctx)
	if err != nil {
		return 0, fmt.Errorf("refresh comment reply counts: %w", err)
	}

	affected, err := res.RowsAffected()

	return affected, errutil.Wrap(err, "read refreshed reply count")
}

func (s *Repository) CleanBrokenMessages(ctx context.Context) (int64, error) {
	// IDs overlap across tables. Match each type only against its own parent table.
	missing := func(kind schema.CommentMessageType, table, id exp.IdentifierExpression) exp.Expression {
		parent := s.db.Select(goqu.V(true)).From(table).Where(id.Eq(schema.CommentMessageTableItemIDCol))

		return goqu.And(schema.CommentMessageTableTypeIDCol.Eq(kind), goqu.L(notExistsSQL, parent))
	}

	deleted := s.db.Delete(schema.CommentMessageTable).Where(goqu.Or(
		missing(schema.CommentMessageTypeIDPictures, schema.PictureTable, schema.PictureTableIDCol),
		missing(schema.CommentMessageTypeIDItems, schema.ItemTable, schema.ItemTableIDCol),
		missing(schema.CommentMessageTypeIDVotings, schema.VotingTable, schema.VotingTableIDCol),
		missing(schema.CommentMessageTypeIDArticles, schema.ArticleTable, schema.ArticleTableIDCol),
		missing(schema.CommentMessageTypeIDForums, schema.ForumsTopicsTable, schema.ForumsTopicsTableIDCol),
	)).Returning(schema.CommentMessageTableTypeIDCol, schema.CommentMessageTableItemIDCol)

	// Every message of an orphaned topic is removed. Delete its statistics in the same statement.
	removed := goqu.T("removed")
	topics := s.db.Delete(schema.CommentTopicTable).Where(goqu.L("EXISTS (?)",
		s.db.Select(goqu.V(true)).From(removed).Where(
			removed.Col(schema.CommentMessageTableTypeIDColName).Eq(schema.CommentTopicTableTypeIDCol),
			removed.Col(schema.CommentMessageTableItemIDColName).Eq(schema.CommentTopicTableItemIDCol),
		),
	))

	var affected int64

	_, err := s.db.Select(goqu.COUNT(goqu.Star())).From(removed).
		With("removed", deleted).With("removed_topics", topics).ScanValContext(ctx, &affected)
	if err != nil {
		return 0, fmt.Errorf("clean orphaned comments and topics: %w", err)
	}

	return affected, nil
}

func (s *Repository) CleanTopics(ctx context.Context) (int64, error) {
	ctx = context.WithoutCancel(ctx)

	res, err := s.db.Delete(schema.CommentTopicViewTable).Where(
		goqu.L(
			notExistsSQL,
			s.db.Select(goqu.V(true)).
				From(schema.CommentMessageTable).
				Where(
					schema.CommentTopicViewTableItemIDCol.Eq(schema.CommentMessageTableItemIDCol),
					schema.CommentTopicViewTableTypeIDCol.Eq(schema.CommentMessageTableTypeIDCol),
				),
		),
	).Executor().ExecContext(ctx)
	if err != nil {
		return 0, fmt.Errorf("comments.CleanTopics: execute statement: %w", err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("comments.CleanTopics: read affected row count: %w", err)
	}

	res, err = s.db.Delete(schema.CommentTopicTable).Where(
		goqu.L(
			notExistsSQL,
			s.db.Select(goqu.V(true)).
				From(schema.CommentMessageTable).
				Where(
					schema.CommentTopicTableItemIDCol.Eq(schema.CommentMessageTableItemIDCol),
					schema.CommentTopicTableTypeIDCol.Eq(schema.CommentMessageTableTypeIDCol),
				),
		),
	).Executor().ExecContext(ctx)
	if err != nil {
		return 0, fmt.Errorf("comments.CleanTopics: execute statement: %w", err)
	}

	a, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("comments.CleanTopics: read affected row count: %w", err)
	}

	affected += a

	return affected, nil
}

func (s *Repository) TopicStat(
	ctx context.Context,
	typeID schema.CommentMessageType,
	itemID int64,
) (int32, error) {
	sqSelect := s.db.Select(schema.CommentTopicTableMessagesCol).
		From(schema.CommentTopicTable).
		Where(
			schema.CommentTopicTableTypeIDCol.Eq(typeID),
			schema.CommentTopicTableItemIDCol.Eq(itemID),
		)

	var messages int32

	success, err := sqSelect.ScanValContext(ctx, &messages)
	if err != nil {
		return 0, fmt.Errorf("comments.TopicStat: scan result: %w", err)
	}

	if !success {
		return 0, nil
	}

	return messages, nil
}

func (s *Repository) MessagesCountFromTimestamp(
	ctx context.Context, typeID schema.CommentMessageType, itemID int64, timestamp time.Time,
) (int32, error) {
	sqSelect := s.db.From(schema.CommentMessageTable).Where(
		schema.CommentMessageTableItemIDCol.Eq(itemID),
		schema.CommentMessageTableTypeIDCol.Eq(typeID),
		schema.CommentMessageTableDatetimeCol.Gt(timestamp),
	)

	cnt, err := sqSelect.CountContext(ctx)
	if err != nil {
		return 0, fmt.Errorf("comments.MessagesCountFromTimestamp: count rows: %w", err)
	}

	result, err := util.Count32(cnt)

	return result, errutil.Wrap(err, "comments.MessagesCountFromTimestamp: Count32")
}

type TopicStat struct {
	Messages    int32
	NewMessages int32
}

func (s *Repository) TopicStatForUser(
	ctx context.Context, typeID schema.CommentMessageType, itemID, userID int64,
) (TopicStat, error) {
	res, err := s.TopicsStatForUser(ctx, typeID, []int64{itemID}, userID)
	if err != nil {
		return TopicStat{}, err
	}

	return res[itemID], nil
}

func (s *Repository) TopicsStatForUser(
	ctx context.Context, typeID schema.CommentMessageType, itemIDs []int64, userID int64,
) (map[int64]TopicStat, error) {
	if len(itemIDs) == 0 {
		return nil, nil //nolint:nilnil // No items need topic statistics.
	}

	sqSelect := s.db.Select(schema.CommentTopicTableItemIDCol, schema.CommentTopicTableMessagesCol).
		From(schema.CommentTopicTable).
		Where(
			schema.CommentTopicTableTypeIDCol.Eq(typeID),
			schema.CommentTopicTableItemIDCol.In(itemIDs),
		)

	if userID > 0 {
		sqSelect = sqSelect.
			SelectAppend(schema.CommentTopicViewTableTimestampCol).
			LeftJoin(schema.CommentTopicViewTable, goqu.On(
				schema.CommentTopicTableTypeIDCol.Eq(schema.CommentTopicViewTableTypeIDCol),
				schema.CommentTopicTableItemIDCol.Eq(schema.CommentTopicViewTableItemIDCol),
				schema.CommentTopicViewTableUserIDCol.Eq(userID),
			))
	}

	var messages []struct {
		ItemID    int64 `db:"item_id"`
		Messages  int32
		Timestamp sql.NullTime
	}

	err := sqSelect.ScanStructsContext(ctx, &messages)
	if err != nil {
		return nil, fmt.Errorf("comments.TopicsStatForUser: scan rows: %w", err)
	}

	var (
		viewedRows []string
		viewedArgs []any
	)

	for _, message := range messages {
		if userID > 0 && message.Timestamp.Valid {
			viewedRows = append(viewedRows, "(?::bigint, ?::timestamptz)")
			viewedArgs = append(viewedArgs, message.ItemID, message.Timestamp.Time)
		}
	}

	unread, err := s.unreadTopicCounts(ctx, typeID, viewedRows, viewedArgs)
	if err != nil {
		return nil, err
	}

	res := make(map[int64]TopicStat, len(messages))
	for _, message := range messages {
		newMessages := message.Messages
		if userID > 0 && message.Timestamp.Valid {
			newMessages = unread[message.ItemID]
		}

		res[message.ItemID] = TopicStat{Messages: message.Messages, NewMessages: newMessages}
	}

	return res, nil
}

func (s *Repository) Count(
	ctx context.Context,
	options query.CommentMessageListOptions,
) (int32, error) {
	sqSelect, err := options.CountSelect(s.db, query.CommentMessageAlias)
	if err != nil {
		return 0, fmt.Errorf("comments.Count: CountSelect: %w", err)
	}

	var cnt int32

	success, err := sqSelect.ScanValContext(ctx, &cnt)
	if err != nil {
		return 0, fmt.Errorf("comments.Count: scan result: %w", err)
	}

	if !success {
		return 0, nil
	}

	return cnt, nil
}

func (s *Repository) MessagePage(
	ctx context.Context, messageID int64, perPage int32,
) (int64, schema.CommentMessageType, int32, error) {
	if perPage <= 0 {
		return 0, 0, 0, ErrInvalidPageSize
	}

	const name = "ancestors"

	ancestors := goqu.T(name)
	messages := s.db.From(schema.CommentMessageTable).Select(schema.CommentMessageTableIDCol,
		schema.CommentMessageTableParentIDCol, schema.CommentMessageTableTypeIDCol,
		schema.CommentMessageTableItemIDCol, schema.CommentMessageTableDatetimeCol)
	item := ancestors.Col(schema.CommentMessageTableItemIDColName)
	kind := ancestors.Col(schema.CommentMessageTableTypeIDColName)
	parent := ancestors.Col(schema.CommentMessageTableParentIDColName)
	seed := messages.Where(schema.CommentMessageTableIDCol.Eq(messageID))
	step := messages.Join(ancestors, goqu.On(schema.CommentMessageTableIDCol.Eq(parent),
		schema.CommentMessageTableItemIDCol.Eq(item), schema.CommentMessageTableTypeIDCol.Eq(kind)))
	// UNION stops malformed cycles. Compare both keys used by OrderByDateAsc.
	earlier := s.db.From(schema.CommentMessageTable).Select(goqu.COUNT(goqu.Star())).Where(
		schema.CommentMessageTableItemIDCol.Eq(item), schema.CommentMessageTableTypeIDCol.Eq(kind),
		schema.CommentMessageTableParentIDCol.IsNull(),
		goqu.L(
			"(?, ?) < (?, ?)",
			schema.CommentMessageTableDatetimeCol,
			schema.CommentMessageTableIDCol,
			ancestors.Col(
				schema.CommentMessageTableDatetimeColName,
			),
			ancestors.Col(schema.CommentMessageTableIDColName),
		))

	var row struct {
		ItemID  int64                     `db:"item_id"`
		TypeID  schema.CommentMessageType `db:"type_id"`
		Earlier int64                     `db:"earlier"`
	}

	found, err := s.db.From(ancestors).WithRecursive(name, seed.Union(step)).
		Select(item, kind, earlier.As("earlier")).Where(parent.IsNull()).ScanStructContext(ctx, &row)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("comments.MessagePage: find root: %w", err)
	}

	if !found {
		return 0, 0, 0, ErrMessageNotFound
	}

	page, err := util.Count32(row.Earlier/int64(perPage) + 1)

	return row.ItemID, row.TypeID, page, errutil.Wrap(err, "comments.MessagePage: page")
}

// FindCommentsContaining returns ids of non-deleted comments (any type - pictures, forums, items,
// ...) whose text contains any of names as a case-insensitive substring. Callers pass every
// localized spelling of a person's name, in every word order (see compliance.NamePermutations).
// Used by the GDPR SuppressAuthor flow to surface visitor comments that named a suppressed
// author, for moderator review via the existing report/moderation tooling - comments are
// third-party speech, so this only ever surfaces candidates, never edits or deletes anything.
func (s *Repository) FindCommentsContaining(
	ctx context.Context,
	names []string,
	after int64,
	limit uint,
) ([]int64, error) {
	conditions := query.MentionConditions(schema.CommentMessageTableMessageCol, names)
	if len(conditions) == 0 {
		return nil, nil
	}

	var ids []int64

	err := s.db.Select(schema.CommentMessageTableIDCol).
		From(schema.CommentMessageTable).
		Where(schema.CommentMessageTableDeletedCol.IsFalse(), goqu.Or(conditions...)).
		Where(schema.CommentMessageTableIDCol.Gt(after)).Limit(limit).Order(schema.CommentMessageTableIDCol.Asc()).
		ScanValsContext(ctx, &ids)

	return ids, errutil.Wrap(err, "comments.FindCommentsContaining: scan rows")
}

func (s *Repository) Message(
	ctx context.Context, messageID int64, fetchMessage, fetchVote, canViewIP bool,
) (*schema.CommentMessageRow, error) {
	row := schema.CommentMessageRow{}

	columns := s.columns(fetchMessage, fetchVote, canViewIP)

	success, err := s.db.Select(columns...).
		From(schema.CommentMessageTable).
		Where(schema.CommentMessageTableIDCol.Eq(messageID)).
		ScanStructContext(ctx, &row)
	if err != nil {
		return nil, fmt.Errorf("comments.Message: scan result: %w", err)
	}

	if !success {
		return nil, nil //nolint:nilnil // A missing row is a normal lookup result.
	}

	return &row, nil
}

func itemMessageRoute(itemID int64, itemTypeID schema.ItemTableItemTypeID) ([]string, error) {
	switch itemTypeID {
	case schema.ItemTableItemTypeIDTwins:
		return frontend.TwinsGroupRoute(itemID), nil
	case schema.ItemTableItemTypeIDMuseum:
		return frontend.MuseumRoute(itemID), nil
	case schema.ItemTableItemTypeIDVehicle,
		schema.ItemTableItemTypeIDEngine,
		schema.ItemTableItemTypeIDCategory,
		schema.ItemTableItemTypeIDBrand,
		schema.ItemTableItemTypeIDFactory,
		schema.ItemTableItemTypeIDPerson,
		schema.ItemTableItemTypeIDCopyright:
		// These types have no comment route. Unknown types use the same error.
	}

	return nil, fmt.Errorf("%w: for message `%v` item_type `%v`", errFailedToBuildURL, itemID, itemTypeID)
}

func (s *Repository) MessageRowRoute(
	ctx context.Context,
	kind schema.CommentMessageType,
	itemID, messageID int64,
) ([]string, error) {
	routes, err := s.MessageRoutes(ctx, []*schema.CommentMessageRow{{TypeID: kind, ItemID: itemID, ID: messageID}})
	if err != nil {
		return nil, err
	}

	route, ok := routes[messageID]
	if !ok {
		return nil, fmt.Errorf("%w: message %d", errFailedToBuildURL, messageID)
	}

	return route, nil
}

func (s *Repository) Paginator(request Request) *util.Paginator {
	columns := s.columns(request.FetchMessage, request.FetchVote, request.FetchIP)

	sqSelect := s.db.Select(columns...).
		From(schema.CommentMessageTable)

	if len(request.IDs) > 0 {
		sqSelect = sqSelect.Where(schema.CommentMessageTableIDCol.In(request.IDs))
	}

	if request.ItemID > 0 {
		sqSelect = sqSelect.Where(schema.CommentMessageTableItemIDCol.Eq(request.ItemID))
	}

	if request.TypeID > 0 {
		sqSelect = sqSelect.Where(schema.CommentMessageTableTypeIDCol.Eq(request.TypeID))
	}

	if request.ParentID > 0 {
		sqSelect = sqSelect.Where(schema.CommentMessageTableParentIDCol.Eq(request.ParentID))
	}

	if request.PicturesOfItemID > 0 {
		matches := s.db.From(schema.PictureItemTable).Select(goqu.V(1)).
			Join(schema.ItemParentCacheTable, goqu.On(
				schema.PictureItemTableItemIDCol.Eq(schema.ItemParentCacheTableItemIDCol))).
			Where(schema.ItemParentCacheTableParentIDCol.Eq(request.PicturesOfItemID),
				schema.PictureItemTablePictureIDCol.Eq(schema.CommentMessageTableItemIDCol))
		sqSelect = sqSelect.Where(
			schema.CommentMessageTableTypeIDCol.Eq(schema.CommentMessageTypeIDPictures),
			goqu.L("EXISTS ?", matches),
		)
	}

	if request.ExcludeDeleted {
		deletedTopics := s.db.From(schema.ForumsTopicsTable).
			Select(schema.ForumsTopicsTableIDCol).
			Where(schema.ForumsTopicsTableStatusCol.Eq(schema.ForumsTopicStatusDeleted))
		sqSelect = sqSelect.Where(
			schema.CommentMessageTableDeletedCol.IsFalse(),
			goqu.Or(
				schema.CommentMessageTableTypeIDCol.Neq(schema.CommentMessageTypeIDForums),
				schema.CommentMessageTableItemIDCol.NotIn(deletedTopics),
			),
		)
	}

	if request.NoParents {
		sqSelect = sqSelect.Where(schema.CommentMessageTableParentIDCol.IsNull())
	}

	if request.UserID > 0 {
		sqSelect = sqSelect.Where(schema.CommentMessageTableAuthorIDCol.Eq(request.UserID))
	}

	if request.ModeratorAttention > 0 {
		sqSelect = sqSelect.Where(
			schema.CommentMessageTableModeratorAttentionCol.Eq(request.ModeratorAttention),
		)
	}

	sqSelect = sqSelect.Order(request.order()...)

	return &util.Paginator{
		SQLSelect:         sqSelect,
		ItemCountPerPage:  request.PerPage,
		CurrentPageNumber: request.Page,
	}
}

func (s *Repository) TopAuthors(ctx context.Context, limit uint) ([]RatingUser, error) {
	rows := make([]RatingUser, 0)

	const volumeAlias = "volume"

	err := s.db.Select(
		schema.CommentMessageTableAuthorIDCol, goqu.SUM(schema.CommentMessageTableVoteCol).As(volumeAlias),
	).
		From(schema.CommentMessageTable).
		Join(schema.UserTable, goqu.On(schema.CommentMessageTableAuthorIDCol.Eq(schema.UserTableIDCol))).
		Where(schema.UserTableDeletedCol.IsFalse()).
		GroupBy(schema.CommentMessageTableAuthorIDCol).
		Order(goqu.C(volumeAlias).Desc(), schema.CommentMessageTableAuthorIDCol.Asc()).
		Limit(limit).
		ScanStructsContext(ctx, &rows)

	return rows, errutil.Wrap(err, "comments.TopAuthors: scan rows")
}

func (s *Repository) AuthorsFans(
	ctx context.Context,
	userID int64,
	limit uint,
) ([]RatingFan, error) {
	rows := make([]RatingFan, 0)

	const volumeAlias = "volume"

	err := s.db.Select(schema.CommentVoteTableUserIDCol, goqu.COUNT(goqu.Star()).As(volumeAlias)).
		From(schema.CommentVoteTable).
		Join(schema.CommentMessageTable, goqu.On(
			schema.CommentVoteTableCommentIDCol.Eq(schema.CommentMessageTableIDCol),
		)).
		Join(schema.UserTable, goqu.On(schema.CommentVoteTableUserIDCol.Eq(schema.UserTableIDCol))).
		Where(
			schema.CommentVoteTableVoteCol.Gt(0),
			schema.CommentMessageTableAuthorIDCol.Eq(userID),
			schema.UserTableDeletedCol.IsFalse(),
		).
		GroupBy(schema.CommentVoteTableUserIDCol).
		Order(goqu.C(volumeAlias).Desc(), schema.CommentVoteTableUserIDCol.Asc()).
		Limit(limit).
		ScanStructsContext(ctx, &rows)

	return rows, errutil.Wrap(err, "comments.AuthorsFans: scan rows")
}

// MovePictureMessagesTx runs with both picture rows locked by the replacement.
func MovePictureMessagesTx(ctx context.Context, tx *goqu.TxDatabase, source, destination int64) error {
	const kind = schema.CommentMessageTypeIDPictures

	_, err := tx.Update(schema.CommentMessageTable).
		Set(goqu.Record{schema.CommentMessageTableItemIDColName: destination}).
		Where(schema.CommentMessageTableTypeIDCol.Eq(kind), schema.CommentMessageTableItemIDCol.Eq(source)).
		Executor().
		ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("move picture comments: %w", err)
	}

	if err := movePictureTopicReaders(ctx, tx, source, destination); err != nil {
		return err
	}

	if err := refreshTopic(ctx, tx, kind, source); err != nil {
		return err
	}

	return refreshTopic(ctx, tx, kind, destination)
}

func (s *Repository) DeleteTopic(
	ctx context.Context,
	typeID schema.CommentMessageType,
	itemID int64,
) error {
	return s.withCommentTx(ctx, func(tx *goqu.TxDatabase) error {
		return DeleteTopicTx(ctx, tx, typeID, itemID)
	})
}

// DeleteTopicTx removes a discussion in the same transaction as its parent object.
func DeleteTopicTx(ctx context.Context, tx *goqu.TxDatabase, typeID schema.CommentMessageType, itemID int64) error {
	_, err := tx.Delete(schema.CommentMessageTable).Where(
		schema.CommentMessageTableTypeIDCol.Eq(typeID),
		schema.CommentMessageTableItemIDCol.Eq(itemID),
	).Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("comments.DeleteTopic: delete messages: %w", err)
	}

	_, err = tx.Delete(schema.CommentTopicTable).Where(
		schema.CommentTopicTableTypeIDCol.Eq(typeID),
		schema.CommentTopicTableItemIDCol.Eq(itemID),
	).Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("comments.DeleteTopic: delete topic: %w", err)
	}

	_, err = tx.Delete(schema.CommentTopicViewTable).Where(
		schema.CommentTopicViewTableTypeIDCol.Eq(typeID),
		schema.CommentTopicViewTableItemIDCol.Eq(itemID),
	).Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("comments.DeleteTopic: delete views: %w", err)
	}

	_, err = tx.Delete(schema.CommentTopicSubscribeTable).Where(
		schema.CommentTopicSubscribeTableTypeIDCol.Eq(typeID),
		schema.CommentTopicSubscribeTableItemIDCol.Eq(itemID),
	).Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("comments.DeleteTopic: delete subscriptions: %w", err)
	}

	return nil
}

// A topic may not have a statistics row yet. Serialize recounts even for the first two posts.
func lockTopic(ctx context.Context, tx *goqu.TxDatabase, kind schema.CommentMessageType, itemID int64) error {
	_, err := tx.Select(goqu.Func("pg_advisory_xact_lock", kind, itemID)).Executor().ExecContext(ctx)

	return errutil.Wrap(err, "lock comment topic")
}

func incrementTopic(ctx context.Context, tx *goqu.TxDatabase, kind schema.CommentMessageType, id int64) error {
	if err := lockTopic(ctx, tx, kind, id); err != nil {
		return err
	}

	_, err := tx.Insert(schema.CommentTopicTable).Rows(goqu.Record{
		schema.CommentTopicTableItemIDColName:     id,
		schema.CommentTopicTableTypeIDColName:     kind,
		schema.CommentTopicTableLastUpdateColName: schema.Now(),
		schema.CommentTopicTableMessagesColName:   1,
	}).OnConflict(goqu.DoUpdate(schema.CommentTopicTableItemIDColName+","+schema.CommentTopicTableTypeIDColName,
		goqu.Record{
			schema.CommentTopicTableLastUpdateColName: goqu.Func(
				greatest,
				schema.CommentTopicTableLastUpdateCol,
				schema.Now(),
			),
			schema.CommentTopicTableMessagesColName: goqu.L(incrementSQL, schema.CommentTopicTableMessagesCol),
		})).Executor().ExecContext(ctx)

	return errutil.Wrap(err, "increment topic statistics")
}

func retireEmptyForum(ctx context.Context, tx *goqu.TxDatabase, id int64) error {
	// A move may already own the topic and be waiting for our message lock.
	var locked int64

	_, err := tx.From(schema.ForumsTopicsTable).Select(schema.ForumsTopicsTableIDCol).
		Where(schema.ForumsTopicsTableIDCol.Eq(id)).ForUpdate(goqu.NoWait).ScanValContext(ctx, &locked)
	if err != nil {
		return fmt.Errorf("lock empty topic: %w", err)
	}

	_, err = tx.Update(schema.ForumsTopicsTable).Set(goqu.Record{
		schema.ForumsTopicsTableStatusColName:    schema.ForumsTopicStatusDeleted,
		schema.ForumsTopicsTableDeletedAtColName: schema.Now(),
	}).Where(schema.ForumsTopicsTableIDCol.Eq(id), schema.ForumsTopicsTableStatusCol.Neq(schema.ForumsTopicStatusDeleted)).
		Executor().ExecContext(ctx)

	return errutil.Wrap(err, "retire empty forum topic")
}

func refreshTopic(ctx context.Context, tx *goqu.TxDatabase, commentType schema.CommentMessageType, itemID int64) error {
	if err := lockTopic(ctx, tx, commentType, itemID); err != nil {
		return err
	}

	st := struct {
		MessagesCount int           `db:"count"`
		LastUpdate    *sql.NullTime `db:"last_update"`
	}{}

	success, err := tx.Select(
		goqu.COUNT(goqu.Star()).As("count"),
		goqu.MAX(schema.CommentMessageTableDatetimeCol).As("last_update"),
	).
		From(schema.CommentMessageTable).
		Where(
			schema.CommentMessageTableTypeIDCol.Eq(commentType),
			schema.CommentMessageTableItemIDCol.Eq(itemID),
		).
		ScanStructContext(ctx, &st)
	if err != nil {
		return fmt.Errorf("comments.updateTopicStat: scan result: %w", err)
	}

	if !success {
		return sql.ErrNoRows
	}

	if st.MessagesCount <= 0 {
		if commentType == schema.CommentMessageTypeIDForums {
			if err := retireEmptyForum(ctx, tx, itemID); err != nil {
				return err
			}
		}

		_, err = tx.Delete(schema.CommentTopicTable).Where(
			schema.CommentTopicTableTypeIDCol.Eq(commentType),
			schema.CommentTopicTableItemIDCol.Eq(itemID),
		).Executor().ExecContext(ctx)

		return errutil.Wrap(err, "comments.updateTopicStat: execute statement")
	}

	if st.LastUpdate.Valid {
		_, err = tx.Insert(schema.CommentTopicTable).Rows(goqu.Record{
			schema.CommentTopicTableItemIDColName:     itemID,
			schema.CommentTopicTableTypeIDColName:     commentType,
			schema.CommentTopicTableLastUpdateColName: st.LastUpdate.Time,
			schema.CommentTopicTableMessagesColName:   st.MessagesCount,
		}).OnConflict(goqu.DoUpdate(
			schema.CommentTopicTableItemIDColName+","+schema.CommentTopicTableTypeIDColName,
			goqu.Record{
				schema.CommentTopicTableLastUpdateColName: schema.Excluded(schema.CommentTopicTableLastUpdateColName),
				schema.CommentTopicTableMessagesColName:   schema.Excluded(schema.CommentTopicTableMessagesColName),
			},
		)).Executor().ExecContext(ctx)
	}

	return errutil.Wrap(err, "comments.updateTopicStat: execute statement")
}

func (s *Repository) userURL(userID int64, identity *string, lang string) (string, error) {
	uri, err := s.hostManager.URIByLanguage(lang)
	if err != nil {
		return "", fmt.Errorf("comments.userURL: URIByLanguage: %w", err)
	}

	return frontend.UserURL(uri, userID, identity), nil
}

func (s *Repository) withCommentTx(ctx context.Context, mutate func(*goqu.TxDatabase) error) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return fmt.Errorf("begin comment transaction: %w", err)
	}

	defer func() { _ = tx.Rollback() }()

	if err := mutate(tx); err != nil {
		return err
	}

	return errutil.Wrap(tx.Commit(), "commit comment transaction")
}

func deleteByAuthor(ctx context.Context, tx *goqu.TxDatabase, commentID, byUserID int64, result *Deletion) error {
	var row schema.CommentMessageRow

	found, err := tx.Select(
		schema.CommentMessageTableIDCol, schema.CommentMessageTableAuthorIDCol,
		schema.CommentMessageTableDeletedCol,
		schema.CommentMessageTableModeratorAttentionCol,
		schema.CommentMessageTableTypeIDCol, schema.CommentMessageTableItemIDCol,
		schema.CommentMessageTableParentIDCol,
	).
		From(schema.CommentMessageTable).
		Where(schema.CommentMessageTableIDCol.Eq(commentID)).ForUpdate(goqu.Wait).
		ScanStructContext(ctx, &row)
	if err != nil {
		return fmt.Errorf("comments.DeleteMessageByAuthor: scan result: %w", err)
	}

	if !found {
		return ErrMessageNotFound
	}

	if !row.AuthorID.Valid || row.AuthorID.Int64 != byUserID {
		return ErrNotMessageAuthor
	}

	if row.Deleted {
		return nil
	}

	if row.ModeratorAttention == schema.CommentMessageModeratorAttentionRequired {
		return ErrMessageLocked
	}

	// Inspect actual replies after acquiring the same lock used when posting a reply.
	hasReplies, err := commentHasReplies(ctx, tx, commentID)
	if err != nil {
		return err
	}

	if hasReplies {
		_, err = tx.Update(schema.CommentMessageTable).
			Set(goqu.Record{
				schema.CommentMessageTableDeletedColName:    true,
				schema.CommentMessageTableDeletedByColName:  byUserID,
				schema.CommentMessageTableDeleteDateColName: schema.Now(),
			}).
			Where(schema.CommentMessageTableIDCol.Eq(commentID)).
			Executor().ExecContext(ctx)

		return errutil.Wrap(err, "comments.DeleteMessageByAuthor: execute statement")
	}

	if err := deleteLeafComment(ctx, tx, row); err != nil {
		return err
	}

	result.Removed = true
	if row.TypeID == schema.CommentMessageTypeIDForums {
		_, err = tx.From(schema.ForumsTopicsTable).
			Select(schema.ForumsTopicsTableStatusCol.Eq(schema.ForumsTopicStatusDeleted)).
			Where(schema.ForumsTopicsTableIDCol.Eq(row.ItemID)).
			ScanValContext(ctx, &result.TopicDeleted)

		return errutil.Wrap(err, "read retired topic")
	}

	return nil
}

func expiredComment() exp.Expression {
	return goqu.And(schema.CommentMessageTableDeletedCol.IsTrue(),
		schema.CommentMessageTableDeleteDateCol.Lt(goqu.L("? - ? * interval '1 day'", schema.Now(), deleteTTLDays)))
}

func removeExpiredComment(ctx context.Context, tx *goqu.TxDatabase, id int64) (bool, error) {
	// A moderator may have restored or re-deleted this comment after the initial scan.
	var row schema.CommentMessageRow

	found, err := tx.Select(schema.CommentMessageTableIDCol, schema.CommentMessageTableTypeIDCol,
		schema.CommentMessageTableItemIDCol, schema.CommentMessageTableParentIDCol).
		From(schema.CommentMessageTable).Where(schema.CommentMessageTableIDCol.Eq(id), expiredComment()).
		ForUpdate(goqu.Wait).ScanStructContext(ctx, &row)
	if err != nil {
		return false, fmt.Errorf("lock expired comment: %w", err)
	}

	if !found {
		return false, nil
	}

	hasReplies, err := commentHasReplies(ctx, tx, id)
	if err != nil || hasReplies {
		return false, err
	}

	return true, deleteLeafComment(ctx, tx, row)
}

func commentHasReplies(ctx context.Context, tx *goqu.TxDatabase, commentID int64) (bool, error) {
	var replyID int64

	hasReplies, err := tx.Select(schema.CommentMessageTableIDCol).From(schema.CommentMessageTable).
		Where(schema.CommentMessageTableParentIDCol.Eq(commentID)).Limit(1).ScanValContext(ctx, &replyID)
	if err != nil {
		return false, fmt.Errorf("check comment replies: %w", err)
	}

	return hasReplies, nil
}

func deleteLeafComment(ctx context.Context, tx *goqu.TxDatabase, row schema.CommentMessageRow) error {
	_, err := tx.Delete(schema.CommentMessageTable).
		Where(schema.CommentMessageTableIDCol.Eq(row.ID)).Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("delete leaf comment: %w", err)
	}

	if row.ParentID.Valid {
		// Serialize sibling deletions before taking a fresh snapshot for the count.
		var id int64

		_, err := tx.Select(schema.CommentMessageTableIDCol).From(schema.CommentMessageTable).
			Where(schema.CommentMessageTableIDCol.Eq(row.ParentID.Int64)).ForUpdate(goqu.Wait).ScanValContext(ctx, &id)
		if err != nil {
			return fmt.Errorf("lock comment parent: %w", err)
		}

		if err := updateMessageRepliesCount(ctx, tx, row.ParentID.Int64); err != nil {
			return err
		}
	}

	if err := refreshTopic(ctx, tx, row.TypeID, row.ItemID); err != nil {
		return err
	}

	return updateForumMessages(ctx, tx, row.TypeID, row.ItemID, false)
}

func updateForumMessages(
	ctx context.Context,
	tx *goqu.TxDatabase,
	kind schema.CommentMessageType,
	id int64,
	added bool,
) error {
	if kind != schema.CommentMessageTypeIDForums {
		return nil
	}

	// Inserts already hold a shared topic lock. A deletion holds the message
	// first, so avoid waiting behind a move that may need the same message.
	var theme sql.NullInt64

	found, err := tx.Select(schema.ForumsTopicsTableThemeIDCol).From(schema.ForumsTopicsTable).
		Where(schema.ForumsTopicsTableIDCol.Eq(id)).ForShare(goqu.NoWait).ScanValContext(ctx, &theme)
	if err != nil {
		return fmt.Errorf("find forum theme: %w", err)
	}

	if !found || !theme.Valid {
		return nil
	}

	if !added {
		return errutil.Wrap(forumstats.Refresh(ctx, tx, theme.Int64), "refresh forum message counts")
	}

	themes, err := forumstats.LockThemes(ctx, tx, theme.Int64)
	if err != nil {
		return fmt.Errorf("lock forum ancestors: %w", err)
	}

	if len(themes) == 0 {
		return nil
	}

	_, err = tx.Update(schema.ForumsThemesTable).Set(goqu.Record{
		schema.ForumsThemesTableMessagesColName: goqu.L(incrementSQL, schema.ForumsThemesTableMessagesCol),
	}).Where(schema.ForumsThemesTableIDCol.In(themes)).Executor().ExecContext(ctx)

	return errutil.Wrap(err, "increment forum message counts")
}

func (s *Repository) columns(fetchMessage, fetchVote, fetchIP bool) []any {
	columns := []any{
		schema.CommentMessageTableRepliesCountCol,
		schema.CommentMessageTableIDCol,
		schema.CommentMessageTableTypeIDCol,
		schema.CommentMessageTableItemIDCol,
		schema.CommentMessageTableParentIDCol,
		schema.CommentMessageTableDatetimeCol,
		schema.CommentMessageTableUpdatedAtCol,
		schema.CommentMessageTableDeleteDateCol,
		schema.CommentMessageTableDeletedCol,
		schema.CommentMessageTableModeratorAttentionCol,
		schema.CommentMessageTableAuthorIDCol,
	}

	if fetchIP {
		columns = append(columns, schema.CommentMessageTableIPCol)
	}

	if fetchMessage {
		columns = append(columns, schema.CommentMessageTableMessageCol)
	}

	if fetchVote {
		columns = append(columns, schema.CommentMessageTableVoteCol)
	}

	return columns
}

func (s *Repository) unreadTopicCounts(
	ctx context.Context,
	typeID schema.CommentMessageType,
	viewedRows []string,
	viewedArgs []any,
) (map[int64]int32, error) {
	unread := make(map[int64]int32, len(viewedRows))
	if len(viewedRows) > 0 {
		var rows []struct {
			ItemID int64 `db:"item_id"`
			Count  int32 `db:"new_messages"`
		}

		// Use the captured timestamps, as the per-topic implementation did. Reading
		// the view table again could observe a concurrent mark-as-read operation.
		viewed := goqu.L(
			"(VALUES "+strings.Join(viewedRows, ", ")+") AS viewed(item_id, timestamp)", viewedArgs...,
		)

		err := s.db.From(schema.CommentMessageTable).
			Join(viewed, goqu.On(schema.CommentMessageTableItemIDCol.Eq(goqu.I("viewed.item_id")))).
			Select(schema.CommentMessageTableItemIDCol, goqu.COUNT(goqu.Star()).As("new_messages")).
			Where(schema.CommentMessageTableTypeIDCol.Eq(typeID),
				schema.CommentMessageTableDatetimeCol.Gt(goqu.I("viewed.timestamp"))).
			GroupBy(schema.CommentMessageTableItemIDCol).ScanStructsContext(ctx, &rows)
		if err != nil {
			return nil, fmt.Errorf("read unread topics: %w", err)
		}

		for _, row := range rows {
			unread[row.ItemID] = row.Count
		}
	}

	return unread, nil
}

func checkPicture(ctx context.Context, ds *goqu.SelectDataset, id int64) error {
	var pictureStatus schema.PictureStatus

	found, err := ds.Select(schema.PictureTableStatusCol).
		Where(schema.PictureTableIDCol.Eq(id)).
		ScanValContext(ctx, &pictureStatus)
	if err != nil {
		return fmt.Errorf("check comment picture: %w", err)
	}

	if !found {
		return sql.ErrNoRows
	}

	if pictureStatus == schema.PictureStatusRemoved {
		return ErrPictureRemoved
	}

	return nil
}

func lockCommentTarget(ctx context.Context, tx *goqu.TxDatabase, opts AddOptions) error {
	err := checkTarget(ctx, tx.Select(goqu.V(1)).ForShare(goqu.Wait), opts.TypeID, opts.ItemID)
	if opts.ResolveParent && opts.ParentID > 0 && errors.Is(err, ErrForumsTopicClosed) {
		// The topic is locked. completeMessage rolls the reply back unless the parent still needs attention.
		err = nil
	}

	if opts.TypeID == schema.CommentMessageTypeIDForums && errors.Is(err, sql.ErrNoRows) {
		return ErrForumsTopicClosed
	}

	if err != nil {
		return err
	}

	if opts.ParentID == 0 {
		return nil
	}

	deleted := false

	success, err := tx.Select(schema.CommentMessageTableDeletedCol).
		From(schema.CommentMessageTable).
		Where(
			schema.CommentMessageTableTypeIDCol.Eq(opts.TypeID),
			schema.CommentMessageTableItemIDCol.Eq(opts.ItemID),
			schema.CommentMessageTableIDCol.Eq(opts.ParentID),
		).ForUpdate(goqu.Wait).
		ScanValContext(ctx, &deleted)
	if err != nil {
		return fmt.Errorf("comments.Add: scan result: %w", err)
	}

	if !success {
		return ErrMessageNotFound
	}

	if deleted {
		return ErrMessageIsDeleted
	}

	return nil
}

func updateTopicView(
	ctx context.Context, tx *goqu.TxDatabase, typeID schema.CommentMessageType, itemID, userID int64, boundary any,
) error {
	_, err := tx.Insert(schema.CommentTopicViewTable).Rows(goqu.Record{
		schema.CommentTopicViewTableUserIDColName:    userID,
		schema.CommentTopicViewTableTypeIDColName:    typeID,
		schema.CommentTopicViewTableItemIDColName:    itemID,
		schema.CommentTopicViewTableTimestampColName: boundary,
	}).OnConflict(goqu.DoUpdate(schema.CommentTopicViewTableUserIDColName+","+
		schema.CommentTopicViewTableTypeIDColName+","+schema.CommentTopicViewTableItemIDColName,
		goqu.Record{
			schema.CommentTopicViewTableTimestampColName: schema.Excluded(schema.CommentTopicViewTableTimestampColName),
		}).
		Where(schema.CommentTopicViewTableTimestampCol.Lt(schema.Excluded(schema.CommentTopicViewTableTimestampColName))),
	).Executor().ExecContext(ctx)

	return errutil.Wrap(err, "comments.UpdateTopicView: execute statement")
}
