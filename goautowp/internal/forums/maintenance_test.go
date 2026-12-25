package forums

import (
	"testing"
	"time"

	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	"github.com/stretchr/testify/require"
)

func maintenanceForum(t *testing.T) (*Repository, *goqu.Database) {
	t.Helper()

	repo, db, pool := newForumsParallelTestServer(t)
	_, err := pool.ExecContext(t.Context(), `
		ALTER TABLE forums_topics ADD COLUMN deleted_at timestamptz;
		ALTER TABLE forums_themes ADD COLUMN disable_topics boolean DEFAULT false,
 ADD COLUMN topics integer, ADD COLUMN messages integer;
		ALTER TABLE comment_message ADD COLUMN moderator_attention integer DEFAULT 0;
		CREATE TEMP TABLE forums_theme_parent (forum_theme_id integer, parent_id integer);`)
	require.NoError(t, err)
	_, err = db.Insert(schema.ForumsThemeParentTable).
		Cols(schema.ForumsThemeParentTableForumThemeIDCol.GetCol(), schema.ForumsThemeParentTableParentIDCol.GetCol()).
		Vals(goqu.Vals{1, 1}, goqu.Vals{1, 2}, goqu.Vals{2, 2}).Executor().ExecContext(t.Context())
	require.NoError(t, err)
	_, err = db.Update(schema.ForumsTopicsTable).Set(goqu.Record{
		schema.ForumsTopicsTableDeletedAtColName: time.Now().AddDate(0, 0, -31),
	}).Where(schema.ForumsTopicsTableIDCol.Eq(14)).Executor().ExecContext(t.Context())
	require.NoError(t, err)

	return repo, db
}

func checkThemeCounts(t *testing.T, db *goqu.Database, child, parent int32) {
	t.Helper()

	var themes []schema.ForumsThemeRow

	err := db.Select(schema.ForumsThemesTableTopicsCol, schema.ForumsThemesTableMessagesCol).
		From(schema.ForumsThemesTable).
		Order(schema.ForumsThemesTableIDCol.Asc()).ScanStructsContext(t.Context(), &themes)
	require.NoError(t, err)
	require.Len(t, themes, 2)

	for i, expected := range []int32{child, parent} {
		require.Equal(t, expected, themes[i].TopicsCount)
		require.Equal(t, expected*3, themes[i].MessagesCount)
	}
}

func TestRestoreBeforePurge(t *testing.T) {
	t.Parallel()
	repo, db := maintenanceForum(t)
	ctx := t.Context()
	require.NoError(t, repo.Open(ctx, 14))
	require.NoError(t, repo.Open(ctx, 14))
	checkThemeCounts(t, db, 13, 14)

	// A maintenance run that read ID 14 before Open must skip it.
	removed, err := repo.purgeTopic(ctx, 14)
	require.NoError(t, err)
	require.False(t, removed)
	require.NoError(t, repo.Delete(ctx, 14))
	checkThemeCounts(t, db, 12, 13)

	removed, err = repo.purgeTopic(ctx, 14)
	require.NoError(t, err)
	require.False(t, removed)
	require.NoError(t, repo.Open(ctx, 14))
	checkThemeCounts(t, db, 13, 14)
}

func TestPurgeRollback(t *testing.T) {
	t.Parallel()
	repo, db := maintenanceForum(t)
	ctx := t.Context()
	_, err := db.ExecContext(ctx, `
		ALTER TABLE comment_topic_subscribe ADD PRIMARY KEY (type_id, item_id, user_id);
		INSERT INTO forums_topics SELECT 15, name, status, created_at, author_id, theme_id, deleted_at
         FROM forums_topics WHERE id = 14;
		CREATE TEMP TABLE protected_subscription (
			type_id integer, item_id bigint, user_id bigint,
			FOREIGN KEY(type_id, item_id, user_id) REFERENCES comment_topic_subscribe
		);`)
	require.NoError(t, err)
	_, err = db.Insert(goqu.T("protected_subscription")).
		Rows(goqu.Record{
			schema.CommentTopicSubscribeTableTypeIDColName: schema.CommentMessageTypeIDForums,
			schema.CommentTopicSubscribeTableItemIDColName: 14,
			schema.CommentTopicSubscribeTableUserIDColName: 7,
		}).
		Executor().
		ExecContext(ctx)
	require.NoError(t, err)
	affected, err := repo.PurgeDeletedTopics(ctx)
	require.ErrorContains(t, err, "purge topic 14")
	require.EqualValues(t, 1, affected)

	count, err := db.From(schema.CommentMessageTable).
		Where(schema.CommentMessageTableItemIDCol.Eq(14)).
		CountContext(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 3, count)

	_, err = db.ExecContext(ctx, "DROP TABLE pg_temp.protected_subscription")
	require.NoError(t, err)
	affected, err = repo.PurgeDeletedTopics(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, affected)
	affected, err = repo.PurgeDeletedTopics(ctx)
	require.NoError(t, err)
	require.Zero(t, affected)

	count, err = db.From(schema.CommentMessageTable).Where(schema.CommentMessageTableItemIDCol.Eq(14)).CountContext(ctx)
	require.NoError(t, err)
	require.Zero(t, count)
}

func TestDeleteModeratedTopicRollsBack(t *testing.T) {
	t.Parallel()

	repo, db := maintenanceForum(t)
	ctx := t.Context()
	require.NoError(t, repo.Open(ctx, 14))
	_, err := db.Update(schema.CommentMessageTable).Set(goqu.Record{
		schema.CommentMessageTableModeratorAttentionColName: schema.CommentMessageModeratorAttentionRequired,
	}).Where(schema.CommentMessageTableItemIDCol.Eq(14)).Executor().ExecContext(ctx)
	require.NoError(t, err)
	require.ErrorIs(t, repo.Delete(ctx, 14), ErrCantDeleteTopicWithModeratorAttention)

	var status schema.ForumsTopicStatus

	found, err := db.Select(schema.ForumsTopicsTableStatusCol).From(schema.ForumsTopicsTable).
		Where(schema.ForumsTopicsTableIDCol.Eq(14)).ScanValContext(ctx, &status)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, schema.ForumsTopicStatusNormal, status)
	checkThemeCounts(t, db, 13, 14)
}

func TestMoveAndChangeTopicStatus(t *testing.T) {
	t.Parallel()
	repo, db := maintenanceForum(t)
	ctx := t.Context()
	theme := int64(2)
	state := string(schema.ForumsTopicStatusClosed)
	change := TopicUpdate{ThemeID: &theme, Status: &state}
	require.NoError(t, repo.UpdateTopic(ctx, 14, change))
	checkThemeCounts(t, db, 12, 14)
	_, err := db.Update(schema.CommentMessageTable).Set(goqu.Record{
		schema.CommentMessageTableModeratorAttentionColName: schema.CommentMessageModeratorAttentionRequired,
	}).Where(schema.CommentMessageTableItemIDCol.Eq(14)).Executor().ExecContext(ctx)
	require.NoError(t, err)

	theme = 1
	state = string(schema.ForumsTopicStatusDeleted)

	require.ErrorIs(t, repo.UpdateTopic(ctx, 14, change), ErrCantDeleteTopicWithModeratorAttention)
	count, err := db.From(schema.ForumsTopicsTable).Where(schema.ForumsTopicsTableIDCol.Eq(14),
		schema.ForumsTopicsTableThemeIDCol.Eq(2),
		schema.ForumsTopicsTableStatusCol.Eq(schema.ForumsTopicStatusClosed)).
		CountContext(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
	checkThemeCounts(t, db, 12, 14)
}

func TestForumMoveDestination(t *testing.T) {
	t.Parallel()
	repo, db := maintenanceForum(t)
	ctx := t.Context()
	_, err := db.Update(schema.ForumsThemesTable).
		Set(goqu.Record{schema.ForumsThemesTableDisableTopicsColName: true}).
		Where(schema.ForumsThemesTableIDCol.Eq(2)).
		Executor().
		ExecContext(ctx)
	require.NoError(t, err)

	destination := int64(2)
	require.ErrorIs(t, repo.UpdateTopic(ctx, 1, TopicUpdate{ThemeID: &destination}), ErrTopicsInThemeDisabled)
	row, err := repo.Topic(ctx, 1, 0, true)
	require.NoError(t, err)
	require.EqualValues(t, 1, row.ThemeID)
}

func TestRepeatedDeletionKeepsPurgeDate(t *testing.T) {
	t.Parallel()
	repo, _ := maintenanceForum(t)
	ctx := t.Context()
	require.NoError(t, repo.Delete(ctx, 14))
	removed, err := repo.purgeTopic(ctx, 14)
	require.NoError(t, err)
	require.True(t, removed)
}

func TestStaleModeration(t *testing.T) {
	t.Parallel()
	repo, _ := maintenanceForum(t)
	ctx := t.Context()
	closed := "closed"
	change := TopicUpdate{ExpectedThemeID: 1, ExpectedStatus: "normal", Status: &closed}
	require.ErrorIs(t, repo.UpdateTopic(ctx, 14, change), ErrTopicChanged)

	destination := int64(2)
	require.NoError(
		t,
		repo.UpdateTopic(ctx, 1, TopicUpdate{ThemeID: &destination, ExpectedThemeID: 1, ExpectedStatus: "normal"}),
	)
	require.ErrorIs(t, repo.UpdateTopic(ctx, 1, change), ErrTopicChanged)
}
