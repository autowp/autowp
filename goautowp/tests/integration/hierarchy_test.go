package integration

import (
	"context"
	"testing"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	"github.com/stretchr/testify/require"
)

func hierarchyGroup(t *testing.T, name string) int64 {
	t.Helper()

	return createItem(t, &pb.Item{Name: name, IsGroup: true, ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE})
}

func TestHierarchyCycle(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, err := cnt.ItemsRepository(ctx)
	require.NoError(t, err)
	a, b := hierarchyGroup(t, "Group A"), hierarchyGroup(t, "Group B")
	start := make(chan struct{})
	results := make(chan error, 2)

	for _, pair := range [][2]int64{{a, b}, {b, a}} {
		go func() {
			<-start

			_, err := repo.CreateItemParent(ctx, pair[0], pair[1], schema.ItemParentTypeDefault, "group")
			results <- err
		}()
	}

	close(start)

	first, second := <-results, <-results
	if first == nil {
		first, second = second, first
	}

	require.NoError(t, second)
	require.ErrorContains(t, first, "cycle")
}

func TestHierarchyRollbackAndVehicleTypes(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, err := cnt.ItemsRepository(ctx)
	require.NoError(t, err)
	source, destination := hierarchyGroup(t, "Source"), hierarchyGroup(t, "Destination")
	child, grandchild := hierarchyGroup(t, "Child"), hierarchyGroup(t, "Grandchild")
	require.NoError(t, repo.AddItemVehicleType(ctx, source, 19))
	require.NoError(t, repo.AddItemVehicleType(ctx, destination, 39))
	_, err = repo.CreateItemParent(ctx, child, source, schema.ItemParentTypeDefault, "child")
	require.NoError(t, err)
	_, err = repo.CreateItemParent(ctx, grandchild, child, schema.ItemParentTypeDefault, "grandchild")
	require.NoError(t, err)

	check := func(want int64) {
		t.Helper()

		for _, id := range []int64{child, grandchild} {
			ids, err := repo.VehicleTypeIDs(ctx, id, true)
			require.NoError(t, err)
			require.Equal(t, []int64{want}, ids)
		}
	}
	check(19)

	move := items.ParentChange{ItemID: child, From: source, To: destination}

	work, cancel := context.WithCancel(ctx)
	defer cancel()

	changed, err := repo.ChangeParent(
		work,
		move,
		func(context.Context, *goqu.TxDatabase, int64) error {
			cancel()
			return nil
		},
	)
	require.ErrorIs(t, err, context.Canceled)
	require.False(t, changed)
	check(19)

	changed, err = repo.MoveItemParent(ctx, child, source, destination)
	require.NoError(t, err)
	require.True(t, changed)
	check(39)
}
