package maps

import (
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestParseMapBounds(t *testing.T) {
	t.Parallel()

	for _, bounds := range []string{
		"0,0,1", "0,0,1,1,2", "0,0,1,1,", "x,0,1,1",
		"NaN,0,1,1", "0,-Inf,1,1", "0,0,+Inf,1", "0,0,1,NaN",
		"0,-91,1,1", "0,0,1,91", "0,1,1,0", "1,0,0,1", "0,0,0,1", "0,0,1,0",
	} {
		_, _, _, _, err := parseMapBounds(bounds)
		require.Equal(t, codes.InvalidArgument, status.Code(err), bounds)
	}

	west, south, east, north, err := parseMapBounds("-540,-90,540,90")
	require.NoError(t, err)
	require.Equal(t, []float64{-540, -90, 540, 90}, []float64{west, south, east, north})
}
