package pictures

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/autowp/goautowp/internal/audit"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
)

var ErrStatusChanged = errors.New("picture status changed")

func (s *Repository) Accept(
	ctx context.Context,
	id, moderator int64,
	expected schema.PictureStatus,
) (bool, bool, error) {
	prior, changed, err := s.moderate(ctx, id, moderator, expected, schema.PictureStatusAccepted)
	if err != nil || !changed {
		return false, false, err
	}

	first := !prior.AcceptDatetime.Valid
	if first {
		s.afterFirstAcceptance(ctx, id, prior.OwnerID, moderator)
	}

	return first, true, nil
}

func (s *Repository) QueueRemove(
	ctx context.Context,
	id, moderator int64,
	expected schema.PictureStatus,
) (bool, error) {
	_, changed, err := s.moderate(ctx, id, moderator, expected, schema.PictureStatusRemoving)
	if err != nil || !changed {
		return false, err
	}

	s.afterRemoval(ctx, id, moderator)

	return true, nil
}

// Recheck the status used for authorization after waiting for concurrent moderation.
func (s *Repository) moderate(
	ctx context.Context,
	id, moderator int64,
	expected, target schema.PictureStatus,
) (*schema.PictureRow, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, fmt.Errorf("begin picture moderation: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var prior schema.PictureRow

	found, err := tx.Select(schema.PictureTableStatusCol,
		schema.PictureTableAcceptDatetimeCol, schema.PictureTableOwnerIDCol).
		From(schema.PictureTable).
		Where(schema.PictureTableIDCol.Eq(id)).
		ForUpdate(goqu.Wait).
		ScanStructContext(ctx, &prior)
	if err != nil {
		return nil, false, fmt.Errorf("lock picture for moderation: %w", err)
	}

	if !found {
		return nil, false, sql.ErrNoRows
	}

	if prior.Status == target {
		return nil, false, nil
	}

	if prior.Status != expected {
		return nil, false, ErrStatusChanged
	}

	rec := removalRecord(moderator)
	message := fmt.Sprintf("Картинка `%d` поставлена в очередь на удаление", id)

	if target == schema.PictureStatusAccepted {
		rec = goqu.Record{
			schema.PictureTableStatusColName:             target,
			schema.PictureTableChangeStatusUserIDColName: moderator,
		}
		if !prior.AcceptDatetime.Valid {
			rec[schema.PictureTableAcceptDatetimeColName] = schema.Now()
		}

		message = fmt.Sprintf("Картинка `%d` принята", id)
	}

	_, err = tx.Update(schema.PictureTable).Set(rec).Where(schema.PictureTableIDCol.Eq(id)).Executor().ExecContext(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("moderate picture: %w", err)
	}

	if prior.OwnerID.Valid {
		if err := refreshPictureOwners(ctx, tx, prior.OwnerID); err != nil {
			return nil, false, err
		}
	}

	if err := audit.AddTx(
		ctx,
		tx,
		audit.Event{UserID: moderator, Message: message, Pictures: []int64{id}},
	); err != nil {
		return nil, false, fmt.Errorf("record picture moderation: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, false, fmt.Errorf("commit picture moderation: %w", err)
	}

	return &prior, true, nil
}

func (s *Repository) afterFirstAcceptance(ctx context.Context, id int64, owner sql.NullInt64, moderator int64) {
	followup, cancel := context.WithTimeout(context.WithoutCancel(ctx), pictureWriteTimeout)
	defer cancel()

	if err := s.afterPictureAccepted(followup); err != nil {
		logging.Errorf("broadcast accepted picture %d: %s", id, err)
	}

	if err := s.afterPictureAcceptedAchievements(followup, owner, moderator); err != nil {
		logging.Errorf("award accepted picture %d: %s", id, err)
	}
}

func (s *Repository) afterRemoval(ctx context.Context, id, moderator int64) {
	followup, cancel := context.WithTimeout(context.WithoutCancel(ctx), pictureWriteTimeout)
	defer cancel()

	if err := s.afterPictureQueuedForRemoval(followup, moderator); err != nil {
		logging.Errorf("award removal of picture %d: %s", id, err)
	}
}
