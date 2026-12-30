package pictures

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/autowp/goautowp/internal/audit"
	"github.com/autowp/goautowp/internal/comments"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
)

var ErrConflictingSuppression = errors.New("pictures are linked to different author objections")

var ErrReplacementResolved = errors.New("picture replacement has already been resolved")

var ErrReplacementTargetNotFound = errors.New("replacement picture not found")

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

	notify, err := s.replacementAwards(ctx, tx, pair, moderator)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit picture replacement: %w", err)
	}

	if s.invalidateAcceptedPreviews != nil {
		runAfterEdit(ctx, s.invalidateAcceptedPreviews)
	}

	for _, run := range notify {
		run()
	}

	return pair, nil
}

func lockReplacement(ctx context.Context, tx *goqu.TxDatabase, id int64) (*PictureReplacement, error) {
	var old sql.NullInt64

	found, err := tx.Select(schema.PictureTableReplacePictureIDCol).From(schema.PictureTable).
		Where(schema.PictureTableIDCol.Eq(id)).
		ScanValContext(ctx, &old)
	if err != nil {
		return nil, fmt.Errorf("find replacement: %w", err)
	}

	if !found {
		return nil, sql.ErrNoRows
	}

	if !old.Valid {
		return nil, ErrReplacementResolved
	}

	if old.Int64 == id {
		return nil, ErrInvalidReplacement
	}

	// Lock in ID order, then recheck the proposal in case another moderator acted first.
	var rows []schema.PictureRow

	err = tx.Select(
		schema.PictureTableIDCol,
		schema.PictureTableStatusCol,
		schema.PictureTableOwnerIDCol,
		schema.PictureTableReplacePictureIDCol,
		schema.PictureTableWasReplacedCol,
		schema.PictureTableIdentityCol,
		schema.PictureTableAcceptDatetimeCol,
		schema.PictureTableAuthorSuppressionIDCol,
	).From(schema.PictureTable).Where(schema.PictureTableIDCol.In(id, old.Int64)).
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
	if !pair.Incoming.ReplacePictureID.Valid || pair.Incoming.ReplacePictureID.Int64 != old.Int64 ||
		pair.Outgoing.WasReplaced {
		return nil, ErrReplacementResolved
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

	if err := p.applySuppression(ctx, tx, rec); err != nil {
		return err
	}

	_, err := tx.Update(schema.PictureTable).
		Set(rec).
		Where(schema.PictureTableIDCol.Eq(p.Incoming.ID)).
		Executor().
		ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("accept replacement: %w", err)
	}

	retired := goqu.Record{}
	if p.Outgoing.Status != schema.PictureStatusRemoving {
		retired = removalRecord(moderator)
	}

	retired[schema.PictureTableWasReplacedColName] = true

	_, err = tx.Update(schema.PictureTable).
		Set(retired).
		Where(schema.PictureTableIDCol.Eq(p.Outgoing.ID)).
		Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("retire replaced picture: %w", err)
	}

	_, err = tx.Update(schema.PictureTable).
		Set(goqu.Record{schema.PictureTableReplacePictureIDColName: nil}).
		Where(schema.PictureTableReplacePictureIDCol.Eq(p.Outgoing.ID)).Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("clear superseded replacement proposals: %w", err)
	}

	if err := comments.MovePictureMessagesTx(ctx, tx, p.Outgoing.ID, p.Incoming.ID); err != nil {
		return fmt.Errorf("transfer discussion: %w", err)
	}

	if err := refreshPictureOwners(ctx, tx, p.Incoming.OwnerID, p.Outgoing.OwnerID); err != nil {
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

func refreshPictureOwners(ctx context.Context, tx *goqu.TxDatabase, ids ...sql.NullInt64) error {
	owners := schema.UserTableIDCol.In(ids)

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

	return errutil.Wrap(err, "refresh picture owner counts")
}

func (s *Repository) replacementAwards(
	ctx context.Context,
	tx *goqu.TxDatabase,
	pair *PictureReplacement,
	moderator int64,
) ([]func(), error) {
	var notifications []func()

	if pair.Incoming.Status != schema.PictureStatusAccepted && !pair.Incoming.AcceptDatetime.Valid {
		run, err := s.acceptanceTx(ctx, tx, pair.Incoming.ID, pair.Incoming.OwnerID, moderator)
		if err != nil {
			return nil, err
		}

		notifications = append(notifications, run)
	}

	if pair.Outgoing.Status != schema.PictureStatusRemoving && s.awardRemoval != nil {
		run, err := s.awardRemoval(ctx, tx, moderator)
		if err != nil {
			return nil, fmt.Errorf("award replaced picture removal: %w", err)
		}

		notifications = append(notifications, run)
	}

	return notifications, nil
}

func removalRecord(userID int64) goqu.Record {
	return goqu.Record{
		schema.PictureTableStatusColName:             schema.PictureStatusRemoving,
		schema.PictureTableRemovingDateColName:       schema.Now(),
		schema.PictureTableChangeStatusUserIDColName: userID,
	}
}

func (p *PictureReplacement) applySuppression(ctx context.Context, tx *goqu.TxDatabase, rec goqu.Record) error {
	old, current := p.Outgoing.AuthorSuppressionID, p.Incoming.AuthorSuppressionID
	if !old.Valid {
		return nil
	}

	if current.Valid && current.Int32 != old.Int32 {
		return ErrConflictingSuppression
	}

	rec[schema.PictureTableAuthorSuppressionIDColName] = old.Int32
	id := p.Incoming.ID

	_, err := tx.Delete(schema.PictureItemTable).
		Where(schema.PictureItemTablePictureIDCol.Eq(id), schema.PictureItemTableTypeCol.Eq(schema.PictureItemTypeAuthor)).
		Executor().
		ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("remove replacement credits: %w", err)
	}

	_, err = tx.Delete(schema.PictureAuthorSuggestionTable).
		Where(schema.PictureAuthorSuggestionTablePictureIDCol.Eq(id)).
		Executor().
		ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("remove replacement suggestions: %w", err)
	}

	_, err = tx.Insert(schema.AuthorCleanupTable).
		Rows(exifCleanupRecord(int64(old.Int32), id)).
		Executor().
		ExecContext(ctx)

	return errutil.Wrap(err, "schedule replacement EXIF cleanup")
}
