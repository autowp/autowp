package pictures

import (
	"context"
	"database/sql"
	"fmt"
	"slices"

	"github.com/autowp/goautowp/internal/audit"
	"github.com/autowp/goautowp/internal/compliance"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
)

// Edit uses one connection for all reads and writes while the picture is locked.
type Edit struct {
	*Repository

	tx       *goqu.TxDatabase
	original *Repository
	after    []func(context.Context)
}

func (s *Repository) WithEdit(ctx context.Context, id int64, apply func(*Edit) error) error {
	return s.WithItemEdit(ctx, id, nil, apply)
}

// WithItemEdit takes the item lock before the picture, matching SuppressAuthor.
func (s *Repository) WithItemEdit(ctx context.Context, id int64, itemIDs []int64, apply func(*Edit) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin picture edit: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if len(itemIDs) > 0 {
		// The destination is required. The source may have disappeared after a successful move.
		var items []int64

		err := tx.Select(schema.ItemTableIDCol).From(schema.ItemTable).Where(schema.ItemTableIDCol.In(itemIDs)).
			Order(schema.ItemTableIDCol.Asc()).ForKeyShare(goqu.Wait).ScanValsContext(ctx, &items)
		if err != nil {
			return fmt.Errorf("lock linked items: %w", err)
		}

		if !slices.Contains(items, itemIDs[0]) {
			return sql.ErrNoRows
		}
	}

	var locked int64

	found, err := tx.Select(schema.PictureTableIDCol).From(schema.PictureTable).
		Where(schema.PictureTableIDCol.Eq(id)).ForUpdate(goqu.Wait).ScanValContext(ctx, &locked)
	if err != nil {
		return fmt.Errorf("lock picture: %w", err)
	}

	if !found {
		return sql.ErrNoRows
	}

	edit := &Edit{Repository: transactionRepository(tx), tx: tx, original: s}
	if err := apply(edit); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit picture edit: %w", err)
	}

	for _, run := range edit.after {
		runAfterEdit(ctx, run)
	}

	return nil
}

func runAfterEdit(ctx context.Context, run func(context.Context)) {
	followup, cancel := context.WithTimeout(context.WithoutCancel(ctx), pictureWriteTimeout)
	defer cancel()

	run(followup)
}

func (e *Edit) AfterCommit(run func(context.Context)) {
	e.after = append(e.after, run)
}

func (e *Edit) Record(ctx context.Context, event audit.Event) error {
	return errutil.Wrap(audit.AddTx(ctx, e.tx, event), "record picture edit")
}

func (e *Edit) Compliance() *compliance.Repository { return e.complianceRepository }

func (e *Edit) ReturnToInbox(ctx context.Context, pic *schema.PictureRow, userID int64) error {
	message := fmt.Sprintf("Картинка `%d` восстановлена из очереди удаления", pic.ID)
	if pic.Status == schema.PictureStatusAccepted {
		message = fmt.Sprintf(`С картинки %d снят статус "принято"`, pic.ID)
	} else if pic.Status != schema.PictureStatusRemoving {
		return ErrStatusChanged
	}

	_, err := e.tx.Update(schema.PictureTable).Set(goqu.Record{
		schema.PictureTableStatusColName:             schema.PictureStatusInbox,
		schema.PictureTableChangeStatusUserIDColName: userID,
		schema.PictureTableRemovingDateColName:       nil,
	}).Where(schema.PictureTableIDCol.Eq(pic.ID)).Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("return picture to inbox: %w", err)
	}

	if pic.OwnerID.Valid {
		if err := refreshPictureOwners(ctx, e.tx, pic.OwnerID); err != nil {
			return err
		}
	}

	return e.Record(ctx, audit.Event{UserID: userID, Message: message, Pictures: []int64{pic.ID}})
}

func (e *Edit) SaveVoteTemplate(
	ctx context.Context,
	tpl schema.PictureModerVoteTemplateRow,
	owner sql.NullInt64,
) error {
	// A vote may also change the owner's count. Lock users in the same order
	// as replacement before checking for a template shared across pictures.
	_, err := e.tx.Select(schema.UserTableIDCol).From(schema.UserTable).
		Where(schema.UserTableIDCol.In(tpl.UserID, owner)).Order(schema.UserTableIDCol.Asc()).
		ForNoKeyUpdate(goqu.Wait).Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("lock vote template owner: %w", err)
	}

	exists, err := e.IsModerVoteTemplateExists(ctx, tpl.UserID, tpl.Message)
	if err != nil || exists {
		return err
	}

	_, err = e.CreateModerVoteTemplate(ctx, tpl)

	return err
}

func (e *Edit) ClearReplacePicture(ctx context.Context, id, moderator int64) error {
	res, err := e.tx.Update(schema.PictureTable).
		Set(goqu.Record{schema.PictureTableReplacePictureIDColName: nil}).
		Where(schema.PictureTableIDCol.Eq(id), schema.PictureTableReplacePictureIDCol.IsNotNull()).
		Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("clear picture replacement: %w", err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("count cleared replacements: %w", err)
	}

	if affected == 0 {
		return nil
	}

	return e.Record(
		ctx,
		audit.Event{UserID: moderator, Message: fmt.Sprintf("Замена для %d отклонена", id), Pictures: []int64{id}},
	)
}

func (e *Edit) RecordAuthorHit(ctx context.Context, id int64) error {
	var names []string

	err := e.tx.Select(schema.ItemLanguageTableNameCol).From(schema.ItemLanguageTable).Where(
		schema.ItemLanguageTableItemIDCol.Eq(id),
		schema.ItemLanguageTableNameCol.IsNotNull()).
		ScanValsContext(ctx, &names)
	if err != nil {
		return fmt.Errorf("read author spellings: %w", err)
	}

	return errutil.Wrap(e.complianceRepository.RecordAuthorMatches(ctx, names), "record author matches")
}
