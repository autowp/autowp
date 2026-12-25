package statistics

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
)

const (
	topUploadersLimit = 20
	pulseLeaders      = 10
)

type PulseGrouping int

const (
	PulseGroupHour PulseGrouping = iota + 1
	PulseGroupDay
	PulseGroupMonth
)

var errFailedToFetchRow = errors.New("failed to fetch row")

type Repository struct {
	db *goqu.Database
}

func NewRepository(db *goqu.Database) *Repository {
	return &Repository{db: db}
}

type ModerationCounts struct {
	Inbox      int32 `db:"inbox"`
	Similar    int32 `db:"similar"`
	Attention  int32 `db:"attention"`
	Reports    int32 `db:"reports"`
	Objections int32 `db:"objections"`
}

// ModerationSummary reads all badges from the same snapshot. Count each source
// once, even when it has multiple visible matches.
func (s *Repository) ModerationSummary(ctx context.Context) (ModerationCounts, error) {
	var counts ModerationCounts

	visible := []schema.PictureStatus{schema.PictureStatusAccepted, schema.PictureStatusInbox}
	dst := schema.PictureTable.As("dst")
	similar := s.db.From(schema.DfDistanceTable).
		Select(goqu.COUNT(goqu.DISTINCT(schema.DfDistanceTableSrcPictureIDCol))).
		Join(schema.PictureTable, goqu.On(schema.PictureTableIDCol.Eq(schema.DfDistanceTableSrcPictureIDCol))).
		Join(dst, goqu.On(dst.Col(schema.PictureTableIDColName).Eq(schema.DfDistanceTableDstPictureIDCol))).
		Where(
			schema.DfDistanceTableHideCol.IsFalse(),
			schema.PictureTableStatusCol.In(visible),
			dst.Col(schema.PictureTableStatusColName).In(visible),
		)
	_, err := s.db.Select(
		s.db.From(schema.PictureTable).
			Select(goqu.COUNT("*")).
			Where(schema.PictureTableStatusCol.Eq(schema.PictureStatusInbox)).
			As("inbox"),
		similar.As("similar"),
		s.db.From(schema.CommentMessageTable).Select(goqu.COUNT("*")).Where(
			schema.CommentMessageTableModeratorAttentionCol.Eq(schema.CommentMessageModeratorAttentionRequired),
		).
			As("attention"),
		s.db.From(schema.ContentReportTable).
			Select(goqu.COUNT("*")).
			Where(schema.ContentReportTableStatusCol.Eq(schema.ContentReportStatusOpen)).
			As("reports"),
		s.db.From(schema.GdprObjectionTable).
			Select(goqu.COUNT("*")).
			Where(schema.GdprObjectionTableHitCountCol.Gt(0)).
			As("objections"),
	).ScanStructContext(ctx, &counts)

	return counts, errutil.Wrap(err, "read moderation counts")
}

func (s *Repository) TotalUsers(ctx context.Context) (int64, error) {
	result, err := s.db.From(schema.UserTable).Where(schema.UserTableDeletedCol.IsFalse()).CountContext(ctx)

	return result, errutil.Wrap(err, "statistics.TotalUsers: count rows")
}

func (s *Repository) TotalItems(ctx context.Context) (int64, error) {
	result, err := s.db.From(schema.ItemTable).
		Where(schema.ItemTableItemTypeIDCol.Eq(schema.ItemTableItemTypeIDVehicle)).
		CountContext(ctx)

	return result, errutil.Wrap(err, "statistics.TotalItems: count rows")
}

func (s *Repository) TotalComments(ctx context.Context) (int64, error) {
	result, err := s.db.From(schema.CommentMessageTable).
		Where(schema.CommentMessageTableDeletedCol.IsFalse()).
		CountContext(ctx)

	return result, errutil.Wrap(err, "statistics.TotalComments: count rows")
}

func (s *Repository) PictureStats(ctx context.Context) (schema.PictureStatisticsRow, error) {
	var row schema.PictureStatisticsRow

	found, err := s.db.Select(
		goqu.COUNT(goqu.Star()).As("count"),
		goqu.L("SUM(?) / 1024 / 1024", schema.PictureTable.Col(schema.PictureTableFilesizeColName)).As("size"),
	).From(schema.PictureTable).
		Where(schema.PictureTableStatusCol.Eq(schema.PictureStatusAccepted)).
		ScanStructContext(ctx, &row)
	if err != nil {
		return schema.PictureStatisticsRow{}, fmt.Errorf("statistics.PictureStats: scan result: %w", err)
	}

	if !found {
		return schema.PictureStatisticsRow{}, errFailedToFetchRow
	}

	return row, nil
}

func (s *Repository) Contributors(ctx context.Context) ([]string, error) {
	contributors := make([]string, 0)

	err := s.db.Select(schema.UserTableIDCol).
		From(schema.UserTable).
		Where(
			schema.UserTableDeletedCol.IsFalse(),
			schema.UserTableGreenCol.IsTrue(),
			goqu.Or(schema.UserTableIdentityCol.IsNull(), schema.UserTableIdentityCol.Neq("autowp")),
			schema.UserTableLastOnlineCol.Gt(goqu.L("CURRENT_DATE - INTERVAL '6 MONTH'")),
		).Order(schema.UserTableIDCol.Asc()).ScanValsContext(ctx, &contributors)
	if err != nil {
		return nil, fmt.Errorf("statistics.Contributors: scan rows: %w", err)
	}

	picturesUsers := make([]string, 0)

	err = s.db.Select(schema.UserTableIDCol).
		From(schema.UserTable).
		Where(schema.UserTableDeletedCol.IsFalse()).
		Order(schema.UserTablePicturesTotalCol.Desc().NullsLast(), schema.UserTableIDCol.Asc()).
		Limit(topUploadersLimit).ScanValsContext(ctx, &picturesUsers)
	if err != nil {
		return nil, fmt.Errorf("statistics.Contributors: scan rows: %w", err)
	}

	seen := make(map[string]bool, len(contributors)+len(picturesUsers))
	result := make([]string, 0, len(contributors)+len(picturesUsers))

	for _, id := range append(contributors, picturesUsers...) {
		if !seen[id] {
			seen[id] = true
			result = append(result, id)
		}
	}

	return result, nil
}

func (s *Repository) Pulse(
	ctx context.Context,
	from, to time.Time,
	grouping PulseGrouping,
) ([]schema.StatisticsPulseRow, error) {
	var dateFormat string

	switch grouping {
	case PulseGroupHour:
		dateFormat = "YYYY-MM-DD HH24"
	case PulseGroupDay:
		dateFormat = "YYYY-MM-DD"
	case PulseGroupMonth:
		dateFormat = "YYYY-MM"
	default:
		dateFormat = "YYYY-MM-DD HH24"
	}

	const (
		dateAlias  = "date"
		totalAlias = "total"
		valueAlias = "value"
		rankAlias  = "position"
	)

	// Group before ranking so the window operates on period totals, not individual events.
	user := schema.LogEventTableUserIDCol
	date := goqu.Func("TO_CHAR", goqu.Func("timezone", "UTC", schema.LogEventTableCreatedAtCol), dateFormat)
	totals := s.db.Select(user, date.As(dateAlias), goqu.COUNT(goqu.Star()).As(valueAlias),
		goqu.SUM(goqu.COUNT(goqu.Star())).Over(goqu.W().PartitionBy(user)).As(totalAlias)).
		From(schema.LogEventTable).
		Join(schema.UserTable, goqu.On(schema.UserTableIDCol.Eq(user))).
		Where(schema.LogEventTableCreatedAtCol.Gte(from), schema.LogEventTableCreatedAtCol.Lt(to),
			schema.UserTableDeletedCol.IsFalse()).GroupBy(user, goqu.C(dateAlias))

	id := goqu.C(schema.LogEventTableUserIDColName)
	rank := goqu.DENSE_RANK().Over(goqu.W().OrderBy(goqu.C(totalAlias).Desc(), id.Asc()))
	ranked := s.db.From(totals.As("totals")).Select(goqu.Star(), rank.As(rankAlias))

	// User ID zero represents the combined activity outside the top ten.
	series := goqu.Case().When(goqu.C(rankAlias).Lte(pulseLeaders), id).Else(0)
	rows := make([]schema.StatisticsPulseRow, 0)

	err := s.db.From(ranked.As("ranked")).Select(series.As(schema.LogEventTableUserIDColName), goqu.C(dateAlias),
		goqu.SUM(goqu.C(valueAlias)).As(valueAlias)).
		GroupBy(series, goqu.C(dateAlias)).Order(goqu.MIN(goqu.C(rankAlias)).Asc(), goqu.C(dateAlias).Asc()).
		ScanStructsContext(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("statistics.Pulse: scan rows: %w", err)
	}

	return rows, nil
}
