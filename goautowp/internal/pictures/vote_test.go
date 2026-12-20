package pictures_test

import (
	"testing"

	"github.com/autowp/goautowp/internal/pictures"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/testutil"
	"github.com/stretchr/testify/require"
)

func TestPictureVoteRollback(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db, pool, _ := testutil.NewPostgres(t, "../..")
	_, err := pool.ExecContext(ctx, `
 CREATE TEMP TABLE picture (id integer primary key);
 CREATE TEMP TABLE picture_vote (LIKE public.picture_vote INCLUDING ALL);
 CREATE TEMP TABLE picture_vote_summary (LIKE public.picture_vote_summary INCLUDING ALL,
 CONSTRAINT stop_summary CHECK(false));
 INSERT INTO picture VALUES (1);`)
	require.NoError(t, err)

	repo := pictures.NewRepository(pictures.RepositoryDependencies{DB: db})
	_, err = repo.Vote(ctx, 1, 1, 2)
	require.ErrorContains(t, err, "stop_summary")
	count, err := db.From(schema.PictureVoteTable).CountContext(ctx)
	require.NoError(t, err)
	require.Zero(t, count)
}
