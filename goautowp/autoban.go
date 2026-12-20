package goautowp

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// An active lease spans minute boundaries. A completed minute also excludes
// replicas whose tick arrives later in that minute. Use the shared Redis clock.
var acquireAutoban = redis.NewScript(`
local minute = math.floor(redis.call('TIME')[1] / 60)
local current = redis.call('GET', KEYS[1])
if current and (not tonumber(current) or tonumber(current) >= minute) then
    return 0
end
redis.call('SET', KEYS[1], ARGV[1], 'EX', ARGV[2])
return minute
`)

var updateAutoban = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then
    return 0
end
redis.call('SET', KEYS[1], ARGV[2], 'EX', ARGV[3])
return 1
`)

const (
	autobanLease         = 2 * time.Minute
	autobanFinishTimeout = 5 * time.Second
)

var errAutobanLeaseLost = errors.New("autoban lease lost")

func runAutoban(ctx context.Context, client *redis.Client, key string, run func(context.Context) error) error {
	token := uuid.NewString()
	keys := []string{key}

	minute, err := acquireAutoban.Run(ctx, client, keys, token, int(autobanLease/time.Second)).Int64()
	if err != nil {
		return fmt.Errorf("acquire autoban lease: %w", err)
	}

	if minute == 0 {
		return nil
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	renewed := make(chan error, 1)

	go func() {
		err := renewAutobanLease(ctx, client, keys, token)

		cancel()

		renewed <- err
	}()

	runErr := run(ctx)

	cancel()

	if err := <-renewed; err != nil {
		return errors.Join(runErr, err)
	}

	// Mark the attempt even on failure. Retry on the next scheduled tick.
	finishCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), autobanFinishTimeout)
	defer stop()

	return errors.Join(runErr, changeAutobanLease(finishCtx, client, keys, token, strconv.FormatInt(minute, 10)))
}

func renewAutobanLease(ctx context.Context, client *redis.Client, keys []string, token string) error {
	ticker := time.NewTicker(autobanLease / 2)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := changeAutobanLease(ctx, client, keys, token, token); err != nil && ctx.Err() == nil {
				return err
			}
		}
	}
}

func changeAutobanLease(ctx context.Context, client *redis.Client, keys []string, token, value string) error {
	changed, err := updateAutoban.Run(ctx, client, keys, token, value, int(autobanLease/time.Second)).Int()
	if err != nil {
		return fmt.Errorf("update autoban lease: %w", err)
	}

	if changed == 0 {
		return errAutobanLeaseLost
	}

	return nil
}
