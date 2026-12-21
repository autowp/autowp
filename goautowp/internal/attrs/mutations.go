package attrs

import (
	"context"
	"fmt"
	"slices"

	"github.com/autowp/goautowp/internal/dbtx"
	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
)

type (
	GrantSpec        func(context.Context, *goqu.TxDatabase, int64) (func(), error)
	InvalidateVolume func(context.Context, *goqu.TxDatabase, int64) error
	UserValueChange  struct {
		AttributeID, ItemID int64
		Value               Value
	}
)

func (s *Repository) SetUserValue(ctx context.Context, userID, attributeID, itemID int64, value Value) (bool, error) {
	return s.SetUserValues(ctx, userID, []UserValueChange{{AttributeID: attributeID, ItemID: itemID, Value: value}})
}

func (s *Repository) SetUserValues(ctx context.Context, userID int64, changes []UserValueChange) (bool, error) {
	ids := make([]int64, len(changes))
	for i, change := range changes {
		ids[i] = change.ItemID
	}

	changed := false
	err := s.mutate(ctx, ids, func(writer *Repository) error {
		for _, change := range changes {
			updated, err := writer.setUserValue(ctx, userID, change.AttributeID, change.ItemID, change.Value)
			if err != nil {
				return err
			}

			changed = changed || updated
		}

		return nil
	})

	return changed && err == nil, err
}

func (s *Repository) DeleteUserValue(ctx context.Context, attributeID, itemID, userID int64) error {
	return s.mutate(ctx, []int64{itemID}, func(writer *Repository) error {
		return writer.deleteUserValue(ctx, attributeID, itemID, userID)
	})
}

func (s *Repository) MoveUserValues(ctx context.Context, srcItemID, destItemID int64) error {
	return s.mutate(ctx, []int64{srcItemID, destItemID}, func(writer *Repository) error {
		if srcItemID == destItemID {
			return nil
		}

		return writer.moveValues(ctx, srcItemID, destItemID)
	})
}

func (s *Repository) UpdateActualValuesTx(ctx context.Context, tx *goqu.TxDatabase, itemID int64) error {
	if err := s.loadAttributesTree(ctx); err != nil {
		return err
	}

	return s.writer(tx).UpdateActualValues(ctx, itemID)
}

func (s *Repository) UpdateEngineValuesTx(ctx context.Context, tx *goqu.TxDatabase, itemID int64) error {
	if err := s.loadAttributesTree(ctx); err != nil {
		return err
	}

	writer := s.writer(tx)

	ids, err := writer.getEngineAttributeIDs(ctx)
	if err != nil {
		return err
	}

	for _, id := range ids {
		if err := writer.updateActualValue(ctx, id, itemID); err != nil {
			return err
		}
	}

	return nil
}

func (s *Repository) writer(tx *goqu.TxDatabase) *Repository {
	writer := NewRepository(dbtx.Database(tx), s.i18n, s.itemsRepository, s.picturesRepository,
		s.imageStorage, s.afterUserValueSet, s.afterUserValueChanged)
	writer.tx = tx
	writer.attributes = s.attributes
	writer.attributesTree = s.attributesTree

	return writer
}

func (s *Repository) mutate(ctx context.Context, ids []int64, apply func(*Repository) error) error {
	if len(ids) == 0 {
		return nil
	}

	slices.Sort(ids)

	ids = slices.Compact(ids)
	if ids[0] <= 0 {
		return errInvalidItemID
	}

	if err := s.loadAttributesTree(ctx); err != nil {
		return err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin attribute changes: %w", err)
	}

	defer func() { _ = tx.Rollback() }()
	// Lock even when no value exists yet. Moves and edits take the same locks in ID order.
	var locked []int64

	err = tx.From(schema.ItemTable).Select(schema.ItemTableIDCol).Where(schema.ItemTableIDCol.In(ids)).
		Order(schema.ItemTableIDCol.Asc()).ForNoKeyUpdate(goqu.Wait).ScanValsContext(ctx, &locked)
	if err != nil {
		return fmt.Errorf("lock items: %w", err)
	}

	if len(locked) != len(ids) {
		for _, id := range ids {
			if _, found := slices.BinarySearch(locked, id); !found {
				return fmt.Errorf("%w: %d", items.ErrItemNotFound, id)
			}
		}
	}

	writer := s.writer(tx)
	if err := apply(writer); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit attribute changes: %w", err)
	}

	for _, notify := range writer.notifications {
		notify()
	}

	return nil
}

func (s *Repository) recordContribution(ctx context.Context, userID int64) error {
	if s.afterUserValueChanged != nil {
		if err := s.afterUserValueChanged(ctx, s.tx, userID); err != nil {
			return fmt.Errorf("invalidate specs volume: %w", err)
		}
	}

	if s.afterUserValueSet != nil {
		notify, err := s.afterUserValueSet(ctx, s.tx, userID)
		if err != nil {
			return fmt.Errorf("award spec: %w", err)
		}

		if notify != nil {
			s.notifications = append(s.notifications, notify)
		}
	}

	return nil
}

func (s *Repository) moveValues(ctx context.Context, src, dest int64) error {
	var attributes []int64

	err := s.db.From(schema.AttrsUserValuesTable).Select(schema.AttrsUserValuesTableAttributeIDCol).Distinct().
		Where(schema.AttrsUserValuesTableItemIDCol.Eq(src)).
		Order(schema.AttrsUserValuesTableAttributeIDCol.Asc()).ScanValsContext(ctx, &attributes)
	if err != nil {
		return fmt.Errorf("load attributes to move: %w", err)
	}

	for _, table := range []exp.IdentifierExpression{
		schema.AttrsUserValuesTable, schema.AttrsUserValuesFloatTable,
		schema.AttrsUserValuesIntTable, schema.AttrsUserValuesStringTable, schema.AttrsUserValuesListTable,
	} {
		const col = schema.AttrsUserValuesTableItemIDColName

		_, err = s.db.Update(table).
			Set(goqu.Record{col: dest}).
			Where(table.Col(col).Eq(src)).
			Executor().
			ExecContext(ctx)
		if err != nil {
			return fmt.Errorf("move attribute values: %w", err)
		}
	}

	for _, id := range attributes {
		for _, itemID := range []int64{src, dest} {
			if err := s.updateActualValue(ctx, id, itemID); err != nil {
				return err
			}
		}
	}

	return nil
}
