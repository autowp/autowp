package items

import (
	"context"
	"database/sql"
	"fmt"
	"slices"

	"github.com/autowp/goautowp/internal/dbtx"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
)

func (s *Repository) ItemVehicleTypes(
	ctx context.Context,
	itemID, vehicleTypeID int64,
) ([]schema.ItemVehicleTypeRow, error) {
	sqSelect := s.db.Select(schema.ItemVehicleTypeTableItemIDCol, schema.ItemVehicleTypeTableVehicleTypeIDCol).
		From(schema.ItemVehicleTypeTable).
		Where(schema.ItemVehicleTypeTableInheritedCol.IsFalse())
	if itemID != 0 {
		sqSelect = sqSelect.Where(schema.ItemVehicleTypeTableItemIDCol.Eq(itemID))
	}

	if vehicleTypeID != 0 {
		sqSelect = sqSelect.Where(schema.ItemVehicleTypeTableVehicleTypeIDCol.Eq(vehicleTypeID))
	}

	rows := make([]schema.ItemVehicleTypeRow, 0)
	err := sqSelect.ScanStructsContext(ctx, &rows)

	return rows, errutil.Wrap(err, "items.ItemVehicleTypes: scan rows")
}

func (s *Repository) ItemVehicleType(
	ctx context.Context,
	itemID, vehicleTypeID int64,
) (*schema.ItemVehicleTypeRow, error) {
	var row schema.ItemVehicleTypeRow

	found, err := s.db.Select(schema.ItemVehicleTypeTableItemIDCol, schema.ItemVehicleTypeTableVehicleTypeIDCol).
		From(schema.ItemVehicleTypeTable).
		Where(
			schema.ItemVehicleTypeTableInheritedCol.IsFalse(),
			schema.ItemVehicleTypeTableItemIDCol.Eq(itemID),
			schema.ItemVehicleTypeTableVehicleTypeIDCol.Eq(vehicleTypeID),
		).ScanStructContext(ctx, &row)
	if err != nil {
		return nil, fmt.Errorf("items.ItemVehicleType: scan result: %w", err)
	}

	if !found {
		return nil, sql.ErrNoRows
	}

	return &row, nil
}

func (s *Repository) AddItemVehicleType(ctx context.Context, itemID, vehicleTypeID int64) error {
	return s.updateItemVehicleTypes(ctx, itemID, func(ctx context.Context, tx *goqu.TxDatabase) (bool, error) {
		var locked int64

		found, err := tx.From(schema.ItemTable).
			Select(schema.VehicleTypeTableIDCol).
			Join(schema.VehicleTypeTable, goqu.On(schema.VehicleTypeTableIDCol.Eq(vehicleTypeID))).
			Where(schema.ItemTableIDCol.Eq(itemID),
				schema.ItemTableItemTypeIDCol.In(schema.ItemTableItemTypeIDVehicle, schema.ItemTableItemTypeIDTwins)).
			ForKeyShare(goqu.Wait, schema.VehicleTypeTable).ScanValContext(ctx, &locked)
		if err != nil {
			return false, fmt.Errorf("validate vehicle type: %w", err)
		}

		if !found {
			return false, ErrItemNotFound
		}

		res, err := tx.Insert(schema.ItemVehicleTypeTable).Rows(goqu.Record{
			schema.ItemVehicleTypeTableItemIDColName:        itemID,
			schema.ItemVehicleTypeTableVehicleTypeIDColName: vehicleTypeID,
			schema.ItemVehicleTypeTableInheritedColName:     false,
		}).OnConflict(goqu.DoUpdate(
			schema.ItemVehicleTypeTableItemIDColName+","+schema.ItemVehicleTypeTableVehicleTypeIDColName,
			goqu.Record{schema.ItemVehicleTypeTableInheritedColName: false},
		).Where(schema.ItemVehicleTypeTableInheritedCol.IsTrue())).Executor().ExecContext(ctx)
		if err != nil {
			return false, fmt.Errorf("items.AddItemVehicleType: execute statement: %w", err)
		}

		count, err := res.RowsAffected()

		return count > 0, errutil.Wrap(err, "items.AddItemVehicleType: read affected row count")
	})
}

func (s *Repository) RemoveItemVehicleType(ctx context.Context, itemID, vehicleTypeID int64) error {
	return s.updateItemVehicleTypes(ctx, itemID, func(ctx context.Context, tx *goqu.TxDatabase) (bool, error) {
		res, err := tx.Delete(schema.ItemVehicleTypeTable).Where(
			schema.ItemVehicleTypeTableItemIDCol.Eq(itemID),
			schema.ItemVehicleTypeTableVehicleTypeIDCol.Eq(vehicleTypeID),
			schema.ItemVehicleTypeTableInheritedCol.IsFalse(),
		).Executor().ExecContext(ctx)
		if err != nil {
			return false, fmt.Errorf("items.RemoveItemVehicleType: execute statement: %w", err)
		}

		count, err := res.RowsAffected()

		return count > 0, errutil.Wrap(err, "items.RemoveItemVehicleType: read affected row count")
	})
}

func (s *Repository) RefreshItemVehicleTypeInheritanceFromParents(ctx context.Context, itemID int64) error {
	return s.updateItemVehicleTypes(ctx, itemID, nil)
}

func (s *Repository) updateItemVehicleTypes(
	ctx context.Context,
	itemID int64,
	mutate func(context.Context, *goqu.TxDatabase) (bool, error),
) error {
	err := dbtx.Within(ctx, s.db, func(tx *goqu.TxDatabase) error {
		if err := lockHierarchy(ctx, tx); err != nil {
			return err
		}

		return mutateVehicleSubtree(ctx, tx, itemID, mutate)
	})

	return errutil.Wrap(err, "update vehicle types")
}

func refreshVehicleSubtree(ctx context.Context, tx *goqu.TxDatabase, id int64) error {
	return mutateVehicleSubtree(ctx, tx, id, nil)
}

func mutateVehicleSubtree(
	ctx context.Context,
	tx *goqu.TxDatabase,
	id int64,
	mutate func(context.Context, *goqu.TxDatabase) (bool, error),
) error {
	var locked int64

	found, err := tx.From(schema.ItemTable).Select(schema.ItemTableIDCol).Where(schema.ItemTableIDCol.Eq(id)).
		ForNoKeyUpdate(goqu.Wait).ScanValContext(ctx, &locked)
	if err != nil {
		return fmt.Errorf("lock vehicle: %w", err)
	}

	if !found {
		return ErrItemNotFound
	}

	var ownChanged bool
	if mutate != nil {
		ownChanged, err = mutate(ctx, tx)
		if err != nil {
			return err
		}
	}

	changed, err := refreshItemVehicleTypes(ctx, tx, id)
	if err != nil || (!changed && !ownChanged) {
		return err
	}

	var children []int64

	err = tx.From(schema.ItemParentTable).Select(schema.ItemParentTableItemIDCol).
		Where(schema.ItemParentTableParentIDCol.Eq(id)).
		Order(schema.ItemParentTableItemIDCol.Asc()).ScanValsContext(ctx, &children)
	if err != nil {
		return fmt.Errorf("read vehicle children: %w", err)
	}

	for _, child := range children {
		if err := refreshVehicleSubtree(ctx, tx, child); err != nil {
			return err
		}
	}

	return nil
}

func refreshItemVehicleTypes(ctx context.Context, tx *goqu.TxDatabase, itemID int64) (bool, error) {
	ownCount, err := tx.From(schema.ItemVehicleTypeTable).Where(
		schema.ItemVehicleTypeTableItemIDCol.Eq(itemID),
		schema.ItemVehicleTypeTableInheritedCol.IsFalse(),
	).CountContext(ctx)
	if err != nil {
		return false, fmt.Errorf("items.refreshItemVehicleTypes: count rows: %w", err)
	}

	types := []int64{}
	if ownCount == 0 {
		err = tx.From(schema.ItemVehicleTypeTable).
			Select(schema.ItemVehicleTypeTableVehicleTypeIDCol).Distinct().
			Join(schema.ItemParentTable, goqu.On(
				schema.ItemVehicleTypeTableItemIDCol.Eq(schema.ItemParentTableParentIDCol),
			)).Where(schema.ItemParentTableItemIDCol.Eq(itemID)).ScanValsContext(ctx, &types)
		if err != nil {
			return false, fmt.Errorf("items.refreshItemVehicleTypes: scan rows: %w", err)
		}
	}

	current := []int64{}

	err = tx.From(schema.ItemVehicleTypeTable).Select(schema.ItemVehicleTypeTableVehicleTypeIDCol).Where(
		schema.ItemVehicleTypeTableItemIDCol.Eq(itemID),
		schema.ItemVehicleTypeTableInheritedCol.IsTrue(),
	).ScanValsContext(ctx, &current)
	if err != nil {
		return false, fmt.Errorf("items.refreshItemVehicleTypes: scan rows: %w", err)
	}

	slices.Sort(types)
	slices.Sort(current)

	if slices.Equal(types, current) {
		return false, nil
	}

	_, err = tx.Delete(schema.ItemVehicleTypeTable).Where(
		schema.ItemVehicleTypeTableItemIDCol.Eq(itemID),
		schema.ItemVehicleTypeTableInheritedCol.IsTrue(),
	).Executor().ExecContext(ctx)
	if err != nil {
		return false, fmt.Errorf("items.refreshItemVehicleTypes: execute statement: %w", err)
	}

	if len(types) > 0 {
		rows := make([]goqu.Record, 0, len(types))
		for _, typeID := range types {
			rows = append(rows, goqu.Record{
				schema.ItemVehicleTypeTableItemIDColName:        itemID,
				schema.ItemVehicleTypeTableVehicleTypeIDColName: typeID,
				schema.ItemVehicleTypeTableInheritedColName:     true,
			})
		}

		_, err = tx.Insert(schema.ItemVehicleTypeTable).Rows(rows).OnConflict(goqu.DoNothing()).
			Executor().ExecContext(ctx)
		if err != nil {
			return false, fmt.Errorf("items.refreshItemVehicleTypes: execute statement: %w", err)
		}
	}

	return true, nil
}

// ReplaceVehicleTypes runs under WithHierarchyEdit and propagates the final set once.
func (s *Edit) ReplaceVehicleTypes(ctx context.Context, id int64, ids []int64) error {
	err := mutateVehicleSubtree(ctx, s.tx, id, func(ctx context.Context, tx *goqu.TxDatabase) (bool, error) {
		if len(ids) > 0 {
			if err := assignVehicleTypes(ctx, tx, id, ids); err != nil {
				return false, err
			}
		}

		remove := tx.Delete(schema.ItemVehicleTypeTable).Where(
			schema.ItemVehicleTypeTableItemIDCol.Eq(id),
			schema.ItemVehicleTypeTableInheritedCol.IsFalse(),
		)
		if len(ids) > 0 {
			remove = remove.Where(schema.ItemVehicleTypeTableVehicleTypeIDCol.NotIn(ids))
		}

		if _, err := remove.Executor().ExecContext(ctx); err != nil {
			return false, fmt.Errorf("remove obsolete vehicle types: %w", err)
		}

		return true, nil
	})

	return errutil.Wrap(err, "replace vehicle types")
}

func assignVehicleTypes(ctx context.Context, tx *goqu.TxDatabase, itemID int64, ids []int64) error {
	var locked []int64

	err := tx.From(schema.VehicleTypeTable).Select(schema.VehicleTypeTableIDCol).
		Where(schema.VehicleTypeTableIDCol.In(ids)).Order(schema.VehicleTypeTableIDCol.Asc()).
		ForKeyShare(goqu.Wait).ScanValsContext(ctx, &locked)
	if err != nil {
		return fmt.Errorf("lock vehicle types: %w", err)
	}

	if len(locked) != len(ids) {
		return ErrItemNotFound
	}

	rows := make([]goqu.Record, 0, len(ids))
	for _, id := range ids {
		rows = append(rows, goqu.Record{
			schema.ItemVehicleTypeTableItemIDColName:        itemID,
			schema.ItemVehicleTypeTableVehicleTypeIDColName: id,
			schema.ItemVehicleTypeTableInheritedColName:     false,
		})
	}

	_, err = tx.Insert(schema.ItemVehicleTypeTable).Rows(rows).OnConflict(goqu.DoUpdate(
		schema.ItemVehicleTypeTableItemIDColName+","+schema.ItemVehicleTypeTableVehicleTypeIDColName,
		goqu.Record{schema.ItemVehicleTypeTableInheritedColName: false},
	).Where(schema.ItemVehicleTypeTableInheritedCol.IsTrue())).Executor().ExecContext(ctx)

	return errutil.Wrap(err, "assign vehicle types")
}
