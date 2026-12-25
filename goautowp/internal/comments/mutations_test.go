package comments

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	"github.com/stretchr/testify/require"
)

func TestConcurrentLastVote(t *testing.T) {
	t.Parallel()
	repo, db, opts := newCommentThread(t)
	ctx := t.Context()
	voter := createRandomUser(ctx, t, db)
	second, err := repo.Add(ctx, opts)
	require.NoError(t, err)

	done := make(chan error, 2)
	start := make(chan struct{})

	for _, id := range []int64{opts.ParentID, second} {
		go func() {
			<-start

			_, voteErr := repo.VoteComment(ctx, voter, id, 1)
			done <- voteErr
		}()
	}

	close(start)

	firstErr, secondErr := <-done, <-done
	if firstErr != nil {
		firstErr, secondErr = secondErr, firstErr
	}

	require.NoError(t, firstErr)
	require.ErrorIs(t, secondErr, ErrVoteLimit)

	var ids []int64

	err = db.Select(schema.CommentVoteTableCommentIDCol).
		From(schema.CommentVoteTable).
		Where(schema.CommentVoteTableUserIDCol.Eq(voter)).
		ScanValsContext(ctx, &ids)
	require.NoError(t, err)
	require.Len(t, ids, 1)
	total, err := repo.VoteComment(ctx, voter, ids[0], 1)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)

	_, err = repo.VoteComment(ctx, voter, ids[0], -1)
	require.ErrorIs(t, err, ErrVoteLimit)
	current, err := repo.UserVote(ctx, voter, ids[0])
	require.NoError(t, err)
	require.EqualValues(t, 1, current)

	var left int

	found, err := db.Select(schema.UserTableVotesLeftCol).
		From(schema.UserTable).
		Where(schema.UserTableIDCol.Eq(voter)).
		ScanValContext(ctx, &left)
	require.NoError(t, err)
	require.True(t, found)
	require.Zero(t, left)
}

func TestConcurrentCommentRating(t *testing.T) {
	t.Parallel()
	repo, db, opts := newCommentThread(t)
	ctx := t.Context()

	const voters = 5

	done := make(chan error, voters)
	for range voters {
		voter := createRandomUser(ctx, t, db)
		go func() {
			_, err := repo.VoteComment(ctx, voter, opts.ParentID, 1)
			done <- err
		}()
	}

	var result error
	for range voters {
		result = errors.Join(result, <-done)
	}

	require.NoError(t, result)

	var total int

	found, err := db.Select(schema.CommentMessageTableVoteCol).From(schema.CommentMessageTable).
		Where(schema.CommentMessageTableIDCol.Eq(opts.ParentID)).ScanValContext(ctx, &total)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, voters, total)
}

func TestMoveNestedReply(t *testing.T) {
	t.Parallel()
	repo, db := createRepository(t)
	ctx := t.Context()
	userID := createRandomUser(ctx, t, db)

	var topic int64

	found, err := db.Insert(schema.ForumsTopicsTable).
		Rows(goqu.Record{schema.ForumsTopicsTableAuthorIDColName: userID}).
		Returning(schema.ForumsTopicsTableIDCol).
		Executor().
		ScanValContext(ctx, &topic)
	require.NoError(t, err)
	require.True(t, found)

	opts := AddOptions{
		TypeID:     schema.CommentMessageTypeIDForums,
		ItemID:     topic,
		UserID:     userID,
		Message:    "post",
		RemoteAddr: "127.0.0.1",
	}
	parent, err := repo.Add(ctx, opts)
	require.NoError(t, err)

	opts.ParentID = parent
	root, err := repo.Add(ctx, opts)
	require.NoError(t, err)

	opts.ParentID = root
	child, err := repo.Add(ctx, opts)
	require.NoError(t, err)
	require.ErrorIs(t, repo.MoveMessage(ctx, root, topic, schema.CommentMessageTypeIDPictures, -1), sql.ErrNoRows)
	checkReply(t, db, root, parent)
	dst := createTestPicture(t, db)
	require.ErrorIs(
		t,
		repo.MoveMessage(ctx, root, topic+1, schema.CommentMessageTypeIDPictures, dst),
		ErrMessageChanged,
	)
	checkCanceledMove(t, repo, db, topic, root, dst)
	checkReply(t, db, root, parent)
	checkReply(t, db, child, root)
	require.NoError(t, repo.MoveMessage(ctx, root, topic, schema.CommentMessageTypeIDPictures, dst))
	checkReply(t, db, child, root)

	opts.ParentID = parent
	checkThread(t, db, opts, 0, false)
	opts.ParentID = root
	opts.TypeID = schema.CommentMessageTypeIDPictures
	opts.ItemID = dst
	checkThread(t, db, opts, 1, false)
	count, err := db.From(schema.CommentMessageTable).
		Where(schema.CommentMessageTableIDCol.Eq(root), schema.CommentMessageTableParentIDCol.IsNull()).
		CountContext(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
	require.NoError(t, repo.MoveMessage(ctx, parent, topic, schema.CommentMessageTypeIDPictures, dst))
	count, err = db.From(schema.ForumsTopicsTable).Where(schema.ForumsTopicsTableIDCol.Eq(topic),
		schema.ForumsTopicsTableStatusCol.Eq(schema.ForumsTopicStatusDeleted),
		schema.ForumsTopicsTableDeletedAtCol.IsNotNull()).CountContext(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
}

func checkCanceledMove(t *testing.T, repo *Repository, db *goqu.Database, topic, root, dst int64) {
	t.Helper()
	ctx := t.Context()
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)

	defer func() { _ = tx.Rollback() }()
	// Block the source recount after the entire branch has been updated.
	require.NoError(t, lockTopic(ctx, tx, schema.CommentMessageTypeIDForums, topic))

	moveCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- repo.MoveMessage(moveCtx, root, topic, schema.CommentMessageTypeIDPictures, dst) }()

	waitForCommentLock(t, tx)
	cancel()
	require.Error(t, <-done)
}

func TestResolveClosedTopicOnce(t *testing.T) {
	t.Parallel()
	repo, db := createRepository(t)
	ctx := t.Context()
	userID := createRandomUser(ctx, t, db)

	var topic int64

	found, err := db.Insert(schema.ForumsTopicsTable).Rows(goqu.Record{
		schema.ForumsTopicsTableAuthorIDColName: userID,
	}).Returning(schema.ForumsTopicsTableIDCol).Executor().ScanValContext(ctx, &topic)
	require.NoError(t, err)
	require.True(t, found)

	post := AddOptions{
		TypeID: schema.CommentMessageTypeIDForums, ItemID: topic, UserID: userID,
		RemoteAddr: "127.0.0.1", Message: "question", ModeratorAttention: true,
	}
	parent, err := repo.Add(ctx, post)
	require.NoError(t, err)

	setStatus := func(status schema.ForumsTopicStatus) {
		_, err := db.Update(schema.ForumsTopicsTable).Set(goqu.Record{schema.ForumsTopicsTableStatusColName: status}).
			Where(schema.ForumsTopicsTableIDCol.Eq(topic)).Executor().ExecContext(ctx)
		require.NoError(t, err)
	}
	setStatus(schema.ForumsTopicStatusClosed)

	post.ParentID = parent
	post.ModeratorAttention = false
	post.Message = "resolved"
	_, err = repo.Add(ctx, post)
	require.ErrorIs(t, err, ErrForumsTopicClosed)

	post.ResolveParent = true
	done := make(chan error, 2)

	for range 2 {
		go func() { _, err := repo.Add(ctx, post); done <- err }()
	}

	first, second := <-done, <-done
	if first != nil {
		first, second = second, first
	}

	require.NoError(t, first)
	require.ErrorIs(t, second, ErrMessageChanged)

	request := Request{UserID: userID, ExcludeDeleted: true, SkipPaginator: true, PerPage: 10}
	rows, _, err := repo.Messages(ctx, request)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	setStatus(schema.ForumsTopicStatusDeleted)

	rows, _, err = repo.Messages(ctx, request)
	require.NoError(t, err)
	require.Empty(t, rows)

	_, err = repo.Add(ctx, post)
	require.ErrorIs(t, err, ErrForumsTopicClosed)
}
