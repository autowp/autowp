package itemextractor

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/attrs"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/autowp/goautowp/internal/comments"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/frontend"
	"github.com/autowp/goautowp/internal/i18nbundle"
	"github.com/autowp/goautowp/internal/image/storage"
	"github.com/autowp/goautowp/internal/itemofday"
	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/picturefetcher"
	"github.com/autowp/goautowp/internal/pictures"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/transport/extraction"
	"github.com/autowp/goautowp/internal/transport/grpc/imagemapper"
	"github.com/autowp/goautowp/internal/transport/grpc/itemmapper"
	"github.com/autowp/goautowp/internal/transport/grpc/itemparentextractor"
	"github.com/autowp/goautowp/internal/transport/grpc/pictureitemextractor"
	"github.com/autowp/goautowp/internal/transport/grpc/picturemapper"
	"github.com/autowp/goautowp/internal/transport/grpc/querymapper"
	"github.com/autowp/goautowp/internal/users"
	"github.com/autowp/goautowp/internal/util"
	"golang.org/x/sync/errgroup"
	"google.golang.org/genproto/googleapis/type/latlng"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

const engineVehiclesGroupsLimit = 3

var errItemNotFound = errors.New("item not found")

var (
	itemTypeCanHaveSpecs = []schema.ItemTableItemTypeID{
		schema.ItemTableItemTypeIDCategory, schema.ItemTableItemTypeIDEngine, schema.ItemTableItemTypeIDTwins,
		schema.ItemTableItemTypeIDVehicle,
	}
	itemTypeCanHaveRoute = []schema.ItemTableItemTypeID{
		schema.ItemTableItemTypeIDCategory, schema.ItemTableItemTypeIDTwins, schema.ItemTableItemTypeIDBrand,
		schema.ItemTableItemTypeIDEngine, schema.ItemTableItemTypeIDVehicle,
	}

	ErrPreloadNotImplemented = errors.New("preload item_parent with limit not implemented")
)

type PictureExtractor interface {
	ExtractRows(ctx context.Context, rows []*schema.PictureRow, fields *pb.PictureFields,
		lang string, userCtx authn.User) ([]*pb.Picture, error)
}

// Dependencies resolve lazily because item and picture extraction can call each other.
type Dependencies struct {
	ItemsRepository      func(ctx context.Context) (*items.Repository, error)
	PicturesRepository   func(ctx context.Context) (*pictures.Repository, error)
	AttrsRepository      func(ctx context.Context) (*attrs.Repository, error)
	CommentsRepository   func(ctx context.Context) (*comments.Repository, error)
	ItemOfDayRepository  func(ctx context.Context) (*itemofday.Repository, error)
	ImageStorage         func(ctx context.Context) (*storage.Storage, error)
	I18n                 func() (*i18nbundle.I18n, error)
	PictureExtractor     func() PictureExtractor
	PictureItemExtractor func() *pictureitemextractor.Extractor
	ItemParentExtractor  func() *itemparentextractor.Extractor
}

type Extractor struct{ dependencies Dependencies }

func New(dependencies Dependencies) *Extractor {
	return &Extractor{dependencies: dependencies}
}

func (s *Extractor) ExtractRows(
	ctx context.Context, rows []*items.Item, fields *pb.ItemFields, lang string, userCtx authn.User,
) ([]*pb.Item, error) {
	return s.extractRows(ctx, rows, fields, lang, userCtx, false)
}

// ExtractRowsParallel shares field preloads and bounds parallel row assembly across the batch.
func (s *Extractor) ExtractRowsParallel(
	ctx context.Context,
	rows []*items.Item,
	fields *pb.ItemFields,
	lang string,
	userCtx authn.User,
) ([]*pb.Item, error) {
	return s.extractRows(ctx, rows, fields, lang, userCtx, true)
}

func (s *Extractor) Extract(
	ctx context.Context, row *items.Item, fields *pb.ItemFields, lang string, userCtx authn.User,
) (*pb.Item, error) {
	result, err := s.ExtractRows(ctx, []*items.Item{row}, fields, lang, userCtx)
	if err != nil {
		return nil, err
	}

	if len(result) == 0 {
		return nil, errItemNotFound
	}

	return result[0], nil
}

// extractRows shares field preloads across the batch. Parallel row assembly
// reuses the same bounded runner, so nested reads stay within the item budget.
func (s *Extractor) extractRows(
	ctx context.Context, rows []*items.Item, fields *pb.ItemFields, lang string, userCtx authn.User, parallel bool,
) ([]*pb.Item, error) {
	if len(rows) == 0 {
		return []*pb.Item{}, nil
	}

	isModer := util.Contains(userCtx.Roles, users.RoleModer)

	if fields == nil {
		fields = &pb.ItemFields{}
	}

	ids := make([]int64, 0, len(rows))

	for _, row := range rows {
		ids = append(ids, row.ID)
	}

	result := make([]*pb.Item, len(rows))

	pictureItemRequest := fields.GetPictureItems()
	itemParentChildsRequest := fields.GetItemParentChilds()

	batch, fieldLookups, err := s.prepareFieldLookups(ctx, rows, fields, lang, userCtx)
	if err != nil {
		return nil, err
	}

	var (
		pictureItemRows     map[int64][]*pb.PictureItem
		itemParentChildRows map[int64][]*pb.ItemParent
		lookups             []func(context.Context) error
	)

	if pictureItemRequest != nil {
		lookups = append(lookups, func(ctx context.Context) error {
			var err error

			pictureItemRows, err = s.preloadPictureItems(ctx, pictureItemRequest, ids, lang, userCtx)

			return err
		})
	}

	if itemParentChildsRequest != nil {
		lookups = append(lookups, func(ctx context.Context) error {
			var err error

			itemParentChildRows, err = s.preloadItemParentChilds(ctx, itemParentChildsRequest, ids, lang, userCtx)

			return err
		})
	}

	// Queue individual field reads alongside the relation branches, preserving
	// their existing concurrency under the same limit and cancellation context.
	lookups = append(lookups, fieldLookups...)
	if err := extraction.Run(ctx, lookups); err != nil {
		return nil, fmt.Errorf("itemextractor.extractRows: %w", err)
	}

	plainFields := itemPlainFields(fields)

	extractRow := func(ctx context.Context, index int) error {
		row := rows[index]
		resultRow := &pb.Item{
			AttrZoneId:                 batch.attrZones[row.ID],
			ChildsCounts:               batch.childsCounts[row.ID],
			EngineVehiclesCount:        batch.engineVehiclesCounts[row.ID],
			LinksCount:                 batch.links[row.ID],
			ItemLanguageCount:          batch.languages[row.ID],
			CommentsCount:              batch.comments[row.ID],
			HasText:                    batch.fullText[row.ID],
			Subscription:               batch.subscriptions[row.ID],
			SpecificationsCount:        batch.specifications[row.ID],
			Id:                         row.ID,
			Catname:                    util.NullStringToString(row.Catname),
			EngineItemId:               util.NullInt64ToScalar(row.EngineItemID),
			EngineInherit:              row.EngineInherit,
			DescendantsCount:           row.DescendantsCount,
			ItemTypeId:                 itemmapper.TypeToProto(row.ItemTypeID),
			IsConcept:                  row.IsConcept,
			IsConceptInherit:           row.IsConceptInherit,
			SpecId:                     util.NullInt32ToScalar(row.SpecID),
			SpecInherit:                row.SpecInherit,
			Description:                row.Description,
			FullText:                   row.FullText,
			DescendantPicturesCount:    row.DescendantPicturesCount,
			ChildsCount:                row.ChildsCount,
			ParentsCount:               row.ParentsCount,
			DescendantTwinsGroupsCount: row.DescendantTwinsGroupsCount,
			AcceptedPicturesCount:      row.AcceptedPicturesCount,
			ExactPicturesCount:         row.ExactPicturesCount,
			FullName:                   row.FullName,
			MostsActive:                row.MostsActive,
			HasChildSpecs:              row.HasChildSpecs,
			HasSpecs:                   row.HasSpecs,
			ProducedExactly:            row.ProducedExactly,
			IsGroup:                    row.IsGroup,
			NameOnly:                   row.NameOnly,
			NameDefault:                row.NameDefault,
		}

		setItemMetadata(fields, row, resultRow, isModer, batch)

		setItemRelations(
			pictureItemRequest,
			itemParentChildsRequest,
			pictureItemRows,
			itemParentChildRows,
			row,
			resultRow,
		)

		batch.applyExtraFields(row, resultRow, fields, lang)

		if err := s.extractPlain(ctx, plainFields, row, resultRow, lang, userCtx); err != nil {
			return err
		}

		result[index] = resultRow

		return nil
	}

	if parallel && len(rows) > 1 {
		rowLookups := make([]func(context.Context) error, 0, len(rows))
		for index := range rows {
			rowLookups = append(rowLookups, func(ctx context.Context) error { return extractRow(ctx, index) })
		}

		if err := extraction.Run(ctx, rowLookups); err != nil {
			return nil, fmt.Errorf("itemextractor.extractRows: %w", err)
		}
	} else {
		for index := range rows {
			if err := extractRow(ctx, index); err != nil {
				return nil, err
			}
		}
	}

	return result, nil
}

func setItemRelations(
	pictureItemRequest *pb.PictureItemsRequest,
	itemParentChildsRequest *pb.ItemParentsRequest,
	pictureItemRows map[int64][]*pb.PictureItem,
	itemParentChildRows map[int64][]*pb.ItemParent,
	row *items.Item,
	resultRow *pb.Item,
) {
	if pictureItemRequest != nil {
		resultRow.PictureItems = &pb.PictureItems{
			Items: pictureItemRows[row.ID],
		}
	}

	if itemParentChildsRequest != nil {
		resultRow.ItemParentChilds = &pb.ItemParents{
			Items: itemParentChildRows[row.ID],
		}
	}
}

func setItemMetadata(fields *pb.ItemFields, row *items.Item, resultRow *pb.Item, isModer bool, batch *itemBatchFields) {
	if row.Produced.Valid {
		resultRow.Produced = &wrapperspb.Int32Value{Value: row.Produced.Int32}
	}

	if isModer {
		resultRow.InboxPicturesCount = row.InboxPicturesCount
		resultRow.CommentsAttentionsCount = row.CommentsAttentionsCount
	}

	if fields.GetMeta() && isModer {
		resultRow.Name = batch.names[row.ID]

		resultRow.Body = row.Body
		resultRow.BeginYear = util.NullInt32ToScalar(row.BeginYear)
		resultRow.EndYear = util.NullInt32ToScalar(row.EndYear)
		resultRow.BeginMonth = int32(util.NullInt16ToScalar(row.BeginMonth))
		resultRow.EndMonth = int32(util.NullInt16ToScalar(row.EndMonth))
		resultRow.BeginModelYear = util.NullInt32ToScalar(row.BeginModelYear)
		resultRow.EndModelYear = util.NullInt32ToScalar(row.EndModelYear)
		resultRow.BeginModelYearFraction = util.NullStringToString(row.BeginModelYearFraction)
		resultRow.EndModelYearFraction = util.NullStringToString(row.EndModelYearFraction)

		if row.Today.Valid {
			resultRow.Today = &wrapperspb.BoolValue{
				Value: row.Today.Bool,
			}
		}
	}
}

func (s *Extractor) preloadItemParentChilds(
	ctx context.Context, request *pb.ItemParentsRequest, ids []int64, lang string, userCtx authn.User,
) (map[int64][]*pb.ItemParent, error) {
	if request == nil {
		return nil, nil //nolint:nilnil // Omit unrequested relations.
	}

	result := make(map[int64][]*pb.ItemParent, len(ids))

	if len(ids) == 0 {
		return result, nil
	}

	options, err := querymapper.ItemParentListOptionsFromProto(request.GetOptions())
	if err != nil {
		return nil, fmt.Errorf("itemextractor.preloadItemParentChilds: ItemParentListOptionsFromProto: %w", err)
	}

	if options == nil {
		options = &query.ItemParentListOptions{}
	}

	itemsRepository, err := s.dependencies.ItemsRepository(ctx)
	if err != nil {
		return nil, err
	}

	fields := itemmapper.ParentFieldsFromProto(request.GetFields())
	orderBy := itemmapper.ParentOrderFromProto(request.GetOrder())

	var rows []*items.ItemParent

	limit := request.GetLimit()
	if limit > 0 {
		return nil, ErrPreloadNotImplemented
	}

	options.ParentIDs = ids

	rows, _, err = itemsRepository.ItemParents(ctx, options, fields, orderBy)
	if err != nil {
		return nil, fmt.Errorf("itemextractor.preloadItemParentChilds: ItemParents: %w", err)
	}

	itemParentExtractor := s.dependencies.ItemParentExtractor()

	extractedRows, err := itemParentExtractor.ExtractRows(
		ctx,
		rows,
		request.GetFields(),
		lang,
		userCtx,
	)
	if err != nil {
		return nil, fmt.Errorf("itemextractor.preloadItemParentChilds: ExtractRows: %w", err)
	}

	for _, row := range extractedRows {
		parentID := row.GetParentId()
		if _, ok := result[parentID]; !ok {
			result[parentID] = make([]*pb.ItemParent, 0)
		}

		result[parentID] = append(result[parentID], row)
	}

	return result, nil
}

func (s *Extractor) preloadPictureItems(
	ctx context.Context,
	request *pb.PictureItemsRequest,
	ids []int64,
	lang string,
	userCtx authn.User,
) (map[int64][]*pb.PictureItem, error) {
	if request == nil {
		return nil, nil //nolint:nilnil // Omit unrequested relations.
	}

	result := make(map[int64][]*pb.PictureItem, len(ids))

	if len(ids) == 0 {
		return result, nil
	}

	options, err := querymapper.PictureItemListOptionsFromProto(request.GetOptions())
	if err != nil {
		return nil, fmt.Errorf("itemextractor.preloadPictureItems: PictureItemListOptionsFromProto: %w", err)
	}

	if options == nil {
		options = &query.PictureItemListOptions{}
	}

	order := picturemapper.ItemsOrderFromProto(request.GetOrder())

	picturesRepository, err := s.dependencies.PicturesRepository(ctx)
	if err != nil {
		return nil, err
	}

	var rows []*schema.PictureItemRow

	limit := request.GetLimit()
	if limit > 0 {
		optionsArr := make([]*query.PictureItemListOptions, 0, len(ids))

		for _, id := range ids {
			cOptions := *options
			cOptions.ItemID = id

			optionsArr = append(optionsArr, &cOptions)
		}

		rows, err = picturesRepository.PictureItemsBatch(ctx, optionsArr, order, limit)
		if err != nil {
			return nil, fmt.Errorf("itemextractor.preloadPictureItems: PictureItemsBatch: %w", err)
		}
	} else {
		options.ItemIDs = ids

		rows, err = picturesRepository.PictureItems(ctx, options, order, 0)
		if err != nil {
			return nil, fmt.Errorf("itemextractor.preloadPictureItems: PictureItems: %w", err)
		}
	}

	pictureItemExtractor := s.dependencies.PictureItemExtractor()

	extractedRows, err := pictureItemExtractor.ExtractRows(
		ctx,
		rows,
		request.GetFields(),
		lang,
		userCtx,
	)
	if err != nil {
		return nil, fmt.Errorf("itemextractor.preloadPictureItems: ExtractRows: %w", err)
	}

	for _, row := range extractedRows {
		itemID := row.GetItemId()
		if _, ok := result[itemID]; !ok {
			result[itemID] = make([]*pb.PictureItem, 0)
		}

		result[itemID] = append(result[itemID], row)
	}

	return result, nil
}

func (s *Extractor) extractPlain(
	ctx context.Context,
	fields *pb.ItemFields,
	row *items.Item,
	resultRow *pb.Item,
	lang string,
	userCtx authn.User,
) error {
	var err error

	resultRow.NameText, resultRow.NameHtml, err = s.extractNames(fields, row, lang)
	if err != nil {
		return err
	}

	if fields.GetCanEditSpecs() {
		resultRow.CanEditSpecs = util.Contains(itemTypeCanHaveSpecs, row.ItemTypeID) && userCtx.UserID != 0
	}

	// Flatten logo reads into this group so their concurrency shares the same
	// limit as the other fields, including when extraction recurses.
	logos, lookups, err := s.prepareLogoLookups(ctx, fields, row)
	if err != nil {
		return err
	}

	lookups = s.appendMetadataLookups(fields, row, resultRow, lang, lookups)

	if fields.GetRoute() || fields.GetSpecsRoute() {
		lookups = append(lookups, func(ctx context.Context) error {
			var err error

			resultRow.Route, resultRow.SpecsRoute, err = s.extractRoutes(ctx, fields, row)

			return err
		})
	}

	if fields.GetCategories() != nil {
		lookups = append(lookups, func(ctx context.Context) error {
			var err error

			resultRow.Categories, err = s.extractCategories(ctx, fields, row, lang, userCtx)

			return err
		})
	}

	if fields.GetTwins() != nil {
		lookups = append(lookups, func(ctx context.Context) error {
			var err error

			resultRow.Twins, err = s.extractTwins(ctx, fields, row, lang, userCtx)

			return err
		})
	}

	if fields.GetPreviewPictures() != nil {
		lookups = append(lookups, func(ctx context.Context) error {
			var err error

			resultRow.PreviewPictures, err = s.extractPreviewPictures(ctx, fields, row, lang, userCtx)

			return err
		})
	}

	if fields.GetEngineVehicles() != nil && row.ItemTypeID == schema.ItemTableItemTypeIDEngine {
		lookups = append(lookups, func(ctx context.Context) error {
			var err error

			resultRow.EngineVehicles, err = s.extractEngineVehicles(ctx, fields, row, lang, userCtx)

			return err
		})
	}

	var relatedPictures *relatedGroupPictures

	if fields.GetRelatedGroupPictures() {
		data, relatedLookups, err := s.prepareRelatedGroupPictures(
			ctx,
			row,
			lang,
			fields.GetRelatedGroupPicturesLimit(),
		)
		if err != nil {
			return err
		}

		relatedPictures = data

		lookups = append(lookups, relatedLookups...)
	}

	var dayPictures *itemOfDayPictures

	if fields.GetItemOfDayPictures() {
		data, dayLookups, err := s.prepareItemOfDayPictures(ctx, row, lang)
		if err != nil {
			return err
		}

		dayPictures = data

		lookups = append(lookups, dayLookups...)
	}

	if fields.GetSpecsContributors() {
		lookups = append(lookups, func(ctx context.Context) error {
			var err error

			resultRow.SpecsContributors, err = s.extractSpecsContributors(ctx, fields, row)

			return err
		})
	}

	if err := extraction.Run(ctx, lookups); err != nil {
		return fmt.Errorf("itemextractor.extractPlain: %w", err)
	}

	resultRow.Logo, resultRow.Logo120, resultRow.Brandicon = logos.logo, logos.logo120, logos.brandicon

	if relatedPictures != nil {
		resultRow.RelatedGroupPictures, err = relatedPictures.extract(lang)
		if err != nil {
			return err
		}
	}

	if dayPictures != nil {
		resultRow.ItemOfDayPictures, err = dayPictures.extract(row, lang)
		if err != nil {
			return err
		}
	}

	return nil
}

func (s *Extractor) extractSpecsContributors(
	ctx context.Context, fields *pb.ItemFields, row *items.Item,
) ([]*pb.SpecsContributor, error) {
	if !fields.GetSpecsContributors() {
		return nil, nil
	}

	attrsRepository, err := s.dependencies.AttrsRepository(ctx)
	if err != nil {
		return nil, err
	}

	contributors, err := attrsRepository.Contributors(ctx, row.ID)
	if err != nil {
		return nil, fmt.Errorf("itemextractor.extractSpecsContributors: Contributors: %w", err)
	}

	res := make([]*pb.SpecsContributor, 0, len(contributors))

	for _, contributor := range contributors {
		res = append(res, &pb.SpecsContributor{
			UserId: contributor.UserID,
			Count:  contributor.Count,
		})
	}

	return res, nil
}

type itemOfDayPictures struct {
	pictures       []*schema.PictureRow
	formatRequests map[string]map[int]int
	imagesInfo     map[string]map[int]storage.Image
	names          map[int64]pictures.PictureNameFormatterOptions
	paths          []items.CataloguePathResult
	formatter      *pictures.PictureNameFormatter
	picturesReady  chan struct{}
}

func (s *Extractor) extractItemOfDayPictures(
	ctx context.Context, fields *pb.ItemFields, carOfDay *items.Item, lang string,
) ([]*pb.ItemOfDayPicture, error) {
	if !fields.GetItemOfDayPictures() {
		return nil, nil
	}

	data, lookups, err := s.prepareItemOfDayPictures(ctx, carOfDay, lang)
	if err != nil {
		return nil, err
	}

	if err := extraction.Run(ctx, lookups); err != nil {
		return nil, fmt.Errorf("itemextractor.extractItemOfDayPictures: %w", err)
	}

	return data.extract(carOfDay, lang)
}

func (s *Extractor) prepareItemOfDayPictures(
	ctx context.Context, carOfDay *items.Item, lang string,
) (*itemOfDayPictures, []func(context.Context) error, error) {
	itemRepository, err := s.dependencies.ItemsRepository(ctx)
	if err != nil {
		return nil, nil, err
	}

	imageStorage, err := s.dependencies.ImageStorage(ctx)
	if err != nil {
		return nil, nil, err
	}

	pictureRepository, err := s.dependencies.PicturesRepository(ctx)
	if err != nil {
		return nil, nil, err
	}

	i18nBundle, err := s.dependencies.I18n()
	if err != nil {
		return nil, nil, err
	}

	data := &itemOfDayPictures{
		imagesInfo: map[string]map[int]storage.Image{
			imagemapper.ThumbLargeFormat: {}, imagemapper.ThumbMediumFormat: {},
		},
		formatter:     pictures.NewPictureNameFormatter(items.NewItemNameFormatter(i18nBundle), i18nBundle),
		picturesReady: make(chan struct{}),
	}
	waitForPictures := func(ctx context.Context) error {
		select {
		case <-data.picturesReady:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	// Queue the producer before all consumers. Even a full bounded group can
	// always make progress; consumers honor cancellation if selection fails.
	lookups := []func(context.Context) error{
		func(ctx context.Context) error {
			var err error

			data.paths, err = itemRepository.CataloguePaths(ctx, carOfDay.ID, items.CataloguePathOptions{
				BreakOnFirst: true, ToBrand: false,
			})

			return errutil.Wrap(err, "itemextractor.prepareItemOfDayPictures: CataloguePaths")
		},
		func(ctx context.Context) error {
			var err error

			data.pictures, err = s.orientedPictureList(ctx, carOfDay.ID)
			if err != nil {
				return err
			}

			data.prepareFormats()

			close(data.picturesReady)

			return nil
		},
	}

	for _, format := range []string{imagemapper.ThumbLargeFormat, imagemapper.ThumbMediumFormat} {
		lookups = append(lookups, func(ctx context.Context) error {
			if err := waitForPictures(ctx); err != nil {
				return err
			}

			requests := data.formatRequests[format]
			if len(requests) == 0 {
				return nil
			}

			images, err := imageStorage.FormattedImages(ctx, slices.Collect(maps.Values(requests)), format)
			if err != nil {
				return fmt.Errorf("itemextractor.prepareItemOfDayPictures: FormattedImages: %w", err)
			}

			// The outer map is immutable; each task owns one distinct inner map.
			maps.Copy(data.imagesInfo[format], images)

			return nil
		})
	}

	lookups = append(lookups, func(ctx context.Context) error {
		if err := waitForPictures(ctx); err != nil {
			return err
		}

		rows := make([]*schema.PictureRow, 0, len(data.pictures))
		for _, picture := range data.pictures {
			if picture != nil {
				rows = append(rows, picture)
			}
		}

		var err error

		data.names, err = pictureRepository.NameData(ctx, rows, pictures.NameDataOptions{Language: lang})

		return errutil.Wrap(err, "itemextractor.prepareItemOfDayPictures: NameData")
	})

	return data, lookups, nil
}

func (data *itemOfDayPictures) extract(carOfDay *items.Item, lang string) ([]*pb.ItemOfDayPicture, error) {
	var err error

	result := make([]*pb.ItemOfDayPicture, 0)

	for idx, row := range data.pictures {
		if row == nil {
			continue
		}

		route := data.pictureRoute(carOfDay, row)

		format := "picture-thumb-medium"
		if idx == 0 {
			format = "picture-thumb-large"
		}

		var imageID int
		if row.ImageID.Valid {
			imageID = int(row.ImageID.Int64)
		}

		imageInfo, ok := data.imagesInfo[format][imageID]

		var thumb *pb.Image
		if ok {
			thumb = imagemapper.FromStorage(&imageInfo)
		}

		name := ""
		if n, ok := data.names[row.ID]; ok {
			name, err = data.formatter.FormatText(n, lang)
			if err != nil {
				return nil, fmt.Errorf("itemextractor.extract: FormatText: %w", err)
			}
		}

		result = append(result, &pb.ItemOfDayPicture{
			Thumb: thumb,
			Name:  name,
			Route: route,
		})
	}

	return result, nil
}

func (s *Extractor) orientedPictureList(
	ctx context.Context,
	itemID int64,
) ([]*schema.PictureRow, error) {
	result := make([]*schema.PictureRow, 0)
	usedIDs := make([]int64, 0)

	pictureRepository, err := s.dependencies.PicturesRepository(ctx)
	if err != nil {
		return nil, err
	}

	perspectivesGroupIDs, err := pictureRepository.PerspectivePageGroupIDs(
		ctx,
		schema.PerspectivePageFivePics,
	)
	if err != nil {
		return nil, fmt.Errorf("itemextractor.orientedPictureList: PerspectivePageGroupIDs: %w", err)
	}

	for _, groupID := range perspectivesGroupIDs {
		sqSelect := query.PictureListOptions{
			ExcludeIDs: usedIDs,
			Status:     schema.PictureStatusAccepted,
			PictureItem: &query.PictureItemListOptions{
				TypeID: schema.PictureItemTypeContent,
				ItemParentCacheAncestor: &query.ItemParentCacheListOptions{
					ParentID: itemID,
				},
				PerspectiveGroupPerspective: &query.PerspectiveGroupPerspectiveListOptions{
					GroupID: groupID,
				},
			},
			Limit: 1,
		}

		picture, err := pictureRepository.Picture(
			ctx,
			&sqSelect,
			nil,
			pictures.OrderByVotesAndPerspectivesGroupPerspectives,
		)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("itemextractor.orientedPictureList: Picture: %w", err)
		}

		if picture != nil {
			result = append(result, picture)
			usedIDs = append(usedIDs, picture.ID)
		} else {
			result = append(result, nil)
		}
	}

	ordered := make([]*schema.PictureRow, len(result))
	filled := 0

	for _, picture := range result {
		if picture != nil {
			ordered[filled] = picture
			filled++
		}
	}

	remaining := len(ordered) - filled
	if remaining > math.MaxInt32 {
		return nil, util.ErrInvalidPagination
	}

	if remaining > 0 {
		rows, _, err := pictureRepository.Pictures(ctx, &query.PictureListOptions{
			ExcludeIDs: usedIDs,
			Status:     schema.PictureStatusAccepted,
			PictureItem: &query.PictureItemListOptions{
				TypeID: schema.PictureItemTypeContent,
				ItemParentCacheAncestor: &query.ItemParentCacheListOptions{
					ParentID: itemID,
				},
			},
			Limit: uint32(remaining),
		}, nil, pictures.OrderByResolutionDesc, false)
		if err != nil {
			return nil, fmt.Errorf("itemextractor.orientedPictureList: Pictures: %w", err)
		}

		copy(ordered[filled:], rows)
	}

	return ordered, nil
}

type relatedGroupPictures struct {
	cars      []*items.Item
	previews  map[int64]*schema.PictureRow
	images    map[int]storage.Image
	paths     map[int64]*items.CataloguePathResult
	formatter *items.ItemNameFormatter
}

func (s *Extractor) extractRelatedGroupsPictures(
	ctx context.Context, fields *pb.ItemFields, row *items.Item, lang string,
) ([]*pb.RelatedGroupPicture, error) {
	if !fields.GetRelatedGroupPictures() {
		return nil, nil
	}

	data, lookups, err := s.prepareRelatedGroupPictures(ctx, row, lang, fields.GetRelatedGroupPicturesLimit())
	if err != nil {
		return nil, err
	}

	if err := extraction.Run(ctx, lookups); err != nil {
		return nil, fmt.Errorf("itemextractor.extractRelatedGroupsPictures: %w", err)
	}

	return data.extract(lang)
}

func (s *Extractor) prepareRelatedGroupPictures(
	ctx context.Context, row *items.Item, lang string, limit uint32,
) (*relatedGroupPictures, []func(context.Context) error, error) {
	itemRepository, err := s.dependencies.ItemsRepository(ctx)
	if err != nil {
		return nil, nil, err
	}

	data := &relatedGroupPictures{}
	groupsReady := make(chan struct{})

	var (
		groups map[int64][]int64
		ids    []int64
		cars   []*items.Item
	)

	loadCars := func(ctx context.Context) error {
		var err error

		cars, _, err = itemRepository.List(ctx, &query.ItemListOptions{ItemIDs: ids, Language: lang, Limit: limit},
			&items.ItemFields{NameText: true}, items.OrderByAge, false)

		return errutil.Wrap(err, "itemextractor.prepareRelatedGroupPictures: List")
	}

	waitForGroups := func(ctx context.Context) error {
		select {
		case <-groupsReady:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	// The producer precedes its consumers, including when nested lookups run
	// sequentially. Catalogue paths overlap the entire preview loading chain.
	lookups := []func(context.Context) error{
		func(ctx context.Context) error {
			var err error

			groups, err = itemRepository.RelatedCarGroups(ctx, row.ID)
			if err != nil {
				return fmt.Errorf("itemextractor.prepareRelatedGroupPictures: RelatedCarGroups: %w", err)
			}

			ids = slices.Collect(maps.Keys(groups))

			if limit > 0 && len(ids) > int(limit) {
				if err := loadCars(ctx); err != nil {
					return err
				}

				ids = ids[:0]
				for _, car := range cars {
					ids = append(ids, car.ID)
				}
			}

			close(groupsReady)

			return nil
		},
		func(ctx context.Context) error {
			if err := waitForGroups(ctx); err != nil {
				return err
			}

			if len(ids) == 0 {
				return nil
			}

			if cars == nil {
				if err := loadCars(ctx); err != nil {
					return err
				}
			}

			return s.loadGroupPreviews(ctx, data, cars, groups)
		},
		func(ctx context.Context) error {
			if err := waitForGroups(ctx); err != nil {
				return err
			}

			if len(ids) == 0 {
				return nil
			}

			var err error

			data.paths, err = itemRepository.FirstCataloguePaths(ctx, ids)

			return errutil.Wrap(err, "itemextractor.prepareRelatedGroupPictures: FirstCataloguePaths")
		},
	}

	return data, lookups, nil
}

func (s *Extractor) loadGroupPreviews(
	ctx context.Context, data *relatedGroupPictures, cars []*items.Item, groups map[int64][]int64,
) error {
	pictureRepository, err := s.dependencies.PicturesRepository(ctx)
	if err != nil {
		return err
	}

	ancestors := previewAncestors(cars, groups)

	previews, err := pictureRepository.RelatedGroupPreviews(ctx, ancestors)
	if err != nil {
		return fmt.Errorf("itemextractor.loadGroupPreviews: RelatedGroupPreviews: %w", err)
	}

	imageIDs := previewImageIDs(previews)

	imageStorage, err := s.dependencies.ImageStorage(ctx)
	if err != nil {
		return err
	}

	data.images = make(map[int]storage.Image)
	if len(imageIDs) > 0 {
		data.images, err = imageStorage.FormattedImages(ctx, imageIDs, imagemapper.ThumbLargeFormat)
		if err != nil {
			return fmt.Errorf("itemextractor.loadGroupPreviews: FormattedImages: %w", err)
		}
	}

	i18nBundle, err := s.dependencies.I18n()
	if err != nil {
		return err
	}

	data.cars = cars
	data.previews = previews
	data.formatter = items.NewItemNameFormatter(i18nBundle)

	return nil
}

func previewImageIDs(previews map[int64]*schema.PictureRow) []int {
	imageIDs := make([]int, 0, len(previews))
	seen := make(map[int]bool)

	for _, preview := range previews {
		if preview.ImageID.Valid {
			id := int(preview.ImageID.Int64)
			if !seen[id] {
				seen[id] = true
				imageIDs = append(imageIDs, id)
			}
		}
	}

	return imageIDs
}

func (data *relatedGroupPictures) extract(lang string) ([]*pb.RelatedGroupPicture, error) {
	carPictures := make([]*pb.RelatedGroupPicture, 0, len(data.cars))

	for _, car := range data.cars {
		src := ""

		if preview := data.previews[car.ID]; preview != nil && preview.ImageID.Valid {
			image := data.images[int(preview.ImageID.Int64)]
			src = image.Src()
		}

		var route []string
		if path := data.paths[car.ID]; path != nil {
			route = append([]string{"/", path.BrandCatname, path.CarCatname}, path.Path...)
		}

		formatterOptions := items.ItemNameFormatterOptions{
			BeginModelYear:         util.NullInt32ToScalar(car.BeginModelYear),
			EndModelYear:           util.NullInt32ToScalar(car.EndModelYear),
			BeginModelYearFraction: util.NullStringToString(car.BeginModelYearFraction),
			EndModelYearFraction:   util.NullStringToString(car.EndModelYearFraction),
			Spec:                   car.SpecShortName,
			SpecFull:               car.SpecName,
			Body:                   car.Body,
			Name:                   car.NameOnly,
			BeginYear:              util.NullInt32ToScalar(car.BeginYear),
			EndYear:                util.NullInt32ToScalar(car.EndYear),
			Today:                  util.NullBoolToBoolPtr(car.Today),
			BeginMonth:             util.NullInt16ToScalar(car.BeginMonth),
			EndMonth:               util.NullInt16ToScalar(car.EndMonth),
		}

		formattedName, err := data.formatter.FormatHTML(formatterOptions, lang)
		if err != nil {
			return nil, fmt.Errorf("itemextractor.extract: FormatHTML: %w", err)
		}

		carPictures = append(carPictures, &pb.RelatedGroupPicture{
			NameHtml: formattedName,
			Src:      src,
			Route:    route,
		})
	}

	return carPictures, nil
}

func (s *Extractor) extractEngineVehicles(
	ctx context.Context, fields *pb.ItemFields, row *items.Item, lang string, userCtx authn.User,
) ([]*pb.Item, error) {
	evs := fields.GetEngineVehicles()
	if evs == nil {
		return nil, nil
	}

	if row.ItemTypeID != schema.ItemTableItemTypeIDEngine {
		return nil, nil
	}

	itemRepository, err := s.dependencies.ItemsRepository(ctx)
	if err != nil {
		return nil, err
	}

	ids, err := itemRepository.EngineVehiclesGroups(ctx, row.ID, engineVehiclesGroupsLimit)
	if err != nil {
		return nil, fmt.Errorf("itemextractor.extractEngineVehicles: EngineVehiclesGroups: %w", err)
	}

	if len(ids) == 0 {
		return nil, nil
	}

	itemExtractor := s

	itemFields := evs.GetFields()
	if itemFields == nil {
		itemFields = &pb.ItemFields{}
	}

	listOptions := evs.GetOptions()
	if listOptions == nil {
		listOptions = &pb.ItemListOptions{}
	}

	repoListOptions, err := querymapper.ItemListOptionsFromProto(listOptions)
	if err != nil {
		return nil, fmt.Errorf("itemextractor.extractEngineVehicles: ItemListOptionsFromProto: %w", err)
	}

	repoListOptions.ItemIDs = ids

	rows, _, err := itemRepository.List(
		ctx,
		repoListOptions,
		itemmapper.FieldsFromProto(itemFields),
		items.OrderByNone,
		false,
	)
	if err != nil {
		return nil, fmt.Errorf("itemextractor.extractEngineVehicles: List: %w", err)
	}

	return itemExtractor.ExtractRows(ctx, rows, itemFields, lang, userCtx)
}

// previewPictureFields is the field set a preview picture is extracted with: what the caller asked
// for, plus the name every caller of preview pictures displays, and exactly one of the two
// thumbnail sizes.
func previewPictureFields(requested *pb.PictureFields, thumbLarge bool) *pb.PictureFields {
	fields, _ := proto.Clone(requested).(*pb.PictureFields)
	if fields == nil {
		fields = &pb.PictureFields{}
	}

	fields.NameText = true
	fields.ThumbLarge = thumbLarge
	fields.ThumbMedium = !thumbLarge

	return fields
}

func (s *Extractor) extractPreviewPictures(
	ctx context.Context, fields *pb.ItemFields, row *items.Item, lang string, userCtx authn.User,
) (*pb.PreviewPictures, error) {
	result, err := s.fetchPreviewPictures(ctx, fields, row)
	if err != nil {
		return nil, err
	}

	if result == nil {
		return nil, nil //nolint:nilnil // No optional picture data to include.
	}

	pictureExtractor := s.dependencies.PictureExtractor()

	extractedPics, err := extractPreviewPictureBatches(
		ctx,
		result,
		fields.GetPreviewPictures().GetPictures().GetFields(),
		func(ctx context.Context, rows []*schema.PictureRow, fields *pb.PictureFields) ([]*pb.Picture, error) {
			return pictureExtractor.ExtractRows(ctx, rows, fields, lang, userCtx)
		},
	)
	if err != nil {
		return nil, err
	}

	return &pb.PreviewPictures{
		LargeFormat:   result.LargeFormat,
		Pictures:      extractedPics,
		TotalPictures: result.TotalPictures,
	}, nil
}

func (s *Extractor) fetchPreviewPictures(
	ctx context.Context, fields *pb.ItemFields, row *items.Item,
) (*picturefetcher.Result, error) {
	pps := fields.GetPreviewPictures()
	if pps == nil {
		return nil, nil //nolint:nilnil // No optional picture data to include.
	}

	pictureRepository, err := s.dependencies.PicturesRepository(ctx)
	if err != nil {
		return nil, err
	}

	cFetcher := picturefetcher.New(pictureRepository)

	picturesRequest := pps.GetPictures()
	if picturesRequest == nil {
		picturesRequest = &pb.PicturesRequest{}
	}

	picturesOptions := picturesRequest.GetOptions()
	if picturesOptions == nil {
		picturesOptions = &pb.PictureListOptions{}
	}

	listOptions, err := querymapper.PictureListOptionsFromProto(picturesOptions)
	if err != nil {
		return nil, fmt.Errorf("itemextractor.fetchPreviewPictures: PictureListOptionsFromProto: %w", err)
	}

	result, err := cFetcher.Fetch(ctx, row.ItemRow, picturefetcher.Options{
		ListOptions:         listOptions,
		OnlyExactlyPictures: pps.GetOnlyExactlyPictures(),
		PerspectivePageID:   pps.GetPerspectivePageId(),
	})
	if err != nil {
		return nil, fmt.Errorf("itemextractor.fetchPreviewPictures: Fetch: %w", err)
	}

	return result, nil
}

func extractPreviewPictureBatches(
	ctx context.Context,
	result *picturefetcher.Result,
	requestedFields *pb.PictureFields,
	extract func(context.Context, []*schema.PictureRow, *pb.PictureFields) ([]*pb.Picture, error),
) ([]*pb.NullPicture, error) {
	// Two field sets rather than one mutated between pictures: only the first picture of a
	// large-format item gets the large thumbnail, the rest get the medium one. Cloned because the
	// message that arrived belongs to the caller's request, and because both are now alive at
	// once - each is used for a whole batch.
	thumbMediumFields := previewPictureFields(requestedFields, false)
	thumbLargeFields := previewPictureFields(requestedFields, true)

	// Which is what makes this two batches instead of a call per picture: extracting one at a time
	// meant the picture extractor's preloads - names, images, formatted variants, routes - ran once
	// per preview picture, and a catalogue listing shows several per item and dozens of items.
	extractedPics := make([]*pb.NullPicture, len(result.Pictures))
	for idx := range extractedPics {
		extractedPics[idx] = &pb.NullPicture{Kind: &pb.NullPicture_Null{}}
	}

	largeIdx, mediumRows, mediumIdxs := previewPictureSizes(result)

	var lookups []func(context.Context) error

	if len(mediumRows) > 0 {
		lookups = append(lookups, func(ctx context.Context) error {
			extracted, err := extract(ctx, mediumRows, thumbMediumFields)
			if err != nil {
				return err
			}

			for idx, extractedPic := range extracted {
				extractedPics[mediumIdxs[idx]] = &pb.NullPicture{Kind: &pb.NullPicture_Picture{Picture: extractedPic}}
			}

			return nil
		})
	}

	if largeIdx >= 0 {
		lookups = append(lookups, func(ctx context.Context) error {
			extracted, err := extract(ctx, []*schema.PictureRow{result.Pictures[largeIdx].Row}, thumbLargeFields)
			if err != nil {
				return err
			}

			extractedPics[largeIdx] = &pb.NullPicture{Kind: &pb.NullPicture_Picture{Picture: extracted[0]}}

			return nil
		})
	}

	// Keep a lone batch's full budget. When both buckets run, divide the existing
	// picture budget between them instead of doubling their internal parallelism.
	parallelism := extraction.PictureParallelism(ctx)
	if len(lookups) < 2 || parallelism < 2 {
		for _, lookup := range lookups {
			if err := lookup(ctx); err != nil {
				return nil, err
			}
		}

		return extractedPics, nil
	}

	ctx = extraction.WithPictureParallelism(ctx, parallelism/len(lookups))

	group, batchCtx := errgroup.WithContext(ctx)
	for _, lookup := range lookups {
		group.Go(func() error { return lookup(batchCtx) })
	}

	if err := group.Wait(); err != nil {
		return nil, fmt.Errorf("itemextractor.extractPreviewPictureBatches: %w", err)
	}

	return extractedPics, nil
}

func previewPictureSizes(result *picturefetcher.Result) (int, []*schema.PictureRow, []int) {
	largeIdx := -1
	mediumRows := make([]*schema.PictureRow, 0, len(result.Pictures))
	mediumIdxs := make([]int, 0, len(result.Pictures))

	for idx, pic := range result.Pictures {
		if pic == nil || pic.Row == nil {
			continue
		}

		if result.LargeFormat && idx == 0 {
			largeIdx = idx

			continue
		}

		mediumRows = append(mediumRows, pic.Row)
		mediumIdxs = append(mediumIdxs, idx)
	}

	return largeIdx, mediumRows, mediumIdxs
}

func (s *Extractor) extractIsCompilesItemOfDay(
	ctx context.Context, fields *pb.ItemFields, row *items.Item,
) (bool, error) {
	if !fields.GetIsCompilesItemOfDay() {
		return false, nil
	}

	itemOfDayRepository, err := s.dependencies.ItemOfDayRepository(ctx)
	if err != nil {
		return false, err
	}

	result, err := itemOfDayRepository.IsComplies(ctx, row.ID)

	return result, errutil.Wrap(err, "itemextractor.extractIsCompilesItemOfDay: IsComplies")
}

type itemLogos struct {
	logo      *pb.Image
	logo120   *pb.Image
	brandicon *pb.Image
}

func (s *Extractor) extractLogos(
	ctx context.Context, fields *pb.ItemFields, row *items.Item,
) (*pb.Image, *pb.Image, *pb.Image, error) {
	result, lookups, err := s.prepareLogoLookups(ctx, fields, row)
	if err != nil {
		return nil, nil, nil, err
	}

	if err := extraction.Run(ctx, lookups); err != nil {
		return nil, nil, nil, fmt.Errorf("itemextractor.extractLogos: %w", err)
	}

	return result.logo, result.logo120, result.brandicon, nil
}

func (s *Extractor) prepareLogoLookups(
	ctx context.Context, fields *pb.ItemFields, row *items.Item,
) (*itemLogos, []func(context.Context) error, error) {
	result := &itemLogos{}
	if !row.LogoID.Valid {
		return result, nil, nil
	}

	imageStorage, err := s.dependencies.ImageStorage(ctx)
	if err != nil {
		return nil, nil, err
	}

	var lookups []func(context.Context) error

	for _, request := range []struct {
		enabled bool
		format  string
		target  **pb.Image
	}{
		{enabled: fields.GetLogo(), target: &result.logo},
		{enabled: fields.GetLogo120(), format: "logo", target: &result.logo120},
		{enabled: fields.GetBrandicon(), format: "brandicon2", target: &result.brandicon},
	} {
		if !request.enabled {
			continue
		}

		lookups = append(lookups, func(ctx context.Context) error {
			var (
				image *storage.Image
				err   error
			)

			if request.format == "" {
				image, err = imageStorage.Image(ctx, int(row.LogoID.Int64))
			} else {
				image, err = imageStorage.FormattedImage(ctx, int(row.LogoID.Int64), request.format)
			}

			if err != nil {
				return fmt.Errorf("itemextractor.prepareLogoLookups: FormattedImage: %w", err)
			}

			*request.target = imagemapper.FromStorage(image)

			return nil
		})
	}

	return result, lookups, nil
}

func (s *Extractor) extractConnectedItems(
	ctx context.Context,
	request *pb.ItemsRequest,
	opts *query.ItemListOptions,
	lang string,
	userCtx authn.User,
) ([]*pb.Item, error) {
	itemRepository, err := s.dependencies.ItemsRepository(ctx)
	if err != nil {
		return nil, err
	}

	var order items.OrderBy

	order, opts.SortByName = itemmapper.OrderFromProto(request.GetOrder())

	opts.Language = lang

	rows, _, err := itemRepository.List(
		ctx,
		opts,
		itemmapper.FieldsFromProto(request.GetFields()),
		order,
		false,
	)
	if err != nil {
		return nil, fmt.Errorf("itemextractor.extractConnectedItems: List: %w", err)
	}

	return s.ExtractRows(ctx, rows, request.GetFields(), lang, userCtx)
}

func (s *Extractor) extractTwins(
	ctx context.Context, fields *pb.ItemFields, row *items.Item, lang string, userCtx authn.User,
) ([]*pb.Item, error) {
	twinsRequest := fields.GetTwins()
	if twinsRequest == nil {
		return nil, nil
	}

	opts := &query.ItemListOptions{
		ItemParentCacheDescendant: &query.ItemParentCacheListOptions{ItemID: row.ID},
		TypeID:                    []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDTwins},
	}

	return s.extractConnectedItems(ctx, twinsRequest, opts, lang, userCtx)
}

func (s *Extractor) extractCategories(
	ctx context.Context, fields *pb.ItemFields, row *items.Item, lang string, userCtx authn.User,
) ([]*pb.Item, error) {
	categoriesRequest := fields.GetCategories()
	if categoriesRequest == nil {
		return nil, nil
	}

	opts := &query.ItemListOptions{
		ItemParentChild: &query.ItemParentListOptions{
			ChildItems: &query.ItemListOptions{
				TypeID: []schema.ItemTableItemTypeID{
					schema.ItemTableItemTypeIDVehicle,
					schema.ItemTableItemTypeIDEngine,
				},
				ItemParentCacheDescendant: &query.ItemParentCacheListOptions{ItemID: row.ID},
			},
		},
		TypeID: []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDCategory},
	}

	return s.extractConnectedItems(ctx, categoriesRequest, opts, lang, userCtx)
}

func (s *Extractor) extractRoutes(
	ctx context.Context, fields *pb.ItemFields, row *items.Item,
) ([]string, []string, error) {
	extractRoute := fields.GetRoute() && util.Contains(itemTypeCanHaveRoute, row.ItemTypeID)
	extractSpecsRoute := fields.GetSpecsRoute() &&
		util.Contains(itemTypeCanHaveSpecs, row.ItemTypeID) &&
		row.HasSpecs

	var (
		route      []string
		specsRoute []string
	)

	if !extractSpecsRoute && !extractRoute {
		return nil, nil, nil
	}

	itemRepository, err := s.dependencies.ItemsRepository(ctx)
	if err != nil {
		return nil, nil, err
	}

	cataloguePaths, err := itemRepository.CataloguePath(ctx, row.ID, items.CataloguePathOptions{
		BreakOnFirst: true,
		ToBrand:      true,
		StockFirst:   true,
		ToBrandID:    fields.GetRouteBrandId(),
	})
	if err != nil {
		return nil, nil, fmt.Errorf("itemextractor.extractRoutes: CataloguePath: %w", err)
	}

	if extractRoute {
		switch row.ItemTypeID {
		case schema.ItemTableItemTypeIDCategory:
			route = frontend.CategoryRoute(util.NullStringToString(row.Catname))
		case schema.ItemTableItemTypeIDTwins:
			route = frontend.TwinsGroupRoute(row.ID)

		case schema.ItemTableItemTypeIDBrand:
			route = frontend.BrandRoute(util.NullStringToString(row.Catname))

		case schema.ItemTableItemTypeIDEngine,
			schema.ItemTableItemTypeIDVehicle:
			for _, cPath := range cataloguePaths {
				route = frontend.BrandItemPathRoute(
					cPath.BrandCatname,
					cPath.CarCatname,
					cPath.Path,
				)

				break
			}
		case schema.ItemTableItemTypeIDPerson:
			route = frontend.PersonRoute(row.ID)
		case schema.ItemTableItemTypeIDFactory,
			schema.ItemTableItemTypeIDMuseum,
			schema.ItemTableItemTypeIDCopyright:
		}
	}

	if extractSpecsRoute {
		for _, path := range cataloguePaths {
			specsRoute = frontend.BrandItemPathSpecificationsRoute(
				path.BrandCatname,
				path.CarCatname,
				path.Path,
			)

			break
		}
	}

	return route, specsRoute, nil
}

func (s *Extractor) extractDesignInfo(
	ctx context.Context, fields *pb.ItemFields, row *items.Item, lang string,
) (*pb.Design, error) {
	if !fields.GetDesign() {
		return nil, nil //nolint:nilnil // Design was not requested.
	}

	itemRepository, err := s.dependencies.ItemsRepository(ctx)
	if err != nil {
		return nil, err
	}

	designInfo, err := itemRepository.DesignInfo(ctx, row.ID, lang)
	if err != nil {
		return nil, fmt.Errorf("itemextractor.extractDesignInfo: DesignInfo: %w", err)
	}

	if designInfo == nil {
		return nil, nil //nolint:nilnil // No design to include.
	}

	return &pb.Design{
		Name:  designInfo.Name,
		Route: designInfo.Route,
	}, nil
}

func (s *Extractor) extractNames(
	fields *pb.ItemFields, row *items.Item, lang string,
) (string, string, error) {
	if !fields.GetNameText() && !fields.GetNameHtml() {
		return "", "", nil
	}

	formatterOptions := items.ItemNameFormatterOptions{
		BeginModelYear:         util.NullInt32ToScalar(row.BeginModelYear),
		EndModelYear:           util.NullInt32ToScalar(row.EndModelYear),
		BeginModelYearFraction: util.NullStringToString(row.BeginModelYearFraction),
		EndModelYearFraction:   util.NullStringToString(row.EndModelYearFraction),
		Spec:                   row.SpecShortName,
		SpecFull:               row.SpecName,
		Body:                   row.Body,
		Name:                   row.NameOnly,
		BeginYear:              util.NullInt32ToScalar(row.BeginYear),
		EndYear:                util.NullInt32ToScalar(row.EndYear),
		Today:                  util.NullBoolToBoolPtr(row.Today),
		BeginMonth:             util.NullInt16ToScalar(row.BeginMonth),
		EndMonth:               util.NullInt16ToScalar(row.EndMonth),
	}

	i18nBundle, err := s.dependencies.I18n()
	if err != nil {
		return "", "", err
	}

	itemNameFormatter := items.NewItemNameFormatter(i18nBundle)

	var nameText, nameHTML string

	if fields.GetNameText() {
		nameText, err = itemNameFormatter.FormatText(formatterOptions, lang)
		if err != nil {
			return "", "", fmt.Errorf("itemextractor.extractNames: FormatText: %w", err)
		}
	}

	if fields.GetNameHtml() {
		nameHTML, err = itemNameFormatter.FormatHTML(formatterOptions, lang)
		if err != nil {
			return "", "", fmt.Errorf("itemextractor.extractNames: FormatHTML: %w", err)
		}
	}

	return nameText, nameHTML, nil
}

func (s *Extractor) extractAltNames(
	ctx context.Context, fields *pb.ItemFields, row *items.Item, lang string,
) ([]*pb.AltName, error) {
	if !fields.GetAltNames() {
		return nil, nil
	}

	itemRepository, err := s.dependencies.ItemsRepository(ctx)
	if err != nil {
		return nil, err
	}

	langNames, err := itemRepository.Names(ctx, row.ID)
	if err != nil {
		return nil, fmt.Errorf("itemextractor.extractAltNames: Names: %w", err)
	}

	return formatAltNames(langNames, lang), nil
}

func formatAltNames(langNames map[string]string, lang string) []*pb.AltName {
	altNames := make(map[string][]string)
	altNames2 := make(map[string][]string)
	currentLangName := ""

	for clang, langName := range langNames {
		if clang == schema.DefaultLanguageCode {
			continue
		}

		name := langName
		if _, ok := altNames[name]; !ok {
			altNames[langName] = make([]string, 0)
		}

		altNames[name] = append(altNames[name], clang)

		if lang == clang {
			currentLangName = name
		}
	}

	for name, codes := range altNames {
		if name != currentLangName {
			altNames2[name] = codes
		}
	}

	if len(currentLangName) > 0 {
		delete(altNames2, currentLangName)
	}

	res := make([]*pb.AltName, 0, len(altNames2))
	for name, languages := range altNames2 {
		res = append(res, &pb.AltName{
			Languages: languages,
			Name:      name,
		})
	}

	return res
}

func (s *Extractor) extractOtherNames(
	ctx context.Context, fields *pb.ItemFields, row *items.Item,
) ([]string, error) {
	if !fields.GetOtherNames() {
		return nil, nil
	}

	itemRepository, err := s.dependencies.ItemsRepository(ctx)
	if err != nil {
		return nil, err
	}

	rows, err := itemRepository.Names(ctx, row.ID)
	if err != nil {
		return nil, fmt.Errorf("itemextractor.extractOtherNames: Names: %w", err)
	}

	return formatOtherNames(rows, row.NameOnly), nil
}

func formatOtherNames(rows map[string]string, nameOnly string) []string {
	otherNames := make([]string, 0, len(rows))
	for _, name := range rows {
		if nameOnly != name && !util.Contains(otherNames, name) {
			otherNames = append(otherNames, name)
		}
	}

	return otherNames
}

func (s *Extractor) extractLocation(
	ctx context.Context, fields *pb.ItemFields, row *items.Item,
) (*latlng.LatLng, error) {
	if !fields.GetLocation() {
		return nil, nil //nolint:nilnil // Location was not requested.
	}

	itemRepository, err := s.dependencies.ItemsRepository(ctx)
	if err != nil {
		return nil, err
	}

	location, err := itemRepository.ItemLocation(ctx, row.ID)
	if err != nil && !errors.Is(err, items.ErrItemNotFound) {
		if errors.Is(err, items.ErrItemNotFound) {
			return nil, nil //nolint:nilnil // No item to locate.
		}

		return nil, fmt.Errorf("itemextractor.extractLocation: ItemLocation: %w", err)
	}

	if !location.Valid {
		return nil, nil //nolint:nilnil // The item has no location.
	}

	return &latlng.LatLng{
		Latitude:  location.Point.Y(),
		Longitude: location.Point.X(),
	}, nil
}

func (s *Extractor) itemPublicRoutes(
	ctx context.Context,
	item *items.Item,
) ([]*pb.PublicRoute, error) {
	if item.ItemTypeID == schema.ItemTableItemTypeIDFactory {
		return []*pb.PublicRoute{
			{Route: frontend.FactoryRoute(item.ID)},
		}, nil
	}

	if item.ItemTypeID == schema.ItemTableItemTypeIDCategory {
		return []*pb.PublicRoute{
			{Route: frontend.CategoryRoute(util.NullStringToString(item.Catname))},
		}, nil
	}

	if item.ItemTypeID == schema.ItemTableItemTypeIDTwins {
		return []*pb.PublicRoute{
			{Route: frontend.TwinsGroupRoute(item.ID)},
		}, nil
	}

	if item.ItemTypeID == schema.ItemTableItemTypeIDBrand {
		return []*pb.PublicRoute{
			{Route: frontend.BrandRoute(util.NullStringToString(item.Catname))},
		}, nil
	}

	return s.walkUpUntilBrand(ctx, item.ID, []string{})
}

func (s *Extractor) walkUpUntilBrand(
	ctx context.Context,
	id int64,
	path []string,
) ([]*pb.PublicRoute, error) {
	routes := make([]*pb.PublicRoute, 0)

	itemRepository, err := s.dependencies.ItemsRepository(ctx)
	if err != nil {
		return nil, err
	}

	parentRows, _, err := itemRepository.ItemParents(ctx, &query.ItemParentListOptions{
		ItemID: id,
	}, items.ItemParentFields{}, items.ItemParentOrderByNone)
	if err != nil {
		return nil, fmt.Errorf("itemextractor.walkUpUntilBrand: ItemParents: %w", err)
	}

	for _, parentRow := range parentRows {
		brand, err := itemRepository.Item(ctx, &query.ItemListOptions{
			TypeID: []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDBrand},
			ItemID: parentRow.ParentID,
		}, nil)
		if err != nil && !errors.Is(err, items.ErrItemNotFound) {
			return nil, fmt.Errorf("itemextractor.walkUpUntilBrand: Item: %w", err)
		}

		if err == nil {
			routes = append(routes, &pb.PublicRoute{
				Route: frontend.BrandItemPathRoute(
					util.NullStringToString(brand.Catname),
					parentRow.Catname,
					path,
				),
			})
		}

		nextRoutes, err := s.walkUpUntilBrand(
			ctx,
			parentRow.ParentID,
			append([]string{parentRow.Catname}, path...),
		)
		if err != nil {
			return nil, err
		}

		routes = append(routes, nextRoutes...)
	}

	return routes, nil
}

func (data *itemOfDayPictures) pictureRoute(carOfDay *items.Item, row *schema.PictureRow) []string {
	var route []string

	switch carOfDay.ItemTypeID {
	case schema.ItemTableItemTypeIDTwins:
		route = frontend.TwinsGroupPictureRoute(carOfDay.ID, row.Identity)
	case schema.ItemTableItemTypeIDVehicle,
		schema.ItemTableItemTypeIDEngine,
		schema.ItemTableItemTypeIDCategory,
		schema.ItemTableItemTypeIDBrand,
		schema.ItemTableItemTypeIDFactory,
		schema.ItemTableItemTypeIDMuseum,
		schema.ItemTableItemTypeIDPerson,
		schema.ItemTableItemTypeIDCopyright:
		for _, path := range data.paths {
			switch path.Type {
			case items.CataloguePathResultTypeBrand:
				route = frontend.PictureRoute(row.Identity)
			case items.CataloguePathResultTypeBrandItem:
				route = frontend.BrandItemPathPicturesPictureRoute(
					path.BrandCatname,
					path.CarCatname,
					path.Path,
					row.Identity,
				)
			case items.CataloguePathResultTypeCategory:
				route = frontend.CategoryPictureRoute(path.CategoryCatname, row.Identity)
			case items.CataloguePathResultTypePerson:
				route = frontend.PersonPictureRoute(path.ID, row.Identity)
			}
		}
	}

	return route
}

func (data *itemOfDayPictures) prepareFormats() {
	data.formatRequests = make(map[string]map[int]int)
	for index, picture := range data.pictures {
		if picture == nil || !picture.ImageID.Valid {
			continue
		}

		format := imagemapper.ThumbMediumFormat
		if index == 0 {
			format = imagemapper.ThumbLargeFormat
		}

		if data.formatRequests[format] == nil {
			data.formatRequests[format] = make(map[int]int)
		}

		data.formatRequests[format][index] = int(picture.ImageID.Int64)
	}
}

func (s *Extractor) appendMetadataLookups(
	fields *pb.ItemFields,
	row *items.Item,
	resultRow *pb.Item,
	lang string,
	lookups []func(context.Context) error,
) []func(context.Context) error {
	if fields.GetIsCompilesItemOfDay() {
		lookups = append(lookups, func(ctx context.Context) error {
			var err error

			resultRow.IsCompilesItemOfDay, err = s.extractIsCompilesItemOfDay(ctx, fields, row)

			return err
		})
	}

	if fields.GetLocation() {
		lookups = append(lookups, func(ctx context.Context) error {
			var err error

			resultRow.Location, err = s.extractLocation(ctx, fields, row)

			return err
		})
	}

	if fields.GetOtherNames() {
		lookups = append(lookups, func(ctx context.Context) error {
			var err error

			resultRow.OtherNames, err = s.extractOtherNames(ctx, fields, row)

			return err
		})
	}

	if fields.GetAltNames() {
		lookups = append(lookups, func(ctx context.Context) error {
			var err error

			resultRow.AltNames, err = s.extractAltNames(ctx, fields, row, lang)

			return err
		})
	}

	if fields.GetDesign() {
		lookups = append(lookups, func(ctx context.Context) error {
			var err error

			resultRow.Design, err = s.extractDesignInfo(ctx, fields, row, lang)

			return err
		})
	}

	if fields.GetPublicRoutes() {
		lookups = append(lookups, func(ctx context.Context) error {
			var err error

			resultRow.PublicRoutes, err = s.itemPublicRoutes(ctx, row)

			return err
		})
	}

	return lookups
}

func previewAncestors(cars []*items.Item, groups map[int64][]int64) map[int64][]int64 {
	// A single-child group looks under the representative; merged groups look
	// under all their children, preserving the old ancestor selection.
	ancestors := make(map[int64][]int64, len(cars))
	for _, car := range cars {
		ancestors[car.ID] = []int64{car.ID}
		if len(groups[car.ID]) > 1 {
			ancestors[car.ID] = groups[car.ID]
		}
	}

	return ancestors
}
