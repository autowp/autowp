package textstorage

import (
	"context"
	"errors"
	"fmt"

	"github.com/autowp/goautowp/internal/dbtx"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/util"
	"github.com/doug-martin/goqu/v9"
)

var (
	ErrTextNotFound   = errors.New("text not found")
	errNoRowsReturned = errors.New("no rows returned")
)

// Repository Main Object.
type Repository struct {
	db *goqu.Database
}

// New constructor.
func New(db *goqu.Database) *Repository {
	return &Repository{
		db: db,
	}
}

func (s *Repository) Text(ctx context.Context, id int32) (string, error) {
	sqlSelect := s.db.From(schema.TextstorageTextTable).
		Select(schema.TextstorageTextTableTextCol).
		Where(schema.TextstorageTextTableIDCol.Eq(id))

	result := ""

	success, err := sqlSelect.Executor().ScanValContext(ctx, &result)
	if err != nil {
		return "", fmt.Errorf("textstorage.Text: scan result: %w", err)
	}

	if !success {
		return "", fmt.Errorf("%w: `%v`", ErrTextNotFound, id)
	}

	return result, nil
}

func (s *Repository) FirstText(ctx context.Context, ids []int32) (string, error) {
	if len(ids) == 0 {
		return "", nil
	}

	result := ""

	iIDs := make([]any, len(ids))

	// Loop and assign
	for i, v := range ids {
		iIDs[i] = v
	}

	success, err := s.db.From(schema.TextstorageTextTable).
		Select(schema.TextstorageTextTableTextCol).
		Where(
			schema.TextstorageTextTableIDCol.In(ids),
			goqu.Func("length", schema.TextstorageTextTableTextCol).Gt(0),
		).
		Order(goqu.Func(
			"array_position",
			goqu.L("ARRAY["+util.RepeatWithDelim("?", ",", len(iIDs))+"]::integer[]", iIDs...),
			schema.TextstorageTextTableIDCol,
		).Asc()).
		Limit(1).
		ScanValContext(ctx, &result)
	if err != nil {
		return "", fmt.Errorf("textstorage.FirstText: scan result: %w", err)
	}

	if !success {
		return "", fmt.Errorf("%w: `%v`", ErrTextNotFound, ids)
	}

	return result, nil
}

func (s *Repository) CreateText(ctx context.Context, text string, userID int64) (int32, error) {
	var id int32

	err := dbtx.Within(ctx, s.db, func(tx *goqu.TxDatabase) error {
		success, err := tx.Insert(schema.TextstorageTextTable).Rows(goqu.Record{
			schema.TextstorageTextTableRevisionColName:    0,
			schema.TextstorageTextTableTextColName:        "",
			schema.TextstorageTextTableLastUpdatedColName: goqu.Func("NOW"),
		}).Returning(schema.TextstorageTextTableIDCol).Executor().ScanValContext(ctx, &id)
		if err != nil {
			return fmt.Errorf("textstorage.CreateText: scan result: %w", err)
		}

		if !success {
			return errNoRowsReturned
		}

		return New(dbtx.Database(tx)).setText(ctx, id, text, userID)
	})
	if err != nil {
		return 0, errutil.Wrap(err, "create text")
	}

	return id, nil
}

func (s *Repository) SetText(ctx context.Context, textID int32, text string, userID int64) error {
	err := dbtx.Within(ctx, s.db, func(tx *goqu.TxDatabase) error {
		return New(dbtx.Database(tx)).setText(ctx, textID, text, userID)
	})

	return errutil.Wrap(err, "save text and revision")
}

func (s *Repository) TextUserIDs(ctx context.Context, textID int32) ([]int64, error) {
	userIDs := make([]int64, 0)

	err := s.db.Select(schema.TextstorageRevisionTableUserIDCol).Distinct().
		From(schema.TextstorageRevisionTable).
		Where(
			schema.TextstorageRevisionTableUserIDCol.IsNotNull(),
			schema.TextstorageRevisionTableTextIDCol.Eq(textID),
		).ScanValsContext(ctx, &userIDs)

	return userIDs, errutil.Wrap(err, "textstorage.TextUserIDs: scan rows")
}

func (s *Repository) setText(ctx context.Context, textID int32, text string, userID int64) error {
	res, err := s.db.Update(schema.TextstorageTextTable).
		Set(goqu.Record{
			schema.TextstorageTextTableRevisionColName: goqu.L(
				"? + 1", goqu.C(schema.TextstorageTextTableRevisionColName)),
			schema.TextstorageTextTableTextColName:        text,
			schema.TextstorageTextTableLastUpdatedColName: goqu.Func("NOW"),
		}).
		Where(
			schema.TextstorageTextTableIDCol.Eq(textID),
			schema.TextstorageTextTableTextCol.Neq(text),
		).
		Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("textstorage.SetText: execute statement: %w", err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("textstorage.SetText: read affected row count: %w", err)
	}

	if affected > 0 {
		_, err = s.db.Insert(schema.TextstorageRevisionTable).
			Cols(
				schema.TextstorageRevisionTableTextIDColName,
				schema.TextstorageRevisionTableRevisionColName,
				schema.TextstorageRevisionTableTextColName,
				schema.TextstorageRevisionTableTimestampColName,
				schema.TextstorageRevisionTableUserIDColName,
			).
			FromQuery(
				s.db.Select(
					schema.TextstorageTextTableIDCol,
					schema.TextstorageTextTableRevisionCol,
					schema.TextstorageTextTableTextCol,
					schema.TextstorageTextTableLastUpdatedCol,
					goqu.V(userID),
				).
					From(schema.TextstorageTextTable).
					Where(schema.TextstorageTextTableIDCol.Eq(textID)),
			).Executor().ExecContext(ctx)
		if err != nil {
			return fmt.Errorf("textstorage.SetText: execute statement: %w", err)
		}
	}

	return nil
}
