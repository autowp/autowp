package forums

import (
	"context"
	"database/sql"
	"sync/atomic"
	"testing"
	"time"

	"github.com/autowp/goautowp/internal/comments"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/util"
	"github.com/doug-martin/goqu/v9"
	"github.com/stretchr/testify/require"
)

func newForumsParallelTestServer(t *testing.T) (*Repository, *goqu.Database, *sql.DB) {
	t.Helper()

	db, pool := newTestDB(t)
	_, err := pool.ExecContext(t.Context(), `
  CREATE TEMP TABLE forums_themes (id bigint, is_moderator boolean);
  CREATE TEMP TABLE forums_topics (
   id bigint, name text, status text, created_at timestamptz, author_id bigint, theme_id bigint
  );
  CREATE TEMP TABLE comment_topic (type_id integer, item_id bigint, messages integer, last_update timestamptz);
  CREATE TEMP TABLE comment_topic_view (type_id integer, item_id bigint, user_id bigint, timestamp timestamptz);
  CREATE TEMP TABLE comment_topic_subscribe (type_id integer, item_id bigint, user_id bigint);
  CREATE TEMP TABLE comment_message (type_id integer, item_id bigint, datetime timestamptz);
  INSERT INTO forums_themes VALUES (1, false), (2, true);
  INSERT INTO forums_topics
   SELECT id, 'Topic ' || id, CASE WHEN id = 14 THEN 'deleted' WHEN id = 12 THEN 'closed' ELSE 'normal' END,
    '2020-01-01', 8, CASE WHEN id = 13 THEN 2 ELSE 1 END FROM generate_series(1, 14) id;
  INSERT INTO comment_topic SELECT 5, id, 3, '2020-01-01'::timestamptz + id * interval '1 day'
   FROM generate_series(1, 14) id;
  INSERT INTO comment_topic_view VALUES (5, 12, 7, '2020-01-02');
  INSERT INTO comment_topic_subscribe SELECT 5, id, 7 FROM generate_series(2, 14, 2) id;
  INSERT INTO comment_topic_subscribe VALUES (5, 1, 8);
  INSERT INTO comment_message SELECT 5, id, stamp::timestamptz
   FROM generate_series(1, 14) id CROSS JOIN (VALUES ('2020-01-01'), ('2020-01-03'), ('2020-01-04')) dates(stamp);
 `)
	require.NoError(t, err)

	db.Logger(nil)

	return NewRepository(db, comments.NewRepository(db, nil, nil, nil, nil)), db, pool
}

func TestForumsTopicsConcurrentReads(t *testing.T) {
	t.Parallel()

	server, db, _ := newForumsParallelTestServer(t)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	gate := &queryLogger{}
	unblock := blockQueries(t, gate, 2)

	var seen, active, maximum atomic.Int64

	db.Logger(&queryLogger{beforeQuery: func() {
		// Pagination count and topic selection precede enrichment.
		if seen.Add(1) <= 2 {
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

	var actual []*schema.ForumsTopicRow

	var pages *util.Pages

	go func() {
		var extractErr error

		actual, pages, extractErr = server.Topics(ctx, TopicOptions{ThemeID: 1, UserID: 7, Page: 1})
		done <- extractErr
	}()

	unblock()
	require.NoError(t, <-done)

	db.Logger(nil)
	require.EqualValues(t, 2, maximum.Load())
	require.EqualValues(t, 4, seen.Load(), "count, page, unread counts and subscriptions")

	expected, expectedPages, err := server.Topics(ctx, TopicOptions{ThemeID: 1, UserID: 7, Page: 1})
	require.NoError(t, err)
	require.Equal(t, expected, actual)
	require.Equal(t, expectedPages, pages)
	require.EqualValues(t, 12, pages.TotalItemCount)
	require.EqualValues(t, 2, pages.PageCount)
	require.Len(t, actual, 10)

	for index, topic := range actual {
		require.EqualValues(t, 12-index, topic.ID)
		require.EqualValues(t, 3, topic.Messages)
		require.Equal(t, topic.ID%2 == 0, topic.Subscription)

		if topic.ID == 12 {
			require.EqualValues(t, 2, topic.NewMessages)
		} else {
			require.EqualValues(t, 3, topic.NewMessages)
		}
	}

	// Standalone preparation also overlaps its two independent reads.
	gate = &queryLogger{}
	unblock = blockQueries(t, gate, 2)

	db.Logger(gate)

	topic := &schema.ForumsTopicRow{ID: 12, Messages: 3}

	go func() { done <- server.prepareTopic(ctx, topic, 7) }()

	unblock()
	require.NoError(t, <-done)

	db.Logger(nil)
	require.Equal(t, actual[0].Messages, topic.Messages)
	require.Equal(t, actual[0].NewMessages, topic.NewMessages)
	require.Equal(t, actual[0].Subscription, topic.Subscription)
}

func TestForumsTopicsFiltersAndPages(t *testing.T) {
	t.Parallel()

	server, db, _ := newForumsParallelTestServer(t)
	count, err := server.GetUserSummary(t.Context(), 7, false)
	require.NoError(t, err)
	require.Equal(t, 6, count)

	logger := &queryLogger{}
	db.Logger(logger)

	_, _, err = server.Topics(t.Context(), TopicOptions{UserID: 7, Subscription: true})
	require.NoError(t, err)
	require.EqualValues(t, 3, logger.queries.Load())
	db.Logger(nil)

	for _, testCase := range []struct {
		userID                  int64
		moderator, subscription bool
		themeID                 int64
		page                    int32
		ids                     []int64
		total                   int32
	}{
		{themeID: 1, page: 2, ids: []int64{2, 1}, total: 12},
		{userID: 7, subscription: true, ids: []int64{12, 10, 8, 6, 4, 2}, total: 6},
		{moderator: true, page: 2, ids: []int64{3, 2, 1}, total: 13},
		{themeID: 2, ids: []int64{}, total: 0},
		{themeID: 2, moderator: true, ids: []int64{13}, total: 1},
	} {
		rows, pages, err := server.Topics(t.Context(), TopicOptions{
			ThemeID: testCase.themeID, UserID: testCase.userID,
			Moderator: testCase.moderator, Subscription: testCase.subscription, Page: testCase.page,
		})
		require.NoError(t, err)
		require.NotNil(t, rows)

		ids := make([]int64, 0, len(rows))
		for _, row := range rows {
			ids = append(ids, row.ID)
			if testCase.userID == 0 {
				require.Zero(t, row.NewMessages)
				require.False(t, row.Subscription)
			}
		}

		require.Equal(t, testCase.ids, ids)
		require.Equal(t, testCase.total, pages.TotalItemCount)
	}
}

func TestForumsTopicsCancellation(t *testing.T) {
	t.Parallel()

	server, db, pool := newForumsParallelTestServer(t)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	var queries atomic.Int64

	started := make(chan struct{}, 2)

	db.Logger(&queryLogger{beforeQuery: func() {
		if queries.Add(1) > 2 {
			started <- struct{}{}

			<-ctx.Done()
		}
	}})

	done := make(chan error, 1)

	go func() {
		_, _, extractErr := server.Topics(ctx, TopicOptions{ThemeID: 1, UserID: 7, Page: 1})
		done <- extractErr
	}()

	for range 2 {
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatal("topic enrichment reads did not start together")
		}
	}

	cancel()
	require.ErrorIs(t, <-done, context.Canceled)
	require.Zero(t, pool.Stats().InUse)
}

func TestForumsTopicsReadFailure(t *testing.T) {
	t.Parallel()

	server, _, pool := newForumsParallelTestServer(t)
	_, err := pool.ExecContext(
		t.Context(), "ALTER TABLE comment_topic_subscribe RENAME COLUMN user_id TO broken_user_id",
	)
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	rows, pages, err := server.Topics(ctx, TopicOptions{ThemeID: 1, UserID: 7, Page: 1})
	require.ErrorContains(t, err, "user_id")
	require.Nil(t, rows)
	require.Nil(t, pages)
	require.NoError(t, ctx.Err())
	require.Zero(t, pool.Stats().InUse)
}

func TestForumsTopicStatisticsBatch(t *testing.T) {
	t.Parallel()

	server, db, pool := newForumsParallelTestServer(t)
	_, err := pool.ExecContext(t.Context(), `
  INSERT INTO comment_topic_view VALUES
   (5, 11, 7, NULL), (5, 10, 7, '2019-01-01'), (5, 9, 7, '2021-01-01'),
   (1, 12, 7, '2021-01-01'), (5, 12, 8, '2021-01-01');
  INSERT INTO comment_message VALUES (5, 12, '2020-01-02'), (1, 12, '2022-01-01');
 `)
	require.NoError(t, err)

	logger := &queryLogger{}

	db.Logger(logger)

	result, err := server.commentsRepository.TopicsStatForUser(t.Context(), schema.CommentMessageTypeIDForums,
		[]int64{12, 11, 10, 9, 8, 999, 12}, 7)
	require.NoError(t, err)
	require.EqualValues(t, 2, logger.queries.Load())
	require.Equal(t, map[int64]comments.TopicStat{
		12: {Messages: 3, NewMessages: 2}, 11: {Messages: 3, NewMessages: 3},
		10: {Messages: 3, NewMessages: 3}, 9: {Messages: 3, NewMessages: 0}, 8: {Messages: 3, NewMessages: 3},
	}, result)

	logger.queries.Store(0)

	anonymous, err := server.commentsRepository.TopicsStatForUser(t.Context(), schema.CommentMessageTypeIDForums,
		[]int64{12, 11}, 0)
	require.NoError(t, err)
	require.EqualValues(t, 1, logger.queries.Load())
	require.Equal(t, comments.TopicStat{Messages: 3, NewMessages: 3}, anonymous[12])

	other, err := server.commentsRepository.TopicsStatForUser(t.Context(), schema.CommentMessageTypeIDForums,
		[]int64{12}, 8)
	require.NoError(t, err)
	require.Zero(t, other[12].NewMessages)

	subscriptions, err := server.commentsRepository.SubscribedTopics(t.Context(), 7,
		schema.CommentMessageTypeIDForums, []int64{12, 11, 10, 999})
	require.NoError(t, err)
	require.Equal(t, map[int64]bool{12: true, 10: true}, subscriptions)

	logger.queries.Store(0)

	empty, err := server.commentsRepository.TopicsStatForUser(t.Context(), schema.CommentMessageTypeIDForums, nil, 7)
	require.NoError(t, err)
	require.Nil(t, empty)
	subscriptions, err = server.commentsRepository.SubscribedTopics(
		t.Context(), 7, schema.CommentMessageTypeIDForums, nil,
	)
	require.NoError(t, err)
	require.Empty(t, subscriptions)
	require.Zero(t, logger.queries.Load())

	// Cancel between the statistics query and the batched unread-count query.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	logger.beforeQuery = func() {
		if logger.queries.Load() == 2 {
			cancel()
		}
	}
	result, err = server.commentsRepository.TopicsStatForUser(ctx, schema.CommentMessageTypeIDForums, []int64{12}, 7)
	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, result)
	require.Zero(t, pool.Stats().InUse)
}

func TestForumsTopicStatisticsCapturedTimestamp(t *testing.T) {
	t.Parallel()

	server, db, pool := newForumsParallelTestServer(t)
	logger := &queryLogger{}

	logger.beforeQuery = func() {
		if logger.queries.Load() == 2 {
			_, err := pool.ExecContext(t.Context(),
				"UPDATE pg_temp.comment_topic_view SET timestamp = '2021-01-01' WHERE user_id = 7")
			require.NoError(t, err)
		}
	}

	db.Logger(logger)

	result, err := server.commentsRepository.TopicsStatForUser(t.Context(), schema.CommentMessageTypeIDForums,
		[]int64{12}, 7)
	require.NoError(t, err)
	require.EqualValues(t, 2, result[12].NewMessages, "use the timestamp read before the concurrent update")
}

func TestCreateTopicRollbackAndRetry(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db, pool := newTestDB(t)
	_, err := pool.ExecContext(ctx, `
 CREATE TEMP TABLE forums_themes (id integer primary key,disable_topics boolean,topics integer,messages integer);
 CREATE TEMP TABLE forums_theme_parent (forum_theme_id integer,parent_id integer);
 CREATE TEMP TABLE comment_submission(user_id bigint,request_id uuid,payload_hash bytea,
 result_id bigint DEFAULT 0,PRIMARY KEY(user_id,request_id));
 CREATE TEMP TABLE forums_topics (LIKE public.forums_topics INCLUDING ALL);
 CREATE TEMP TABLE comment_message (LIKE public.comment_message INCLUDING ALL);
 CREATE TEMP TABLE comment_topic (LIKE public.comment_topic INCLUDING ALL);
 CREATE TEMP TABLE comment_topic_view (LIKE public.comment_topic_view INCLUDING ALL);
 CREATE TEMP TABLE comment_topic_subscribe (LIKE public.comment_topic_subscribe INCLUDING ALL);
 CREATE TEMP TABLE users(id integer,forums_topics integer,forums_messages integer,last_message_time timestamptz,
 CONSTRAINT force_failure CHECK(forums_topics=0));
 INSERT INTO users VALUES(7,0,0,NULL);
 INSERT INTO forums_themes VALUES(1,false,0,0);
 INSERT INTO forums_theme_parent VALUES(1,1);`)
	require.NoError(t, err)

	callbacks := 0
	repo := NewRepository(
		db,
		comments.NewRepository(db, nil, nil, nil, func(context.Context, *goqu.TxDatabase, int64) (func(), error) {
			return func() { callbacks++ }, nil
		}),
	)
	opts := NewTopic{
		ThemeID:   1,
		Name:      "Topic",
		Subscribe: true,
		Post: comments.AddOptions{
			RequestID:  "1371b108-0427-4257-b164-8a871ba785df",
			UserID:     7,
			Message:    "First",
			RemoteAddr: "127.0.0.1",
		},
	}
	id, err := repo.AddTopic(ctx, opts)
	require.ErrorContains(t, err, "force_failure")
	require.Zero(t, id)
	require.Zero(t, callbacks)

	_, err = pool.ExecContext(ctx, "ALTER TABLE users DROP CONSTRAINT force_failure")
	require.NoError(t, err)
	id, err = repo.AddTopic(ctx, opts)
	require.NoError(t, err)
	require.Positive(t, id)

	replay, err := repo.AddTopic(ctx, opts)
	require.NoError(t, err)
	require.Equal(t, id, replay)
	require.Equal(t, 1, callbacks)

	for _, table := range []string{
		schema.ForumsTopicsTableName, schema.CommentMessageTableName, schema.CommentTopicTableName,
		schema.CommentTopicViewTableName, schema.CommentTopicSubscribeTableName,
	} {
		count, err := db.From(goqu.T(table)).CountContext(ctx)
		require.NoError(t, err)
		require.EqualValues(t, 1, count, table)
	}

	count, err := db.From(schema.ForumsThemesTable).
		Where(schema.ForumsThemesTableTopicsCol.Eq(1), schema.ForumsThemesTableMessagesCol.Eq(1)).
		CountContext(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, count)

	reply := opts.Post
	reply.RequestID = "b19aa06d-6d96-4155-9242-be520294ab0f"
	reply.TypeID = schema.CommentMessageTypeIDForums
	reply.ItemID = id
	reply.Message = "Reply"
	replyID, err := repo.commentsRepository.Add(ctx, reply)
	require.NoError(t, err)

	replay, err = repo.commentsRepository.Add(ctx, reply)
	require.NoError(t, err)
	require.Equal(t, replyID, replay)

	reply.Message = "Another"
	_, err = repo.commentsRepository.Add(ctx, reply)
	require.ErrorIs(t, err, comments.ErrSubmissionConflict)

	check := func(expected int) {
		t.Helper()

		var messages int

		found, err := db.Select(schema.ForumsThemesTableMessagesCol).
			From(schema.ForumsThemesTable).
			Where(schema.ForumsThemesTableIDCol.Eq(1)).
			ScanValContext(ctx, &messages)
		require.NoError(t, err)
		require.True(t, found)
		require.Equal(t, expected, messages)
	}
	check(2)

	replyResult, err := repo.commentsRepository.DeleteMessageByAuthor(ctx, replyID, reply.UserID)
	require.NoError(t, err)
	require.True(t, replyResult.Removed)
	require.False(t, replyResult.TopicDeleted)
	check(1)

	var first int64

	found, err := db.From(schema.CommentMessageTable).
		Select(schema.CommentMessageTableIDCol).
		ScanValContext(ctx, &first)
	require.NoError(t, err)
	require.True(t, found)

	firstResult, err := repo.commentsRepository.DeleteMessageByAuthor(ctx, first, reply.UserID)
	require.NoError(t, err)
	require.True(t, firstResult.Removed)
	require.True(t, firstResult.TopicDeleted)
	check(0)

	count, err = db.From(schema.ForumsTopicsTable).Where(schema.ForumsTopicsTableIDCol.Eq(id),
		schema.ForumsTopicsTableStatusCol.Eq(schema.ForumsTopicStatusDeleted),
		schema.ForumsTopicsTableDeletedAtCol.IsNotNull()).
		CountContext(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
	count, err = db.From(schema.ForumsThemesTable).Where(schema.ForumsThemesTableTopicsCol.Eq(0)).CountContext(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
}

func TestForumSummaryOrder(t *testing.T) {
	t.Parallel()
	repo, db, pool := newForumsParallelTestServer(t)
	ctx := t.Context()
	_, err := pool.ExecContext(ctx, `
 CREATE TEMP TABLE forums_theme_parent(forum_theme_id bigint,parent_id bigint);
 INSERT INTO forums_theme_parent VALUES(1,1),(2,1);
 ALTER TABLE comment_message ADD COLUMN id bigint DEFAULT 1, ADD COLUMN author_id bigint,
 ADD COLUMN deleted boolean DEFAULT false;
 INSERT INTO comment_message(type_id,item_id,datetime,id,deleted) VALUES(5,12,'2020-01-05',3,true);
 INSERT INTO comment_message(type_id,item_id,datetime,id) VALUES(5,12,'2020-01-04',2);
 UPDATE comment_topic SET last_update='2020-01-01';`)
	require.NoError(t, err)

	logger := &queryLogger{}
	db.Logger(logger)

	topics, err := repo.LastTopics(ctx, []int64{1, 2}, false)
	require.NoError(t, err)
	require.Len(t, topics, 1)
	require.EqualValues(t, 12, topics[0].ID)

	require.EqualValues(t, 2, topics[0].LastID.Int64)
	require.EqualValues(t, 1, logger.queries.Load())

	page, _, err := repo.Topics(ctx, TopicOptions{ThemeID: 1, Page: 1, IncludeLastMessage: true})
	require.NoError(t, err)
	require.EqualValues(t, 2, page[0].LastID.Int64)
	logger.queries.Store(0)

	rows, pages, err := repo.Topics(ctx, TopicOptions{ThemeID: 1, UserID: 7, Page: 2, Brief: true, OpenOnly: true})
	require.NoError(t, err)
	require.EqualValues(t, 2, pages.PageCount)
	require.Len(t, rows, 1)
	require.EqualValues(t, 1, rows[0].ID)
	require.EqualValues(t, 2, logger.queries.Load())
}
