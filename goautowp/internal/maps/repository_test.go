package maps_test

import (
	"database/sql"
	"testing"

	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/maps"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/testutil"
	"github.com/doug-martin/goqu/v9"
	_ "github.com/doug-martin/goqu/v9/dialect/postgres"
	_ "github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func TestItemPointsWithContentPreviews(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	pool, err := sql.Open("postgres", config.LoadConfig("../..").PostgresDSN)
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })

	_, err = pool.ExecContext(ctx, `
		CREATE TEMP TABLE item (id bigint, item_type_id int, begin_year int, end_year int, today boolean);
		CREATE TEMP TABLE item_point (item_id bigint, point geography);
		CREATE TEMP TABLE item_language_cache (item_id bigint, language text, name text);
		CREATE TEMP TABLE picture (id bigint, image_id bigint, status text);
		CREATE TEMP TABLE picture_item (item_id bigint, picture_id bigint);
		INSERT INTO item (id, item_type_id) VALUES (1, 1), (2, 1);
		INSERT INTO item_point VALUES (1, 'SRID=4326;POINT(0 1)'), (2, 'SRID=4326;POINT(1 0)');
		INSERT INTO item_language_cache VALUES (1, 'ru', 'Завод'), (1, 'en', 'Factory');
		INSERT INTO picture VALUES (4, 104, 'accepted'), (3, 103, 'accepted'), (2, NULL, 'accepted'), (1, 101, 'new');
		INSERT INTO picture_item VALUES (1, 4), (1, 3), (1, 2), (1, 1), (2, 1);
	`)
	require.NoError(t, err)

	rows, err := maps.NewRepository(goqu.New("postgres", pool)).ItemPointsWithContent(ctx, -2, -2, 2, 2, "ru")
	require.NoError(t, err)
	require.Len(t, rows, 2)

	for _, row := range rows {
		if row.ID == 1 {
			require.Equal(t, "Завод", row.Name)
			require.Equal(t, sql.NullInt64{Int64: 103, Valid: true}, row.ImageID)
		} else {
			require.EqualValues(t, 2, row.ID)
			require.False(t, row.ImageID.Valid)
		}
	}
}

func TestPicturesRecheckApproval(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	db, pool, _ := testutil.NewPostgres(t, "../..")
	_, err := pool.ExecContext(ctx, `
		CREATE TEMP TABLE picture (id bigint, identity text, image_id bigint, status text, point geography);
		INSERT INTO picture VALUES
			(1, 'kept', 101, 'accepted', 'SRID=4326;POINT(1 1)'),
			(2, 'withdrawn', 102, 'accepted', 'SRID=4326;POINT(2 2)');
	`)
	require.NoError(t, err)

	repository := maps.NewRepository(db)
	ids, err := repository.IndividualPictureIDs(ctx, 0, 0, 3, 3)
	require.NoError(t, err)
	require.ElementsMatch(t, []int{1, 2}, ids)

	_, err = db.Update(schema.PictureTable).
		Set(goqu.Record{schema.PictureTableStatusColName: schema.PictureStatusInbox}).
		Where(schema.PictureTableIDCol.Eq(2)).Executor().ExecContext(ctx)
	require.NoError(t, err)

	rows, err := repository.Pictures(ctx, ids)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, "kept", rows[0].Identity)
}
