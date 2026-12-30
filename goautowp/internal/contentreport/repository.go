package contentreport

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/autowp/goautowp/internal/dbtx"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/util"
	"github.com/doug-martin/goqu/v9"
)

var ErrRequestConflict = errors.New("request ID already used for a different report")

var ErrReportAlreadyOpen = errors.New("an identical report is already open")

const reportsPerPage = 30

// Repository stores and resolves user reports about pictures and comments (DSA Art. 16).
type Repository struct {
	db *goqu.Database
}

// NewRepository constructor.
func NewRepository(db *goqu.Database) *Repository {
	return &Repository{db: db}
}

// CreateOptions is a new report.
type CreateOptions struct {
	RequestID  string
	EntityType schema.ContentReportEntityType
	EntityID   int64
	Reason     schema.ContentReportReason
	Message    string
	ReporterID sql.NullInt64
	ReporterIP string
}

// Create deduplicates open reports on individual pictures and comments.
// General notices and appeals have no shared target, even when both use ID zero.
func (s *Repository) Create(ctx context.Context, opts CreateOptions) (int64, error) {
	if !opts.ReporterID.Valid || opts.EntityType == schema.ContentReportEntityTypeOther {
		return insertReport(ctx, s.db, opts)
	}

	var id int64

	err := dbtx.Within(ctx, s.db, func(tx *goqu.TxDatabase) error {
		var err error

		id, err = createUserReport(ctx, tx, opts)

		return err
	})
	if err != nil {
		return 0, fmt.Errorf("create content report: %w", err)
	}

	return id, nil
}

func createUserReport(ctx context.Context, tx *goqu.TxDatabase, opts CreateOptions) (int64, error) {
	// Lock the reporter before checking for an open report. This works even
	// when the first report has not yet been inserted.
	var reporter int64

	found, err := tx.From(schema.UserTable).Select(schema.UserTableIDCol).
		Where(schema.UserTableIDCol.Eq(opts.ReporterID.Int64)).ForUpdate(goqu.Wait).ScanValContext(ctx, &reporter)
	if err != nil {
		return 0, fmt.Errorf("lock reporter: %w", err)
	}

	if !found {
		return 0, sql.ErrNoRows
	}

	if opts.RequestID != "" {
		id, err := previousReport(ctx, dbtx.Database(tx), opts)
		if err != nil || id != 0 {
			return id, err
		}
	}

	var id int64

	found, err = tx.From(schema.ContentReportTable).Select(schema.ContentReportTableIDCol).
		Where(schema.ContentReportTableEntityTypeCol.Eq(opts.EntityType),
			schema.ContentReportTableEntityIDCol.Eq(opts.EntityID),
			schema.ContentReportTableReporterIDCol.Eq(reporter),
			schema.ContentReportTableMessageCol.Eq(opts.Message),
			schema.ContentReportTableReasonCol.Eq(opts.Reason),
			schema.ContentReportTableStatusCol.Eq(schema.ContentReportStatusOpen)).
		Order(schema.ContentReportTableIDCol.Asc()).Limit(1).ScanValContext(ctx, &id)
	if err != nil {
		return 0, fmt.Errorf("find open report: %w", err)
	}

	if found {
		if opts.RequestID != "" {
			return 0, ErrReportAlreadyOpen
		}

		return id, nil
	}

	return insertReport(ctx, dbtx.Database(tx), opts)
}

func insertReport(ctx context.Context, db *goqu.Database, opts CreateOptions) (int64, error) {
	record := goqu.Record{
		schema.ContentReportTableEntityTypeColName: opts.EntityType,
		schema.ContentReportTableEntityIDColName:   opts.EntityID,
		schema.ContentReportTableReasonColName:     opts.Reason,
		schema.ContentReportTableMessageColName:    opts.Message,
		schema.ContentReportTableStatusColName:     schema.ContentReportStatusOpen,
	}

	if opts.ReporterID.Valid {
		record[schema.ContentReportTableReporterIDColName] = opts.ReporterID.Int64
	}

	if opts.ReporterIP != "" {
		record[schema.ContentReportTableReporterIPColName] = opts.ReporterIP
	}

	if opts.RequestID != "" {
		record[schema.ContentReportTableRequestIDColName] = opts.RequestID
	}

	var id int64

	insert := db.Insert(schema.ContentReportTable).Rows(record).Returning(schema.ContentReportTableIDCol)

	if opts.RequestID != "" {
		insert = insert.OnConflict(goqu.DoNothing())
	}

	found, err := insert.Executor().ScanValContext(ctx, &id)
	if err != nil || found {
		return id, errutil.Wrap(err, "insert content report")
	}

	id, err = previousReport(ctx, db, opts)
	if err == nil && id == 0 {
		return 0, ErrRequestConflict
	}

	return id, err
}

func (s *Repository) Accepted(ctx context.Context, opts CreateOptions) (bool, error) {
	id, err := previousReport(ctx, s.db, opts)
	if errors.Is(err, ErrRequestConflict) {
		return false, nil
	}

	return id != 0, errutil.Wrap(err, "check report receipt")
}

func previousReport(ctx context.Context, db *goqu.Database, opts CreateOptions) (int64, error) {
	var row schema.ContentReportRow

	found, err := db.From(schema.ContentReportTable).
		Select(schema.ContentReportTableIDCol, schema.ContentReportTableReporterIDCol,
			schema.ContentReportTableMessageCol, schema.ContentReportTableReasonCol,
			schema.ContentReportTableEntityTypeCol, schema.ContentReportTableEntityIDCol).
		Where(schema.ContentReportTableRequestIDCol.Eq(opts.RequestID)).
		ScanStructContext(ctx, &row)
	if err != nil {
		return 0, fmt.Errorf("read previous report: %w", err)
	}

	if !found {
		return 0, nil
	}

	if row.ReporterID != opts.ReporterID || row.Message != opts.Message || row.Reason != opts.Reason ||
		row.EntityType != opts.EntityType || row.EntityID != opts.EntityID {
		return 0, ErrRequestConflict
	}

	return row.ID, nil
}

// ListOptions filters the moderation queue.
type ListOptions struct {
	Status     schema.ContentReportStatus
	EntityType schema.ContentReportEntityType
	Page       int32
}

// List returns a page of reports, newest first.
func (s *Repository) List(
	ctx context.Context, opts ListOptions,
) ([]schema.ContentReportRow, *util.Pages, error) {
	sqSelect := s.db.From(schema.ContentReportTable).
		Order(schema.ContentReportTableCreatedAtCol.Desc(), schema.ContentReportTableIDCol.Desc())

	if opts.Status != 0 {
		sqSelect = sqSelect.Where(schema.ContentReportTableStatusCol.Eq(opts.Status))
	}

	if opts.EntityType != 0 {
		sqSelect = sqSelect.Where(schema.ContentReportTableEntityTypeCol.Eq(opts.EntityType))
	}

	page := max(opts.Page, 1)

	paginator := util.Paginator{
		SQLSelect:         sqSelect,
		ItemCountPerPage:  reportsPerPage,
		CurrentPageNumber: page,
	}

	pages, err := paginator.GetPages(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("contentreport.List: GetPages: %w", err)
	}

	pageSelect, err := paginator.GetItemsByPage(ctx, page)
	if err != nil {
		return nil, nil, fmt.Errorf("contentreport.List: GetItemsByPage: %w", err)
	}

	rows := make([]schema.ContentReportRow, 0)
	if err = pageSelect.ScanStructsContext(ctx, &rows); err != nil {
		return nil, nil, fmt.Errorf("contentreport.List: scan rows: %w", err)
	}

	return rows, pages, nil
}

// ResolvedReport is what Resolve reports back so the caller can notify the reporter.
type ResolvedReport struct {
	EntityType schema.ContentReportEntityType
	EntityID   int64
	Reason     schema.ContentReportReason
	ReporterID sql.NullInt64
}

// Resolve closes an open report as accepted or rejected. It is a no-op (returns ok=false) if the
// report does not exist or is already resolved.
func (s *Repository) Resolve(
	ctx context.Context, id, moderatorID int64, accepted bool, resolution string,
) (ResolvedReport, bool, error) {
	var row schema.ContentReportRow

	status := schema.ContentReportStatusRejected
	if accepted {
		status = schema.ContentReportStatusAccepted
	}

	found, err := s.db.Update(schema.ContentReportTable).
		Set(goqu.Record{
			schema.ContentReportTableStatusColName:     status,
			schema.ContentReportTableResolvedByColName: moderatorID,
			schema.ContentReportTableResolvedAtColName: goqu.Func("NOW"),
			schema.ContentReportTableResolutionColName: resolution,
		}).
		Where(schema.ContentReportTableIDCol.Eq(id), schema.ContentReportTableStatusCol.Eq(schema.ContentReportStatusOpen)).
		Returning(
			schema.ContentReportTableEntityTypeCol,
			schema.ContentReportTableEntityIDCol,
			schema.ContentReportTableReporterIDCol,
			schema.ContentReportTableReasonCol,
		).
		Executor().ScanStructContext(ctx, &row)
	if err != nil {
		return ResolvedReport{}, false, fmt.Errorf("contentreport.Resolve: execute statement: %w", err)
	}

	if !found {
		return ResolvedReport{}, false, nil
	}

	return ResolvedReport{
		EntityType: row.EntityType,
		EntityID:   row.EntityID,
		Reason:     row.Reason,
		ReporterID: row.ReporterID,
	}, true, nil
}
