package storage

import (
	"context"
	"fmt"
	"time"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
	"github.com/google/uuid"
)

const formatRetryDelay = time.Minute

type formatReservation struct {
	imageID    int
	sourcePath string
	format     string
	token      uuid.UUID
}

// Reserve before reading S3. Only one caller can reclaim an expired attempt.
// A legacy row without a deadline is retryable unless it already has a usable image.
func (s *Storage) reserveFormat(ctx context.Context, imageID int, format string) (formatReservation, bool, error) {
	const target = schema.ImageFormattedTableImageIDColName + "," + schema.ImageFormattedTableFormatColName

	reservation := formatReservation{imageID: imageID, format: format, token: uuid.New()}
	claim := goqu.DoUpdate(target, goqu.Record{
		schema.ImageFormattedTableStatusColName:        StatusProcessing,
		schema.ImageFormattedTableReservationIDColName: schema.Excluded(schema.ImageFormattedTableReservationIDColName),
		schema.ImageFormattedTableRetryAtColName:       schema.Excluded(schema.ImageFormattedTableRetryAtColName),
	}).Where(
		schema.ImageFormattedTableImageFormattedIDCol.IsNull(),
		schema.ImageFormattedTableStatusCol.In(StatusProcessing, StatusFailed),
		goqu.Or(schema.ImageFormattedTableRetryAtCol.IsNull(), schema.ImageFormattedTableRetryAtCol.Lte(schema.Now())),
	)

	result, err := s.db.Insert(schema.ImageFormattedTable).Rows(goqu.Record{
		schema.ImageFormattedTableImageIDColName:       imageID,
		schema.ImageFormattedTableFormatColName:        format,
		schema.ImageFormattedTableStatusColName:        StatusProcessing,
		schema.ImageFormattedTableReservationIDColName: reservation.token,
		schema.ImageFormattedTableRetryAtColName:       retryAfter(imageWriteTimeout + formatFailureTimeout),
	}).OnConflict(claim).Executor().ExecContext(ctx)
	if err != nil {
		return formatReservation{}, false, fmt.Errorf("reserve image format: %w", err)
	}

	n, err := result.RowsAffected()
	if err != nil {
		return formatReservation{}, false, fmt.Errorf("check image reservation: %w", err)
	}

	return reservation, n == 1, nil
}

func retryAfter(delay time.Duration) exp.LiteralExpression {
	return goqu.L("? + ? * interval '1 second'", schema.Now(), delay.Seconds())
}

// An expired worker must not overwrite a newer attempt, even after a flush.
func (r formatReservation) attach(ctx context.Context, tx *goqu.TxDatabase, id int) (string, error) {
	// An edit may have committed between reading the source and claiming
	// the format. Serialize with publication before attaching old pixels.
	var path string

	found, err := tx.Select(schema.ImageTableFilepathCol).From(schema.ImageTable).
		Where(schema.ImageTableIDCol.Eq(r.imageID)).ForShare(goqu.Wait).ScanValContext(ctx, &path)
	if err != nil {
		return "", fmt.Errorf("lock thumbnail source: %w", err)
	}

	if !found || path != r.sourcePath {
		return "", errFailedToFormatImage
	}

	return "", r.complete(ctx, tx, id)
}

type formatWriter interface {
	Update(table any) *goqu.UpdateDataset
}

func (r formatReservation) complete(ctx context.Context, db formatWriter, id int) error {
	result, err := r.update(db).Set(goqu.Record{
		schema.ImageFormattedTableImageFormattedIDColName: id,
		schema.ImageFormattedTableStatusColName:           StatusDefault,
		schema.ImageFormattedTableRetryAtColName:          nil,
		schema.ImageFormattedTableReservationIDColName:    nil,
	}).Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("save formatted image: %w", err)
	}

	n, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("check formatted image update: %w", err)
	}

	if n == 0 {
		return errFailedToFormatImage
	}

	return nil
}

func (r formatReservation) fail(ctx context.Context, db *goqu.Database) error {
	_, err := r.update(db).Set(goqu.Record{
		schema.ImageFormattedTableStatusColName:        StatusFailed,
		schema.ImageFormattedTableReservationIDColName: nil,
		schema.ImageFormattedTableRetryAtColName:       retryAfter(formatRetryDelay),
	}).Executor().ExecContext(ctx)

	return errutil.Wrap(err, "release image reservation")
}

func (r formatReservation) update(db formatWriter) *goqu.UpdateDataset {
	return db.Update(schema.ImageFormattedTable).Where(
		schema.ImageFormattedTableImageIDCol.Eq(r.imageID),
		schema.ImageFormattedTableFormatCol.Eq(r.format),
		schema.ImageFormattedTableReservationIDCol.Eq(r.token),
		schema.ImageFormattedTableStatusCol.Eq(StatusProcessing),
	)
}
