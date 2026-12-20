package inboxbrands

import (
	"testing"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/config"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func TestInboxBrandsGeneration(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	opts, err := redis.ParseURL(config.LoadConfig("../..").Redis)
	require.NoError(t, err)

	client := redis.NewClient(opts)

	t.Cleanup(func() { require.NoError(t, client.Close()) })

	cache := New(nil, client)

	cache.versionKey = uuid.NewString()
	defer client.Del(ctx, cache.versionKey)

	old := map[string]string{}

	locales := map[string]string{"pt-br": "pt_BR", "ru": "RU", "en": "unknown"}
	for lang := range locales {
		key, err := cache.key(ctx, lang)
		require.NoError(t, err)

		old[lang] = key
	}

	require.NoError(t, cache.Flush(ctx))

	for lang, request := range locales {
		key, err := cache.key(ctx, lang)
		require.NoError(t, err)

		require.NotEqual(t, old[lang], key)
		defer client.Del(ctx, key, old[lang])

		data, err := proto.Marshal(&pb.Inbox{Brands: []*pb.InboxBrand{{Name: lang}}})
		require.NoError(t, err)
		require.NoError(t, client.Set(ctx, key, data, inboxBrandsCacheDuration).Err())
		// A delayed fill of the old generation must not overwrite the new snapshot.
		require.NoError(t, client.Set(ctx, old[lang], "stale", inboxBrandsCacheDuration).Err())
		brands, err := cache.Get(ctx, request)
		require.NoError(t, err)
		require.Len(t, brands, 1)
		require.Equal(t, lang, brands[0].GetName())
	}
}
