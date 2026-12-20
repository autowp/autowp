package index

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/redis/go-redis/v9"
)

const (
	topBrandsCount      = 150
	topPersonsCount     = 10
	topFactoriesCount   = 8
	topCategoriesCount  = 15
	topTwinsBrandsCount = 20
	brandsCacheKey      = "GO_BRANDSLIST_3_%s"
	topBrandsCacheKey   = "GO_TOPBRANDSLIST_3_%s"
	twinsCacheKey       = "GO_TWINS_5_%s"
	categoriesCacheKey  = "GO_CATEGORIES_6_%s"
	personsCacheKey     = "GO_PERSONS_3_%d_%s"
	factoriesCacheKey   = "GO_FACTORIES_3_%s"
)

type Cache struct {
	redis      *redis.Client
	repository *items.Repository
}

type TopBrandsCache struct {
	Items []*items.Item
	Total int
}

type TwinsCache struct {
	Count int
	Res   []*items.Item
}

func NewCache(redis *redis.Client, repository *items.Repository) *Cache {
	return &Cache{
		redis:      redis,
		repository: repository,
	}
}

func (s *Cache) GenerateBrandsCache(ctx context.Context, lang string) error {
	lang = items.NormalizeCacheLanguage(lang)
	logging.Infof("generate brands cache for `%s`", lang)

	resultArray, err := s.repository.Brands(ctx, lang)
	if err != nil {
		return fmt.Errorf("index.GenerateBrandsCache: Brands: %w", err)
	}

	cacheBytes, err := json.Marshal(resultArray) //nolint:musttag // Internal cache keys use Go field names.
	if err != nil {
		return fmt.Errorf("index.GenerateBrandsCache: marshal: %w", err)
	}

	return errutil.Wrap(
		s.redis.Set(ctx, fmt.Sprintf(brandsCacheKey, lang), string(cacheBytes), 0).Err(),
		"index.GenerateBrandsCache: redis command",
	)
}

func (s *Cache) BrandsCache(ctx context.Context, lang string) ([]*items.BrandsListLine, error) {
	lang = items.NormalizeCacheLanguage(lang)

	var cache []*items.BrandsListLine

	item, err := s.redis.Get(ctx, fmt.Sprintf(brandsCacheKey, lang)).Result()
	if err == nil {
		err = json.Unmarshal([]byte(item), &cache) //nolint:musttag // Internal cache keys use Go field names.
	} else if errors.Is(err, redis.Nil) {
		err = nil
	}

	return cache, err
}

func (s *Cache) GenerateTopBrandsCache(ctx context.Context, lang string) error {
	lang = items.NormalizeCacheLanguage(lang)
	logging.Infof("generate index brands cache for `%s`", lang)

	var cache TopBrandsCache

	options := query.ItemListOptions{
		Language:   lang,
		TypeID:     []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDBrand},
		Limit:      topBrandsCount,
		SortByName: true,
	}

	list, _, err := s.repository.List(ctx, &options, &items.ItemFields{
		NameOnly:            true,
		DescendantsCount:    true,
		NewDescendantsCount: true,
	}, items.OrderByDescendantsCountBrands, false)
	if err != nil {
		return fmt.Errorf("index.GenerateTopBrandsCache: List: %w", err)
	}

	count, err := s.repository.Count(ctx, options)
	if err != nil {
		return fmt.Errorf("index.GenerateTopBrandsCache: Count: %w", err)
	}

	cache.Items = list
	cache.Total = count

	cacheBytes, err := json.Marshal(cache) //nolint:musttag // Internal cache keys use Go field names.
	if err != nil {
		return fmt.Errorf("index.GenerateTopBrandsCache: marshal: %w", err)
	}

	return errutil.Wrap(
		s.redis.Set(ctx, fmt.Sprintf(topBrandsCacheKey, lang), string(cacheBytes), 0).Err(),
		"index.GenerateTopBrandsCache: redis command",
	)
}

func (s *Cache) TopBrandsCache(ctx context.Context, lang string) (TopBrandsCache, error) {
	lang = items.NormalizeCacheLanguage(lang)

	var cache TopBrandsCache

	item, err := s.redis.Get(ctx, fmt.Sprintf(topBrandsCacheKey, lang)).Result()
	if err == nil {
		err = json.Unmarshal([]byte(item), &cache) //nolint:musttag // Internal cache keys use Go field names.
	} else if errors.Is(err, redis.Nil) {
		err = nil
	}

	return cache, err
}

func (s *Cache) GenerateTwinsCache(ctx context.Context, lang string) error {
	lang = items.NormalizeCacheLanguage(lang)
	logging.Infof("generate index twins cache for `%s`", lang)

	var (
		err       error
		twinsData TwinsCache
	)

	twinsData.Res, _, err = s.repository.List(ctx, &query.ItemListOptions{
		Language: lang,
		ItemParentCacheDescendant: &query.ItemParentCacheListOptions{
			ItemParentByItemID: &query.ItemParentListOptions{
				ParentItems: &query.ItemListOptions{
					TypeID: []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDTwins},
				},
			},
		},
		TypeID: []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDBrand},
		Limit:  topTwinsBrandsCount,
	}, &items.ItemFields{
		NameOnly:                   true,
		DescendantsParentsCount:    true,
		NewDescendantsParentsCount: true,
	}, items.OrderByDescendantsParentsCount, false)
	if err != nil {
		return fmt.Errorf("index.GenerateTwinsCache: List: %w", err)
	}

	twinsData.Count, err = s.repository.CountDistinct(ctx, query.ItemListOptions{
		ItemParentCacheDescendant: &query.ItemParentCacheListOptions{
			ItemParentByItemID: &query.ItemParentListOptions{
				ParentItems: &query.ItemListOptions{
					TypeID: []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDTwins},
				},
			},
		},
		TypeID: []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDBrand},
	})
	if err != nil {
		return fmt.Errorf("index.GenerateTwinsCache: CountDistinct: %w", err)
	}

	cacheBytes, err := json.Marshal(twinsData) //nolint:musttag // Internal cache keys use Go field names.
	if err != nil {
		return fmt.Errorf("index.GenerateTwinsCache: marshal: %w", err)
	}

	return errutil.Wrap(
		s.redis.Set(ctx, fmt.Sprintf(twinsCacheKey, lang), string(cacheBytes), 0).Err(),
		"index.GenerateTwinsCache: redis command",
	)
}

func (s *Cache) TwinsCache(ctx context.Context, lang string) (TwinsCache, error) {
	lang = items.NormalizeCacheLanguage(lang)
	twinsData := TwinsCache{}

	item, err := s.redis.Get(ctx, fmt.Sprintf(twinsCacheKey, lang)).Result()
	if err == nil {
		err = json.Unmarshal([]byte(item), &twinsData) //nolint:musttag // Internal cache keys use Go field names.
	} else if errors.Is(err, redis.Nil) {
		err = nil
	}

	return twinsData, err
}

func (s *Cache) GenerateCategoriesCache(ctx context.Context, lang string) error {
	lang = items.NormalizeCacheLanguage(lang)
	logging.Infof("generate index categories cache for `%s`", lang)

	var (
		err error
		res []*items.Item
	)

	res, _, err = s.repository.List(ctx, &query.ItemListOptions{
		Language:  lang,
		NoParents: true,
		TypeID:    []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDCategory},
		Limit:     topCategoriesCount,
	}, &items.ItemFields{
		NameOnly:              true,
		DescendantsCount:      true,
		NewCategoryItemsCount: true,
	}, items.OrderByDescendantsCount, false)
	if err != nil {
		return fmt.Errorf("index.GenerateCategoriesCache: List: %w", err)
	}

	cacheBytes, err := json.Marshal(res) //nolint:musttag // Internal cache keys use Go field names.
	if err != nil {
		return fmt.Errorf("index.GenerateCategoriesCache: marshal: %w", err)
	}

	return errutil.Wrap(
		s.redis.Set(ctx, fmt.Sprintf(categoriesCacheKey, lang), string(cacheBytes), 0).Err(),
		"index.GenerateCategoriesCache: redis command",
	)
}

func (s *Cache) CategoriesCache(ctx context.Context, lang string) ([]items.Item, error) {
	lang = items.NormalizeCacheLanguage(lang)

	var res []items.Item

	item, err := s.redis.Get(ctx, fmt.Sprintf(categoriesCacheKey, lang)).Result()
	if err == nil {
		err = json.Unmarshal([]byte(item), &res) //nolint:musttag // Internal cache keys use Go field names.
	} else if errors.Is(err, redis.Nil) {
		err = nil
	}

	return res, err
}

func (s *Cache) GeneratePersonsCache(
	ctx context.Context, pictureItemType schema.PictureItemType, lang string,
) error {
	lang = items.NormalizeCacheLanguage(lang)
	logging.Infof("generate index persons cache for `%s`", lang)

	var res []*items.Item

	res, _, err := s.repository.List(ctx, &query.ItemListOptions{
		Language: lang,
		TypeID:   []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDPerson},
		ItemParentCacheDescendant: &query.ItemParentCacheListOptions{
			PictureItemsByItemID: &query.PictureItemListOptions{
				TypeID: pictureItemType,
				Pictures: &query.PictureListOptions{
					Status: schema.PictureStatusAccepted,
				},
			},
		},
		Limit: topPersonsCount,
	}, &items.ItemFields{
		NameOnly: true,
	}, items.OrderByStarCount, false)
	if err != nil {
		return fmt.Errorf("index.GeneratePersonsCache: List: %w", err)
	}

	cacheBytes, err := json.Marshal(res) //nolint:musttag // Internal cache keys use Go field names.
	if err != nil {
		return fmt.Errorf("index.GeneratePersonsCache: marshal: %w", err)
	}

	return errutil.Wrap(
		s.redis.Set(ctx, fmt.Sprintf(personsCacheKey, pictureItemType, lang), string(cacheBytes), 0).Err(),
		"index.GeneratePersonsCache: redis command",
	)
}

func (s *Cache) PersonsCache(
	ctx context.Context, pictureItemType schema.PictureItemType, lang string,
) ([]items.Item, error) {
	lang = items.NormalizeCacheLanguage(lang)

	var res []items.Item

	item, err := s.redis.Get(ctx, fmt.Sprintf(personsCacheKey, pictureItemType, lang)).Result()
	if err == nil {
		err = json.Unmarshal([]byte(item), &res) //nolint:musttag // Internal cache keys use Go field names.
	} else if errors.Is(err, redis.Nil) {
		err = nil
	}

	return res, err
}

func (s *Cache) GenerateFactoriesCache(ctx context.Context, lang string) error {
	lang = items.NormalizeCacheLanguage(lang)
	logging.Infof("generate index factories cache for `%s`", lang)

	var (
		res []*items.Item
		err error
	)

	res, _, err = s.repository.List(ctx, &query.ItemListOptions{
		Language: lang,
		TypeID:   []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDFactory},
		ItemParentChild: &query.ItemParentListOptions{
			ChildItems: &query.ItemListOptions{
				TypeID: []schema.ItemTableItemTypeID{
					schema.ItemTableItemTypeIDVehicle,
					schema.ItemTableItemTypeIDEngine,
				},
			},
		},
		Limit: topFactoriesCount,
	}, &items.ItemFields{
		NameOnly:           true,
		ChildItemsCount:    true,
		NewChildItemsCount: true,
	}, items.OrderByStarCount, false)
	if err != nil {
		return fmt.Errorf("index.GenerateFactoriesCache: List: %w", err)
	}

	cacheBytes, err := json.Marshal(res) //nolint:musttag // Internal cache keys use Go field names.
	if err != nil {
		return fmt.Errorf("index.GenerateFactoriesCache: marshal: %w", err)
	}

	return errutil.Wrap(
		s.redis.Set(ctx, fmt.Sprintf(factoriesCacheKey, lang), string(cacheBytes), 0).Err(),
		"index.GenerateFactoriesCache: redis command",
	)
}

func (s *Cache) FactoriesCache(ctx context.Context, lang string) ([]items.Item, error) {
	lang = items.NormalizeCacheLanguage(lang)

	var res []items.Item

	item, err := s.redis.Get(ctx, fmt.Sprintf(factoriesCacheKey, lang)).Result()
	if err == nil {
		err = json.Unmarshal([]byte(item), &res) //nolint:musttag // Internal cache keys use Go field names.
	} else if errors.Is(err, redis.Nil) {
		err = nil
	}

	return res, err
}
