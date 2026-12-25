package comments

import (
	"database/sql"
	"testing"
	"time"

	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	"github.com/stretchr/testify/require"
)

func maintenanceThread(t *testing.T) (*Repository, AddOptions) {
	t.Helper()

	pool := temporaryCommentsDB(t)
	for _, table := range []string{
		schema.CommentMessageTableName, schema.CommentTopicTableName, schema.CommentTopicViewTableName,
	} {
		_, err := pool.ExecContext(t.Context(), "CREATE TEMP TABLE "+table+" (LIKE public."+table+" INCLUDING ALL)")
		require.NoError(t, err)
	}

	_, err := pool.ExecContext(
		t.Context(),
		"CREATE TEMP TABLE article(id bigint,enabled boolean);INSERT INTO article VALUES(47,true)",
	)
	require.NoError(t, err)

	repo := &Repository{db: goqu.New("postgres", pool)}
	opts := AddOptions{
		TypeID: schema.CommentMessageTypeIDArticles, ItemID: 47, UserID: 3,
		RemoteAddr: "127.0.0.1", Message: "Root",
	}
	id, err := repo.Add(t.Context(), opts)
	require.NoError(t, err)

	opts.ParentID = id

	return repo, opts
}

func markDeleted(t *testing.T, repo *Repository, id int64, deleted bool, date any) {
	t.Helper()

	_, err := repo.db.Update(schema.CommentMessageTable).Set(goqu.Record{
		schema.CommentMessageTableDeletedColName:    deleted,
		schema.CommentMessageTableDeleteDateColName: date,
	}).Where(schema.CommentMessageTableIDCol.Eq(id)).Executor().ExecContext(t.Context())
	require.NoError(t, err)
}

func TestCleanupDeleted(t *testing.T) {
	t.Parallel()

	repo, opts := maintenanceThread(t)
	ctx := t.Context()
	expired := time.Now().AddDate(0, 0, -301)
	reply, err := repo.Add(ctx, opts)
	require.NoError(t, err)
	markDeleted(t, repo, reply, true, expired)
	markDeleted(t, repo, opts.ParentID, true, expired)

	affected, err := repo.CleanupDeleted(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, affected)
	checkThread(t, repo.db, opts, 0, true)

	affected, err = repo.CleanupDeleted(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, affected)

	count, err := repo.db.From(schema.CommentTopicTable).CountContext(ctx)
	require.NoError(t, err)
	require.Zero(t, count)
}

func TestCleanupRetainsComments(t *testing.T) {
	t.Parallel()

	repo, opts := maintenanceThread(t)
	ctx := t.Context()

	expired := time.Now().AddDate(0, 0, -301)
	for _, row := range []struct {
		deleted bool
		date    any
	}{
		{true, time.Now().AddDate(0, 0, -299)},
		{false, expired},
		{true, nil},
	} {
		id, err := repo.Add(ctx, opts)
		require.NoError(t, err)
		markDeleted(t, repo, id, row.deleted, row.date)
	}

	markDeleted(t, repo, opts.ParentID, true, expired)
	affected, err := repo.CleanupDeleted(ctx)
	require.NoError(t, err)
	require.Zero(t, affected)
	checkThread(t, repo.db, opts, 3, true)
}

func TestCleanupRechecksRestoredComment(t *testing.T) {
	t.Parallel()

	repo, opts := maintenanceThread(t)
	ctx := t.Context()
	markDeleted(t, repo, opts.ParentID, true, time.Now().AddDate(0, 0, -301))
	require.NoError(t, repo.RestoreMessage(ctx, opts.ParentID))

	// Simulate cleanup reaching an ID selected before the moderator restored it.
	err := repo.withCommentTx(ctx, func(tx *goqu.TxDatabase) error {
		removed, err := removeExpiredComment(ctx, tx, opts.ParentID)
		require.False(t, removed)

		return err
	})
	require.NoError(t, err)
	checkThread(t, repo.db, opts, 0, false)
}

func TestRefreshRepliesCount(t *testing.T) {
	t.Parallel()

	repo, opts := maintenanceThread(t)
	ctx := t.Context()
	reply, err := repo.Add(ctx, opts)
	require.NoError(t, err)
	_, err = repo.db.Update(schema.CommentMessageTable).
		Set(goqu.Record{schema.CommentMessageTableRepliesCountColName: 9}).Executor().ExecContext(ctx)
	require.NoError(t, err)

	affected, err := repo.RefreshRepliesCount(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 2, affected)
	checkThread(t, repo.db, opts, 1, false)

	var count int

	found, err := repo.db.Select(schema.CommentMessageTableRepliesCountCol).From(schema.CommentMessageTable).
		Where(schema.CommentMessageTableIDCol.Eq(reply)).ScanValContext(ctx, &count)
	require.NoError(t, err)
	require.True(t, found)
	require.Zero(t, count)

	affected, err = repo.RefreshRepliesCount(ctx)
	require.NoError(t, err)
	require.Zero(t, affected)
}

func TestModeratorDeleteAndRestore(t *testing.T) {
	t.Parallel()
	repo, opts := maintenanceThread(t)
	ctx := t.Context()
	id := opts.ParentID
	require.NoError(t, repo.QueueDeleteMessage(ctx, id, opts.UserID, "original", ""))
	require.NoError(t, repo.QueueDeleteMessage(ctx, id, opts.UserID+1, "duplicate", ""))

	deletedBy := schema.CommentMessageTable.Col(schema.CommentMessageTableDeletedByColName)
	reason := schema.CommentMessageTable.Col(schema.CommentMessageTableDeleteReasonColName)
	row := repo.db.From(schema.CommentMessageTable).Where(schema.CommentMessageTableIDCol.Eq(id))
	count, err := row.Where(
		deletedBy.Eq(opts.UserID), reason.Eq("original"),
		schema.CommentMessageTableDeleteDateCol.IsNotNull(),
	).
		CountContext(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
	require.NoError(t, repo.RestoreMessage(ctx, id))
	count, err = row.Where(
		deletedBy.IsNull(), reason.IsNull(),
		schema.CommentMessageTableDeleteDateCol.IsNull(), schema.CommentMessageTableDeletedCol.IsFalse(),
	).
		CountContext(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
	require.ErrorIs(t, repo.RestoreMessage(ctx, -1), ErrMessageNotFound)
	require.ErrorIs(t, repo.QueueDeleteMessage(ctx, -1, opts.UserID, "reason", ""), ErrMessageNotFound)
}

func TestDisabledArticleRejectsReply(t *testing.T) {
	t.Parallel()
	repo, opts := maintenanceThread(t)
	ctx := t.Context()
	require.NoError(t, repo.AssertItem(ctx, opts.TypeID, opts.ItemID))
	_, err := repo.db.Update(schema.ArticleTable).Set(goqu.Record{schema.ArticleTableEnabledColName: false}).
		Where(schema.ArticleTableIDCol.Eq(opts.ItemID)).Executor().ExecContext(ctx)
	require.NoError(t, err)
	_, err = repo.Add(ctx, opts)
	require.ErrorIs(t, err, sql.ErrNoRows)
}
