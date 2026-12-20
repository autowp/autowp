package items

import (
	"context"
	"fmt"

	"github.com/autowp/goautowp/internal/schema"
)

// NamesBatch keeps Names' nonempty-name filter and language keys for every item.
func (s *Repository) NamesBatch(ctx context.Context, ids []int64) (map[int64]map[string]string, error) {
	result := make(map[int64]map[string]string, len(ids))
	if len(ids) == 0 {
		return result, nil
	}

	var rows []struct {
		ItemID   int64  `db:"item_id"`
		Language string `db:"language"`
		Name     string `db:"name"`
	}

	err := s.db.From(schema.ItemLanguageTable).
		Select(schema.ItemLanguageTableItemIDCol, schema.ItemLanguageTableLanguageCol, schema.ItemLanguageTableNameCol).
		Where(schema.ItemLanguageTableItemIDCol.In(ids), schema.Length(schema.ItemLanguageTableNameCol).Gt(0)).
		ScanStructsContext(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("items.NamesBatch: scan rows: %w", err)
	}

	for _, row := range rows {
		if result[row.ItemID] == nil {
			result[row.ItemID] = make(map[string]string)
		}

		result[row.ItemID][row.Language] = row.Name
	}

	return result, nil
}
