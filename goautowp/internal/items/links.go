package items

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
)

func (s *Repository) CreateLink(ctx context.Context, row schema.LinkRow) (int64, error) {
	var id int64

	found, err := s.db.Insert(schema.ItemLinkTable).
		Cols(
			schema.ItemLinkTableNameColName, schema.ItemLinkTableURLColName,
			schema.ItemLinkTableTypeColName, schema.ItemLinkTableItemIDColName,
		).
		FromQuery(s.linkTarget(row.ItemID).Select(
			goqu.V(row.Name), goqu.V(row.URL), goqu.V(row.Type), schema.ItemTableIDCol,
		)).
		Returning(schema.ItemLinkTableIDCol).Executor().ScanValContext(ctx, &id)
	if err != nil {
		return 0, fmt.Errorf("items.CreateLink: scan result: %w", err)
	}

	if !found {
		return 0, sql.ErrNoRows
	}

	return id, nil
}

func (s *Repository) UpdateLink(ctx context.Context, row schema.LinkRow) error {
	var id int64

	found, err := s.db.Update(schema.ItemLinkTable).Set(goqu.Record{
		schema.ItemLinkTableNameColName:   row.Name,
		schema.ItemLinkTableURLColName:    row.URL,
		schema.ItemLinkTableTypeColName:   row.Type,
		schema.ItemLinkTableItemIDColName: row.ItemID,
	}).Where(schema.ItemLinkTableIDCol.Eq(row.ID),
		goqu.Func(sqlExists, s.linkTarget(row.ItemID)),
	).Returning(schema.ItemLinkTableIDCol).Executor().ScanValContext(ctx, &id)
	if err != nil {
		return fmt.Errorf("items.UpdateLink: scan result: %w", err)
	}

	if !found {
		return sql.ErrNoRows
	}

	return nil
}

func (s *Repository) DeleteLink(ctx context.Context, id int64) error {
	_, err := s.db.Delete(schema.ItemLinkTable).Where(schema.ItemLinkTableIDCol.Eq(id)).
		Executor().ExecContext(ctx)

	return errutil.Wrap(err, "items.DeleteLink: execute statement")
}

func (s *Repository) linkTarget(id int64) *goqu.SelectDataset {
	return s.db.From(schema.ItemTable).
		Select(schema.ItemTableIDCol).
		Where(schema.ItemTableIDCol.Eq(id)).
		ForKeyShare(goqu.Wait)
}

func (s *Edit) LockedLinks(ctx context.Context, id int64) ([]*schema.LinkRow, error) {
	var rows []*schema.LinkRow

	err := s.tx.From(schema.ItemLinkTable).Where(schema.ItemLinkTableItemIDCol.Eq(id)).
		Order(schema.ItemLinkTableIDCol.Asc()).ForUpdate(goqu.Wait).ScanStructsContext(ctx, &rows)

	return rows, errutil.Wrap(err, "lock item links")
}
