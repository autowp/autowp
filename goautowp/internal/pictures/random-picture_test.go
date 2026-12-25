package pictures_test

import (
	"database/sql"
	"testing"

	"github.com/autowp/goautowp/internal/pictures"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/testutil"
	"github.com/stretchr/testify/require"
)

func TestRandomAcceptedPicture(t *testing.T) {
	t.Parallel()
	db, pool, _ := testutil.NewPostgres(t, "../..")
	_, err := pool.ExecContext(t.Context(), `CREATE TEMP TABLE picture (LIKE public.picture INCLUDING DEFAULTS);
 INSERT INTO picture(id,identity,status,width,height,created_at,license_id) VALUES
 (3,'three','inbox',10,10,now(),0), (999,'nine','accepted',10,10,now(),0)`)
	require.NoError(t, err)

	repo := pictures.NewRepository(pictures.RepositoryDependencies{DB: db})
	sample := func() (*schema.PictureRow, error) {
		return repo.Picture(
			t.Context(),
			&query.PictureListOptions{Status: schema.PictureStatusAccepted},
			nil,
			pictures.OrderByRandomAccepted,
		)
	}
	row, err := sample()
	require.NoError(t, err)
	require.EqualValues(t, 999, row.ID)
	_, err = pool.ExecContext(t.Context(), "DELETE FROM pg_temp.picture WHERE id=999")
	require.NoError(t, err)
	_, err = sample()
	require.ErrorIs(t, err, sql.ErrNoRows)
}
