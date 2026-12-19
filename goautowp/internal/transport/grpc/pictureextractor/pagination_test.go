package pictureextractor

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPageNumbersInRange(t *testing.T) {
	t.Parallel()
	require.Empty(t, pageNumbersInRange(0, 1, 15))
	require.Empty(t, pageNumbersInRange(3, 1, 0))
	require.Equal(t, []int32{1, 2}, pageNumbersInRange(2, 1, 15))
	require.Equal(t, []int32{4, 5, 6}, pageNumbersInRange(10, 5, 3))
	require.Equal(t, []int32{5, 6}, pageNumbersInRange(10, 5, 2))

	const last = math.MaxInt32
	require.Equal(t, []int32{last - 2, last - 1, last}, pageNumbersInRange(last, last, 3))
}
