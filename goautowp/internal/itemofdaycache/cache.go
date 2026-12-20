package itemofdaycache

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/autowp/goautowp/api/pb"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/itemofday"
	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/transport/grpc/itemmapper"
	"github.com/autowp/goautowp/internal/util"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

const (
	fillSuffix             = ":fill"
	itemOfDayCacheDuration = time.Hour * 25
	itemOfDayCacheKey      = "API_ITEM_OF_DAY_124_%d_%s"
)

// Invalidation deletes the fill token together with the value. Only a reader
// that still owns its token may publish the snapshot it loaded from PostgreSQL.
var publishSnapshot = redis.NewScript(`
if redis.call("GET", KEYS[2]) ~= ARGV[1] then
  return 0
end
redis.call("SET", KEYS[1], ARGV[2], "EX", ARGV[3])
redis.call("DEL", KEYS[2])
return 1
`)

type ItemExtractor interface {
	Extract(
		ctx context.Context,
		row *items.Item,
		fields *pb.ItemFields,
		lang string,
		userCtx authn.User,
	) (*pb.Item, error)
}

type Cache struct {
	contentLanguages []string
	redis            *redis.Client
	repository       *itemofday.Repository
	itemRepository   *items.Repository
	extractor        ItemExtractor
}

func New(
	repository *itemofday.Repository, itemRepository *items.Repository,
	contentLanguages []string, redis *redis.Client, extractor ItemExtractor,
) *Cache {
	// Include the fallback and the catalogue locale even when only pt is configured.
	languages := slices.Clone(contentLanguages)
	for _, lang := range []string{schema.EnglishLanguageCode, schema.PortugueseBrazilianLanguageCode} {
		if !slices.Contains(languages, lang) {
			languages = append(languages, lang)
		}
	}

	return &Cache{
		repository:       repository,
		itemRepository:   itemRepository,
		contentLanguages: languages,
		redis:            redis,
		extractor:        extractor,
	}
}

func (s *Cache) FlushItemOfDayCacheByPictureID(ctx context.Context, pictureID int64) error {
	if pictureID == 0 {
		return nil
	}

	ids, err := s.repository.PictureItems(ctx, pictureID)
	if err != nil {
		return fmt.Errorf("flush featured picture: %w", err)
	}

	return s.flushItems(ctx, ids)
}

// FlushPictureItems takes both old and new associations, including deleted links.
func (s *Cache) FlushPictureItems(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}

	parents, err := s.repository.Ancestors(ctx, ids)
	if err != nil {
		return fmt.Errorf("flush linked items: %w", err)
	}

	return s.flushItems(ctx, append(parents, ids...))
}

func (s *Cache) FlushItemOfDayCache(ctx context.Context, itemID int64) error {
	return s.flushItems(ctx, []int64{itemID})
}

// FlushHierarchy also covers the current featured item when its route or categories
// depend on an edited ancestor.
func (s *Cache) FlushHierarchy(ctx context.Context, id int64) error {
	if err := s.FlushItemOfDayCache(ctx, id); err != nil {
		return err
	}

	current, err := s.repository.Current(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("current item of day: %w", err)
	}

	if current.ItemID == id {
		return nil
	}

	return s.FlushItemOfDayCache(ctx, current.ItemID)
}

func (s *Cache) GetItemOfDay(ctx context.Context, lang string) (*pb.ItemOfDay, error) {
	itemOfDay, err := s.repository.Current(ctx)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, status.Error(codes.NotFound, err.Error())
		}

		return nil, status.Error(codes.Internal, err.Error())
	}

	if itemOfDay == nil {
		return nil, status.Error(codes.NotFound, "Item of day not found")
	}

	if itemOfDay.ItemID == 0 {
		return nil, status.Error(codes.Internal, "Invalid item_id: can't bet zero")
	}

	lang = s.cacheLanguage(lang)
	key := fmt.Sprintf(itemOfDayCacheKey, itemOfDay.ItemID, lang)

	itemOfDayInfo, err := s.snapshot(ctx, key, itemOfDay.ItemID, lang)
	if err != nil {
		return nil, err
	}

	// The same item can be scheduled manually for a different contributor.
	itemOfDayInfo.UserId = util.NullInt64ToScalar(itemOfDay.UserID)

	return itemOfDayInfo, nil
}

func (s *Cache) snapshot(ctx context.Context, key string, id int64, lang string) (*pb.ItemOfDay, error) {
	var itemOfDayInfo pb.ItemOfDay

	cacheItem, err := s.redis.Get(ctx, key).Bytes()
	if err != nil && !errors.Is(err, redis.Nil) {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if err == nil {
		err = proto.Unmarshal(cacheItem, &itemOfDayInfo)
		if err != nil {
			return nil, status.Error(codes.Internal, err.Error())
		}

		return &itemOfDayInfo, nil
	}

	token, err := s.beginFill(ctx, key)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	fields := pb.ItemFields{
		NameHtml:              true,
		ItemOfDayPictures:     true,
		AcceptedPicturesCount: true,
		Twins:                 &pb.ItemsRequest{},
		Categories: &pb.ItemsRequest{
			Fields: &pb.ItemFields{NameHtml: true},
		},
		Route: true,
	}
	convertedFields := itemmapper.FieldsFromProto(&fields)

	item, err := s.itemRepository.Item(ctx, &query.ItemListOptions{
		ItemID:   id,
		Language: lang,
	}, convertedFields)
	if err != nil {
		if errors.Is(err, items.ErrItemNotFound) {
			return nil, status.Errorf(codes.Internal, "row %d not found", id)
		}

		return nil, status.Error(codes.Internal, err.Error())
	}

	extracted, err := s.extractor.Extract(ctx, item, &fields, lang, authn.User{})
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	itemOfDayInfo.Item = extracted
	if token == "" {
		// Another reader is already filling this entry.
		return &itemOfDayInfo, nil
	}

	cacheBytes, err := proto.Marshal(&itemOfDayInfo)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	err = s.publish(ctx, key, token, cacheBytes)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &itemOfDayInfo, nil
}

func (s *Cache) beginFill(ctx context.Context, key string) (string, error) {
	token := uuid.NewString()

	owned, err := s.redis.SetNX(ctx, key+fillSuffix, token, time.Minute).Result()
	if !owned {
		return "", errutil.Wrap(err, "begin item of day cache fill")
	}

	return token, nil
}

func (s *Cache) publish(ctx context.Context, key, token string, data []byte) error {
	keys := []string{key, key + fillSuffix}
	err := publishSnapshot.Run(ctx, s.redis, keys, token, data, int64(itemOfDayCacheDuration/time.Second)).Err()

	return errutil.Wrap(err, "publish item of day cache")
}

func (s *Cache) cacheLanguage(lang string) string {
	lang = strings.ToLower(strings.ReplaceAll(lang, "_", "-"))
	if slices.Contains(s.contentLanguages, lang) {
		return lang
	}

	return schema.EnglishLanguageCode
}

func (s *Cache) flushItems(ctx context.Context, ids []int64) error {
	keys := make([]string, 0, 2*len(ids)*len(s.contentLanguages))
	for _, id := range ids {
		for _, lang := range s.contentLanguages {
			key := fmt.Sprintf(itemOfDayCacheKey, id, lang)
			keys = append(keys, key, key+fillSuffix)
		}
	}

	if len(keys) == 0 {
		return nil
	}

	return errutil.Wrap(s.redis.Del(ctx, keys...).Err(), "itemofdaycache.FlushItemOfDayCache: redis command")
}
