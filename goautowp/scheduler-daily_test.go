package goautowp

import (
	"context"
	"io"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDailyTasksContinueAfterFailures(t *testing.T) {
	t.Parallel()

	var completed bool

	err := runDailyTasks(
		t.Context(),
		dailyAction(
			"initialize",
			func(context.Context) (*Application, error) { return nil, io.ErrClosedPipe },
			(*Application).SchedulerDaily,
		),
		dailyTask{"failed", func(context.Context) error { return io.ErrUnexpectedEOF }},
		dailyTask{"last", func(context.Context) error {
			completed = true

			return nil
		}},
	)
	require.True(t, completed)
	require.ErrorIs(t, err, io.ErrClosedPipe)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	require.ErrorContains(t, err, "initialize")
	require.ErrorContains(t, err, "failed")
}

func TestDailyTasksStopOnCancellation(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	err := runDailyTasks(ctx,
		dailyTask{"first", func(context.Context) error {
			cancel()

			return io.ErrUnexpectedEOF
		}},
		dailyTask{"last", func(context.Context) error {
			t.Fatal("task started after cancellation")

			return nil
		}},
	)
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
}
