package users_test

import (
	"testing"

	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/users"
	"github.com/stretchr/testify/require"
)

func TestLimitedUserLists(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db, pool, counter := newUsersTestDB(t)
	repo := users.NewRepository(db, "", nil, nil, config.KeycloakConfig{}, 0, nil)
	_, err := pool.ExecContext(ctx, `CREATE TEMP TABLE users (LIKE public.users INCLUDING ALL);
 INSERT INTO users (id,name,reg_date,specs_volume,pictures_total) OVERRIDING SYSTEM VALUE VALUES
 (3,'B',NOW(),10,20),(2,'A',NOW(),20,10),(1,'A',NOW(),20,10)`)
	require.NoError(t, err)

	for _, tc := range []struct {
		order         users.OrderBy
		first, second int64
	}{
		{users.OrderByName, 1, 2}, {users.OrderBySpecsVolumeDesc, 1, 2}, {users.OrderByPicturesTotalDesc, 3, 1},
	} {
		before := counter.queries.Load()
		rows, pages, err := repo.Users(ctx, &query.UserListOptions{MaxRows: 2}, users.UserFields{}, tc.order)
		require.NoError(t, err)
		require.Nil(t, pages)
		require.Len(t, rows, 2)
		require.Equal(t, tc.first, rows[0].ID)
		require.Equal(t, tc.second, rows[1].ID)
		require.Equal(t, int64(1), counter.queries.Load()-before)
	}
}
