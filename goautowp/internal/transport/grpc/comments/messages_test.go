package comments

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/autowp/goautowp/api/pb"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/autowp/goautowp/internal/users"
	"github.com/doug-martin/goqu/v9"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

func TestGetMessagesBatchMatchesIndividualReads(t *testing.T) {
	t.Parallel()
	server, db, pool := newTestServer(t)
	server.auth = &authn.Service{}
	_, err := pool.ExecContext(t.Context(), `
 CREATE TEMP TABLE comment_topic_subscribe (type_id integer,item_id bigint,user_id bigint,sent boolean);
 INSERT INTO comment_topic_subscribe VALUES (1,10,7,true), (1,10,8,true);
 INSERT INTO comment_vote VALUES (8,1,-1),(7,4,1);
 INSERT INTO comment_message VALUES
 (5,2,20,NULL,'2020-01-05',NULL,false,0,7,NULL,'Other topic',0);
 INSERT INTO comment_topic_view VALUES (8,1,10,'2030-01-01'),(7,2,20,NULL);
 `)
	require.NoError(t, err)

	for _, roles := range [][]string{nil, {users.RoleModer, users.RoleCommentsModer}} {
		ctx := authn.WithUser(t.Context(), authn.User{UserID: 7, Roles: roles})

		for _, fields := range []*pb.CommentMessageFields{
			{}, {IsNew: true, UserVote: true, Text: true, Vote: true}, allCommentMessageFields(),
		} {
			ids := []int64{1, 2, 3, 4}
			total := int32(4)

			includeHidden := len(roles) > 0 && !fields.GetRoute()
			if includeHidden {
				total++

				ids = append(ids, 5)
			}

			expected := &pb.CommentMessages{
				Items:     make([]*pb.CommentMessage, 0, len(ids)),
				Paginator: &pb.Pages{PageCount: 1, Current: 1, TotalItemCount: total},
			}

			for _, id := range ids {
				row, err := server.repository.Message(
					ctx,
					id,
					fields.GetText() || fields.GetPreview(),
					fields.GetVote(),
					len(roles) > 0,
				)
				require.NoError(t, err)
				item, err := server.messageExtractor.Extract(ctx, row,
					7,
					roles,
					len(roles) > 0,
					fields,
				)
				require.NoError(t, err)

				expected.Items = append(expected.Items, item)
			}

			request := &pb.GetMessagesRequest{
				ItemId: 10,
				TypeId: pb.CommentsType_PICTURES_TYPE_ID,
				Limit:  100,
				Fields: fields,
			}
			if includeHidden {
				request.ItemId = 0
				request.TypeId = pb.CommentsType_UNKNOWN
			}

			logger := &queryLogger{}
			db.Logger(logger)

			actual, err := server.GetMessages(ctx, request)
			require.NoError(t, err)
			db.Logger(nil)
			require.True(t, proto.Equal(expected, actual), "fields=%v roles=%v", fields, roles)

			requireMessageQueryCount(t, fields, logger, len(roles) > 0)
		}
	}

	var sent bool

	_, err = db.From("comment_topic_subscribe").
		Select("sent").
		Where(goqu.Ex{"user_id": 7}).
		ScanValContext(t.Context(), &sent)
	require.NoError(t, err)
	require.True(t, sent)
}

func requireMessageQueryCount(
	t *testing.T,
	fields *pb.CommentMessageFields,
	logger *queryLogger, moder bool,
) {
	t.Helper()

	if fields.GetIsNew() {
		want := 4 // count + page + two batches
		if fields.GetReplies() {
			want += 2 // tree and picture routes
			if moder {
				want++
			} // picture statuses
		}

		require.EqualValues(t, want, logger.queries.Load())
	}
}

func TestGetMessagesParallelAndSubscriptionFailureBoundary(t *testing.T) {
	t.Parallel()
	server, db, pool := newTestServer(t)
	server.auth = &authn.Service{}
	_, err := pool.ExecContext(t.Context(), `
 CREATE TEMP TABLE comment_topic_subscribe (type_id integer,item_id bigint,user_id bigint,sent boolean);
 INSERT INTO comment_topic_subscribe VALUES (1,10,7,true);
 `)
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(
		authn.WithUser(t.Context(), authn.User{UserID: 7, Roles: []string{users.RoleModer, users.RoleCommentsModer}}),
		10*time.Second,
	)
	defer cancel()

	gate := &queryLogger{}
	unblock := blockQueries(t, gate, 2)
	logger := &queryLogger{}
	logger.beforeQuery = func() {
		// Count and page are sequential; the route and status batches must start together.
		if logger.queries.Load() > 2 {
			gate.Printf("")
		}
	}
	db.Logger(logger)

	done := make(chan error, 1)

	go func() {
		_, err := server.GetMessages(ctx, &pb.GetMessagesRequest{
			ItemId: 10, TypeId: pb.CommentsType_PICTURES_TYPE_ID,
			Limit: 100, Fields: &pb.CommentMessageFields{Route: true, Status: true},
		})
		done <- err
	}()

	unblock()
	require.NoError(t, <-done)
	db.Logger(nil)

	_, err = pool.ExecContext(
		ctx,
		`UPDATE pg_temp.comment_topic_subscribe SET sent=true;
 ALTER TABLE pg_temp.picture RENAME COLUMN status TO broken_status`,
	)
	require.NoError(t, err)
	result, err := server.GetMessages(ctx, &pb.GetMessagesRequest{
		ItemId: 10, TypeId: pb.CommentsType_PICTURES_TYPE_ID,
		Limit: 1, Fields: &pb.CommentMessageFields{Status: true},
	})
	require.Error(t, err)
	require.Nil(t, result)

	var sent bool

	_, err = db.From("comment_topic_subscribe").Select("sent").ScanValContext(ctx, &sent)
	require.NoError(t, err)
	require.True(t, sent, "failed extraction must not clear subscription notification")
}

// Cancellation can discard the single connection holding temporary tables.
// Observe issued SQL directly so this check does not depend on that connection surviving.
type commentMessagesQueryLogger struct {
	updates     atomic.Int64
	queries     atomic.Int64
	beforeQuery func()
}

func (s *commentMessagesQueryLogger) Printf(_ string, args ...any) {
	if strings.Contains(fmt.Sprint(args...), `UPDATE "comment_topic_subscribe"`) {
		s.updates.Add(1)
	}

	s.queries.Add(1)

	if s.beforeQuery != nil {
		s.beforeQuery()
	}
}

func TestGetMessagesBatchCancellation(t *testing.T) {
	t.Parallel()
	server, db, _ := newTestServer(t)
	server.auth = &authn.Service{}

	ctx, cancel := context.WithTimeout(
		authn.WithUser(t.Context(), authn.User{UserID: 7}),
		10*time.Second,
	)
	defer cancel()

	started := make(chan struct{}, 2)
	logger := &commentMessagesQueryLogger{}
	logger.beforeQuery = func() {
		if logger.queries.Load() > 2 {
			started <- struct{}{}

			<-ctx.Done()
		}
	}
	db.Logger(logger)

	done := make(chan error, 1)

	go func() {
		_, err := server.GetMessages(ctx, &pb.GetMessagesRequest{
			ItemId: 10, TypeId: pb.CommentsType_PICTURES_TYPE_ID,
			Limit: 100, Fields: &pb.CommentMessageFields{IsNew: true, UserVote: true},
		})
		done <- err
	}()

	for range 2 {
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatal("both batched reads must start together")
		}
	}

	cancel()
	require.ErrorIs(t, <-done, context.Canceled)
	require.Zero(t, logger.updates.Load())
}

func TestGetMessagePage(t *testing.T) {
	t.Parallel()
	server, _, _ := newTestServer(t)

	ctx := t.Context()
	for _, size := range []int32{0, -1} {
		_, err := server.GetMessagePage(ctx, &pb.GetMessagePageRequest{MessageId: 4, PerPage: size})
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}

	_, err := server.GetMessagePage(ctx, &pb.GetMessagePageRequest{MessageId: 99, PerPage: 1})
	require.Equal(t, codes.NotFound, status.Code(err))
	page, err := server.GetMessagePage(ctx, &pb.GetMessagePageRequest{MessageId: 4, PerPage: 1})
	require.NoError(t, err)
	require.EqualValues(t, 1, page.GetPage())
	require.EqualValues(t, 10, page.GetItemId())
	require.NotEqual(t, pb.CommentsType_FORUMS_TYPE_ID, page.GetTypeId())
}

func TestGetMessagesByIDsSkipsCount(t *testing.T) {
	t.Parallel()

	server, db, _ := newTestServer(t)
	server.auth = &authn.Service{}
	ctx := authn.WithUser(t.Context(), authn.User{UserID: 7, Roles: []string{users.RoleModer}})
	logger := &queryLogger{}
	db.Logger(logger)

	result, err := server.GetMessages(ctx, &pb.GetMessagesRequest{
		Ids: []int64{1, 2, 2, 999}, Limit: 4, Fields: &pb.CommentMessageFields{Preview: true},
	})
	require.NoError(t, err)
	require.Len(t, result.GetItems(), 2)
	require.EqualValues(t, 2, result.GetPaginator().GetTotalItemCount())
	require.EqualValues(t, 1, result.GetPaginator().GetPageCount())
	require.EqualValues(t, 1, logger.queries.Load())
}

func TestRecentCommentsSkipCount(t *testing.T) {
	t.Parallel()
	server, db, _ := newTestServer(t)
	server.auth = &authn.Service{}
	ctx := authn.WithUser(t.Context(), authn.User{UserID: 7, Roles: []string{users.RoleModer}})
	logger := &queryLogger{}
	db.Logger(logger)

	result, err := server.GetMessages(ctx, &pb.GetMessagesRequest{Limit: 1, SkipPaginator: true})
	require.NoError(t, err)
	require.Len(t, result.GetItems(), 1)
	require.EqualValues(t, 1, logger.queries.Load())
}

func TestDiscussionPagination(t *testing.T) {
	t.Parallel()
	server, db, pool := newTestServer(t)
	server.auth = &authn.Service{}
	ctx := authn.WithUser(t.Context(), authn.User{})
	logger := &queryLogger{}
	db.Logger(logger)

	request := &pb.GetMessagesRequest{ItemId: 10, TypeId: pb.CommentsType_PICTURES_TYPE_ID, NoParents: true}
	result, err := server.GetMessages(ctx, request)
	require.NoError(t, err)
	require.Len(t, result.GetItems(), 1)
	require.EqualValues(t, 1, logger.queries.Load())

	_, err = pool.ExecContext(ctx, `INSERT INTO comment_message
 SELECT n,1,10,NULL,'2020-01-05',NULL,false,0,7,NULL,'extra',0,0
 FROM generate_series(5,54) n`)
	require.NoError(t, err)
	result, err = server.GetMessages(ctx, request)
	require.NoError(t, err)
	require.Len(t, result.GetItems(), 50)
	require.EqualValues(t, 2, result.GetPaginator().GetPageCount())

	request.Page = 2
	result, err = server.GetMessages(ctx, request)
	require.NoError(t, err)
	require.Len(t, result.GetItems(), 1)
	require.EqualValues(t, 54, result.GetItems()[0].GetId())

	request.Page = 1
	request.NoParents = false
	request.ExcludeDeleted = true
	result, err = server.GetMessages(ctx, request)
	require.NoError(t, err)
	require.EqualValues(t, 53, result.GetPaginator().GetTotalItemCount())
}
