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
	var first, changed bool

	err := s.WithEdit(ctx, id, func(e *Edit) error {
		var err error

		first, changed, err = e.Accept(ctx, id, moderator, expected)

		return err
	})

	return first && err == nil, changed && err == nil, err
}

func (s *Repository) QueueRemove(
	ctx context.Context,
	id, moderator int64,
	expected schema.PictureStatus,
) (bool, error) {
	var changed bool

	err := s.WithEdit(ctx, id, func(e *Edit) error {
		var err error

		changed, err = e.QueueRemove(ctx, id, moderator, expected)

		return err
	})

	return changed && err == nil, err
}

func (s *Edit) Accept(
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
		notify, err := s.original.acceptanceTx(ctx, s.tx, id, prior.OwnerID, moderator)
		if err != nil {
			return false, false, err
		}

		s.AfterCommit(func(context.Context) { notify() })
	}

	return first, true, nil
}

func (s *Edit) QueueRemove(
	ctx context.Context,
	id, moderator int64,
	expected schema.PictureStatus,
) (bool, error) {
	_, changed, err := s.moderate(ctx, id, moderator, expected, schema.PictureStatusRemoving)
	if err != nil || !changed {
		return false, err
	}

	if s.original.awardRemoval != nil {
		notify, err := s.original.awardRemoval(ctx, s.tx, moderator)
		if err != nil {
			return false, fmt.Errorf("award picture removal: %w", err)
		}

		s.AfterCommit(func(context.Context) { notify() })
	}

	return true, nil
}

// Recheck the status used for authorization after waiting for concurrent moderation.
func (s *Edit) moderate(
	ctx context.Context,
	id, moderator int64,
	expected, target schema.PictureStatus,
) (*schema.PictureRow, bool, error) {
	tx := s.tx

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

	if (prior.Status == schema.PictureStatusAccepted || target == schema.PictureStatusAccepted) &&
		s.original.invalidateAcceptedPreviews != nil {
		s.AfterCommit(s.original.invalidateAcceptedPreviews)
	}

	return &prior, true, nil
}

func (s *Repository) acceptanceTx(
	ctx context.Context,
	tx *goqu.TxDatabase,
	id int64,
	owner sql.NullInt64,
	moderator int64,
) (func(), error) {
	if err := queuePictureRecipients(ctx, tx, id, schema.PictureStatusAccepted); err != nil {
		return nil, err
	}

	var notify func()

	if s.awardAcceptance != nil {
		var err error

		notify, err = s.awardAcceptance(ctx, tx, owner, moderator)
		if err != nil {
			return nil, fmt.Errorf("award picture acceptance: %w", err)
		}
	}

	return func() {
		followup, cancel := context.WithTimeout(context.WithoutCancel(ctx), pictureWriteTimeout)
		defer cancel()

		if err := s.afterPictureAccepted(followup); err != nil {
			logging.Errorf("broadcast accepted picture %d: %s", id, err)
		}

		if notify != nil {
			notify()
		}
	}, nil
}
