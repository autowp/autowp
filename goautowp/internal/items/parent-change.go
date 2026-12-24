package items

import (
	"context"
	"fmt"

	"github.com/autowp/goautowp/internal/audit"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
)

// ParentChange uses a zero From for creation and a zero To for removal.
type ParentChange struct {
	BuildEvent       func(*Repository) (audit.Event, error)
	ItemID, From, To int64
	Type             schema.ItemParentType
	Catname          string
}

func (s *Repository) CreateItemParent(
	ctx context.Context,
	itemID, parentID int64,
	typeID schema.ItemParentType,
	catname string,
) (bool, error) {
	return s.ChangeParent(ctx, ParentChange{ItemID: itemID, To: parentID, Type: typeID, Catname: catname}, nil)
}

func (s *Repository) RemoveItemParent(ctx context.Context, itemID, parentID int64) error {
	_, err := s.ChangeParent(ctx, ParentChange{ItemID: itemID, From: parentID}, nil)

	return err
}

func (s *Repository) MoveItemParent(ctx context.Context, itemID, parentID, newParentID int64) (bool, error) {
	if newParentID <= 0 || parentID <= 0 {
		return false, ErrItemNotFound
	}

	return s.ChangeParent(ctx, ParentChange{ItemID: itemID, From: parentID, To: newParentID}, nil)
}

// ChangeParent serializes graph writes before reading ancestors. Locking only
// the two endpoints would miss cycles created by simultaneous disjoint edits.
func (s *Repository) ChangeParent(
	ctx context.Context,
	change ParentChange,
	refresh func(context.Context, *goqu.TxDatabase, int64) error,
) (bool, error) {
	if change.ItemID <= 0 || change.From < 0 || change.To < 0 || change.From == 0 && change.To == 0 {
		return false, ErrItemNotFound
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin hierarchy change: %w", err)
	}

	defer func() { _ = tx.Rollback() }()

	if err := lockHierarchy(ctx, tx); err != nil {
		return false, err
	}

	changed, err := s.edit(tx).ChangeParentTx(ctx, change, refresh)
	if err != nil || !changed {
		return false, err
	}

	if err := ctx.Err(); err != nil {
		return false, fmt.Errorf("before hierarchy commit: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit hierarchy change: %w", err)
	}

	return true, nil
}

// LockHierarchy serializes a compound creation before any item rows are locked.
func (s *Edit) LockHierarchy(ctx context.Context) error {
	return lockHierarchy(ctx, s.tx)
}

// ChangeParentTx applies a hierarchy change under the caller's hierarchy lock.
func (s *Edit) ChangeParentTx(ctx context.Context, change ParentChange,
	refresh func(context.Context, *goqu.TxDatabase, int64) error,
) (bool, error) {
	tx := s.tx
	writer := s.edit(tx).Repository

	changed, err := writer.applyParentChange(ctx, change)
	if err != nil || !changed {
		return false, err
	}

	if _, err := writer.itemParentCache.RebuildCache(ctx, change.ItemID); err != nil {
		return false, err
	}

	if err := writer.updateInheritance(ctx, change.ItemID, nil, nil); err != nil {
		return false, err
	}

	if err := refreshVehicleSubtree(ctx, tx, change.ItemID); err != nil {
		return false, err
	}

	if err := refreshChanged(ctx, tx, refresh, append([]int64{change.ItemID}, writer.engineChanges...)); err != nil {
		return false, err
	}

	if change.BuildEvent != nil {
		event, err := change.BuildEvent(writer)
		if err != nil {
			return false, fmt.Errorf("build hierarchy event: %w", err)
		}

		if err := audit.AddTx(ctx, tx, event); err != nil {
			return false, fmt.Errorf("record hierarchy change: %w", err)
		}
	}

	return true, nil
}

func (s *Repository) applyParentChange(ctx context.Context, change ParentChange) (bool, error) {
	switch {
	case change.From == 0:
		return s.createItemParent(ctx, change.ItemID, change.To, change.Type, change.Catname)
	case change.To == 0:
		return s.removeItemParent(ctx, change.ItemID, change.From)
	default:
		return s.moveItemParent(ctx, change.ItemID, change.From, change.To)
	}
}

func (s *Repository) hasParent(ctx context.Context, itemID, parentID int64) (bool, error) {
	var exists bool

	_, err := s.db.Select(goqu.V(true)).From(schema.ItemParentTable).Where(
		schema.ItemParentTableItemIDCol.Eq(itemID),
		schema.ItemParentTableParentIDCol.Eq(parentID),
	).ScanValContext(ctx, &exists)

	return exists, errutil.Wrap(err, "check parent relation")
}

func (s *Repository) createItemParent(
	ctx context.Context, itemID, parentID int64, typeID schema.ItemParentType, catname string,
) (bool, error) {
	if itemID == parentID {
		return false, ErrSelfParent
	}

	exists, err := s.hasParent(ctx, itemID, parentID)
	if err != nil || exists {
		return false, err
	}

	parentRow, err := s.Item(ctx, &query.ItemListOptions{ItemID: parentID}, nil)
	if err != nil {
		return false, err
	}

	itemRow, err := s.Item(ctx, &query.ItemListOptions{ItemID: itemID}, nil)
	if err != nil {
		return false, err
	}

	if !parentRow.IsGroup {
		return false, ErrGroupRequired
	}

	if !s.isAllowedCombination(itemRow.ItemTypeID, parentRow.ItemTypeID) {
		return false, fmt.Errorf(
			"%w: %d/%d",
			ErrInvalidItemParentCombination,
			itemRow.ItemTypeID,
			parentRow.ItemTypeID,
		)
	}

	if catname != "" && catname != "_" {
		allowed, err := s.isAllowedCatname(ctx, itemID, parentID, catname)
		if err != nil {
			return false, err
		}

		if !allowed {
			return false, ErrParentCatnameTaken
		}
	}

	manualCatname := len(catname) > 0 && catname != "_"

	if !manualCatname {
		catname, err = s.extractCatname(ctx, parentRow.ItemRow, itemRow.ItemRow)
		if err != nil {
			return false, err
		}

		if len(catname) == 0 {
			return false, errFailedToCreateItemParentCatname
		}
	}

	if err := s.checkParentCycle(ctx, itemID, parentID); err != nil {
		return false, err
	}

	_, err = s.db.Insert(schema.ItemParentTable).Rows(goqu.Record{
		schema.ItemParentTableParentIDColName:      parentID,
		schema.ItemParentTableItemIDColName:        itemID,
		schema.ItemParentTableTypeColName:          typeID,
		schema.ItemParentTableCatnameColName:       catname,
		schema.ItemParentTableManualCatnameColName: manualCatname,
		schema.ItemParentTableTimestampColName:     goqu.Func("NOW"),
	}).Executor().ExecContext(ctx)
	if err != nil {
		return false, fmt.Errorf("items.CreateItemParent: execute statement: %w", err)
	}

	err = s.itemParentLanguage.AfterItemParentCreated(ctx, parentRow, itemRow)
	if err != nil {
		return false, err
	}

	return true, nil
}

func (s *Repository) removeItemParent(ctx context.Context, itemID, parentID int64) (bool, error) {
	res, err := s.db.Delete(schema.ItemParentTable).Where(
		schema.ItemParentTableItemIDCol.Eq(itemID),
		schema.ItemParentTableParentIDCol.Eq(parentID),
	).Executor().ExecContext(ctx)
	if err != nil {
		return false, fmt.Errorf("items.RemoveItemParent: execute statement: %w", err)
	}

	affectedItemParentRows, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("items.RemoveItemParent: read affected row count: %w", err)
	}

	res, err = s.db.Delete(schema.ItemParentLanguageTable).Where(
		schema.ItemParentLanguageTableItemIDCol.Eq(itemID),
		schema.ItemParentLanguageTableParentIDCol.Eq(parentID),
	).Executor().ExecContext(ctx)
	if err != nil {
		return false, fmt.Errorf("items.RemoveItemParent: execute statement: %w", err)
	}

	affectedItemParentLanguageRows, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("items.RemoveItemParent: read affected row count: %w", err)
	}

	return affectedItemParentRows > 0 || affectedItemParentLanguageRows > 0, nil
}

func (s *Repository) moveItemParent(
	ctx context.Context,
	itemID, parentID, newParentID int64,
) (bool, error) {
	var links []schema.ItemParentRow

	err := s.db.From(schema.ItemParentTable).
		Select(schema.ItemParentTableParentIDCol, schema.ItemParentTableCatnameCol).
		Where(schema.ItemParentTableItemIDCol.Eq(itemID), schema.ItemParentTableParentIDCol.In(parentID, newParentID)).
		ScanStructsContext(ctx, &links)
	if err != nil {
		return false, fmt.Errorf("read parent paths: %w", err)
	}

	paths := make(map[int64]string, len(links))
	for _, link := range links {
		paths[link.ParentID] = link.Catname
	}

	oldCatname, source := paths[parentID]

	_, dest := paths[newParentID]
	if !source && !dest {
		return false, ErrParentMissing
	}

	if !source || parentID == newParentID {
		return false, nil
	}

	if dest {
		return false, ErrParentExists
	}

	itemRow, err := s.Item(ctx, &query.ItemListOptions{ItemID: itemID}, nil)
	if err != nil {
		return false, err
	}

	newParentRow, err := s.Item(ctx, &query.ItemListOptions{ItemID: newParentID}, nil)
	if err != nil {
		return false, err
	}

	if !newParentRow.IsGroup {
		return false, ErrGroupRequired
	}

	if !s.isAllowedCombination(itemRow.ItemTypeID, newParentRow.ItemTypeID) {
		return false, fmt.Errorf(
			"%w: %d/%d",
			ErrInvalidItemParentCombination,
			itemRow.ItemTypeID,
			newParentRow.ItemTypeID,
		)
	}

	if err := s.checkParentCycle(ctx, itemID, newParentID); err != nil {
		return false, err
	}

	return s.moveParentRows(ctx, itemID, parentID, newParentID, oldCatname)
}

func (s *Repository) moveParentRows(
	ctx context.Context,
	itemID, parentID, newParentID int64,
	oldCatname string,
) (bool, error) {
	catname, err := s.availableCatname(ctx, itemID, newParentID, oldCatname)
	if err != nil {
		return false, err
	}

	res, err := s.db.Update(schema.ItemParentTable).Set(goqu.Record{
		schema.ItemParentTableCatnameColName:  catname,
		schema.ItemParentTableParentIDColName: newParentID,
	}).Where(
		schema.ItemParentTableItemIDCol.Eq(itemID),
		schema.ItemParentTableParentIDCol.Eq(parentID),
	).Executor().ExecContext(ctx)
	if err != nil {
		return false, fmt.Errorf("items.MoveItemParent: execute statement: %w", err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("items.MoveItemParent: read affected row count: %w", err)
	}

	if affected <= 0 {
		return false, nil
	}

	_, err = s.db.Update(schema.ItemParentLanguageTable).Set(goqu.Record{
		schema.ItemParentLanguageTableParentIDColName: newParentID,
	}).Where(
		schema.ItemParentLanguageTableItemIDCol.Eq(itemID),
		schema.ItemParentLanguageTableParentIDCol.Eq(parentID),
	).Executor().ExecContext(ctx)
	if err != nil {
		return false, fmt.Errorf("items.MoveItemParent: execute statement: %w", err)
	}

	_, err = s.refreshAuto(ctx, newParentID, itemID)
	if err != nil {
		return false, err
	}

	return true, nil
}

func lockHierarchy(ctx context.Context, tx *goqu.TxDatabase) error {
	if _, err := tx.ExecContext(
		ctx,
		"LOCK TABLE "+schema.ItemParentTableName+" IN SHARE ROW EXCLUSIVE MODE",
	); err != nil {
		return fmt.Errorf("lock hierarchy: %w", err)
	}

	return nil
}
