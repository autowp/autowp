package pictures_test

import (
	"database/sql"
	"testing"

	"github.com/autowp/goautowp/internal/pictures"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/testutil"
	"github.com/stretchr/testify/require"
)

func TestPictureOrderTies(t *testing.T) {
	t.Parallel()
	db, pool, _ := testutil.NewPostgres(t, "../..")
	_, err := pool.ExecContext(t.Context(), `
		CREATE TEMP TABLE picture (LIKE public.picture INCLUDING DEFAULTS);
		INSERT INTO picture(id, identity, status, width, height, filesize, created_at, license_id, content_count)
		SELECT i, 'test'||i, 'accepted', 100, 100, 1000, now(), 0, 1
		FROM unnest(ARRAY[2, 1, 3]) AS i;
	`)
	require.NoError(t, err)

	repo := pictures.NewRepository(pictures.RepositoryDependencies{DB: db})
	for _, tc := range []struct {
		order pictures.OrderBy
		want  []int64
	}{
		{pictures.OrderByFilesizeAsc, []int64{1, 2, 3}},
		{pictures.OrderByFilesizeDesc, []int64{3, 2, 1}},
		{pictures.OrderByStatus, []int64{1, 2, 3}},
		{pictures.OrderByResolutionAsc, []int64{1, 2, 3}},
	} {
		rows, _, err := repo.Pictures(t.Context(), &query.PictureListOptions{}, nil, tc.order, false)
		require.NoError(t, err)

		got := make([]int64, 0, len(rows))
		for _, row := range rows {
			got = append(got, row.ID)
		}

		require.Equal(t, tc.want, got, "order %v", tc.order)

		options := &query.PictureListOptions{Limit: 2}
		for index, id := range tc.want {
			page, err := repo.PicturePage(t.Context(), options, id, tc.order)
			require.NoError(t, err)
			require.EqualValues(t, index/2+1, page)
		}

		options.Identity = "test1"
		_, err = repo.PicturePage(t.Context(), options, 2, tc.order)
		require.ErrorIs(t, err, sql.ErrNoRows)
	}
}
