package itemofdaycache

import (
	"fmt"
	"testing"

	"github.com/autowp/goautowp/internal/config"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestCacheLanguage(t *testing.T) {
	t.Parallel()

	cache := New(nil, nil, []string{"ru", "pt"}, nil, nil)
	for lang, expected := range map[string]string{
		"": "en", "unknown": "en", "RU": "ru", "pt": "pt", "pt_BR": "pt-br", "pt-BR": "pt-br",
	} {
		actual := cache.cacheLanguage(lang)
		require.Equal(t, expected, actual)
		require.Contains(t, cache.contentLanguages, actual)
	}
}

func TestInvalidationDuringFill(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	opts, err := redis.ParseURL(config.LoadConfig("../..").Redis)
	require.NoError(t, err)

	client := redis.NewClient(opts)

	t.Cleanup(func() { require.NoError(t, client.Close()) })

	lang := uuid.NewString()
	cache := New(nil, nil, []string{lang}, client, nil)

	const id int64 = -1

	key := fmt.Sprintf(itemOfDayCacheKey, id, lang)
	defer client.Del(ctx, key, key+fillSuffix)

	old, err := cache.beginFill(ctx, key)
	require.NoError(t, err)
	require.NotEmpty(t, old)

	other, err := cache.beginFill(ctx, key)
	require.NoError(t, err)
	require.Empty(t, other)
	require.NoError(t, cache.FlushItemOfDayCache(ctx, id))
	require.NoError(t, cache.publish(ctx, key, old, []byte("stale")))
	require.ErrorIs(t, client.Get(ctx, key).Err(), redis.Nil)

	fresh, err := cache.beginFill(ctx, key)
	require.NoError(t, err)
	require.NoError(t, cache.publish(ctx, key, old, []byte("stale")))
	require.NoError(t, cache.publish(ctx, key, fresh, []byte("fresh")))
	require.NoError(t, cache.publish(ctx, key, old, []byte("stale")))
	value, err := client.Get(ctx, key).Result()
	require.NoError(t, err)
	require.Equal(t, "fresh", value)
}
