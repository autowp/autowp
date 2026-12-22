package items

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"html"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/attrs"
	"github.com/autowp/goautowp/internal/audit"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/autowp/goautowp/internal/brandssprite"
	"github.com/autowp/goautowp/internal/catalogue"
	"github.com/autowp/goautowp/internal/compliance"
	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/frontend"
	"github.com/autowp/goautowp/internal/hosts"
	"github.com/autowp/goautowp/internal/i18nbundle"
	"github.com/autowp/goautowp/internal/inboxbrands"
	"github.com/autowp/goautowp/internal/index"
	"github.com/autowp/goautowp/internal/itemofdaycache"
	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/messaging"
	"github.com/autowp/goautowp/internal/pictures"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/textstorage"
	"github.com/autowp/goautowp/internal/transport/extraction"
	"github.com/autowp/goautowp/internal/transport/grpc/grpcerrors"
	"github.com/autowp/goautowp/internal/transport/grpc/itemextractor"
	"github.com/autowp/goautowp/internal/transport/grpc/itemmapper"
	"github.com/autowp/goautowp/internal/transport/grpc/itemparentextractor"
	"github.com/autowp/goautowp/internal/transport/grpc/querymapper"
	"github.com/autowp/goautowp/internal/users"
	"github.com/autowp/goautowp/internal/util"
	"github.com/autowp/goautowp/internal/validation"
	"github.com/nicksnyder/go-i18n/v2/i18n"
	"github.com/redis/go-redis/v9"
	"github.com/twpayne/go-geom"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
)

var errNoEndpointProvided = errors.New("no endpoints provided")

const (
	itemFollowupTimeout   = 30 * time.Second
	itemLinkNameMaxLength = 255

	// The popover shows ten items and an "and others" suffix if an eleventh exists.
	newItemsLimit = 11

	typicalPicturesInList             = 4
	topSpecsContributorsCacheDuration = time.Hour

	topSpecsContributorsValuesCountThreshold = 10
	topSpecsContributorsInDays               = 3
	topSpecsContributorsLimit                = 4

	messageItemModerURL     = "ItemModerURL"
	messageItemName         = "ItemName"
	messageUserURL          = "UserURL"
	messageChangesFromField = "From"
	messageChangesToField   = "To"
)

const (
	invalidVehicleTypeIDs       = "invalid item or vehicle type ID"
	invalidLinkID               = "invalid link ID"
	invalidItemID               = "invalid item ID"
	invalidHierarchyIDs         = "invalid hierarchy IDs"
	itemNameField               = "name"
	itemParentNameField         = "name"
	itemLinkNameField           = "name"
	itemLanguageNameField       = "name"
	itemLanguageLanguageField   = "language"
	itemParentLanguageNameField = "name"
)

func validateItemParent(parent *pb.ItemParent) ([]*errdetails.BadRequest_FieldViolation, error) {
	if parent.GetItemId() <= 0 {
		return []*errdetails.BadRequest_FieldViolation{{Field: "item_id", Description: invalidItemID}}, nil
	}

	if parent.GetParentId() <= 0 {
		return []*errdetails.BadRequest_FieldViolation{{Field: "parent_id", Description: "invalid parent ID"}}, nil
	}

	var (
		result   = make([]*errdetails.BadRequest_FieldViolation, 0)
		problems []string
		err      error
	)

	catnameInputFilter := validation.InputFilter{
		Filters: []validation.FilterInterface{
			&validation.StringTrimFilter{},
			&validation.StringSingleSpaces{},
			&validation.StringToLower{},
			&validation.StringSanitizeFilename{},
		},
		Validators: []validation.ValidatorInterface{
			&validation.StringLength{Max: schema.ItemParentMaxCatname},
		},
	}

	parent.Catname, problems, err = catnameInputFilter.IsValidString(parent.GetCatname())
	if err != nil {
		return nil, fmt.Errorf("items.validateItemParent: IsValidString: %w", err)
	}

	for _, fv := range problems {
		result = append(result, &errdetails.BadRequest_FieldViolation{
			Field:       itemParentNameField,
			Description: fv,
		})
	}

	return result, nil
}

type Server struct {
	pb.UnimplementedItemsServer

	repository            *items.Repository
	itemParentLanguage    *items.ItemParentLanguageRepository
	auth                  *authn.Service
	contentLanguages      []string
	textstorageRepository *textstorage.Repository
	extractor             *itemextractor.Extractor
	i18n                  *i18nbundle.I18n
	attrsRepository       *attrs.Repository
	picturesRepository    *pictures.Repository
	index                 *index.Cache
	usersRepository       *users.Repository
	messagingRepository   *messaging.Repository
	hostManager           *hosts.Manager
	itemParentExtractor   *itemparentextractor.Extractor
	redis                 *redis.Client
	catalogue             *catalogue.Service
	fileStorageConfig     config.FileStorageConfig
	itemOfDayCached       *itemofdaycache.Cache
	inboxBrandsCached     *inboxbrands.Cache
}

type ServerDependencies struct {
	Repository            *items.Repository
	ItemParentLanguage    *items.ItemParentLanguageRepository
	Auth                  *authn.Service
	ContentLanguages      []string
	TextStorageRepository *textstorage.Repository
	Extractor             *itemextractor.Extractor
	I18n                  *i18nbundle.I18n
	AttrsRepository       *attrs.Repository
	PicturesRepository    *pictures.Repository
	Index                 *index.Cache
	UsersRepository       *users.Repository
	MessagingRepository   *messaging.Repository
	HostManager           *hosts.Manager
	ItemParentExtractor   *itemparentextractor.Extractor
	Redis                 *redis.Client
	Catalogue             *catalogue.Service
	FileStorageConfig     config.FileStorageConfig
	ItemOfDayCached       *itemofdaycache.Cache
	InboxBrandsCached     *inboxbrands.Cache
}

func NewServer(deps ServerDependencies) *Server {
	return &Server{
		repository:            deps.Repository,
		itemParentLanguage:    deps.ItemParentLanguage,
		auth:                  deps.Auth,
		contentLanguages:      deps.ContentLanguages,
		textstorageRepository: deps.TextStorageRepository,
		extractor:             deps.Extractor,
		i18n:                  deps.I18n,
		attrsRepository:       deps.AttrsRepository,
		picturesRepository:    deps.PicturesRepository,
		index:                 deps.Index,
		usersRepository:       deps.UsersRepository,
		messagingRepository:   deps.MessagingRepository,
		hostManager:           deps.HostManager,
		itemParentExtractor:   deps.ItemParentExtractor,
		redis:                 deps.Redis,
		catalogue:             deps.Catalogue,
		fileStorageConfig:     deps.FileStorageConfig,
		itemOfDayCached:       deps.ItemOfDayCached,
		inboxBrandsCached:     deps.InboxBrandsCached,
	}
}

func (s *Server) GetBrands(
	ctx context.Context,
	in *pb.GetBrandsRequest,
) (*pb.BrandsList, error) {
	if s == nil {
		return nil, status.Error(codes.Internal, "self not initialized")
	}

	lang := in.GetLanguage()

	resultArray, err := s.index.BrandsCache(ctx, lang)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	result := make([]*pb.BrandsListLine, 0, len(resultArray))

	for _, line := range resultArray {
		characters := make([]*pb.BrandsListCharacter, 0, len(line.Characters))

		for _, character := range line.Characters {
			rows := make([]*pb.BrandsListItem, 0, len(character.Items))
			for _, item := range character.Items {
				rows = append(rows, &pb.BrandsListItem{
					Id:                    item.ID,
					Catname:               item.Catname,
					Name:                  item.Name,
					ItemsCount:            item.ItemsCount,
					NewItemsCount:         item.NewItemsCount,
					AcceptedPicturesCount: item.AcceptedPicturesCount,
				})
			}

			characters = append(characters, &pb.BrandsListCharacter{
				Id:        character.ID,
				Character: character.Character,
				Items:     rows,
			})
		}

		var category pb.BrandsListLine_Category

		switch line.Category {
		case items.BrandsListCategoryDefault:
			category = pb.BrandsListLine_DEFAULT
		case items.BrandsListCategoryNumber:
			category = pb.BrandsListLine_NUMBER
		case items.BrandsListCategoryCyrillic:
			category = pb.BrandsListLine_CYRILLIC
		case items.BrandsListCategoryLatin:
			category = pb.BrandsListLine_LATIN
		}

		result = append(result, &pb.BrandsListLine{
			Category:   category,
			Characters: characters,
		})
	}

	return &pb.BrandsList{Lines: result}, nil
}

func (s *Server) GetTopBrandsList(
	ctx context.Context,
	in *pb.GetTopBrandsListRequest,
) (*pb.TopBrandsList, error) {
	if s == nil {
		return nil, status.Error(codes.Internal, "self not initialized")
	}

	cache, err := s.index.TopBrandsCache(ctx, in.GetLanguage())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	brands := make([]*pb.TopBrandsListItem, len(cache.Items))
	for idx, brand := range cache.Items {
		brands[idx] = &pb.TopBrandsListItem{
			Id:            brand.ID,
			Catname:       util.NullStringToString(brand.Catname),
			Name:          brand.NameOnly,
			ItemsCount:    brand.DescendantsCount,
			NewItemsCount: brand.NewDescendantsCount,
		}
	}

	count, err := util.Count32(int64(cache.Total))
	if err != nil {
		return nil, status.Error(codes.OutOfRange, err.Error())
	}

	return &pb.TopBrandsList{
		Brands: brands,
		Total:  count,
	}, nil
}

func (s *Server) GetTopPersonsList(
	ctx context.Context,
	in *pb.GetTopPersonsListRequest,
) (*pb.TopPersonsList, error) {
	var pictureItemType schema.PictureItemType

	switch in.GetPictureItemType() { //nolint:exhaustive // Only content and author links are supported.
	case pb.PictureItemType_PICTURE_ITEM_CONTENT:
		pictureItemType = schema.PictureItemTypeContent
	case pb.PictureItemType_PICTURE_ITEM_AUTHOR:
		pictureItemType = schema.PictureItemTypeAuthor
	default:
		return nil, status.Error(codes.InvalidArgument, "Unexpected picture_item_type")
	}

	res, err := s.index.PersonsCache(ctx, pictureItemType, in.GetLanguage())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	is := make([]*pb.TopPersonsListItem, len(res))
	for idx, b := range res {
		is[idx] = &pb.TopPersonsListItem{
			Id:   b.ID,
			Name: b.NameOnly,
		}
	}

	return &pb.TopPersonsList{
		Items: is,
	}, nil
}

func (s *Server) GetTopFactoriesList(
	ctx context.Context,
	in *pb.GetTopFactoriesListRequest,
) (*pb.TopFactoriesList, error) {
	res, err := s.index.FactoriesCache(ctx, in.GetLanguage())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	is := make([]*pb.TopFactoriesListItem, len(res))
	for idx, b := range res {
		is[idx] = &pb.TopFactoriesListItem{
			Id:       b.ID,
			Name:     b.NameOnly,
			Count:    b.ChildItemsCount,
			NewCount: b.NewChildItemsCount,
		}
	}

	return &pb.TopFactoriesList{
		Items: is,
	}, nil
}

func (s *Server) GetTopCategoriesList(
	ctx context.Context,
	in *pb.GetTopCategoriesListRequest,
) (*pb.TopCategoriesList, error) {
	res, err := s.index.CategoriesCache(ctx, in.GetLanguage())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	is := make([]*pb.TopCategoriesListItem, len(res))
	for idx, itm := range res {
		is[idx] = &pb.TopCategoriesListItem{
			Id:       itm.ID,
			Name:     itm.NameOnly,
			Catname:  util.NullStringToString(itm.Catname),
			Count:    itm.DescendantsCount,
			NewCount: itm.NewDescendantsCount,
		}
	}

	return &pb.TopCategoriesList{
		Items: is,
	}, nil
}

func (s *Server) GetTopTwinsBrandsList(
	ctx context.Context,
	in *pb.GetTopTwinsBrandsListRequest,
) (*pb.TopTwinsBrandsList, error) {
	twinsData, err := s.index.TwinsCache(ctx, in.GetLanguage())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	is := make([]*pb.TwinsBrandsListItem, len(twinsData.Res))
	for idx, twin := range twinsData.Res {
		is[idx] = &pb.TwinsBrandsListItem{
			Id:       twin.ID,
			Catname:  util.NullStringToString(twin.Catname),
			Name:     twin.NameOnly,
			Count:    twin.DescendantsParentsCount,
			NewCount: twin.NewDescendantsParentsCount,
		}
	}

	count, err := util.Count32(int64(twinsData.Count))
	if err != nil {
		return nil, status.Error(codes.OutOfRange, err.Error())
	}

	return &pb.TopTwinsBrandsList{
		Items: is,
		Count: count,
	}, nil
}

func (s *Server) GetTwinsBrandsList(
	ctx context.Context,
	in *pb.GetTwinsBrandsListRequest,
) (*pb.TwinsBrandsList, error) {
	twinsData, _, err := s.repository.List(ctx, &query.ItemListOptions{
		Language: in.GetLanguage(),
		ItemParentCacheDescendant: &query.ItemParentCacheListOptions{
			ItemParentByItemID: &query.ItemParentListOptions{
				ParentItems: &query.ItemListOptions{
					TypeID: []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDTwins},
				},
			},
		},
		TypeID:     []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDBrand},
		SortByName: true,
	}, &items.ItemFields{
		NameOnly:                   true,
		DescendantsParentsCount:    true,
		NewDescendantsParentsCount: true,
	}, items.OrderByNone, false)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	is := make([]*pb.TwinsBrandsListItem, len(twinsData))
	for idx, brand := range twinsData {
		is[idx] = &pb.TwinsBrandsListItem{
			Id:       brand.ID,
			Catname:  util.NullStringToString(brand.Catname),
			Name:     brand.NameOnly,
			Count:    brand.DescendantsParentsCount,
			NewCount: brand.NewDescendantsParentsCount,
		}
	}

	return &pb.TwinsBrandsList{
		Items: is,
	}, nil
}

// requestsModeratorOnlyFields reports whether fields asks for any field
// that's only meant to be visible to moderators.
func requestsModeratorOnlyFields(fields *items.ItemFields) bool {
	return fields != nil && (fields.InboxPicturesCount || fields.CommentsAttentionsCount || fields.Meta)
}

// requestsModeratorOnlyListFilter reports whether inOptions asks for a list
// filter that's only meant to be usable by moderators.
func requestsModeratorOnlyListFilter(inOptions *pb.ItemListOptions) bool {
	return inOptions.GetExcludeSelfAndChilds() > 0 || inOptions.GetAutocomplete() != "" ||
		inOptions.GetSuggestionsTo() != 0
}

func (s *Server) Item(ctx context.Context, in *pb.ItemRequest) (*pb.Item, error) {
	if in.GetId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, invalidItemID)
	}

	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	isModer := util.Contains(userCtx.Roles, users.RoleModer)

	fields := itemmapper.FieldsFromProto(in.GetFields())

	if requestsModeratorOnlyFields(fields) && !isModer {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	res, err := s.repository.Item(ctx, &query.ItemListOptions{
		ItemID:   in.GetId(),
		Language: in.GetLanguage(),
	}, fields)
	if err != nil {
		if errors.Is(err, items.ErrItemNotFound) {
			return nil, status.Error(codes.NotFound, err.Error())
		}

		return nil, status.Error(codes.Internal, err.Error())
	}

	result, err := s.extractor.Extract(ctx, res, in.GetFields(), in.GetLanguage(), userCtx)

	return result, errutil.Wrap(err, "items.Item: Extract")
}

func (s *Server) List(ctx context.Context, in *pb.ItemsRequest) (*pb.ItemList, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	isModer := util.Contains(userCtx.Roles, users.RoleModer)

	fields := itemmapper.FieldsFromProto(in.GetFields())
	if requestsModeratorOnlyFields(fields) && !isModer {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	inOptions := in.GetOptions()

	if requestsModeratorOnlyListFilter(inOptions) && !isModer {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	options, err := querymapper.ItemListOptionsFromProto(inOptions)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	if options == nil {
		options = &query.ItemListOptions{}
	}

	options.Language = in.GetLanguage()
	options.Limit = in.GetLimit()
	options.Page = in.GetPage()

	relatedGroupsOf := inOptions.GetRelatedGroupsOf()
	if relatedGroupsOf != 0 {
		groups, err := s.repository.RelatedCarGroups(ctx, relatedGroupsOf)
		if err != nil {
			return nil, status.Error(codes.Internal, err.Error())
		}

		options.ItemIDs = slices.Collect(maps.Keys(groups))
		if len(options.ItemIDs) == 0 {
			options.ItemIDs = []int64{0}
		}
	}

	var order items.OrderBy

	order, options.SortByName = itemmapper.OrderFromProto(in.GetOrder())

	res, pages, err := s.repository.List(ctx, options, fields, order, true)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	extracted, err := s.extractor.ExtractList(ctx, res, in.GetFields(), in.GetLanguage(), userCtx)
	if err != nil {
		return nil, fmt.Errorf("items.List: ExtractList: %w", err)
	}

	var paginator *pb.Pages
	if pages != nil {
		paginator = &pb.Pages{
			PageCount:      pages.PageCount,
			Current:        pages.Current,
			TotalItemCount: pages.TotalItemCount,
		}
	}

	return &pb.ItemList{
		Items:     extracted,
		Paginator: paginator,
	}, nil
}

func (s *Server) GetItemsFirstChars(
	ctx context.Context,
	in *pb.ItemsFirstCharsRequest,
) (*pb.AlphaResponse, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	isModer := util.Contains(userCtx.Roles, users.RoleModer)

	inOptions := in.GetOptions()

	if requestsModeratorOnlyListFilter(inOptions) && !isModer {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	options, err := querymapper.ItemListOptionsFromProto(inOptions)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	if options == nil {
		options = &query.ItemListOptions{}
	}

	options.Language = in.GetLanguage()

	chars, err := s.repository.ItemsFirstChars(ctx, options)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return categorizeFirstChars(chars), nil
}

func (s *Server) GetContentLanguages(
	_ context.Context,
	_ *emptypb.Empty,
) (*pb.ContentLanguages, error) {
	return &pb.ContentLanguages{
		Languages: s.contentLanguages,
	}, nil
}

func (s *Server) GetItemLink(
	ctx context.Context,
	in *pb.ItemLinksRequest,
) (*pb.ItemLink, error) {
	if in.GetOptions().GetId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, invalidLinkID)
	}

	options, err := querymapper.LinkListOptionsFromProto(in.GetOptions())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	row, err := s.repository.Link(ctx, options)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, status.Error(codes.NotFound, grpcerrors.NotFoundMessage)
	}

	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return itemmapper.LinkToProto(row), nil
}

func (s *Server) GetItemLinks(
	ctx context.Context,
	in *pb.ItemLinksRequest,
) (*pb.ItemLinks, error) {
	inOptions := in.GetOptions()

	descendant := inOptions.GetItemParentCacheDescendant()
	if inOptions.GetId() < 0 || inOptions.GetItemId() < 0 {
		return nil, status.Error(codes.InvalidArgument, invalidItemID)
	}

	if inOptions.GetId() == 0 && inOptions.GetItemId() == 0 &&
		descendant.GetItemId() <= 0 && descendant.GetParentId() <= 0 &&
		descendant.GetItemsByItemId().GetId() <= 0 && descendant.GetItemsByParentId().GetId() <= 0 &&
		descendant.GetPictureItemsByItemId().GetPictureId() <= 0 &&
		descendant.GetPictureItemsByParentId().GetPictureId() <= 0 {
		return nil, status.Error(codes.PermissionDenied, "Item link lookup requires an item, link or picture")
	}

	options, err := querymapper.LinkListOptionsFromProto(inOptions)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	rows, err := s.repository.Links(ctx, options)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &pb.ItemLinks{
		Items: itemmapper.LinksToProto(rows),
	}, nil
}

func (s *Server) DeleteItemLink(
	ctx context.Context,
	in *pb.ItemLinkRequest,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if !util.Contains(userCtx.Roles, users.RoleCarsModer) {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	err = s.repository.DeleteLink(ctx, in.GetId())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) CreateItemLink(
	ctx context.Context,
	in *pb.ItemLink,
) (*pb.CreateItemLinkResponse, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if !util.Contains(userCtx.Roles, users.RoleCarsModer) {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	if in.GetItemId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, invalidItemID)
	}

	InvalidParams, err := validateItemLink(in)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if len(InvalidParams) > 0 {
		return nil, grpcerrors.FieldViolations(InvalidParams)
	}

	id, err := s.repository.CreateLink(ctx, schema.LinkRow{
		Name: in.GetName(), URL: in.GetUrl(), Type: in.GetType(), ItemID: in.GetItemId(),
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, status.Error(codes.NotFound, grpcerrors.NotFoundMessage)
	}

	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &pb.CreateItemLinkResponse{
		Id: id,
	}, nil
}

func (s *Server) UpdateItemLink(
	ctx context.Context,
	in *pb.ItemLink,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if !util.Contains(userCtx.Roles, users.RoleCarsModer) {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	if in.GetItemId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, invalidItemID)
	}

	if in.GetId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, invalidLinkID)
	}

	InvalidParams, err := validateItemLink(in)
	if err != nil {
		return nil, err
	}

	if len(InvalidParams) > 0 {
		return nil, grpcerrors.FieldViolations(InvalidParams)
	}

	err = s.repository.UpdateLink(ctx, schema.LinkRow{
		ID: in.GetId(), Name: in.GetName(), URL: in.GetUrl(), Type: in.GetType(), ItemID: in.GetItemId(),
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, status.Error(codes.NotFound, grpcerrors.NotFoundMessage)
	}

	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &emptypb.Empty{}, nil
}

func validateItemLink(link *pb.ItemLink) ([]*errdetails.BadRequest_FieldViolation, error) {
	var (
		result   = make([]*errdetails.BadRequest_FieldViolation, 0)
		problems []string
		err      error
	)

	nameInputFilter := validation.InputFilter{
		Filters: []validation.FilterInterface{
			&validation.StringTrimFilter{},
			&validation.StringSingleSpaces{},
		},
		Validators: []validation.ValidatorInterface{
			&validation.StringLength{Min: 0, Max: itemLinkNameMaxLength},
		},
	}

	link.Name, problems, err = nameInputFilter.IsValidString(link.GetName())
	if err != nil {
		return nil, fmt.Errorf("items.validateItemLink: name: %w", err)
	}

	for _, fv := range problems {
		result = append(result, &errdetails.BadRequest_FieldViolation{
			Field:       itemLinkNameField,
			Description: fv,
		})
	}

	urlInputFilter := validation.InputFilter{
		Filters: []validation.FilterInterface{&validation.StringTrimFilter{}},
		Validators: []validation.ValidatorInterface{
			&validation.URL{},
			&validation.StringLength{Min: 0, Max: itemLinkNameMaxLength},
		},
	}

	link.Url, problems, err = urlInputFilter.IsValidString(link.GetUrl())
	if err != nil {
		return nil, fmt.Errorf("items.validateItemLink: URL: %w", err)
	}

	for _, fv := range problems {
		result = append(result, &errdetails.BadRequest_FieldViolation{
			Field:       "url",
			Description: fv,
		})
	}

	typeInputFilter := validation.InputFilter{
		Filters: []validation.FilterInterface{&validation.StringTrimFilter{}},
		Validators: []validation.ValidatorInterface{
			&validation.InArray{HaystackString: []string{
				"default",
				"official",
				"club",
				"helper",
			}},
		},
	}

	link.Type, problems, err = typeInputFilter.IsValidString(link.GetType())
	if err != nil {
		return nil, fmt.Errorf("items.validateItemLink: type: %w", err)
	}

	for _, fv := range problems {
		result = append(result, &errdetails.BadRequest_FieldViolation{
			Field:       "type",
			Description: fv,
		})
	}

	return result, nil
}

func (s *Server) GetItemVehicleTypes(
	ctx context.Context,
	in *pb.GetItemVehicleTypesRequest,
) (*pb.GetItemVehicleTypesResponse, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if !util.Contains(userCtx.Roles, users.RoleModer) {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	if in.GetItemId() < 0 || in.GetVehicleTypeId() < 0 || (in.GetItemId() == 0 && in.GetVehicleTypeId() == 0) {
		return nil, status.Error(codes.InvalidArgument, invalidVehicleTypeIDs)
	}

	rows, err := s.repository.ItemVehicleTypes(ctx, in.GetItemId(), in.GetVehicleTypeId())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	res := make([]*pb.ItemVehicleType, 0, len(rows))
	for _, row := range rows {
		res = append(res, &pb.ItemVehicleType{ItemId: row.ItemID, VehicleTypeId: row.VehicleTypeID})
	}

	return &pb.GetItemVehicleTypesResponse{
		Items: res,
	}, nil
}

func (s *Server) GetItemVehicleType(
	ctx context.Context,
	in *pb.ItemVehicleTypeRequest,
) (*pb.ItemVehicleType, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if !util.Contains(userCtx.Roles, users.RoleModer) {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	if in.GetItemId() <= 0 || in.GetVehicleTypeId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, invalidVehicleTypeIDs)
	}

	row, err := s.repository.ItemVehicleType(ctx, in.GetItemId(), in.GetVehicleTypeId())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, status.Error(codes.NotFound, grpcerrors.NotFoundMessage)
	}

	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &pb.ItemVehicleType{
		ItemId:        row.ItemID,
		VehicleTypeId: row.VehicleTypeID,
	}, nil
}

func (s *Server) CreateItemVehicleType(
	ctx context.Context,
	in *pb.ItemVehicleType,
) (*emptypb.Empty, error) {
	return s.mutateItemVehicleType(ctx, in.GetItemId(), in.GetVehicleTypeId(), s.repository.AddItemVehicleType)
}

func (s *Server) DeleteItemVehicleType(
	ctx context.Context,
	in *pb.ItemVehicleTypeRequest,
) (*emptypb.Empty, error) {
	return s.mutateItemVehicleType(ctx, in.GetItemId(), in.GetVehicleTypeId(), s.repository.RemoveItemVehicleType)
}

func (s *Server) GetItemLanguages(
	ctx context.Context, in *pb.GetItemLanguagesRequest,
) (*pb.ItemLanguages, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if !util.Contains(userCtx.Roles, users.RoleModer) {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	rows, err := s.repository.ItemLanguageList(ctx, in.GetItemId())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	textIDs := make(map[int32]struct{}, len(rows)*2)
	for _, row := range rows {
		if row.TextID > 0 {
			textIDs[row.TextID] = struct{}{}
		}

		if row.FullTextID > 0 {
			textIDs[row.FullTextID] = struct{}{}
		}
	}

	texts, err := s.textstorageRepository.Texts(ctx, slices.Collect(maps.Keys(textIDs)))
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	result := make([]*pb.ItemLanguage, len(rows))

	for idx, row := range rows {
		// Texts omits missing IDs; preserve Text's error for dangling references.
		for _, id := range []int32{row.TextID, row.FullTextID} {
			if _, found := texts[id]; id > 0 && !found {
				return nil, status.Errorf(codes.Internal, "%s: `%v`", textstorage.ErrTextNotFound, id)
			}
		}

		result[idx] = &pb.ItemLanguage{
			ItemId:     row.ItemID,
			Name:       row.Name,
			Language:   row.Language,
			TextId:     row.TextID,
			Text:       texts[row.TextID],
			FullTextId: row.FullTextID,
			FullText:   texts[row.FullTextID],
		}
	}

	return &pb.ItemLanguages{
		Items: result,
	}, nil
}

func (s *Server) UpdateItemLanguage(
	ctx context.Context,
	in *pb.ItemLanguage,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if !util.Contains(userCtx.Roles, users.RoleModer) {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	if in.GetItemId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, invalidItemID)
	}

	InvalidParams, err := validateItemLanguage(in, s.contentLanguages)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if len(InvalidParams) > 0 {
		return nil, grpcerrors.FieldViolations(InvalidParams)
	}

	err = s.writeItem(ctx, in.GetItemId(), func(write *itemWrite) error {
		return s.updateLanguage(ctx, write, in, userCtx.UserID)
	})
	if err != nil {
		return nil, err
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) GetItemParentLanguages(
	ctx context.Context, in *pb.GetItemParentLanguagesRequest,
) (*pb.ItemParentLanguages, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if !util.Contains(userCtx.Roles, users.RoleModer) {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	rows, err := s.repository.ParentLanguageList(ctx, in.GetItemId(), in.GetParentId())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	result := make([]*pb.ItemParentLanguage, len(rows))
	for idx, row := range rows {
		result[idx] = &pb.ItemParentLanguage{
			ItemId:   row.ItemID,
			ParentId: row.ParentID,
			Name:     row.Name,
			Language: row.Language,
		}
	}

	return &pb.ItemParentLanguages{
		Items: result,
	}, nil
}

func (s *Server) GetStats(ctx context.Context, _ *emptypb.Empty) (*pb.StatsResponse, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if !util.Contains(userCtx.Roles, users.RoleModer) {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	var (
		totalBrands                        int32
		totalCars                          int32
		totalCarAttrs                      int32
		carAttrsValues                     int32
		carsWith4OrMorePictures            int32
		itemsWithBeginYear                 int32
		itemsWithBeginAndEndYears          int32
		itemsWithBeginAndEndYearsAndMonths int32
		brandsWithLogo                     int32
		totalPictures                      int32
		picturesWithCopyrights             int32
	)

	lookups := []func(context.Context) error{
		func(ctx context.Context) error {
			var err error

			totalBrands, err = util.CountResult32(s.repository.Count(ctx, query.ItemListOptions{
				TypeID: []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDBrand},
			}))

			return errutil.Wrap(err, "items.GetStats: count brands")
		},
		func(ctx context.Context) error {
			var err error

			totalCars, err = util.CountResult32(s.repository.Count(ctx, query.ItemListOptions{
				TypeID: []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDVehicle},
			}))

			return errutil.Wrap(err, "items.GetStats: count cars")
		},
		func(ctx context.Context) error {
			var err error

			totalCarAttrs, err = s.attrsRepository.TotalZoneAttrs(ctx, 1)

			return errutil.Wrap(err, "items.GetStats: TotalZoneAttrs")
		},
		func(ctx context.Context) error {
			var err error

			carAttrsValues, err = s.attrsRepository.TotalValues(ctx)

			return errutil.Wrap(err, "items.GetStats: TotalValues")
		},
		func(ctx context.Context) error {
			var err error

			carsWith4OrMorePictures, err = s.repository.ItemsWithPicturesCount(ctx, typicalPicturesInList)

			return errutil.Wrap(err, "items.GetStats: ItemsWithPicturesCount")
		},
		func(ctx context.Context) error {
			var err error

			itemsWithBeginYear, err = util.CountResult32(s.repository.Count(ctx, query.ItemListOptions{
				HasBeginYear: true,
			}))

			return errutil.Wrap(err, "items.GetStats: count dated items")
		},
		func(ctx context.Context) error {
			var err error

			itemsWithBeginAndEndYears, err = util.CountResult32(s.repository.Count(ctx, query.ItemListOptions{
				HasBeginYear: true,
				HasEndYear:   true,
			}))

			return errutil.Wrap(err, "items.GetStats: count year ranges")
		},
		func(ctx context.Context) error {
			var err error

			itemsWithBeginAndEndYearsAndMonths, err = util.CountResult32(s.repository.Count(ctx, query.ItemListOptions{
				HasBeginYear:  true,
				HasEndYear:    true,
				HasBeginMonth: true,
				HasEndMonth:   true,
			}))

			return errutil.Wrap(err, "items.GetStats: count month ranges")
		},
		func(ctx context.Context) error {
			var err error

			brandsWithLogo, err = util.CountResult32(s.repository.Count(ctx, query.ItemListOptions{
				HasLogo: true,
				TypeID:  []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDBrand},
			}))

			return errutil.Wrap(err, "items.GetStats: count brands with logo")
		},
		func(ctx context.Context) error {
			var err error

			totalPictures, err = util.CountResult32(s.picturesRepository.Count(ctx, &query.PictureListOptions{}))

			return errutil.Wrap(err, "items.GetStats: count pictures")
		},
		func(ctx context.Context) error {
			var err error

			picturesWithCopyrights, err = util.CountResult32(s.picturesRepository.Count(ctx, &query.PictureListOptions{
				HasCopyrights: true,
			}))

			return errutil.Wrap(err, "items.GetStats: count pictures with copyrights")
		},
	}

	if err := extraction.Run(ctx, lookups); err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	totalValues, err := util.Count32(int64(totalCars) * int64(totalCarAttrs))
	if err != nil {
		return nil, status.Error(codes.OutOfRange, err.Error())
	}

	return &pb.StatsResponse{
		Values: []*pb.StatsValue{
			{
				Name:  "moder/statistics/photos-with-copyrights",
				Total: totalPictures,
				Value: picturesWithCopyrights,
			},
			{
				Name:  "moder/statistics/vehicles-with-4-or-more-photos",
				Total: totalCars,
				Value: carsWith4OrMorePictures,
			},
			{
				Name:  "moder/statistics/specifications-values",
				Total: totalValues,
				Value: carAttrsValues,
			},
			{
				Name:  "moder/statistics/brand-logos",
				Total: totalBrands,
				Value: brandsWithLogo,
			},
			{
				Name:  "moder/statistics/from-years",
				Total: totalCars,
				Value: itemsWithBeginYear,
			},
			{
				Name:  "moder/statistics/from-and-to-years",
				Total: totalCars,
				Value: itemsWithBeginAndEndYears,
			},
			{
				Name:  "moder/statistics/from-and-to-years-and-months",
				Total: totalCars,
				Value: itemsWithBeginAndEndYearsAndMonths,
			},
		},
	}, nil
}

func validateItemLanguage(
	language *pb.ItemLanguage,
	languages []string,
) ([]*errdetails.BadRequest_FieldViolation, error) {
	var (
		result   = make([]*errdetails.BadRequest_FieldViolation, 0)
		problems []string
		err      error
	)

	// The default name is maintained by CreateItem and UpdateItem.
	if language.GetLanguage() == schema.DefaultLanguageCode ||
		!slices.Contains(languages, language.GetLanguage()) {
		result = append(result, &errdetails.BadRequest_FieldViolation{
			Field:       itemLanguageLanguageField,
			Description: "invalid language",
		})
	}

	nameInputFilter := validation.InputFilter{
		Filters: []validation.FilterInterface{
			&validation.StringTrimFilter{},
			&validation.StringSingleSpaces{},
		},
		Validators: []validation.ValidatorInterface{
			&validation.StringLength{Min: 0, Max: schema.ItemLanguageNameMaxLength},
		},
	}

	language.Name, problems, err = nameInputFilter.IsValidString(language.GetName())
	if err != nil {
		return nil, fmt.Errorf("items.validateItemLanguage: name: %w", err)
	}

	for _, fv := range problems {
		result = append(result, &errdetails.BadRequest_FieldViolation{
			Field:       itemLanguageNameField,
			Description: fv,
		})
	}

	textInputFilter := validation.InputFilter{
		Filters: []validation.FilterInterface{&validation.StringTrimFilter{}},
		Validators: []validation.ValidatorInterface{
			&validation.StringLength{Min: 0, Max: items.ItemLanguageTextMaxLength},
		},
	}

	language.Text, problems, err = textInputFilter.IsValidString(language.GetText())
	if err != nil {
		return nil, fmt.Errorf("items.validateItemLanguage: text: %w", err)
	}

	for _, fv := range problems {
		result = append(result, &errdetails.BadRequest_FieldViolation{
			Field:       "text",
			Description: fv,
		})
	}

	fullTextInputFilter := validation.InputFilter{
		Filters: []validation.FilterInterface{&validation.StringTrimFilter{}},
		Validators: []validation.ValidatorInterface{
			&validation.StringLength{Min: 0, Max: items.ItemLanguageFullTextMaxLength},
		},
	}

	language.FullText, problems, err = fullTextInputFilter.IsValidString(language.GetFullText())
	if err != nil {
		return nil, fmt.Errorf("items.validateItemLanguage: full text: %w", err)
	}

	for _, fv := range problems {
		result = append(result, &errdetails.BadRequest_FieldViolation{
			Field:       "full_text",
			Description: fv,
		})
	}

	return result, nil
}

func validateItemParentLanguage(language *pb.ItemParentLanguage) ([]*errdetails.BadRequest_FieldViolation, error) {
	var (
		result   = make([]*errdetails.BadRequest_FieldViolation, 0)
		problems []string
		err      error
	)

	nameInputFilter := validation.InputFilter{
		Filters: []validation.FilterInterface{
			&validation.StringTrimFilter{},
			&validation.StringSingleSpaces{},
		},
		Validators: []validation.ValidatorInterface{
			&validation.StringLength{Min: 0, Max: schema.ItemLanguageNameMaxLength},
		},
	}

	language.Name, problems, err = nameInputFilter.IsValidString(language.GetName())
	if err != nil {
		return nil, fmt.Errorf("items.validateItemParentLanguage: IsValidString: %w", err)
	}

	for _, fv := range problems {
		result = append(result, &errdetails.BadRequest_FieldViolation{
			Field:       itemParentLanguageNameField,
			Description: fv,
		})
	}

	return result, nil
}

func (s *Server) SetItemParentLanguage(
	ctx context.Context,
	in *pb.ItemParentLanguage,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if !util.Contains(userCtx.Roles, users.RoleModer) {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	if in.GetItemId() <= 0 || in.GetParentId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, invalidHierarchyIDs)
	}

	if !slices.Contains(s.contentLanguages, in.GetLanguage()) {
		return nil, grpcerrors.FieldViolations(
			[]*errdetails.BadRequest_FieldViolation{
				{Field: itemLanguageLanguageField, Description: "invalid language"},
			},
		)
	}

	InvalidParams, err := validateItemParentLanguage(in)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if len(InvalidParams) > 0 {
		return nil, grpcerrors.FieldViolations(InvalidParams)
	}

	err = s.itemParentLanguage.SetItemParentLanguage(
		ctx,
		in.GetParentId(),
		in.GetItemId(),
		in.GetLanguage(),
		in.GetName(),
		false,
	)
	if errors.Is(err, items.ErrItemNotFound) {
		return nil, status.Error(codes.NotFound, err.Error())
	}

	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	followup, cancel := context.WithTimeout(context.WithoutCancel(ctx), itemFollowupTimeout)
	defer cancel()

	if err := s.itemOfDayCached.FlushHierarchy(followup, in.GetItemId()); err != nil {
		logging.Warnf("flush parent translation: %s", err)
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) GetBrandNewItems(
	ctx context.Context,
	in *pb.NewItemsRequest,
) (*pb.NewItemsResponse, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if in.GetItemId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, invalidItemID)
	}

	lang := in.GetLanguage()

	brand, err := s.repository.Item(ctx, &query.ItemListOptions{
		TypeID:   []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDBrand},
		ItemID:   in.GetItemId(),
		Language: lang,
	}, &items.ItemFields{Logo: true})
	if err != nil {
		if errors.Is(err, items.ErrItemNotFound) {
			return nil, status.Error(codes.NotFound, err.Error())
		}

		return nil, status.Error(codes.Internal, err.Error())
	}

	extractedBrand, err := s.extractor.Extract(
		ctx,
		brand,
		&pb.ItemFields{Brandicon: true},
		lang,
		userCtx,
	)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	carList, _, err := s.repository.List(ctx, &query.ItemListOptions{
		Language: lang,
		ItemParentCacheAncestor: &query.ItemParentCacheListOptions{
			ExcludeSelf: true,
			ItemsByParentID: &query.ItemListOptions{
				Language: lang,
				ItemID:   brand.ID,
			},
		},
		CreatedInDays: items.NewDays,
		Limit:         newItemsLimit,
	}, &items.ItemFields{
		NameHTML: true,
	}, items.OrderByCreatedAt, false)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return s.newItemsResponse(ctx, extractedBrand, carList, lang, userCtx)
}

func (s *Server) GetNewItems(
	ctx context.Context,
	in *pb.NewItemsRequest,
) (*pb.NewItemsResponse, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if in.GetItemId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, invalidItemID)
	}

	lang := in.GetLanguage()

	category, err := s.repository.Item(ctx, &query.ItemListOptions{
		TypeID:   []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDCategory, schema.ItemTableItemTypeIDFactory},
		ItemID:   in.GetItemId(),
		Language: lang,
	}, nil)
	if err != nil {
		if errors.Is(err, items.ErrItemNotFound) {
			return nil, status.Error(codes.NotFound, err.Error())
		}

		return nil, status.Error(codes.Internal, err.Error())
	}

	extractedBrand, err := s.extractor.Extract(ctx, category, nil, lang, userCtx)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	options := items.NewLinkedItems(category)
	options.Language = lang
	options.Limit = newItemsLimit

	carList, _, err := s.repository.List(ctx, &options, &items.ItemFields{
		NameHTML: true,
	}, items.OrderByItemParentParentTimestamp, false)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return s.newItemsResponse(ctx, extractedBrand, carList, lang, userCtx)
}

func (s *Server) CreateItemParent(
	ctx context.Context,
	in *pb.ItemParent,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if !util.Contains(userCtx.Roles, users.RoleCarsModer) {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	InvalidParams, err := validateItemParent(in)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if len(InvalidParams) > 0 {
		return nil, grpcerrors.FieldViolations(InvalidParams)
	}

	return s.changeParent(
		ctx,
		items.ParentChange{
			ItemID:  in.GetItemId(),
			To:      in.GetParentId(),
			Type:    itemmapper.ParentTypeFromProto(in.GetType()),
			Catname: in.GetCatname(),
		},
		userCtx.UserID,
	)
}

func (s *Server) UpdateItemParent(
	ctx context.Context,
	in *pb.ItemParent,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if !util.Contains(userCtx.Roles, users.RoleCarsModer) {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	InvalidParams, err := validateItemParent(in)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if len(InvalidParams) > 0 {
		return nil, grpcerrors.FieldViolations(InvalidParams)
	}

	changed, err := s.repository.UpdateItemParent(
		ctx,
		in.GetItemId(),
		in.GetParentId(),
		itemmapper.ParentTypeFromProto(in.GetType()),
		in.GetCatname(),
		false,
	)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if changed {
		s.flushHierarchy(ctx, in.GetItemId())
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) DeleteItemParent(
	ctx context.Context,
	in *pb.DeleteItemParentRequest,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if !util.Contains(userCtx.Roles, users.RoleCarsModer) {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	if in.GetItemId() <= 0 || in.GetParentId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, invalidHierarchyIDs)
	}

	return s.changeParent(ctx, items.ParentChange{ItemID: in.GetItemId(), From: in.GetParentId()}, userCtx.UserID)
}

func (s *Server) MoveItemParent(
	ctx context.Context,
	in *pb.MoveItemParentRequest,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if !util.Contains(userCtx.Roles, users.RoleCarsModer) {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	if in.GetItemId() <= 0 || in.GetParentId() <= 0 || in.GetDestParentId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, invalidHierarchyIDs)
	}

	return s.changeParent(
		ctx,
		items.ParentChange{ItemID: in.GetItemId(), From: in.GetParentId(), To: in.GetDestParentId()},
		userCtx.UserID,
	)
}

func (s *Server) RefreshInheritance(
	ctx context.Context, in *pb.RefreshInheritanceRequest,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if !util.Contains(userCtx.Roles, users.RoleAdmin) {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	if in.GetItemId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, invalidItemID)
	}

	err = s.repository.RefreshInheritance(ctx, in.GetItemId(), s.attrsRepository.UpdateActualValuesTx)
	if err != nil {
		return nil, hierarchyError(err)
	}

	s.flushHierarchy(ctx, in.GetItemId())

	return &emptypb.Empty{}, nil
}

func (s *Server) SetUserItemSubscription(
	ctx context.Context, in *pb.SetUserItemSubscriptionRequest,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if !util.Contains(userCtx.Roles, users.RoleCarsModer) {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	if in.GetSubscribed() {
		err = s.repository.UserItemSubscribe(ctx, in.GetItemId(), userCtx.UserID)
	} else {
		err = s.repository.UserItemUnsubscribe(ctx, in.GetItemId(), userCtx.UserID)
	}

	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) GetBrandSections(
	ctx context.Context, in *pb.GetBrandSectionsRequest,
) (*pb.BrandSections, error) {
	if in.GetItemId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, invalidItemID)
	}

	item, err := s.repository.Item(ctx, &query.ItemListOptions{
		ItemID:   in.GetItemId(),
		TypeID:   []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDBrand},
		Language: in.GetLanguage(),
	}, nil)
	if err != nil {
		if errors.Is(err, items.ErrItemNotFound) {
			return nil, status.Error(codes.NotFound, err.Error())
		}

		return nil, status.Error(codes.Internal, err.Error())
	}

	sections, err := s.brandSections(ctx, in.GetLanguage(), item.ID, item.Catname.String)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &pb.BrandSections{
		Sections: sections,
	}, nil
}

type SectionPreset struct {
	Name       string
	CarTypeID  int64
	ItemTypeID []schema.ItemTableItemTypeID
	RouterLink []string
}

func (s *Server) GetItemParent(
	ctx context.Context,
	in *pb.ItemParentsRequest,
) (*pb.ItemParent, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	isModer := util.Contains(userCtx.Roles, users.RoleModer)
	if !isModer {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	inOptions := in.GetOptions()

	options, err := querymapper.ItemParentListOptionsFromProto(inOptions)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if options == nil || options.ItemID <= 0 || options.ParentID <= 0 {
		return nil, status.Error(codes.InvalidArgument, invalidHierarchyIDs)
	}

	fields := itemmapper.ParentFieldsFromProto(in.GetFields())

	row, err := s.repository.ItemParent(ctx, &query.ItemParentListOptions{
		ItemID:   options.ItemID,
		ParentID: options.ParentID,
	}, fields)
	if errors.Is(err, items.ErrItemNotFound) {
		return nil, status.Error(codes.NotFound, grpcerrors.NotFoundMessage)
	}

	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	res, err := s.itemParentExtractor.ExtractRow(
		ctx,
		row,
		in.GetFields(),
		in.GetLanguage(),
		userCtx,
	)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return res, nil
}

func (s *Server) GetItemParents(
	ctx context.Context, in *pb.ItemParentsRequest,
) (*pb.ItemParents, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	isModer := util.Contains(userCtx.Roles, users.RoleModer)

	if !isModer && (requestsModeratorOnlyFields(itemmapper.FieldsFromProto(in.GetFields().GetItem())) ||
		requestsModeratorOnlyFields(itemmapper.FieldsFromProto(in.GetFields().GetParent()))) {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	inOptions := in.GetOptions()

	if inOptions.GetItemId() == 0 && inOptions.GetParentId() == 0 && !isModer {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	options, err := querymapper.ItemParentListOptionsFromProto(inOptions)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if options == nil {
		options = &query.ItemParentListOptions{}
	}

	options.Language = in.GetLanguage()
	options.Limit = in.GetLimit()
	options.Page = in.GetPage()

	order := items.ItemParentOrderByNone

	switch in.GetOrder() {
	case pb.ItemParentsRequest_NONE:
	case pb.ItemParentsRequest_CATEGORIES_FIRST:
		order = items.ItemParentOrderByCategoriesFirst
	case pb.ItemParentsRequest_AUTO:
		order = items.ItemParentOrderByAuto
	case pb.ItemParentsRequest_NAME:
		order = items.ItemParentOrderByName
	}

	fields := itemmapper.ParentFieldsFromProto(in.GetFields())

	rows, pages, err := s.repository.ItemParents(ctx, options, fields, order)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	res, err := s.itemParentExtractor.ExtractRows(
		ctx,
		rows,
		in.GetFields(),
		in.GetLanguage(),
		userCtx,
	)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	var paginator *pb.Pages
	if pages != nil {
		paginator = &pb.Pages{
			PageCount:      pages.PageCount,
			Current:        pages.Current,
			TotalItemCount: pages.TotalItemCount,
		}
	}

	return &pb.ItemParents{
		Items:     res,
		Paginator: paginator,
	}, nil
}

func (s *Server) GetItemOfDay(ctx context.Context, in *pb.ItemOfDayRequest) (*pb.ItemOfDay, error) {
	result, err := s.itemOfDayCached.GetItemOfDay(ctx, in.GetLanguage())

	return result, errutil.Wrap(err, "items.GetItemOfDay")
}

func (s *Server) GetTopSpecsContributions(
	ctx context.Context, in *pb.TopSpecsContributionsRequest,
) (*pb.TopSpecsContributions, error) {
	_, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	lang := items.NormalizeCacheLanguage(in.GetLanguage())

	cacheKey := "API_INDEX_SPEC_CARS_9_" + lang
	success := false

	var res pb.TopSpecsContributions

	cacheItem, err := s.redis.Get(ctx, cacheKey).Bytes()
	if err != nil && !errors.Is(err, redis.Nil) {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if err == nil {
		err = proto.Unmarshal(cacheItem, &res)
		if err != nil {
			return nil, status.Error(codes.Internal, err.Error())
		}

		success = true
	}

	if !success {
		// The homepage block is shared across users. Even a moderator must populate it anonymously.
		anonymous := authn.User{}
		ctx = authn.WithUser(ctx, anonymous)

		fields := pb.ItemFields{
			NameHtml:    true,
			NameDefault: true,
			Description: true,
			HasText:     true,
			Design:      true,
			EngineVehicles: &pb.ItemsRequest{
				Fields: &pb.ItemFields{NameHtml: true, Route: true},
			},
			SpecsRoute: true,
			Route:      true,
			Categories: &pb.ItemsRequest{
				Fields: &pb.ItemFields{NameHtml: true},
			},
			Twins: &pb.ItemsRequest{},
			PreviewPictures: &pb.PreviewPicturesRequest{
				Pictures: &pb.PicturesRequest{
					Fields: &pb.PictureFields{ThumbMedium: true, NameText: true},
				},
				PerspectivePageId: 1,
			},
			ChildsCount:           true,
			AcceptedPicturesCount: true,
			SpecsContributors:     true,
		}

		cars, _, err := s.repository.List(ctx, &query.ItemListOptions{
			Language: lang,
			Limit:    topSpecsContributorsLimit,
			AttrsUserValues: &query.AttrsUserValueListOptions{
				UpdatedInDays: topSpecsContributorsInDays,
			},
			AttrsUserValuesCountGte: topSpecsContributorsValuesCountThreshold,
		}, itemmapper.FieldsFromProto(&fields), items.OrderByAttrsUserValuesUpdateDate, false)
		if err != nil {
			return nil, status.Error(codes.Internal, err.Error())
		}

		extracted, err := s.extractor.ExtractRows(ctx, cars, &fields, lang, anonymous)
		if err != nil {
			return nil, status.Error(codes.Internal, err.Error())
		}

		res = pb.TopSpecsContributions{
			Items: extracted,
		}

		cacheBytes, err := proto.Marshal(&res)
		if err != nil {
			return nil, status.Error(codes.Internal, err.Error())
		}

		err = s.redis.Set(ctx, cacheKey, cacheBytes, topSpecsContributorsCacheDuration).Err()
		if err != nil {
			return nil, status.Error(codes.Internal, err.Error())
		}
	}

	return &res, nil
}

func categoryPath(category, value string) ([]string, error) {
	if strings.TrimSpace(category) == "" {
		return nil, status.Error(codes.InvalidArgument, "missing category")
	}

	var path []string
	if value != "" {
		path = strings.Split(value, "/")
		for _, node := range path {
			if strings.TrimSpace(node) == "" {
				return nil, status.Error(codes.InvalidArgument, "empty path segment")
			}
		}
	}

	return path, nil
}

func (s *Server) GetPath(ctx context.Context, in *pb.PathRequest) (*pb.PathResponse, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	lang := in.GetLanguage()

	path, err := categoryPath(in.GetCatname(), in.GetPath())
	if err != nil {
		return nil, err
	}

	// Only the last breadcrumb is rendered with its description (the category page prints it under
	// the heading), and whether that is the category itself or the deepest path node depends on
	// the request - hence two field sets, picked per query below.
	//
	// It has to be decided here, at the repository, and not at the extractor: the description is a
	// column the repository selects (a reference into text storage), and the extractor copies
	// row.Description through unconditionally without ever consulting its own Description flag.
	// Setting that flag on the extractor - which is what this code used to do - therefore fetched
	// nothing, and the description arrived empty on every category page.
	fields := &pb.ItemFields{NameHtml: true, NameText: true, NameOnly: true}
	fieldsWithDescription := &pb.ItemFields{Description: true, NameHtml: true, NameText: true, NameOnly: true}

	convertedFields := itemmapper.FieldsFromProto(fields)
	convertedFieldsWithDescription := itemmapper.FieldsFromProto(fieldsWithDescription)

	currentCategoryFields := convertedFields
	if len(path) == 0 {
		currentCategoryFields = convertedFieldsWithDescription
	}

	currentCategory, err := s.repository.Item(ctx, &query.ItemListOptions{
		Language: lang,
		TypeID:   []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDCategory},
		Catname:  in.GetCatname(),
	}, currentCategoryFields)
	if err != nil {
		if errors.Is(err, items.ErrItemNotFound) {
			return nil, status.Error(codes.NotFound, "category not found")
		}

		return nil, status.Error(codes.Internal, err.Error())
	}

	type breadcrumb struct {
		Catname string
		Item    *items.Item
	}

	breadcrumbs := []breadcrumb{
		{
			Catname: "",
			Item:    currentCategory,
		},
	}

	parentCategory := currentCategory

	for {
		parentCategory, err = s.repository.Item(ctx, &query.ItemListOptions{
			Language: lang,
			TypeID:   []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDCategory},
			ItemParentChild: &query.ItemParentListOptions{
				ItemID: parentCategory.ID,
			},
		}, convertedFields)
		if err != nil {
			if errors.Is(err, items.ErrItemNotFound) {
				break
			}

			return nil, status.Error(codes.Internal, err.Error())
		}

		breadcrumbs = append([]breadcrumb{{
			Catname: "",
			Item:    parentCategory,
		}}, breadcrumbs...)
	}

	currentCar := currentCategory

	for idx, pathNode := range path {
		nodeFields := convertedFields
		if idx == len(path)-1 {
			nodeFields = convertedFieldsWithDescription
		}

		currentCar, err = s.repository.Item(ctx, &query.ItemListOptions{
			Language: lang,
			ItemParentParent: &query.ItemParentListOptions{
				ParentID: currentCar.ID,
				Catname:  pathNode,
			},
		}, nodeFields)
		if err != nil {
			if errors.Is(err, items.ErrItemNotFound) {
				return nil, status.Error(codes.NotFound, "path node not found")
			}

			return nil, status.Error(codes.Internal, err.Error())
		}

		breadcrumbs = append(breadcrumbs, breadcrumb{
			Catname: pathNode,
			Item:    currentCar,
		})
	}

	// The whole path through the extractor in one call, rather than a crumb at a time. Extract is
	// a single-row wrapper around ExtractRows (see item-extractor.go), whose preloads are batched
	// per call - so extracting in a loop ran every one of those preloads once per breadcrumb, N
	// times the queries for the same answer, on a path several levels deep.
	rows := make([]*items.Item, 0, len(breadcrumbs))
	for _, crumb := range breadcrumbs {
		rows = append(rows, crumb.Item)
	}

	// One field set for every crumb: which of them carries a description was settled when the rows
	// were fetched, and the extractor passes through whatever the row holds.
	extracted, err := s.extractor.ExtractRows(ctx, rows, fieldsWithDescription, lang, userCtx)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	res := make([]*pb.PathItem, 0, len(breadcrumbs))

	var parentID int64

	for idx, crumb := range breadcrumbs {
		res = append(res, &pb.PathItem{
			Catname:  crumb.Catname,
			ParentId: parentID,
			Item:     extracted[idx],
		})
		parentID = crumb.Item.ID
	}

	return &pb.PathResponse{
		Path: res,
	}, nil
}

func (s *Server) GetAlpha(ctx context.Context, _ *emptypb.Empty) (*pb.AlphaResponse, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	isModer := util.Contains(userCtx.Roles, users.RoleModer)
	if !isModer {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	chars, err := s.repository.FirstCharacters(ctx)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return categorizeFirstChars(chars), nil
}

var (
	firstCharsNumbersRegexp  = regexp.MustCompile(`^[~>/§("0-9-]$`)
	firstCharsLatinRegexp    = regexp.MustCompile(`^[A-Za-z]$`)
	firstCharsCyrillicRegexp = regexp.MustCompile(`^\p{Cyrillic}$`)
	firstCharsHanRegexp      = regexp.MustCompile(`^\p{Han}$`)
)

// categorizeFirstChars buckets a set of first characters into the same
// numbers/latin/cyrillic/han/other groups used by the alphabetical filter UI.
func categorizeFirstChars(chars []string) *pb.AlphaResponse {
	res := pb.AlphaResponse{
		Numbers:  make([]string, 0),
		Latin:    make([]string, 0),
		Cyrillic: make([]string, 0),
		Han:      make([]string, 0),
		Other:    make([]string, 0),
	}

	for _, char := range chars {
		switch {
		case firstCharsHanRegexp.MatchString(char):
			res.Han = append(res.Han, char)
		case firstCharsCyrillicRegexp.MatchString(char):
			res.Cyrillic = append(res.Cyrillic, char)
		case firstCharsNumbersRegexp.MatchString(char):
			res.Numbers = append(res.Numbers, char)
		case firstCharsLatinRegexp.MatchString(char):
			res.Latin = append(res.Latin, char)
		default:
			res.Other = append(res.Other, char)
		}
	}

	return &res
}

func (s *Server) CreateItem(ctx context.Context, in *pb.Item) (*pb.ItemID, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if !util.Contains(userCtx.Roles, users.RoleCarsModer) {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	in.Id = 0

	InvalidParams, err := validateItem(ctx, in, s.repository, nil, userCtx.Roles)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if len(InvalidParams) > 0 {
		return nil, grpcerrors.FieldViolations(InvalidParams)
	}

	itemTypeID := in.GetItemTypeId()

	filter := validation.StringSanitizeFilename{}

	set := schema.ItemRow{
		ItemTypeID:       itemmapper.TypeFromProto(itemTypeID),
		IsConcept:        in.GetIsConcept(),
		IsConceptInherit: in.GetIsConceptInherit(),
		SpecInherit:      in.GetSpecInherit(),
		SpecID: sql.NullInt32{
			Valid: in.GetSpecId() > 0,
			Int32: in.GetSpecId(),
		},
		CreatedAt: sql.NullTime{Valid: true, Time: time.Now()},
		FullName: sql.NullString{
			Valid:  in.GetFullName() != "",
			String: in.GetFullName(),
		},
		Body: in.GetBody(),
		BeginYear: sql.NullInt32{
			Valid: in.GetBeginYear() > 0,
			Int32: in.GetBeginYear(),
		},
		BeginMonth: sql.NullInt16{
			Valid: in.GetBeginMonth() > 0,
			Int16: int16(in.GetBeginMonth()), //nolint:gosec // Month numbers fit in int16.
		},
		EndYear: sql.NullInt32{
			Valid: in.GetEndYear() > 0,
			Int32: in.GetEndYear(),
		},
		EndMonth: sql.NullInt16{
			Valid: in.GetEndMonth() > 0,
			Int16: int16(in.GetEndMonth()), //nolint:gosec // Month numbers fit in int16.
		},
		Today: sql.NullBool{
			Valid: in.GetToday() != nil,
			Bool:  in.GetToday().GetValue(),
		},
		BeginModelYear: sql.NullInt32{
			Valid: in.GetBeginModelYear() > 0,
			Int32: in.GetBeginModelYear(),
		},
		EndModelYear: sql.NullInt32{
			Valid: in.GetEndModelYear() > 0,
			Int32: in.GetEndModelYear(),
		},
		BeginModelYearFraction: sql.NullString{
			Valid:  in.GetBeginModelYearFraction() != "",
			String: in.GetBeginModelYearFraction(),
		},
		EndModelYearFraction: sql.NullString{
			Valid:  in.GetEndModelYearFraction() != "",
			String: in.GetEndModelYearFraction(),
		},
		ProducedExactly: in.GetProducedExactly(),
		Produced: sql.NullInt32{
			Valid: in.GetProduced() != nil,
			Int32: in.GetProduced().GetValue(),
		},
		Catname: sql.NullString{
			Valid:  in.GetCatname() != "",
			String: filter.FilterString(in.GetCatname()),
		},
		IsGroup:       in.GetIsGroup(),
		EngineInherit: in.GetEngineInherit(),
		EngineItemID: sql.NullInt64{
			Valid: in.GetEngineItemId() > 0,
			Int64: in.GetEngineItemId(),
		},
	}

	var created int64

	err = s.writeItem(ctx, 0, func(write *itemWrite) error {
		userID := userCtx.UserID

		itemID, err := write.edit.CreateItem(ctx, set, in.GetName(), userID)
		if err != nil {
			return status.Error(codes.Internal, err.Error())
		}

		if location := in.GetLocation(); location != nil {
			point, err := geom.NewPoint(geom.XY).SetCoords(geom.Coord{location.GetLongitude(), location.GetLatitude()})
			if err != nil {
				return status.Error(codes.InvalidArgument, err.Error())
			}

			point.SetSRID(schema.SRID)

			err = write.edit.SetItemLocation(ctx, itemID, point)
			if err != nil {
				return status.Error(codes.Internal, err.Error())
			}
		}

		item, err := write.edit.Item(
			ctx,
			&query.ItemListOptions{ItemID: itemID},
			&items.ItemFields{NameText: true},
		)
		if err != nil {
			return status.Error(codes.Internal, err.Error())
		}

		itemNameText, err := s.formatItemNameText(item, audit.DefaultLanguage)
		if err != nil {
			return status.Error(codes.Internal, err.Error())
		}

		err = write.edit.Record(ctx, audit.Event{
			UserID:  userID,
			Message: "Создан новый автомобиль " + html.EscapeString(itemNameText),
			Items:   []int64{itemID},
		})
		if err != nil {
			return status.Error(codes.Internal, err.Error())
		}

		if set.ItemTypeID == schema.ItemTableItemTypeIDPerson {
			if err = write.edit.Compliance.RecordNameHitIfMatched(ctx, in.GetName()); err != nil {
				return status.Error(codes.Internal, err.Error())
			}
		}

		created = itemID

		return nil
	})
	if err != nil {
		return nil, err
	}

	return &pb.ItemID{Id: created}, nil
}

const (
	suppressAuthorReferenceMaxLength = 255
	suppressAuthorNoteMaxLength      = 4000
)

// SuppressAuthor is the one-click GDPR erasure/objection action on a person item's moderator
// card: unlink it from every picture it is credited AUTHOR of, drop any pending EXIF author
// suggestions for it, and add it to the suppression list so the name is not silently reintroduced
// (see compliance.Repository and warnIfGdprObjection). RoleModer, same as the rest of this
// tooling: moderators are the ones who run into a suppressed name day to day.
func (s *Server) SuppressAuthor(
	ctx context.Context, in *pb.SuppressAuthorRequest,
) (*pb.SuppressAuthorResponse, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if !util.Contains(userCtx.Roles, users.RoleModer) {
		return nil, status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	if in.GetItemId() == 0 {
		return nil, status.Error(codes.InvalidArgument, "invalid item_id")
	}

	reference, note, violations, err := validateSuppressionDetails(in)
	if err != nil {
		return nil, err
	}

	if len(violations) > 0 {
		return nil, grpcerrors.FieldViolations(violations)
	}

	result, err := s.picturesRepository.SuppressAuthor(ctx, in.GetItemId(), compliance.CreateOptions{
		Reference:    reference,
		ContactEmail: in.GetContactEmail(),
		Note:         note,
		SourceText:   in.GetSourceText(),
		AuthorUserID: userCtx.UserID,
	})
	if errors.Is(err, pictures.ErrInvalidAuthor) {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	if errors.Is(err, items.ErrItemNotFound) {
		return nil, status.Error(codes.NotFound, grpcerrors.NotFoundMessage)
	}

	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	const cacheTimeout = 30 * time.Second

	followup, cancel := context.WithTimeout(context.WithoutCancel(ctx), cacheTimeout)
	defer cancel()

	s.inboxBrandsCached.Invalidate(followup)

	if err := s.itemOfDayCached.FlushItemOfDayCache(followup, in.GetItemId()); err != nil {
		logging.Warnf("flush suppressed author %d: %s", in.GetItemId(), err)
	}

	return &pb.SuppressAuthorResponse{UnlinkedPicturesCount: result.Count, GdprObjectionId: result.ID}, nil
}

func validateSuppressionDetails(
	in *pb.SuppressAuthorRequest,
) (string, string, []*errdetails.BadRequest_FieldViolation, error) {
	referenceFilter := validation.InputFilter{
		Filters: []validation.FilterInterface{&validation.StringTrimFilter{}},
		Validators: []validation.ValidatorInterface{
			&validation.NotEmpty{},
			&validation.StringLength{Min: 0, Max: suppressAuthorReferenceMaxLength},
		},
	}

	reference, problems, err := referenceFilter.IsValidString(in.GetReference())
	if err != nil {
		return "", "", nil, status.Errorf(codes.Internal, "%v", err)
	}

	fv := make([]*errdetails.BadRequest_FieldViolation, 0)
	for _, p := range problems {
		fv = append(fv, &errdetails.BadRequest_FieldViolation{Field: "reference", Description: p})
	}

	noteFilter := validation.InputFilter{
		Filters: []validation.FilterInterface{&validation.StringTrimFilter{}},
		Validators: []validation.ValidatorInterface{
			&validation.StringLength{Min: 0, Max: suppressAuthorNoteMaxLength},
		},
	}

	note, problems, err := noteFilter.IsValidString(in.GetNote())
	if err != nil {
		return "", "", nil, status.Errorf(codes.Internal, "%v", err)
	}

	for _, p := range problems {
		fv = append(fv, &errdetails.BadRequest_FieldViolation{Field: "note", Description: p})
	}

	return reference, note, fv, nil
}

func (s *Server) UpdateItem(
	ctx context.Context, in *pb.UpdateItemRequest,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if !util.Contains(userCtx.Roles, users.RoleCarsModer) {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	if in.GetItem().GetId() == 0 {
		return nil, status.Error(codes.InvalidArgument, "id is zero")
	}

	err = s.writeItem(ctx, in.GetItem().GetId(), func(write *itemWrite) error {
		return s.updateMetadata(ctx, write, in, userCtx.UserID, userCtx.Roles)
	})
	if err != nil {
		return nil, err
	}

	return &emptypb.Empty{}, nil
}

func setItemAttributes(values *pb.Item, mask *fieldmaskpb.FieldMask, set *schema.ItemRow) bool {
	notifyMeta := false
	if util.Contains(mask.GetPaths(), isConceptField) {
		notifyMeta = true
		set.IsConcept = values.GetIsConcept()
	}

	if util.Contains(mask.GetPaths(), isConceptInheritField) {
		notifyMeta = true
		set.IsConceptInherit = values.GetIsConceptInherit()
	}

	if util.Contains(mask.GetPaths(), "catname") {
		notifyMeta = true
		set.Catname = sql.NullString{
			String: values.GetCatname(),
			Valid:  len(values.GetCatname()) > 0,
		}
	}

	if util.Contains(mask.GetPaths(), producedField) {
		notifyMeta = true
		set.Produced = sql.NullInt32{
			Int32: values.GetProduced().GetValue(),
			Valid: values.GetProduced() != nil,
		}
	}

	if util.Contains(mask.GetPaths(), producedExactlyField) {
		notifyMeta = true
		set.ProducedExactly = values.GetProducedExactly()
	}

	if util.Contains(mask.GetPaths(), "is_group") {
		notifyMeta = true
		set.IsGroup = values.GetIsGroup()
	}

	if util.Contains(mask.GetPaths(), "spec_inherit") {
		notifyMeta = true
		set.SpecInherit = values.GetSpecInherit()
	}

	if util.Contains(mask.GetPaths(), specIDField) {
		notifyMeta = true
		set.SpecID = sql.NullInt32{
			Int32: values.GetSpecId(),
			Valid: values.GetSpecId() > 0,
		}
	}

	if util.Contains(mask.GetPaths(), "engine_inherit") {
		notifyMeta = true
		set.EngineInherit = values.GetEngineInherit()
	}

	if util.Contains(mask.GetPaths(), "engine_item_id") {
		notifyMeta = true
		set.EngineItemID = sql.NullInt64{
			Int64: values.GetEngineItemId(),
			Valid: values.GetEngineItemId() > 0,
		}
	}

	return notifyMeta
}

func setItemDates(values *pb.Item, mask *fieldmaskpb.FieldMask, set *schema.ItemRow) bool {
	notifyMeta := false
	if util.Contains(mask.GetPaths(), beginYearField) {
		notifyMeta = true
		set.BeginYear = sql.NullInt32{
			Int32: values.GetBeginYear(),
			Valid: values.GetBeginYear() > 0,
		}
	}

	if util.Contains(mask.GetPaths(), beginMonthField) {
		notifyMeta = true
		set.BeginMonth = sql.NullInt16{
			Int16: int16(values.GetBeginMonth()), //nolint:gosec // Month numbers fit in int16.
			Valid: values.GetBeginMonth() > 0,
		}
	}

	if util.Contains(mask.GetPaths(), endYearField) {
		notifyMeta = true
		endYear := values.GetEndYear()
		set.EndYear = sql.NullInt32{
			Int32: endYear,
			Valid: endYear > 0,
		}
	}

	if util.Contains(mask.GetPaths(), endMonthField) {
		notifyMeta = true
		set.EndMonth = sql.NullInt16{
			Int16: int16(values.GetEndMonth()), //nolint:gosec // Month numbers fit in int16.
			Valid: values.GetEndMonth() > 0,
		}
	}

	if util.Contains(mask.GetPaths(), "today") {
		notifyMeta = true

		set.Today = sql.NullBool{
			Bool:  values.GetToday().GetValue(),
			Valid: values.GetToday() != nil,
		}
	}

	if util.Contains(mask.GetPaths(), beginModelYearField) {
		notifyMeta = true
		set.BeginModelYear = sql.NullInt32{
			Int32: values.GetBeginModelYear(),
			Valid: values.GetBeginModelYear() > 0,
		}
	}

	if util.Contains(mask.GetPaths(), endModelYearField) {
		notifyMeta = true
		set.EndModelYear = sql.NullInt32{
			Int32: values.GetEndModelYear(),
			Valid: values.GetEndModelYear() > 0,
		}
	}

	if util.Contains(mask.GetPaths(), beginModelYearFractionField) {
		notifyMeta = true
		set.BeginModelYearFraction = sql.NullString{
			String: values.GetBeginModelYearFraction(),
			Valid:  len(values.GetBeginModelYearFraction()) > 0,
		}
	}

	if util.Contains(mask.GetPaths(), endModelYearFractionField) {
		notifyMeta = true
		set.EndModelYearFraction = sql.NullString{
			String: values.GetEndModelYearFraction(),
			Valid:  len(values.GetEndModelYearFraction()) > 0,
		}
	}

	return notifyMeta
}

func (s *Server) GetTree(ctx context.Context, in *pb.GetTreeRequest) (*pb.TreeItem, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if !util.Contains(userCtx.Roles, users.RoleModer) {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	if in.GetId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, invalidItemID)
	}

	item, err := s.repository.Item(ctx, &query.ItemListOptions{ItemID: in.GetId()}, nil)
	if err != nil {
		if errors.Is(err, items.ErrItemNotFound) {
			return nil, status.Error(codes.NotFound, err.Error())
		}

		return nil, status.Error(codes.Internal, err.Error())
	}

	res, err := s.carTreeWalk(ctx, item, in.GetLanguage())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return res, nil
}

func (s *Server) GetVehicleTypes(
	ctx context.Context,
	_ *emptypb.Empty,
) (*pb.VehicleTypeItems, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if !util.Contains(userCtx.Roles, users.RoleModer) {
		return nil, status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	rows, err := s.catalogue.VehicleTypesTree(ctx, 0)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &pb.VehicleTypeItems{
		Items: rows,
	}, nil
}

func (s *Server) GetBrandVehicleTypes(
	ctx context.Context,
	in *pb.GetBrandVehicleTypesRequest,
) (*pb.BrandVehicleTypeItems, error) {
	if in.GetBrandId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, invalidItemID)
	}

	rows, err := s.catalogue.BrandVehicleTypes(ctx, in.GetBrandId())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &pb.BrandVehicleTypeItems{
		Items: rows,
	}, nil
}

func (s *Server) GetSpecs(ctx context.Context, _ *emptypb.Empty) (*pb.SpecsItems, error) {
	rows, err := s.catalogue.Specs(ctx, 0)
	if err != nil {
		return nil, fmt.Errorf("items.GetSpecs: Specs: %w", err)
	}

	return &pb.SpecsItems{
		Items: rows,
	}, nil
}

func (s *Server) GetBrandIcons(context.Context, *emptypb.Empty) (*pb.BrandIcons, error) {
	if len(s.fileStorageConfig.S3.Endpoint) == 0 {
		return nil, errNoEndpointProvided
	}

	parsedURL, err := url.Parse(s.fileStorageConfig.S3.Endpoint)
	if err != nil {
		return nil, fmt.Errorf("items.GetBrandIcons: Parse: %w", err)
	}

	parsedURL.Path = "/" + url.PathEscape(
		s.fileStorageConfig.Bucket,
	) + "/" + brandssprite.ImageFilename
	imageURL := parsedURL.String()

	parsedURL.Path = "/" + url.PathEscape(
		s.fileStorageConfig.Bucket,
	) + "/" + brandssprite.CSSFilename
	cssURL := parsedURL.String()

	return &pb.BrandIcons{
		Image: imageURL,
		Css:   cssURL,
	}, nil
}

func (s *Server) formatterOptions(row *items.Item) items.ItemNameFormatterOptions {
	return items.ItemNameFormatterOptions{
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
}

func (s *Server) formatItemNameText(row *items.Item, lang string) (string, error) {
	if row == nil {
		return "", nil
	}

	nameFormatter := items.NewItemNameFormatter(s.i18n)

	result, err := nameFormatter.FormatText(s.formatterOptions(row), lang)

	return result, errutil.Wrap(err, "items.formatItemNameText: FormatText")
}

func (s *Server) formatItemNameHTML(row *items.Item, lang string) (string, error) {
	if row == nil {
		return "", nil
	}

	nameFormatter := items.NewItemNameFormatter(s.i18n)

	result, err := nameFormatter.FormatHTML(s.formatterOptions(row), lang)

	return result, errutil.Wrap(err, "items.formatItemNameHTML: FormatHTML")
}

func (s *Server) notifyItemParentSubscribers(
	ctx context.Context, item, parent *items.Item, userID int64, messageID string,
) error {
	falseRef := false

	subscribers, _, err := s.usersRepository.Users(ctx, &query.UserListOptions{
		Deleted: &falseRef,
		ItemSubscribe: &query.UserItemSubscribeListOptions{
			ItemIDs: []int64{item.ID, parent.ID},
		},
		ExcludeIDs: []int64{userID},
	}, users.UserFields{}, users.OrderByNone)
	if err != nil {
		return fmt.Errorf("items.notifyItemParentSubscribers: Users: %w", err)
	}

	author, err := s.usersRepository.User(
		ctx,
		&query.UserListOptions{ID: userID},
		users.UserFields{},
		users.OrderByNone,
	)
	if err != nil {
		return fmt.Errorf("items.notifyItemParentSubscribers: User: %w", err)
	}

	for _, subscriber := range subscribers {
		uri, err := s.hostManager.URIByLanguage(subscriber.Language)
		if err != nil {
			return fmt.Errorf("items.notifyItemParentSubscribers: URIByLanguage: %w", err)
		}

		itemNameText, err := s.formatItemNameText(item, subscriber.Language)
		if err != nil {
			return err
		}

		parentNameText, err := s.formatItemNameText(parent, subscriber.Language)
		if err != nil {
			return err
		}

		err = s.messagingRepository.CreateMessageFromTemplate(
			ctx,
			0,
			subscriber.ID,
			messageID,
			map[string]any{
				messageUserURL:       frontend.UserURL(uri, author.ID, author.Identity),
				messageItemName:      itemNameText,
				messageItemModerURL:  frontend.ItemModerURL(uri, item.ID),
				"ParentItemName":     parentNameText,
				"ParentItemModerURL": frontend.ItemModerURL(uri, parent.ID),
			},
			subscriber.Language,
		)
		if err != nil {
			return fmt.Errorf("items.notifyItemParentSubscribers: CreateMessageFromTemplate: %w", err)
		}
	}

	return nil
}

func (s *Server) notifyItemSubscribers(
	ctx context.Context, itemIDs []int64, excludeUserID int64, messageID string,
	templateData func(*url.URL, string) (map[string]any, error),
) error {
	falseRef := false

	subscribers, _, err := s.usersRepository.Users(ctx, &query.UserListOptions{
		Deleted: &falseRef,
		ItemSubscribe: &query.UserItemSubscribeListOptions{
			ItemIDs: itemIDs,
		},
		ExcludeIDs: []int64{excludeUserID},
	}, users.UserFields{}, users.OrderByNone)
	if err != nil {
		return fmt.Errorf("items.notifyItemSubscribers: Users: %w", err)
	}

	for _, subscriber := range subscribers {
		uri, err := s.hostManager.URIByLanguage(subscriber.Language)
		if err != nil {
			return fmt.Errorf("items.notifyItemSubscribers: URIByLanguage: %w", err)
		}

		data, err := templateData(uri, subscriber.Language)
		if err != nil {
			return err
		}

		err = s.messagingRepository.CreateMessageFromTemplate(
			ctx,
			0,
			subscriber.ID,
			messageID,
			data,
			subscriber.Language,
		)
		if err != nil {
			return fmt.Errorf("items.notifyItemSubscribers: CreateMessageFromTemplate: %w", err)
		}
	}

	return nil
}

func (s *Server) brandSections(
	ctx context.Context, lang string, brandID int64, brandCatname string,
) ([]*pb.BrandSection, error) {
	sections, lookups := s.prepareCarSections(lang, brandID, brandCatname)
	for index, lookup := range lookups {
		lookups[index] = func(ctx context.Context) error {
			if err := lookup(ctx); err != nil {
				return fmt.Errorf("carSections(): %w", err)
			}

			return nil
		}
	}

	other, otherLookups := s.prepareOtherGroupLookups(brandID)
	for _, lookup := range otherLookups {
		lookups = append(lookups, func(ctx context.Context) error {
			if err := lookup(ctx); err != nil {
				return fmt.Errorf("otherGroups(): %w", err)
			}

			return nil
		})
	}

	if err := extraction.Run(ctx, lookups); err != nil {
		return nil, fmt.Errorf("items.brandSections: %w", err)
	}

	otherGroups, err := s.formatOtherGroups(other, brandCatname, lang)
	if err != nil {
		return nil, fmt.Errorf("otherGroups(): %w", err)
	}

	return append(
		sections,
		&pb.BrandSection{
			Name:       "Other",
			RouterLink: nil,
			Groups:     otherGroups,
		},
	), nil
}

type brandOtherGroups struct {
	hasConcepts bool
	counts      pictures.BrandPictureCounts
}

func (s *Server) prepareOtherGroupLookups(brandID int64) (*brandOtherGroups, []func(context.Context) error) {
	data := &brandOtherGroups{}
	lookups := []func(context.Context) error{
		func(ctx context.Context) error {
			var err error

			data.hasConcepts, err = s.repository.Exists(ctx, query.ItemListOptions{
				ItemParentCacheAncestor: &query.ItemParentCacheListOptions{ParentID: brandID},
				IsConcept:               true,
				IsNotConceptInherited:   true,
			})

			return errutil.Wrap(err, "items.prepareOtherGroupLookups: Exists")
		},
		func(ctx context.Context) error {
			var err error

			data.counts, err = s.picturesRepository.BrandCounts(ctx, brandID)

			return errutil.Wrap(err, "items.prepareOtherGroupLookups: BrandCounts")
		},
	}

	return data, lookups
}

func (s *Server) otherGroups(
	ctx context.Context, brandID int64, brandCatname, lang string,
) ([]*pb.BrandSection, error) {
	data, lookups := s.prepareOtherGroupLookups(brandID)
	if err := extraction.Run(ctx, lookups); err != nil {
		return nil, fmt.Errorf("items.otherGroups: %w", err)
	}

	return s.formatOtherGroups(data, brandCatname, lang)
}

func (s *Server) formatOtherGroups(
	data *brandOtherGroups, brandCatname, lang string,
) ([]*pb.BrandSection, error) {
	var groups []*pb.BrandSection

	localizer := s.i18n.Localizer(lang)

	if data.hasConcepts {
		translated, err := localizer.Localize(&i18n.LocalizeConfig{
			DefaultMessage: &i18n.Message{
				ID: "concepts and prototypes",
			},
		})
		if err != nil {
			return nil, fmt.Errorf("items.formatOtherGroups: localize message: %w", err)
		}

		groups = append(groups, &pb.BrandSection{
			RouterLink: frontend.BrandConceptsRoute(brandCatname),
			Name:       translated,
		})
	}

	groupTypes := []struct {
		Count   int
		Catname string
		Name    string
	}{
		{Count: data.counts.Logotypes, Catname: frontend.BrandLogotypes, Name: "logotypes"},
		{Count: data.counts.Mixed, Catname: frontend.BrandMixed, Name: "mixed"},
		{Count: data.counts.Other, Catname: frontend.BrandOther, Name: "unsorted"},
	}

	for _, groupType := range groupTypes {
		picturesCount := groupType.Count

		if picturesCount > 0 {
			translated, err := localizer.Localize(&i18n.LocalizeConfig{
				DefaultMessage: &i18n.Message{
					ID: groupType.Name,
				},
			})
			if err != nil {
				return nil, fmt.Errorf("items.formatOtherGroups: localize message: %w", err)
			}

			count, err := util.Count32(int64(picturesCount))
			if err != nil {
				return nil, fmt.Errorf("items.formatOtherGroups: Count32: %w", err)
			}

			groups = append(groups, &pb.BrandSection{
				RouterLink: frontend.BrandGroupRoute(brandCatname, groupType.Catname),
				Name:       translated,
				Count:      count,
			})
		}
	}

	return groups, nil
}

func (s *Server) carSections(
	ctx context.Context, lang string, brandID int64, brandCatname string,
) ([]*pb.BrandSection, error) {
	sections, lookups := s.prepareCarSections(lang, brandID, brandCatname)
	if err := extraction.Run(ctx, lookups); err != nil {
		return nil, fmt.Errorf("items.carSections: %w", err)
	}

	return sections, nil
}

// Return leaf lookups so brandSections can share one limit across all sections,
// the concept check and picture counts, without creating nested parallel groups.
func (s *Server) prepareCarSections(
	lang string, brandID int64, brandCatname string,
) ([]*pb.BrandSection, []func(context.Context) error) {
	sectionsPresets := []SectionPreset{
		{
			ItemTypeID: []schema.ItemTableItemTypeID{
				schema.ItemTableItemTypeIDVehicle,
				schema.ItemTableItemTypeIDBrand,
			},
		},
		{
			Name:      "catalogue/section/moto",
			CarTypeID: items.VehicleTypeIDMoto,
			ItemTypeID: []schema.ItemTableItemTypeID{
				schema.ItemTableItemTypeIDVehicle,
				schema.ItemTableItemTypeIDBrand,
			},
		},
		{
			Name:      "catalogue/section/buses",
			CarTypeID: items.VehicleTypeIDBus,
			ItemTypeID: []schema.ItemTableItemTypeID{
				schema.ItemTableItemTypeIDVehicle,
				schema.ItemTableItemTypeIDBrand,
			},
		},
		{
			Name:      "catalogue/section/trucks",
			CarTypeID: items.VehicleTypeIDTruck,
			ItemTypeID: []schema.ItemTableItemTypeID{
				schema.ItemTableItemTypeIDVehicle,
				schema.ItemTableItemTypeIDBrand,
			},
		},
		{
			Name:      "catalogue/section/tractors",
			CarTypeID: items.VehicleTypeIDTractor,
			ItemTypeID: []schema.ItemTableItemTypeID{
				schema.ItemTableItemTypeIDVehicle,
				schema.ItemTableItemTypeIDBrand,
			},
		},
		{
			Name:       "catalogue/section/engines",
			ItemTypeID: []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDEngine},
			RouterLink: frontend.BrandEnginesRoute(brandCatname),
		},
	}

	sections := make([]*pb.BrandSection, len(sectionsPresets))
	lookups := make([]func(context.Context) error, 0, len(sectionsPresets))

	for index, preset := range sectionsPresets {
		sections[index] = &pb.BrandSection{Name: preset.Name, RouterLink: preset.RouterLink}

		lookups = append(lookups, func(ctx context.Context) error {
			sectionGroups, err := s.carSectionGroups(ctx, lang, brandID, brandCatname, preset)
			if err != nil {
				return fmt.Errorf("carSectionGroups(): %w", err)
			}

			sections[index].Groups = sectionGroups

			return nil
		})
	}

	return sections, lookups
}

func (s *Server) carSectionGroups(
	ctx context.Context,
	lang string,
	brandID int64,
	brandCatname string,
	section SectionPreset,
) ([]*pb.BrandSection, error) {
	childItems := &query.ItemListOptions{
		TypeID:                section.ItemTypeID,
		IsNotConcept:          true,
		VehicleTypeAncestorID: section.CarTypeID,
	}

	if section.CarTypeID == 0 {
		childItems.ExcludeVehicleTypeAncestorID = []int64{
			items.VehicleTypeIDMoto, items.VehicleTypeIDTractor, items.VehicleTypeIDTruck, items.VehicleTypeIDBus,
		}
	}

	rows, _, err := s.repository.ItemParents(ctx, &query.ItemParentListOptions{
		ParentID:   brandID,
		ChildItems: childItems,
		Language:   lang,
	}, items.ItemParentFields{Name: true}, items.ItemParentOrderByName)
	if err != nil {
		return nil, fmt.Errorf("ItemParents(): %w", err)
	}

	groups := make([]*pb.BrandSection, 0, len(rows))

	for _, row := range rows {
		groups = append(groups, &pb.BrandSection{
			RouterLink: frontend.BrandItemRoute(brandCatname, row.Catname),
			Name:       row.Name,
		})
	}

	return groups, nil
}

func (s *Server) translateBool(value bool, lang string) (string, error) {
	localizer := s.i18n.Localizer(lang)

	msg := "moder/vehicle/changes/boolean/false"
	if value {
		msg = "moder/vehicle/changes/boolean/true"
	}

	result, err := localizer.Localize(&i18n.LocalizeConfig{
		DefaultMessage: &i18n.Message{ID: msg},
	})

	return result, errutil.Wrap(err, "items.translateBool: localize message")
}

func (s *Server) translateNullBool(value sql.NullBool, lang string) (string, error) {
	if !value.Valid {
		return "", nil
	}

	return s.translateBool(value.Bool, lang)
}

func (s *Server) boolChange(
	oldValue, newValue bool,
	msg, lang string,
) (string, error) {
	if oldValue == newValue {
		return "", nil
	}

	from, err := s.translateBool(oldValue, lang)
	if err != nil {
		return "", err
	}

	to, err := s.translateBool(newValue, lang)
	if err != nil {
		return "", err
	}

	localizer := s.i18n.Localizer(lang)

	result, err := localizer.Localize(&i18n.LocalizeConfig{
		DefaultMessage: &i18n.Message{ID: msg},
		TemplateData: map[string]any{
			messageChangesFromField: from,
			messageChangesToField:   to,
		},
	})

	return result, errutil.Wrap(err, "items.boolChange: localize message")
}

func (s *Server) nullBoolChange(
	oldValue, newValue sql.NullBool,
	msg, lang string,
) (string, error) {
	if oldValue.Valid != newValue.Valid ||
		oldValue.Valid && newValue.Valid && (oldValue.Bool != newValue.Bool) {
		from, err := s.translateNullBool(oldValue, lang)
		if err != nil {
			return "", err
		}

		to, err := s.translateNullBool(newValue, lang)
		if err != nil {
			return "", err
		}

		localizer := s.i18n.Localizer(lang)

		result, err := localizer.Localize(&i18n.LocalizeConfig{
			DefaultMessage: &i18n.Message{ID: msg},
			TemplateData: map[string]any{
				messageChangesFromField: from,
				messageChangesToField:   to,
			},
		})

		return result, errutil.Wrap(err, "items.nullBoolChange: localize message")
	}

	return "", nil
}

func (s *Server) nullInt16Change(
	oldValue, newValue sql.NullInt16,
	msg, lang string,
) (string, error) {
	from := util.NullInt16ToScalar(oldValue)
	to := util.NullInt16ToScalar(newValue)

	if from == to {
		return "", nil
	}

	localizer := s.i18n.Localizer(lang)

	result, err := localizer.Localize(&i18n.LocalizeConfig{
		DefaultMessage: &i18n.Message{ID: msg},
		TemplateData: map[string]any{
			messageChangesFromField: from,
			messageChangesToField:   to,
		},
	})

	return result, errutil.Wrap(err, "items.nullInt16Change: localize message")
}

func (s *Server) nullInt32Change(
	oldValue, newValue sql.NullInt32,
	msg, lang string,
) (string, error) {
	from := util.NullInt32ToScalar(oldValue)
	to := util.NullInt32ToScalar(newValue)

	if from == to {
		return "", nil
	}

	localizer := s.i18n.Localizer(lang)

	result, err := localizer.Localize(&i18n.LocalizeConfig{
		DefaultMessage: &i18n.Message{ID: msg},
		TemplateData: map[string]any{
			messageChangesFromField: from,
			messageChangesToField:   to,
		},
	})

	return result, errutil.Wrap(err, "items.nullInt32Change: localize message")
}

func (s *Server) nullStringChange(
	oldValue, newValue sql.NullString,
	msg, lang string,
) (string, error) {
	from := util.NullStringToString(oldValue)
	to := util.NullStringToString(newValue)

	return s.stringChange(from, to, msg, lang)
}

func (s *Server) stringChange(
	oldValue, newValue, msg, lang string,
) (string, error) {
	if oldValue == newValue {
		return "", nil
	}

	localizer := s.i18n.Localizer(lang)

	result, err := localizer.Localize(&i18n.LocalizeConfig{
		DefaultMessage: &i18n.Message{ID: msg},
		TemplateData: map[string]any{
			messageChangesFromField: oldValue,
			messageChangesToField:   newValue,
		},
	})

	return result, errutil.Wrap(err, "items.stringChange: localize message")
}

func (s *Server) buildChangesMessage(
	ctx context.Context, oldData, newData schema.ItemRow, oldName, newName, lang string,
) ([]string, error) {
	changes := make([]string, 0)

	change, err := s.stringChange(
		oldName,
		newName,
		"moder/vehicle/changes/name-%s-%s",
		lang,
	)
	if err != nil {
		return nil, err
	}

	changes = appendChange(changes, change)

	change, err = s.nullStringChange(
		oldData.Catname,
		newData.Catname,
		"moder/vehicle/changes/catname-%s-%s",
		lang,
	)
	if err != nil {
		return nil, err
	}

	changes = appendChange(changes, change)

	change, err = s.stringChange(
		oldData.Body,
		newData.Body,
		"moder/vehicle/changes/body-%s-%s",
		lang,
	)
	if err != nil {
		return nil, err
	}

	changes = appendChange(changes, change)

	change, err = s.nullInt32Change(oldData.BeginYear, newData.BeginYear,
		"moder/vehicle/changes/from/year-%s-%s", lang)
	if err != nil {
		return nil, err
	}

	changes = appendChange(changes, change)

	change, err = s.nullInt16Change(oldData.BeginMonth, newData.BeginMonth,
		"moder/vehicle/changes/from/month-%s-%s", lang)
	if err != nil {
		return nil, err
	}

	changes = appendChange(changes, change)

	change, err = s.nullInt32Change(
		oldData.EndYear,
		newData.EndYear,
		"moder/vehicle/changes/to/year-%s-%s",
		lang,
	)
	if err != nil {
		return nil, err
	}

	changes = appendChange(changes, change)

	change, err = s.nullInt16Change(
		oldData.EndMonth,
		newData.EndMonth,
		"moder/vehicle/changes/to/month-%s-%s",
		lang,
	)
	if err != nil {
		return nil, err
	}

	changes = appendChange(changes, change)

	change, err = s.nullBoolChange(
		oldData.Today,
		newData.Today,
		"moder/vehicle/changes/to/today-%s-%s",
		lang,
	)
	if err != nil {
		return nil, err
	}

	changes = appendChange(changes, change)

	change, err = s.nullInt32Change(oldData.Produced, newData.Produced,
		"moder/vehicle/changes/produced/count-%s-%s", lang)
	if err != nil {
		return nil, err
	}

	changes = appendChange(changes, change)

	change, err = s.boolChange(oldData.ProducedExactly, newData.ProducedExactly,
		"moder/vehicle/changes/produced/exactly-%s-%s", lang)
	if err != nil {
		return nil, err
	}

	changes = appendChange(changes, change)

	change, err = s.boolChange(
		oldData.IsConcept,
		newData.IsConcept,
		"moder/vehicle/changes/is-concept-%s-%s",
		lang,
	)
	if err != nil {
		return nil, err
	}

	changes = appendChange(changes, change)

	change, err = s.boolChange(oldData.IsConceptInherit, newData.IsConceptInherit,
		"moder/vehicle/changes/is-concept-inherit-%s-%s", lang)
	if err != nil {
		return nil, err
	}

	changes = appendChange(changes, change)

	change, err = s.boolChange(oldData.IsGroup, newData.IsGroup,
		"moder/vehicle/changes/is-group-%s-%s", lang)
	if err != nil {
		return nil, err
	}

	changes = appendChange(changes, change)

	change, err = s.nullInt32Change(oldData.BeginModelYear, newData.BeginModelYear,
		"moder/vehicle/changes/model-years/from-%s-%s", lang)
	if err != nil {
		return nil, err
	}

	changes = appendChange(changes, change)

	change, err = s.nullInt32Change(oldData.EndModelYear, newData.EndModelYear,
		"moder/vehicle/changes/model-years/to-%s-%s", lang)
	if err != nil {
		return nil, err
	}

	changes = appendChange(changes, change)

	change, err = s.nullStringChange(oldData.BeginModelYearFraction, newData.BeginModelYearFraction,
		"moder/vehicle/changes/model-years-fraction/from-%s-%s", lang)
	if err != nil {
		return nil, err
	}

	changes = appendChange(changes, change)

	change, err = s.nullStringChange(oldData.EndModelYearFraction, newData.EndModelYearFraction,
		"moder/vehicle/changes/model-years-fraction/to-%s-%s", lang)
	if err != nil {
		return nil, err
	}

	changes = appendChange(changes, change)

	changes, err = s.appendSpecChange(ctx, changes, oldData, newData, lang)
	if err != nil {
		return nil, err
	}

	change, err = s.boolChange(
		oldData.SpecInherit,
		newData.SpecInherit,
		"moder/vehicle/changes/spec-inherit-%s-%s",
		lang,
	)
	if err != nil {
		return nil, err
	}

	changes = appendChange(changes, change)

	change, err = s.boolChange(oldData.EngineInherit, newData.EngineInherit,
		"moder/vehicle/changes/engine-inherit-%s-%s", lang)
	if err != nil {
		return nil, err
	}

	changes = appendChange(changes, change)

	changes, err = s.appendEngineChange(ctx, changes, oldData, newData, lang)
	if err != nil {
		return nil, err
	}

	// "vehicle_type_id": []string{"vehicle_type_id", "moder/vehicle/changes/car-type-%s-%s"},

	return changes, nil
}

func appendChange(changes []string, change string) []string {
	if change != "" {
		return append(changes, change)
	}

	return changes
}

func (s *Server) carTreeWalk(
	ctx context.Context, car *items.Item, lang string,
) (*pb.TreeItem, error) {
	root, err := s.carTreeNode(car, lang, schema.ItemParentTypeDefault)
	if err != nil {
		return nil, err
	}

	level := []*pb.TreeItem{root}
	for len(level) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("items.carTreeWalk: %w", err)
		}

		parentIDs := make(map[int64]struct{}, len(level))
		for _, node := range level {
			parentIDs[node.GetId()] = struct{}{}
		}

		relations, _, err := s.repository.ItemParents(ctx, &query.ItemParentListOptions{
			ParentIDs: slices.Collect(maps.Keys(parentIDs)),
		}, items.ItemParentFields{}, items.ItemParentOrderByAuto)
		if err != nil {
			return nil, fmt.Errorf("items.carTreeWalk: ItemParents: %w", err)
		}

		if len(relations) == 0 {
			break
		}

		children := make(map[int64][]*items.ItemParent)
		childIDs := make(map[int64]struct{})
		// Bucketing retains the automatic sibling order returned by ItemParents.
		for _, relation := range relations {
			children[relation.ParentID] = append(children[relation.ParentID], relation)
			childIDs[relation.ItemID] = struct{}{}
		}

		rows, _, err := s.repository.List(ctx, &query.ItemListOptions{
			ItemIDs: slices.Collect(maps.Keys(childIDs)),
		}, &items.ItemFields{NameHTML: true}, items.OrderByNone, false)
		if err != nil {
			return nil, fmt.Errorf("items.carTreeWalk: List: %w", err)
		}

		next, err := s.attachCarTreeChildren(rows, level, children, lang)
		if err != nil {
			return nil, err
		}

		level = next
	}

	return root, nil
}

func (s *Server) carTreeNode(
	car *items.Item, lang string, parentType schema.ItemParentType,
) (*pb.TreeItem, error) {
	nameHTML, err := s.formatItemNameHTML(car, lang)
	if err != nil {
		return nil, err
	}

	return &pb.TreeItem{
		Id: car.ID, NameHtml: nameHTML, Childs: []*pb.TreeItem{}, Type: itemmapper.ParentTypeToProto(parentType),
	}, nil
}

func (s *Server) itemChangeMessage(changes []string, item *items.Item) (string, error) {
	htmlChanges := make([]string, 0, len(changes))
	for _, line := range changes {
		htmlChanges = append(htmlChanges, html.EscapeString(line))
	}

	itemNameText, err := s.formatItemNameText(item, audit.DefaultLanguage)
	if err != nil {
		return "", err
	}

	message := "Редактирование мета-информации автомобиля " + itemNameText
	if len(htmlChanges) > 0 {
		message += "<p>" + strings.Join(htmlChanges, "<br />") + "</p>"
	}

	return message, nil
}

func (s *Server) appendEngineChange(
	ctx context.Context,
	changes []string,
	oldData, newData schema.ItemRow,
	lang string,
) ([]string, error) {
	if oldData.EngineItemID.Valid != newData.EngineItemID.Valid ||
		(oldData.EngineItemID.Valid &&
			newData.EngineItemID.Valid && oldData.EngineItemID.Int64 != newData.EngineItemID.Int64) {
		from := ""
		to := ""

		if oldData.EngineItemID.Valid && oldData.EngineItemID.Int64 > 0 {
			engine, err := s.repository.Item(ctx, &query.ItemListOptions{
				ItemID: oldData.EngineItemID.Int64,
			}, &items.ItemFields{NameOnly: true})
			if err != nil {
				return nil, fmt.Errorf("load previous engine: %w", err)
			}

			from = engine.NameOnly
		}

		if newData.EngineItemID.Valid && newData.EngineItemID.Int64 > 0 {
			engine, err := s.repository.Item(ctx, &query.ItemListOptions{
				ItemID: newData.EngineItemID.Int64,
			}, &items.ItemFields{NameOnly: true})
			if err != nil {
				return nil, fmt.Errorf("load new engine: %w", err)
			}

			to = engine.NameOnly
		}

		localizer := s.i18n.Localizer(lang)

		change, err := localizer.Localize(&i18n.LocalizeConfig{
			DefaultMessage: &i18n.Message{ID: "moder/vehicle/changes/engine-item-id-%s-%s"},
			TemplateData: map[string]any{
				messageChangesFromField: from,
				messageChangesToField:   to,
			},
		})
		if err != nil {
			return nil, fmt.Errorf("localize engine change: %w", err)
		}

		changes = append(changes, change)
	}

	return changes, nil
}

func (s *Server) attachCarTreeChildren(
	rows []*items.Item,
	level []*pb.TreeItem,
	children map[int64][]*items.ItemParent,
	lang string,
) ([]*pb.TreeItem, error) {
	byID := make(map[int64]*items.Item, len(rows))
	for _, row := range rows {
		byID[row.ID] = row
	}

	next := make([]*pb.TreeItem, 0, len(rows))

	for _, node := range level {
		for _, relation := range children[node.GetId()] {
			row, found := byID[relation.ItemID]
			if !found {
				return nil, items.ErrItemNotFound
			}

			child, err := s.carTreeNode(row, lang, relation.Type)
			if err != nil {
				return nil, err
			}
			// Each occurrence has its own subtree, even when a child has several parents.
			node.Childs = append(node.Childs, child)
			next = append(next, child)
		}
	}

	return next, nil
}

func (s *Server) appendSpecChange(
	ctx context.Context, changes []string, oldData, newData schema.ItemRow, lang string,
) ([]string, error) {
	if oldData.SpecID.Valid != newData.SpecID.Valid ||
		(oldData.SpecID.Valid && newData.SpecID.Valid && oldData.SpecID.Int32 != newData.SpecID.Int32) {
		from := ""
		to := ""

		if oldData.SpecID.Valid {
			spec, err := s.repository.Spec(ctx, oldData.SpecID.Int32)
			if err != nil {
				return nil, fmt.Errorf("load previous specification: %w", err)
			}

			from = spec.ShortName
		}

		if newData.SpecID.Valid {
			spec, err := s.repository.Spec(ctx, newData.SpecID.Int32)
			if err != nil {
				return nil, fmt.Errorf("load updated specification: %w", err)
			}

			to = spec.ShortName
		}

		localizer := s.i18n.Localizer(lang)

		change, err := localizer.Localize(&i18n.LocalizeConfig{
			DefaultMessage: &i18n.Message{ID: "moder/vehicle/changes/spec-%s-%s"},
			TemplateData: map[string]any{
				messageChangesFromField: from,
				messageChangesToField:   to,
			},
		})
		if err != nil {
			return nil, fmt.Errorf("localize specification change: %w", err)
		}

		changes = append(changes, change)
	}

	return changes, nil
}

func (s *Server) recordMetadataChange(
	ctx context.Context, write *itemWrite, oldData *items.Item, oldName string, userID int64,
) error {
	item, err := write.edit.Item(
		ctx,
		&query.ItemListOptions{ItemID: oldData.ID, Language: audit.DefaultLanguage},
		&items.ItemFields{NameText: true, Meta: true},
	)
	if err != nil {
		return status.Errorf(codes.Internal, "%v", err)
	}

	newName, err := write.edit.LanguageName(ctx, item.ID, schema.DefaultLanguageCode)
	if err != nil {
		return status.Errorf(codes.Internal, "%v", err)
	}

	reader := *s
	reader.repository = write.edit.Repository

	changes, err := reader.buildChangesMessage(
		ctx,
		oldData.ItemRow,
		item.ItemRow,
		oldName,
		newName,
		audit.DefaultLanguage,
	)
	if err != nil {
		return status.Errorf(codes.Internal, "%v", err)
	}

	message, err := s.itemChangeMessage(changes, item)
	if err != nil {
		return status.Errorf(codes.Internal, "%v", err)
	}

	err = write.edit.Record(ctx, audit.Event{
		UserID:  userID,
		Message: message,
		Items:   []int64{item.ID},
	})
	if err != nil {
		return status.Errorf(codes.Internal, "%v", err)
	}

	write.notify = func(ctx context.Context) error {
		return s.notifyItemMetadataChange(ctx, oldData, item, oldName, newName, userID)
	}

	return nil
}

func (s *Server) notifyItemMetadataChange(
	ctx context.Context,
	oldData, item *items.Item,
	oldName, newName string,
	userID int64,
) error {
	user, err := s.usersRepository.User(
		ctx,
		&query.UserListOptions{ID: userID},
		users.UserFields{},
		users.OrderByNone,
	)
	if err != nil {
		return status.Errorf(codes.Internal, "%v", err)
	}

	err = s.notifyItemSubscribers(
		ctx, []int64{item.ID}, user.ID, "pm/user-%s-edited-vehicle-meta-data-%s-%s-%s",
		func(uri *url.URL, lang string) (map[string]any, error) {
			changes, err := s.buildChangesMessage(ctx, oldData.ItemRow, item.ItemRow, oldName, newName, lang)
			if err != nil {
				return nil, err
			}

			changesStr := strings.Join(changes, "\n")

			itemNameText, err := s.formatItemNameText(item, lang)
			if err != nil {
				return nil, err
			}

			return map[string]any{
				messageUserURL:      frontend.UserURL(uri, user.ID, user.Identity),
				messageItemName:     itemNameText,
				messageItemModerURL: frontend.ItemModerURL(uri, item.ID),
				"Changes":           changesStr,
			}, nil
		},
	)
	if err != nil {
		return status.Errorf(codes.Internal, "%v", err)
	}

	return nil
}

func (s *Server) notifyLanguageChange(
	ctx context.Context, item *items.Item, userID int64, language string, changes []string,
) error {
	author, err := s.usersRepository.User(
		ctx,
		&query.UserListOptions{ID: userID},
		users.UserFields{},
		users.OrderByNone,
	)
	if err != nil {
		return fmt.Errorf("load author: %w", err)
	}

	itemID := item.ID

	return s.notifyItemSubscribers(
		ctx, []int64{itemID}, userID, "pm/user-%s-edited-item-language-%s-%s",
		func(uri *url.URL, lang string) (map[string]any, error) {
			itemNameText, err := s.formatItemNameText(item, lang)
			if err != nil {
				return nil, err
			}

			localizer := s.i18n.Localizer(lang)

			changesStrs := make([]string, 0, len(changes))

			for _, field := range changes {
				changesStr, err := localizer.Localize(&i18n.LocalizeConfig{
					DefaultMessage: &i18n.Message{
						ID: field,
					},
				})
				if err != nil {
					return nil, fmt.Errorf("localize changed field %q: %w", field, err)
				}

				changesStrs = append(changesStrs, changesStr+" ("+language+")")
			}

			return map[string]any{
				messageUserURL:      frontend.UserURL(uri, author.ID, author.Identity),
				messageItemName:     itemNameText,
				messageItemModerURL: frontend.ItemModerURL(uri, itemID),
				"Changes":           strings.Join(changesStrs, "\n"),
			}, nil
		},
	)
}

func hierarchyError(err error) error {
	if errors.Is(err, items.ErrItemNotFound) {
		return status.Error(codes.NotFound, err.Error())
	}

	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return status.FromContextError(err).Err()
	}

	return status.Error(codes.Internal, err.Error())
}

func (s *Server) flushHierarchy(ctx context.Context, id int64) {
	followup, cancel := context.WithTimeout(context.WithoutCancel(ctx), itemFollowupTimeout)
	defer cancel()

	s.inboxBrandsCached.Invalidate(followup)

	if err := s.itemOfDayCached.FlushHierarchy(followup, id); err != nil {
		logging.Warnf("flush hierarchy for item %d: %s", id, err)
	}
}

func (s *Server) changeParent(ctx context.Context, change items.ParentChange, userID int64) (*emptypb.Empty, error) {
	rows := make(map[int64]*items.Item)
	change.BuildEvent = func(repo *items.Repository) (audit.Event, error) {
		return s.hierarchyEvent(ctx, repo, change, userID, rows)
	}

	changed, err := s.repository.ChangeParent(ctx, change, s.attrsRepository.UpdateActualValuesTx)
	if err != nil {
		return nil, hierarchyError(err)
	}

	if changed {
		s.flushHierarchy(ctx, change.ItemID)
		s.notifyHierarchy(ctx, change, userID, rows)
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) hierarchyEvent(
	ctx context.Context, repo *items.Repository, change items.ParentChange, userID int64, rows map[int64]*items.Item,
) (audit.Event, error) {
	event := audit.Event{UserID: userID}
	names := make(map[int64]string)

	for _, id := range []int64{change.ItemID, change.From, change.To} {
		if id == 0 {
			continue
		}

		row, err := repo.Item(
			ctx,
			&query.ItemListOptions{ItemID: id, Language: audit.DefaultLanguage},
			&items.ItemFields{NameText: true},
		)
		if err != nil {
			return audit.Event{}, fmt.Errorf("read hierarchy item: %w", err)
		}

		name, err := s.formatItemNameText(row, audit.DefaultLanguage)
		if err != nil {
			return audit.Event{}, err
		}

		event.Items = append(event.Items, id)
		names[id] = name
		rows[id] = row
	}

	switch {
	case change.From == 0:
		event.Message = fmt.Sprintf("%s выбран как родительский для %s", names[change.To], names[change.ItemID])
	case change.To == 0:
		event.Message = fmt.Sprintf(
			"%s перестал быть родительским автомобилем для %s",
			names[change.From],
			names[change.ItemID],
		)
	default:
		event.Message = fmt.Sprintf(
			"%s перемещен из %s в %s",
			names[change.ItemID],
			names[change.From],
			names[change.To],
		)
	}

	return event, nil
}

func (s *Server) notifyHierarchy(
	ctx context.Context,
	change items.ParentChange,
	userID int64,
	rows map[int64]*items.Item,
) {
	var (
		parentID int64
		message  string
	)

	switch {
	case change.From == 0:
		parentID, message = change.To, "pm/user-%s-adds-item-%s-%s-to-item-%s-%s"
	case change.To == 0:
		parentID, message = change.From, "pm/user-%s-removed-item-%s-%s-from-item-%s-%s"
	default:
		return
	}

	followup, cancel := context.WithTimeout(context.WithoutCancel(ctx), itemFollowupTimeout)
	defer cancel()

	if err := s.notifyItemParentSubscribers(
		followup,
		rows[change.ItemID],
		rows[parentID],
		userID,
		message,
	); err != nil {
		logging.Warnf("notify hierarchy change for item %d: %s", change.ItemID, err)
	}
}

type itemWrite struct {
	edit   *items.Edit
	notify func(context.Context) error
}

func (s *Server) writeItem(ctx context.Context, id int64, apply func(*itemWrite) error) error {
	var write itemWrite

	err := s.repository.WithEdit(ctx, id, s.attrsRepository.UpdateEngineValuesTx, func(edit *items.Edit) error {
		write.edit = edit

		return apply(&write)
	})
	if err != nil {
		if errors.Is(err, items.ErrItemNotFound) {
			return status.Error(codes.NotFound, err.Error())
		}

		if st, ok := status.FromError(err); ok {
			return st.Err()
		}

		return status.Error(codes.Internal, err.Error())
	}

	if id == 0 {
		return nil
	}

	followup, cancel := context.WithTimeout(context.WithoutCancel(ctx), itemFollowupTimeout)
	defer cancel()

	s.inboxBrandsCached.Invalidate(followup)

	if err := s.itemOfDayCached.FlushHierarchy(followup, id); err != nil {
		logging.Warnf("flush updated item %d: %s", id, err)
	}

	if write.notify != nil {
		if err := write.notify(followup); err != nil {
			logging.Warnf("notify item change %d: %s", id, err)
		}
	}

	return nil
}

func (s *Server) updateLanguage(ctx context.Context, write *itemWrite, in *pb.ItemLanguage, userID int64) error {
	itemID := in.GetItemId()

	item, err := write.edit.Item(
		ctx, &query.ItemListOptions{ItemID: itemID, Language: audit.DefaultLanguage},
		&items.ItemFields{NameText: true},
	)
	if err != nil {
		if errors.Is(err, items.ErrItemNotFound) {
			return status.Error(codes.NotFound, err.Error())
		}

		return status.Error(codes.Internal, err.Error())
	}

	changes, err := write.edit.UpdateItemLanguage(
		ctx, itemID, in.GetLanguage(), in.GetName(), in.GetText(), in.GetFullText(), userID,
	)
	if err != nil {
		return status.Error(codes.Internal, err.Error())
	}

	if len(changes) > 0 {
		err := write.edit.UserItemSubscribe(ctx, in.GetItemId(), userID)
		if err != nil {
			return status.Error(codes.Internal, err.Error())
		}

		write.notify = func(ctx context.Context) error {
			return s.notifyLanguageChange(ctx, item, userID, in.GetLanguage(), changes)
		}

		itemNameText, err := s.formatItemNameText(item, audit.DefaultLanguage)
		if err != nil {
			return status.Error(codes.Internal, err.Error())
		}

		err = write.edit.Record(ctx, audit.Event{
			UserID:  userID,
			Message: "Редактирование языковых названия, описания и полного описания автомобиля " + itemNameText,
			Items:   []int64{itemID},
		})
		if err != nil {
			return status.Error(codes.Internal, err.Error())
		}
	}

	if item.ItemTypeID == schema.ItemTableItemTypeIDPerson && in.GetName() != "" {
		if err = write.edit.Compliance.RecordNameHitIfMatched(ctx, in.GetName()); err != nil {
			return status.Error(codes.Internal, err.Error())
		}
	}

	return nil
}

func (s *Server) updateMetadata(
	ctx context.Context,
	write *itemWrite,
	in *pb.UpdateItemRequest,
	userID int64,
	roles []string,
) error {
	values := in.GetItem()
	mask := in.GetUpdateMask()

	item, err := write.edit.Item(
		ctx,
		&query.ItemListOptions{ItemID: values.GetId(), Language: audit.DefaultLanguage},
		&items.ItemFields{Meta: true},
	)
	if err != nil {
		if errors.Is(err, items.ErrItemNotFound) {
			return status.Error(codes.NotFound, err.Error())
		}

		return status.Error(codes.Internal, err.Error())
	}

	oldName, err := write.edit.LanguageName(ctx, item.ID, schema.DefaultLanguageCode)
	if err != nil {
		return status.Error(codes.Internal, err.Error())
	}

	// The item type is immutable and may be absent from a partial update.
	values.ItemTypeId = itemmapper.TypeToProto(item.ItemTypeID)

	InvalidParams, err := validateItem(ctx, values, write.edit.Repository, mask.GetPaths(), roles)
	if err != nil {
		return status.Error(codes.Internal, err.Error())
	}

	if len(InvalidParams) > 0 {
		return grpcerrors.FieldViolations(InvalidParams)
	}

	set := schema.ItemRow{
		ID: item.ID,
	}
	name := values.GetName()
	notifyMeta := util.Contains(mask.GetPaths(), itemNameField)

	if util.Contains(mask.GetPaths(), fullNameField) {
		notifyMeta = true
		set.FullName = sql.NullString{
			String: values.GetFullName(),
			Valid:  len(values.GetFullName()) > 0,
		}
	}

	if util.Contains(mask.GetPaths(), bodyField) {
		notifyMeta = true
		set.Body = values.GetBody()
	}

	if setItemDates(values, mask, &set) {
		notifyMeta = true
	}

	if setItemAttributes(values, mask, &set) {
		notifyMeta = true
	}

	err = write.edit.UpdateItem(ctx, set, name, mask.GetPaths(), userID)
	if err != nil {
		return status.Error(codes.Internal, err.Error())
	}

	if item.ItemTypeID == schema.ItemTableItemTypeIDPerson &&
		util.Contains(mask.GetPaths(), itemNameField) && name != "" {
		if err = write.edit.Compliance.RecordNameHitIfMatched(ctx, name); err != nil {
			return status.Error(codes.Internal, err.Error())
		}
	}

	if util.Contains(mask.GetPaths(), locationField) {
		var point *geom.Point
		if location := values.GetLocation(); location != nil {
			point, err = geom.NewPoint(geom.XY).SetCoords(geom.Coord{location.GetLongitude(), location.GetLatitude()})
			if err != nil {
				return status.Error(codes.InvalidArgument, err.Error())
			}

			point.SetSRID(schema.SRID)
		}

		err = write.edit.SetItemLocation(ctx, item.ID, point)
		if err != nil {
			return status.Error(codes.Internal, err.Error())
		}
	}

	if notifyMeta {
		if err := s.recordMetadataChange(ctx, write, item, oldName, userID); err != nil {
			return err
		}
	}

	return nil
}

func (s *Server) mutateItemVehicleType(
	ctx context.Context, itemID, vehicleTypeID int64, mutate func(context.Context, int64, int64) error,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if !util.Contains(userCtx.Roles, users.RoleCarsModer) {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	if itemID <= 0 || vehicleTypeID <= 0 {
		return nil, status.Error(codes.InvalidArgument, invalidVehicleTypeIDs)
	}

	err = mutate(ctx, itemID, vehicleTypeID)
	if errors.Is(err, items.ErrItemNotFound) {
		return nil, status.Error(codes.NotFound, grpcerrors.NotFoundMessage)
	}

	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) newItemsResponse(
	ctx context.Context,
	parent *pb.Item,
	carList []*items.Item,
	lang string,
	userCtx authn.User,
) (*pb.NewItemsResponse, error) {
	extractedItems, err := s.extractor.ExtractRows(ctx, carList, &pb.ItemFields{NameHtml: true}, lang, userCtx)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &pb.NewItemsResponse{
		Brand: parent,
		Items: extractedItems,
	}, nil
}
