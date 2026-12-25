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

var ErrDuplicateContact = errors.New("duplicate social platform")

var ErrContactsChanged = errors.New("contacts changed")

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

	current, err := lockActiveUser(ctx, tx, row.ID)
	if err != nil {
		return err
	}

	set := goqu.Record{}

	if util.Contains(mask, "contacts") || util.Contains(mask, "contacts_public") {
		if current.ContactsRevision != row.ContactsRevision {
			return ErrContactsChanged
		}

		set[schema.UserTableContactsRevisionColName] = goqu.L("? + 1", schema.UserTableContactsRevisionCol)
	}

	if util.Contains(mask, "language") && current.Language != row.Language {
		set[schema.UserTableLanguageColName] = row.Language
	}

	if util.Contains(mask, "timezone") && current.Timezone != row.Timezone {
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
		schema.UserTableLanguageCol, schema.UserTableTimezoneCol, schema.UserTableContactsRevisionCol,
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
	seen := make(map[schema.UserContactPlatform]bool, len(contacts))

	platforms := make([]schema.UserContactPlatform, 0, len(contacts))
	for _, contact := range contacts {
		if contact.Username != "" {
			if seen[contact.Platform] {
				return ErrDuplicateContact
			}

			seen[contact.Platform] = true
			platforms = append(platforms, contact.Platform)
		}
	}

	del := tx.Delete(schema.UserContactTable).Where(schema.UserContactTableUserIDCol.Eq(userID))
	if len(platforms) > 0 {
		del = del.Where(schema.UserContactTablePlatformCol.NotIn(platforms))
	}

	if _, err := del.Executor().ExecContext(ctx); err != nil {
		return fmt.Errorf("remove obsolete contacts: %w", err)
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

	name := schema.UserContactTableUsernameColName
	excluded := schema.Excluded(name)
	key := schema.UserContactTableUserIDColName + ", " + schema.UserContactTablePlatformColName
	conflict := goqu.DoUpdate(key, goqu.Record{name: excluded}).
		Where(schema.UserContactTableUsernameCol.Neq(excluded))
	_, err := tx.Insert(schema.UserContactTable).Rows(records...).OnConflict(conflict).Executor().ExecContext(ctx)

	return errutil.Wrap(err, "replace user contacts")
}
