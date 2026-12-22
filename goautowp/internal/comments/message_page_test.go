package comments

import (
	"database/sql"
	"testing"

	"github.com/autowp/goautowp/internal/config"
	"github.com/doug-martin/goqu/v9"
	_ "github.com/doug-martin/goqu/v9/dialect/postgres"
	"github.com/stretchr/testify/require"
)

func TestMessagePageRootOrder(t *testing.T) {
	t.Parallel()

	pool, err := sql.Open("postgres", config.LoadConfig("../..").PostgresDSN)
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	_, err = pool.ExecContext(t.Context(), `
		CREATE TEMP TABLE comment_message(id bigint,type_id int,item_id bigint,parent_id bigint,
 datetime timestamptz default now());
 INSERT INTO comment_message(id,type_id,item_id,parent_id) VALUES
 (1,5,7,null),(2,5,7,null),(3,5,7,2),(4,5,7,3),(5,5,7,6),(6,5,7,5),(7,5,8,2);`)
	require.NoError(t, err)

	repo := NewRepository(goqu.New("postgres", pool), nil, nil, nil, nil)
	item, kind, page, err := repo.MessagePage(t.Context(), 4, 1)
	require.NoError(t, err)
	require.EqualValues(t, 7, item)
	require.EqualValues(t, 5, kind)
	require.EqualValues(t, 2, page)

	for _, id := range []int64{5, 7, 99} {
		_, _, _, err = repo.MessagePage(t.Context(), id, 1)
		require.ErrorIs(t, err, ErrMessageNotFound)
	}

	for _, size := range []int32{0, -1} {
		_, _, _, err = repo.MessagePage(t.Context(), 4, size)
		require.ErrorIs(t, err, ErrInvalidPageSize)
	}
}
