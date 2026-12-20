package duplicatefinder

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
)

type coverage struct {
	Eligible      int64 `db:"eligible"       json:"eligible"`
	MissingHashes int64 `db:"missing_hashes" json:"missing_hashes"`
	WithoutImage  int64 `db:"without_image"  json:"without_image"`
}

type edges struct {
	Visible           int64 `db:"visible"            json:"visible"`
	Hidden            int64 `db:"hidden"             json:"hidden"`
	MissingReverse    int64 `db:"missing_reverse"    json:"missing_reverse"`
	Asymmetric        int64 `db:"asymmetric"         json:"asymmetric"`
	MissingEndpoint   int64 `db:"missing_endpoint"   json:"missing_endpoint"`
	IncorrectDistance int64 `db:"incorrect_distance" json:"incorrect_distance"`
}

type indexReport struct {
	coverage
	edges

	Checked        int   `json:"checked"`
	LastID         int64 `json:"last_id"`
	Unreadable     int   `json:"unreadable"`
	MissingMatches int64 `json:"missing_matches"`
	StaleHashes    int   `json:"stale_hashes"`
}

func counted(condition exp.Expression, alias string) exp.AliasedExpression {
	return goqu.L("COUNT(*) FILTER (WHERE ?)", condition).As(alias)
}

// Audit checks stored directed edges without an all-pairs join. Original
// downloads are opt-in and ordered by ID to allow bounded, resumable runs.
func (s *Finder) Audit(ctx context.Context, after int64, sample uint, out io.Writer) error {
	var report indexReport

	hasImage := schema.PictureTableImageIDCol.IsNotNull()

	_, err := s.db.Select(counted(hasImage, "eligible"),
		counted(goqu.And(hasImage, schema.DfHashTablePictureIDCol.IsNull()), "missing_hashes"),
		counted(
			goqu.And(schema.PictureTableImageIDCol.IsNull(), schema.DfHashTablePictureIDCol.IsNotNull()),
			"without_image",
		)).
		From(schema.PictureTable).
		LeftJoin(schema.DfHashTable, goqu.On(schema.DfHashTablePictureIDCol.Eq(schema.PictureTableIDCol))).
		ScanStructContext(ctx, &report.coverage)
	if err != nil {
		return fmt.Errorf("audit duplicate coverage: %w", err)
	}

	if err := s.auditEdges(ctx, &report.edges); err != nil {
		return err
	}

	report.LastID = after
	if sample > 0 {
		if err := s.sampleHashes(ctx, &report, sample); err != nil {
			return err
		}
	}

	return errutil.Wrap(json.NewEncoder(out).Encode(report), "write duplicate audit")
}

func (s *Finder) auditEdges(ctx context.Context, result *edges) error {
	rev := goqu.T("reverse_pair")
	left, right := goqu.T("src"), goqu.T("dst")
	src, dst := schema.DfDistanceTableSrcPictureIDCol, schema.DfDistanceTableDstPictureIDCol
	reverseDst := rev.Col(schema.DfDistanceTableDstPictureIDColName)
	reverseID := rev.Col(schema.DfDistanceTableSrcPictureIDColName)
	distance, hidden := schema.DfDistanceTableDistanceCol, schema.DfDistanceTableHideCol
	srcHash, dstHash := left.Col(schema.DfHashTableHashColName), right.Col(schema.DfHashTableHashColName)
	actual := hashDistance(srcHash, dstHash)
	_, err := s.db.Select(
		counted(hidden.IsFalse(), "visible"), counted(hidden.IsTrue(), "hidden"),
		counted(reverseID.IsNull(), "missing_reverse"),
		counted(goqu.Or(hidden.Neq(rev.Col(schema.DfDistanceTableHideColName)),
			goqu.And(hidden.IsFalse(), distance.Neq(rev.Col(schema.DfDistanceTableDistanceColName)))), "asymmetric"),
		counted(goqu.And(hidden.IsFalse(), goqu.Or(srcHash.IsNull(), dstHash.IsNull())), "missing_endpoint"),
		counted(
			goqu.And(hidden.IsFalse(), goqu.Or(src.Eq(dst), distance.Gt(threshold), distance.Neq(actual))),
			"incorrect_distance",
		)).
		From(schema.DfDistanceTable).
		LeftJoin(schema.DfDistanceTable.As(rev), goqu.On(reverseID.Eq(dst), reverseDst.Eq(src))).
		LeftJoin(schema.DfHashTable.As(left), goqu.On(left.Col(schema.DfHashTablePictureIDColName).Eq(src))).
		LeftJoin(schema.DfHashTable.As(right), goqu.On(right.Col(schema.DfHashTablePictureIDColName).Eq(dst))).
		ScanStructContext(ctx, result)

	return errutil.Wrap(err, "audit duplicate edges")
}

func (s *Finder) sampleHashes(ctx context.Context, report *indexReport, limit uint) error {
	const batch = 100

	for limit > 0 {
		var rows []struct {
			ID      int64  `db:"id"`
			ImageID int    `db:"image_id"`
			Hash    string `db:"hash"`
		}

		err := s.db.Select(schema.PictureTableIDCol, schema.PictureTableImageIDCol, schema.DfHashTableHashCol).
			From(schema.PictureTable).
			Join(schema.DfHashTable, goqu.On(schema.DfHashTablePictureIDCol.Eq(schema.PictureTableIDCol))).
			Where(schema.PictureTableImageIDCol.IsNotNull(), schema.PictureTableIDCol.Gt(report.LastID)).
			Order(schema.PictureTableIDCol.Asc()).Limit(min(batch, limit)).ScanStructsContext(ctx, &rows)
		if err != nil {
			return fmt.Errorf("sample duplicate hashes: %w", err)
		}

		if len(rows) == 0 {
			break
		}

		for _, row := range rows {
			hash, err := s.readHash(ctx, row.ImageID)
			if ctx.Err() != nil {
				return fmt.Errorf("sample interrupted: %w", ctx.Err())
			}

			if err != nil {
				report.Unreadable++
			} else if hash != row.Hash {
				report.StaleHashes++
			}

			missing, err := s.missingMatches(ctx, row.ID)
			if err != nil {
				return err
			}

			report.MissingMatches += missing
			report.Checked++
			report.LastID = row.ID
			limit--
		}
	}

	return nil
}

// Count outgoing matches absent in both the visible and hidden index.
// One scan per sampled picture keeps this work out of the default audit.
func (s *Finder) missingMatches(ctx context.Context, id int64) (int64, error) {
	own := goqu.T("own")
	otherID := schema.DfHashTablePictureIDCol
	distance := hashDistance(own.Col(schema.DfHashTableHashColName), schema.DfHashTableHashCol)
	match := goqu.On(schema.DfDistanceTableSrcPictureIDCol.Eq(id), schema.DfDistanceTableDstPictureIDCol.Eq(otherID))

	count, err := s.db.From(schema.DfHashTable).
		Join(schema.DfHashTable.As(own), goqu.On(own.Col(schema.DfHashTablePictureIDColName).Eq(id))).
		LeftJoin(schema.DfDistanceTable, match).
		Where(otherID.Neq(id), distance.Lte(threshold), schema.DfDistanceTableDstPictureIDCol.IsNull()).
		CountContext(ctx)

	return count, errutil.Wrap(err, "check missing duplicate matches")
}
