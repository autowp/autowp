package comments

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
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
	idErrorFormat          = "%w: `%v`"
	notExistsSQL           = "NOT EXISTS (?)"
)

var (
	ErrInvalidPageSize   = errors.New("invalid page size")
	errUnknownTypeID     = errors.New("unknown type_id")
	errArticleNotFound   = errors.New("article not found")
	ErrMessageNotFound   = errors.New("message not found")
	ErrMessageIsDeleted  = errors.New("message is deleted")
	ErrVoteLimit         = errors.New("today vote limit reached")
	errInvalidType       = errors.New("invalid type")
	errPictureNotFound   = errors.New("picture not found")
	errItemNotFound      = errors.New("item not found")
	errSelfVote          = errors.New("self-vote forbidden")
	errFailedToBuildURL  = errors.New("failed to build URL")
	errNoRowsReturned    = errors.New("no rows returned")
	ErrPictureRemoved    = errors.New("picture is removed")
	errForumsTopicClosed = errors.New("forum topic is closed")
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
	ItemID             int64
	TypeID             schema.CommentMessageType
	ParentID           int64
	NoParents          bool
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
		Where(schema.CommentVoteTableCommentIDCol.Eq(id)).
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
	ctx context.Context, userID int64, commentsType schema.CommentMessageType, itemID int64,
) error {
	_, err := s.db.Insert(schema.CommentTopicViewTable).Rows(goqu.Record{
		schema.CommentTopicViewTableUserIDColName:    userID,
		schema.CommentTopicViewTableTypeIDColName:    commentsType,
		schema.CommentTopicViewTableItemIDColName:    itemID,
		schema.CommentTopicViewTableTimestampColName: schema.Now(),
	}).OnConflict(
		goqu.DoUpdate(
			schema.CommentTopicViewTableUserIDColName+","+
				schema.CommentTopicViewTableTypeIDColName+","+
				schema.CommentTopicViewTableItemIDColName,
			goqu.Record{
				schema.CommentTopicViewTableTimestampColName: schema.Now(),
			},
		)).Executor().ExecContext(ctx)

	return errutil.Wrap(err, "comments.View: execute statement")
}

func (s *Repository) QueueDeleteMessage(
	ctx context.Context,
	commentID, byUserID int64,
	reason string,
) error {
	var author sql.NullInt64

	changed := false

	err := s.withCommentTx(ctx, func(tx *goqu.TxDatabase) error {
		var row schema.CommentMessageRow

		found, err := tx.Select(schema.CommentMessageTableModeratorAttentionCol, schema.CommentMessageTableAuthorIDCol,
			schema.CommentMessageTableDeletedCol).From(schema.CommentMessageTable).
			Where(schema.CommentMessageTableIDCol.Eq(commentID)).ForUpdate(goqu.Wait).ScanStructContext(ctx, &row)
		if err != nil {
			return fmt.Errorf("lock comment for deletion: %w", err)
		}

		if !found {
			return ErrMessageNotFound
		}

		if row.Deleted {
			return nil
		}

		if row.ModeratorAttention == schema.CommentMessageModeratorAttentionRequired {
			return ErrMessageLocked
		}

		author = row.AuthorID
		changed = true
		_, err = tx.Update(schema.CommentMessageTable).Set(goqu.Record{
			schema.CommentMessageTableDeletedColName:      true,
			schema.CommentMessageTableDeletedByColName:    byUserID,
			schema.CommentMessageTableDeleteDateColName:   schema.Now(),
			schema.CommentMessageTableDeleteReasonColName: sql.NullString{String: reason, Valid: reason != ""},
		}).Where(schema.CommentMessageTableIDCol.Eq(commentID)).Executor().ExecContext(ctx)

		return errutil.Wrap(err, "mark comment deleted")
	})
	if err != nil || !changed {
		return err
	}

	followup, cancel := context.WithTimeout(context.WithoutCancel(ctx), commentFollowupTimeout)
	defer cancel()

	if err := s.notifyCommentDeleted(followup, author, byUserID, reason); err != nil {
		slog.ErrorContext(followup, "comment deletion notification failed", "comment_id", commentID, "error", err)
	}

	return nil
}

func (s *Repository) RestoreMessage(ctx context.Context, commentID int64) error {
	result, err := s.db.Update(schema.CommentMessageTable).Set(goqu.Record{
		schema.CommentMessageTableDeletedColName:      false,
		schema.CommentMessageTableDeleteDateColName:   nil,
		schema.CommentMessageTableDeletedByColName:    nil,
		schema.CommentMessageTableDeleteReasonColName: nil,
	}).Where(schema.CommentMessageTableIDCol.Eq(commentID)).Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("restore comment: %w", err)
	}

	count, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count restored comments: %w", err)
	}

	if count == 0 {
		return ErrMessageNotFound
	}

	return nil
}

// UpdateMessage lets the author rewrite their own comment. Fails if the caller isn't the author,
// the comment is deleted, or a moderator has flagged it. Edits within commentEditGracePeriod of
// posting stay silent; later ones set updated_at, which drives the "edited" marker.
func (s *Repository) UpdateMessage(ctx context.Context, commentID, byUserID int64, message string) error {
	return s.withCommentTx(ctx, func(tx *goqu.TxDatabase) error {
		var row struct {
			AuthorID           sql.NullInt64                           `db:"author_id"`
			Deleted            bool                                    `db:"deleted"`
			ModeratorAttention schema.CommentMessageModeratorAttention `db:"moderator_attention"`
			CreatedAt          time.Time                               `db:"datetime"`
		}

		found, err := tx.Select(
			schema.CommentMessageTableAuthorIDCol,
			schema.CommentMessageTableDeletedCol,
			schema.CommentMessageTableModeratorAttentionCol,
			schema.CommentMessageTableDatetimeCol,
		).
			From(schema.CommentMessageTable).
			Where(schema.CommentMessageTableIDCol.Eq(commentID)).
			ForUpdate(goqu.Wait).ScanStructContext(ctx, &row)
		if err != nil {
			return fmt.Errorf("comments.UpdateMessage: scan result: %w", err)
		}

		if !found {
			return ErrMessageNotFound
		}

		if !row.AuthorID.Valid || row.AuthorID.Int64 != byUserID {
			return ErrNotMessageAuthor
		}

		if row.Deleted {
			return ErrMessageIsDeleted
		}

		if row.ModeratorAttention == schema.CommentMessageModeratorAttentionRequired {
			return ErrMessageLocked
		}

		set := goqu.Record{schema.CommentMessageTableMessageColName: message}
		if time.Since(row.CreatedAt) > commentEditGracePeriod {
			set[schema.CommentMessageTableUpdatedAtColName] = schema.Now()
		}

		_, err = tx.Update(schema.CommentMessageTable).
			Set(set).
			Where(schema.CommentMessageTableIDCol.Eq(commentID)).
			Executor().ExecContext(ctx)

		return errutil.Wrap(err, "comments.UpdateMessage: execute statement")
	})
}

// DeleteMessageByAuthor removes the author's own comment: a hard delete when nothing hangs off
// it, a tombstone (deleted flag, no reason, no PM) when it has replies so the thread stays
// readable. Idempotent if already deleted.
func (s *Repository) DeleteMessageByAuthor(ctx context.Context, commentID, byUserID int64) error {
	return s.withCommentTx(ctx, func(tx *goqu.TxDatabase) error {
		return deleteByAuthor(ctx, tx, commentID, byUserID)
	})
}

func (s *Repository) GetCommentType(
	ctx context.Context,
	commentID int64,
) (schema.CommentMessageType, error) {
	var commentType schema.CommentMessageType

	success, err := s.db.Select(schema.CommentMessageTableTypeIDCol).
		From(schema.CommentMessageTable).
		Where(schema.CommentMessageTableIDCol.Eq(commentID)).
		ScanValContext(ctx, &commentType)
	if err != nil {
		return commentType, fmt.Errorf("comments.GetCommentType: scan result: %w", err)
	}

	if !success {
		return commentType, sql.ErrNoRows
	}

	return commentType, nil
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
	if vote > 0 {
		vote = 1
	} else {
		vote = -1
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
			return errSelfVote
		}

		changed, err := saveVote(ctx, tx, userID, commentID, vote)
		if err != nil {
			return err
		}

		if !changed {
			total = row.Vote

			return nil
		}

		total, err = updateVote(ctx, tx, commentID)

		return err
	})
	if err != nil {
		return 0, err
	}

	return total, nil
}

func saveVote(ctx context.Context, tx *goqu.TxDatabase, userID, commentID int64, vote int32) (bool, error) {
	res, err := tx.Insert(schema.CommentVoteTable).Rows(goqu.Record{
		schema.CommentVoteTableCommentIDColName: commentID,
		schema.CommentVoteTableUserIDColName:    userID,
		schema.CommentVoteTableVoteColName:      vote,
	}).OnConflict(goqu.DoUpdate(
		schema.CommentVoteTableCommentIDColName+","+schema.CommentVoteTableUserIDColName,
		goqu.Record{
			schema.CommentVoteTableVoteColName: vote,
		},
	).Where(schema.CommentVoteTableVoteCol.Neq(vote))).Executor().ExecContext(ctx)
	if err != nil {
		return false, fmt.Errorf("save vote: %w", err)
	}

	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("check vote change: %w", err)
	}

	if n == 0 {
		return false, nil
	}

	var remaining int

	found, err := tx.Update(schema.UserTable).
		Set(goqu.Record{schema.UserTableVotesLeftColName: goqu.L("? - 1", schema.UserTableVotesLeftCol)}).
		Where(schema.UserTableIDCol.Eq(userID), schema.UserTableVotesLeftCol.Gt(0)).
		Returning(schema.UserTableVotesLeftCol).
		Executor().
		ScanValContext(ctx, &remaining)
	if err != nil {
		return false, fmt.Errorf("charge vote: %w", err)
	}

	if !found {
		return false, ErrVoteLimit
	}

	return true, nil
}

func completeMessage(ctx context.Context, tx *goqu.TxDatabase, id int64) error {
	_, err := tx.Update(schema.CommentMessageTable).
		Set(goqu.Record{
			schema.CommentMessageTableModeratorAttentionColName: schema.CommentMessageModeratorAttentionCompleted,
		}).
		Where(
			schema.CommentMessageTableIDCol.Eq(id),
			schema.CommentMessageTableModeratorAttentionCol.Eq(schema.CommentMessageModeratorAttentionRequired),
		).
		Executor().ExecContext(ctx)

	return errutil.Wrap(err, "comments.CompleteMessage: execute statement")
}

type AddOptions struct {
	TypeID             schema.CommentMessageType
	ItemID             int64
	ParentID           int64
	UserID             int64
	Message            string
	RemoteAddr         string
	ModeratorAttention bool
	ResolveParent      bool
	RecordActivity     bool
}

func (s *Repository) Add(ctx context.Context, opts AddOptions) (int64, error) {
	var (
		messageID int64
		notify    func()
	)

	err := s.withCommentTx(ctx, func(tx *goqu.TxDatabase) error {
		var err error

		messageID, err = insertComment(ctx, tx, opts)
		if err != nil {
			return err
		}

		if opts.ResolveParent && opts.ParentID > 0 {
			if err := completeMessage(ctx, tx, opts.ParentID); err != nil {
				return err
			}
		}

		if err := refreshForumMessages(ctx, tx, opts.TypeID, opts.ItemID); err != nil {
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
		err = updateMessageRepliesCount(ctx, tx, opts.ParentID)
		if err != nil {
			return 0, err
		}
	}

	err = refreshTopic(ctx, tx, opts.TypeID, opts.ItemID)
	if err != nil {
		return 0, err
	}

	err = updateTopicView(ctx, tx, opts.TypeID, opts.ItemID, opts.UserID)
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

func updateTopicView(
	ctx context.Context, tx *goqu.TxDatabase, typeID schema.CommentMessageType, itemID, userID int64,
) error {
	_, err := tx.Insert(schema.CommentTopicViewTable).Rows(goqu.Record{
		schema.CommentTopicViewTableUserIDColName:    userID,
		schema.CommentTopicViewTableTypeIDColName:    typeID,
		schema.CommentTopicViewTableItemIDColName:    itemID,
		schema.CommentTopicViewTableTimestampColName: schema.Now(),
	}).OnConflict(goqu.DoUpdate(
		schema.CommentTopicViewTableUserIDColName+
			","+schema.CommentTopicViewTableTypeIDColName+
			","+schema.CommentTopicViewTableItemIDColName,
		goqu.Record{
			schema.CommentTopicViewTableTimestampColName: schema.Now(),
		},
	)).Executor().ExecContext(ctx)

	return errutil.Wrap(err, "comments.UpdateTopicView: execute statement")
}

func (s *Repository) AssertItem(
	ctx context.Context,
	typeID schema.CommentMessageType,
	itemID int64,
) error {
	var (
		err     error
		val     int
		success bool
	)

	switch typeID {
	case schema.CommentMessageTypeIDPictures:
		return checkPicture(ctx, s.db.From(schema.PictureTable), itemID)

	case schema.CommentMessageTypeIDItems:
		success, err = s.db.Select(goqu.L("1")).From(schema.ItemTable).
			Where(schema.ItemTableIDCol.Eq(itemID)).ScanValContext(ctx, &val)

	case schema.CommentMessageTypeIDVotings:
		success, err = s.db.Select(goqu.L("1")).From(schema.VotingTable).
			Where(schema.VotingTableIDCol.Eq(itemID)).ScanValContext(ctx, &val)

	case schema.CommentMessageTypeIDArticles:
		success, err = s.db.Select(goqu.L("1")).From(schema.ArticleTable).
			Where(schema.ArticleTableIDCol.Eq(itemID)).ScanValContext(ctx, &val)

	case schema.CommentMessageTypeIDForums:
		var topicStatus schema.ForumsTopicStatus

		success, err = s.db.Select(schema.ForumsTopicsTableStatusCol).From(schema.ForumsTopicsTable).
			Where(schema.ForumsTopicsTableIDCol.Eq(itemID)).ScanValContext(ctx, &topicStatus)
		if err != nil {
			return fmt.Errorf("comments.AssertItem: scan result: %w", err)
		}

		if !success {
			return sql.ErrNoRows
		}

		if topicStatus != schema.ForumsTopicStatusNormal {
			return errForumsTopicClosed
		}

		return nil

	default:
		return errInvalidType
	}

	if !success {
		return sql.ErrNoRows
	}

	return errutil.Wrap(err, "comments.AssertItem: scan result")
}

func (s *Repository) NotifyAboutReply(ctx context.Context, messageID int64) error {
	st := struct {
		AuthorID       int64          `db:"author_id"`
		ParentAuthorID int64          `db:"parent_author_id"`
		AuthorIdentity sql.NullString `db:"identity"`
		ParentLanguage string         `db:"language"`
	}{}

	cm1 := "cm1"
	cm1Table := goqu.T(cm1)
	pm := "pm"
	pmTable := goqu.T(pm)
	u1 := "u1"
	u1Table := goqu.T(u1)
	pu := "pu"
	puTable := goqu.T(pu)

	success, err := s.db.Select(
		cm1Table.Col(schema.CommentMessageTableAuthorIDColName),
		pmTable.Col(schema.CommentMessageTableAuthorIDColName).As("parent_author_id"),
		u1Table.Col(schema.UserTableIdentityColName),
		puTable.Col(schema.UserTableLanguageColName),
	).
		From(schema.CommentMessageTable.As(cm1)).
		Join(schema.CommentMessageTable.As(pm), goqu.On(
			cm1Table.Col(schema.CommentMessageTableParentIDColName).Eq(
				pmTable.Col(schema.CommentMessageTableIDColName),
			),
		)).
		Join(schema.UserTable.As(u1), goqu.On(
			cm1Table.Col(schema.CommentMessageTableAuthorIDColName).
				Eq(u1Table.Col(schema.UserTableIDColName)),
		),
		).
		Join(schema.UserTable.As(pu), goqu.On(
			pmTable.Col(schema.CommentMessageTableAuthorIDColName).
				Eq(puTable.Col(schema.UserTableIDColName)),
		),
		).
		Where(
			cm1Table.Col(schema.CommentMessageTableIDColName).Eq(messageID),
			cm1Table.Col(schema.CommentMessageTableAuthorIDColName).
				Neq(pmTable.Col(schema.CommentMessageTableAuthorIDColName)),
			puTable.Col(schema.UserTableDeletedColName).IsFalse(),
		).
		Executor().ScanStructContext(ctx, &st)
	if err != nil {
		return fmt.Errorf("comments.NotifyAboutReply: scan result: %w", err)
	}

	if !success {
		return nil
	}

	var ai *string
	if st.AuthorIdentity.Valid {
		ai = &st.AuthorIdentity.String
	}

	userURL, err := s.userURL(st.AuthorID, ai, st.ParentLanguage)
	if err != nil {
		return err
	}

	uri, err := s.hostManager.URIByLanguage(st.ParentLanguage)
	if err != nil {
		return fmt.Errorf("comments.NotifyAboutReply: URIByLanguage: %w", err)
	}

	messageURL, err := s.messageURL(ctx, messageID, uri)
	if err != nil {
		return err
	}

	return errutil.Wrap(s.messageRepository.CreateMessageFromTemplate(
		ctx, 0, st.ParentAuthorID, "pm/user-%s-replies-to-you-%s", map[string]any{
			"Name":    userURL,
			"Message": messageURL,
		},
		st.ParentLanguage,
	), "comments.NotifyAboutReply: CreateMessageFromTemplate")
}

func (s *Repository) NotifySubscribers(ctx context.Context, messageID int64) error {
	var authorIdentity sql.NullString

	st := struct {
		ItemID   int64                     `db:"item_id"`
		TypeID   schema.CommentMessageType `db:"type_id"`
		AuthorID sql.NullInt64             `db:"author_id"`
	}{}

	success, err := s.db.Select(schema.CommentMessageTableItemIDCol, schema.CommentMessageTableTypeIDCol,
		schema.CommentMessageTableAuthorIDCol).
		From(schema.CommentMessageTable).
		Where(schema.CommentMessageTableIDCol.Eq(messageID)).
		ScanStructContext(ctx, &st)
	if err != nil {
		return fmt.Errorf("comments.NotifySubscribers: scan result: %w", err)
	}

	if !success {
		return sql.ErrNoRows
	}

	if !st.AuthorID.Valid {
		return nil
	}

	success, err = s.db.Select(schema.UserTableIdentityCol).
		From(schema.UserTable).
		Where(schema.UserTableIDCol.Eq(st.AuthorID.Int64)).
		ScanValContext(ctx, &authorIdentity)
	if err != nil {
		return fmt.Errorf("comments.NotifySubscribers: scan result: %w", err)
	}

	if !success {
		return sql.ErrNoRows
	}

	var au *string
	if authorIdentity.Valid {
		au = &authorIdentity.String
	}

	ids, err := s.getSubscribersIDs(ctx, st.TypeID, st.ItemID, true)
	if err != nil {
		return err
	}

	filteredIDs, err := s.notificationRecipients(ctx, ids, st.AuthorID.Int64)
	if err != nil {
		return err
	}

	if len(filteredIDs) == 0 {
		return nil
	}

	subscribers, err := s.db.Select(schema.UserTableIDCol, schema.UserTableLanguageCol).
		From(schema.UserTable).
		Where(
			schema.UserTableIDCol.In(filteredIDs),
			schema.UserTableIDCol.Neq(st.AuthorID.Int64),
		).
		Executor().QueryContext(ctx) //nolint:sqlclosecheck // Deferred util.Close handles rows.
	if err != nil {
		return fmt.Errorf("comments.NotifySubscribers: query rows: %w", err)
	}

	defer util.Close(subscribers)

	var (
		subscriberID       int64
		subscriberLanguage string
	)

	for subscribers.Next() {
		err = subscribers.Scan(&subscriberID, &subscriberLanguage)
		if err != nil {
			return fmt.Errorf("comments.NotifySubscribers: scan row: %w", err)
		}

		userURL, err := s.userURL(st.AuthorID.Int64, au, subscriberLanguage)
		if err != nil {
			return err
		}

		uri, err := s.hostManager.URIByLanguage(subscriberLanguage)
		if err != nil {
			return fmt.Errorf("comments.NotifySubscribers: URIByLanguage: %w", err)
		}

		messageURL, err := s.messageURL(ctx, messageID, uri)
		if err != nil {
			return err
		}

		err = s.messageRepository.CreateMessageFromTemplate(
			ctx, 0, subscriberID, "pm/user-%s-post-new-message-%s", map[string]any{
				"Name":    userURL,
				"Message": messageURL,
			},
			subscriberLanguage,
		)
		if err != nil {
			return fmt.Errorf("comments.NotifySubscribers: CreateMessageFromTemplate: %w", err)
		}

		err = s.SetSubscriptionSent(ctx, st.TypeID, st.ItemID, subscriberID, true)
		if err != nil {
			return err
		}
	}

	return errutil.Wrap(subscribers.Err(), "comments.NotifySubscribers: iterate rows")
}

func (s *Repository) CleanupDeleted(ctx context.Context) (int64, error) {
	// Materialize just the IDs before opening transactions, so a single connection suffices.
	replies := schema.CommentMessageTable.As("replies")
	child := s.db.Select(goqu.V(true)).From(replies).
		Where(replies.Col(schema.CommentMessageTableParentIDColName).Eq(schema.CommentMessageTableIDCol))

	var ids []int64

	err := s.db.Select(schema.CommentMessageTableIDCol).From(schema.CommentMessageTable).
		Where(expiredComment(), goqu.L(notExistsSQL, child)).
		Order(schema.CommentMessageTableIDCol.Asc()).ScanValsContext(ctx, &ids)
	if err != nil {
		return 0, fmt.Errorf("list expired comments: %w", err)
	}

	var affected int64

	for _, id := range ids {
		var removed bool

		err := s.withCommentTx(ctx, func(tx *goqu.TxDatabase) error {
			var err error

			removed, err = removeExpiredComment(ctx, tx, id)

			return err
		})
		if err != nil {
			return affected, fmt.Errorf("clean expired comment %d: %w", id, err)
		}

		if removed {
			affected++
		}
	}

	return affected, nil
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

func (s *Repository) SetSubscriptionSent(
	ctx context.Context,
	typeID schema.CommentMessageType,
	itemID, subscriberID int64,
	sent bool,
) error {
	_, err := s.db.Update(schema.CommentTopicSubscribeTable).
		Set(goqu.Record{"sent": sent}).
		Where(
			schema.CommentTopicSubscribeTableTypeIDCol.Eq(typeID),
			schema.CommentTopicSubscribeTableItemIDCol.Eq(itemID),
			schema.CommentTopicSubscribeTableUserIDCol.Eq(subscriberID),
		).
		Executor().ExecContext(ctx)

	return errutil.Wrap(err, "comments.SetSubscriptionSent: execute statement")
}

func (s *Repository) NeedWait(ctx context.Context, userID int64) (bool, error) {
	nextMessageTime, err := s.userRepository.NextMessageTime(ctx, userID)
	if err != nil {
		return false, fmt.Errorf("comments.NeedWait: NextMessageTime: %w", err)
	}

	if nextMessageTime.IsZero() {
		return false, nil
	}

	return time.Now().Before(nextMessageTime), nil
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

func (s *Repository) IsNewMessage(
	ctx context.Context,
	typeID schema.CommentMessageType,
	itemID int64,
	msgTime time.Time,
	userID int64,
) (bool, error) {
	var success bool

	success, err := s.db.Select(goqu.L("1")).
		From(schema.CommentTopicViewTable).
		Where(
			schema.CommentTopicViewTableTypeIDCol.Eq(typeID),
			schema.CommentTopicViewTableItemIDCol.Eq(itemID),
			schema.CommentTopicViewTableUserIDCol.Eq(userID),
			schema.CommentTopicViewTableTimestampCol.Gte(msgTime),
		).
		ScanValContext(ctx, &success)
	if err != nil {
		return false, fmt.Errorf("comments.IsNewMessage: scan result: %w", err)
	}

	return !success, nil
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
	ctx context.Context, typeID schema.CommentMessageType, itemID, messageID int64,
) ([]string, error) {
	var result []string

	switch typeID {
	case schema.CommentMessageTypeIDPictures:
		var identity string

		success, err := s.db.Select(schema.PictureTableIdentityCol).From(schema.PictureTable).
			Where(schema.PictureTableIDCol.Eq(itemID)).
			ScanValContext(ctx, &identity)
		if err != nil {
			return nil, fmt.Errorf("comments.MessageRowRoute: load picture identity: %w", err)
		}

		if !success {
			return nil, fmt.Errorf(idErrorFormat, errPictureNotFound, itemID)
		}

		result = frontend.PictureRoute(identity)

	case schema.CommentMessageTypeIDItems:
		var itemTypeID schema.ItemTableItemTypeID

		success, err := s.db.Select(schema.ItemTableItemTypeIDCol).
			From(schema.ItemTable).
			Where(schema.ItemTableIDCol.Eq(itemID)).
			ScanValContext(ctx, &itemTypeID)
		if err != nil {
			return nil, fmt.Errorf("comments.MessageRowRoute: load item type: %w", err)
		}

		if !success {
			return nil, fmt.Errorf(idErrorFormat, errItemNotFound, itemID)
		}

		return itemMessageRoute(itemID, itemTypeID)

	case schema.CommentMessageTypeIDVotings:
		result = frontend.VotingRoute(itemID)

	case schema.CommentMessageTypeIDArticles:
		var catname string

		success, err := s.db.Select(schema.ArticleTableCatnameCol).
			From(schema.ArticleTable).
			Where(schema.ArticleTableIDCol.Eq(itemID)).
			ScanValContext(ctx, &catname)
		if err != nil {
			return nil, fmt.Errorf("comments.MessageRowRoute: load article slug: %w", err)
		}

		if !success {
			return nil, fmt.Errorf(idErrorFormat, errArticleNotFound, itemID)
		}

		result = frontend.ArticleRoute(catname)

	case schema.CommentMessageTypeIDForums:
		result = frontend.ForumsMessageRoute(messageID)

	default:
		return nil, fmt.Errorf(idErrorFormat, errUnknownTypeID, typeID)
	}

	return result, nil
}

func (s *Repository) Paginator(request Request) *util.Paginator {
	columns := s.columns(request.FetchMessage, request.FetchVote, request.FetchIP)

	sqSelect := s.db.Select(columns...).
		From(schema.CommentMessageTable)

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
		sqSelect = sqSelect.
			Join(
				schema.PictureTable,
				goqu.On(schema.CommentMessageTableItemIDCol.Eq(schema.PictureTableIDCol)),
			).
			Join(
				schema.PictureItemTable,
				goqu.On(schema.PictureTableIDCol.Eq(schema.PictureItemTablePictureIDCol)),
			).
			Join(
				schema.ItemParentCacheTable,
				goqu.On(schema.PictureItemTableItemIDCol.Eq(schema.ItemParentCacheTableItemIDCol)),
			).
			Where(schema.ItemParentCacheTableParentIDCol.Eq(request.PicturesOfItemID)).
			Where(schema.CommentMessageTableTypeIDCol.Eq(schema.CommentMessageTypeIDPictures))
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

// notifyCommentDeleted tells the comment's author a moderator removed it, with the reason and the
// standard appeal line (DSA Art. 17). No-op when the author deleted their own comment or has left.
func (s *Repository) notifyCommentDeleted(
	ctx context.Context,
	authorID sql.NullInt64,
	byUserID int64,
	reason string,
) error {
	if !authorID.Valid || authorID.Int64 == byUserID {
		return nil
	}

	notDeleted := false

	author, err := s.userRepository.User(
		ctx,
		&query.UserListOptions{ID: authorID.Int64, Deleted: &notDeleted},
		users.UserFields{},
		users.OrderByNone,
	)
	if err != nil && !errors.Is(err, users.ErrUserNotFound) {
		return fmt.Errorf("comments.notifyCommentDeleted: User: %w", err)
	}

	if author == nil {
		return nil
	}

	return errutil.Wrap(s.messageRepository.CreateModerationMessageFromTemplate(
		ctx, 0, author.ID, "pm/comment-deleted",
		map[string]any{"Reason": reason},
		author.Language,
	), "comments.notifyCommentDeleted: CreateModerationMessageFromTemplate")
}

// A topic may not have a statistics row yet. Serialize recounts even for the first two posts.
func lockTopic(ctx context.Context, tx *goqu.TxDatabase, kind schema.CommentMessageType, itemID int64) error {
	_, err := tx.Select(goqu.Func("pg_advisory_xact_lock", kind, itemID)).Executor().ExecContext(ctx)

	return errutil.Wrap(err, "lock comment topic")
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

func updateVote(ctx context.Context, tx *goqu.TxDatabase, commentID int64) (int32, error) {
	var count int32

	success, err := tx.Select(goqu.SUM(schema.CommentVoteTableVoteCol)).
		From(schema.CommentVoteTable).
		Where(schema.CommentVoteTableCommentIDCol.Eq(commentID)).
		Executor().ScanValContext(ctx, &count)
	if err != nil {
		return 0, fmt.Errorf("comments.updateVote: scan result: %w", err)
	}

	if !success {
		return 0, sql.ErrNoRows
	}

	_, err = tx.Update(schema.CommentMessageTable).
		Set(goqu.Record{schema.CommentMessageTableVoteColName: count}).
		Where(schema.CommentMessageTableIDCol.Eq(commentID)).
		Executor().ExecContext(ctx)

	return count, errutil.Wrap(err, "comments.updateVote: execute statement")
}

func (s *Repository) getSubscribersIDs(
	ctx context.Context,
	typeID schema.CommentMessageType,
	itemID int64,
	onlyAwaiting bool,
) ([]int64, error) {
	sel := s.db.Select(schema.CommentTopicSubscribeTableUserIDCol).
		From(schema.CommentTopicSubscribeTable).
		Where(
			schema.CommentTopicSubscribeTableTypeIDCol.Eq(typeID),
			schema.CommentTopicSubscribeTableItemIDCol.Eq(itemID),
		)

	if onlyAwaiting {
		sel = sel.Where(goqu.L("NOT sent"))
	}

	result := make([]int64, 0)

	err := sel.Executor().ScanValsContext(ctx, &result)

	return result, errutil.Wrap(err, "comments.getSubscribersIDs: scan rows")
}

func (s *Repository) messageURL(
	ctx context.Context,
	messageID int64,
	uri *url.URL,
) (string, error) {
	st := struct {
		ItemID int64                     `db:"item_id"`
		TypeID schema.CommentMessageType `db:"type_id"`
	}{}

	success, err := s.db.Select(schema.CommentMessageTableItemIDCol, schema.CommentMessageTableTypeIDCol).
		From(schema.CommentMessageTable).
		Where(schema.CommentMessageTableIDCol.Eq(messageID)).
		ScanStructContext(ctx, &st)
	if err != nil {
		return "", fmt.Errorf("comments.messageURL: scan result: %w", err)
	}

	if !success {
		return "", sql.ErrNoRows
	}

	route, err := s.messageRowRoute(ctx, st.TypeID, st.ItemID)
	if err != nil {
		return "", err
	}

	route[0] = strings.TrimLeft(route[0], "/")

	for idx, val := range route {
		route[idx] = url.QueryEscape(val)
	}

	uri.Path = "/" + strings.Join(route, "/")
	uri.Fragment = "msg" + strconv.FormatInt(messageID, 10)

	return uri.String(), nil
}

func (s *Repository) messageRowRoute(
	ctx context.Context, typeID schema.CommentMessageType, itemID int64,
) ([]string, error) {
	switch typeID {
	case schema.CommentMessageTypeIDPictures:
		var identity string

		success, err := s.db.Select(schema.PictureTableIdentityCol).
			From(schema.PictureTable).
			Where(schema.PictureTableIDCol.Eq(itemID)).
			ScanValContext(ctx, &identity)
		if err != nil {
			return nil, fmt.Errorf("comments.messageRowRoute: load picture identity: %w", err)
		}

		if !success {
			return nil, sql.ErrNoRows
		}

		return frontend.PictureRoute(identity), nil

	case schema.CommentMessageTypeIDItems:
		var itemTypeID schema.ItemTableItemTypeID

		success, err := s.db.Select(schema.ItemTableItemTypeIDCol).
			From(schema.ItemTable).
			Where(schema.ItemTableIDCol.Eq(itemID)).
			ScanValContext(ctx, &itemTypeID)
		if err != nil {
			return nil, fmt.Errorf("comments.messageRowRoute: load item type: %w", err)
		}

		if !success {
			return nil, sql.ErrNoRows
		}

		return itemMessageRoute(itemID, itemTypeID)

	case schema.CommentMessageTypeIDVotings:
		return frontend.VotingRoute(itemID), nil

	case schema.CommentMessageTypeIDArticles:
		var catname string

		success, err := s.db.Select(schema.ArticleTableCatnameCol).
			From(schema.ArticleTable).
			Where(schema.ArticleTableIDCol.Eq(itemID)).
			ScanValContext(ctx, &catname)
		if err != nil {
			return nil, fmt.Errorf("comments.messageRowRoute: load article slug: %w", err)
		}

		if !success {
			return nil, sql.ErrNoRows
		}

		return frontend.ArticleRoute(catname), nil

	case schema.CommentMessageTypeIDForums:
		return frontend.ForumsMessageRoute(itemID), nil
	}

	return nil, fmt.Errorf(idErrorFormat, errUnknownTypeID, typeID)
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

func deleteByAuthor(ctx context.Context, tx *goqu.TxDatabase, commentID, byUserID int64) error {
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

	return deleteLeafComment(ctx, tx, row)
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

	return refreshForumMessages(ctx, tx, row.TypeID, row.ItemID)
}

func refreshForumMessages(ctx context.Context, tx *goqu.TxDatabase, kind schema.CommentMessageType, id int64) error {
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

	return errutil.Wrap(forumstats.Refresh(ctx, tx, theme.Int64), "refresh forum message counts")
}

func (s *Repository) columns(fetchMessage, fetchVote, fetchIP bool) []any {
	columns := []any{
		schema.CommentMessageTableIDCol, schema.CommentMessageTableTypeIDCol,
		schema.CommentMessageTableItemIDCol, schema.CommentMessageTableParentIDCol,
		schema.CommentMessageTableDatetimeCol, schema.CommentMessageTableUpdatedAtCol,
		schema.CommentMessageTableDeletedCol,
		schema.CommentMessageTableModeratorAttentionCol, schema.CommentMessageTableAuthorIDCol,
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

func (s *Repository) notificationRecipients(ctx context.Context, ids []int64, authorID int64) ([]int64, error) {
	filteredIDs := make([]int64, 0)

	for _, id := range ids {
		prefs, err := s.userRepository.UserPreferences(ctx, id, authorID)
		if err != nil {
			return nil, fmt.Errorf("read notification preferences: %w", err)
		}

		// Blacklisting a user implies not wanting reply-comment notifications from them either.
		if !prefs.DisableCommentsNotifications && !prefs.Blacklist {
			filteredIDs = append(filteredIDs, id)
		}
	}

	return filteredIDs, nil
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
	if opts.TypeID == schema.CommentMessageTypeIDPictures {
		if err := checkPicture(ctx, tx.From(schema.PictureTable).ForShare(goqu.Wait), opts.ItemID); err != nil {
			return err
		}
	}

	if opts.TypeID == schema.CommentMessageTypeIDForums {
		// A topic can be closed or purged after the request was validated.
		var status schema.ForumsTopicStatus

		found, err := tx.Select(schema.ForumsTopicsTableStatusCol).From(schema.ForumsTopicsTable).
			Where(schema.ForumsTopicsTableIDCol.Eq(opts.ItemID)).ForShare(goqu.Wait).ScanValContext(ctx, &status)
		if err != nil {
			return fmt.Errorf("lock forum topic: %w", err)
		}

		if !found || status != schema.ForumsTopicStatusNormal {
			return errForumsTopicClosed
		}
	}

	if opts.ParentID <= 0 {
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
