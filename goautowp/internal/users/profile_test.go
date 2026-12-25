package users_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/testutil"
	"github.com/autowp/goautowp/internal/users"
	"github.com/doug-martin/goqu/v9"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func profileUser(t *testing.T, db *goqu.Database) int64 {
	t.Helper()

	var id int64

	_, err := db.Insert(schema.UserTable).Rows(goqu.Record{
		schema.UserTableNameColName:       "profile test",
		schema.UserTableTimezoneColName:   "UTC",
		schema.UserTableLastOnlineColName: schema.Now(),
	}).Returning(schema.UserTableIDCol).Executor().ScanValContext(t.Context(), &id)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := db.Delete(schema.UserTable).Where(schema.UserTableIDCol.Eq(id)).Executor().Exec()
		require.NoError(t, err)
	})

	return id
}

func TestProfileContactRollback(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db, _, logger := testutil.NewPostgres(t, "../..")
	repo := users.NewRepository(db, nil, nil, config.KeycloakConfig{}, 0, nil)
	row := schema.UsersRow{ID: profileUser(t, db), Timezone: "Europe/Paris"}
	original := schema.UserContactRow{Platform: schema.UserContactPlatformGitHub, Username: "original"}
	require.NoError(t, repo.UpdateUser(ctx, row, []string{"contacts"}, []schema.UserContactRow{original}))

	mask := []string{"timezone", "contacts"}
	require.ErrorIs(t, repo.UpdateUser(ctx, row, mask, nil), users.ErrContactsChanged)
	row.ContactsRevision = 1
	require.Error(t, repo.UpdateUser(ctx, row, mask, []schema.UserContactRow{original, original}))

	cancelled, cancel := context.WithCancel(ctx)
	defer cancel()

	logger.Queries.Store(0)
	logger.BeforeQuery = func() {
		if logger.Queries.Load() == 3 {
			cancel()
		}
	}

	require.Error(t, repo.UpdateUser(cancelled, row, mask, nil))

	logger.BeforeQuery = nil

	require.ErrorIs(t, cancelled.Err(), context.Canceled)

	var zone string

	_, err := db.From(schema.UserTable).
		Select(schema.UserTableTimezoneCol).
		Where(schema.UserTableIDCol.Eq(row.ID)).
		ScanValContext(ctx, &zone)
	require.NoError(t, err)
	require.Equal(t, "UTC", zone)
	require.NoError(t, repo.UpdateUser(ctx, row, []string{"timezone"}, nil))

	var contacts []schema.UserContactRow

	err = db.From(schema.UserContactTable).
		Where(schema.UserContactTableUserIDCol.Eq(row.ID)).
		ScanStructsContext(ctx, &contacts)
	require.NoError(t, err)

	original.UserID = row.ID
	require.Equal(t, []schema.UserContactRow{original}, contacts)
	require.NoError(t, repo.UpdateUser(ctx, row, mask, nil))
}

func TestLinkedAccountRemoval(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db, pool, _ := newUsersTestDB(t)
	pool.SetMaxOpenConns(3)

	repo := users.NewRepository(db, nil, nil, config.KeycloakConfig{}, 0, nil)
	owner, other := profileUser(t, db), profileUser(t, db)
	link := func(userID int64, service string) int64 {
		t.Helper()

		var id int64

		_, err := db.Insert(schema.UserAccountTable).
			Rows(schema.UserAccountRow{UserID: userID, ServiceID: service, ExternalID: uuid.NewString()}).
			Returning(schema.UserAccountTableIDCol).
			Executor().
			ScanValContext(ctx, &id)
		require.NoError(t, err)

		return id
	}
	first, second := link(owner, "github"), link(owner, "google")
	linked, _, err := repo.UserAccounts(ctx, owner)
	require.NoError(t, err)
	require.Len(t, linked, 2)
	require.Equal(t, first, linked[0].ID)
	require.Equal(t, second, linked[1].ID)

	protected := link(other, users.KeycloakExternalAccountID)
	require.ErrorIs(t, repo.RemoveUserAccount(ctx, other, first), sql.ErrNoRows)
	require.ErrorIs(t, repo.RemoveUserAccount(ctx, other, protected), users.ErrAccountRequired)

	results := make(chan error, 2)

	for _, id := range []int64{first, second} {
		go func() { results <- repo.RemoveUserAccount(ctx, owner, id) }()
	}

	successErr, deniedErr := <-results, <-results
	if successErr != nil {
		successErr, deniedErr = deniedErr, successErr
	}

	require.NoError(t, successErr)
	require.ErrorIs(t, deniedErr, users.ErrAccountRequired)

	accounts, _, err := repo.UserAccounts(ctx, owner)
	require.NoError(t, err)
	require.Len(t, accounts, 1)

	for _, id := range []int64{owner, other} {
		deleted, err := repo.DeleteUser(ctx, id)
		require.NoError(t, err)
		require.True(t, deleted)

		accounts, _, err := repo.UserAccounts(ctx, id)
		require.NoError(t, err)
		require.Empty(t, accounts)
	}
}

func TestContactImportRespectsProfileChanges(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	db, pool, _ := newUsersTestDB(t)
	for _, table := range []string{schema.UserTableName, schema.UserContactTableName, schema.UserAccountTableName} {
		_, err := pool.ExecContext(ctx, "CREATE TEMP TABLE "+table+" (LIKE public."+table+" INCLUDING ALL)")
		require.NoError(t, err)
	}

	repo := users.NewRepository(db, nil, nil, config.KeycloakConfig{}, 0, nil)
	id := profileUser(t, db)
	other := profileUser(t, db)
	_, err := db.Update(schema.UserTable).
		Set(goqu.Record{schema.UserTableURLColName: "https://github.com/example"}).
		Executor().
		ExecContext(ctx)
	require.NoError(t, err)
	_, err = db.Update(schema.UserTable).
		Set(goqu.Record{schema.UserTableDeletedColName: true}).
		Where(schema.UserTableIDCol.Eq(other)).
		Executor().
		ExecContext(ctx)
	require.NoError(t, err)
	require.ErrorIs(t, repo.SetUserBlacklist(ctx, id, other, true), users.ErrUserNotFound)
	require.ErrorIs(t, repo.SetDisableUserCommentsNotifications(ctx, id, other, true), users.ErrUserNotFound)
	result, err := repo.BackfillUserContacts(ctx, true)
	require.NoError(t, err)
	require.Equal(t, 1, result.Matched)
	require.Zero(t, result.Inserted)
	result, err = repo.BackfillUserContacts(ctx, false)
	require.NoError(t, err)
	require.Equal(t, 1, result.Inserted)
	require.NoError(t, repo.UpdateUser(ctx, schema.UsersRow{ID: id, ContactsRevision: 1}, []string{"contacts"}, nil))
	result, err = repo.BackfillUserContacts(ctx, false)
	require.NoError(t, err)
	require.Zero(t, result.Inserted)
}
