package items

import (
	"context"
	"fmt"

	"github.com/autowp/goautowp/internal/audit"
	"github.com/autowp/goautowp/internal/compliance"
	"github.com/autowp/goautowp/internal/dbtx"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/textstorage"
	"github.com/autowp/goautowp/internal/util"
	"github.com/doug-martin/goqu/v9"
)

type Editor func(
	context.Context,
	int64,
	func(context.Context, *goqu.TxDatabase, int64) error,
	func(*Edit) error,
) error

type Edit struct {
	*Repository

	previous   schema.ItemRow
	tx         *goqu.TxDatabase
	Compliance *compliance.Repository
}

// WithEdit locks the existing row before reading the previous state for the audit.
// A zero ID denotes creation. All repositories in the callback share one transaction.
func (s *Repository) WithEdit(
	ctx context.Context,
	id int64,
	refresh func(context.Context, *goqu.TxDatabase, int64) error,
	apply func(*Edit) error,
) error {
	return s.withEdit(ctx, id, refresh, apply, false)
}

func (s *Repository) WithHierarchyEdit(
	ctx context.Context,
	id int64,
	refresh func(context.Context, *goqu.TxDatabase, int64) error,
	apply func(*Edit) error,
) error {
	return s.withEdit(ctx, id, refresh, apply, true)
}

func (s *Repository) withEdit(
	ctx context.Context,
	id int64,
	refresh func(context.Context, *goqu.TxDatabase, int64) error,
	apply func(*Edit) error,
	hierarchy bool,
) error {
	err := dbtx.Within(ctx, s.db, func(tx *goqu.TxDatabase) error {
		if hierarchy {
			if err := lockHierarchy(ctx, tx); err != nil {
				return err
			}
		}

		edit := s.edit(tx)
		if id != 0 {
			// Take the table lock before the item lock in the same order as ChangeParent.
			if _, err := tx.ExecContext(
				ctx,
				"LOCK TABLE "+schema.ItemParentTableName+" IN ROW EXCLUSIVE MODE",
			); err != nil {
				return fmt.Errorf("prepare item edit: %w", err)
			}

			found, err := tx.From(schema.ItemTable).
				Select(
					schema.ItemTableIDCol, schema.ItemTableIsConceptCol,
					schema.ItemTableSpecIDCol, schema.ItemTableEngineItemIDCol,
				).
				Where(schema.ItemTableIDCol.Eq(id)).
				ForNoKeyUpdate(goqu.Wait).
				ScanStructContext(ctx, &edit.previous)
			if err != nil {
				return fmt.Errorf("lock item: %w", err)
			}

			if !found {
				return ErrItemNotFound
			}
		}

		if err := apply(edit); err != nil {
			return err
		}

		return refreshChanged(ctx, tx, refresh, edit.engineChanges)
	})

	return errutil.Wrap(err, "edit item")
}

func (s *Edit) Record(ctx context.Context, event audit.Event) error {
	return errutil.Wrap(audit.AddTx(ctx, s.tx, event), "audit item edit")
}

func (s *Edit) CreateItem(
	ctx context.Context,
	row schema.ItemRow,
	name string,
	userID int64,
) (int64, error) {
	var itemID int64

	success, err := s.db.Insert(schema.ItemTable).
		Rows(row).
		Returning(schema.ItemTableIDCol).
		Executor().
		ScanValContext(ctx, &itemID)
	if err != nil {
		return 0, fmt.Errorf("items.CreateItem: scan result: %w", err)
	}

	if !success {
		return 0, errNoRowsReturned
	}

	if len(name) > 0 {
		err = s.setItemLanguageName(ctx, itemID, schema.DefaultLanguageCode, name)
		if err != nil {
			return 0, err
		}
	} else {
		// setItemLanguageName (called above for a non-empty name) already recomputes the cache;
		// for an empty name there's no item_language write to trigger that, so a freshly created
		// item would otherwise have no item_language_cache rows at all until its first edit.
		err = s.recomputeItemLanguageCache(ctx, itemID)
		if err != nil {
			return 0, err
		}
	}

	_, err = s.UpdateOrderCache(ctx, itemID)
	if err != nil {
		return 0, err
	}

	_, err = s.itemParentCache.RebuildCache(ctx, itemID)
	if err != nil {
		return 0, err
	}

	err = refreshVehicleSubtree(ctx, s.tx, itemID)
	if err != nil {
		return 0, err
	}

	err = s.UserItemSubscribe(ctx, itemID, userID)
	if err != nil {
		return 0, err
	}

	if err := s.updateInheritance(ctx, itemID, nil, nil); err != nil {
		return 0, err
	}

	if row.EngineItemID.Valid {
		s.engineChanges = append(s.engineChanges, itemID)
	}

	return itemID, nil
}

func (s *Edit) UpdateItem(
	ctx context.Context,
	row schema.ItemRow,
	name string,
	mask []string,
	userID int64,
) error {
	set := goqu.Record{}
	setField := func(field, column string, value any) {
		if util.Contains(mask, field) {
			set[column] = value
		}
	}

	setField("full_name", schema.ItemTableFullNameColName, row.FullName)
	setField("body", schema.ItemTableBodyColName, row.Body)
	setField("begin_year", schema.ItemTableBeginYearColName, row.BeginYear)
	setField("begin_month", schema.ItemTableBeginMonthColName, row.BeginMonth)
	setField("end_year", schema.ItemTableEndYearColName, row.EndYear)
	setField("end_month", schema.ItemTableEndMonthColName, row.EndMonth)
	setField("today", schema.ItemTableTodayColName, row.Today)
	setField("begin_model_year", schema.ItemTableBeginModelYearColName, row.BeginModelYear)
	setField("end_model_year", schema.ItemTableEndModelYearColName, row.EndModelYear)
	setField("begin_model_year_fraction", schema.ItemTableBeginModelYearFractionColName, row.BeginModelYearFraction)
	setField("end_model_year_fraction", schema.ItemTableEndModelYearFractionColName, row.EndModelYearFraction)
	setField("is_concept", schema.ItemTableIsConceptColName, row.IsConcept)
	setField("is_concept_inherit", schema.ItemTableIsConceptInheritColName, row.IsConceptInherit)
	setField("catname", schema.ItemTableCatnameColName, row.Catname)
	setField("produced", schema.ItemTableProducedColName, row.Produced)
	setField("produced_exactly", schema.ItemTableProducedExactlyColName, row.ProducedExactly)
	setField("is_group", schema.ItemTableIsGroupColName, row.IsGroup)
	setField("spec_inherit", schema.ItemTableSpecInheritColName, row.SpecInherit)
	setField("spec_id", schema.ItemTableSpecIDColName, row.SpecID)
	setField("engine_inherit", schema.ItemTableEngineInheritColName, row.EngineInherit)
	setField("engine_item_id", schema.ItemTableEngineItemIDColName, row.EngineItemID)

	subscribe := len(set) > 0 || util.Contains(mask, itemNameField)

	if len(set) > 0 {
		_, err := s.db.Update(schema.ItemTable).
			Set(set).
			Where(schema.ItemTableIDCol.Eq(row.ID)).
			Executor().ExecContext(ctx)
		if err != nil {
			return fmt.Errorf("items.UpdateItem: execute statement: %w", err)
		}
	}

	if util.Contains(mask, itemNameField) {
		err := s.setItemLanguageName(ctx, row.ID, schema.DefaultLanguageCode, name)
		if err != nil {
			return err
		}
	}

	if affectsInheritance(mask) {
		if err := s.updateInheritance(ctx, row.ID, &s.previous, nil); err != nil {
			return err
		}
	}

	_, err := s.UpdateOrderCache(ctx, row.ID)
	if err != nil {
		return err
	}

	_, err = s.RefreshAutoByVehicle(ctx, row.ID)
	if err != nil {
		return err
	}

	if subscribe {
		err = s.UserItemSubscribe(ctx, row.ID, userID)
		if err != nil {
			return err
		}
	}

	return nil
}

func (s *Edit) UpdateItemLanguage(
	ctx context.Context, itemID int64, lang, name, text, fullText string, userID int64,
) ([]string, error) {
	var row schema.ItemLanguageRow

	success, err := s.db.Select(
		schema.ItemLanguageTableNameCol,
		schema.ItemLanguageTableTextIDCol,
		schema.ItemLanguageTableFullTextIDCol,
	).
		From(schema.ItemLanguageTable).
		Where(
			schema.ItemLanguageTableItemIDCol.Eq(itemID),
			schema.ItemLanguageTableLanguageCol.Eq(lang),
		).ScanStructContext(ctx, &row)
	if err != nil {
		return nil, fmt.Errorf("items.UpdateItemLanguage: scan result: %w", err)
	}

	if !success {
		row = schema.ItemLanguageRow{}
	}

	set := goqu.Record{}

	changes := make([]string, 0)

	oldName := ""
	if row.Name.Valid {
		oldName = row.Name.String
	}

	nameChanged := oldName != name

	if nameChanged {
		set[schema.ItemLanguageTableNameColName] = name

		changes = append(changes, "moder/vehicle/name")
	}

	textChanged := false

	if row.TextID.Valid {
		oldText, err := s.textStorageRepository.Text(ctx, row.TextID.Int32)
		if err != nil {
			return nil, fmt.Errorf("items.UpdateItemLanguage: Text: %w", err)
		}

		textChanged = text != oldText

		err = s.textStorageRepository.SetText(ctx, row.TextID.Int32, text, userID)
		if err != nil {
			return nil, fmt.Errorf("items.UpdateItemLanguage: SetText: %w", err)
		}
	} else if len(text) > 0 {
		textChanged = true

		textID, err := s.textStorageRepository.CreateText(ctx, text, userID)
		if err != nil {
			return nil, fmt.Errorf("items.UpdateItemLanguage: CreateText: %w", err)
		}

		set[schema.ItemLanguageTableTextIDColName] = textID
	}

	if textChanged {
		changes = append(changes, "moder/item/short-description")
	}

	fullTextChanged := false

	if row.FullTextID.Valid {
		oldFullText, err := s.textStorageRepository.Text(ctx, row.FullTextID.Int32)
		if err != nil {
			return nil, fmt.Errorf("items.UpdateItemLanguage: Text: %w", err)
		}

		fullTextChanged = fullText != oldFullText

		err = s.textStorageRepository.SetText(ctx, row.FullTextID.Int32, fullText, userID)
		if err != nil {
			return nil, fmt.Errorf("items.UpdateItemLanguage: SetText: %w", err)
		}
	} else if len(fullText) > 0 {
		fullTextChanged = true

		fullTextID, err := s.textStorageRepository.CreateText(ctx, fullText, userID)
		if err != nil {
			return nil, fmt.Errorf("items.UpdateItemLanguage: CreateText: %w", err)
		}

		set[schema.ItemLanguageTableFullTextIDColName] = fullTextID
	}

	if fullTextChanged {
		changes = append(changes, "moder/item/full-description")
	}

	if len(set) > 0 {
		if err := s.saveItemLanguage(ctx, set, itemID, lang); err != nil {
			return nil, err
		}
	}

	if nameChanged {
		if err := s.refreshLanguageNames(ctx, itemID); err != nil {
			return nil, err
		}
	}

	return changes, nil
}

func (s *Edit) UpdateItemParent(
	ctx context.Context,
	row *schema.ItemParentRow,
	typeID schema.ItemParentType,
	catname string,
) (bool, error) {
	itemID, parentID := row.ItemID, row.ParentID

	isAuto := !row.ManualCatname && row.Catname == catname
	if len(catname) == 0 || catname == "_" || util.Contains(catnameBlacklist, catname) {
		parentRow, err := s.Item(
			ctx,
			&query.ItemListOptions{ItemID: parentID},
			&ItemFields{NameText: true},
		)
		if err != nil {
			return false, err
		}

		itemRow, err := s.Item(
			ctx,
			&query.ItemListOptions{ItemID: itemID},
			&ItemFields{NameText: true},
		)
		if err != nil {
			return false, err
		}

		catname, err = s.extractCatname(ctx, parentRow.ItemRow, itemRow.ItemRow)
		if err != nil {
			return false, err
		}

		isAuto = true
	} else if row.Catname != catname {
		allowed, err := s.isAllowedCatname(ctx, itemID, parentID, catname)
		if err != nil {
			return false, err
		}

		if !allowed {
			return false, ErrParentCatnameTaken
		}
	}

	if row.Type == typeID && row.Catname == catname && row.ManualCatname == !isAuto {
		return false, nil
	}

	res, err := s.db.Update(schema.ItemParentTable).Set(goqu.Record{
		schema.ItemParentTableTypeColName:          typeID,
		schema.ItemParentTableCatnameColName:       catname,
		schema.ItemParentTableManualCatnameColName: !isAuto,
	}).Where(
		schema.ItemParentTableParentIDCol.Eq(parentID),
		schema.ItemParentTableItemIDCol.Eq(itemID),
	).Executor().ExecContext(ctx)
	if err != nil {
		return false, fmt.Errorf("items.UpdateItemParent: execute statement: %w", err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("items.UpdateItemParent: read affected row count: %w", err)
	}

	if affected == 0 {
		return false, ErrItemNotFound
	}

	typeChanged := row.Type != typeID
	row.Type = typeID
	row.Catname = catname
	row.ManualCatname = !isAuto

	if !typeChanged {
		return true, nil
	}

	_, err = s.itemParentCache.RebuildCache(ctx, itemID)

	return true, err
}

func (s *Edit) SetParentName(ctx context.Context, row *schema.ItemParentRow, lang, name string) error {
	return s.itemParentLanguage.setItemParentLanguage(ctx, row.ParentID, row.ItemID, lang, name, false)
}

func (s *Repository) edit(tx *goqu.TxDatabase) *Edit {
	db := dbtx.Database(tx)

	var languages []string
	if s.itemParentLanguage != nil {
		languages = s.itemParentLanguage.contentLanguages
	}

	texts := textstorage.New(db)
	writer := NewRepository(
		db,
		s.mostsMinCarsCount,
		NewItemParentLanguageRepository(db, languages),
		texts,
		s.imageStorage,
	)
	writer.engineChanges = make([]int64, 0)

	return &Edit{Repository: writer, tx: tx, Compliance: compliance.NewRepository(db, texts)}
}

func refreshChanged(
	ctx context.Context,
	tx *goqu.TxDatabase,
	refresh func(context.Context, *goqu.TxDatabase, int64) error,
	ids []int64,
) error {
	if refresh == nil {
		return nil
	}

	for _, id := range util.RemoveDuplicate(ids) {
		if err := refresh(ctx, tx, id); err != nil {
			return fmt.Errorf("refresh inherited values for %d: %w", id, err)
		}
	}

	return nil
}

func affectsInheritance(mask []string) bool {
	for _, field := range mask {
		switch field {
		case "engine_item_id", "engine_inherit", "is_concept", "is_concept_inherit", "spec_id", "spec_inherit":
			return true
		}
	}

	return false
}

func (s *Edit) LanguageStorage() *textstorage.Repository { return s.textStorageRepository }
