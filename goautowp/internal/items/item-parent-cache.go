package items

import (
	"context"
	"fmt"

	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
)

type ItemParentCacheRepository struct {
	db *goqu.Database
}

func NewItemParentCacheRepository(db *goqu.Database) *ItemParentCacheRepository {
	return &ItemParentCacheRepository{db: db}
}

func (s *ItemParentCacheRepository) RebuildCache(ctx context.Context, itemID int64) (int64, error) {
	parentInfos, err := s.collectParentInfo(ctx, itemID, 1, make(map[int64]bool))
	if err != nil {
		return 0, err
	}

	parentInfos[itemID] = parentInfo{
		Diff:   0,
		Tuning: false,
		Sport:  false,
		Design: false,
	}

	var (
		updates int64
		records = make([]goqu.Record, len(parentInfos))
		idx     = 0
	)

	for parentID, info := range parentInfos {
		records[idx] = goqu.Record{
			schema.ItemParentCacheTableItemIDColName:   itemID,
			schema.ItemParentCacheTableParentIDColName: parentID,
			schema.ItemParentCacheTableDiffColName:     info.Diff,
			schema.ItemParentCacheTableTuningColName:   info.Tuning,
			schema.ItemParentCacheTableSportColName:    info.Sport,
			schema.ItemParentCacheTableDesignColName:   info.Design,
		}
		idx++
	}

	result, err := s.db.Insert(schema.ItemParentCacheTable).
		Rows(records).
		OnConflict(
			goqu.DoUpdate(schema.ItemParentCacheTableItemIDColName+","+schema.ItemParentCacheTableParentIDColName,
				goqu.Record{
					schema.ItemParentCacheTableDiffColName:   schema.Excluded(schema.ItemParentCacheTableDiffColName),
					schema.ItemParentCacheTableTuningColName: schema.Excluded(schema.ItemParentCacheTableTuningColName),
					schema.ItemParentCacheTableSportColName:  schema.Excluded(schema.ItemParentCacheTableSportColName),
					schema.ItemParentCacheTableDesignColName: schema.Excluded(schema.ItemParentCacheTableDesignColName),
				},
			),
		).
		Executor().ExecContext(ctx)
	if err != nil {
		return 0, fmt.Errorf("items.RebuildCache: execute statement: %w", err)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("items.RebuildCache: read affected row count: %w", err)
	}

	updates += affected

	keys := make([]int64, len(parentInfos))

	i := 0

	for k := range parentInfos {
		keys[i] = k
		i++
	}

	_, err = s.db.Delete(schema.ItemParentCacheTable).Where(
		schema.ItemParentCacheTableItemIDCol.Eq(itemID),
		schema.ItemParentCacheTableParentIDCol.NotIn(keys),
	).Executor().ExecContext(ctx)
	if err != nil {
		return 0, fmt.Errorf("items.RebuildCache: execute statement: %w", err)
	}

	childs, err := s.getChildItemsIDs(ctx, itemID)
	if err != nil {
		return 0, err
	}

	for _, child := range childs {
		affected, err = s.RebuildCache(ctx, child)
		if err != nil {
			return 0, err
		}

		updates += affected
	}

	return updates, nil
}

func (s *ItemParentCacheRepository) collectParentInfo(
	ctx context.Context,
	id, diff int64, path map[int64]bool,
) (map[int64]parentInfo, error) {
	if path[id] {
		return nil, ErrItemParentCycle
	}

	path[id] = true
	defer delete(path, id)

	parents := make([]schema.ItemParentRow, 0)

	err := s.db.Select(schema.ItemParentTableParentIDCol, schema.ItemParentTableTypeCol).
		From(schema.ItemParentTable).
		Where(schema.ItemParentTableItemIDCol.Eq(id)).
		ScanStructsContext(ctx, &parents)
	if err != nil {
		return nil, fmt.Errorf("items.collectParentInfo: scan rows: %w", err)
	}

	result := make(map[int64]parentInfo, 0)

	// Finish reading before descending so each ancestor does not hold a pool connection.
	for _, parent := range parents {
		parentID := parent.ParentID
		typeID := parent.Type

		isTuning := typeID == schema.ItemParentTypeTuning
		isSport := typeID == schema.ItemParentTypeSport
		isDesign := typeID == schema.ItemParentTypeDesign
		mergeParent(result, parentID, parentInfo{Diff: diff, Tuning: isTuning, Sport: isSport, Design: isDesign})

		parentInfos, err := s.collectParentInfo(ctx, parentID, diff+1, path)
		if err != nil {
			return nil, err
		}

		for pid, info := range parentInfos {
			info.Tuning = info.Tuning || isTuning
			info.Sport = info.Sport || isSport
			info.Design = info.Design || isDesign
			mergeParent(result, pid, info)
		}
	}

	return result, nil
}

func (s *ItemParentCacheRepository) getChildItemsIDs(ctx context.Context, parentID int64) ([]int64, error) {
	vals := make([]int64, 0)

	err := s.db.Select(schema.ItemParentTableItemIDCol).
		From(schema.ItemParentTable).
		Where(schema.ItemParentTableParentIDCol.Eq(parentID)).
		Executor().ScanValsContext(ctx, &vals)
	if err != nil {
		return nil, fmt.Errorf("items.getChildItemsIDs: scan rows: %w", err)
	}

	return vals, nil
}

// Keep the shortest distance and combine flags across equally short paths.
func mergeParent(result map[int64]parentInfo, id int64, info parentInfo) {
	current, found := result[id]
	if found && current.Diff < info.Diff {
		return
	}

	if found && current.Diff == info.Diff {
		info.Tuning = info.Tuning || current.Tuning
		info.Sport = info.Sport || current.Sport
		info.Design = info.Design || current.Design
	}

	result[id] = info
}
