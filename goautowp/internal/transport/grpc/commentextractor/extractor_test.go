package commentextractor

import (
	"context"
	"database/sql"
	"sync/atomic"
	"testing"
	"time"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/comments"
	"github.com/autowp/goautowp/internal/frontend"
	"github.com/autowp/goautowp/internal/pictures"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/transport/extraction"
	"github.com/autowp/goautowp/internal/users"
	"github.com/doug-martin/goqu/v9"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func newTestExtractor(
	t *testing.T,
) (*Extractor, *schema.CommentMessageRow, *goqu.Database, *sql.DB) {
	t.Helper()

	db, pool, _ := newTestDB(t)
	_, err := pool.ExecContext(t.Context(), `
  CREATE TEMP TABLE picture (id bigint, identity text, status text);
  CREATE TEMP TABLE comment_message (
   id bigint, type_id integer, item_id bigint, parent_id bigint,
   datetime timestamptz, updated_at timestamptz, deleted boolean,
   moderator_attention integer, author_id bigint, ip inet, message text, vote integer,
   replies_count integer default 0, delete_date timestamptz
  );
  CREATE TEMP TABLE comment_vote (user_id bigint, comment_id bigint, vote integer);
  CREATE TEMP TABLE comment_topic_view (user_id bigint, type_id integer, item_id bigint, timestamp timestamptz);
  INSERT INTO picture VALUES (10, 'comment-picture', 'accepted');
  INSERT INTO comment_message VALUES
   (1, 1, 10, NULL, '2020-01-01', '2020-02-01', false, 1, 7, '127.0.0.1', 'Root message', 5),
   (2, 1, 10, 1, '2020-01-02', NULL, false, 0, 8, '127.0.0.2', 'First reply', 2),
   (3, 1, 10, 1, '2020-01-03', NULL, true, 2, NULL, '127.0.0.3', 'Deleted reply', -1),
   (4, 1, 10, 2, '2020-01-04', NULL, false, 0, 9, '127.0.0.4', 'Nested reply', 1);
  INSERT INTO comment_vote VALUES (7, 1, 1), (7, 2, -1);
  INSERT INTO comment_topic_view VALUES (7, 1, 10, '2020-01-02');
 `)
	require.NoError(t, err)

	server := New(
		comments.NewRepository(db, nil, nil, nil, nil),
		pictures.NewRepository(pictures.RepositoryDependencies{DB: db}),
	)
	row, err := server.repository.Message(t.Context(), 1, true, true, true)
	require.NoError(t, err)

	db.Logger(nil)

	return server, row, db, pool
}

func allCommentMessageFields() *pb.CommentMessageFields {
	return &pb.CommentMessageFields{
		IsNew: true, Preview: true, Text: true, Vote: true, UserVote: true, Route: true, Replies: true, Status: true,
	}
}

func TestExtractMessageConcurrentReads(t *testing.T) {
	t.Parallel()

	server, row, db, _ := newTestExtractor(t)
	fields := allCommentMessageFields()
	original := proto.Clone(fields)
	originalRow := *row
	roles := []string{users.RoleModer, users.RoleCommentsModer}

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	gate := &queryLogger{}
	unblock := blockQueries(t, gate, 4)

	var (
		tree            atomic.Bool
		active, maximum atomic.Int64
	)

	db.Logger(&queryLogger{beforeQuery: func() {
		if !tree.Swap(true) {
			return
		}

		current := active.Add(1)
		defer active.Add(-1)

		for old := maximum.Load(); current > old; old = maximum.Load() {
			if maximum.CompareAndSwap(old, current) {
				break
			}
		}

		gate.Printf("")
	}})

	done := make(chan error, 1)

	var actual *pb.CommentMessage

	go func() {
		var extractErr error

		actual, extractErr = server.Extract(ctx, row, 7, roles, true, fields)
		done <- extractErr
	}()

	unblock()
	require.NoError(t, <-done)

	db.Logger(nil)

	serialCtx := extraction.WithInlineLookups(ctx)
	expected, err := server.Extract(serialCtx, row, 7, roles, true, fields)
	require.NoError(t, err)
	require.True(t, proto.Equal(expected, actual))
	require.EqualValues(t, 4, maximum.Load(), "recursive replies must share the concurrency limit")
	require.True(t, proto.Equal(original, fields))
	require.Equal(t, originalRow, *row)
	require.False(t, actual.GetIsNew())
	require.EqualValues(t, 1, actual.GetUserVote())
	require.Equal(t, "127.0.0.1", actual.GetIpAddress())
	require.Equal(t, "Root message", actual.GetText())
	require.Equal(t, frontend.PictureRoute("comment-picture"), actual.GetRoute())
	require.Equal(t, pb.PictureStatus_PICTURE_STATUS_ACCEPTED, actual.GetPictureStatus())
	require.Len(t, actual.GetReplies(), 2)
	require.EqualValues(t, 3, actual.GetReplies()[0].GetId())
	require.Equal(t, "Deleted reply", actual.GetReplies()[0].GetText())
	require.True(t, actual.GetReplies()[0].GetIsNew())
	require.EqualValues(t, 2, actual.GetReplies()[1].GetId())
	require.Len(t, actual.GetReplies()[1].GetReplies(), 1)
	require.EqualValues(t, 4, actual.GetReplies()[1].GetReplies()[0].GetId())
}

func TestExtractMessagePermissionsAndFields(t *testing.T) {
	t.Parallel()

	server, row, _, pool := newTestExtractor(t)
	_, err := pool.ExecContext(t.Context(), "UPDATE comment_message SET parent_id=3 WHERE id=4")
	require.NoError(t, err)

	fields := allCommentMessageFields()
	actual, err := server.Extract(t.Context(), row, 0, nil, false, fields)
	require.NoError(t, err)
	require.False(t, actual.GetIsNew())
	require.Zero(t, actual.GetUserVote())
	require.Empty(t, actual.GetIpAddress())
	require.Equal(t, pb.PictureStatus_PICTURE_STATUS_UNKNOWN, actual.GetPictureStatus())
	require.Len(t, actual.GetReplies(), 2)
	deleted := actual.GetReplies()[0]
	require.True(t, deleted.GetDeleted())
	require.Empty(t, deleted.GetText())
	require.Empty(t, deleted.GetPreview())
	require.Empty(t, deleted.GetRoute())
	require.Len(t, deleted.GetReplies(), 1)
	require.EqualValues(t, 4, deleted.GetReplies()[0].GetId())
	require.Zero(t, deleted.GetVote())

	empty, err := New(nil, nil).Extract(t.Context(), row, 7, nil, false, nil)
	require.NoError(t, err)
	require.Empty(t, empty.GetText())
	require.Nil(t, empty.GetReplies())
	require.Equal(t, row.ID, empty.GetId())
}

func TestExtractMessageCancellation(t *testing.T) {
	t.Parallel()

	server, row, db, pool := newTestExtractor(t)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	connection, err := pool.Conn(ctx)
	require.NoError(t, err)

	defer func() { require.NoError(t, connection.Close()) }()

	started := make(chan struct{}, 4)

	db.Logger(&queryLogger{beforeQuery: func() { started <- struct{}{} }})

	done := make(chan error, 1)

	go func() {
		fields := allCommentMessageFields()
		fields.Replies = false

		_, extractErr := server.Extract(ctx, row, 7,
			[]string{users.RoleModer}, true, fields)
		done <- extractErr
	}()

	for range 4 {
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatal("message reads did not start together")
		}
	}

	cancel()
	require.ErrorIs(t, <-done, context.Canceled)
}

func TestExtractMessageReadFailure(t *testing.T) {
	t.Parallel()

	server, row, db, pool := newTestExtractor(t)
	_, err := pool.ExecContext(t.Context(), "ALTER TABLE comment_vote RENAME COLUMN vote TO broken_vote")
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	actual, err := server.Extract(ctx, row, 7,
		[]string{users.RoleModer}, true, allCommentMessageFields())
	require.ErrorContains(t, err, "comment_vote")
	require.Nil(t, actual)
	require.NoError(t, ctx.Err(), "a failed child must not cancel the caller's context")
	// The pool can still count a pending replacement connection after a canceled read returns.
	require.Eventually(t, func() bool { return pool.Stats().InUse == 0 }, time.Second, time.Millisecond,
		"canceled reads must release their connections")

	db.Logger(nil)
}

func TestReplyBounds(t *testing.T) {
	t.Parallel()
	extractor, row, _, pool := newTestExtractor(t)
	_, err := pool.ExecContext(t.Context(), `DELETE FROM comment_message WHERE id>1;
 INSERT INTO comment_message(id,type_id,item_id,parent_id,datetime,replies_count,deleted,moderator_attention)
 SELECT n,1,10,1,'2021-01-01',0,false,0 FROM generate_series(2,52) n;
 INSERT INTO comment_message(id,type_id,item_id,parent_id,datetime,replies_count,deleted,moderator_attention)
 SELECT n,1,10,n-1,'2021-01-01',1,false,0 FROM generate_series(53,80) n;`)
	require.NoError(t, err)

	row.RepliesCount = 51
	root, err := extractor.Extract(t.Context(), row, 0, nil, false, &pb.CommentMessageFields{Replies: true})
	require.NoError(t, err)
	require.Len(t, root.GetReplies(), 50)
	require.True(t, root.GetHasMoreReplies())

	for range 21 {
		require.NotEmpty(t, root.GetReplies())
		root = root.GetReplies()[0]
	}

	require.Empty(t, root.GetReplies())
	require.True(t, root.GetHasMoreReplies())
}
