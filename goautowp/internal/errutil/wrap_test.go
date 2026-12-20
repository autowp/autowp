package errutil

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWrap(t *testing.T) {
	t.Parallel()

	require.NoError(t, Wrap(nil, "read settings"))

	err := Wrap(context.Canceled, "read settings")
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorContains(t, err, "read settings")
}
