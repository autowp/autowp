package comments

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	"github.com/google/uuid"
)

var (
	ErrTooOften           = errors.New("posting interval has not elapsed")
	ErrSubmissionConflict = errors.New("request ID already used for a different submission")
	ErrRequestID          = errors.New("invalid request ID")
)

// Reserve checks the posting interval only for a new submission. Replaying a
// committed post must still work during the cooldown it started.
func (s *Repository) Reserve(
	ctx context.Context,
	tx *goqu.TxDatabase,
	opts AddOptions,
	topic string,
	subscribe bool,
) (int64, error) {
	result, err := opts.reserve(ctx, tx, topic, subscribe)
	if err != nil || result != 0 || !opts.CheckInterval {
		return result, err
	}

	next, err := s.userRepository.NextMessageTime(ctx, tx, opts.UserID)
	if err != nil {
		return 0, fmt.Errorf("read posting interval: %w", err)
	}

	if time.Now().Before(next) {
		return 0, ErrTooOften
	}

	return 0, nil
}

// Reserve the key before any side effects. A concurrent insert waits for the
// original transaction, then either retries after rollback or reads its result.
func (opts AddOptions) reserve(ctx context.Context, tx *goqu.TxDatabase, topic string, subscribe bool) (int64, error) {
	if opts.RequestID == "" {
		return 0, nil
	}

	id, err := uuid.Parse(opts.RequestID)
	if err != nil || id == uuid.Nil || id.String() != opts.RequestID {
		return 0, ErrRequestID
	}

	hash := sha256.Sum256(
		fmt.Appendf(
			nil,
			"%q/%t/%d/%d/%d/%t/%t/%s",
			topic,
			subscribe,
			opts.TypeID,
			opts.ItemID,
			opts.ParentID,
			opts.ModeratorAttention,
			opts.ResolveParent,
			opts.Message,
		),
	)

	res, err := tx.Insert(schema.CommentSubmissionTable).Prepared(true).
		Cols(
			schema.CommentSubmissionUserCol.GetCol(),
			schema.CommentSubmissionRequestCol.GetCol(),
			schema.CommentSubmissionHashCol.GetCol(),
		).
		Vals(goqu.Vals{opts.UserID, id.String(), hash[:]}).OnConflict(goqu.DoNothing()).Executor().ExecContext(ctx)
	if err != nil {
		return 0, fmt.Errorf("reserve submission: %w", err)
	}

	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("count submission: %w", err)
	}

	if n > 0 {
		return 0, nil
	}

	var result int64

	found, err := tx.From(schema.CommentSubmissionTable).Prepared(true).Select(schema.CommentSubmissionResultCol).
		Where(opts.submissionKey(), schema.CommentSubmissionHashCol.Eq(hash[:])).ScanValContext(ctx, &result)
	if err != nil {
		return 0, fmt.Errorf("read submission: %w", err)
	}

	if !found || result <= 0 {
		return 0, ErrSubmissionConflict
	}

	return result, nil
}

func (opts AddOptions) submissionKey() goqu.Expression {
	return goqu.And(
		schema.CommentSubmissionUserCol.Eq(opts.UserID),
		schema.CommentSubmissionRequestCol.Eq(opts.RequestID),
	)
}

func (opts AddOptions) SaveResult(ctx context.Context, tx *goqu.TxDatabase, result int64) error {
	if opts.RequestID == "" {
		return nil
	}

	_, err := tx.Update(schema.CommentSubmissionTable).
		Set(goqu.Record{schema.CommentSubmissionResultColName: result}).
		Where(opts.submissionKey()).
		Executor().
		ExecContext(ctx)

	return errutil.Wrap(err, "save submission")
}

func (s *Repository) PurgeSubmissions(ctx context.Context) error {
	const retention = 7 * 24 * time.Hour

	_, err := s.db.Delete(schema.CommentSubmissionTable).
		Where(schema.CommentSubmissionCreatedCol.Lt(time.Now().Add(-retention))).
		Executor().
		ExecContext(ctx)

	return errutil.Wrap(err, "purge comment submissions")
}
