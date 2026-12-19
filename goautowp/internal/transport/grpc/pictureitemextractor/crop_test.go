package pictureitemextractor

import (
	"database/sql"
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCropPixels(t *testing.T) {
	t.Parallel()
	require.Zero(t, cropPixels(sql.NullInt32{Int32: 42}))
	require.Zero(t, cropPixels(sql.NullInt32{Valid: true, Int32: -1}))
	require.Zero(t, cropPixels(sql.NullInt32{Valid: true}))
	require.Equal(t, uint32(math.MaxInt32), cropPixels(sql.NullInt32{Valid: true, Int32: math.MaxInt32}))
}
