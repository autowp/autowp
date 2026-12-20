package storage

import (
	"context"
	"fmt"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
)

// Replacement is scoped to one upload. Read the displaced ID only after
// locking the owner, so concurrent replacements clean up different images.
type Replacement struct {
	Table    exp.IdentifierExpression
	Column   string
	Owner    exp.Expression
	NotFound error
	previous int
}

func (r *Replacement) Attach(ctx context.Context, tx *goqu.TxDatabase, id int) (string, error) {
	found, err := tx.Select(goqu.COALESCE(r.Table.Col(r.Column), 0)).From(r.Table).
		Where(r.Owner).ForUpdate(goqu.Wait).ScanValContext(ctx, &r.previous)
	if err != nil {
		return "", fmt.Errorf("lock image owner: %w", err)
	}

	if !found {
		return "", r.NotFound
	}

	result, err := tx.Update(r.Table).Set(goqu.Record{r.Column: id}).Where(r.Owner).Executor().ExecContext(ctx)
	if err != nil {
		return "", fmt.Errorf("replace owner image: %w", err)
	}

	count, err := result.RowsAffected()
	if err != nil {
		return "", fmt.Errorf("check image owner: %w", err)
	}

	if count != 1 {
		return "", r.NotFound
	}

	return "", nil
}

// Cleanup runs only after a successful upload and owner commit.
func (r *Replacement) Cleanup(ctx context.Context, store *Storage) error {
	if r.previous == 0 {
		return nil
	}

	return store.RemoveDetached(ctx, r.previous)
}

func (s *Storage) RemoveDetached(ctx context.Context, id int) error {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), imageWriteTimeout)
	defer cancel()

	return errutil.Wrap(s.RemoveImage(cleanup, id), "remove detached image")
}
