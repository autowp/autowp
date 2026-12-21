package pictures

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
)

// GroupedPictures retains each selection's filters, ordering and limit. A
// window ordinal lets the outer UNION ALL preserve the order within each group.
func (s *Repository) GroupedPictures(
	ctx context.Context, groups map[int64]*query.PictureListOptions, fields *PictureFields, order OrderBy,
) (map[int64][]*schema.PictureRow, error) {
	result := make(map[int64][]*schema.PictureRow, len(groups))

	var combined *goqu.SelectDataset

	for _, id := range slices.Sorted(maps.Keys(groups)) {
		options := groups[id]

		selection, err := s.PictureSelect(options, fields, order)
		if err != nil {
			return nil, fmt.Errorf(pictureSelectErrorFormat, err)
		}

		selection = selection.SelectAppend(goqu.V(id).As("batch_group"),
			goqu.ROW_NUMBER().Over(goqu.W().OrderBy(windowOrder(selection)...)).As("batch_position"))
		if options.Limit > 0 {
			selection = selection.Limit(uint(options.Limit))
		}
		// Wrapping isolates ORDER BY and LIMIT from the neighboring group queries.
		part := s.db.From(selection.As("selection")).Select(goqu.Star())
		if combined == nil {
			combined = part
		} else {
			combined = combined.UnionAll(part)
		}
	}

	if combined == nil {
		return result, nil
	}

	var rows []struct {
		schema.PictureRow

		GroupID  int64 `db:"batch_group"`
		Position int64 `db:"batch_position"`
	}

	err := s.db.From(combined.As("batch")).Select(goqu.Star()).
		Order(goqu.C("batch_group").Asc(), goqu.C("batch_position").Asc()).ScanStructsContext(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("pictures.GroupedPictures: scan rows: %w", err)
	}

	for _, row := range rows {
		picture := row.PictureRow
		result[row.GroupID] = append(result[row.GroupID], &picture)
	}

	return result, nil
}

// PerspectiveCandidates ranks each group independently, preserving the same
// ordering as a single-group lookup. The caller picks in page order.
func (s *Repository) PerspectiveCandidates(
	ctx context.Context,
	options *query.PictureListOptions,
	groups []int32,
) (map[int32][]*schema.PictureRow, error) {
	result := make(map[int32][]*schema.PictureRow, len(groups))
	if len(groups) == 0 {
		return result, nil
	}

	if options == nil || options.PictureItem == nil {
		return nil, errJoinNeededToSortByPerspective
	}

	filter := options.Clone()
	filter.PictureItem.PerspectiveGroupPerspective = &query.PerspectiveGroupPerspectiveListOptions{}

	selection, err := s.PictureSelect(filter, nil, OrderByPerspectivesGroupPerspectives)
	if err != nil {
		return nil, fmt.Errorf(pictureSelectErrorFormat, err)
	}

	alias := query.AppendPerspectiveGroupPerspectiveAlias(filter.PictureItemAlias(query.PictureAlias, 0))
	group := goqu.T(alias).Col(schema.PerspectiveGroupPerspectiveTableGroupIDColName)

	selection = selection.Where(group.In(groups))
	if !filter.IsIDUnique() {
		selection = selection.GroupByAppend(group)
	}

	const (
		groupAlias = "batch_group"
		rankAlias  = "batch_position"
	)

	ranked := selection.ClearOrder().SelectAppend(group.As(groupAlias),
		goqu.ROW_NUMBER().Over(goqu.W().PartitionBy(group).OrderBy(windowOrder(selection)...)).As(rankAlias))

	var rows []struct {
		schema.PictureRow

		GroupID  int32 `db:"batch_group"`
		Position int64 `db:"batch_position"`
	}
	// At most N-1 photos can already have been taken by earlier groups.
	err = s.db.From(ranked.As("ranked")).Select(goqu.Star()).
		Where(goqu.C(rankAlias).Lte(len(groups))).Order(goqu.C(rankAlias).Asc()).ScanStructsContext(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("rank perspective candidates: %w", err)
	}

	for i := range rows {
		row := &rows[i]
		result[row.GroupID] = append(result[row.GroupID], &row.PictureRow)
	}

	return result, nil
}

func windowOrder(selection *goqu.SelectDataset) []any {
	var order []any

	if selection.GetClauses().HasOrder() {
		for _, column := range selection.GetClauses().Order().Columns() {
			order = append(order, column)
		}
	}

	return order
}

// SpecificationPreviews selects the first accepted picture for each ancestor in the requested perspective order.
func (s *Repository) SpecificationPreviews(
	ctx context.Context, ids []int64, order OrderBy,
) (map[int64]*schema.PictureRow, error) {
	result := make(map[int64]*schema.PictureRow, len(ids))
	if len(ids) == 0 {
		return result, nil
	}

	options := &query.PictureListOptions{
		Status: schema.PictureStatusAccepted,
		PictureItem: &query.PictureItemListOptions{
			ItemParentCacheAncestor: &query.ItemParentCacheListOptions{ParentIDs: ids},
		},
	}

	selection, err := s.PictureSelect(options, nil, order)
	if err != nil {
		return nil, err
	}

	cacheAlias := options.PictureItem.ItemParentCacheAncestorAlias(options.PictureItemAlias(query.PictureAlias, 0))
	parent := goqu.T(cacheAlias).Col(schema.ItemParentCacheTableParentIDColName)
	picture := goqu.T(query.PictureAlias)
	selection = selection.Select(parent, picture.Col(schema.PictureTableIDColName),
		picture.Col(schema.PictureTableIdentityColName), picture.Col(schema.PictureTableImageIDColName)).
		GroupByAppend(parent).
		Distinct(parent).OrderPrepend(parent.Asc()).OrderAppend(picture.Col(schema.PictureTableIDColName).Asc())

	var rows []struct {
		schema.PictureRow

		ParentID int64 `db:"parent_id"`
	}

	if err := selection.ScanStructsContext(ctx, &rows); err != nil {
		return nil, fmt.Errorf("select specification previews: %w", err)
	}

	for i := range rows {
		result[rows[i].ParentID] = &rows[i].PictureRow
	}

	return result, nil
}
