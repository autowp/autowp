package contentreport

import (
	"database/sql"
	"sync"
	"testing"

	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/testutil"
	"github.com/doug-martin/goqu/v9"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func newReports(t *testing.T) (*Repository, CreateOptions) {
	t.Helper()
	db, pool, _ := testutil.NewPostgres(t, "../..")
	pool.SetMaxOpenConns(4)

	var id int64

	_, err := db.Insert(schema.UserTable).Rows(goqu.Record{
		schema.UserTableNameColName:       "report test",
		schema.UserTableTimezoneColName:   "UTC",
		schema.UserTableRegDateColName:    schema.Now(),
		schema.UserTableLastOnlineColName: schema.Now(),
		schema.UserTableLanguageColName:   schema.EnglishLanguageCode,
		schema.UserTableUUIDColName:       uuid.NewString(),
		schema.UserTableEmailColName:      uuid.NewString() + "@example.org",
	}).Returning(schema.UserTableIDCol).Executor().ScanValContext(t.Context(), &id)
	require.NoError(t, err)
	require.Positive(t, id)
	t.Cleanup(func() {
		_, err := db.Delete(schema.ContentReportTable).
			Where(schema.ContentReportTableReporterIDCol.Eq(id)).
			Executor().
			Exec()
		require.NoError(t, err)
		_, err = db.Delete(schema.UserTable).Where(schema.UserTableIDCol.Eq(id)).Executor().Exec()
		require.NoError(t, err)
	})

	return NewRepository(db), CreateOptions{
		ReporterID: sql.NullInt64{Int64: id, Valid: true},
		Reason:     schema.ContentReportReasonCopyright,
		Message:    "notice",
		EntityType: schema.ContentReportEntityTypePicture,
		EntityID:   1,
	}
}

func TestSeparateNotices(t *testing.T) {
	t.Parallel()
	repo, opts := newReports(t)
	opts.EntityType = schema.ContentReportEntityTypeOther
	opts.EntityID = 0
	first, err := repo.Create(t.Context(), opts)
	require.NoError(t, err)

	opts.Message = "another notice"
	second, err := repo.Create(t.Context(), opts)
	require.NoError(t, err)
	require.NotEqual(t, first, second)

	opts.Reason = schema.ContentReportReasonOther
	opts.Message = "appeal"
	appeal, err := repo.Create(t.Context(), opts)
	require.NoError(t, err)
	require.NotEqual(t, first, appeal)
	require.NotEqual(t, second, appeal)
}

func TestConcurrentReports(t *testing.T) {
	t.Parallel()
	repo, opts := newReports(t)
	ctx := t.Context()

	var (
		group sync.WaitGroup
		ids   [8]int64
		errs  [8]error
	)

	for i := range ids {
		group.Go(func() { ids[i], errs[i] = repo.Create(ctx, opts) })
	}

	group.Wait()
	require.Positive(t, ids[0])

	for i := range ids {
		require.NoError(t, errs[i])
		require.Equal(t, ids[0], ids[i])
	}

	var wins [2]bool
	for i := range wins {
		group.Go(func() { _, wins[i], errs[i] = repo.Resolve(ctx, ids[0], opts.ReporterID.Int64, i == 0, "resolved") })
	}

	group.Wait()
	require.NoError(t, errs[0])
	require.NoError(t, errs[1])
	require.NotEqual(t, wins[0], wins[1])

	var row schema.ContentReportRow

	found, err := repo.db.From(schema.ContentReportTable).
		Where(schema.ContentReportTableIDCol.Eq(ids[0])).
		ScanStructContext(ctx, &row)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, wins[0], row.Status == schema.ContentReportStatusAccepted)
	require.Equal(t, wins[1], row.Status == schema.ContentReportStatusRejected)

	next, err := repo.Create(ctx, opts)
	require.NoError(t, err)
	require.NotEqual(t, ids[0], next)
}
