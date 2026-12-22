package items

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestVehicleGroupsExcludeAncestorsInAnyOrder(t *testing.T) {
	t.Parallel()

	parents := map[int64][]int64{2: {1}, 3: {1, 2}, 4: {1, 2}, 6: {5}}

	for _, ids := range [][]int64{{1, 2, 3, 4, 5, 6}, {6, 5, 4, 3, 2, 1}, {3, 1, 6, 2, 5, 4, 3}} {
		original := slices.Clone(ids)
		require.ElementsMatch(t, []int64{2, 6}, groupEngineVehicles(ids, parents, 2))
		require.ElementsMatch(t, []int64{3, 4, 6}, groupEngineVehicles(ids, parents, 3))
		require.Equal(t, original, ids)
	}
}
