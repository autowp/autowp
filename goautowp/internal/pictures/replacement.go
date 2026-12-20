package pictures

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/autowp/goautowp/internal/audit"
	"github.com/autowp/goautowp/internal/comments"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
)

var ErrInvalidReplacement = errors.New("invalid picture replacement")

// PictureReplacement captures both rows before the change, including the owners to notify.
type PictureReplacement struct {
	Incoming, Outgoing schema.PictureRow
}

func (s *Repository) AcceptReplacement(ctx context.Context, id, moderator int64) (*PictureReplacement, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin picture replacement: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	pair, err := lockReplacement(ctx, tx, id)
	if err != nil {
		return nil, err
	}

	if err := pair.apply(ctx, tx, moderator); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit picture replacement: %w", err)
	}

	s.afterReplacement(ctx, pair, moderator)

	return pair, nil
}

func lockReplacement(ctx context.Context, tx *goqu.TxDatabase, id int64) (*PictureReplacement, error) {
	var old int64

	found, err := tx.Select(schema.PictureTableReplacePictureIDCol).From(schema.PictureTable).
		Where(schema.PictureTableIDCol.Eq(id), schema.PictureTableReplacePictureIDCol.IsNotNull()).
		ScanValContext(ctx, &old)
	if err != nil {
		return nil, fmt.Errorf("find replacement: %w", err)
	}

	if !found {
		return nil, sql.ErrNoRows
	}

	if old == id {
		return nil, ErrInvalidReplacement
	}

	// Lock in ID order, then recheck the proposal in case another moderator acted first.
	var rows []schema.PictureRow

	err = tx.Select(
		schema.PictureTableIDCol,
		schema.PictureTableStatusCol,
		schema.PictureTableOwnerIDCol,
		schema.PictureTableReplacePictureIDCol,
		schema.PictureTableIdentityCol,
		schema.PictureTableAcceptDatetimeCol,
		schema.PictureTableAuthorSuppressionIDCol,
	).From(schema.PictureTable).Where(schema.PictureTableIDCol.In(id, old)).
		Order(schema.PictureTableIDCol.Asc()).ForUpdate(goqu.Wait).ScanStructsContext(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("lock replacement pictures: %w", err)
	}

	if len(rows) != 2 {
		return nil, sql.ErrNoRows
	}

	if rows[0].ID != id {
		rows[0], rows[1] = rows[1], rows[0]
	}

	pair := &PictureReplacement{Incoming: rows[0], Outgoing: rows[1]}
	if !pair.Incoming.ReplacePictureID.Valid || pair.Incoming.ReplacePictureID.Int64 != old {
		return nil, sql.ErrNoRows
	}

	if !pair.allowed() {
		return nil, ErrInvalidReplacement
	}

	return pair, nil
}

func (p *PictureReplacement) allowed() bool {
	return (p.Incoming.Status == schema.PictureStatusAccepted || p.Incoming.Status == schema.PictureStatusInbox) &&
		(p.Outgoing.Status == schema.PictureStatusAccepted || p.Outgoing.Status == schema.PictureStatusInbox ||
			p.Outgoing.Status == schema.PictureStatusRemoving)
}

func (p *PictureReplacement) apply(ctx context.Context, tx *goqu.TxDatabase, moderator int64) error {
	rec := goqu.Record{schema.PictureTableReplacePictureIDColName: nil}
	if p.Incoming.Status != schema.PictureStatusAccepted {
		rec[schema.PictureTableStatusColName] = schema.PictureStatusAccepted

		rec[schema.PictureTableChangeStatusUserIDColName] = moderator
		if !p.Incoming.AcceptDatetime.Valid {
			rec[schema.PictureTableAcceptDatetimeColName] = schema.Now()
		}
	}
	// Keep the withheld-author notice when the original leaves the catalogue.
	if p.Outgoing.AuthorSuppressionID.Valid {
		rec[schema.PictureTableAuthorSuppressionIDColName] = p.Outgoing.AuthorSuppressionID.Int32
	}

	_, err := tx.Update(schema.PictureTable).
		Set(rec).
		Where(schema.PictureTableIDCol.Eq(p.Incoming.ID)).
		Executor().
		ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("accept replacement: %w", err)
	}

	if p.Outgoing.Status != schema.PictureStatusRemoving {
		_, err = tx.Update(schema.PictureTable).
			Set(removalRecord(moderator)).
			Where(schema.PictureTableIDCol.Eq(p.Outgoing.ID)).
			Executor().
			ExecContext(ctx)
		if err != nil {
			return fmt.Errorf("retire replaced picture: %w", err)
		}
	}

	if err := comments.MovePictureMessagesTx(ctx, tx, p.Outgoing.ID, p.Incoming.ID); err != nil {
		return fmt.Errorf("transfer discussion: %w", err)
	}

	if err := p.refreshOwners(ctx, tx); err != nil {
		return err
	}

	return errutil.Wrap(
		audit.AddTx(
			ctx,
			tx,
			audit.Event{
				UserID:   moderator,
				Message:  fmt.Sprintf("Замена %d на %d", p.Outgoing.ID, p.Incoming.ID),
				Pictures: []int64{p.Outgoing.ID, p.Incoming.ID},
			},
		),
		"record replacement",
	)
}

func (p *PictureReplacement) refreshOwners(ctx context.Context, tx *goqu.TxDatabase) error {
	owners := schema.UserTableIDCol.In(p.Incoming.OwnerID, p.Outgoing.OwnerID)

	_, err := tx.Select(schema.UserTableIDCol).From(schema.UserTable).Where(owners).
		Order(schema.UserTableIDCol.Asc()).ForNoKeyUpdate(goqu.Wait).Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("lock picture owners: %w", err)
	}

	count := tx.Select(goqu.COUNT(goqu.Star())).From(schema.PictureTable).
		Where(schema.PictureTableOwnerIDCol.Eq(schema.UserTableIDCol),
			schema.PictureTableStatusCol.Eq(schema.PictureStatusAccepted))
	_, err = tx.Update(schema.UserTable).
		Set(goqu.Record{schema.UserTablePicturesTotalColName: count}).
		Where(owners).
		Executor().
		ExecContext(ctx)

	return errutil.Wrap(err, "refresh replacement owner counts")
}

func (s *Repository) afterReplacement(ctx context.Context, pair *PictureReplacement, moderator int64) {
	followup, cancel := context.WithTimeout(context.WithoutCancel(ctx), pictureWriteTimeout)
	defer cancel()

	if pair.Incoming.Status != schema.PictureStatusAccepted && !pair.Incoming.AcceptDatetime.Valid {
		if err := s.afterPictureAccepted(followup); err != nil {
			logging.Errorf("broadcast accepted replacement %d: %s", pair.Incoming.ID, err)
		}

		if err := s.afterPictureAcceptedAchievements(followup, pair.Incoming.OwnerID, moderator); err != nil {
			logging.Errorf("award accepted replacement %d: %s", pair.Incoming.ID, err)
		}
	}

	if pair.Outgoing.Status != schema.PictureStatusRemoving {
		if err := s.afterPictureQueuedForRemoval(followup, moderator); err != nil {
			logging.Errorf("award replaced picture removal %d: %s", pair.Outgoing.ID, err)
		}
	}
}

func removalRecord(userID int64) goqu.Record {
	return goqu.Record{
		schema.PictureTableStatusColName:             schema.PictureStatusRemoving,
		schema.PictureTableRemovingDateColName:       schema.Now(),
		schema.PictureTableChangeStatusUserIDColName: userID,
	}
}
