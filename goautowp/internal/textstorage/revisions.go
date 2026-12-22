package textstorage

import (
	"context"
	"errors"
	"fmt"

	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
)

var ErrRevisionNotFound = errors.New("text revision not found")

type Revision struct {
	schema.TextstorageRevisionRow

	Number int64 `db:"revision"`
	Latest int64 `db:"latest"`
}

// History reads the requested revision and its predecessor from the same snapshot.
// For non-moderators the query can only return the latest text.
func (s *Repository) History(ctx context.Context, id, requested int64, moder bool) ([]Revision, error) {
	if requested < 0 {
		return nil, ErrRevisionNotFound
	}

	latest := schema.TextstorageTextTableRevisionCol
	revision := schema.TextstorageRevisionTableRevisionCol
	target := goqu.COALESCE(goqu.Func("NULLIF", requested, 0), latest)

	condition := goqu.Or(revision.Eq(latest))
	if moder {
		condition = goqu.Or(revision.Eq(target), revision.Eq(goqu.L("? - 1", target)))
	}

	var rows []Revision

	err := s.db.Select(latest.As("latest"), revision,
		schema.TextstorageRevisionTableTextCol, schema.TextstorageRevisionTableUserIDCol).
		From(schema.TextstorageTextTable).
		Join(schema.TextstorageRevisionTable,
			goqu.On(schema.TextstorageRevisionTableTextIDCol.Eq(schema.TextstorageTextTableIDCol), condition)).
		Where(schema.TextstorageTextTableIDCol.Eq(id)).
		Order(revision.Desc()).
		ScanStructsContext(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("read text history: %w", err)
	}

	if len(rows) == 0 {
		return nil, ErrRevisionNotFound
	}

	current := rows[0]
	if requested == 0 {
		requested = current.Latest
	}

	if requested < 1 || requested > current.Latest ||
		moder && (current.Number != requested || requested > 1 && len(rows) < 2) {
		return nil, ErrRevisionNotFound
	}

	return rows, nil
}
