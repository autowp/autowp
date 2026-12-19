package statistics

import (
	"math"
	"testing"

	"github.com/autowp/goautowp/internal/util"
	"github.com/stretchr/testify/require"
)

func TestRoundTo(t *testing.T) {
	t.Parallel()

	for input, want := range map[int64]int32{0: 0, 1500: 1000, 1501: 2000, 2147483500: 2147483000} {
		got, err := roundTo(input, thousands)
		require.NoError(t, err)
		require.Equal(t, want, got)
	}

	for _, value := range []int64{-1, math.MaxInt32, math.MaxInt32 + 1, math.MaxInt64} {
		_, err := roundTo(value, thousands)
		require.ErrorIs(t, err, util.ErrCountOutOfRange)
	}
}
