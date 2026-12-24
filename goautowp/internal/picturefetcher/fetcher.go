package picturefetcher

import (
	"context"
	"fmt"
	"slices"

	"github.com/autowp/goautowp/internal/pictures"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
)

const largeFormatThreshold = 30

type Fetcher struct {
	picturesRepository *pictures.Repository
}

type Result struct {
	LargeFormat   bool
	Pictures      []*Picture
	TotalPictures int32
}

type Picture struct {
	IsVehicleHood bool
	Row           *schema.PictureRow
}

type Options struct {
	ListOptions         *query.PictureListOptions
	PerspectivePageID   int32
	OnlyExactlyPictures bool
}

func selectPerspectives(groups []int32, candidates map[int32][]*schema.PictureRow) ([]*schema.PictureRow, []int64) {
	rows := make([]*schema.PictureRow, len(groups))

	used := make([]int64, 0, len(groups))
	for i, group := range groups {
		for _, row := range candidates[group] {
			if !slices.Contains(used, row.ID) {
				rows[i] = row
				used = append(used, row.ID)

				break
			}
		}
	}

	return rows, used
}

func New(
	picturesRepository *pictures.Repository,
) *Fetcher {
	return &Fetcher{
		picturesRepository: picturesRepository,
	}
}

func (s *Fetcher) Fetch(ctx context.Context, item schema.ItemRow, options Options) (*Result, error) {
	results, err := s.FetchBatch(ctx, []schema.ItemRow{item}, options)
	if err != nil {
		return nil, err
	}

	return results[0], nil
}

// FetchBatch shares the count and candidate queries across items using the same layout.
func (s *Fetcher) FetchBatch(ctx context.Context, items []schema.ItemRow, options Options) ([]*Result, error) {
	selection := pictures.NewPreviewSelection(options.ListOptions, options.OnlyExactlyPictures)

	ids := make([]int64, 0, len(items))
	for _, item := range items {
		if item.ID > 0 {
			ids = append(ids, item.ID)
		}
	}

	counts, err := s.picturesRepository.PreviewCounts(ctx, selection, ids)
	if err != nil {
		return nil, fmt.Errorf("fetch preview counts: %w", err)
	}

	results := make([]*Result, len(items))
	pages := make(map[int32][]int)

	for index, item := range items {
		total := counts[item.ID]
		page := options.PerspectivePageID

		large := page <= 0 && total > largeFormatThreshold
		if page <= 0 {
			page = 4
			if large {
				page = 5
			}
		}

		results[index] = &Result{TotalPictures: total, LargeFormat: large}
		pages[page] = append(pages[page], index)
	}

	for page, indices := range pages {
		groups, err := s.picturesRepository.PerspectivePageGroupIDs(ctx, page)
		if err != nil {
			return nil, fmt.Errorf("load preview groups: %w", err)
		}

		batch := make([]previewItem, 0, len(indices))
		for _, index := range indices {
			batch = append(batch, previewItem{items[index], results[index]})
		}

		if err := s.fillPage(ctx, selection, batch, groups); err != nil {
			return nil, err
		}
	}

	return results, nil
}

type previewItem struct {
	item   schema.ItemRow
	result *Result
}

func previewIDs(batch []previewItem) []int64 {
	var ids []int64

	for _, entry := range batch {
		if entry.result.TotalPictures > 0 {
			ids = append(ids, entry.item.ID)
		}
	}

	return ids
}

func (s *Fetcher) fillPage(
	ctx context.Context,
	selection pictures.PreviewSelection,
	batch []previewItem,
	groups []int32,
) error {
	candidates, err := s.picturesRepository.PreviewCandidates(ctx, selection, previewIDs(batch), groups, len(groups))
	if err != nil {
		return fmt.Errorf("load ranked perspectives: %w", err)
	}

	var missing []int64

	for _, entry := range batch {
		rows, used := selectPerspectives(groups, candidates[entry.item.ID])

		entry.result.Pictures = make([]*Picture, len(rows))
		for index, row := range rows {
			if row != nil {
				entry.result.Pictures[index] = &Picture{Row: row}
			}
		}

		if len(used) < len(groups) && len(used) < int(entry.result.TotalPictures) {
			missing = append(missing, entry.item.ID)
		}
	}

	extra, err := s.picturesRepository.PreviewCandidates(ctx, selection, missing, nil, len(groups))
	if err != nil {
		return fmt.Errorf("load additional previews: %w", err)
	}

	var engines []int64

	for _, entry := range batch {
		entry.fillSlots(extra[entry.item.ID][0], false)

		if entry.item.ItemTypeID == schema.ItemTableItemTypeIDEngine && slices.Contains(entry.result.Pictures, nil) {
			engines = append(engines, entry.item.ID)
		}
	}

	hoods, err := s.picturesRepository.EnginePreviews(ctx, engines, len(groups))
	if err != nil {
		return fmt.Errorf("load engine previews: %w", err)
	}

	for _, entry := range batch {
		entry.fillSlots(hoods[entry.item.ID][0], true)
	}

	return nil
}

func (entry previewItem) fillSlots(rows []*schema.PictureRow, hood bool) {
	if len(rows) == 0 {
		return
	}

	used := make(map[int64]bool)

	for _, picture := range entry.result.Pictures {
		if picture != nil {
			used[picture.Row.ID] = true
		}
	}

	for index, picture := range entry.result.Pictures {
		if picture != nil {
			continue
		}

		for len(rows) > 0 {
			row := rows[0]
			rows = rows[1:]

			if !used[row.ID] {
				entry.result.Pictures[index] = &Picture{Row: row, IsVehicleHood: hood}
				used[row.ID] = true

				break
			}
		}
	}
}
