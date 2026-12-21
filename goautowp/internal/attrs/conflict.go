package attrs

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
)

const (
	weightNone         = 0.0
	weightFirstActual  = 1.0
	weightSecondActual = 0.1
	weightWrong        = -1.0
)

func (s *Repository) ConflictItemNames(
	ctx context.Context,
	rows []schema.AttrsValueRow,
	lang string,
) (map[int64]string, error) {
	names := make(map[int64]string)
	if len(rows) == 0 {
		return names, nil
	}

	for _, row := range rows {
		names[row.ItemID] = ""
	}

	cars, _, err := s.itemsRepository.List(ctx, &query.ItemListOptions{
		ItemIDs: slices.Collect(maps.Keys(names)), Language: lang,
	}, &items.ItemFields{NameHTML: true}, items.OrderByNone, false)
	if err != nil {
		return nil, fmt.Errorf("load conflict items: %w", err)
	}

	for _, car := range cars {
		name, err := s.nameFormatter.FormatHTML(specificationNameOptions(car), lang)
		if err != nil {
			return nil, fmt.Errorf("format conflict item name: %w", err)
		}

		names[car.ID] = name
	}

	return names, nil
}
