package pictures

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"slices"

	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
)

const previewGroupID = "group_id"

// RelatedGroupPreviews chooses one accepted picture per group, using the same
// aggregate priorities as Picture(..., OrderByAncestorStockFrontFirst).
func (s *Repository) RelatedGroupPreviews(
	ctx context.Context, groups map[int64][]int64,
) (map[int64]*schema.PictureRow, error) {
	result := make(map[int64]*schema.PictureRow, len(groups))

	var membership *goqu.SelectDataset

	parents := make(map[int64]bool)

	for _, groupID := range slices.Sorted(maps.Keys(groups)) {
		for _, parentID := range groups[groupID] {
			pair := s.db.Select(goqu.V(groupID).As(previewGroupID), goqu.V(parentID).As("parent_id"))
			if membership == nil {
				membership = pair
			} else {
				membership = membership.UnionAll(pair)
			}

			parents[parentID] = true
		}
	}

	if membership == nil {
		return result, nil
	}

	options := &query.PictureListOptions{
		Status: schema.PictureStatusAccepted,
		PictureItem: &query.PictureItemListOptions{
			ItemParentCacheAncestor: &query.ItemParentCacheListOptions{
				ParentIDs: slices.Collect(maps.Keys(parents)), ItemsByParentID: &query.ItemListOptions{},
			},
		},
	}

	selection, err := s.PictureSelect(options, nil, OrderByAncestorStockFrontFirst)
	if err != nil {
		return nil, err
	}

	groupTable := goqu.T("preview_groups")
	groupIDCol := groupTable.Col(previewGroupID)
	cacheAlias := options.PictureItem.ItemParentCacheAncestorAlias(options.PictureItemAlias(query.PictureAlias, 0))
	selection = selection.Join(membership.As("preview_groups"), goqu.On(
		goqu.T(cacheAlias).Col(schema.ItemParentCacheTableParentIDColName).Eq(groupTable.Col("parent_id")),
	))

	return scanGroupPreviews(ctx, selection, groupIDCol)
}

// CategoryPreviews ranks accepted content photos independently for each category.
func (s *Repository) CategoryPreviews(ctx context.Context, ids []int64) (map[int64]*schema.PictureRow, error) {
	if len(ids) == 0 {
		return map[int64]*schema.PictureRow{}, nil
	}

	options := &query.PictureListOptions{
		Status: schema.PictureStatusAccepted,
		PictureItem: &query.PictureItemListOptions{
			TypeID:                  schema.PictureItemTypeContent,
			ItemParentCacheAncestor: &query.ItemParentCacheListOptions{ParentIDs: ids},
		},
	}

	selection, err := s.PictureSelect(options, nil, OrderByFrontPerspectives)
	if err != nil {
		return nil, err
	}

	cache := options.PictureItem.ItemParentCacheAncestorAlias(options.PictureItemAlias(query.PictureAlias, 0))
	groupID := goqu.T(cache).Col(schema.ItemParentCacheTableParentIDColName)

	selection = selection.OrderAppend(goqu.T(query.PictureAlias).Col(schema.PictureTableIDColName).Asc())

	return scanGroupPreviews(ctx, selection, groupID)
}

func scanGroupPreviews(
	ctx context.Context,
	selection *goqu.SelectDataset,
	groupIDCol exp.IdentifierExpression,
) (map[int64]*schema.PictureRow, error) {
	result := make(map[int64]*schema.PictureRow)
	selection = selection.Select(
		groupIDCol.As(previewGroupID),
		goqu.T(query.PictureAlias).Col(schema.PictureTableIDColName),
		goqu.T(query.PictureAlias).Col(schema.PictureTableImageIDColName),
	).GroupByAppend(groupIDCol).Distinct(groupIDCol).OrderPrepend(groupIDCol.Asc())

	var rows []struct {
		GroupID int64         `db:"group_id"`
		ID      int64         `db:"id"`
		ImageID sql.NullInt64 `db:"image_id"`
	}

	if err := selection.ScanStructsContext(ctx, &rows); err != nil {
		return nil, fmt.Errorf("pictures.scanGroupPreviews: scan rows: %w", err)
	}

	for _, row := range rows {
		result[row.GroupID] = &schema.PictureRow{ID: row.ID, ImageID: row.ImageID}
	}

	return result, nil
}
