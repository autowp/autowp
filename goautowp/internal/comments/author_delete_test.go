package comments

import (
	"context"
	"testing"
	"time"

	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/util"
	"github.com/doug-martin/goqu/v9"
	"github.com/stretchr/testify/require"
)

func newCommentThread(t *testing.T) (*Repository, *goqu.Database, AddOptions) {
	t.Helper()

	repo, db := createRepository(t)
	opts := AddOptions{
		TypeID:     schema.CommentMessageTypeIDPictures,
		ItemID:     createTestPicture(t, db),
		UserID:     createRandomUser(t.Context(), t, db),
		Message:    "Thread",
		RemoteAddr: "127.0.0.1",
	}
	id, err := repo.Add(t.Context(), opts)
	require.NoError(t, err)

	opts.ParentID = id

	return repo, db, opts
}

func checkThread(t *testing.T, db *goqu.Database, opts AddOptions, replies int, deleted bool) {
	t.Helper()

	latest := db.Select(goqu.MAX(schema.CommentMessageTableDatetimeCol)).From(schema.CommentMessageTable).
		Where(schema.CommentMessageTableTypeIDCol.Eq(opts.TypeID), schema.CommentMessageTableItemIDCol.Eq(opts.ItemID))

	var row struct {
		Replies  int  `db:"replies_count"`
		Messages int  `db:"messages"`
		Deleted  bool `db:"deleted"`
		Latest   bool `db:"latest"`
	}

	found, err := db.Select(
		schema.CommentMessageTableRepliesCountCol,
		schema.CommentMessageTableDeletedCol,
		schema.CommentTopicTableMessagesCol,
		goqu.L("? = (?)", schema.CommentTopicTableLastUpdateCol, latest).As("latest"),
	).
		From(schema.CommentMessageTable).
		Join(schema.CommentTopicTable, goqu.On(
			schema.CommentTopicTableItemIDCol.Eq(schema.CommentMessageTableItemIDCol),
			schema.CommentTopicTableTypeIDCol.Eq(schema.CommentMessageTableTypeIDCol),
		)).Where(schema.CommentMessageTableIDCol.Eq(opts.ParentID)).ScanStructContext(t.Context(), &row)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, replies, row.Replies)
	require.Equal(t, deleted, row.Deleted)
	require.Equal(t, replies+1, row.Messages)
	require.True(t, row.Latest)
}

func checkReply(t *testing.T, db *goqu.Database, reply, parentID int64) {
	t.Helper()

	var parent int64

	found, err := db.Select(schema.CommentMessageTableParentIDCol).From(schema.CommentMessageTable).
		Where(schema.CommentMessageTableIDCol.Eq(reply)).ScanValContext(t.Context(), &parent)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, parentID, parent)
}

func TestAuthorDeleteUpdatesTopic(t *testing.T) {
	t.Parallel()

	repo, db, opts := newCommentThread(t)
	ctx := t.Context()
	reply, err := repo.Add(ctx, opts)
	require.NoError(t, err)
	_, err = db.Update(schema.CommentMessageTable).
		Set(goqu.Record{schema.CommentMessageTableDatetimeColName: time.Now().Add(-24 * time.Hour)}).
		Where(schema.CommentMessageTableIDCol.Eq(opts.ParentID)).Executor().ExecContext(ctx)
	require.NoError(t, err)
	_, err = repo.DeleteMessageByAuthor(ctx, reply, opts.UserID)
	require.NoError(t, err)
	checkThread(t, db, opts, 0, false)
	_, err = repo.DeleteMessageByAuthor(ctx, opts.ParentID, opts.UserID)
	require.NoError(t, err)

	count, err := db.From(schema.CommentTopicTable).
		Where(schema.CommentTopicTableTypeIDCol.Eq(opts.TypeID), schema.CommentTopicTableItemIDCol.Eq(opts.ItemID)).
		CountContext(ctx)
	require.NoError(t, err)
	require.Zero(t, count)
}

// Wait until the other connection reaches our lock, without relying on scheduler timing.
func waitForCommentLock(t *testing.T, tx *goqu.TxDatabase) {
	t.Helper()

	blockers := goqu.Func("pg_blocking_pids", schema.PGLocksTablePIDCol)
	query := tx.From(schema.PGLocksTable).Where(
		schema.PGLocksTableGrantedCol.IsFalse(),
		goqu.Func("pg_backend_pid").Eq(goqu.Func("ANY", blockers)),
	)

	require.Eventually(t, func() bool {
		count, err := query.CountContext(t.Context())

		return err == nil && count > 0
	}, 5*time.Second, 10*time.Millisecond)
}

func TestAuthorDeleteDuringReply(t *testing.T) {
	t.Parallel()

	repo, db, opts := newCommentThread(t)
	ctx := t.Context()
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)

	defer func() { _ = tx.Rollback() }()

	reply, err := insertComment(ctx, tx, opts)
	require.NoError(t, err)

	done := make(chan error, 1)

	go func() { _, deleteErr := repo.DeleteMessageByAuthor(ctx, opts.ParentID, opts.UserID); done <- deleteErr }()

	waitForCommentLock(t, tx)
	require.NoError(t, tx.Commit())
	require.NoError(t, <-done)
	checkThread(t, db, opts, 1, true)

	checkReply(t, db, reply, opts.ParentID)
	_, err = repo.Add(ctx, opts)
	require.ErrorIs(t, err, ErrMessageIsDeleted)
}

func TestCancelAuthorDeleteBeforeTopicUpdate(t *testing.T) {
	t.Parallel()

	repo, db, opts := newCommentThread(t)
	ctx := t.Context()
	reply, err := repo.Add(ctx, opts)
	require.NoError(t, err)
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)

	defer func() { _ = tx.Rollback() }()

	err = lockTopic(ctx, tx, opts.TypeID, opts.ItemID)
	require.NoError(t, err)

	deleteCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	done := make(chan error, 1)

	go func() { _, deleteErr := repo.DeleteMessageByAuthor(deleteCtx, reply, opts.UserID); done <- deleteErr }()

	waitForCommentLock(t, tx)
	cancel()
	require.Error(t, <-done)
	require.NoError(t, tx.Rollback())
	checkThread(t, db, opts, 1, false)

	checkReply(t, db, reply, opts.ParentID)
}

func TestReplyDuringAuthorDelete(t *testing.T) {
	t.Parallel()

	repo, db, opts := newCommentThread(t)
	ctx := t.Context()
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)

	defer func() { _ = tx.Rollback() }()

	require.NoError(t, deleteByAuthor(ctx, tx, opts.ParentID, opts.UserID, &Deletion{}))

	done := make(chan error, 1)

	go func() {
		_, err := repo.Add(ctx, opts)
		done <- err
	}()

	waitForCommentLock(t, tx)
	require.NoError(t, tx.Commit())
	require.ErrorIs(t, <-done, ErrMessageNotFound)

	count, err := db.From(schema.CommentMessageTable).Where(
		schema.CommentMessageTableTypeIDCol.Eq(opts.TypeID),
		schema.CommentMessageTableItemIDCol.Eq(opts.ItemID),
	).CountContext(ctx)
	require.NoError(t, err)
	require.Zero(t, count)
}

func TestEditDuringModeration(t *testing.T) {
	t.Parallel()
	repo, db, opts := newCommentThread(t)
	ctx := t.Context()
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)

	defer func() { _ = tx.Rollback() }()

	_, err = tx.Update(schema.CommentMessageTable).Set(goqu.Record{
		schema.CommentMessageTableModeratorAttentionColName: schema.CommentMessageModeratorAttentionRequired,
	}).Where(schema.CommentMessageTableIDCol.Eq(opts.ParentID)).Executor().ExecContext(ctx)
	require.NoError(t, err)

	done := make(chan error, 1)

	go func() {
		_, updateErr := repo.UpdateMessage(ctx, opts.ParentID, opts.UserID, "changed", util.TextRevision("Thread"))
		done <- updateErr
	}()

	waitForCommentLock(t, tx)
	require.NoError(t, tx.Commit())
	require.ErrorIs(t, <-done, ErrMessageLocked)

	_, lockedErr := repo.QueueDeleteMessage(ctx, opts.ParentID, opts.UserID, "locked", "")
	require.ErrorIs(t, lockedErr, ErrMessageLocked)
}
