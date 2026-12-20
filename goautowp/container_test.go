package goautowp

import (
	"context"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestContainerClosePools(t *testing.T) {
	t.Parallel()

	container := NewContainer(cnt.Config())

	t.Cleanup(func() { require.NoError(t, container.Close()) })

	_, err := container.GoquDB(t.Context())
	require.NoError(t, err)

	pool := container.autowpDB
	require.NotNil(t, pool)

	client, err := container.Redis()
	require.NoError(t, err)
	require.NoError(t, client.Ping(t.Context()).Err())

	require.NoError(t, container.Close())
	require.Error(t, pool.PingContext(t.Context()))
	require.ErrorIs(t, client.Ping(t.Context()).Err(), redis.ErrClosed)
	require.Nil(t, container.goquDB)
	require.Nil(t, container.redis)
}

func TestContainerCancelPostgres(t *testing.T) {
	t.Parallel()

	cfg := cnt.Config()
	cfg.PostgresDSN = "host=127.0.0.1 port=1 sslmode=disable"
	container := NewContainer(cfg)

	t.Cleanup(func() { require.NoError(t, container.Close()) })

	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()

	_, err := container.GoquDB(ctx)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Nil(t, container.autowpDB)
	require.Nil(t, container.goquDB)
}
