package goautowp

import (
	"context"
	"io"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGenerateIndexCaches(t *testing.T) {
	t.Parallel()

	var done []string

	err := generateIndexCaches(t.Context(), []string{"en", "ru"},
		cacheGenerator{"brands", func(context.Context, string) error { return io.ErrClosedPipe }},
		cacheGenerator{"twins", func(_ context.Context, lang string) error {
			done = append(done, lang)

			return nil
		}})
	require.ErrorIs(t, err, io.ErrClosedPipe)
	require.ErrorContains(t, err, "brands cache for en")
	require.ErrorContains(t, err, "brands cache for ru")
	require.Equal(t, []string{"en", "ru"}, done)
}

func TestGenerateIndexCachesCancellation(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	var calls int

	err := generateIndexCaches(ctx, []string{"en", "ru"}, cacheGenerator{"test", func(context.Context, string) error {
		calls++

		cancel()

		return io.ErrUnexpectedEOF
	}})
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	require.Equal(t, 1, calls)
}
