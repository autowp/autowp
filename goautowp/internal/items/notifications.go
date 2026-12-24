package items

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
)

// Notification snapshots the names and changes before another edit can overwrite them.
type Notification struct {
	Item     *Item
	From     *Item
	To       *Item
	Previous *Item
	OldName  string
	NewName  string
	Language string
	Changes  []string
}

func (event Notification) IDs() []int64 {
	ids := []int64{event.Item.ID}
	for _, parent := range []*Item{event.From, event.To} {
		if parent != nil {
			ids = append(ids, parent.ID)
		}
	}

	return ids
}

// QueueNotification runs on the transaction-bound repository used for the audit.
func (s *Repository) QueueNotification(ctx context.Context, editor int64, event Notification) error {
	data, err := json.Marshal(event.payload())
	if err != nil {
		return fmt.Errorf("encode catalogue change: %w", err)
	}

	var id int64

	_, err = s.db.Insert(schema.ItemNotification).
		Cols(schema.ItemNotificationEditorCol.GetCol(), schema.ItemNotificationPayloadCol.GetCol()).
		Vals(goqu.Vals{editor, string(data)}).
		Returning(schema.ItemNotificationIDCol).
		Executor().
		ScanValContext(ctx, &id)
	if err != nil {
		return fmt.Errorf("insert catalogue change: %w", err)
	}

	subscribers := s.db.From(schema.UserItemSubscribeTable).Select(schema.UserItemSubscribeTableUserIDCol).
		Where(schema.UserItemSubscribeTableItemIDCol.In(event.IDs()))
	targets := s.db.From(schema.UserTable).Select(goqu.V(id), schema.UserTableIDCol).
		Where(schema.UserTableIDCol.In(subscribers), schema.UserTableIDCol.Neq(editor), schema.UserTableDeletedCol.IsFalse())

	res, err := s.db.Insert(schema.ItemRecipient).
		Cols(schema.ItemRecipientEventCol.GetCol(), schema.ItemRecipientUserCol.GetCol()).
		FromQuery(targets).
		Executor().
		ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("snapshot catalogue recipients: %w", err)
	}

	count, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("count catalogue recipients: %w", err)
	}

	if count == 0 {
		_, err = s.db.Delete(schema.ItemNotification).
			Where(schema.ItemNotificationIDCol.Eq(id)).
			Executor().
			ExecContext(ctx)
	}

	return errutil.Wrap(err, "discard empty catalogue change")
}
