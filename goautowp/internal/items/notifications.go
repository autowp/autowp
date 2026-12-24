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
	EngineNames map[int64]map[string]string
	Item        *Item
	From        *Item
	To          *Item
	Previous    *Item
	OldName     string
	NewName     string
	Language    string
	Changes     []string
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

	const (
		audience = "audience"
		queued   = "queued"
	)

	subscribers := s.db.From(schema.UserItemSubscribeTable).
		Join(schema.UserTable, goqu.On(schema.UserTableIDCol.Eq(schema.UserItemSubscribeTableUserIDCol))).
		Select(schema.UserItemSubscribeTableUserIDCol,
			goqu.Func("array_agg",
				schema.UserItemSubscribeTableGenerationCol).As(schema.ItemRecipientGenerationsColName)).
		Where(schema.UserItemSubscribeTableItemIDCol.In(event.IDs()),
			schema.UserTableIDCol.Neq(editor),
			schema.UserTableDeletedCol.IsFalse()).
		GroupBy(schema.UserItemSubscribeTableUserIDCol)
	eventInsert := s.db.Insert(schema.ItemNotification).
		Cols(schema.ItemNotificationEditorCol.GetCol(), schema.ItemNotificationPayloadCol.GetCol()).
		FromQuery(s.db.From(goqu.T(audience)).Select(goqu.V(editor), goqu.V(string(data))).Limit(1)).
		Returning(schema.ItemNotificationIDCol)
	targets := s.db.From(goqu.T(queued), goqu.T(audience)).
		Select(goqu.T(queued).Col(schema.ItemNotificationIDCol.GetCol()),
			goqu.T(audience).Col(schema.UserItemSubscribeTableUserIDColName),
			goqu.T(audience).Col(schema.ItemRecipientGenerationsColName))
	_, err = s.db.Insert(schema.ItemRecipient).With(audience, subscribers).With(queued, eventInsert).
		Cols(schema.ItemRecipientEventCol.GetCol(),
			schema.ItemRecipientUserCol.GetCol(),
			schema.ItemRecipientGenerationsColName).
		FromQuery(targets).Executor().ExecContext(ctx)

	return errutil.Wrap(err, "queue catalogue change and recipients")
}

// SnapshotEngines captures both names for every viewer language in the edit transaction.
func (s *Repository) SnapshotEngines(ctx context.Context, event *Notification) error {
	before, after := event.Previous.EngineItemID, event.Item.EngineItemID
	if before == after {
		return nil
	}

	var rows []struct {
		ID       int64  `db:"item_id"`
		Language string `db:"language"`
		Name     string `db:"name"`
	}

	err := s.db.From(schema.ItemLanguageCacheTable).Select(schema.ItemLanguageCacheTableItemIDCol,
		schema.ItemLanguageCacheTableLanguageCol, schema.ItemLanguageCacheTableNameCol).
		Where(schema.ItemLanguageCacheTableItemIDCol.In(before.Int64, after.Int64)).ScanStructsContext(ctx, &rows)
	if err != nil {
		return fmt.Errorf("snapshot engine names: %w", err)
	}

	event.EngineNames = make(map[int64]map[string]string)
	for _, row := range rows {
		if event.EngineNames[row.ID] == nil {
			event.EngineNames[row.ID] = make(map[string]string)
		}

		event.EngineNames[row.ID][row.Language] = row.Name
	}

	return nil
}

func (event Notification) EngineName(id int64, lang string) string {
	if id == 0 {
		return ""
	}

	if name := event.EngineNames[id][NormalizeCacheLanguage(lang)]; name != "" {
		return name
	}

	return fmt.Sprintf("#%d", id)
}
