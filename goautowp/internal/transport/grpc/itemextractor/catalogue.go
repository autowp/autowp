package itemextractor

import (
	"context"
	"fmt"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/transport/grpc/imagemapper"
	"github.com/autowp/goautowp/internal/util"
)

func (s *Extractor) catalogueLookups(
	repository *items.Repository,
	rows []*items.Item,
	fields *pb.ItemFields,
	result *itemBatchFields,
) []func(context.Context) error {
	var routes, categories []int64

	for _, row := range rows {
		if fields.GetCategoryPreview() && row.ItemTypeID == schema.ItemTableItemTypeIDCategory {
			categories = append(categories, row.ID)
		}

		vehicle := row.ItemTypeID == schema.ItemTableItemTypeIDVehicle ||
			row.ItemTypeID == schema.ItemTableItemTypeIDEngine

		specs := fields.GetSpecsRoute() && (row.HasSpecs || row.HasChildSpecs) &&
			util.Contains(itemTypeCanHaveSpecs, row.ItemTypeID)
		if (fields.GetRoute() && vehicle) || specs {
			routes = append(routes, row.ID)
		}
	}

	var lookups []func(context.Context) error

	if len(routes) > 0 {
		lookups = append(lookups, func(ctx context.Context) error {
			var err error

			result.brandPaths, err = repository.BrandPaths(ctx, routes, fields.GetRouteBrandId())

			return errutil.Wrap(err, "load catalogue routes")
		})
	}

	if len(categories) > 0 {
		lookups = append(lookups, func(ctx context.Context) error {
			return s.categoryPreviews(ctx, categories, result)
		})
	}

	return lookups
}

func (s *Extractor) categoryPreviews(ctx context.Context, ids []int64, result *itemBatchFields) error {
	repo, err := s.dependencies.PicturesRepository(ctx)
	if err != nil {
		return err
	}

	previews, err := repo.CategoryPreviews(ctx, ids)
	if err != nil {
		return fmt.Errorf("load category previews: %w", err)
	}

	imageIDs := previewImageIDs(previews)
	if len(imageIDs) == 0 {
		return nil
	}

	storage, err := s.dependencies.ImageStorage(ctx)
	if err != nil {
		return err
	}

	images, err := storage.FormattedImages(ctx, imageIDs, imagemapper.ThumbMediumFormat)
	if err != nil {
		return fmt.Errorf("format category previews: %w", err)
	}

	result.categoryPreviews = make(map[int64]*pb.Image, len(previews))
	for id, preview := range previews {
		if image, ok := images[int(preview.ImageID.Int64)]; preview.ImageID.Valid && ok {
			result.categoryPreviews[id] = imagemapper.FromStorage(&image)
		}
	}

	return nil
}
