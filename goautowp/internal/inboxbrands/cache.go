package inboxbrands

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"google.golang.org/protobuf/proto"
)

const (
	inboxBrandsCacheDuration = time.Second * 30
	inboxBrandsVersion       = "API_INBOX_BRANDS:version"
)

// Cache caches the per-language list of brands that currently have at least one
// inbox picture. Computing it requires joining item_parent_cache (the item ancestor/descendant
// closure table) against every inbox picture, which is expensive at scale - see the /inbox
// performance investigation. A short TTL is enough to absorb repeated /inbox page loads; Flush
// lets callers drop the cache immediately after an event that can change the brand set (e.g. a
// picture entering the inbox).
type Cache struct {
	versionKey     string
	redis          *redis.Client
	itemRepository *items.Repository
}

func New(
	itemRepository *items.Repository, redisClient *redis.Client,
) *Cache {
	return &Cache{
		itemRepository: itemRepository,
		versionKey:     inboxBrandsVersion,
		redis:          redisClient,
	}
}

func (s *Cache) Flush(ctx context.Context) error {
	// All locales switch together. An in-flight query can only populate its
	// previous generation, whose entries expire after 30 seconds.
	return errutil.Wrap(s.redis.Set(ctx, s.versionKey, uuid.NewString(), 0).Err(), "invalidate inbox brands")
}

// Invalidate is a best-effort follow-up for a committed change.
func (s *Cache) Invalidate(ctx context.Context) {
	if err := s.Flush(ctx); err != nil {
		logging.Warnf("flush inbox brands: %s", err)
	}
}

func (s *Cache) Get(ctx context.Context, lang string) ([]*pb.InboxBrand, error) {
	lang = items.NormalizeCacheLanguage(lang)

	key, err := s.key(ctx, lang)
	if err != nil {
		return nil, err
	}

	cacheItem, err := s.redis.Get(ctx, key).Bytes()
	if err != nil && !errors.Is(err, redis.Nil) {
		return nil, fmt.Errorf("inboxbrands.Get: Bytes: %w", err)
	}

	if err == nil {
		var cached pb.Inbox

		if err := proto.Unmarshal(cacheItem, &cached); err != nil {
			return nil, fmt.Errorf("inboxbrands.Get: unmarshal: %w", err)
		}

		return cached.GetBrands(), nil
	}

	rows, _, err := s.itemRepository.List(ctx, &query.ItemListOptions{
		Language:   lang,
		SortByName: true,
		TypeID:     []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDBrand},
		ItemParentCacheDescendant: &query.ItemParentCacheListOptions{
			PictureItemsByItemID: &query.PictureItemListOptions{
				Pictures: &query.PictureListOptions{
					Status: schema.PictureStatusInbox,
				},
			},
		},
	}, &items.ItemFields{NameOnly: true}, items.OrderByName, false)
	if err != nil {
		return nil, fmt.Errorf("inboxbrands.Get: List: %w", err)
	}

	res := make([]*pb.InboxBrand, 0, len(rows))
	for _, row := range rows {
		res = append(res, &pb.InboxBrand{
			Id:   row.ID,
			Name: row.NameOnly,
		})
	}

	cacheBytes, err := proto.Marshal(&pb.Inbox{Brands: res})
	if err != nil {
		return nil, fmt.Errorf("inboxbrands.Get: marshal: %w", err)
	}

	if err := s.redis.Set(ctx, key, cacheBytes, inboxBrandsCacheDuration).Err(); err != nil {
		return nil, fmt.Errorf("inboxbrands.Get: redis command: %w", err)
	}

	return res, nil
}

func (s *Cache) key(ctx context.Context, lang string) (string, error) {
	version, err := s.redis.Get(ctx, s.versionKey).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return "", fmt.Errorf("read inbox brands version: %w", err)
	}

	return s.versionKey + ":" + version + ":" + lang, nil
}
