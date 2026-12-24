package pictureextractor

import (
	"context"
	"errors"
	"fmt"
	"html"
	"maps"
	"slices"
	"strings"

	"github.com/autowp/goautowp/api/pb"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/autowp/goautowp/internal/comments"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/i18nbundle"
	"github.com/autowp/goautowp/internal/image/storage"
	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/pictures"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/textstorage"
	"github.com/autowp/goautowp/internal/transport/extraction"
	"github.com/autowp/goautowp/internal/transport/grpc/dfdistanceextractor"
	"github.com/autowp/goautowp/internal/transport/grpc/imagemapper"
	"github.com/autowp/goautowp/internal/transport/grpc/itemmapper"
	"github.com/autowp/goautowp/internal/transport/grpc/pictureitemextractor"
	"github.com/autowp/goautowp/internal/transport/grpc/picturemapper"
	"github.com/autowp/goautowp/internal/transport/grpc/querymapper"
	"github.com/autowp/goautowp/internal/users"
	"github.com/autowp/goautowp/internal/util"
	"golang.org/x/sync/errgroup"
	"google.golang.org/genproto/googleapis/type/date"
	"google.golang.org/genproto/googleapis/type/latlng"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const maxPaginatorLength = 500

// The formatted variants of a picture's image the fields ask for by name.
const (
	pictureGalleryFormat      = "picture-gallery"
	pictureGalleryFullFormat  = "picture-gallery-full"
	picturePreviewLargeFormat = "picture-preview-large"

	// How many of them there are, for sizing the maps keyed by format.
	pictureImageFormatCount = 5
)

var errItemNotFound = errors.New("item not found")

type ItemExtractor interface {
	ExtractRows(ctx context.Context, rows []*items.Item, fields *pb.ItemFields,
		lang string, userCtx authn.User) ([]*pb.Item, error)
}

type Dependencies struct {
	PicturesRepository    func(ctx context.Context) (*pictures.Repository, error)
	ItemsRepository       func(ctx context.Context) (*items.Repository, error)
	CommentsRepository    func(ctx context.Context) (*comments.Repository, error)
	I18n                  func() (*i18nbundle.I18n, error)
	ImageStorage          func(ctx context.Context) (*storage.Storage, error)
	TextStorageRepository func(ctx context.Context) (*textstorage.Repository, error)
	DfDistanceExtractor   func(ctx context.Context) (*dfdistanceextractor.Extractor, error)
	PictureItemExtractor  func() *pictureitemextractor.Extractor
	ItemExtractor         func() ItemExtractor
}

type Extractor struct {
	dependencies Dependencies
}

func New(dependencies Dependencies) *Extractor {
	return &Extractor{dependencies: dependencies}
}

func (s *Extractor) Extract(
	ctx context.Context,
	row *schema.PictureRow,
	fields *pb.PictureFields,
	lang string,
	userCtx authn.User,
) (*pb.Picture, error) {
	result, err := s.ExtractRows(ctx, []*schema.PictureRow{row}, fields, lang, userCtx)
	if err != nil {
		return nil, err
	}

	if len(result) == 0 {
		return nil, errItemNotFound
	}

	return result[0], nil
}

// pictureBatch holds the data for a single ExtractRows call. Each preload owns
// its result map until Wait completes, then all rows share read-only access.
type pictureBatch struct {
	extractor         *Extractor
	stats             map[int64]comments.TopicStat
	subscribed        map[int64]bool
	copyrights        map[int32]string
	rightsVotes       map[int64]pictures.ModerVoteCounts
	acceptedStats     map[int64]pictures.RelatedAcceptedStat
	authorSuggestions map[int64][]*pb.PictureAuthorSuggestion
	siblingsByID      map[int64]*pb.PictureSiblings
	votesByID         map[int64]*pictures.VoteSummary
	viewsByID         map[int64]int32
	moderVotes        map[int64]pictures.ModerVoteSummary
	pictureItems      map[int64][]*pb.PictureItem
	moderVoteItems    map[int64][]*pb.PictureModerVote
	paths             map[int64][]*pb.PathTreePictureItem

	namesData          map[int64]pictures.PictureNameFormatterOptions
	images             map[int]*storage.Image
	formatted          map[string]map[int]storage.Image
	fields             *pb.PictureFields
	userCtx            authn.User
	lang               string
	isModer            bool
	picturesRepository *pictures.Repository
	imageStorage       *storage.Storage
	i18nBundle         *i18nbundle.I18n
	distances          map[int64][]*pb.DfDistance
}

func (s *Extractor) ExtractRows(
	ctx context.Context,
	rows []*schema.PictureRow,
	fields *pb.PictureFields,
	lang string,
	userCtx authn.User,
) ([]*pb.Picture, error) {
	if len(rows) == 0 {
		return []*pb.Picture{}, nil
	}

	isModer := util.Contains(userCtx.Roles, users.RoleModer)

	if fields == nil {
		fields = &pb.PictureFields{}
	}

	picturesRepository, err := s.dependencies.PicturesRepository(ctx)
	if err != nil {
		return nil, err
	}

	i18nBundle, err := s.dependencies.I18n()
	if err != nil {
		return nil, err
	}

	imageStorage, err := s.dependencies.ImageStorage(ctx)
	if err != nil {
		return nil, err
	}

	textstorageRepository, err := s.dependencies.TextStorageRepository(ctx)
	if err != nil {
		return nil, err
	}

	var commentsRepository *comments.Repository

	if fields.GetSubscribed() && userCtx.UserID > 0 {
		commentsRepository, err = s.dependencies.CommentsRepository(ctx)
		if err != nil {
			return nil, err
		}
	}

	batch := pictureBatch{
		extractor:          s,
		fields:             fields,
		lang:               lang,
		userCtx:            userCtx,
		isModer:            isModer,
		picturesRepository: picturesRepository,
		imageStorage:       imageStorage,
		i18nBundle:         i18nBundle,
		images:             make(map[int]*storage.Image),
		formatted:          make(map[string]map[int]storage.Image, pictureImageFormatCount),
	}
	if err := batch.preload(ctx, rows, commentsRepository, textstorageRepository); err != nil {
		return nil, err
	}

	result := make([]*pb.Picture, len(rows))
	for i, row := range rows {
		picture, err := batch.picture(row)
		if err != nil {
			return nil, err
		}

		result[i] = picture
	}

	// Remaining reads share one bounded queue across all pictures. Batched maps
	// are complete before this loop and can be read without synchronization.
	group, groupCtx := errgroup.WithContext(ctx)
	group.SetLimit(extraction.PictureParallelism(ctx))

	groupCtx = extraction.WithInlineLookups(groupCtx)
	groupCtx = extraction.WithPictureParallelism(groupCtx, 1)

	for i, row := range rows {
		batch.queueReads(groupCtx, group, row, result[i])
	}

	if err = group.Wait(); err != nil {
		return nil, fmt.Errorf("pictureextractor.ExtractRows: %w", err)
	}

	return result, nil
}

func (b *pictureBatch) preload(
	ctx context.Context,
	rows []*schema.PictureRow,
	commentsRepository *comments.Repository,
	textstorageRepository *textstorage.Repository,
) error {
	// These preloads are independent of each other - each is its own round trip to Postgres or
	// S3, writing its own map that the row loop below reads - so fan them out and wait once.
	// The only ordering constraint is images -> formatted (format requests are keyed by image
	// id), kept sequential inside a single task.
	ids := b.preloadIDs(rows)

	preloadGroup, preloadCtx := errgroup.WithContext(ctx)
	preloadGroup.SetLimit(extraction.PictureParallelism(ctx))
	// Nested item and picture reads execute within this task's single slot.
	preloadCtx = extraction.WithInlineLookups(preloadCtx)
	preloadCtx = extraction.WithPictureParallelism(preloadCtx, 1)

	if b.fields.GetSubscribed() && b.userCtx.UserID > 0 {
		preloadGroup.Go(func() error {
			var err error

			b.subscribed, err = commentsRepository.SubscribedTopics(preloadCtx, b.userCtx.UserID,
				schema.CommentMessageTypeIDPictures, ids.pictures)

			return errutil.Wrap(err, "pictureextractor.preload: SubscribedTopics")
		})
	}

	if b.fields.GetRights() {
		preloadGroup.Go(func() error {
			var err error

			b.rightsVotes, err = b.picturesRepository.ModerVoteCountsBatch(
				preloadCtx,
				slices.Collect(maps.Keys(ids.inbox)),
			)

			return errutil.Wrap(err, "pictureextractor.preload: ModerVoteCountsBatch")
		})
	}

	if b.fields.GetCopyrights() {
		preloadGroup.Go(func() error {
			var err error

			b.copyrights, err = textstorageRepository.Texts(preloadCtx, slices.Collect(maps.Keys(ids.texts)))

			return errutil.Wrap(err, "pictureextractor.preload: Texts")
		})
	}

	if b.fields.GetAcceptedCount() || b.fields.GetIsLast() {
		preloadGroup.Go(func() error {
			var err error

			b.acceptedStats, err = b.picturesRepository.RelatedAcceptedStats(
				preloadCtx,
				slices.Collect(maps.Keys(ids.accepted)),
			)

			return errutil.Wrap(err, "pictureextractor.preload: RelatedAcceptedStats")
		})
	}

	if b.fields.GetAuthorSuggestions() {
		preloadGroup.Go(func() error {
			var err error

			b.authorSuggestions, err = b.extractor.preloadAuthorSuggestions(
				preloadCtx,
				b.picturesRepository,
				slices.Collect(maps.Keys(ids.authors)),
				b.lang,
				b.userCtx,
			)

			return err
		})
	}

	b.queueRelations(preloadCtx, preloadGroup, ids.pictures)

	if b.fields.GetNameText() || b.fields.GetNameHtml() {
		preloadGroup.Go(func() error {
			var preloadErr error

			b.namesData, preloadErr = b.picturesRepository.NameData(preloadCtx, rows, pictures.NameDataOptions{
				Language: b.lang,
			})

			return errutil.Wrap(preloadErr, "pictureextractor.preload: NameData")
		})
	}

	if pathRequest := b.fields.GetPath(); pathRequest != nil {
		parentID := pathRequest.GetParentId()

		preloadGroup.Go(func() error {
			var preloadErr error

			b.paths, preloadErr = b.extractor.preloadPaths(preloadCtx, rows, parentID)

			return preloadErr
		})
	}

	preloadGroup.Go(func() error { return b.preloadImages(preloadCtx, rows) })

	return errutil.Wrap(preloadGroup.Wait(), "pictureextractor.preload")
}

func (b *pictureBatch) loadModerVotes(ctx context.Context, pictureIDs []int64) error {
	if b.fields.GetModerVote() {
		var preloadErr error

		b.moderVotes, preloadErr = b.picturesRepository.ModerVoteSummaries(
			ctx,
			pictureIDs,
			b.userCtx.UserID,
		)

		return errutil.Wrap(preloadErr, "pictureextractor.loadModerVotes: ModerVoteSummaries")
	}

	votedIDs, preloadErr := b.picturesRepository.ModerVotedPictureIDs(ctx, pictureIDs, b.userCtx.UserID)
	if preloadErr != nil {
		return fmt.Errorf("pictureextractor.loadModerVotes: ModerVotedPictureIDs: %w", preloadErr)
	}

	b.moderVotes = make(map[int64]pictures.ModerVoteSummary, len(votedIDs))
	for _, id := range votedIDs {
		b.moderVotes[id] = pictures.ModerVoteSummary{Voted: true}
	}

	return nil
}

func (b *pictureBatch) queueRelations(preloadCtx context.Context, preloadGroup *errgroup.Group, pictureIDs []int64) {
	if request := b.fields.GetDfDistance(); request != nil {
		preloadGroup.Go(func() error {
			return b.loadDfDistances(extraction.WithPictureParallelism(preloadCtx, 1), pictureIDs, request)
		})
	}

	if request := b.fields.GetSiblings(); request != nil {
		preloadGroup.Go(func() error {
			var err error

			nestedCtx := extraction.WithPictureParallelism(preloadCtx, 1)
			b.siblingsByID, err = b.extractor.preloadSiblings(
				nestedCtx,
				b.picturesRepository,
				pictureIDs,
				request.GetFields(),
				b.lang,
				b.userCtx,
			)

			return err
		})
	}

	if b.fields.GetModerVote() || (b.fields.GetModerVoted() && b.userCtx.UserID != 0) {
		preloadGroup.Go(func() error {
			return b.loadModerVotes(preloadCtx, pictureIDs)
		})
	}

	if request := b.fields.GetPictureItem(); request != nil {
		preloadGroup.Go(func() error {
			var preloadErr error

			b.pictureItems, preloadErr = b.extractor.preloadPictureItems(
				preloadCtx,
				pictureIDs,
				request,
				b.lang,
				b.userCtx,
			)

			return preloadErr
		})
	}

	if request := b.fields.GetPictureModerVotes(); request != nil {
		preloadGroup.Go(func() error {
			var preloadErr error

			b.moderVoteItems, preloadErr = b.extractor.preloadPictureModerVotes(preloadCtx, pictureIDs, request)

			return preloadErr
		})
	}

	if b.fields.GetCommentsCount() {
		preloadGroup.Go(func() error {
			var preloadErr error

			b.stats, preloadErr = b.extractor.preloadTopicsStat(preloadCtx, pictureIDs, b.userCtx.UserID)

			return preloadErr
		})
	}

	if b.fields.GetVotes() {
		preloadGroup.Go(func() error {
			var preloadErr error

			b.votesByID, preloadErr = b.picturesRepository.GetVotesBatch(preloadCtx, pictureIDs, b.userCtx.UserID)

			return errutil.Wrap(preloadErr, "pictureextractor.queueRelations: GetVotesBatch")
		})
	}

	if b.fields.GetViews() {
		preloadGroup.Go(func() error {
			var preloadErr error

			b.viewsByID, preloadErr = b.picturesRepository.PictureViewsBatch(preloadCtx, pictureIDs)

			return errutil.Wrap(preloadErr, "pictureextractor.queueRelations: PictureViewsBatch")
		})
	}
}

// Gallery format requests depend on the crop dimensions of the original images.
func (b *pictureBatch) preloadImages(preloadCtx context.Context, rows []*schema.PictureRow) error {
	if b.fields.GetImage() || b.fields.GetImageGallery() || b.isModer {
		ids := make([]int, 0, len(rows))
		for _, row := range rows {
			if row.ImageID.Valid {
				ids = append(ids, int(row.ImageID.Int64))
			}
		}

		loadedImages, preloadErr := b.imageStorage.Images(preloadCtx, ids)
		if preloadErr != nil {
			return fmt.Errorf("pictureextractor.preloadImages: Images: %w", preloadErr)
		}

		maps.Copy(b.images, loadedImages)
	}

	// Formatted variants for the whole batch: one query per format asked for, rather than one
	// per format per row - a gallery of two dozen pictures used to make two dozen of them.
	// FormattedImages looks the format up for a set of images and generates the ones that are
	// missing, exactly as FormattedImage does for one.
	for formatName, formatIDs := range pictureImageFormatRequests(rows, b.fields, b.images) {
		formattedImages, preloadErr := b.imageStorage.FormattedImages(preloadCtx, formatIDs, formatName)
		if preloadErr != nil {
			return fmt.Errorf("pictureextractor.preloadImages: FormattedImages: %w", preloadErr)
		}

		b.formatted[formatName] = formattedImages
	}

	return nil
}

func (b *pictureBatch) picture(row *schema.PictureRow) (*pb.Picture, error) {
	resultRow := &pb.Picture{
		Id:               row.ID,
		Identity:         row.Identity,
		Width:            uint32(row.Width),
		Height:           uint32(row.Height),
		CopyrightsTextId: util.NullInt32ToScalar(row.CopyrightsTextID),
		OwnerId:          util.NullInt64ToScalar(row.OwnerID),
		Status:           picturemapper.StatusToProto(row.Status),
		Resolution:       fmt.Sprintf("%d×%d", row.Width, row.Height),
		CreateTime:       timestamppb.New(row.CreatedAt),
		TakenDate: &date.Date{
			Year:  int32(util.NullInt16ToScalar(row.TakenYear)),
			Month: int32(util.NullByteToScalar(row.TakenMonth)),
			Day:   int32(util.NullByteToScalar(row.TakenDay)),
		},
		DpiX:           util.NullInt32ToScalar(row.DPIX),
		DpiY:           util.NullInt32ToScalar(row.DPIY),
		License:        picturemapper.LicenseToProto(row.LicenseID),
		SourceUrl:      util.NullStringToString(row.SourceURL),
		AuthorWithheld: row.AuthorSuppressionID.Valid,
	}

	if row.ChangeStatusUserID.Valid {
		resultRow.ChangeStatusUserId = row.ChangeStatusUserID.Int64
	}

	if row.ChangeSourceURLUserID.Valid {
		resultRow.ChangeSourceUrlUserId = row.ChangeSourceURLUserID.Int64
	}

	if row.ChangeSourceURLDate.Valid {
		resultRow.ChangeSourceUrlDate = timestamppb.New(row.ChangeSourceURLDate.Time)
	}

	if b.isModer && b.fields.GetSpecialName() {
		resultRow.SpecialName = util.NullStringToString(row.Name)
	}

	if err := b.setNames(row, resultRow); err != nil {
		return nil, err
	}

	if row.Point.Valid {
		resultRow.Point = &latlng.LatLng{
			Latitude:  row.Point.Point.Y(),
			Longitude: row.Point.Point.X(),
		}
	}

	b.setImages(row, resultRow)
	b.setRelations(row, resultRow)

	return resultRow, nil
}

func (b *pictureBatch) setImages(row *schema.PictureRow, resultRow *pb.Picture) {
	if !row.ImageID.Valid {
		return
	}

	id := int(row.ImageID.Int64)
	if img, ok := b.images[id]; ok {
		if b.isModer {
			resultRow.Cropped = img.CropHeight() > 0 && img.CropWidth() > 0
			if resultRow.GetCropped() {
				resultRow.CropResolution = fmt.Sprintf(
					"%d×%d",
					img.CropWidth(),
					img.CropHeight(),
				)
			}
		}

		if b.fields.GetImage() {
			resultRow.Image = imagemapper.FromStorage(img)
		}
	}

	if b.fields.GetThumbMedium() {
		resultRow.ThumbMedium = b.formattedImage(imagemapper.ThumbMediumFormat, id)
	}

	if b.fields.GetThumbLarge() {
		resultRow.ThumbLarge = b.formattedImage(imagemapper.ThumbLargeFormat, id)
	}

	if b.fields.GetImageGalleryFull() {
		resultRow.ImageGalleryFull = b.formattedImage(pictureGalleryFullFormat, id)
	}

	if b.fields.GetImageGallery() {
		resultRow.ImageGallery = b.formattedImage(pictureGalleryFormat, id)
	}

	if b.fields.GetPreviewLarge() {
		resultRow.PreviewLarge = b.formattedImage(picturePreviewLargeFormat, id)
	}
}

func (b *pictureBatch) setRelations(row *schema.PictureRow, resultRow *pb.Picture) {
	b.setPictureStats(row, resultRow)

	if b.paths != nil {
		resultRow.Path = b.paths[row.ID]
	}

	pictureItemRequest := b.fields.GetPictureItem()
	if pictureItemRequest != nil {
		resultRow.PictureItems = &pb.PictureItems{Items: b.pictureItems[row.ID]}
	}

	if b.fields.GetAcceptedCount() {
		resultRow.AcceptedCount = b.acceptedStats[row.ID].Count
	}

	if b.fields.GetCopyrights() && row.CopyrightsTextID.Valid {
		resultRow.Copyrights = b.copyrights[row.CopyrightsTextID.Int32]
	}

	if b.wantsAuthorSuggestions(row) {
		resultRow.AuthorSuggestions = b.authorSuggestions[row.ID]
	}

	if b.fields.GetIsLast() {
		resultRow.IsLast = row.Status == schema.PictureStatusAccepted && b.acceptedStats[row.ID].Others == 0
	}

	b.setModerationFields(row, resultRow)

	if b.fields.GetDfDistance() != nil {
		resultRow.DfDistances = &pb.DfDistances{Items: b.distances[row.ID]}
	}

	if b.fields.GetSiblings() != nil {
		resultRow.Siblings = b.siblingsByID[row.ID]
	}

	if row.IP.IsValid() && util.Contains(b.userCtx.Roles, users.RoleModer) {
		resultRow.IpAddress = row.IP.Addr().Unmap().String()
	}

	if b.fields.GetSubscribed() && b.userCtx.UserID > 0 {
		resultRow.Subscribed = b.subscribed[row.ID]
	}
}

func (b *pictureBatch) queueReads(
	groupCtx context.Context,
	group *errgroup.Group,
	row *schema.PictureRow,
	resultRow *pb.Picture,
) {
	if b.fields.GetExif() && row.ImageID.Valid {
		group.Go(func() error {
			exif, err := b.imageStorage.ImageEXIF(groupCtx, int(row.ImageID.Int64))
			if err != nil {
				return fmt.Errorf("pictureextractor.queueReads: ImageEXIF: %w", err)
			}

			resultRow.Exif = exifSectionHeaders(exif)

			return nil
		})
	}

	replaceableRequest := b.fields.GetReplaceable()
	if replaceableRequest != nil && row.ReplacePictureID.Valid {
		group.Go(func() error {
			pOptions, err := querymapper.PictureListOptionsFromProto(replaceableRequest.GetOptions())
			if err != nil {
				return fmt.Errorf("pictureextractor.queueReads: PictureListOptionsFromProto: %w", err)
			}

			if pOptions == nil {
				pOptions = &query.PictureListOptions{}
			}

			pOptions.ID = row.ReplacePictureID.Int64

			pFields := picturemapper.FieldsFromProto(replaceableRequest.GetFields())

			pRow, err := b.picturesRepository.Picture(groupCtx, pOptions, pFields, pictures.OrderByNone)
			if err != nil {
				return fmt.Errorf("pictureextractor.queueReads: Picture: %w", err)
			}

			res, err := b.extractor.Extract(groupCtx, pRow, replaceableRequest.GetFields(), b.lang, b.userCtx)
			if err != nil {
				return err
			}

			resultRow.Replaceable = res

			return nil
		})
	}

	if b.fields.GetPaginator() != nil {
		group.Go(func() error {
			paginator, err := b.extractor.buildPicturesPaginator(
				groupCtx,
				row,
				b.fields.GetPaginator(),
				b.picturesRepository,
			)
			if err != nil {
				return err
			}

			resultRow.Paginator = paginator

			return nil
		})
	}
}

func exifSectionHeaders(exif map[string]map[string]any) string {
	var headers strings.Builder

	for key := range exif {
		if key == "FILE" || key == "COMPUTED" {
			continue
		}

		headers.WriteString("<p>[" + html.EscapeString(key) + "]")
	}

	return headers.String()
}

// buildPicturesPaginator computes the sibling-pictures paginator for row
// within paginatorRequest's filter, or returns nil if no paginator was
// requested, the filter is empty, or the result set is too large to
// paginate cheaply (see maxPaginatorLength).
func (s *Extractor) buildPicturesPaginator(
	ctx context.Context,
	row *schema.PictureRow,
	paginatorRequest *pb.PicturesRequest,
	picturesRepository *pictures.Repository,
) (*pb.PicturesPages, error) {
	if paginatorRequest == nil {
		return nil, nil //nolint:nilnil // No paginator requested.
	}

	filter, err := querymapper.PictureListOptionsFromProto(paginatorRequest.GetOptions())
	if err != nil {
		return nil, fmt.Errorf("pictureextractor.buildPicturesPaginator: PictureListOptionsFromProto: %w", err)
	}

	if filter == nil {
		return nil, nil //nolint:nilnil // No filter to paginate.
	}

	filter.Status = row.Status
	filter.Limit = 1
	orderBy := picturemapper.OrderFromProto(paginatorRequest.GetOrder())

	paginator, err := picturesRepository.PicturesPaginator(filter, nil, orderBy)
	if err != nil {
		return nil, fmt.Errorf("pictureextractor.buildPicturesPaginator: PicturesPaginator: %w", err)
	}

	total, err := paginator.GetTotalItemCount(ctx)
	if err != nil {
		return nil, fmt.Errorf("pictureextractor.buildPicturesPaginator: GetTotalItemCount: %w", err)
	}

	if total <= 0 || total >= maxPaginatorLength {
		return nil, nil //nolint:nilnil // Skip empty or oversized paginators.
	}

	filter.Limit = uint32(total)

	paginatorPictures, _, err := picturesRepository.Pictures(ctx, filter, nil, orderBy, false)
	if err != nil {
		return nil, fmt.Errorf("pictureextractor.buildPicturesPaginator: Pictures: %w", err)
	}

	// A concurrent deletion can shorten the list between COUNT and SELECT.
	if len(paginatorPictures) != int(total) {
		return nil, nil //nolint:nilnil // Omit navigation when the count is stale.
	}

	var pageNumber int32

	for n, p := range paginatorPictures {
		if p.ID == row.ID {
			pageNumber = int32(n + 1)

			break
		}
	}

	paginator.CurrentPageNumber = pageNumber

	pages, err := paginator.GetPages(ctx)
	if err != nil {
		return nil, fmt.Errorf("pictureextractor.buildPicturesPaginator: GetPages: %w", err)
	}

	// Wider than a generic list paginator's page-link strip would be: this is the only paginator
	// exposed as a strip of sibling *pictures* rather than page numbers, so a wider window reads
	// better here.
	const siblingPictureRange = 15

	last := pages.PageCount

	var previous, next int32
	if pages.Current-1 > 0 {
		previous = pages.Current - 1
	}

	if pages.Current < pages.PageCount {
		next = pages.Current + 1
	}

	picturesPages := pb.PicturesPages{
		PageCount:      pages.PageCount,
		TotalItemCount: pages.TotalItemCount,
	}

	if previous > 0 {
		picturesPages.Previous = paginatorPictures[previous-1].Identity
	}

	if next > 0 {
		picturesPages.Next = paginatorPictures[next-1].Identity
	}

	picturesPages.First = paginatorPictures[0].Identity

	if last > 0 {
		picturesPages.Last = paginatorPictures[last-1].Identity
	}

	if pages.Current > 0 {
		picturesPages.Current = paginatorPictures[pages.Current-1].Identity
	}

	siblingPageNumbers := pageNumbersInRange(pages.PageCount, pages.Current, siblingPictureRange)

	pagesInRange := make([]*pb.PicturesPagesPage, 0, len(siblingPageNumbers))
	for _, i := range siblingPageNumbers {
		pagesInRange = append(pagesInRange, &pb.PicturesPagesPage{
			Page:     i,
			Identity: paginatorPictures[i-1].Identity,
		})
	}

	picturesPages.PagesInRange = pagesInRange

	return &picturesPages, nil
}

// pageNumbersInRange returns up to pageRange page numbers centered on current, clamped to
// [1, pageCount] - the page-link window shown around the current sibling picture.
func pageNumbersInRange(pageCount, current, pageRange int32) []int32 {
	if pageCount <= 0 || pageRange <= 0 {
		return nil
	}

	width := min(pageRange, pageCount)
	current = max(1, min(current, pageCount))
	offset := min(max(0, current-1-(width-1)/2), pageCount-width)

	pages := make([]int32, width)
	for i := range width {
		pages[i] = offset + i + 1
	}

	return pages
}

func (s *Extractor) preloadTopicsStat(
	ctx context.Context, itemIDs []int64, userID int64,
) (map[int64]comments.TopicStat, error) {
	commentsRepository, err := s.dependencies.CommentsRepository(ctx)
	if err != nil {
		return nil, err
	}

	stats, err := commentsRepository.TopicsStatForUser(
		ctx,
		schema.CommentMessageTypeIDPictures,
		itemIDs,
		userID,
	)
	if err != nil {
		return nil, fmt.Errorf("pictureextractor.preloadTopicsStat: TopicsStatForUser: %w", err)
	}

	return stats, nil
}

// preloadAuthorSuggestions loads the stored EXIF-derived author candidates for visible pictures and
// resolves each to a localized Item for display in the upload grid.
func (s *Extractor) preloadAuthorSuggestions(
	ctx context.Context,
	picturesRepository *pictures.Repository,
	pictureIDs []int64,
	lang string,
	userCtx authn.User,
) (map[int64][]*pb.PictureAuthorSuggestion, error) {
	rows, err := picturesRepository.PictureAuthorSuggestionsBatch(ctx, pictureIDs)
	if err != nil {
		return nil, fmt.Errorf("pictureextractor.preloadAuthorSuggestions: PictureAuthorSuggestionsBatch: %w", err)
	}

	if len(rows) == 0 {
		return nil, nil //nolint:nilnil // No rows to paginate.
	}

	itemsRepository, err := s.dependencies.ItemsRepository(ctx)
	if err != nil {
		return nil, err
	}

	idSet := make(map[int64]struct{}, len(rows))
	for _, row := range rows {
		idSet[row.ItemID] = struct{}{}
	}

	itemFields := &pb.ItemFields{NameHtml: true, NameText: true}

	itemRows, _, err := itemsRepository.List(
		ctx,
		&query.ItemListOptions{ItemIDs: slices.Collect(maps.Keys(idSet))},
		itemmapper.FieldsFromProto(itemFields),
		items.OrderByNone,
		false,
	)
	if err != nil {
		return nil, fmt.Errorf("pictureextractor.preloadAuthorSuggestions: List: %w", err)
	}

	extractedItems, err := s.dependencies.ItemExtractor().ExtractRows(ctx, itemRows, itemFields, lang, userCtx)
	if err != nil {
		return nil, fmt.Errorf("pictureextractor.preloadAuthorSuggestions: ExtractRows: %w", err)
	}

	itemByID := make(map[int64]*pb.Item, len(extractedItems))
	for _, item := range extractedItems {
		itemByID[item.GetId()] = item
	}

	suggestions := make(map[int64][]*pb.PictureAuthorSuggestion)
	for _, row := range rows {
		suggestions[row.PictureID] = append(suggestions[row.PictureID], &pb.PictureAuthorSuggestion{
			ItemId:   row.ItemID,
			Item:     itemByID[row.ItemID],
			Source:   row.Source,
			RawValue: row.RawValue,
		})
	}

	return suggestions, nil
}

// Item types whose parents continue a route. Anything else ends it.
var pathTreeParentItemTypes = []schema.ItemTableItemTypeID{
	schema.ItemTableItemTypeIDCategory,
	schema.ItemTableItemTypeIDEngine,
	schema.ItemTableItemTypeIDVehicle,
}

// pathTreeGraph is the slice of the item graph a picture's routes can reach: the items on them,
// and the edges to the parents of those whose type continues a route.
type pathTreeGraph struct {
	items   map[int64]*items.Item
	parents map[int64][]*items.ItemParent
}

// pictureImageFormatRequests maps each formatted variant the fields ask for to the images it is
// needed for. Only the gallery format is selective: it was only ever fetched for cropped images,
// and asking for it more widely would not just cost a lookup - it would generate variants that
// were never generated before.
func pictureImageFormatRequests(
	rows []*schema.PictureRow, fields *pb.PictureFields, images map[int]*storage.Image,
) map[string][]int {
	imageIDs := make([]int, 0, len(rows))
	croppedImageIDs := make([]int, 0, len(rows))
	seen := make(map[int]bool, len(rows))

	for _, row := range rows {
		if !row.ImageID.Valid {
			continue
		}

		imageID := int(row.ImageID.Int64)
		if seen[imageID] {
			continue
		}

		seen[imageID] = true

		imageIDs = append(imageIDs, imageID)

		if img, ok := images[imageID]; ok && img.CropHeight() > 0 && img.CropWidth() > 0 {
			croppedImageIDs = append(croppedImageIDs, imageID)
		}
	}

	if len(imageIDs) == 0 {
		return nil
	}

	requests := make(map[string][]int, pictureImageFormatCount)

	if fields.GetThumbMedium() {
		requests[imagemapper.ThumbMediumFormat] = imageIDs
	}

	if fields.GetThumbLarge() {
		requests[imagemapper.ThumbLargeFormat] = imageIDs
	}

	if fields.GetImageGalleryFull() {
		requests[pictureGalleryFullFormat] = imageIDs
	}

	if fields.GetPreviewLarge() {
		requests[picturePreviewLargeFormat] = imageIDs
	}

	if fields.GetImageGallery() && len(croppedImageIDs) > 0 {
		requests[pictureGalleryFormat] = croppedImageIDs
	}

	return requests
}

// preloadPaths builds the routes of every picture in one go: one query for the picture-items of
// all of them, one collection of the item graph they reach (see collectPathTree), and one builder
// shared between them - so a listing of two dozen pictures, which is what the catalogue asks for,
// costs what a single picture used to rather than two dozen times that. Pictures of the same item,
// or of items under a shared parent, now also share the nodes above them instead of each
// discovering them again.
func (s *Extractor) preloadPaths(
	ctx context.Context, rows []*schema.PictureRow, targetItemID int64,
) (map[int64][]*pb.PathTreePictureItem, error) {
	if len(rows) == 0 {
		return map[int64][]*pb.PathTreePictureItem{}, nil
	}

	picturesRepository, err := s.dependencies.PicturesRepository(ctx)
	if err != nil {
		return nil, err
	}

	pictureIDs := make([]int64, 0, len(rows))
	for _, row := range rows {
		pictureIDs = append(pictureIDs, row.ID)
	}

	piRows, err := picturesRepository.PictureItems(ctx, &query.PictureItemListOptions{
		PictureIDs: pictureIDs,
		TypeID:     schema.PictureItemTypeContent,
	}, pictures.PictureItemOrderByNone, 0)
	if err != nil {
		return nil, fmt.Errorf("pictureextractor.preloadPaths: PictureItems: %w", err)
	}

	itemIDs := make([]int64, 0, len(piRows))
	for _, piRow := range piRows {
		itemIDs = append(itemIDs, piRow.ItemID)
	}

	graph, err := s.collectPathTree(ctx, itemIDs)
	if err != nil {
		return nil, err
	}

	builder := &pathTreeBuilder{
		graph:        graph,
		built:        make(map[int64]*pb.PathTreeItem),
		building:     make(map[int64]bool),
		targetItemID: targetItemID,
	}

	result := make(map[int64][]*pb.PathTreePictureItem, len(rows))

	for _, piRow := range piRows {
		item := builder.route(piRow.ItemID)

		if item != nil {
			result[piRow.PictureID] = append(result[piRow.PictureID], &pb.PathTreePictureItem{
				PerspectiveId: util.NullInt32ToScalar(piRow.PerspectiveID),
				Item:          item,
			})
		}
	}

	return result, nil
}

// collectPathTree walks the parent graph upwards a level at a time: two queries per level - the
// items of the whole level, then the parent edges of the whole level - rather than two per node.
//
// The routes it collects are then assembled in memory, without touching the database again. Walked
// node by node instead, as this used to be, the number of queries grew with the number of *routes*
// through the graph rather than with its size: an item reachable through several parents had its
// whole subtree re-walked once per route reaching it, on a call production logs showed at 10-14s.
func (s *Extractor) collectPathTree(ctx context.Context, itemIDs []int64) (*pathTreeGraph, error) {
	itemsRepository, err := s.dependencies.ItemsRepository(ctx)
	if err != nil {
		return nil, err
	}

	graph := &pathTreeGraph{
		items:   make(map[int64]*items.Item),
		parents: make(map[int64][]*items.ItemParent),
	}

	// Every id ever queued, including the ones no item came back for: without it a deleted parent
	// would be asked for on every level that references it, forever.
	seen := make(map[int64]bool, len(itemIDs))
	frontier := make([]int64, 0, len(itemIDs))

	queue := func(ids ...int64) {
		for _, id := range ids {
			if id > 0 && !seen[id] {
				seen[id] = true

				frontier = append(frontier, id)
			}
		}
	}

	queue(itemIDs...)

	for len(frontier) > 0 {
		rows, _, err := itemsRepository.List(
			ctx, &query.ItemListOptions{ItemIDs: frontier}, nil, items.OrderByNone, false,
		)
		if err != nil {
			return nil, fmt.Errorf("pictureextractor.collectPathTree: List: %w", err)
		}

		expandable := graph.addItems(rows)

		frontier = frontier[:0]

		if len(expandable) == 0 {
			break
		}

		parentRows, _, err := itemsRepository.ItemParents(
			ctx, &query.ItemParentListOptions{ItemIDs: expandable}, items.ItemParentFields{},
			items.ItemParentOrderByNone,
		)
		if err != nil {
			return nil, fmt.Errorf("pictureextractor.collectPathTree: ItemParents: %w", err)
		}

		for _, parentRow := range parentRows {
			graph.parents[parentRow.ItemID] = append(graph.parents[parentRow.ItemID], parentRow)

			queue(parentRow.ParentID)
		}
	}

	return graph, nil
}

// pathTreeBuilder assembles the response tree out of a collected graph, memoized per item: a node
// several routes lead to is built once and shared between them instead of expanded again. The tree
// that comes out is the same one node-by-node walking produced.
type pathTreeBuilder struct {
	graph        *pathTreeGraph
	built        map[int64]*pb.PathTreeItem
	building     map[int64]bool
	targetItemID int64
}

func (s *pathTreeBuilder) route(itemID int64) *pb.PathTreeItem {
	if built, ok := s.built[itemID]; ok {
		return built
	}

	// A cycle in item_parent would otherwise recurse until the stack runs out - which the previous
	// implementation would have done too, one query per step. The node that closes the cycle keeps
	// (and caches) the truncated parents it was built with; on data that has no cycles, which is
	// what item_parent is meant to hold, this never comes up.
	if s.building[itemID] {
		return nil
	}

	row, ok := s.graph.items[itemID]
	if !ok {
		// No such item any more: the route through it is dropped, as it was before.
		return nil
	}

	s.building[itemID] = true
	defer delete(s.building, itemID)

	parents := make([]*pb.PathTreeItemParent, 0, len(s.graph.parents[itemID]))

	for _, parentRow := range s.graph.parents[itemID] {
		item := s.route(parentRow.ParentID)

		if item != nil {
			parents = append(parents, &pb.PathTreeItemParent{
				Catname: parentRow.Catname,
				Item:    item,
			})
		}
	}

	// A route that reaches neither the item asked about nor anything above it is not a route to it.
	if len(parents) == 0 && s.targetItemID != 0 && itemID != s.targetItemID {
		return nil
	}

	result := &pb.PathTreeItem{
		ItemTypeId: itemmapper.TypeToProto(row.ItemTypeID),
		Catname:    util.NullStringToString(row.Catname),
		Parents:    parents,
	}

	s.built[itemID] = result

	return result
}

func (b *pictureBatch) setModerationFields(row *schema.PictureRow, resultRow *pb.Picture) {
	if b.fields.GetModerVoted() && b.userCtx.UserID != 0 {
		resultRow.ModerVoted = b.moderVotes[row.ID].Voted
	}

	pictureModerVoteRequest := b.fields.GetPictureModerVotes()
	if pictureModerVoteRequest != nil {
		resultRow.PictureModerVotes = &pb.PictureModerVotes{Items: b.moderVoteItems[row.ID]}
	}

	if b.fields.GetRights() {
		resultRow.Rights = &pb.PictureRights{
			Move: util.Contains(b.userCtx.Roles, users.RolePicturesModer),
			Unaccept: (row.Status == schema.PictureStatusAccepted) &&
				util.Contains(b.userCtx.Roles, users.RolePicturesModer),
			Accept: (row.Status == schema.PictureStatusInbox && b.rightsVotes[row.ID].Negative == 0) &&
				util.Contains(b.userCtx.Roles, users.RolePicturesModer),
			Restore: (row.Status == schema.PictureStatusRemoving) &&
				util.Contains(b.userCtx.Roles, users.RoleAdmin),
			Normalize: (row.Status == schema.PictureStatusInbox) &&
				util.Contains(b.userCtx.Roles, users.RolePicturesModer),
			Flop: (row.Status == schema.PictureStatusInbox) &&
				util.Contains(b.userCtx.Roles, users.RolePicturesModer),
			Crop:   util.Contains(b.userCtx.Roles, users.RolePicturesModer),
			Delete: row.Status == schema.PictureStatusInbox && b.rightsVotes[row.ID].Positive == 0,
		}
	}
}

func (b *pictureBatch) wantsAuthorSuggestions(row *schema.PictureRow) bool {
	return b.fields.GetAuthorSuggestions() &&
		(b.isModer || (b.userCtx.UserID != 0 && row.OwnerID.Valid && row.OwnerID.Int64 == b.userCtx.UserID))
}

func (b *pictureBatch) setPictureStats(row *schema.PictureRow, resultRow *pb.Picture) {
	if b.fields.GetViews() {
		resultRow.Views = b.viewsByID[row.ID]
	}

	if b.fields.GetVotes() {
		if vote := b.votesByID[row.ID]; vote != nil {
			resultRow.Votes = &pb.PicturesVoteSummary{
				Value:    vote.Value,
				Positive: vote.Positive,
				Negative: vote.Negative,
			}
		}
	}

	if b.fields.GetCommentsCount() {
		stat := b.stats[row.ID]

		resultRow.CommentsCountTotal = stat.Messages
		resultRow.CommentsCountNew = stat.NewMessages
	}

	if b.fields.GetModerVote() {
		resultRow.ModerVoteCount = b.moderVotes[row.ID].Count
		resultRow.ModerVoteVote = b.moderVotes[row.ID].Vote
	}
}

func (b *pictureBatch) formattedImage(format string, id int) *pb.Image {
	image, ok := b.formatted[format][id]
	if !ok {
		return nil
	}

	return imagemapper.FromStorage(&image)
}

type picturePreloadIDs struct {
	pictures                 []int64
	inbox, accepted, authors map[int64]struct{}
	texts                    map[int32]struct{}
}

func (b *pictureBatch) preloadIDs(rows []*schema.PictureRow) picturePreloadIDs {
	ids := picturePreloadIDs{
		pictures: make([]int64, 0, len(rows)),
		inbox:    make(map[int64]struct{}),
		accepted: make(map[int64]struct{}),
		authors:  make(map[int64]struct{}),
		texts:    make(map[int32]struct{}),
	}
	for _, row := range rows {
		ids.pictures = append(ids.pictures, row.ID)
		if b.fields.GetAcceptedCount() || (b.fields.GetIsLast() && row.Status == schema.PictureStatusAccepted) {
			ids.accepted[row.ID] = struct{}{}
		}

		if b.wantsAuthorSuggestions(row) {
			ids.authors[row.ID] = struct{}{}
		}

		if b.fields.GetRights() && row.Status == schema.PictureStatusInbox {
			ids.inbox[row.ID] = struct{}{}
		}

		if b.fields.GetCopyrights() && row.CopyrightsTextID.Valid {
			ids.texts[row.CopyrightsTextID.Int32] = struct{}{}
		}
	}

	return ids
}

func (graph *pathTreeGraph) addItems(rows []*items.Item) []int64 {
	expandable := make([]int64, 0, len(rows))

	for _, row := range rows {
		graph.items[row.ID] = row

		if util.Contains(pathTreeParentItemTypes, row.ItemTypeID) {
			expandable = append(expandable, row.ID)
		}
	}

	return expandable
}

func (b *pictureBatch) setNames(row *schema.PictureRow, resultRow *pb.Picture) error {
	var err error

	if b.fields.GetNameText() || b.fields.GetNameHtml() {
		nameData, ok := b.namesData[row.ID]
		if ok {
			pictureNameFormatter := pictures.NewPictureNameFormatter(
				items.NewItemNameFormatter(b.i18nBundle),
				b.i18nBundle,
			)

			if b.fields.GetNameText() {
				resultRow.NameText, err = pictureNameFormatter.FormatText(nameData, b.lang)
				if err != nil {
					return fmt.Errorf("format picture name: %w", err)
				}
			}

			if b.fields.GetNameHtml() {
				resultRow.NameHtml, err = pictureNameFormatter.FormatHTML(nameData, b.lang)
				if err != nil {
					return fmt.Errorf("format picture HTML: %w", err)
				}
			}
		}
	}

	return nil
}

func (b *pictureBatch) loadDfDistances(
	ctx context.Context, ids []int64, dfDistanceRequest *pb.DfDistanceRequest,
) error {
	ddOptions, err := querymapper.DfDistanceListOptionsFromProto(dfDistanceRequest.GetOptions())
	if err != nil {
		return fmt.Errorf("convert distance options: %w", err)
	}

	if ddOptions == nil {
		ddOptions = &query.DfDistanceListOptions{}
	}

	ddRows, err := b.picturesRepository.DfDistances(
		ctx, ids,
		ddOptions,
		dfDistanceRequest.GetLimit(),
	)
	if err != nil {
		return fmt.Errorf("load picture distances: %w", err)
	}

	extractor, err := b.extractor.dependencies.DfDistanceExtractor(ctx)
	if err != nil {
		return err
	}

	res, err := extractor.ExtractRows(
		ctx,
		ddRows,
		dfDistanceRequest.GetFields(),
		b.lang,
		b.userCtx,
	)
	if err != nil {
		return fmt.Errorf("extract picture distances: %w", err)
	}

	b.distances = make(map[int64][]*pb.DfDistance, len(ids))

	for _, match := range res {
		id := match.GetSrcPictureId()
		b.distances[id] = append(b.distances[id], match)
	}

	return nil
}
