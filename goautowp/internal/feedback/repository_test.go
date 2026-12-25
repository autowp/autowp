package feedback

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/autowp/goautowp/internal/config"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

type blockedSender struct {
	started chan struct{}
	release chan struct{}
	calls   atomic.Int32
}

func (s *blockedSender) Send(_ string, _ []string, _, _, _ string) error {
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

	sender := &blockedSender{started: make(chan struct{}), release: make(chan struct{})}
	repo := NewRepository(config.FeedbackConfig{}, sender, client)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	first := make(chan error, 1)
	go func() { first <- repo.Create(ctx, request) }()

	select {
	case err := <-first:
		t.Fatalf("send stopped before SMTP: %v", err)
	case <-sender.started:
	}

	release := sync.OnceFunc(func() { close(sender.release) })
	defer release()

	require.ErrorIs(t, repo.Create(t.Context(), request), ErrPending)
	cancel()
	release()
	require.NoError(t, <-first)
	require.NoError(t, repo.Create(t.Context(), request))
	request.Message = "changed"
	require.ErrorIs(t, repo.Create(t.Context(), request), ErrConflict)
	require.EqualValues(t, 1, sender.calls.Load())
}
