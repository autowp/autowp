package items

import (
	"context"
	"fmt"
	"slices"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
)

func (s *Repository) EngineVehiclesGroupsBatch(
	ctx context.Context, engineIDs []int64, groupJoinLimit int,
) (map[int64][]int64, error) {
	result := make(map[int64][]int64, len(engineIDs))
	if len(engineIDs) == 0 {
		return result, nil
	}

	vehicles, err := s.engineVehiclesForGroups(ctx, engineIDs)
	if err != nil {
		return nil, err
	}

	byEngine := make(map[int64][]int64, len(engineIDs))

	vehicleIDs := make([]int64, 0, len(vehicles))
	for _, row := range vehicles {
		byEngine[row.EngineID] = append(byEngine[row.EngineID], row.ID)
		vehicleIDs = append(vehicleIDs, row.ID)
	}

	if len(vehicleIDs) == 0 {
		return result, nil
	}

	var edges []struct {
		ItemID   int64 `db:"item_id"`
		ParentID int64 `db:"parent_id"`
	}

	err = s.db.Select(schema.ItemParentCacheTableItemIDCol, schema.ItemParentCacheTableParentIDCol).
		From(schema.ItemParentCacheTable).
		Join(schema.ItemTable, goqu.On(schema.ItemParentCacheTableParentIDCol.Eq(schema.ItemTableIDCol))).
		Where(schema.ItemTableItemTypeIDCol.Eq(schema.ItemTableItemTypeIDVehicle),
			schema.ItemParentCacheTableItemIDCol.In(vehicleIDs),
			schema.ItemParentCacheTableItemIDCol.Neq(schema.ItemParentCacheTableParentIDCol)).
		Order(schema.ItemParentCacheTableDiffCol.Desc(), schema.ItemParentCacheTableParentIDCol.Asc()).
		ScanStructsContext(ctx, &edges)
	if err != nil {
		return nil, fmt.Errorf("items.EngineVehiclesGroupsBatch: scan rows: %w", err)
	}

	parents := make(map[int64][]int64)
	for _, edge := range edges {
		parents[edge.ItemID] = append(parents[edge.ItemID], edge.ParentID)
	}

	for _, id := range engineIDs {
		if _, ok := result[id]; !ok {
			result[id] = groupEngineVehicles(byEngine[id], parents, groupJoinLimit)
		}
	}

	return result, nil
}

type vehicleGroup struct {
	path    []int64
	members []int64
}

func (g vehicleGroup) representative() int64 {
	return g.path[len(g.path)-1]
}

// Exclude selected ancestors before grouping. A parent can appear before or after its children.
func groupVehicles(ids []int64, parents map[int64][]int64, limit int) []vehicleGroup {
	excluded := make(map[int64]bool)

	for _, id := range ids {
		for _, parent := range parents[id] {
			excluded[parent] = true
		}
	}

	leaves := make([]int64, 0, len(ids))
	for _, id := range ids {
		if !excluded[id] {
			leaves = append(leaves, id)
			excluded[id] = true
		}
	}

	groups := make([]vehicleGroup, 0, len(leaves))
	roots := make(map[int64]int)

	for _, id := range leaves {
		path := append(slices.Clone(parents[id]), id)

		root := path[0]
		if len(leaves) <= limit {
			root = id
		}

		if index, exists := roots[root]; exists {
			group := &groups[index]
			group.members = append(group.members, id)
			group.path = commonParents(group.path, path)

			continue
		}

		roots[root] = len(groups)
		groups = append(groups, vehicleGroup{path: path, members: []int64{id}})
	}

	return groups
}

func groupEngineVehicles(ids []int64, parents map[int64][]int64, limit int) []int64 {
	if len(ids) == 0 {
		return nil
	}

	groups := groupVehicles(ids, parents, limit)

	result := make([]int64, 0, len(groups))
	for _, group := range groups {
		result = append(result, group.representative())
	}

	return result
}

func commonParents(left, right []int64) []int64 {
	index := 0
	for index < len(left) && index < len(right) && left[index] == right[index] {
		index++
	}

	return left[:index]
}

func (s *Repository) engineVehiclesForGroups(ctx context.Context, engineIDs []int64) ([]engineGroupVehicle, error) {
	var result []engineGroupVehicle

	err := s.db.From(schema.ItemTable).
		Select(schema.ItemTableIDCol, schema.ItemParentCacheTableParentIDCol.As("engine_id")).
		Join(schema.ItemParentCacheTable, goqu.On(
			schema.ItemTableEngineItemIDCol.Eq(schema.ItemParentCacheTableItemIDCol),
		)).
		Where(schema.ItemParentCacheTableParentIDCol.In(engineIDs)).
		Order(schema.ItemParentCacheTableParentIDCol.Asc(), schema.ItemTableIDCol.Asc()).
		ScanStructsContext(ctx, &result)

	return result, errutil.Wrap(err, "items.engineVehiclesForGroups: scan rows")
}

type engineGroupVehicle struct {
	EngineID int64 `db:"engine_id"`
	ID       int64 `db:"id"`
}
