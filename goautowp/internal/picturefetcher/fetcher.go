package picturefetcher

import (
	"context"
	"fmt"
	"math"
	"slices"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/pictures"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/util"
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

func (s *Fetcher) Fetch(
	ctx context.Context, item schema.ItemRow, options Options,
) (*Result, error) {
	totalPictures, err := util.CountResult32(s.totalPictures(ctx, item.ID, options))
	if err != nil {
		return nil, fmt.Errorf("picturefetcher.Fetch: CountResult32: %w", err)
	}

	var (
		useLargeFormat bool
		pPageID        int32
	)

	if options.PerspectivePageID > 0 {
		pPageID = options.PerspectivePageID
	} else {
		useLargeFormat = totalPictures > largeFormatThreshold
		if useLargeFormat {
			pPageID = 5
		} else {
			pPageID = 4
		}
	}

	perspectiveGroupIDs, err := s.picturesRepository.PerspectivePageGroupIDs(ctx, pPageID)
	if err != nil {
		return nil, fmt.Errorf("picturefetcher.Fetch: PerspectivePageGroupIDs: %w", err)
	}

	selection := s.pictureSelect(item.ID, options.ListOptions, options.OnlyExactlyPictures, nil)

	candidates, err := s.picturesRepository.PerspectiveCandidates(ctx, selection, perspectiveGroupIDs)
	if err != nil {
		return nil, fmt.Errorf("fetch preview perspectives: %w", err)
	}

	rows, usedIDs := selectPerspectives(perspectiveGroupIDs, candidates)

	if err := s.fillMissingPerspectives(ctx, item, options, rows, usedIDs); err != nil {
		return nil, err
	}

	result := make([]*Picture, 0)

	var emptyPictures uint32

	for _, picture := range rows {
		if picture != nil {
			result = append(result, &Picture{
				Row: picture,
			})
		} else {
			result = append(result, nil)
			emptyPictures++
		}
	}

	if err := s.fillEnginePictures(ctx, item, result, emptyPictures); err != nil {
		return nil, err
	}

	return &Result{
		LargeFormat:   useLargeFormat,
		Pictures:      result,
		TotalPictures: totalPictures,
	}, nil
}

func (s *Fetcher) pictureSelect(
	itemID int64,
	listOptions *query.PictureListOptions,
	onlyExactlyPictures bool,
	exclude []int64,
) *query.PictureListOptions {
	sqSelect := query.PictureListOptions{}
	if listOptions != nil {
		sqSelect = *listOptions.Clone()
	}

	if sqSelect.PictureItem == nil {
		sqSelect.PictureItem = &query.PictureItemListOptions{}
	}

	if onlyExactlyPictures {
		sqSelect.PictureItem.ItemID = itemID
	} else {
		if sqSelect.PictureItem.ItemParentCacheAncestor == nil {
			sqSelect.PictureItem.ItemParentCacheAncestor = &query.ItemParentCacheListOptions{}
		}

		sqSelect.PictureItem.ItemParentCacheAncestor.ParentID = itemID
		sqSelect.PictureItem.ItemParentCacheAncestor.ItemsByItemID = &query.ItemListOptions{} // to order by is_concept
	}

	sqSelect.ExcludeIDs = slices.Concat(sqSelect.ExcludeIDs, exclude)

	return &sqSelect
}

func (s *Fetcher) totalPictures(
	ctx context.Context, itemID int64, options Options,
) (int, error) {
	if itemID == 0 {
		return 0, nil
	}

	result, err := s.picturesRepository.Count(
		ctx,
		s.pictureSelect(itemID, options.ListOptions, options.OnlyExactlyPictures, nil),
	)

	return result, errutil.Wrap(err, "picturefetcher.totalPictures: Count")
}

func (s *Fetcher) fillEnginePictures(
	ctx context.Context,
	item schema.ItemRow,
	result []*Picture,
	emptyPictures uint32,
) error {
	if emptyPictures > 0 && (item.ItemTypeID == schema.ItemTableItemTypeIDEngine) {
		exclude := make([]int64, 0, len(result))
		for _, picture := range result {
			if picture != nil {
				exclude = append(exclude, picture.Row.ID)
			}
		}

		pictureRows, _, err := s.picturesRepository.Pictures(ctx, &query.PictureListOptions{
			Status: schema.PictureStatusAccepted,
			PictureItem: &query.PictureItemListOptions{
				PerspectiveID: schema.PerspectiveIDUnderTheHood,
				Item: &query.ItemListOptions{
					EngineItem: &query.ItemListOptions{
						ItemParentCacheAncestor: &query.ItemParentCacheListOptions{
							ParentID: item.ID,
						},
					},
				},
			},
			Limit:      emptyPictures,
			ExcludeIDs: exclude,
		}, nil, pictures.OrderByResolutionDesc, false)
		if err != nil {
			return fmt.Errorf("load engine pictures: %w", err)
		}

		extraPicIdx := 0

		for idx, picture := range result {
			if picture != nil {
				continue
			}

			if len(pictureRows) <= extraPicIdx {
				break
			}

			pictureRow := pictureRows[extraPicIdx]
			extraPicIdx++
			result[idx] = &Picture{
				Row:           pictureRow,
				IsVehicleHood: true,
			}
		}
	}

	return nil
}

func (s *Fetcher) fillMissingPerspectives(
	ctx context.Context,
	item schema.ItemRow,
	options Options,
	rows []*schema.PictureRow,
	usedIDs []int64,
) error {
	needMore := len(rows) - len(usedIDs)

	if needMore > math.MaxInt32 {
		return util.ErrInvalidPagination
	}

	if needMore > 0 {
		sqSelect := s.pictureSelect(
			item.ID,
			options.ListOptions,
			options.OnlyExactlyPictures,
			usedIDs,
		)

		sqSelect.Limit = uint32(needMore)

		morePictures, _, err := s.picturesRepository.Pictures(
			ctx, sqSelect, nil, pictures.OrderByPerspectivesGroupPerspectives, false,
		)
		if err != nil {
			return fmt.Errorf("fill missing perspectives: %w", err)
		}

		for key, picture := range rows {
			if len(morePictures) == 0 {
				break
			}

			if picture == nil {
				rows[key] = morePictures[0]
				morePictures = morePictures[1:]
			}
		}
	}

	return nil
}
