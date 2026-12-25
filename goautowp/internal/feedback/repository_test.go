package feedback

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/autowp/goautowp/internal/config"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

type blockedSender struct {
	connecting chan struct{}
	connected  chan struct{}
	started    chan struct{}
	release    chan struct{}
	calls      atomic.Int32
}

func (s *blockedSender) Send(_ context.Context, _ string, _ []string, _, _, _ string, beforeSend func() error) error {
	if s.connecting != nil {
		close(s.connecting)
		<-s.connected
	}

	if err := beforeSend(); err != nil {
		return err
	}

	if s.calls.Add(1) == 1 {
		close(s.started)
		<-s.release
	}

	return nil
}

func TestFeedbackRetry(t *testing.T) {
	t.Parallel()

	opts, err := redis.ParseURL(config.LoadConfig("../..").Redis)
	require.NoError(t, err)

	client := redis.NewClient(opts)

	t.Cleanup(func() { require.NoError(t, client.Close()) })

	request := CreateFeedbackRequest{
		Name:      "User",
		Email:     "user@example.org",
		Message:   "feedback",
		RequestID: uuid.NewString(),
	}

	t.Cleanup(func() {
		require.NoError(t, client.Del(context.Background(), "feedback:submission:"+request.RequestID).Err())
	})

	sender := &blockedSender{
		connecting: make(chan struct{}),
		connected:  make(chan struct{}),
		started:    make(chan struct{}),
		release:    make(chan struct{}),
	}
	repo := NewRepository(config.FeedbackConfig{}, sender, client)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	first := make(chan error, 1)
	go func() { first <- repo.Create(ctx, request) }()

	select {
	case err := <-first:
		t.Fatalf("delivery stopped before connecting: %v", err)
	case <-sender.connecting:
	}

	connect := sync.OnceFunc(func() { close(sender.connected) })
	defer connect()

	ttl, err := client.PTTL(t.Context(), request.key()).Result()
	require.NoError(t, err)
	require.Positive(t, ttl)
	require.LessOrEqual(t, ttl, pendingTTL)
	connect()

	select {
	case err := <-first:
		t.Fatalf("send stopped before SMTP: %v", err)
	case <-sender.started:
	}

	release := sync.OnceFunc(func() { close(sender.release) })
	defer release()

	key := request.key()
	ttl, err = client.PTTL(t.Context(), key).Result()
	require.NoError(t, err)
	require.Positive(t, ttl)
	require.Greater(t, ttl, receiptTTL-time.Minute)
	accepted, err := repo.Accepted(t.Context(), request)
	require.NoError(t, err)
	require.False(t, accepted)
	require.ErrorIs(t, repo.Create(t.Context(), request), ErrPending)
	cancel()
	release()
	require.NoError(t, <-first)
	accepted, err = repo.Accepted(t.Context(), request)
	require.NoError(t, err)
	require.True(t, accepted)
	ttl, err = client.PTTL(t.Context(), key).Result()
	require.NoError(t, err)
	require.Greater(t, ttl, receiptTTL-time.Minute)
	require.NoError(t, repo.Create(t.Context(), request))
	request.Message = "changed"
	require.ErrorIs(t, repo.Create(t.Context(), request), ErrConflict)
	require.EqualValues(t, 1, sender.calls.Load())
}

func TestAcceptedSMTPWithUnavailableRedis(t *testing.T) {
	t.Parallel()

	opts, err := redis.ParseURL(config.LoadConfig("../..").Redis)
	require.NoError(t, err)

	first := redis.NewClient(opts)
	second := redis.NewClient(opts)
	request := CreateFeedbackRequest{RequestID: uuid.NewString(), Message: "feedback"}

	t.Cleanup(func() {
		require.NoError(t, second.Del(context.Background(), request.key()).Err())
		require.NoError(t, second.Close())
	})

	sender := &blockedSender{started: make(chan struct{}), release: make(chan struct{})}
	repo := NewRepository(config.FeedbackConfig{}, sender, first)

	done := make(chan error, 1)
	go func() { done <- repo.Create(t.Context(), request) }()

	select {
	case err := <-done:
		t.Fatalf("delivery stopped before SMTP: %v", err)
	case <-sender.started:
	}

	require.NoError(t, first.Close())
	close(sender.release)
	require.NoError(t, <-done)

	retry := NewRepository(config.FeedbackConfig{}, sender, second)
	require.ErrorIs(t, retry.Create(t.Context(), request), ErrPending)
	ttl, err := second.TTL(t.Context(), request.key()).Result()
	require.NoError(t, err)
	require.Greater(t, ttl, receiptTTL-time.Minute)
	require.EqualValues(t, 1, sender.calls.Load())
}
