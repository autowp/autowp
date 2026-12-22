package textstorage

import (
	"context"
	"database/sql"
	"testing"

	"github.com/autowp/goautowp/internal/config"
	"github.com/doug-martin/goqu/v9"
	_ "github.com/doug-martin/goqu/v9/dialect/postgres"
	"github.com/stretchr/testify/require"
)

func TestRevisions(t *testing.T) {
	t.Parallel()

	pool, err := sql.Open("postgres", config.LoadConfig("../..").PostgresDSN)
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	_, err = pool.ExecContext(t.Context(), `
		CREATE TEMP TABLE textstorage_text (id bigint, revision bigint);
		CREATE TEMP TABLE textstorage_revision (text_id bigint, revision bigint, text text, user_id bigint);
		INSERT INTO textstorage_text VALUES (1, 2);
		INSERT INTO textstorage_revision VALUES (1, 1, 'First', 7), (1, 2, 'Second', 8);
	`)
	require.NoError(t, err)

	repository := New(goqu.New("postgres", pool))
	rows, err := repository.History(t.Context(), 1, 0, true)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	require.EqualValues(t, 2, rows[0].Latest)
	require.Equal(t, "First", rows[1].Text)
	require.EqualValues(t, 7, rows[1].UserID)
	rows, err = repository.History(t.Context(), 1, 1, false)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, "Second", rows[0].Text)
	_, err = repository.History(t.Context(), 99, 0, true)
	require.ErrorIs(t, err, ErrRevisionNotFound)
	_, err = repository.History(t.Context(), 1, 3, true)
	require.ErrorIs(t, err, ErrRevisionNotFound)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err = repository.History(ctx, 1, 1, true)
	require.ErrorIs(t, err, context.Canceled)
}

func TestRevisionFailureRollsBackText(t *testing.T) {
	t.Parallel()

	pool, err := sql.Open("postgres", config.LoadConfig("../..").PostgresDSN)
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	ctx := t.Context()
	_, err = pool.ExecContext(ctx, `CREATE TEMP TABLE textstorage_text (LIKE public.textstorage_text INCLUDING ALL);
 CREATE TEMP TABLE textstorage_revision (LIKE public.textstorage_revision INCLUDING ALL,
 CONSTRAINT fail_revision CHECK (user_id<>2));`)
	require.NoError(t, err)

	repo := New(goqu.New("postgres", pool))
	id, err := repo.CreateText(ctx, "original", 1)
	require.NoError(t, err)
	require.ErrorContains(t, repo.SetText(ctx, id, "lost", 2), "fail_revision")
	_, err = repo.CreateText(ctx, "orphan", 2)
	require.ErrorContains(t, err, "fail_revision")
	value, err := repo.Text(ctx, id)
	require.NoError(t, err)
	require.Equal(t, "original", value)

	var count int
	require.NoError(t, pool.QueryRowContext(ctx, "SELECT count(*) FROM textstorage_text").Scan(&count))
	require.Equal(t, 1, count)
	require.NoError(t, repo.SetText(ctx, id, "next", 3))
	rows, err := repo.History(ctx, int64(id), 2, true)
	require.NoError(t, err)
	require.Equal(t, "next", rows[0].Text)
	require.EqualValues(t, 3, rows[0].UserID)
}
