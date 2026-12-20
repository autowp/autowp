package compliance

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/autowp/goautowp/internal/audit"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
)

var (
	ErrReviewChanged = errors.New("new matches require review")
	errUnchanged     = errors.New("review already applied")
)

func (s *Repository) Acknowledge(ctx context.Context, id, moderator, count int64, lastHit time.Time) error {
	return s.WithAudit(ctx, func(repo *Repository) (audit.Event, error) {
		var row schema.GdprObjectionRow

		found, err := repo.db.From(schema.GdprObjectionTable).
			Where(schema.GdprObjectionTableIDCol.Eq(id)).
			ForUpdate(goqu.Wait).
			ScanStructContext(ctx, &row)
		if err != nil {
			return audit.Event{}, fmt.Errorf("lock objection: %w", err)
		}

		if !found {
			return audit.Event{}, sql.ErrNoRows
		}

		if row.HitCount == 0 {
			return audit.Event{}, errUnchanged
		}

		if int64(row.HitCount) != count || !row.LastHitAt.Valid || !row.LastHitAt.Time.Equal(lastHit) {
			return audit.Event{}, ErrReviewChanged
		}

		_, err = repo.db.Update(schema.GdprObjectionTable).
			Set(goqu.Record{schema.GdprObjectionTableHitCountColName: 0}).
			Where(schema.GdprObjectionTableIDCol.Eq(id)).
			Executor().
			ExecContext(ctx)
		if err != nil {
			return audit.Event{}, fmt.Errorf("clear reviewed hits: %w", err)
		}

		names, err := repo.Names(ctx, id)
		if err != nil {
			return audit.Event{}, err
		}

		return audit.Event{
			UserID: moderator,
			Message: fmt.Sprintf(
				"GDPR: повторное срабатывание по %q (suppression list, реф. %q) отмечено как рассмотренное",
				strings.Join(names, " / "),
				row.Reference,
			),
		}, nil
	})
}

func (s *Repository) ResolveCleanupCandidate(ctx context.Context, id, moderator int64, foundAt time.Time) error {
	return s.WithAudit(ctx, func(repo *Repository) (audit.Event, error) {
		var row schema.GdprObjectionCleanupCandidateRow

		found, err := repo.db.From(schema.GdprObjectionCleanupCandidateTable).
			Where(schema.GdprObjectionCleanupCandidateTableIDCol.Eq(id)).
			ForUpdate(goqu.Wait).
			ScanStructContext(ctx, &row)
		if err != nil {
			return audit.Event{}, fmt.Errorf("lock candidate: %w", err)
		}

		if !found {
			return audit.Event{}, sql.ErrNoRows
		}

		if !row.FoundAt.Equal(foundAt) {
			return audit.Event{}, ErrReviewChanged
		}

		if row.ResolvedAt.Valid {
			return audit.Event{}, errUnchanged
		}

		_, err = repo.db.Update(schema.GdprObjectionCleanupCandidateTable).Set(goqu.Record{
			schema.GdprObjectionCleanupCandidateTableResolvedAtColName: goqu.Func("clock_timestamp"),
			schema.GdprObjectionCleanupCandidateTableResolvedByColName: moderator,
		}).Where(schema.GdprObjectionCleanupCandidateTableIDCol.Eq(id)).Executor().ExecContext(ctx)
		if err != nil {
			return audit.Event{}, fmt.Errorf("resolve candidate: %w", err)
		}

		return audit.Event{
			UserID:  moderator,
			Message: fmt.Sprintf("GDPR: рассмотрено упоминание #%d по обращению #%d", id, row.ObjectionID),
		}, nil
	})
}

func (s *Repository) AddPictureCandidate(ctx context.Context, id, pictureID, moderator int64) error {
	return s.WithAudit(ctx, func(repo *Repository) (audit.Event, error) {
		var locked int64

		found, err := repo.db.Select(schema.PictureTableIDCol).
			From(schema.PictureTable).
			Where(schema.PictureTableIDCol.Eq(pictureID)).
			ForKeyShare(goqu.Wait).
			ScanValContext(ctx, &locked)
		if err != nil {
			return audit.Event{}, fmt.Errorf("lock candidate picture: %w", err)
		}

		if !found {
			return audit.Event{}, sql.ErrNoRows
		}

		var row schema.GdprObjectionRow

		found, err = repo.db.From(schema.GdprObjectionTable).
			Where(schema.GdprObjectionTableIDCol.Eq(id)).
			ForKeyShare(goqu.Wait).
			ScanStructContext(ctx, &row)
		if err != nil {
			return audit.Event{}, fmt.Errorf("lock candidate objection: %w", err)
		}

		if !found {
			return audit.Event{}, sql.ErrNoRows
		}

		var candidateID int64

		added, err := repo.db.Insert(schema.GdprObjectionCleanupCandidateTable).
			Rows(pictureCandidate(id, pictureID)).
			OnConflict(goqu.DoNothing()).
			Returning(schema.GdprObjectionCleanupCandidateTableIDCol).
			Executor().
			ScanValContext(ctx, &candidateID)
		if err != nil {
			return audit.Event{}, fmt.Errorf("add picture candidate: %w", err)
		}

		if !added {
			return audit.Event{}, errUnchanged
		}

		names, err := repo.Names(ctx, id)
		if err != nil {
			return audit.Event{}, err
		}

		return audit.Event{
			UserID: moderator,
			Message: fmt.Sprintf(
				"GDPR: фото #%d вручную добавлено в cleanup candidates по %q (suppression list, реф. %q)",
				pictureID,
				strings.Join(names, " / "),
				row.Reference,
			),
			Pictures: []int64{pictureID},
		}, nil
	})
}
