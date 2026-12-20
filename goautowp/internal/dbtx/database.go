package dbtx

import (
	"context"
	"database/sql"
	"errors"

	"github.com/doug-martin/goqu/v9"
)

var errNested = errors.New("cannot start a nested transaction")

// Adapt goqu's transaction to existing query builders that take *goqu.Database.
// Never fall back to another connection for a nested transaction.
type connection struct{ goqu.SQLTx }

func (connection) Begin() (*sql.Tx, error) { return nil, errNested }
func (connection) BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error) {
	return nil, errNested
}

func Database(tx *goqu.TxDatabase) *goqu.Database {
	return goqu.New(tx.Dialect(), connection{SQLTx: tx.Tx})
}
