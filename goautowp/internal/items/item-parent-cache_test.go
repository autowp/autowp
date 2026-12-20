package items

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/autowp/goautowp/internal/config"
	"github.com/doug-martin/goqu/v9"
	"github.com/stretchr/testify/require"
)

func TestCollectParentInfoWithSingleConnection(t *testing.T) {
	t.Parallel()

	db, err := sql.Open("postgres", config.LoadConfig("../..").PostgresDSN)
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	_, err = db.ExecContext(ctx, `
CREATE TEMP TABLE item_parent (item_id bigint, parent_id bigint, type smallint);
INSERT INTO item_parent (item_id, parent_id, type) VALUES (4, 3, 1), (3, 2, 0), (2, 1, 0);`)
	require.NoError(t, err)

	repository := NewItemParentCacheRepository(goqu.New("postgres", db))
	parents, err := repository.collectParentInfo(ctx, 4, 1, make(map[int64]bool))
	require.NoError(t, err)
	require.Equal(t, map[int64]parentInfo{
		3: {Diff: 1, Tuning: true},
		2: {Diff: 2, Tuning: true},
		1: {Diff: 3, Tuning: true},
	}, parents)

	parents, err = repository.collectParentInfo(ctx, 1, 1, make(map[int64]bool))
	require.NoError(t, err)
	require.Empty(t, parents)

	_, err = db.ExecContext(ctx, "INSERT INTO item_parent VALUES (5,4,0),(5,6,2),(6,3,3)")
	require.NoError(t, err)
	parents, err = repository.collectParentInfo(ctx, 5, 1, make(map[int64]bool))
	require.NoError(t, err)
	require.Equal(t, parentInfo{Diff: 3, Tuning: true, Sport: true, Design: true}, parents[2])

	_, err = db.ExecContext(ctx, "INSERT INTO item_parent VALUES (1,4,0)")
	require.NoError(t, err)
	_, err = repository.collectParentInfo(ctx, 1, 1, make(map[int64]bool))
	require.ErrorIs(t, err, errItemParentCycle)
}

func TestParentNameLength(t *testing.T) {
	t.Parallel()

	want := strings.Repeat("Я", 254) + "車"
	require.Equal(t, want, truncateParentName(want+"🚗"))
}
