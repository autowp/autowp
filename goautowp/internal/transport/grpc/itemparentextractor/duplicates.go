package itemparentextractor

import (
	"context"
	"fmt"

	"github.com/autowp/goautowp/api/pb"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/transport/grpc/itemmapper"
)

func (s *Extractor) preloadDuplicates(
	ctx context.Context, rows []*items.ItemParent, fields *pb.ItemFields, parent bool, lang string, user authn.User,
) (map[int64]*pb.Item, error) {
	repository, err := s.itemsRepository(ctx)
	if err != nil {
		return nil, err
	}

	groups := make(map[int64]*query.ItemListOptions, len(rows))
	for index, row := range rows {
		groups[int64(index)] = duplicateItemOptions(row, parent)
	}

	selected, err := repository.GroupedFirst(ctx, groups, itemmapper.FieldsFromProto(fields))
	if err != nil {
		return nil, fmt.Errorf("itemparentextractor.preloadDuplicates: GroupedFirst: %w", err)
	}

	itemRows := make([]*items.Item, 0, len(rows))

	indices := make([]int64, 0, len(rows))
	for index := range rows {
		key := int64(index)
		if len(selected[key]) > 0 {
			itemRows = append(itemRows, selected[key][0])
			indices = append(indices, key)
		}
	}

	extracted, err := s.itemExtractor.ExtractRows(ctx, itemRows, fields, lang, user)
	if err != nil {
		return nil, fmt.Errorf("itemparentextractor.preloadDuplicates: ExtractRows: %w", err)
	}

	result := make(map[int64]*pb.Item, len(extracted))
	for index, row := range extracted {
		result[indices[index]] = row
	}

	return result, nil
}

func duplicateItemOptions(row *items.ItemParent, parent bool) *query.ItemListOptions {
	if parent {
		return &query.ItemListOptions{
			ExcludeID: row.ParentID,
			ItemParentChild: &query.ItemParentListOptions{
				ItemID: row.ItemID,
				Type:   schema.ItemParentTypeDefault,
			},
			ItemParentCacheAncestor: &query.ItemParentCacheListOptions{ParentID: row.ParentID, StockOnly: true},
		}
	}

	return &query.ItemListOptions{
		ExcludeID:                 row.ItemID,
		ItemParentParent:          &query.ItemParentListOptions{ParentID: row.ParentID, Type: row.Type},
		ItemParentCacheDescendant: &query.ItemParentCacheListOptions{ItemID: row.ItemID},
	}
}
