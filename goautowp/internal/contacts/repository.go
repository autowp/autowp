package contacts

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
)

type Repository struct {
	autowpDB *goqu.Database
}

func NewRepository(db *goqu.Database) *Repository {
	return &Repository{
		autowpDB: db,
	}
}

func (s *Repository) Exists(
	ctx context.Context,
	id, contactID int64,
) (bool, error) {
	v := 0

	result, err := s.autowpDB.Select(goqu.V(1)).
		From(schema.ContactTable).
		Where(schema.ContactTableUserIDCol.Eq(id), schema.ContactTableContactUserIDCol.Eq(contactID)).
		ScanValContext(ctx, &v)

	return result, errutil.Wrap(err, "contacts.Exists: scan result")
}

func (s *Repository) Create(ctx context.Context, id, contactID int64) error {
	tx, err := s.autowpDB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin contact creation: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	// Lock both endpoints in a stable order until the contact is visible to deletion.
	var ids []int64

	err = tx.From(schema.UserTable).Select(schema.UserTableIDCol).
		Where(schema.UserTableIDCol.In(id, contactID), schema.UserTableDeletedCol.IsFalse()).
		Order(schema.UserTableIDCol.Asc()).ForShare(goqu.Wait).ScanValsContext(ctx, &ids)
	if err != nil {
		return fmt.Errorf("lock contact users: %w", err)
	}

	if len(ids) != 2 {
		return sql.ErrNoRows
	}

	_, err = tx.Insert(schema.ContactTable).Rows(goqu.Record{
		schema.ContactTableUserIDColName:        id,
		schema.ContactTableContactUserIDColName: contactID,
		schema.ContactTableTimestampColName:     goqu.Func("NOW"),
	}).OnConflict(goqu.DoNothing()).Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("contacts.Create: execute statement: %w", err)
	}

	return errutil.Wrap(tx.Commit(), "commit contact creation")
}

func (s *Repository) Delete(ctx context.Context, id, contactID int64) error {
	_, err := s.autowpDB.Delete(schema.ContactTable).
		Where(schema.ContactTableUserIDCol.Eq(id), schema.ContactTableContactUserIDCol.Eq(contactID)).
		Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("contacts.Delete: execute statement: %w", err)
	}

	return nil
}
