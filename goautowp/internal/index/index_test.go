package index

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	_ "github.com/doug-martin/goqu/v9/dialect/postgres"
	"github.com/google/uuid"
	_ "github.com/lib/pq"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

// Keep the generated homepage entries separate from other tests and local caches.
type testPrefix string

func (p testPrefix) DialHook(next redis.DialHook) redis.DialHook { return next }

func (p testPrefix) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}

func (p testPrefix) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if cmd.Name() == "get" || cmd.Name() == "set" {
			cmd.Args()[1] = string(p) + fmt.Sprint(cmd.Args()[1])
		}

		return next(ctx, cmd)
	}
}

func indexFixture(t *testing.T) *Cache {
	t.Helper()

	cfg := config.LoadConfig("../..")
	db, err := sql.Open("postgres", cfg.PostgresDSN)
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	_, err = db.ExecContext(t.Context(), `
		CREATE TEMP TABLE item (LIKE public.item INCLUDING DEFAULTS INCLUDING INDEXES);
		CREATE TEMP TABLE attrs_user_values (item_id integer,update_date timestamptz);
		INSERT INTO attrs_user_values VALUES (6,now()),(5,now()),(4,now()),(3,now()-interval '1 day');
		CREATE TEMP TABLE item_parent (item_id integer,parent_id integer,timestamp timestamptz);
		CREATE TEMP TABLE item_parent_cache (item_id integer,parent_id integer);
		CREATE TEMP TABLE item_language_cache (item_id integer,language text,name text,PRIMARY KEY(item_id,language));
		INSERT INTO item (id,item_type_id,body,produced_exactly,created_at) VALUES
			(1,3,'',false,now()),(2,3,'',false,now()),(3,6,'',false,now()),
			(4,1,'',false,now()-interval '1 year'),(5,2,'',false,now()),(6,1,'',false,now());
		INSERT INTO item_parent VALUES (2,1,now()),(4,2,now()),(4,1,now()),(5,2,now()),
			(6,1,now()-interval '1 year'),(4,3,now()),(5,4,now());
		INSERT INTO item_parent_cache VALUES
			(1,1),(2,2),(3,3),(4,4),(5,5),(6,6),(2,1),(4,1),(4,2),(5,1),(5,2),(5,4),(6,1),(4,3),(5,3);
		INSERT INTO item_language_cache VALUES (1,'en','Category'),(3,'pt-br','Factory');`)
	require.NoError(t, err)
	opts, err := redis.ParseURL(cfg.Redis)
	require.NoError(t, err)

	client := redis.NewClient(opts)
	prefix := uuid.NewString()
	client.AddHook(testPrefix(prefix))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()

		require.NoError(
			t,
			client.Del(ctx,
				prefix+fmt.Sprintf(categoriesCacheKey, "en"),
				prefix+fmt.Sprintf(factoriesCacheKey, "pt-br"),
			).Err(),
		)
		require.NoError(t, client.Close())
	})

	return NewCache(client, items.NewRepository(goqu.New("postgres", db), 0, nil, nil, nil))
}

func TestHomepageCounts(t *testing.T) {
	t.Parallel()
	cache := indexFixture(t)
	ctx := t.Context()
	missing, err := cache.CategoriesCache(ctx, "en")
	require.ErrorIs(t, err, ErrCacheNotReady)
	require.Empty(t, missing)

	_, err = cache.BrandsCache(ctx, "en")
	require.ErrorIs(t, err, ErrCacheNotReady)
	_, err = cache.TopBrandsCache(ctx, "en")
	require.ErrorIs(t, err, ErrCacheNotReady)
	_, err = cache.TwinsCache(ctx, "en")
	require.ErrorIs(t, err, ErrCacheNotReady)
	_, err = cache.FactoriesCache(ctx, "en")
	require.ErrorIs(t, err, ErrCacheNotReady)
	_, err = cache.PersonsCache(ctx, schema.PictureItemTypeAuthor, "en")
	require.ErrorIs(t, err, ErrCacheNotReady)
	require.NoError(t, cache.GenerateCategoriesCache(ctx, "EN"))
	categories, err := cache.CategoriesCache(ctx, "unknown")
	require.NoError(t, err)
	require.Len(t, categories, 1)
	category := categories[0]
	require.Equal(t, "Category", category.NameOnly)
	require.EqualValues(t, 4, category.DescendantsCount)
	// Recent links include an old vehicle and an engine, each only once.
	require.EqualValues(t, 2, category.NewDescendantsCount)
	require.NoError(t, cache.GenerateFactoriesCache(ctx, "pt_BR"))
	factories, err := cache.FactoriesCache(ctx, "pt-BR")
	require.NoError(t, err)
	require.Len(t, factories, 1)
	factory := factories[0]
	require.Equal(t, "Factory", factory.NameOnly)
	require.EqualValues(t, 1, factory.ChildItemsCount)
	require.EqualValues(t, 1, factory.NewChildItemsCount)

	for _, parent := range []*items.Item{&category, &factory} {
		options := items.NewLinkedItems(parent)
		options.Language = schema.EnglishLanguageCode
		options.Limit = 11
		rows, _, err := cache.repository.List(ctx, &options, nil, items.OrderByItemParentParentTimestamp, false)
		require.NoError(t, err)
		require.Len(t, rows, int(parent.NewDescendantsCount+parent.NewChildItemsCount))
		require.EqualValues(t, 4, rows[0].ID)
	}
}

func TestNewLinksPagination(t *testing.T) {
	t.Parallel()
	cache := indexFixture(t)

	category := &items.Item{ID: 1, ItemTypeID: schema.ItemTableItemTypeIDCategory}
	for page, expected := range map[uint32]int64{1: 4, 2: 5} {
		options := items.NewLinkedItems(category)
		options.Limit = 1
		options.Page = page
		rows, _, err := cache.repository.List(t.Context(), &options, nil, items.OrderByItemParentParentTimestamp, true)
		require.NoError(t, err)
		require.Len(t, rows, 1)
		require.Equal(t, expected, rows[0].ID)
	}
}

func TestHomepageCacheRefresh(t *testing.T) {
	t.Parallel()
	cache := indexFixture(t)
	ctx := t.Context()
	require.NoError(t, cache.GenerateCategoriesCache(ctx, "en"))

	key := fmt.Sprintf(categoriesCacheKey, "en")
	require.NoError(t, cache.redis.Set(ctx, key, "invalid JSON", time.Minute).Err())
	_, err := cache.CategoriesCache(ctx, "")
	require.Error(t, err)
	require.NoError(t, cache.GenerateCategoriesCache(ctx, "en"))
	result, err := cache.CategoriesCache(ctx, "")
	require.NoError(t, err)
	require.Len(t, result, 1)
	require.Equal(t, "Category", result[0].NameOnly)
}

func TestRecentSpecsOrder(t *testing.T) {
	t.Parallel()

	cache := indexFixture(t)

	for _, limit := range []uint32{0, 2} {
		options := &query.ItemListOptions{
			AttrsUserValues: &query.AttrsUserValueListOptions{UpdatedInDays: 3},
			Limit:           limit,
		}
		rows, _, err := cache.repository.List(t.Context(), options, nil, items.OrderByAttrsUserValuesUpdateDate, false)
		require.NoError(t, err)

		ids := make([]int64, len(rows))
		for i, row := range rows {
			ids[i] = row.ID
		}

		expected := []int64{4, 5, 6, 3}
		if limit > 0 {
			expected = expected[:limit]
		}

		require.Equal(t, expected, ids)
	}
}
