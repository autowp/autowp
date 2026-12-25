package messaging

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/util"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// PubSubChannel is the single Redis Pub/Sub channel every server instance subscribes to
// in order to fan out "messages changed" events across all pods.
const PubSubChannel = "messaging:ws-events"

// resubscribeDelay is the backoff between resubscribe attempts after the Redis
// subscription drops.
const resubscribeDelay = time.Second

type originKey struct{}

type origin struct {
	UserID   int64  `json:"user_id"`
	ClientID string `json:"client_id"`
}

// WithOrigin limits the originating tab's refresh to counts.
func WithOrigin(ctx context.Context, userID int64, clientID string) context.Context {
	id, err := uuid.Parse(clientID)
	if err != nil || id == uuid.Nil {
		return ctx
	}

	return context.WithValue(ctx, originKey{}, &origin{UserID: userID, ClientID: id.String()})
}

type scopeKey struct{}

const (
	scopeSystem   = "system"
	scopePersonal = "personal"
)

type wsEvent struct {
	Scope   string  `json:"scope,omitempty"`
	UserIDs []int64 `json:"user_ids"`
	Origin  *origin `json:"origin,omitempty"`
}

// PublishEvent notifies every server instance that userIDs' message lists changed.
func PublishEvent(ctx context.Context, redisClient *redis.Client, userIDs []int64) error {
	if len(userIDs) == 0 {
		return nil
	}

	source, _ := ctx.Value(originKey{}).(*origin)

	scope, _ := ctx.Value(scopeKey{}).(string)

	payload, err := json.Marshal(wsEvent{Scope: scope, UserIDs: userIDs, Origin: source})
	if err != nil {
		return fmt.Errorf("messaging.PublishEvent: marshal: %w", err)
	}

	return errutil.Wrap(redisClient.Publish(ctx, PubSubChannel, payload).Err(), "messaging.PublishEvent: redis command")
}

// Subscribe blocks, forwarding every published event to the local hub, until quit fires.
// It resubscribes automatically if the underlying Redis connection drops.
func Subscribe(ctx context.Context, redisClient *redis.Client, hub *Hub, quit chan bool) error {
	for {
		select {
		case <-quit:
			return nil
		default:
		}

		if err := subscribeOnce(ctx, redisClient, hub, quit); err != nil {
			logging.Error(err.Error())
		}

		select {
		case <-quit:
			return nil
		case <-time.After(resubscribeDelay):
		}
	}
}

func subscribeOnce(ctx context.Context, redisClient *redis.Client, hub *Hub, quit chan bool) error {
	pubsub := redisClient.Subscribe(ctx, PubSubChannel)
	defer util.Close(pubsub)

	ch := pubsub.Channel()

	for {
		select {
		case <-quit:
			return nil
		case msg, ok := <-ch:
			if !ok {
				return nil
			}

			var event wsEvent

			if err := json.Unmarshal([]byte(msg.Payload), &event); err != nil {
				logging.Error(err.Error())

				continue
			}

			hub.broadcast(event)
		}
	}
}
