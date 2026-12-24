package items_test

import (
	"database/sql"
	"testing"

	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/testutil"
	"github.com/stretchr/testify/require"
)

func TestSnapshotEngines(t *testing.T) {
	t.Parallel()
	db, sqlDB, logger := testutil.NewPostgres(t, "../..")
	_, err := sqlDB.ExecContext(t.Context(), `
 CREATE TEMP TABLE item_language_cache (item_id bigint,language text,name text);
 INSERT INTO item_language_cache VALUES (1,'en','Old'),(2,'en','New'),(2,'ru','Новый');`)
	require.NoError(t, err)

	repo := items.NewRepository(db, 0, nil, nil, nil)
	event := items.Notification{
		Previous: &items.Item{EngineItemID: sql.NullInt64{Int64: 1, Valid: true}},
		Item:     &items.Item{EngineItemID: sql.NullInt64{Int64: 2, Valid: true}},
	}

	logger.Queries.Store(0)
	require.NoError(t, repo.SnapshotEngines(t.Context(), &event))
	require.EqualValues(t, 1, logger.Queries.Load())
	_, err = sqlDB.ExecContext(t.Context(), "DELETE FROM item_language_cache")
	require.NoError(t, err)
	require.Equal(t, "Old", event.EngineName(1, "en"))
	require.Equal(t, "New", event.EngineName(2, "en"))
	require.Equal(t, "Новый", event.EngineName(2, "ru"))
}
