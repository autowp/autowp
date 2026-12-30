package pictures_test

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	"github.com/autowp/goautowp/internal/pictures"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/testutil"
	"github.com/doug-martin/goqu/v9"
	"github.com/stretchr/testify/require"
)

func TestReplacementRollbackAndRetry(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db, pool, _ := testutil.NewPostgres(t, "../..")
	_, err := pool.ExecContext(ctx, `
 CREATE TEMP TABLE picture (id integer primary key,owner_id integer,identity text,status text,
 was_replaced boolean NOT NULL DEFAULT false, replace_picture_id integer,
 author_suppression_id integer,accept_datetime timestamptz,
 removing_date timestamptz,change_status_user_id integer);
 CREATE TEMP TABLE picture_item(picture_id integer,type integer,item_id integer);
 INSERT INTO picture_item VALUES (12,2,NULL),(12,1,901);
 CREATE TEMP TABLE item (id integer,item_type_id integer);
 CREATE TEMP TABLE item_parent_cache(item_id integer,parent_id integer);
 CREATE TEMP TABLE telegram_brand (LIKE public.telegram_brand INCLUDING ALL);
 CREATE TEMP TABLE telegram_chat (LIKE public.telegram_chat INCLUDING ALL);
 CREATE TEMP TABLE telegram_picture_group_recipient (LIKE public.telegram_picture_group_recipient INCLUDING ALL);
 CREATE TEMP TABLE telegram_picture_delivery
 (LIKE public.telegram_picture_delivery INCLUDING ALL,CONSTRAINT stop_enqueue CHECK(false));
 INSERT INTO item VALUES(902,5);
 INSERT INTO item_parent_cache VALUES(901,902);
 INSERT INTO telegram_brand(chat_id,item_id,new) VALUES(5000000,902,true),(-1,902,true),(-2,902,true);
 CREATE TEMP TABLE picture_author_suggestion(picture_id integer);
 INSERT INTO picture_author_suggestion VALUES(12);
 CREATE TEMP TABLE author_cleanup_outbox (LIKE public.author_cleanup_outbox INCLUDING ALL);
 CREATE TEMP TABLE users(id integer primary key,pictures_total integer,deleted boolean,language text);
 CREATE TEMP TABLE comment_message(id integer primary key,parent_id integer,
 type_id integer,item_id integer,datetime timestamptz DEFAULT now());
 CREATE TEMP TABLE comment_topic (LIKE public.comment_topic INCLUDING ALL);
 CREATE TEMP TABLE comment_topic_subscribe (LIKE public.comment_topic_subscribe INCLUDING ALL);
 CREATE TEMP TABLE comment_topic_view (LIKE public.comment_topic_view INCLUDING ALL);
 INSERT INTO comment_topic_view(type_id,item_id,user_id,timestamp) VALUES(1,11,7,now()),(1,12,7,now()-interval '1 day');
 INSERT INTO comment_topic_subscribe(type_id,item_id,user_id) VALUES(1,11,7),(1,12,8);
 CREATE TEMP TABLE picture_moder_vote (LIKE public.picture_moder_vote INCLUDING ALL);
 CREATE TEMP TABLE log_event (LIKE public.log_event INCLUDING ALL);
 CREATE TEMP TABLE log_event_picture (LIKE public.log_event_picture INCLUDING ALL,CONSTRAINT stop_audit CHECK(false));
 INSERT INTO users VALUES (7,1),(8,0);
 INSERT INTO picture(id,owner_id,identity,status,replace_picture_id,author_suppression_id)
 VALUES(11,7,'old','accepted',NULL,42),(12,8,'new','inbox',11,NULL);
 INSERT INTO comment_message(id,parent_id,type_id,item_id)
 VALUES (1,NULL,1,11),(2,1,1,11),(3,NULL,1,12),(4,NULL,2,11);
 INSERT INTO comment_topic(type_id,item_id,messages,last_update) VALUES (1,11,2,now()),(1,12,1,now());`)
	require.NoError(t, err)

	callbacks, invalidations := 0, 0
	repo := pictures.NewRepository(pictures.RepositoryDependencies{
		DB:                         db,
		InvalidateAcceptedPreviews: func(context.Context) { invalidations++ },
		AfterPictureAccepted: func(context.Context) error {
			callbacks++

			return context.DeadlineExceeded
		},
		AwardAcceptance: func(context.Context, *goqu.TxDatabase, sql.NullInt64, int64) (func(), error) {
			return func() { callbacks++ }, nil
		},
		AwardRemoval: func(context.Context, *goqu.TxDatabase, int64) (func(), error) { return func() { callbacks++ }, nil },
	})
	err = repo.WithEdit(ctx, 12, func(edit *pictures.Edit) error {
		return edit.ClearReplacePicture(ctx, 12, 9)
	})
	require.ErrorContains(t, err, "stop_audit")
	checkReplacement(t, db, false)

	err = repo.WithEdit(ctx, 11, func(edit *pictures.Edit) error {
		if _, err := edit.CreateModerVote(ctx, 11, 9, 0, "remove"); err != nil {
			return fmt.Errorf("save vote: %w", err)
		}

		return edit.ReturnToInbox(ctx, &schema.PictureRow{
			ID: 11, Status: schema.PictureStatusAccepted, OwnerID: sql.NullInt64{Int64: 7, Valid: true},
		}, 9)
	})
	require.ErrorContains(t, err, "stop_audit")
	checkReplacement(t, db, false)
	votes, err := db.From(schema.PictureModerVoteTable).CountContext(ctx)
	require.NoError(t, err)
	require.Zero(t, votes)

	_, _, err = repo.Accept(ctx, 12, 9, schema.PictureStatusInbox)
	require.ErrorContains(t, err, "stop_audit")
	require.Zero(t, callbacks)
	checkReplacement(t, db, false)

	_, err = pool.ExecContext(ctx, "UPDATE pg_temp.picture SET author_suppression_id=43 WHERE id=12")
	require.NoError(t, err)
	_, err = repo.AcceptReplacement(ctx, 12, 9)
	require.ErrorIs(t, err, pictures.ErrConflictingSuppression)
	_, err = pool.ExecContext(ctx, "UPDATE pg_temp.picture SET author_suppression_id=NULL WHERE id=12")
	require.NoError(t, err)
	_, err = repo.AcceptReplacement(ctx, 12, 9)
	require.ErrorContains(t, err, "stop_audit")
	require.Zero(t, callbacks)
	checkReplacement(t, db, false)

	_, err = pool.ExecContext(ctx, "ALTER TABLE pg_temp.log_event_picture DROP CONSTRAINT stop_audit")
	require.NoError(t, err)
	_, err = repo.AcceptReplacement(ctx, 12, 9)
	require.ErrorContains(t, err, "stop_enqueue")
	require.Zero(t, invalidations)
	checkReplacement(t, db, false)

	_, err = pool.ExecContext(ctx, "ALTER TABLE pg_temp.telegram_picture_delivery DROP CONSTRAINT stop_enqueue")
	require.NoError(t, err)
	_, err = pool.ExecContext(ctx, `
 INSERT INTO pg_temp.picture(id,identity,status,replace_picture_id) VALUES(13,'second','inbox',11)`)
	require.NoError(t, err)
	_, err = repo.AcceptReplacement(ctx, 12, 9)
	require.NoError(t, err)
	checkReplacement(t, db, true)

	var readers int
	require.NoError(
		t,
		pool.QueryRowContext(ctx, `SELECT count(*) FROM comment_topic_subscribe WHERE item_id=12`).Scan(&readers),
	)
	require.Equal(t, 2, readers)
	require.NoError(
		t,
		pool.QueryRowContext(ctx, `SELECT count(*) FROM comment_topic_view WHERE item_id=12
 AND timestamp>now()-interval '1 hour'`).
			Scan(&readers),
	)
	require.Equal(t, 1, readers)

	var jobs int
	require.NoError(t, pool.QueryRowContext(ctx, `SELECT count(*) FROM telegram_picture_delivery
 WHERE picture_id=12 AND event_status='accepted' AND chat_id=5000000`).Scan(&jobs))
	require.Equal(t, 1, jobs)

	var matchedGroups int
	require.NoError(t, pool.QueryRowContext(ctx, `SELECT count(*) FROM telegram_picture_group_recipient g
 JOIN telegram_picture_delivery d USING(event_id,chat_id)
 WHERE g.event_id=(SELECT event_id FROM telegram_picture_delivery WHERE chat_id=5000000)`).Scan(&matchedGroups))
	require.Equal(t, 2, matchedGroups)

	_, err = repo.AcceptReplacement(ctx, 12, 9)
	require.ErrorIs(t, err, pictures.ErrReplacementResolved)
	_, err = repo.AcceptReplacement(ctx, 13, 9)
	require.ErrorIs(t, err, pictures.ErrReplacementResolved)
	require.Equal(t, 3, callbacks)
	require.Equal(t, 1, invalidations)
}

func checkReplacement(t *testing.T, db *goqu.Database, committed bool) {
	t.Helper()
	ctx := t.Context()

	var rows []schema.PictureRow

	err := db.From(schema.PictureTable).Select(schema.PictureTableStatusCol, schema.PictureTableAuthorSuppressionIDCol,
		schema.PictureTableReplacePictureIDCol, schema.PictureTableAcceptDatetimeCol).
		Where(schema.PictureTableIDCol.In(11, 12)).Order(schema.PictureTableIDCol.Asc()).ScanStructsContext(ctx, &rows)
	require.NoError(t, err)
	require.Len(t, rows, 2)

	var owners []int

	err = db.Select(schema.UserTablePicturesTotalCol).
		From(schema.UserTable).
		Order(schema.UserTableIDCol.Asc()).
		ScanValsContext(ctx, &owners)
	require.NoError(t, err)

	var items []int64

	err = db.Select(schema.CommentMessageTableItemIDCol).From(schema.CommentMessageTable).
		Order(schema.CommentMessageTableIDCol.Asc()).ScanValsContext(ctx, &items)
	require.NoError(t, err)

	var counts []int

	err = db.Select(schema.CommentTopicTableMessagesCol).From(schema.CommentTopicTable).
		Order(schema.CommentTopicTableItemIDCol.Asc()).ScanValsContext(ctx, &counts)
	require.NoError(t, err)
	require.Equal(t, committed, rows[1].AcceptDatetime.Valid)
	require.NotEqual(t, committed, rows[1].ReplacePictureID.Valid)

	credits, err := db.From(schema.PictureItemTable).
		Where(schema.PictureItemTableTypeCol.Eq(schema.PictureItemTypeAuthor)).
		CountContext(ctx)
	require.NoError(t, err)
	suggestions, err := db.From(schema.PictureAuthorSuggestionTable).CountContext(ctx)
	require.NoError(t, err)
	tasks, err := db.From(schema.AuthorCleanupTable).
		Where(
			schema.AuthorCleanupTablePictureIDCol.Eq(12),
			schema.AuthorCleanupTableKindCol.Eq("exif"),
			schema.AuthorCleanupTableObjectionIDCol.Eq(42),
		).
		CountContext(ctx)
	require.NoError(t, err)
	require.Equal(t, committed, credits == 0)
	require.Equal(t, committed, suggestions == 0)
	require.Equal(t, committed, tasks == 1)

	if committed {
		require.Equal(t, schema.PictureStatusRemoving, rows[0].Status)
		require.Equal(t, schema.PictureStatusAccepted, rows[1].Status)
		require.EqualValues(t, 42, rows[1].AuthorSuppressionID.Int32)
		require.Equal(t, []int{0, 1}, owners)
		require.Equal(t, []int64{12, 12, 12, 11}, items)
		require.Equal(t, []int{3}, counts)

		return
	}

	require.Equal(t, schema.PictureStatusAccepted, rows[0].Status)
	require.Equal(t, schema.PictureStatusInbox, rows[1].Status)
	require.False(t, rows[1].AuthorSuppressionID.Valid)
	require.Equal(t, []int{1, 0}, owners)
	require.Equal(t, []int64{11, 11, 12, 11}, items)
	require.Equal(t, []int{2, 1}, counts)
}
