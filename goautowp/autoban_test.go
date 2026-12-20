package goautowp

import (
	"context"
	"strconv"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestAutobanReplicas(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	client, err := cnt.Redis()
	require.NoError(t, err)

	key := "test:autoban:" + uuid.NewString()
	defer client.Del(ctx, key)

	keys := []string{key}
	minute, err := acquireAutoban.Run(ctx, client, keys, "other", 120).Int64()
	require.NoError(t, err)
	require.Positive(t, minute)

	calls := 0
	run := func(context.Context) error {
		calls++

		return nil
	}
	require.NoError(t, runAutoban(ctx, client, key, run))
	require.Zero(t, calls)
	require.ErrorIs(t, changeAutobanLease(ctx, client, keys, "stale", "0"), errAutobanLeaseLost)
	require.NoError(t, changeAutobanLease(ctx, client, keys, "other", "0"))

	require.NoError(t, runAutoban(ctx, client, key, run))
	require.Equal(t, 1, calls)

	completed, err := client.Get(ctx, key).Int64()
	require.NoError(t, err)
	require.GreaterOrEqual(t, completed, minute)
	require.Positive(t, client.TTL(ctx, key).Val())

	// A real minute boundary can fall between completion and the next tick.
	for range 2 {
		next, err := acquireAutoban.Run(ctx, client, keys, "later", 120).Int64()
		require.NoError(t, err)

		if next == 0 {
			return
		}

		require.Greater(t, next, completed)
		require.NoError(t, changeAutobanLease(ctx, client, keys, "later", strconv.FormatInt(next, 10)))
	}

	t.Fatal("duplicate autoban tick was accepted")
}
