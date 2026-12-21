package picturefetcher_test

import (
	"testing"

	"github.com/autowp/goautowp/internal/picturefetcher"
	"github.com/autowp/goautowp/internal/pictures"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/testutil"
	"github.com/stretchr/testify/require"
)

func TestEnginePerspectiveSelection(t *testing.T) {
	t.Parallel()
	db, pool, logger := testutil.NewPostgres(t, "../..")
	_, err := pool.ExecContext(t.Context(), `
		CREATE TEMP TABLE picture (LIKE public.picture INCLUDING DEFAULTS);
		ALTER TABLE pg_temp.picture ADD PRIMARY KEY(id);
		CREATE TEMP TABLE picture_item (picture_id bigint, item_id bigint, perspective_id integer, type integer);
		CREATE TEMP TABLE item_parent_cache(item_id bigint, parent_id bigint, tuning boolean, sport boolean);
		CREATE TEMP TABLE item(id bigint primary key, engine_item_id bigint, is_concept boolean);
		CREATE TEMP TABLE perspective_group_perspective(group_id integer, perspective_id integer, position integer);
		CREATE TEMP TABLE perspective_group(id integer, page_id integer, position integer);
		INSERT INTO picture(id, identity, status, width, height, created_at, license_id, content_count)
		SELECT i, 'test'||i, 'accepted',
		    CASE WHEN i = 3 THEN 300 WHEN i = 1 THEN 200 ELSE 100 END, 100, now(), 0, 1
		FROM generate_series(1, 5) i;
		INSERT INTO item VALUES (10, NULL, false), (20, 10, false);
		INSERT INTO item_parent_cache VALUES (10, 10, false, false), (20, 20, false, false);
		INSERT INTO perspective_group VALUES (30, 4, 1), (10, 4, 2), (20, 4, 3), (40, 4, 4);
		INSERT INTO perspective_group_perspective VALUES (30, 1, 1), (10, 1, 1), (10, 2, 2);
		INSERT INTO picture_item VALUES (1, 10, 1, 1), (2, 10, 2, 1), (3, 10, NULL, 1);
	`)
	require.NoError(t, err)
	_, err = pool.ExecContext(
		t.Context(),
		`INSERT INTO picture_item VALUES (1, 20, $1, 1), (3, 20, $1, 1), (4, 20, $1, 1), (5, 20, $1, 1)`,
		schema.PerspectiveIDUnderTheHood,
	)
	require.NoError(t, err)

	for _, exact := range []bool{false, true} {
		fetcher := picturefetcher.New(pictures.NewRepository(pictures.RepositoryDependencies{DB: db}))

		logger.Queries.Store(0)

		result, err := fetcher.Fetch(
			t.Context(),
			schema.ItemRow{ID: 10, ItemTypeID: schema.ItemTableItemTypeIDEngine},
			picturefetcher.Options{
				PerspectivePageID:   4,
				OnlyExactlyPictures: exact,
				ListOptions: &query.PictureListOptions{
					Status:      schema.PictureStatusAccepted,
					PictureItem: &query.PictureItemListOptions{TypeID: schema.PictureItemTypeContent},
				},
			},
		)
		require.NoError(t, err)
		// Count, page groups, all ranked candidates, fallback and additional hood photos.
		require.EqualValues(t, 5, logger.Queries.Load())
		require.Len(t, result.Pictures, 4)

		for index, id := range []int64{1, 2, 3, 5} {
			picture := result.Pictures[index]
			require.NotNil(t, picture)
			require.Equal(t, id, picture.Row.ID)
			require.Equal(t, index == 3, picture.IsVehicleHood)
		}
	}
}
