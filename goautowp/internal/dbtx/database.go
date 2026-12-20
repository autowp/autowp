package dbtx

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/doug-martin/goqu/v9"
)

var errNested = errors.New("cannot start a nested transaction")

// Adapt goqu's transaction to existing query builders that take *goqu.Database.
// Never fall back to another connection for a nested transaction.
type connection struct {
	goqu.SQLTx

	tx *goqu.TxDatabase
}

func (connection) Begin() (*sql.Tx, error) { return nil, errNested }
func (connection) BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error) {
	return nil, errNested
}

func Database(tx *goqu.TxDatabase) *goqu.Database {
	return goqu.New(tx.Dialect(), connection{SQLTx: tx.Tx, tx: tx})
}

// Within joins an existing transaction created by Database, or owns a new one.
// Only the outermost call commits. Callers must propagate errors to that owner.
func Within(ctx context.Context, db *goqu.Database, apply func(*goqu.TxDatabase) error) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("before transaction: %w", err)
	}

	if conn, ok := db.Db.(connection); ok {
		return apply(conn.tx)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}

	defer func() { _ = tx.Rollback() }()

	if err := apply(tx); err != nil {
		return err
	}

	if err := ctx.Err(); err != nil {
		return fmt.Errorf("before commit: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}

	return nil
}
