package users

import (
	"context"
	"fmt"

	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/usercontacts"
	"github.com/doug-martin/goqu/v9"
)

// BackfillContactsResult is the summary of a BackfillUserContacts run.
type BackfillContactsResult struct {
	Scanned   int
	Matched   int
	Inserted  int
	Unmatched int
}

// linkedAccountServices lists the user_account.service_id values whose link is a usable external
// profile URL. Others (facebook, google-plus, keycloak, …) are ignored.
var linkedAccountServices = []string{"vk", "twitter"}

// backfillCandidate is one (user, url) pair to try attributing to a platform.
type backfillCandidate struct {
	UserID int64  `db:"user_id"`
	Link   string `db:"link"`
}

// BackfillUserContacts imports legacy links only for untouched profiles. A manual
// edit (including clearing the last contact) and an import both advance the revision.
func (s *Repository) BackfillUserContacts(ctx context.Context, dryRun bool) (BackfillContactsResult, error) {
	var (
		result BackfillContactsResult
		cursor int64
	)
	for {
		next, err := s.backfillPage(ctx, cursor, dryRun, &result)
		if err != nil || next == cursor {
			return result, err
		}

		cursor = next
	}
}

func legacyLinks(tx *goqu.TxDatabase) *goqu.SelectDataset {
	return tx.From(schema.UserAccountTable).
		Where(schema.UserAccountTableLinkCol.Neq(""), schema.UserAccountTableServiceIDCol.In(linkedAccountServices))
}

func (s *Repository) backfillPage(
	ctx context.Context,
	cursor int64,
	dryRun bool,
	res *BackfillContactsResult,
) (int64, error) {
	const pageSize = 200

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return cursor, fmt.Errorf("begin contacts import: %w", err)
	}

	defer func() { _ = tx.Rollback() }()

	var batch []backfillCandidate

	id := schema.UserTableIDCol

	query := tx.From(schema.UserTable).Select(id.As("user_id"), goqu.COALESCE(schema.UserTableURLCol, "").As("link")).
		Where(id.Gt(cursor), schema.UserTableDeletedCol.IsFalse(), schema.UserTableContactsRevisionCol.Eq(0),
			// Profiles with existing links or public visibility may predate revision tracking.
			schema.UserTable.Col(schema.UserTableContactsPublicColName).IsFalse(),
			id.NotIn(tx.From(schema.UserContactTable).Select(schema.UserContactTableUserIDCol)),
			goqu.Or(schema.UserTableURLCol.Neq(""), id.In(legacyLinks(tx).Select(schema.UserAccountTableUserIDCol)))).
		Order(id.Asc()).Limit(pageSize)
	if !dryRun {
		query = query.ForUpdate(goqu.Wait)
	}

	if err = query.ScanStructsContext(ctx, &batch); err != nil {
		return cursor, fmt.Errorf("read profiles for contact import: %w", err)
	}

	if len(batch) == 0 {
		return cursor, nil
	}

	next := batch[len(batch)-1].UserID
	if err = importContactBatch(ctx, tx, batch, dryRun, res); err != nil {
		return cursor, err
	}

	if err = tx.Commit(); err != nil {
		return cursor, fmt.Errorf("commit contact import: %w", err)
	}

	return next, nil
}

func importContactBatch(
	ctx context.Context,
	tx *goqu.TxDatabase,
	batch []backfillCandidate,
	dryRun bool,
	res *BackfillContactsResult,
) error {
	ids := make([]int64, 0, len(batch))
	for _, c := range batch {
		ids = append(ids, c.UserID)
	}

	var accounts []backfillCandidate

	err := legacyLinks(tx).Select(schema.UserAccountTableUserIDCol, schema.UserAccountTableLinkCol).
		Where(schema.UserAccountTableUserIDCol.In(ids)).
		Order(schema.UserAccountTableIDCol.Asc()).ScanStructsContext(ctx, &accounts)
	if err != nil {
		return fmt.Errorf("read linked accounts: %w", err)
	}

	records := contactRecords(batch, "users.url", dryRun, res)

	records = append(records, contactRecords(accounts, "user_account.link", dryRun, res)...)
	if dryRun || len(records) == 0 {
		return nil
	}

	var imported []int64

	err = tx.Insert(schema.UserContactTable).
		Rows(records...).
		OnConflict(goqu.DoNothing()).
		Returning(schema.UserContactTableUserIDCol).
		Executor().
		ScanValsContext(ctx, &imported)
	if err != nil {
		return fmt.Errorf("insert imported contacts: %w", err)
	}

	if len(imported) == 0 {
		return nil
	}

	_, err = tx.Update(schema.UserTable).
		Set(goqu.Record{schema.UserTableContactsRevisionColName: 1}).
		Where(schema.UserTableIDCol.In(imported)).
		Executor().
		ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("mark imported profiles: %w", err)
	}

	res.Inserted += len(imported)

	return nil
}

func contactRecords(candidates []backfillCandidate, source string, dryRun bool, res *BackfillContactsResult) []any {
	records := make([]any, 0, len(candidates))
	for _, candidate := range candidates {
		if candidate.Link == "" {
			continue
		}

		res.Scanned++

		platform, username, ok := usercontacts.Detect(candidate.Link)
		if !ok {
			res.Unmatched++

			continue
		}

		res.Matched++

		logging.Infof("user %d: %s -> platform %d%s", candidate.UserID, source, platform, dryRunSuffix(dryRun))
		records = append(
			records,
			goqu.Record{
				schema.UserContactTableUserIDColName:   candidate.UserID,
				schema.UserContactTablePlatformColName: platform,
				schema.UserContactTableUsernameColName: username,
			},
		)
	}

	return records
}

func dryRunSuffix(dryRun bool) string {
	if dryRun {
		return " (dry-run)"
	}

	return ""
}
