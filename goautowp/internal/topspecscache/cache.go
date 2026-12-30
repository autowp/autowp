// Package topspecscache stores the public homepage specifications block in Redis.
package topspecscache

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

const key = "API_INDEX_SPEC_CARS_10"

var errInvalidGeneration = errors.New("invalid homepage specifications cache generation")

// All languages share a generation and expire within one hour of the first miss.
// Invalidation deletes the hash. An in-flight reader cannot recreate it on publish.
var load = redis.NewScript(`
local generation = redis.call('HGET', KEYS[1], '_generation')
if not generation then
  generation = ARGV[2]
  redis.call('HSET', KEYS[1], '_generation', generation)
  redis.call('EXPIRE', KEYS[1], ARGV[3])
end
return {generation, redis.call('HGET', KEYS[1], ARGV[1])}
`)

var store = redis.NewScript(`
if redis.call('HGET', KEYS[1], '_generation') == ARGV[1] then
  return redis.call('HSET', KEYS[1], ARGV[2], ARGV[3])
end
return 0
`)

func Load(ctx context.Context, client *redis.Client, language string) (string, []byte, bool, error) {
	fields, err := load.Run(ctx, client, []string{key}, language, uuid.NewString(), int(time.Hour.Seconds())).Slice()
	if err != nil {
		return "", nil, false, fmt.Errorf("load homepage specifications: %w", err)
	}

	generation, ok := fields[0].(string)
	if !ok {
		return "", nil, false, errInvalidGeneration
	}

	data, cached := fields[1].(string)

	return generation, []byte(data), cached, nil
}

func Store(ctx context.Context, client *redis.Client, generation, language string, data []byte) error {
	return errutil.Wrap(
		store.Run(ctx, client, []string{key}, generation, language, data).Err(),
		"store homepage specifications",
	)
}

func Invalidate(ctx context.Context, client *redis.Client) error {
	return errutil.Wrap(client.Del(ctx, key).Err(), "clear homepage specifications")
}
