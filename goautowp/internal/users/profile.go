package users

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/util"
	"github.com/doug-martin/goqu/v9"
)

var ErrAccountRequired = errors.New("cannot remove this linked account")

func (s *Repository) UpdateUser(
	ctx context.Context,
	row schema.UsersRow,
	mask []string,
	contacts []schema.UserContactRow,
) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin profile update: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := lockActiveUser(ctx, tx, row.ID); err != nil {
		return err
	}

	set := goqu.Record{}

	if util.Contains(mask, "language") {
		set[schema.UserTableLanguageColName] = row.Language
	}

	if util.Contains(mask, "timezone") {
		set[schema.UserTableTimezoneColName] = row.Timezone
	}

	if util.Contains(mask, "contacts_public") {
		set[schema.UserTableContactsPublicColName] = row.ContactsPublic
	}

	if len(set) > 0 {
		_, err := tx.Update(schema.UserTable).
			Set(set).
			Where(schema.UserTableIDCol.Eq(row.ID)).
			Executor().ExecContext(ctx)
		if err != nil {
			return fmt.Errorf("users.UpdateUser: execute statement: %w", err)
		}
	}

	if util.Contains(mask, "contacts") {
		if err := replaceContacts(ctx, tx, row.ID, contacts); err != nil {
			return err
		}
	}

	return errutil.Wrap(tx.Commit(), "commit profile update")
}

// CanRemoveAccount is also used to render the account list. The mutation checks it
// again against the locked profile and current links.
func CanRemoveAccount(email *string, accounts []*schema.UserAccountRow, account *schema.UserAccountRow) bool {
	return account.ServiceID != KeycloakExternalAccountID && ((email != nil && *email != "") || len(accounts) > 1)
}

func (s *Repository) RemoveUserAccount(ctx context.Context, userID, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin account removal: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	user, err := lockActiveUser(ctx, tx, userID)
	if err != nil {
		return err
	}

	var accounts []*schema.UserAccountRow

	err = tx.From(schema.UserAccountTable).
		Where(schema.UserAccountTableUserIDCol.Eq(userID)).
		Order(schema.UserAccountTableIDCol.Asc()).
		ForUpdate(goqu.Wait).
		ScanStructsContext(ctx, &accounts)
	if err != nil {
		return fmt.Errorf("lock linked accounts: %w", err)
	}

	for _, account := range accounts {
		if account.ID != id {
			continue
		}

		if !CanRemoveAccount(user.EMail, accounts, account) {
			return ErrAccountRequired
		}

		_, err = tx.Delete(schema.UserAccountTable).
			Where(schema.UserAccountTableIDCol.Eq(id), schema.UserAccountTableUserIDCol.Eq(userID)).
			Executor().
			ExecContext(ctx)
		if err != nil {
			return fmt.Errorf("remove linked account: %w", err)
		}

		return errutil.Wrap(tx.Commit(), "commit account removal")
	}

	return sql.ErrNoRows
}

func lockActiveUser(ctx context.Context, tx *goqu.TxDatabase, id int64) (schema.UsersRow, error) {
	var user schema.UsersRow

	found, err := tx.Select(
		schema.UserTableIDCol, schema.UserTableUUIDCol, schema.UserTableImgCol, schema.UserTableEmailCol.As("email"),
	).
		From(schema.UserTable).
		Where(schema.UserTableIDCol.Eq(id), schema.UserTableDeletedCol.IsFalse()).
		ForUpdate(goqu.Wait).
		ScanStructContext(ctx, &user)
	if err != nil {
		return user, fmt.Errorf("lock active user: %w", err)
	}

	if !found {
		return user, ErrUserNotFound
	}

	return user, nil
}

func replaceContacts(
	ctx context.Context, tx *goqu.TxDatabase, userID int64, contacts []schema.UserContactRow,
) error {
	_, err := tx.Delete(schema.UserContactTable).
		Where(schema.UserContactTableUserIDCol.Eq(userID)).
		Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("replace user contacts: %w", err)
	}

	records := make([]any, 0, len(contacts))

	for _, contact := range contacts {
		if contact.Username == "" {
			continue
		}

		records = append(records, goqu.Record{
			schema.UserContactTableUserIDColName:   userID,
			schema.UserContactTablePlatformColName: contact.Platform,
			schema.UserContactTableUsernameColName: contact.Username,
		})
	}

	if len(records) == 0 {
		return nil
	}

	_, err = tx.Insert(schema.UserContactTable).Rows(records...).Executor().ExecContext(ctx)

	return errutil.Wrap(err, "replace user contacts")
}
