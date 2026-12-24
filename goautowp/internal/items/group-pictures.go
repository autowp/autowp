package items

import (
	"context"
	"fmt"

	"github.com/autowp/goautowp/internal/audit"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
)

// MoveGroupPictures moves only content links to a newly created vehicle or engine.
// The picture's content count does not change. Missing source links abort the whole edit.
func (s *Edit) MoveGroupPictures(ctx context.Context, from, to, userID int64, ids []int64) error {
	var locked []int64

	err := s.tx.From(schema.PictureTable).Select(schema.PictureTableIDCol).
		Where(schema.PictureTableIDCol.In(ids)).Order(schema.PictureTableIDCol.Asc()).
		ForUpdate(goqu.Wait).ScanValsContext(ctx, &locked)
	if err != nil {
		return fmt.Errorf("lock group pictures: %w", err)
	}

	if len(locked) != len(ids) {
		return ErrItemNotFound
	}

	result, err := s.tx.Update(schema.PictureItemTable).Set(goqu.Record{
		schema.PictureItemTableItemIDColName: to, schema.PictureItemTableAddUserIDColName: userID,
	}).Where(schema.PictureItemTablePictureIDCol.In(ids), schema.PictureItemTableItemIDCol.Eq(from),
		schema.PictureItemTableTypeCol.Eq(schema.PictureItemTypeContent)).Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("move group pictures: %w", err)
	}

	n, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count moved pictures: %w", err)
	}

	if n != int64(len(ids)) {
		return ErrItemNotFound
	}

	for _, id := range locked {
		if err := s.Record(ctx, audit.Event{
			UserID: userID, Message: fmt.Sprintf("Картинка %d перемещена из %d в %d", id, from, to),
			Pictures: []int64{id}, Items: []int64{from, to},
		}); err != nil {
			return err
		}
	}

	return nil
}
