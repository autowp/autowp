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

func TestReportCorrectionsAndNoticeRetries(t *testing.T) {
	t.Parallel()
	repo, opts := newReports(t)
	ctx := t.Context()
	first, err := repo.Create(ctx, opts)
	require.NoError(t, err)

	opts.Message = "additional information"
	second, err := repo.Create(ctx, opts)
	require.NoError(t, err)
	require.NotEqual(t, first, second)

	opts.Reason = schema.ContentReportReasonOther
	third, err := repo.Create(ctx, opts)
	require.NoError(t, err)
	require.NotEqual(t, second, third)

	opts.EntityType = schema.ContentReportEntityTypeOther
	opts.EntityID = 0
	opts.RequestID = uuid.NewString()
	first, err = repo.Create(ctx, opts)
	require.NoError(t, err)
	second, err = repo.Create(ctx, opts)
	require.NoError(t, err)
	require.Equal(t, first, second)

	opts.Message = "different appeal"
	_, err = repo.Create(ctx, opts)
	require.ErrorIs(t, err, ErrRequestConflict)
}

func TestConcurrentGuestNotices(t *testing.T) {
	t.Parallel()
	repo, opts := newReports(t)
	opts.EntityType = schema.ContentReportEntityTypeOther
	opts.EntityID = 0
	opts.ReporterID = sql.NullInt64{}
	opts.RequestID = uuid.NewString()

	t.Cleanup(func() {
		_, err := repo.db.Delete(schema.ContentReportTable).
			Where(schema.ContentReportTableRequestIDCol.Eq(opts.RequestID)).
			Executor().
			Exec()
		require.NoError(t, err)
	})

	var (
		ids   [2]int64
		errs  [2]error
		group sync.WaitGroup
	)

	ctx := t.Context()

	for i := range ids {
		group.Go(func() { ids[i], errs[i] = repo.Create(ctx, opts) })
	}

	group.Wait()
	require.NoError(t, errs[0])
	require.NoError(t, errs[1])
	require.Positive(t, ids[0])
	require.Equal(t, ids[0], ids[1])
}

func TestClosedReportRetry(t *testing.T) {
	t.Parallel()
	repo, opts := newReports(t)
	ctx := t.Context()
	opts.RequestID = uuid.NewString()
	first, err := repo.Create(ctx, opts)
	require.NoError(t, err)

	other := opts
	other.RequestID = uuid.NewString()
	_, err = repo.Create(ctx, other)
	require.ErrorIs(t, err, ErrReportAlreadyOpen)

	other.Message = "A different report"
	_, err = repo.Create(ctx, other)
	require.NoError(t, err)

	other.RequestID = opts.RequestID
	_, err = repo.Create(ctx, other)
	require.ErrorIs(t, err, ErrRequestConflict)

	_, won, err := repo.Resolve(ctx, first, opts.ReporterID.Int64, true, "")
	require.NoError(t, err)
	require.True(t, won)

	id, err := repo.Create(ctx, opts)
	require.NoError(t, err)
	require.Equal(t, first, id)

	opts.RequestID = uuid.NewString()
	next, err := repo.Create(ctx, opts)
	require.NoError(t, err)
	require.NotEqual(t, first, next)
}
