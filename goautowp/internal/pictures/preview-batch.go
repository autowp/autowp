package pictures

import (
	"context"
	"fmt"

	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
)

// PreviewSelection keeps the same owner column for counting and ranking photos.
type PreviewSelection struct {
	options *query.PictureListOptions
	owner   exp.IdentifierExpression
}

func NewPreviewSelection(options *query.PictureListOptions, exact bool) PreviewSelection {
	filter := options.Clone()
	if filter == nil {
		filter = &query.PictureListOptions{}
	}

	if filter.PictureItem == nil {
		filter.PictureItem = &query.PictureItemListOptions{}
	}

	link := filter.PictureItem
	alias := filter.PictureItemAlias(query.PictureAlias, 0)

	if exact {
		link.ItemID = 0

		return PreviewSelection{filter, goqu.T(alias).Col(schema.PictureItemTableItemIDColName)}
	}

	if link.ItemParentCacheAncestor == nil {
		link.ItemParentCacheAncestor = &query.ItemParentCacheListOptions{}
	}

	link.ItemParentCacheAncestor.ParentID = 0
	link.ItemParentCacheAncestor.ItemsByItemID = &query.ItemListOptions{}
	cache := link.ItemParentCacheAncestorAlias(alias)

	return PreviewSelection{filter, goqu.T(cache).Col(schema.ItemParentCacheTableParentIDColName)}
}

func (s *Repository) PreviewCounts(
	ctx context.Context,
	selection PreviewSelection,
	ids []int64,
) (map[int64]int32, error) {
	counts := make(map[int64]int32, len(ids))
	if len(ids) == 0 {
		return counts, nil
	}

	dataset, err := selection.options.Select(s.db, query.PictureAlias)
	if err != nil {
		return nil, fmt.Errorf("select preview counts: %w", err)
	}

	var rows []struct {
		Owner int64 `db:"preview_owner"`
		Total int32 `db:"preview_total"`
	}

	id := goqu.T(query.PictureAlias).Col(schema.PictureTableIDColName)

	err = dataset.Select(selection.owner.As("preview_owner"), goqu.COUNT(goqu.DISTINCT(id)).As("preview_total")).
		Where(selection.owner.In(ids)).GroupBy(selection.owner).ScanStructsContext(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("count previews by item: %w", err)
	}

	for _, row := range rows {
		counts[row.Owner] = row.Total
	}

	return counts, nil
}

type PreviewCandidates map[int64]map[int32][]*schema.PictureRow

// PreviewCandidates ranks the first N distinct photos per item and perspective group. At most N-1
// can already have been chosen when filling the last of N slots.
func (s *Repository) PreviewCandidates(
	ctx context.Context,
	selection PreviewSelection,
	ids []int64,
	groups []int32,
	limit int,
) (PreviewCandidates, error) {
	filter := selection.options.Clone()
	if len(groups) > 0 {
		filter.PictureItem.PerspectiveGroupPerspective = &query.PerspectiveGroupPerspectiveListOptions{}
	}

	return s.rankedPreviews(
		ctx,
		PreviewSelection{filter, selection.owner},
		ids,
		groups,
		limit,
		OrderByPerspectivesGroupPerspectives,
	)
}

func (s *Repository) EnginePreviews(ctx context.Context, ids []int64, limit int) (PreviewCandidates, error) {
	options := &query.PictureListOptions{
		Status: schema.PictureStatusAccepted,
		PictureItem: &query.PictureItemListOptions{
			PerspectiveID: schema.PerspectiveIDUnderTheHood,
			Item: &query.ItemListOptions{EngineItem: &query.ItemListOptions{
				ItemParentCacheAncestor: &query.ItemParentCacheListOptions{},
			}},
		},
	}
	vehicle := query.AppendItemAlias(options.PictureItemAlias(query.PictureAlias, 0), "i")
	engine := query.AppendItemAlias(vehicle, "")
	cache := query.AppendItemParentCacheAlias(engine, "a")
	owner := goqu.T(cache).Col(schema.ItemParentCacheTableParentIDColName)

	return s.rankedPreviews(ctx, PreviewSelection{options, owner}, ids, nil, limit, OrderByResolutionDesc)
}

func (s *Repository) rankedPreviews(
	ctx context.Context,
	selection PreviewSelection,
	ids []int64,
	groups []int32,
	limit int,
	order OrderBy,
) (PreviewCandidates, error) {
	result := make(PreviewCandidates, len(ids))
	if len(ids) == 0 || limit == 0 {
		return result, nil
	}

	dataset, err := s.PictureSelect(selection.options, nil, order)
	if err != nil {
		return nil, fmt.Errorf(pictureSelectErrorFormat, err)
	}

	owner := selection.owner
	dataset = dataset.Where(owner.In(ids)).SelectAppend(owner.As("preview_owner")).GroupByAppend(owner)
	partition := []any{owner}

	if len(groups) > 0 {
		alias := query.AppendPerspectiveGroupPerspectiveAlias(selection.options.PictureItemAlias(query.PictureAlias, 0))
		group := goqu.T(alias).Col(schema.PerspectiveGroupPerspectiveTableGroupIDColName)
		dataset = dataset.Where(group.In(groups)).SelectAppend(group.As(batchGroupColumn)).GroupByAppend(group)
		partition = append(partition, group)
	} else {
		dataset = dataset.SelectAppend(goqu.V(0).As(batchGroupColumn))
	}

	rank := goqu.ROW_NUMBER().Over(goqu.W().PartitionBy(partition...).OrderBy(windowOrder(dataset)...))
	ranked := dataset.ClearOrder().SelectAppend(rank.As(batchPositionColumn))

	var rows []struct {
		schema.PictureRow

		Owner    int64 `db:"preview_owner"`
		Group    int32 `db:"batch_group"`
		Position int64 `db:"batch_position"`
	}

	const rankedAlias = "ranked"

	err = s.db.From(ranked.As(rankedAlias)).Select(goqu.T(rankedAlias).All()).
		Where(goqu.C(batchPositionColumn).Lte(limit)).
		Order(goqu.C(batchPositionColumn).Asc()).ScanStructsContext(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("rank preview photos by item: %w", err)
	}

	for i := range rows {
		row := &rows[i]
		if result[row.Owner] == nil {
			result[row.Owner] = make(map[int32][]*schema.PictureRow)
		}

		byGroup := result[row.Owner]
		byGroup[row.Group] = append(byGroup[row.Group], &row.PictureRow)
	}

	return result, nil
}
