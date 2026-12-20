package users_test

import (
	"testing"

	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/users"
	"github.com/stretchr/testify/require"
)

func TestResetDailyVotes(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db, pool, _ := newUsersTestDB(t)
	repo := users.NewRepository(db, "", nil, nil, config.KeycloakConfig{}, 0, nil)
	_, err := pool.ExecContext(ctx, `CREATE TEMP TABLE users (LIKE public.users INCLUDING ALL);
 INSERT INTO users (id,name,last_online,reg_date,votes_per_day,votes_left,deleted)
 OVERRIDING SYSTEM VALUE VALUES
 (-101,'decrease',NOW(),NOW(),40,40,false),
 (-102,'increase',NOW(),NOW(),2,1,false),
 (-103,'inactive',NULL,NOW(),7,1,false),
 (-104,'deleted',NOW(),NOW(),3,2,true)`)
	require.NoError(t, err)
	count, err := repo.ResetDailyVotes(ctx)
	require.NoError(t, err)
	require.Equal(t, int64(3), count)

	for id, want := range map[int][2]int{-101: {10, 10}, -102: {10, 10}, -103: {7, 7}, -104: {3, 2}} {
		var got [2]int

		err := pool.QueryRowContext(ctx, "SELECT votes_per_day,votes_left FROM users WHERE id=$1", id).
			Scan(&got[0], &got[1])
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
}
