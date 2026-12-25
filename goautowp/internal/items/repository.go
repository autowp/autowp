package items

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"cloud.google.com/go/civil"
	"github.com/autowp/goautowp/internal/audit"
	"github.com/autowp/goautowp/internal/dbtx"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/filter"
	"github.com/autowp/goautowp/internal/frontend"
	"github.com/autowp/goautowp/internal/image/storage"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/textstorage"
	"github.com/autowp/goautowp/internal/util"
	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
	"github.com/mozillazg/go-unidecode"
	"github.com/twpayne/go-geom"
	"github.com/twpayne/go-geom/encoding/wkt"
)

const (
	positiveValueSQL = "? > 0"
	itemNameAlias    = "name"
	itemNameField    = "name"
)

var (
	errUnexpectedID                    = errors.New("unexpected `id`")
	ErrItemNotFound                    = errors.New("item not found")
	errLangNotFound                    = errors.New("language not found")
	errFieldsIsRequired                = errors.New("fields is required")
	errFieldRequires                   = errors.New("fields requires")
	ErrItemParentCycle                 = errors.New("cycle detected")
	errFailedToCreateItemParentCatname = errors.New("failed to create catname")
	ErrInvalidItemParentCombination    = errors.New(
		"that type of parent is not allowed for this type",
	)
	errNotAPerson     = errors.New("item is not a person")
	ErrGroupRequired  = errors.New("only groups can have children")
	ErrParentMissing  = errors.New("source relation not found")
	ErrParentExists   = errors.New("destination relation already exists")
	ErrSelfParent     = errors.New("self parent forbidden")
	errNoRowsReturned = errors.New("no rows returned")

	CyrillicRegexp = regexp.MustCompile(`^\p{Cyrillic}`)
	HanRegexp      = regexp.MustCompile(`^\p{Han}`)
	LatinRegexp    = regexp.MustCompile("^[A-Za-z]$")
	NumberRegexp   = regexp.MustCompile("^[0-9]$")
)

const (
	NewDays                       = 7
	ItemLanguageTextMaxLength     = 4096
	ItemLanguageFullTextMaxLength = 65536
	ItemLogoMaxFileSize           = 10 * 1024 * 1024
	ItemLogoMinWidth              = 50
	ItemLogoMinHeight             = 50

	colNameOnly                   = "name_only"
	colNameDefault                = "name_default"
	colSpecName                   = "spec_name"
	colSpecShortName              = "spec_short_name"
	colDescription                = "description"
	colFullText                   = "full_text"
	colDescendantsParentsCount    = "descendants_parents_count"
	colNewDescendantsParentsCount = "new_descendants_parents_count"
	colDescendantsCount           = "descendants_count"
	colNewDescendantsCount        = "new_descendants_count"
	colChildItemsCount            = "child_items_count"
	colNewChildItemsCount         = "new_child_items_count"
	colDescendantPicturesCount    = "descendant_pictures_count"
	colChildsCount                = "childs_count"
	colParentsCount               = "parents_count"
	colDescendantTwinsGroupsCount = "descendant_twins_groups_count"
	colInboxPicturesCount         = "inbox_pictures_count"
	colMostsActive                = "mosts_active"
	colCommentsAttentionsCount    = "comments_attentions_count"
	colAcceptedPicturesCount      = "accepted_pictures_count"
	colExactPicturesCount         = "exact_pictures_count"
	colStarCount                  = "star_count"
	colItemParentParentTimestamp  = "item_parent_parent_timestamp"
	colHasChildSpecs              = "has_child_specs"
	colHasSpecs                   = "has_specs"
	colAttrsUserValuesUpdateDate  = "attrs_user_values_update_date"
)

const (
	fractionDefaultMonth       = 10
	fractionQuarterMonths      = 3
	fractionTwoQuarterMonths   = 6
	fractionThreeQuarterMonths = 9
)

const (
	VehicleTypeIDCar     int64 = 29
	VehicleTypeIDMoto    int64 = 43
	VehicleTypeIDTractor int64 = 44
	VehicleTypeIDTruck   int64 = 17
	VehicleTypeIDBus     int64 = 19
)

const (
	PerspectiveIDMixed int32 = 25
	PerspectiveIDLogo  int32 = 22
)

type BrandsListCategory int

const (
	BrandsListCategoryDefault BrandsListCategory = iota
	BrandsListCategoryNumber
	BrandsListCategoryCyrillic
	BrandsListCategoryLatin
)

type BrandsListLine struct {
	Category   BrandsListCategory
	Characters []*BrandsListCharacter
}

type BrandsListCharacter struct {
	Character string
	ID        string
	Items     []*BrandsListItem
}

type BrandsListItem struct {
	ID                    int64
	Catname               string
	Name                  string
	ItemsCount            int32
	NewItemsCount         int32
	AcceptedPicturesCount int32
}

type OrderBy int

const (
	OrderByNone OrderBy = iota
	OrderByDescendantsCount
	// OrderByDescendantsCountBrands is OrderByDescendantsCount with item.position as a leading
	// sort key: a brand at position=1 (the "Прочие"/misc catch-all bucket) always sorts after
	// every position=0 brand, however many vehicles it has, and only appears in a Limit-bounded
	// list (e.g. the home page's top-brands widget) once there are no other brands left to fill
	// it - never by being outright excluded.
	OrderByDescendantsCountBrands
	OrderByDescendantPicturesCount
	OrderByCreatedAt
	OrderByName
	OrderByDescendantsParentsCount
	OrderByStarCount
	OrderByItemParentParentTimestamp
	OrderByChildsCount
	OrderByAge
	OrderByIDDesc
	OrderByIDAsc
	OrderByAttrsUserValuesUpdateDate
)

type ItemParentOrderBy int

const (
	ItemParentOrderByNone ItemParentOrderBy = iota
	ItemParentOrderByAuto
	ItemParentOrderByCategoriesFirst
	ItemParentOrderByStockFirst
	ItemParentOrderByName
)

var catnameBlacklist = []string{"sport", "tuning", "related", "pictures", "specifications"}

type CataloguePathOptions struct {
	ToBrand      bool
	ToBrandID    int64
	BreakOnFirst bool
	StockFirst   bool
}

type CataloguePathResult struct {
	Type            CataloguePathResultType
	BrandCatname    string
	CarCatname      string
	Path            []string
	Stock           bool
	CategoryCatname string
	ID              int64
}

type CataloguePathResultType = int

const (
	CataloguePathResultTypeBrand CataloguePathResultType = iota
	CataloguePathResultTypeCategory
	CataloguePathResultTypePerson
	CataloguePathResultTypeBrandItem
)

// Repository Main Object.
type Repository struct {
	engineChanges                    []int64
	db                               *goqu.Database
	mostsMinCarsCount                int
	descendantsCountColumn           *DescendantsCountColumn
	newDescendantsCountColumn        *NewDescendantsCountColumn
	descendantTwinsGroupsCountColumn *DescendantTwinsGroupsCountColumn
	childsCountColumn                *ChildsCountColumn
	parentsCountColumn               *ParentsCountColumn
	descriptionColumn                *TextstorageRefColumn
	fullTextColumn                   *TextstorageRefColumn
	nameOnlyColumn                   *NameOnlyColumn
	nameDefaultColumn                *NameDefaultColumn
	commentsAttentionsCountColumn    *CommentsAttentionsCountColumn
	descendantPicturesCountColumn    *DescendantPicturesCountColumn
	acceptedPicturesCountColumn      *StatusPicturesCountColumn
	inboxPicturesCountColumn         *StatusPicturesCountColumn
	exactPicturesCountColumn         *ExactPicturesCountColumn
	mostsActiveColumn                *MostsActiveColumn
	descendantsParentsCountColumn    *DescendantsParentsCountColumn
	newDescendantsParentsCountColumn *NewDescendantsParentsCountColumn
	childItemsCountColumn            *ChildItemsCountColumn
	newChildItemsCountColumn         *NewChildItemsCountColumn
	hasChildSpecsColumn              *HasChildSpecsColumn
	hasSpecsColumn                   *HasSpecsColumn
	logoColumn                       *SimpleColumn
	fullNameColumn                   *SimpleColumn
	idColumn                         *SimpleColumn
	catnameColumn                    *SimpleColumn
	engineItemIDColumn               *SimpleColumn
	engineInheritColumn              *SimpleColumn
	itemTypeIDColumn                 *SimpleColumn
	isGroupColumn                    *SimpleColumn
	isConceptColumn                  *SimpleColumn
	isConceptInheritColumn           *SimpleColumn
	specIDColumn                     *SimpleColumn
	specInheritColumn                *SimpleColumn
	beginYearColumn                  *SimpleColumn
	endYearColumn                    *SimpleColumn
	beginMonthColumn                 *SimpleColumn
	endMonthColumn                   *SimpleColumn
	beginModelYearColumn             *SimpleColumn
	endModelYearColumn               *SimpleColumn
	beginModelYearFractionColumn     *SimpleColumn
	endModelYearFractionColumn       *SimpleColumn
	todayColumn                      *SimpleColumn
	bodyColumn                       *SimpleColumn
	createdAtColumn                  *SimpleColumn
	beginOrderCacheColumn            *SimpleColumn
	endOrderCacheColumn              *SimpleColumn
	nameColumn                       Column
	specNameColumn                   *SpecNameColumn
	specShortNameColumn              *SpecShortNameColumn
	starCountColumn                  *StarCountColumn
	itemParentParentTimestampColumn  *ItemParentParentTimestampColumn
	producedColumn                   *SimpleColumn
	producedExactlyColumn            *SimpleColumn
	attrsUserValuesUpdateDateColumn  *AttrsUserValuesUpdateDateColumn
	textStorageRepository            *textstorage.Repository
	imageStorage                     *storage.Storage
	itemParentCache                  *ItemParentCacheRepository
	itemParentLanguage               *ItemParentLanguageRepository
}

type ItemParent struct {
	schema.ItemParentRow

	Name string `db:"name"`
}

type Item struct {
	schema.ItemRow

	NameOnly                   string
	NameDefault                string
	DescendantsParentsCount    int32
	NewDescendantsParentsCount int32
	ChildItemsCount            int32
	NewChildItemsCount         int32
	DescendantsCount           int32
	NewDescendantsCount        int32
	SpecName                   string
	SpecShortName              string
	Description                string
	FullText                   string
	DescendantPicturesCount    int32
	ChildsCount                int32
	ParentsCount               int32
	DescendantTwinsGroupsCount int32
	InboxPicturesCount         int32
	FullName                   string
	MostsActive                bool
	CommentsAttentionsCount    int32
	AcceptedPicturesCount      int32
	ExactPicturesCount         int32
	HasChildSpecs              bool
	HasSpecs                   bool
}

type ItemLanguage struct {
	ItemID     int64
	Language   string
	Name       string
	TextID     int32
	FullTextID int32
}

type ItemParentLanguage struct {
	ItemID   int64
	ParentID int64
	Language string
	Name     string
}

// NewRepository constructor.
func NewRepository(
	db *goqu.Database,
	mostsMinCarsCount int,
	itemParentLanguageRepository *ItemParentLanguageRepository,
	textStorageRepository *textstorage.Repository,
	imageStorage *storage.Storage,
) *Repository {
	return &Repository{
		db:                               db,
		mostsMinCarsCount:                mostsMinCarsCount,
		descendantsCountColumn:           &DescendantsCountColumn{db: db},
		newDescendantsCountColumn:        &NewDescendantsCountColumn{db: db},
		descendantTwinsGroupsCountColumn: &DescendantTwinsGroupsCountColumn{db: db},
		descendantPicturesCountColumn:    &DescendantPicturesCountColumn{},
		childsCountColumn:                &ChildsCountColumn{db: db},
		parentsCountColumn:               &ParentsCountColumn{db: db},
		descriptionColumn: &TextstorageRefColumn{
			db:  db,
			col: schema.ItemLanguageTableTextIDColName,
		},
		fullTextColumn: &TextstorageRefColumn{
			db:  db,
			col: schema.ItemLanguageTableFullTextIDColName,
		},
		nameOnlyColumn:                &NameOnlyColumn{DB: db},
		nameDefaultColumn:             &NameDefaultColumn{db: db},
		commentsAttentionsCountColumn: &CommentsAttentionsCountColumn{db: db},
		acceptedPicturesCountColumn: &StatusPicturesCountColumn{
			db:     db,
			status: schema.PictureStatusAccepted,
		},
		inboxPicturesCountColumn: &StatusPicturesCountColumn{
			db:     db,
			status: schema.PictureStatusInbox,
		},
		exactPicturesCountColumn: &ExactPicturesCountColumn{db: db},
		mostsActiveColumn: &MostsActiveColumn{
			db:                db,
			mostsMinCarsCount: mostsMinCarsCount,
		},
		descendantsParentsCountColumn:    &DescendantsParentsCountColumn{},
		newDescendantsParentsCountColumn: &NewDescendantsParentsCountColumn{},
		childItemsCountColumn:            &ChildItemsCountColumn{},
		newChildItemsCountColumn:         &NewChildItemsCountColumn{},
		hasChildSpecsColumn: &HasChildSpecsColumn{
			db: db,
		},
		hasSpecsColumn: &HasSpecsColumn{
			db: db,
		},
		idColumn:            &SimpleColumn{col: schema.ItemTableIDColName},
		logoColumn:          &SimpleColumn{col: schema.ItemTableLogoIDColName},
		fullNameColumn:      &SimpleColumn{col: schema.ItemTableFullNameColName},
		catnameColumn:       &SimpleColumn{col: schema.ItemTableCatnameColName},
		engineItemIDColumn:  &SimpleColumn{col: schema.ItemTableEngineItemIDColName},
		engineInheritColumn: &SimpleColumn{col: schema.ItemTableEngineInheritColName},
		itemTypeIDColumn:    &SimpleColumn{col: schema.ItemTableItemTypeIDColName},
		isGroupColumn:       &SimpleColumn{col: schema.ItemTableIsGroupColName},
		isConceptColumn:     &SimpleColumn{col: schema.ItemTableIsConceptColName},
		isConceptInheritColumn: &SimpleColumn{
			col: schema.ItemTableIsConceptInheritColName,
		},
		specIDColumn:         &SimpleColumn{col: schema.ItemTableSpecIDColName},
		specInheritColumn:    &SimpleColumn{col: schema.ItemTableSpecInheritColName},
		beginYearColumn:      &SimpleColumn{col: schema.ItemTableBeginYearColName},
		endYearColumn:        &SimpleColumn{col: schema.ItemTableEndYearColName},
		beginMonthColumn:     &SimpleColumn{col: schema.ItemTableBeginMonthColName},
		endMonthColumn:       &SimpleColumn{col: schema.ItemTableEndMonthColName},
		beginModelYearColumn: &SimpleColumn{col: schema.ItemTableBeginModelYearColName},
		endModelYearColumn:   &SimpleColumn{col: schema.ItemTableEndModelYearColName},
		beginModelYearFractionColumn: &SimpleColumn{
			col: schema.ItemTableBeginModelYearFractionColName,
		},
		endModelYearFractionColumn: &SimpleColumn{
			col: schema.ItemTableEndModelYearFractionColName,
		},
		todayColumn:                     &SimpleColumn{col: schema.ItemTableTodayColName},
		bodyColumn:                      &SimpleColumn{col: schema.ItemTableBodyColName},
		createdAtColumn:                 &SimpleColumn{col: schema.ItemTableCreatedAtColName},
		beginOrderCacheColumn:           &SimpleColumn{col: schema.ItemTableBeginOrderCacheColName},
		endOrderCacheColumn:             &SimpleColumn{col: schema.ItemTableEndOrderCacheColName},
		nameColumn:                      &NameOnlyColumn{DB: db},
		producedColumn:                  &SimpleColumn{col: schema.ItemTableProducedColName},
		producedExactlyColumn:           &SimpleColumn{col: schema.ItemTableProducedExactlyColName},
		specNameColumn:                  &SpecNameColumn{},
		specShortNameColumn:             &SpecShortNameColumn{},
		starCountColumn:                 &StarCountColumn{},
		itemParentParentTimestampColumn: &ItemParentParentTimestampColumn{},
		attrsUserValuesUpdateDateColumn: &AttrsUserValuesUpdateDateColumn{},
		textStorageRepository:           textStorageRepository,
		imageStorage:                    imageStorage,
		itemParentCache:                 NewItemParentCacheRepository(db),
		itemParentLanguage:              itemParentLanguageRepository,
	}
}

type ItemParentFields struct {
	Name bool
}

type ItemFields struct {
	NameOnly                    bool
	NameHTML                    bool
	NameDefault                 bool
	Description                 bool
	FullText                    bool
	HasText                     bool
	AcceptedPicturesCount       bool
	AcceptedPicturesContentOnly bool
	ExactPicturesCount          bool
	ChildItemsCount             bool
	NewChildItemsCount          bool
	DescendantsCount            bool
	NewDescendantsCount         bool
	NewCategoryItemsCount       bool
	NameText                    bool
	DescendantPicturesCount     bool
	ChildsCount                 bool
	ChildGroupsFor              schema.ItemTableItemTypeID
	ChildGroupsExclude          int64
	ParentsCount                bool
	DescendantTwinsGroupsCount  bool
	InboxPicturesCount          bool
	FullName                    bool
	Logo                        bool
	MostsActive                 bool
	CommentsAttentionsCount     bool
	DescendantsParentsCount     bool
	NewDescendantsParentsCount  bool
	HasChildSpecs               bool
	HasSpecs                    bool
	OtherNames                  bool
	Meta                        bool
}

func (s *Repository) LanguageName(ctx context.Context, itemID int64, lang string) (string, error) {
	var res string

	success, err := s.db.Select(schema.ItemLanguageTableNameCol).
		From(schema.ItemLanguageTable).
		Where(
			schema.ItemLanguageTableItemIDCol.Eq(itemID),
			schema.ItemLanguageTableLanguageCol.Eq(lang),
		).
		ScanValContext(ctx, &res)
	if err != nil {
		return "", fmt.Errorf("items.LanguageName: scan result: %w", err)
	}

	if !success {
		return "", nil
	}

	return res, nil
}

func (s *Repository) IDsSelect(options query.ItemListOptions) (*goqu.SelectDataset, error) {
	var (
		err   error
		alias = query.ItemAlias
	)

	if options.Alias != "" {
		alias = options.Alias
	}

	sqSelect, err := options.Select(s.db, alias)
	if err != nil {
		return nil, fmt.Errorf("items.IDsSelect: Select: %w", err)
	}

	return sqSelect.Select(goqu.I(alias).Col(schema.ItemTableIDColName)), nil
}

func (s *Repository) IDs(ctx context.Context, options query.ItemListOptions) ([]int64, error) {
	var err error

	sqSelect, err := s.IDsSelect(options)
	if err != nil {
		return nil, err
	}

	var ids []int64

	err = sqSelect.Executor().ScanValsContext(ctx, &ids)
	if err != nil {
		return nil, fmt.Errorf("items.IDs: scan rows: %w", err)
	}

	return ids, nil
}

func (s *Repository) Exists(ctx context.Context, options query.ItemListOptions) (bool, error) {
	var exists bool

	sqSelect, err := options.ExistsSelect(s.db, query.ItemAlias)
	if err != nil {
		return false, fmt.Errorf("items.Exists: ExistsSelect: %w", err)
	}

	success, err := sqSelect.Executor().ScanValContext(ctx, &exists)
	if err != nil {
		return false, fmt.Errorf("items.Exists: scan result: %w", err)
	}

	return exists && success, nil
}

func (s *Repository) Count(ctx context.Context, options query.ItemListOptions) (int, error) {
	var count int

	sqSelect, err := options.CountSelect(s.db, query.ItemAlias)
	if err != nil {
		return 0, fmt.Errorf("items.Count: CountSelect: %w", err)
	}

	success, err := sqSelect.Executor().ScanValContext(ctx, &count)
	if err != nil {
		return 0, fmt.Errorf("items.Count: scan result: %w", err)
	}

	if !success {
		return 0, sql.ErrNoRows
	}

	return count, nil
}

func (s *Repository) CountDistinct(
	ctx context.Context,
	options query.ItemListOptions,
) (int, error) {
	var count int

	sqSelect, err := options.CountDistinctSelect(s.db, query.ItemAlias)
	if err != nil {
		return 0, fmt.Errorf("items.CountDistinct: CountDistinctSelect: %w", err)
	}

	success, err := sqSelect.Executor().ScanValContext(ctx, &count)
	if err != nil {
		return 0, fmt.Errorf("items.CountDistinct: scan result: %w", err)
	}

	if !success {
		return 0, sql.ErrNoRows
	}

	return count, nil
}

func (s *Repository) Item(
	ctx context.Context,
	options *query.ItemListOptions,
	fields *ItemFields,
) (*Item, error) {
	options.Limit = 1

	res, _, err := s.List(ctx, options, fields, OrderByNone, false)
	if err != nil {
		return nil, err
	}

	if len(res) == 0 {
		return nil, ErrItemNotFound
	}

	return res[0], nil
}

// Preaggregate owner-specific counts when pagination and other descendant aggregates
// do not need the individual picture/parent joins in the outer query.
func canAggregateDescendantPictures(options *query.ItemListOptions, fields *ItemFields, orderBy OrderBy) bool {
	if options.Limit > 0 || orderBy != OrderByNone || fields == nil {
		return false
	}

	if !fields.DescendantPicturesCount || fields.DescendantsParentsCount || fields.NewDescendantsParentsCount {
		return false
	}

	descendant := options.ItemParentCacheDescendant
	if descendant == nil || descendant.ParentIDExpr != nil || descendant.PictureItemsByItemID == nil {
		return false
	}

	pictures := descendant.PictureItemsByItemID.Pictures

	return pictures != nil && pictures.OwnerID > 0
}

func (s *Repository) List(
	ctx context.Context, options *query.ItemListOptions, fields *ItemFields, orderBy OrderBy, pagination bool,
) ([]*Item, *util.Pages, error) {
	selection, pages, err := s.listSelect(
		ctx,
		options,
		fields,
		orderBy,
		pagination,
		!pagination && options.Limit == 1 && options.Page <= 1,
	)
	if err != nil {
		return nil, nil, err
	}

	rows, err := selection.Executor().QueryContext(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("items.List: query rows: %w", err)
	}
	defer util.Close(rows)

	result, _, err := scanItemRows(rows)
	if err != nil {
		return nil, nil, err
	}

	if options.SortByName {
		sortItemsByName(result, options.Language)
	}

	return result, pages, nil
}

func (s *Repository) ItemLanguageCount(
	ctx context.Context,
	options *query.ItemLanguageListOptions,
) (int32, error) {
	var count int

	success, err := options.CountSelect(s.db, query.ItemLanguageAlias).
		Executor().
		ScanValContext(ctx, &count)
	if err != nil {
		return 0, fmt.Errorf("items.ItemLanguageCount: scan result: %w", err)
	}

	if !success {
		return 0, sql.ErrNoRows
	}

	result, err := util.Count32(int64(count))

	return result, errutil.Wrap(err, "items.ItemLanguageCount: Count32")
}

func (s *Repository) ItemLanguageList(ctx context.Context, itemID int64) ([]ItemLanguage, error) {
	sqSelect := s.db.Select(
		schema.ItemTableIDCol,
		schema.ItemLanguageTableLanguageCol,
		schema.ItemLanguageTableNameCol,
		schema.ItemLanguageTableTextIDCol,
		schema.ItemLanguageTableFullTextIDCol,
	).
		From(schema.ItemTable).
		LeftJoin(schema.ItemLanguageTable, goqu.On(
			schema.ItemLanguageTableItemIDCol.Eq(schema.ItemTableIDCol),
			schema.ItemLanguageTableLanguageCol.Neq(schema.DefaultLanguageCode),
		)).
		Where(schema.ItemTableIDCol.Eq(itemID))

	rows, err := sqSelect.Executor().QueryContext(ctx) //nolint:sqlclosecheck // Deferred util.Close handles rows.
	if err != nil {
		return nil, fmt.Errorf("items.ItemLanguageList: query rows: %w", err)
	}
	defer util.Close(rows)

	var result []ItemLanguage

	found := false

	for rows.Next() {
		var (
			row                ItemLanguage
			language, nullName sql.NullString
			nullTextID         sql.NullInt32
			nullFullTextID     sql.NullInt32
		)

		err = rows.Scan(&row.ItemID, &language, &nullName, &nullTextID, &nullFullTextID)
		if err != nil {
			return nil, fmt.Errorf("items.ItemLanguageList: scan row: %w", err)
		}

		found = true

		if !language.Valid {
			continue
		}

		row.Language = language.String
		row.Name = nullName.String
		row.TextID = nullTextID.Int32
		row.FullTextID = nullFullTextID.Int32

		result = append(result, row)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("items.ItemLanguageList: iterate rows: %w", err)
	}

	if !found {
		return nil, sql.ErrNoRows
	}

	return result, nil
}

func (s *Repository) UpdateItemLanguage(
	ctx context.Context, itemID int64, lang, name, text, fullText string, userID int64,
) ([]string, error) {
	var changes []string

	err := s.WithEdit(ctx, itemID, nil, func(edit *Edit) error {
		var err error

		changes, err = edit.UpdateItemLanguage(ctx, itemID, lang, name, text, fullText, userID)

		return err
	})
	if err != nil {
		return nil, err
	}

	return changes, nil
}

func (s *Repository) ParentLanguageList(
	ctx context.Context, itemID, parentID int64,
) ([]ItemParentLanguage, error) {
	sqSelect := s.db.Select(schema.ItemParentLanguageTableItemIDCol, schema.ItemParentLanguageTableParentIDCol,
		schema.ItemParentLanguageTableLanguageCol, schema.ItemParentLanguageTableNameCol).
		From(schema.ItemParentLanguageTable).
		Where(
			schema.ItemParentLanguageTableItemIDCol.Eq(itemID),
			schema.ItemParentLanguageTableParentIDCol.Eq(parentID),
		)

	rows, err := sqSelect.Executor().QueryContext(ctx) //nolint:sqlclosecheck // Deferred util.Close handles rows.
	if err != nil {
		return nil, fmt.Errorf("items.ParentLanguageList: query rows: %w", err)
	}
	defer util.Close(rows)

	var result []ItemParentLanguage

	for rows.Next() {
		var row ItemParentLanguage

		err = rows.Scan(&row.ItemID, &row.ParentID, &row.Language, &row.Name)
		if err != nil {
			return nil, fmt.Errorf("items.ParentLanguageList: scan row: %w", err)
		}

		result = append(result, row)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("items.ParentLanguageList: iterate rows: %w", err)
	}

	return result, nil
}

type CatalogueStats struct {
	Brands int32 `db:"brands"`
	Cars   int32 `db:"cars"`
	Logos  int32 `db:"logos"`
	Begin  int32 `db:"begin_years"`
	Years  int32 `db:"years"`
	Months int32 `db:"months"`
}

func (s *Repository) CatalogueStats(ctx context.Context) (CatalogueStats, error) {
	const countIf = "COUNT(*) FILTER (WHERE ?)"

	brand := schema.ItemTableItemTypeIDCol.Eq(schema.ItemTableItemTypeIDBrand)
	car := schema.ItemTableItemTypeIDCol.Eq(schema.ItemTableItemTypeIDVehicle)
	begin := goqu.And(car, schema.ItemTableBeginYearCol.Gt(0))
	years := goqu.And(begin, schema.ItemTableEndYearCol.Gt(0))
	months := goqu.And(years, schema.ItemTableBeginMonthCol.Gt(0), schema.ItemTableEndMonthCol.Gt(0))

	var stats CatalogueStats

	_, err := s.db.From(schema.ItemTable).Select(
		goqu.L(countIf, brand).As("brands"),
		goqu.L(countIf, car).As("cars"),
		goqu.L(countIf, goqu.And(brand, schema.ItemTableLogoIDCol.IsNotNull())).As("logos"),
		goqu.L(countIf, begin).As("begin_years"),
		goqu.L(countIf, years).As("years"),
		goqu.L(countIf, months).As("months"),
	).ScanStructContext(ctx, &stats)

	return stats, errutil.Wrap(err, "read catalogue statistics")
}

func (s *Repository) ItemsWithPicturesCount(
	ctx context.Context, nPictures int,
) (int32, error) {
	col := goqu.COUNT(goqu.DISTINCT(schema.PictureTableIDCol))
	sqSelect := s.db.From(
		s.db.From(schema.ItemTable).Select(schema.ItemTableIDCol).
			Join(schema.PictureItemTable, goqu.On(schema.ItemTableIDCol.Eq(schema.PictureItemTableItemIDCol))).
			Join(schema.PictureTable, goqu.On(schema.PictureItemTablePictureIDCol.Eq(schema.PictureTableIDCol))).
			Where(schema.ItemTableItemTypeIDCol.Eq(schema.ItemTableItemTypeIDVehicle),
				schema.PictureItemTableTypeCol.Eq(schema.PictureItemTypeContent),
				schema.PictureTableStatusCol.Eq(schema.PictureStatusAccepted)).
			GroupBy(schema.ItemTableIDCol).
			Having(col.Gte(nPictures)).
			As("T1"),
	)

	result, err := sqSelect.CountContext(ctx)
	if err != nil {
		return 0, fmt.Errorf("items.ItemsWithPicturesCount: count rows: %w", err)
	}

	value, err := util.Count32(result)

	return value, errutil.Wrap(err, "items.ItemsWithPicturesCount: Count32")
}

var ErrParentCatnameTaken = errors.New("parent catname already in use")

// WithParentEdit serializes translation changes with the single-language writer.
// Metadata changes also require the hierarchy lock before taking the row lock.
func (s *Repository) WithParentEdit(
	ctx context.Context,
	itemID, parentID int64,
	metadata bool,
	apply func(*Edit, *schema.ItemParentRow) error,
) error {
	err := dbtx.Within(ctx, s.db, func(tx *goqu.TxDatabase) error {
		if metadata {
			if err := lockHierarchy(ctx, tx); err != nil {
				return err
			}
		}

		var row schema.ItemParentRow

		found, err := tx.From(schema.ItemParentTable).
			Select(schema.ItemParentTableItemIDCol, schema.ItemParentTableParentIDCol,
				schema.ItemParentTableTypeCol, schema.ItemParentTableManualCatnameCol, schema.ItemParentTableCatnameCol).
			Where(schema.ItemParentTableItemIDCol.Eq(itemID), schema.ItemParentTableParentIDCol.Eq(parentID)).
			ForUpdate(goqu.Wait).
			ScanStructContext(ctx, &row)
		if err != nil {
			return fmt.Errorf("lock parent: %w", err)
		}

		if !found {
			return ErrItemNotFound
		}

		return apply(s.edit(tx), &row)
	})

	return errutil.Wrap(err, "update parent")
}

// RefreshInheritance repairs the full subtree, including branches with an unchanged root.
func (s *Repository) RefreshInheritance(
	ctx context.Context,
	itemID int64,
	refresh func(context.Context, *goqu.TxDatabase, int64) error,
) error {
	err := dbtx.Within(ctx, s.db, func(tx *goqu.TxDatabase) error {
		if err := lockHierarchy(ctx, tx); err != nil {
			return err
		}

		writer := s.edit(tx).Repository
		if err := writer.updateInheritance(ctx, itemID, nil, make(map[int64]bool)); err != nil {
			return err
		}

		return refreshChanged(ctx, tx, refresh, append([]int64{itemID}, writer.engineChanges...))
	})

	return errutil.Wrap(err, "refresh item inheritance")
}

func (s *Repository) RefreshAutoByVehicle(ctx context.Context, itemID int64) (bool, error) {
	rows, err := s.getParentRows(ctx, itemID, false)
	if err != nil {
		return false, err
	}

	somethingChanged := false

	for _, itemParentRow := range rows {
		changed, err := s.refreshAuto(ctx, itemParentRow.ParentID, itemID)
		if err != nil {
			return false, err
		}

		if changed {
			somethingChanged = true
		}
	}

	return somethingChanged, nil
}

func (s *Repository) ItemParentSelect(
	listOptions *query.ItemParentListOptions, fields ItemParentFields, orderBy ItemParentOrderBy,
) (*goqu.SelectDataset, error) {
	alias := query.ItemParentAlias
	aliasTable := goqu.T(alias)

	sqSelect, groupBy, err := listOptions.Select(s.db, alias)
	if err != nil {
		return nil, fmt.Errorf("items.ItemParentSelect: Select: %w", err)
	}

	sqSelect = sqSelect.Select(
		aliasTable.Col(schema.ItemParentTableItemIDColName),
		aliasTable.Col(schema.ItemParentTableParentIDColName),
		aliasTable.Col(schema.ItemParentTableCatnameColName),
		aliasTable.Col(schema.ItemParentTableTypeColName),
		aliasTable.Col(schema.ItemParentTableManualCatnameColName),
	)

	fetchItemParentLangName := fields.Name
	itemOrderAlias := "io"
	itemOrderAliasTable := goqu.T(itemOrderAlias)

	if groupBy {
		sqSelect = sqSelect.GroupByAppend(
			aliasTable.Col(schema.ItemParentTableItemIDColName),
			aliasTable.Col(schema.ItemParentTableParentIDColName),
		)
	}

	joinItem := false
	nameOnlyColumn := NameOnlyColumn{DB: s.db}

	switch orderBy {
	case ItemParentOrderByNone:
	case ItemParentOrderByAuto:
		joinItem = true

		nameExpr, err := nameOnlyColumn.SelectExpr(itemOrderAlias, listOptions.Language)
		if err != nil {
			return nil, err
		}

		sqSelect = sqSelect.Order(
			aliasTable.Col(schema.ItemParentTableTypeColName).Asc(),
			itemOrderAliasTable.Col(schema.ItemTableBeginOrderCacheColName).Asc(),
			itemOrderAliasTable.Col(schema.ItemTableEndOrderCacheColName).Asc(),
			nameExpr.Asc(),
			itemOrderAliasTable.Col(schema.ItemTableBodyColName).Asc(),
			itemOrderAliasTable.Col(schema.ItemTableSpecIDColName).Asc(),
			aliasTable.Col(schema.ItemParentTableItemIDColName).Asc(),
			aliasTable.Col(schema.ItemParentTableParentIDColName).Asc(),
		)
		if groupBy {
			sqSelect = sqSelect.GroupByAppend(
				aliasTable.Col(schema.ItemParentTableTypeColName),
				itemOrderAliasTable.Col(schema.ItemTableIDColName),
				itemOrderAliasTable.Col(schema.ItemTableBeginOrderCacheColName),
				itemOrderAliasTable.Col(schema.ItemTableEndOrderCacheColName),
				itemOrderAliasTable.Col(schema.ItemTableBodyColName),
				itemOrderAliasTable.Col(schema.ItemTableSpecIDColName),
			)
		}
	case ItemParentOrderByCategoriesFirst:
		joinItem = true

		nameExpr, err := nameOnlyColumn.SelectExpr(itemOrderAlias, listOptions.Language)
		if err != nil {
			return nil, err
		}

		sqSelect = sqSelect.Order(
			aliasTable.Col(schema.ItemParentTableTypeColName).Asc(),
			goqu.L(
				"?",
				itemOrderAliasTable.Col(schema.ItemTableItemTypeIDColName).
					Eq(schema.ItemTableItemTypeIDCategory),
			).Desc(),
			itemOrderAliasTable.Col(schema.ItemTableBeginOrderCacheColName).Asc(),
			itemOrderAliasTable.Col(schema.ItemTableEndOrderCacheColName).Asc(),
			nameExpr.Asc(),
			itemOrderAliasTable.Col(schema.ItemTableBodyColName).Asc(),
			itemOrderAliasTable.Col(schema.ItemTableSpecIDColName).Asc(),
			aliasTable.Col(schema.ItemParentTableItemIDColName).Asc(),
			aliasTable.Col(schema.ItemParentTableParentIDColName).Asc(),
		)
	case ItemParentOrderByStockFirst:
		sqSelect = sqSelect.Order(
			goqu.L("?",
				aliasTable.Col(schema.ItemParentTableTypeColName).Eq(schema.ItemParentTypeDefault),
			).Desc(),
			aliasTable.Col(schema.ItemParentTableParentIDColName).Asc(),
		)
	case ItemParentOrderByName:
		fetchItemParentLangName = true
		sqSelect = sqSelect.Order(goqu.C(itemNameAlias).Asc(),
			aliasTable.Col(schema.ItemParentTableItemIDColName).Asc(),
			aliasTable.Col(schema.ItemParentTableParentIDColName).Asc())
	}

	if fetchItemParentLangName {
		orderExpr, err := langPriorityOrderExpr(
			schema.ItemParentLanguageTableLanguageCol,
			listOptions.Language,
		)
		if err != nil {
			return nil, err
		}

		// No fallback to the legacy item.name column: item_parent_language is the single source
		// of truth for this display name (same as NameOnlyColumn/NameDefaultColumn), so a
		// missing item_parent_language row reads as "" rather than silently reviving a possibly
		// stale item.name value.
		sqSelect = sqSelect.SelectAppend(
			goqu.COALESCE(
				s.db.Select(schema.ItemParentLanguageTableNameCol).
					From(schema.ItemParentLanguageTable).
					Where(
						schema.ItemParentLanguageTableItemIDCol.Eq(aliasTable.Col(schema.ItemParentTableItemIDColName)),
						schema.ItemParentLanguageTableParentIDCol.Eq(
							aliasTable.Col(schema.ItemParentTableParentIDColName),
						),
						schema.Length(schema.ItemParentLanguageTableNameCol).Gt(0),
					).
					Order(orderExpr).
					Limit(1),
				goqu.V(""),
			).As(itemNameAlias),
		)
	}

	if joinItem {
		sqSelect = sqSelect.Join(schema.ItemTable.As(itemOrderAlias), goqu.On(
			aliasTable.Col(schema.ItemParentTableItemIDColName).
				Eq(itemOrderAliasTable.Col(schema.ItemTableIDColName)),
		))
		sqSelect = LeftJoinItemLanguageCache(sqSelect, itemOrderAlias, listOptions.Language)

		if groupBy {
			sqSelect = sqSelect.GroupByAppend(GroupByItemLanguageCacheCols(itemOrderAlias)...)
		}
	}

	return sqSelect, nil
}

func (s *Repository) ItemParents(
	ctx context.Context,
	listOptions *query.ItemParentListOptions,
	fields ItemParentFields,
	orderBy ItemParentOrderBy,
) ([]*ItemParent, *util.Pages, error) {
	sqSelect, err := s.ItemParentSelect(listOptions, fields, orderBy)
	if err != nil {
		return nil, nil, fmt.Errorf("ItemParentSelect(): %w", err)
	}

	var pages *util.Pages

	if listOptions.Limit > 0 {
		paginator, err := util.NewPaginator(sqSelect, listOptions.Limit, listOptions.Page)
		if err != nil {
			return nil, nil, fmt.Errorf("items.ItemParents: NewPaginator: %w", err)
		}

		pages, err = paginator.GetPages(ctx)
		if err != nil {
			return nil, nil, fmt.Errorf("items.ItemParents: GetPages: %w", err)
		}

		sqSelect, err = paginator.GetCurrentItems(ctx)
		if err != nil {
			return nil, nil, fmt.Errorf("items.ItemParents: GetCurrentItems: %w", err)
		}
	}

	var res []*ItemParent

	err = sqSelect.ScanStructsContext(ctx, &res)

	return res, pages, errutil.Wrap(err, "items.ItemParents: scan rows")
}

func (s *Repository) ItemParent(
	ctx context.Context, listOptions *query.ItemParentListOptions, fields ItemParentFields,
) (*ItemParent, error) {
	sqSelect, err := s.ItemParentSelect(listOptions, fields, ItemParentOrderByNone)
	if err != nil {
		return nil, err
	}

	var res ItemParent

	success, err := sqSelect.ScanStructContext(ctx, &res)
	if err != nil {
		return nil, fmt.Errorf("items.ItemParent: scan result: %w", err)
	}

	if !success {
		return nil, ErrItemNotFound
	}

	return &res, nil
}

func (s *Repository) UserItemSubscribed(ctx context.Context, itemID, userID int64) (bool, error) {
	var exists bool

	success, err := s.db.Select(goqu.V(true)).From(schema.UserItemSubscribeTable).Where(
		schema.UserItemSubscribeTableUserIDCol.Eq(userID),
		schema.UserItemSubscribeTableItemIDCol.Eq(itemID),
	).ScanValContext(ctx, &exists)

	return success && exists, errutil.Wrap(err, "items.UserItemSubscribed: scan result")
}

func (s *Repository) UserItemSubscribe(ctx context.Context, itemID, userID int64) error {
	if userID == 0 {
		return nil
	}

	_, err := s.db.Insert(schema.UserItemSubscribeTable).Rows(goqu.Record{
		schema.UserItemSubscribeTableUserIDColName: userID,
		schema.UserItemSubscribeTableItemIDColName: itemID,
	}).OnConflict(goqu.DoNothing()).Executor().ExecContext(ctx)

	return errutil.Wrap(err, "items.UserItemSubscribe: execute statement")
}

func (s *Repository) UserItemUnsubscribe(ctx context.Context, itemID, userID int64) error {
	_, err := s.db.Delete(schema.UserItemSubscribeTable).Where(
		schema.UserItemSubscribeTableUserIDCol.Eq(userID),
		schema.UserItemSubscribeTableItemIDCol.Eq(itemID),
	).Executor().ExecContext(ctx)

	return errutil.Wrap(err, "items.UserItemUnsubscribe: execute statement")
}

func (s *Repository) VehicleType(
	ctx context.Context, options *query.VehicleTypeListOptions,
) (*schema.VehicleTypeRow, error) {
	var st schema.VehicleTypeRow

	aliasTable := goqu.T(query.VehicleTypeTableAlias)

	sqSelect, err := options.Select(s.db, query.VehicleTypeTableAlias)
	if err != nil {
		return nil, fmt.Errorf("items.VehicleType: Select: %w", err)
	}

	success, err := sqSelect.Select(
		aliasTable.Col(schema.VehicleTypeTableIDColName),
		aliasTable.Col(schema.VehicleTypeTableCatnameColName),
		aliasTable.Col(schema.VehicleTypeTableNameRpColName),
	).Limit(1).ScanStructContext(ctx, &st)
	if err != nil {
		return nil, fmt.Errorf("items.VehicleType: scan result: %w", err)
	}

	if !success {
		return nil, sql.ErrNoRows
	}

	return &st, nil
}

func (s *Repository) VehicleTypes(
	ctx context.Context, options *query.VehicleTypeListOptions,
) ([]*schema.VehicleTypeRow, error) {
	var sts []*schema.VehicleTypeRow

	sqSelect, err := options.Select(s.db, query.VehicleTypeTableAlias)
	if err != nil {
		return nil, fmt.Errorf("items.VehicleTypes: Select: %w", err)
	}

	aliasTable := goqu.T(query.VehicleTypeTableAlias)

	err = sqSelect.
		Select(
			aliasTable.Col(schema.VehicleTypeTableIDColName),
			aliasTable.Col(schema.VehicleTypeTableCatnameColName),
			aliasTable.Col(schema.VehicleTypeTableNameRpColName),
		).
		Order(aliasTable.Col(schema.VehicleTypeTablePositionColName).Asc()).
		ScanStructsContext(ctx, &sts)
	if err != nil {
		return nil, fmt.Errorf("items.VehicleTypes: scan rows: %w", err)
	}

	return sts, nil
}

// VehicleTypesByParentIDs loads immediate children in the same order as VehicleTypes.
func (s *Repository) VehicleTypesByParentIDs(
	ctx context.Context, parentIDs []int64, options query.VehicleTypeListOptions,
) (map[int64][]*schema.VehicleTypeRow, error) {
	result := make(map[int64][]*schema.VehicleTypeRow)
	if len(parentIDs) == 0 {
		return result, nil
	}

	options.ParentIDs = parentIDs

	sqSelect, err := options.Select(s.db, query.VehicleTypeTableAlias)
	if err != nil {
		return nil, fmt.Errorf("items.VehicleTypesByParentIDs: Select: %w", err)
	}

	aliasTable := goqu.T(query.VehicleTypeTableAlias)

	var rows []struct {
		schema.VehicleTypeRow

		ParentID int64 `db:"parent_id"`
	}

	err = sqSelect.Select(
		aliasTable.Col(schema.VehicleTypeTableIDColName),
		aliasTable.Col(schema.VehicleTypeTableCatnameColName),
		aliasTable.Col(schema.VehicleTypeTableNameRpColName),
		aliasTable.Col(schema.VehicleTypeTableParentIDColName),
	).Order(aliasTable.Col(schema.VehicleTypeTablePositionColName).Asc()).ScanStructsContext(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("items.VehicleTypesByParentIDs: scan rows: %w", err)
	}

	for _, row := range rows {
		child := row.VehicleTypeRow
		result[row.ParentID] = append(result[row.ParentID], &child)
	}

	return result, nil
}

func (s *Repository) VehicleTypeIDs(
	ctx context.Context,
	vehicleID int64,
	inherited bool,
) ([]int64, error) {
	sqSelect := s.db.Select(schema.ItemVehicleTypeTableVehicleTypeIDCol).
		From(schema.ItemVehicleTypeTable).
		Where(schema.ItemVehicleTypeTableItemIDCol.Eq(vehicleID))

	if inherited {
		sqSelect = sqSelect.Where(schema.ItemVehicleTypeTableInheritedCol.IsTrue())
	} else {
		sqSelect = sqSelect.Where(schema.ItemVehicleTypeTableInheritedCol.IsFalse())
	}

	var res []int64

	err := sqSelect.ScanValsContext(ctx, &res)

	return res, errutil.Wrap(err, "items.VehicleTypeIDs: scan rows")
}

func (s *Repository) SetItemLocation(ctx context.Context, itemID int64, point *geom.Point) error {
	if point == nil {
		_, err := s.db.Delete(schema.ItemPointTable).
			Where(schema.ItemPointTableItemIDCol.Eq(itemID)).
			Executor().ExecContext(ctx)

		return errutil.Wrap(err, "items.SetItemLocation: execute statement")
	}

	wktPoint, err := wkt.Marshal(point)
	if err != nil {
		return fmt.Errorf("items.SetItemLocation: marshal: %w", err)
	}

	_, err = s.db.Insert(schema.ItemPointTable).Rows(goqu.Record{
		schema.ItemPointTableItemIDColName: itemID,
		schema.ItemPointTablePointColName:  goqu.Func("ST_GeogFromText", wktPoint),
	}).OnConflict(goqu.DoUpdate(
		schema.ItemPointTableItemIDColName,
		goqu.Record{
			schema.ItemPointTablePointColName: schema.Excluded(schema.ItemPointTablePointColName),
		},
	)).Executor().ExecContext(ctx)

	return errutil.Wrap(err, "items.SetItemLocation: execute statement")
}

func (s *Repository) ItemLocation(ctx context.Context, itemID int64) (schema.NullPoint, error) {
	var res schema.NullPoint

	success, err := s.db.Select(schema.ItemPointTablePointCol).
		From(schema.ItemPointTable).
		Where(schema.ItemPointTableItemIDCol.Eq(itemID)).
		ScanValContext(ctx, &res)
	if err != nil {
		return res, fmt.Errorf("items.ItemLocation: scan result: %w", err)
	}

	if !success {
		return res, ErrItemNotFound
	}

	return res, nil
}

func (s *Repository) Brands(ctx context.Context, lang string) ([]*BrandsListLine, error) {
	options := query.ItemListOptions{
		Language:   lang,
		TypeID:     []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDBrand},
		SortByName: true,
	}

	rows, _, err := s.List(ctx, &options, &ItemFields{
		NameOnly:              true,
		DescendantsCount:      true,
		NewDescendantsCount:   true,
		AcceptedPicturesCount: true,
	}, OrderByNone, false)
	if err != nil {
		return nil, err
	}

	result := make(map[BrandsListCategory]map[string][]*BrandsListItem)

	for _, row := range rows {
		char, line := brandInitial(row)

		if _, ok := result[line]; !ok {
			result[line] = make(map[string][]*BrandsListItem)
		}

		if _, ok := result[line][char]; !ok {
			result[line][char] = make([]*BrandsListItem, 0)
		}

		catname := ""
		if row.Catname.Valid {
			catname = row.Catname.String
		}

		result[line][char] = append(result[line][char], &BrandsListItem{
			ID:                    row.ID,
			Name:                  row.NameOnly,
			Catname:               catname,
			AcceptedPicturesCount: row.AcceptedPicturesCount,
			NewItemsCount:         row.NewDescendantsCount,
			ItemsCount:            row.DescendantsCount,
		})
	}

	resultArray := make([]*BrandsListLine, 0)

	for category, line := range result {
		charsArray := make([]*BrandsListCharacter, 0)

		for char, list := range line {
			id := ""
			if len(char) > 0 {
				id = strconv.Itoa(int([]rune(char)[0]))
			}

			charsArray = append(charsArray, &BrandsListCharacter{
				ID:        id,
				Character: char,
				Items:     list,
			})
		}

		slices.SortFunc(charsArray, func(i, j *BrandsListCharacter) int {
			return cmp.Compare(i.Character, j.Character)
		})

		resultArray = append(resultArray, &BrandsListLine{
			Category:   category,
			Characters: charsArray,
		})
	}

	slices.SortFunc(resultArray, func(i, j *BrandsListLine) int {
		return cmp.Compare(i.Category, j.Category)
	})

	return resultArray, nil
}

func brandInitial(row *Item) (string, BrandsListCategory) {
	name := row.NameOnly

	char := ""
	if len(name) > 0 {
		char = string([]rune(name)[0:1])
	}

	if NumberRegexp.MatchString(char) {
		return char, BrandsListCategoryNumber
	}

	if CyrillicRegexp.MatchString(char) {
		return strings.ToUpper(char), BrandsListCategoryCyrillic
	}

	isHan := HanRegexp.MatchString(char)

	char = unidecode.Unidecode(char)
	if len(char) > 1 {
		char = char[:1]
	}

	line := BrandsListCategoryDefault
	if isHan || LatinRegexp.MatchString(char) {
		line = BrandsListCategoryLatin
	}

	char = strings.ToUpper(char)

	return char, line
}

// ItemsFirstChars returns the sorted, deduplicated set of first characters (uppercased) of
// the NameOnly (locale-priority resolved name, with fallback) of every item matching options.
func (s *Repository) ItemsFirstChars(ctx context.Context, options *query.ItemListOptions) ([]string, error) {
	options = options.Clone()
	options.Language = NormalizeCacheLanguage(options.Language)

	selection, err := options.Select(s.db, query.ItemAlias)
	if err != nil {
		return nil, fmt.Errorf("select items for alphabet: %w", err)
	}

	name := goqu.T(itemLanguageCacheJoinAlias(query.ItemAlias)).Col(schema.ItemLanguageCacheTableNameColName)

	var chars []string

	err = LeftJoinItemLanguageCache(selection, query.ItemAlias, options.Language).
		Select(query.NameInitial(name).As("initial")).Distinct().
		Where(name.Neq("")).Order(goqu.C("initial").Asc()).ScanValsContext(ctx, &chars)

	return chars, errutil.Wrap(err, "load item initials")
}

func (s *Repository) RefreshItemParentAllAuto(ctx context.Context) error {
	logging.Infof("RefreshItemParentAllAuto()")

	itemParentRows, _, err := s.ItemParents(ctx, &query.ItemParentListOptions{
		NotManualCatname: true,
	}, ItemParentFields{}, ItemParentOrderByNone)
	if err != nil {
		return err
	}

	for _, itemParentRow := range itemParentRows {
		_, err = s.refreshAuto(ctx, itemParentRow.ParentID, itemParentRow.ItemID)
		if err != nil {
			return err
		}
	}

	return nil
}

func (s *Repository) Names(ctx context.Context, id int64) (map[string]string, error) {
	var sts []struct {
		Language string `db:"language"`
		Name     string `db:"name"`
	}

	err := s.db.Select(schema.ItemLanguageTableLanguageCol, schema.ItemLanguageTableNameCol).
		From(schema.ItemLanguageTable).
		Where(
			schema.ItemLanguageTableItemIDCol.Eq(id),
			schema.Length(schema.ItemLanguageTableNameCol).Gt(0),
		).
		ScanStructsContext(ctx, &sts)
	if err != nil {
		return nil, fmt.Errorf("items.Names: scan rows: %w", err)
	}

	res := make(map[string]string, 0)

	for _, st := range sts {
		res[st.Language] = st.Name
	}

	return res, nil
}

type DesignInfo struct {
	Name  string
	Route []string
}

func (s *Repository) DesignInfo(ctx context.Context, id int64, lang string) (*DesignInfo, error) {
	row := struct {
		Name             string `db:"name"`
		Catname          string `db:"catname"`
		BrandItemCatname string `db:"brand_item_catname"`
	}{}

	nameColumn := NameOnlyColumn{
		DB: s.db,
	}

	expr, err := nameColumn.SelectExpr(schema.ItemTableName, lang)
	if err != nil {
		return nil, err
	}

	sqSelect := LeftJoinItemLanguageCache(
		s.db.Select(
			schema.ItemTableCatnameCol,
			expr.As(itemNameAlias),
			schema.ItemParentTableCatnameCol.As("brand_item_catname"),
		).
			From(schema.ItemTable),
		schema.ItemTableName,
		lang,
	).
		Join(schema.ItemParentTable, goqu.On(schema.ItemTableIDCol.Eq(schema.ItemParentTableParentIDCol))).
		Join(schema.ItemParentCacheTable, goqu.On(
			schema.ItemParentTableItemIDCol.Eq(schema.ItemParentCacheTableParentIDCol),
		)).
		Where(
			schema.ItemTableItemTypeIDCol.Eq(schema.ItemTableItemTypeIDBrand),
			schema.ItemParentCacheTableItemIDCol.Eq(id),
		).
		Order(schema.ItemParentCacheTableDiffCol.Asc()).
		Limit(1)

	success, err := sqSelect.Where(schema.ItemParentTableTypeCol.Eq(schema.ItemParentTypeDesign)).
		ScanStructContext(ctx, &row)
	if err != nil {
		return nil, fmt.Errorf("items.DesignInfo: scan result: %w", err)
	}

	if success {
		return &DesignInfo{
			Name:  row.Name,
			Route: frontend.BrandItemRoute(row.Catname, row.BrandItemCatname),
		}, nil
	}

	success, err = sqSelect.Where(schema.ItemParentCacheTableDesignCol.IsTrue()).
		ScanStructContext(ctx, &row)
	if err != nil {
		return nil, fmt.Errorf("items.DesignInfo: scan result: %w", err)
	}

	if success {
		return &DesignInfo{
			Name:  row.Name,
			Route: frontend.BrandItemRoute(row.Catname, row.BrandItemCatname),
		}, nil
	}

	return nil, nil //nolint:nilnil // The item has no design information.
}

func (s *Repository) SpecsRoute(ctx context.Context, id int64) ([]string, error) {
	cataloguePaths, err := s.CataloguePath(ctx, id, CataloguePathOptions{
		ToBrand:      true,
		BreakOnFirst: true,
	})
	if err != nil {
		return nil, err
	}

	for _, path := range cataloguePaths {
		return frontend.BrandItemPathSpecificationsRoute(
			path.BrandCatname,
			path.CarCatname,
			path.Path,
		), nil
	}

	return nil, nil
}

func (s *Repository) CataloguePath(
	ctx context.Context, id int64, options CataloguePathOptions,
) ([]CataloguePathResult, error) {
	paths, err := s.CataloguePaths(ctx, id, options)
	if err != nil {
		return nil, err
	}

	return paths, nil
}

func (s *Repository) CataloguePaths(
	ctx context.Context, id int64, options CataloguePathOptions,
) ([]CataloguePathResult, error) {
	if id <= 0 {
		return nil, errUnexpectedID
	}

	breakOnFirst := options.BreakOnFirst
	stockFirst := options.StockFirst

	result, err := s.directCataloguePaths(ctx, id, options)
	if err != nil || (breakOnFirst && len(result) > 0) {
		return result, err
	}

	parentRows, _, err := s.ItemParents(ctx, &query.ItemParentListOptions{
		ItemID: id,
	}, ItemParentFields{}, ItemParentOrderByStockFirst)
	if err != nil {
		return nil, err
	}

	for _, parentRow := range parentRows {
		paths, err := s.CataloguePaths(ctx, parentRow.ParentID, options)
		if err != nil {
			return nil, err
		}

		result = appendParentPaths(result, parentRow, paths)

		if stockFirst {
			slices.SortFunc(result, compareStock)
		}

		if breakOnFirst && len(result) > 0 {
			result = []CataloguePathResult{result[0]} // truncate to first
			if !stockFirst || result[0].Stock {
				return result, nil
			}
		}
	}

	return result, nil
}

func compareStock(left, right CataloguePathResult) int {
	if left.Stock == right.Stock {
		return 0
	}

	if left.Stock {
		return -1
	}

	return 1
}

func appendParentPaths(
	result []CataloguePathResult,
	parentRow *ItemParent,
	paths []CataloguePathResult,
) []CataloguePathResult {
	for _, path := range paths {
		switch path.Type {
		case CataloguePathResultTypeBrand:
			result = append(result, CataloguePathResult{
				Type:         CataloguePathResultTypeBrandItem,
				BrandCatname: path.BrandCatname,
				CarCatname:   parentRow.Catname,
				Path:         []string{},
				Stock:        parentRow.Type == schema.ItemParentTypeDefault,
			})

		case CataloguePathResultTypeBrandItem:
			isStock := path.Stock && (parentRow.Type == schema.ItemParentTypeDefault)
			result = append(result, CataloguePathResult{
				Type:         path.Type,
				BrandCatname: path.BrandCatname,
				CarCatname:   path.CarCatname,
				Path:         append(slices.Clip(path.Path), parentRow.Catname),
				Stock:        isStock,
			})
		default:
		}
	}

	return result
}

type ChildCount struct {
	Type  schema.ItemParentType `db:"type"`
	Count int32                 `db:"count"`
}

func (s *Repository) ChildsCounts(ctx context.Context, id int64) ([]ChildCount, error) {
	res := make([]ChildCount, 0)

	err := s.db.Select(schema.ItemParentTableTypeCol, goqu.COUNT(goqu.Star()).As(schema.CountAlias)).
		From(schema.ItemParentTable).
		Where(schema.ItemParentTableParentIDCol.Eq(id)).
		GroupBy(schema.ItemParentTableTypeCol).ScanStructsContext(ctx, &res)

	return res, errutil.Wrap(err, "items.ChildsCounts: scan rows")
}

func (s *Repository) ItemParentCacheSelect(
	options *query.ItemParentCacheListOptions,
) (*goqu.SelectDataset, error) {
	alias := query.ItemParentCacheAlias
	aliasTable := goqu.T(alias)

	sqSelect, err := options.Select(s.db, alias)
	if err != nil {
		return nil, fmt.Errorf("items.ItemParentCacheSelect: Select: %w", err)
	}

	return sqSelect.Select(
		aliasTable.Col(schema.ItemParentCacheTableItemIDColName),
		aliasTable.Col(schema.ItemParentCacheTableParentIDColName),
	), nil
}

func (s *Repository) ItemParentCaches(
	ctx context.Context, options *query.ItemParentCacheListOptions,
) ([]*schema.ItemParentCacheRow, error) {
	var rows []*schema.ItemParentCacheRow

	sqSelect, err := s.ItemParentCacheSelect(options)
	if err != nil {
		return nil, err
	}

	err = sqSelect.ScanStructsContext(ctx, &rows)

	return rows, errutil.Wrap(err, "items.ItemParentCaches: scan rows")
}

func (s *Repository) LinksSelect(options *query.LinkListOptions) (*goqu.SelectDataset, error) {
	aliasTable := goqu.T(query.LinkAlias)

	sqSelect, err := options.Select(s.db, query.LinkAlias)
	if err != nil {
		return nil, fmt.Errorf("items.LinksSelect: Select: %w", err)
	}

	sqSelect = sqSelect.Select(
		aliasTable.Col(
			schema.ItemLinkTableIDColName,
		),
		aliasTable.Col(schema.ItemLinkTableNameColName),
		aliasTable.Col(
			schema.ItemLinkTableURLColName,
		),
		aliasTable.Col(schema.ItemLinkTableTypeColName),
		aliasTable.Col(schema.ItemLinkTableItemIDColName),
	)

	if !options.IsIDUnique() {
		sqSelect = sqSelect.GroupBy(aliasTable.Col(schema.ItemLinkTableIDColName))
	}

	return sqSelect, nil
}

func (s *Repository) LinksCount(
	ctx context.Context,
	options *query.LinkListOptions,
) (int32, error) {
	var count int

	sqSelect, err := options.CountSelect(s.db, query.LinkAlias)
	if err != nil {
		return 0, fmt.Errorf("items.LinksCount: CountSelect: %w", err)
	}

	success, err := sqSelect.Executor().ScanValContext(ctx, &count)
	if err != nil {
		return 0, fmt.Errorf("items.LinksCount: scan result: %w", err)
	}

	if !success {
		return 0, sql.ErrNoRows
	}

	result, err := util.Count32(int64(count))

	return result, errutil.Wrap(err, "items.LinksCount: Count32")
}

func (s *Repository) Links(
	ctx context.Context,
	options *query.LinkListOptions,
) ([]*schema.LinkRow, error) {
	var rows []*schema.LinkRow

	sqSelect, err := s.LinksSelect(options)
	if err != nil {
		return nil, err
	}

	err = sqSelect.Order(goqu.T(query.LinkAlias).Col(schema.ItemLinkTableIDColName).Asc()).
		Executor().
		ScanStructsContext(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("items.Links: scan rows: %w", err)
	}

	return rows, nil
}

func (s *Repository) Link(
	ctx context.Context,
	options *query.LinkListOptions,
) (*schema.LinkRow, error) {
	var row schema.LinkRow

	sqSelect, err := s.LinksSelect(options)
	if err != nil {
		return nil, err
	}

	success, err := sqSelect.Limit(1).Executor().ScanStructContext(ctx, &row)
	if err != nil {
		return nil, fmt.Errorf("items.Link: scan result: %w", err)
	}

	if !success {
		return nil, sql.ErrNoRows
	}

	return &row, nil
}

func (s *Repository) HasFullText(ctx context.Context, itemID int64) (bool, error) {
	var res bool

	success, err := s.db.Select(goqu.V(true)).
		From(schema.ItemLanguageTable).
		Join(schema.TextstorageTextTable, goqu.On(
			schema.ItemLanguageTableFullTextIDCol.Eq(schema.TextstorageTextTableIDCol)),
		).
		Where(
			schema.ItemLanguageTableItemIDCol.Eq(itemID),
			goqu.L(positiveValueSQL, schema.Length(schema.TextstorageTextTableTextCol)),
		).ScanValContext(ctx, &res)

	return success && res, errutil.Wrap(err, "items.HasFullText: scan result")
}

func (s *Repository) ChildItemsID(ctx context.Context, itemID int64) ([]int64, error) {
	var res []int64

	err := s.db.Select(schema.ItemParentTableItemIDCol).
		From(schema.ItemParentTable).
		Where(schema.ItemParentTableParentIDCol.Eq(itemID)).
		ScanValsContext(ctx, &res)

	return res, errutil.Wrap(err, "items.ChildItemsID: scan rows")
}

func (s *Repository) AncestorsID(
	ctx context.Context, itemID int64, itemTypes []schema.ItemTableItemTypeID,
) ([]int64, error) {
	var res []int64

	err := s.db.Select(schema.ItemParentCacheTableParentIDCol).
		From(schema.ItemParentCacheTable).
		Join(schema.ItemTable, goqu.On(schema.ItemParentCacheTableParentIDCol.Eq(schema.ItemTableIDCol))).
		Where(
			schema.ItemParentCacheTableItemIDCol.Eq(itemID),
			schema.ItemParentCacheTableItemIDCol.Neq(schema.ItemParentCacheTableParentIDCol),
			schema.ItemTableItemTypeIDCol.In(itemTypes),
		).
		Order(schema.ItemParentCacheTableDiffCol.Desc()).
		ScanValsContext(ctx, &res)

	return res, errutil.Wrap(err, "items.AncestorsID: scan rows")
}

func (s *Repository) RelatedCarGroups(
	ctx context.Context,
	itemID int64,
) (map[int64][]int64, error) {
	carIDs, err := s.ChildItemsID(ctx, itemID)
	if err != nil {
		return nil, err
	}

	ancestors, err := s.relatedCarAncestors(ctx, carIDs)
	if err != nil {
		return nil, err
	}

	groups := groupVehicles(carIDs, ancestors, 0)

	result := make(map[int64][]int64, len(groups))
	for _, group := range groups {
		result[group.representative()] = group.members
	}

	return result, nil
}

func (s *Repository) EngineVehiclesGroups(
	ctx context.Context, engineID int64, groupJoinLimit int,
) ([]int64, error) {
	groups, err := s.EngineVehiclesGroupsBatch(ctx, []int64{engineID}, groupJoinLimit)
	if err != nil {
		return nil, err
	}

	return groups[engineID], nil
}

func fractionToMonth(fraction sql.NullString) time.Month {
	if !fraction.Valid {
		return fractionDefaultMonth
	}

	switch fraction.String {
	case "¼":
		return fractionDefaultMonth + fractionQuarterMonths
	case "½":
		return fractionDefaultMonth + fractionTwoQuarterMonths
	case "¾":
		return fractionDefaultMonth + fractionThreeQuarterMonths
	}

	return fractionDefaultMonth
}

func (s *Repository) RebuildItemOrderCache(ctx context.Context) error {
	logging.Infoln("RebuildItemOrderCache()")

	const batchSize = 100

	for page := 1; ; page++ {
		list, pages, err := s.List(ctx, &query.ItemListOptions{
			Limit: batchSize,
			Page:  uint32(page),
		}, nil, OrderByIDAsc, true)
		if err != nil {
			return err
		}

		for _, i := range list {
			logging.Infof("UpdateOrderCache(%d)", i.ID)

			_, err = s.UpdateOrderCache(ctx, i.ID)
			if err != nil {
				return err
			}
		}

		if page >= int(pages.PageCount) {
			break
		}
	}

	return nil
}

func (s *Repository) UpdateOrderCache(ctx context.Context, itemID int64) (bool, error) {
	var row schema.ItemRow

	success, err := s.db.Select(
		schema.ItemTableBeginYearCol, schema.ItemTableBeginMonthCol,
		schema.ItemTableBeginModelYearCol, schema.ItemTableBeginModelYearFractionCol,
		schema.ItemTableEndYearCol, schema.ItemTableEndMonthCol,
		schema.ItemTableEndModelYearCol, schema.ItemTableEndModelYearFractionCol,
	).
		From(schema.ItemTable).
		Where(schema.ItemTableIDCol.Eq(itemID)).
		ScanStructContext(ctx, &row)
	if err != nil {
		return false, fmt.Errorf("items.UpdateOrderCache: scan result: %w", err)
	}

	if !success {
		return false, nil
	}

	begin := orderBeginDate(row)

	end := orderEndDate(row, begin)

	// normalize
	begin = begin.AddDays(0)
	end = end.AddDays(0)

	_, err = s.db.Update(schema.ItemTable).Set(goqu.Record{
		schema.ItemTableBeginOrderCacheColName: begin.String(),
		schema.ItemTableEndOrderCacheColName:   end.String(),
	}).Where(schema.ItemTableIDCol.Eq(itemID)).Executor().ExecContext(ctx)

	return true, errutil.Wrap(err, "items.UpdateOrderCache: execute statement")
}

func orderEndDate(row schema.ItemRow, begin civil.Date) civil.Date {
	end := civil.Date{
		Day: 1,
	}

	switch {
	case row.EndYear.Valid && row.EndYear.Int32 > 0:
		end.Year = int(row.EndYear.Int32)
		end.Month = time.December

		if row.EndMonth.Valid && row.EndMonth.Int16 > 0 {
			end.Month = time.Month(row.EndMonth.Int16)
		}

		end = end.AddMonths(1).AddDays(-1)
	case row.EndModelYear.Valid && row.EndModelYear.Int32 > 0:
		end.Year = int(row.EndModelYear.Int32)
		end.Month = fractionToMonth(row.EndModelYearFraction) - 1

		if row.EndMonth.Valid && row.EndMonth.Int16 > 0 {
			end.Month = time.Month(row.EndMonth.Int16)
		}

		end = end.AddMonths(1).AddDays(-1)
	default:
		end = begin
	}

	return end
}

func orderBeginDate(row schema.ItemRow) civil.Date {
	begin := civil.Date{
		Day: 1,
	}

	switch {
	case row.BeginYear.Valid && row.BeginYear.Int32 > 0:
		begin.Year = int(row.BeginYear.Int32)
		begin.Month = time.January

		if row.BeginMonth.Valid && row.BeginMonth.Int16 > 0 {
			begin.Month = time.Month(row.BeginMonth.Int16)
		}
	case row.BeginModelYear.Valid && row.BeginModelYear.Int32 > 0:
		begin.Year = int(row.BeginModelYear.Int32) - 1
		begin.Month = fractionToMonth(row.BeginModelYearFraction)
	default:
		begin.Year = 2100
		begin.Month = time.January
	}

	return begin
}

func (s *Repository) VehicleFirstCharacters(ctx context.Context) ([]string, error) {
	var res []string

	err := s.db.Select(query.NameInitial(schema.ItemLanguageTableNameCol).As("char")).
		Distinct().
		From(schema.ItemLanguageTable).
		Join(schema.ItemTable, goqu.On(schema.ItemTableIDCol.Eq(schema.ItemLanguageTableItemIDCol))).
		Where(schema.ItemTableItemTypeIDCol.Eq(schema.ItemTableItemTypeIDVehicle),
			schema.ItemLanguageTableNameCol.IsNotNull(),
			schema.ItemLanguageTableNameCol.Neq(""),
		).
		Order(goqu.C("char").Asc()).
		ScanValsContext(ctx, &res)

	return res, errutil.Wrap(err, "items.VehicleFirstCharacters: scan rows")
}

func (s *Repository) CreateItem(
	ctx context.Context,
	row schema.ItemRow,
	name string,
	userID int64,
) (int64, error) {
	var id int64

	err := s.WithEdit(ctx, 0, nil, func(edit *Edit) error {
		var err error

		id, err = edit.CreateItem(ctx, row, name, userID)

		return err
	})
	if err != nil {
		return 0, err
	}

	return id, nil
}

// DeletePersonItemTx permanently removes a person item, as the last step of the GDPR SuppressAuthor
// flow (items-grpc.go): by that point every AUTHOR picture_item link and author-suggestion for it
// is already gone, and keeping the item row itself around - still fully catalogued, still
// findable by name in person-search - is exactly what lets a moderator who doesn't know about the
// case relink it as an author again.
//
// Most of item's referencing tables have ON DELETE CASCADE (item_language,
// item_language_cache, item_parent_cache, item_point, item_vehicle_type, log_event_item, of_day,
// picture_author_suggestion, telegram_brand, user_item_subscribe) and are cleared automatically
// by the final DELETE. log_event_item cascading is deliberate: it severs the item link but leaves
// the log_event row itself (the audit message text) alone - that is history, not data about the
// now-deleted item. The rest have no cascade and are cleared explicitly first, in a transaction
// with the final delete so this never leaves a half-cleared item behind.
//
// Refuses anything but a Person: the object graph a vehicle/brand/museum/etc. sits in (deep
// item_parent hierarchies, specs, logos, ...) is not something this cleanup is scoped for.
func DeletePersonItemTx(ctx context.Context, tx *goqu.TxDatabase, itemID int64) error {
	var itemTypeID schema.ItemTableItemTypeID

	found, err := tx.Select(schema.ItemTableItemTypeIDCol).
		From(schema.ItemTable).
		Where(schema.ItemTableIDCol.Eq(itemID)).
		ScanValContext(ctx, &itemTypeID)
	if err != nil {
		return fmt.Errorf("items.DeletePersonItem: scan result: %w", err)
	}

	if !found {
		return ErrItemNotFound
	}

	if itemTypeID != schema.ItemTableItemTypeIDPerson {
		return fmt.Errorf("%w: %d", errNotAPerson, itemID)
	}

	noActionDeletes := []struct {
		cond  goqu.Expression
		table exp.IdentifierExpression
	}{
		{table: schema.AttrsUserValuesTable, cond: schema.AttrsUserValuesTableItemIDCol.Eq(itemID)},
		{table: schema.AttrsUserValuesFloatTable, cond: schema.AttrsUserValuesFloatTableItemIDCol.Eq(itemID)},
		{table: schema.AttrsUserValuesIntTable, cond: schema.AttrsUserValuesIntTableItemIDCol.Eq(itemID)},
		{table: schema.AttrsUserValuesListTable, cond: schema.AttrsUserValuesListTableItemIDCol.Eq(itemID)},
		{table: schema.AttrsUserValuesStringTable, cond: schema.AttrsUserValuesStringTableItemIDCol.Eq(itemID)},
		{table: schema.AttrsValuesTable, cond: schema.AttrsValuesTableItemIDCol.Eq(itemID)},
		{table: schema.AttrsValuesFloatTable, cond: schema.AttrsValuesFloatTableItemIDCol.Eq(itemID)},
		{table: schema.AttrsValuesIntTable, cond: schema.AttrsValuesIntTableItemIDCol.Eq(itemID)},
		{table: schema.AttrsValuesListTable, cond: schema.AttrsValuesListTableItemIDCol.Eq(itemID)},
		{table: schema.AttrsValuesStringTable, cond: schema.AttrsValuesStringTableItemIDCol.Eq(itemID)},
		{table: schema.BrandAliasTable, cond: schema.BrandAliasTableItemIDCol.Eq(itemID)},
		{table: schema.ItemLinkTable, cond: schema.ItemLinkTableItemIDCol.Eq(itemID)},
		{table: schema.PictureItemTable, cond: schema.PictureItemTableItemIDCol.Eq(itemID)},
		{
			table: schema.ItemParentTable,
			cond: goqu.Or(
				schema.ItemParentTableItemIDCol.Eq(itemID),
				schema.ItemParentTableParentIDCol.Eq(itemID),
			),
		},
		{
			table: schema.ItemParentLanguageTable,
			cond: goqu.Or(
				schema.ItemParentLanguageTableItemIDCol.Eq(itemID),
				schema.ItemParentLanguageTableParentIDCol.Eq(itemID),
			),
		},
	}

	for _, d := range noActionDeletes {
		if _, err := tx.Delete(d.table).Where(d.cond).Executor().ExecContext(ctx); err != nil {
			return fmt.Errorf("items.DeletePersonItem: execute statement: %w", err)
		}
	}

	// Self-referencing FK: a person should never legitimately be another item's engine, but
	// clear it defensively rather than let an unexpected row block the delete below.
	_, err = tx.Update(schema.ItemTable).
		Set(goqu.Record{schema.ItemTableEngineItemIDColName: nil}).
		Where(schema.ItemTableEngineItemIDCol.Eq(itemID)).
		Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("items.DeletePersonItem: execute statement: %w", err)
	}

	_, err = tx.Delete(schema.ItemTable).Where(schema.ItemTableIDCol.Eq(itemID)).Executor().ExecContext(ctx)

	return errutil.Wrap(err, "items.DeletePersonItem: execute statement")
}

func (s *Repository) SpecExists(ctx context.Context, specID int32) (bool, error) {
	var exists bool

	success, err := s.db.Select(goqu.V(true)).
		From(schema.SpecTable).
		Where(schema.SpecTableIDCol.Eq(specID)).
		ScanValContext(ctx, &exists)

	return success && exists, errutil.Wrap(err, "items.SpecExists: scan result")
}

func (s *Repository) UpdateItem(
	ctx context.Context,
	row schema.ItemRow,
	name string,
	mask []string,
	userID int64,
) error {
	return s.WithEdit(ctx, row.ID, nil, func(edit *Edit) error { return edit.UpdateItem(ctx, row, name, mask, userID) })
}

func (s *Repository) Spec(ctx context.Context, id int32) (*schema.SpecRow, error) {
	var st schema.SpecRow

	success, err := s.db.Select(schema.SpecTableIDCol, schema.SpecTableNameCol, schema.SpecTableShortNameCol).
		From(schema.SpecTable).
		Where(schema.SpecTableIDCol.Eq(id)).
		ScanStructContext(ctx, &st)
	if err != nil {
		return nil, fmt.Errorf("items.Spec: scan result: %w", err)
	}

	if !success {
		return nil, ErrItemNotFound
	}

	return &st, nil
}

func (s *Repository) SetItemLogo(ctx context.Context, itemID, userID int64, file io.ReadSeeker) error {
	if itemID <= 0 {
		return ErrItemNotFound
	}

	item, err := s.Item(ctx, &query.ItemListOptions{
		ItemID: itemID,
		TypeID: []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDBrand},
	}, nil)
	if err != nil {
		return err
	}

	replacement := storage.Replacement{
		Table:  schema.ItemTable,
		Column: schema.ItemTableLogoIDColName,
		Owner: goqu.And(
			schema.ItemTableIDCol.Eq(item.ID),
			schema.ItemTableItemTypeIDCol.Eq(schema.ItemTableItemTypeIDBrand),
		),
		NotFound: ErrItemNotFound,
	}

	_, err = s.imageStorage.AddImageFromReader(
		ctx,
		file,
		"brand",
		storage.GenerateOptions{
			Pattern: item.Catname.String,
			Attach: func(ctx context.Context, tx *goqu.TxDatabase, id int) (string, error) {
				pattern, err := replacement.Attach(ctx, tx, id)
				if err != nil {
					return "", fmt.Errorf("attach logo: %w", err)
				}

				err = audit.AddTx(
					ctx,
					tx,
					audit.Event{UserID: userID, Message: "Закачен логотип", Items: []int64{itemID}},
				)

				return pattern, errutil.Wrap(err, "record logo change")
			},
		},
	)
	if err != nil {
		return fmt.Errorf("save brand logo: %w", err)
	}

	if err := replacement.Cleanup(ctx, s.imageStorage); err != nil {
		logging.Errorf("clean up replaced logo for item %d: %s", itemID, err)
	}

	return nil
}

func (s *Repository) columnsByFields(fields *ItemFields, aggregateDescendantPictures bool) map[string]Column {
	columns := map[string]Column{
		schema.ItemTableIDColName:               s.idColumn,
		schema.ItemTableCatnameColName:          s.catnameColumn,
		schema.ItemTableEngineItemIDColName:     s.engineItemIDColumn,
		schema.ItemTableEngineInheritColName:    s.engineInheritColumn,
		schema.ItemTableItemTypeIDColName:       s.itemTypeIDColumn,
		schema.ItemTableIsConceptColName:        s.isConceptColumn,
		schema.ItemTableIsConceptInheritColName: s.isConceptInheritColumn,
		schema.ItemTableSpecIDColName:           s.specIDColumn,
		schema.ItemTableSpecInheritColName:      s.specInheritColumn,
		schema.ItemTableIsGroupColName:          s.isGroupColumn,
		schema.ItemTableProducedColName:         s.producedColumn,
		schema.ItemTableProducedExactlyColName:  s.producedExactlyColumn,
		schema.ItemTableLogoIDColName:           s.logoColumn,
	}

	if fields == nil {
		return columns
	}

	if fields.FullName || fields.Meta {
		columns[schema.ItemTableFullNameColName] = s.fullNameColumn
	}

	if fields.Logo {
		columns[schema.ItemTableLogoIDColName] = s.logoColumn
	}

	s.addNameColumns(fields, columns)

	if fields.Description {
		columns[colDescription] = s.descriptionColumn
	}

	if fields.FullText {
		columns[colFullText] = s.fullTextColumn
	}

	if fields.NameOnly || fields.NameText || fields.NameHTML || fields.Meta {
		columns[colNameOnly] = s.nameOnlyColumn
	}

	if fields.NameDefault {
		columns[colNameDefault] = s.nameDefaultColumn
	}

	s.addHierarchyColumns(fields, columns)

	if fields.MostsActive {
		columns[colMostsActive] = s.mostsActiveColumn
	}

	s.addPictureColumns(fields, aggregateDescendantPictures, columns)

	if fields.HasChildSpecs {
		columns[colHasChildSpecs] = s.hasChildSpecsColumn
	}

	if fields.HasSpecs {
		columns[colHasSpecs] = s.hasSpecsColumn
	}

	return columns
}

func (s *Repository) isFieldsValid(
	options *query.ItemListOptions,
	fields *ItemFields,
	orderBy OrderBy,
) error {
	if fields == nil {
		return nil
	}

	if (fields.ChildItemsCount || fields.NewChildItemsCount) && options.ItemParentChild == nil {
		return fmt.Errorf(
			"%w: ChildItemsCount, NewChildItemsCount requires ItemParentChild",
			errFieldRequires,
		)
	}

	if fields.DescendantPicturesCount && (options.ItemParentCacheDescendant == nil ||
		options.ItemParentCacheDescendant.PictureItemsByItemID == nil) {
		return fmt.Errorf(
			"%w: DescendantPicturesCount requires ItemParentCacheDescendant.PictureItemsByItemID",
			errFieldRequires,
		)
	}

	if (fields.DescendantsParentsCount || fields.NewDescendantsParentsCount) &&
		(options.ItemParentCacheDescendant == nil || options.ItemParentCacheDescendant.ItemParentByItemID == nil) {
		return fmt.Errorf(
			"%w: (New)DescendantsParentsCount requires ItemParentCacheDescendant.ItemParentByItemID",
			errFieldRequires,
		)
	}

	if orderBy == OrderByAttrsUserValuesUpdateDate && options.AttrsUserValues == nil {
		return fmt.Errorf(
			"%w: OrderByAttrsUserValuesUpdateDate requires AttrsUserValues",
			errFieldRequires,
		)
	}

	return nil
}

func (s *Repository) orderBy(
	alias string,
	orderBy OrderBy,
	lang string,
) ([]exp.OrderedExpression, error) {
	type columnOrder struct {
		col Column
		asc bool
	}

	var columns []columnOrder

	switch orderBy {
	case OrderByDescendantsCount:
		columns = []columnOrder{{col: s.descendantsCountColumn, asc: false}}
	case OrderByDescendantsCountBrands:
		columns = []columnOrder{
			{col: &SimpleColumn{col: schema.ItemTablePositionColName}, asc: true},
			{col: s.descendantsCountColumn, asc: false},
		}
	case OrderByChildsCount:
		columns = []columnOrder{{col: s.childsCountColumn, asc: false}}
	case OrderByDescendantPicturesCount:
		columns = []columnOrder{{col: s.descendantPicturesCountColumn, asc: false}}
	case OrderByCreatedAt:
		columns = []columnOrder{{col: s.createdAtColumn, asc: false}, {col: s.idColumn, asc: false}}
	case OrderByName:
		columns = []columnOrder{
			{col: s.nameColumn, asc: true},
			{col: s.bodyColumn, asc: true},
			{col: s.specIDColumn, asc: true},
			{col: s.beginOrderCacheColumn, asc: true},
			{col: s.endOrderCacheColumn, asc: true},
		}
	case OrderByDescendantsParentsCount:
		columns = []columnOrder{{col: s.descendantsParentsCountColumn, asc: false}}
	case OrderByStarCount:
		columns = []columnOrder{{col: s.starCountColumn, asc: false}}
	case OrderByItemParentParentTimestamp:
		columns = []columnOrder{{col: s.itemParentParentTimestampColumn, asc: false}}
	case OrderByAge:
		columns = []columnOrder{
			{col: s.beginOrderCacheColumn, asc: true},
			{col: s.endOrderCacheColumn, asc: true},
			{col: s.nameColumn, asc: true},
			{col: s.bodyColumn, asc: true},
			{col: s.specIDColumn, asc: true},
		}
	case OrderByIDDesc:
		columns = []columnOrder{{col: s.idColumn, asc: false}}
	case OrderByIDAsc:
		columns = []columnOrder{{col: s.idColumn, asc: true}}
	case OrderByAttrsUserValuesUpdateDate:
		columns = []columnOrder{{col: s.attrsUserValuesUpdateDateColumn, asc: false}}
	case OrderByNone:
	}

	orderByExp := make([]exp.OrderedExpression, 0, len(columns))

	for _, column := range columns {
		expr, err := column.col.SelectExpr(alias, lang)
		if err != nil {
			return nil, fmt.Errorf("items.orderBy: SelectExpr: %w", err)
		}

		ordExpr := expr.Desc()
		if column.asc {
			ordExpr = expr.Asc()
		}

		orderByExp = append(orderByExp, ordExpr)
	}

	return orderByExp, nil
}

func (s *Repository) wrapperOrderBy(
	wrapperAlias, wrappedAlias string,
	orderBy OrderBy,
	lang string,
) ([]exp.OrderedExpression, []any, error) {
	wrapperAliasTable := goqu.T(wrapperAlias)
	wrappedAliasTable := goqu.T(wrappedAlias)

	switch orderBy {
	case OrderByDescendantsCount:
		col := wrappedAliasTable.Col(colDescendantsCount)

		return []exp.OrderedExpression{col.Desc()}, []any{col}, nil
	case OrderByDescendantsCountBrands:
		col := wrappedAliasTable.Col(colDescendantsCount)

		return []exp.OrderedExpression{
			wrapperAliasTable.Col(schema.ItemTablePositionColName).Asc(),
			col.Desc(),
		}, []any{col}, nil
	case OrderByChildsCount:
		col := wrappedAliasTable.Col(colChildsCount)

		return []exp.OrderedExpression{col.Desc()}, []any{col}, nil
	case OrderByDescendantPicturesCount:
		col := wrappedAliasTable.Col(colDescendantPicturesCount)

		return []exp.OrderedExpression{col.Desc()}, []any{col}, nil
	case OrderByCreatedAt:
		return []exp.OrderedExpression{
			wrapperAliasTable.Col(schema.ItemTableCreatedAtColName).Desc(),
			wrapperAliasTable.Col(schema.ItemTableIDColName).Desc(),
		}, []any{}, nil
	case OrderByName:
		nameExpr, err := (NameOnlyColumn{DB: s.db}).SelectExpr(wrapperAlias, lang)
		if err != nil {
			return nil, nil, err
		}

		return []exp.OrderedExpression{
			nameExpr.Asc(),
			wrapperAliasTable.Col(schema.ItemTableBodyColName).Asc(),
			wrapperAliasTable.Col(schema.ItemTableSpecIDColName).Asc(),
			wrapperAliasTable.Col(schema.ItemTableBeginOrderCacheColName).Asc(),
			wrapperAliasTable.Col(schema.ItemTableEndOrderCacheColName).Asc(),
		}, []any{}, nil
	case OrderByDescendantsParentsCount:
		col := wrappedAliasTable.Col(colDescendantsParentsCount)

		return []exp.OrderedExpression{col.Desc()}, []any{col}, nil
	case OrderByStarCount:
		col := wrappedAliasTable.Col(colStarCount)

		return []exp.OrderedExpression{col.Desc()}, []any{col}, nil
	case OrderByItemParentParentTimestamp:
		col := wrappedAliasTable.Col(colItemParentParentTimestamp)

		return []exp.OrderedExpression{col.Desc()}, []any{col}, nil
	case OrderByAge:
		nameExpr, err := (NameOnlyColumn{DB: s.db}).SelectExpr(wrapperAlias, lang)
		if err != nil {
			return nil, nil, err
		}

		return []exp.OrderedExpression{
			wrapperAliasTable.Col(schema.ItemTableBeginOrderCacheColName).Asc(),
			wrapperAliasTable.Col(schema.ItemTableEndOrderCacheColName).Asc(),
			nameExpr.Asc(),
			wrapperAliasTable.Col(schema.ItemTableBodyColName).Asc(),
			wrapperAliasTable.Col(schema.ItemTableSpecIDColName).Asc(),
		}, []any{}, nil
	case OrderByIDDesc:
		col := wrappedAliasTable.Col(schema.ItemTableIDColName)

		return []exp.OrderedExpression{col.Desc()}, []any{col}, nil
	case OrderByIDAsc:
		col := wrappedAliasTable.Col(schema.ItemTableIDColName)

		return []exp.OrderedExpression{col.Asc()}, []any{col}, nil
	case OrderByAttrsUserValuesUpdateDate:
		col := wrappedAliasTable.Col(colAttrsUserValuesUpdateDate)

		return []exp.OrderedExpression{col.Desc()}, []any{col}, nil
	case OrderByNone:
	}

	return nil, []any{}, nil
}

func (s *Repository) wrappedOrderBy(alias string, orderBy OrderBy, lang string) ([]exp.OrderedExpression, error) {
	aliasTable := goqu.T(alias)

	var orderByExp []exp.OrderedExpression

	switch orderBy {
	case OrderByDescendantsCount:
		orderByExp = []exp.OrderedExpression{goqu.C(colDescendantsCount).Desc()}
	case OrderByDescendantsCountBrands:
		orderByExp = []exp.OrderedExpression{
			aliasTable.Col(schema.ItemTablePositionColName).Asc(),
			goqu.C(colDescendantsCount).Desc(),
		}
	case OrderByChildsCount:
		orderByExp = []exp.OrderedExpression{goqu.C(colChildsCount).Desc()}
	case OrderByDescendantPicturesCount:
		orderByExp = []exp.OrderedExpression{goqu.C(colDescendantPicturesCount).Desc()}
	case OrderByCreatedAt:
		orderByExp = []exp.OrderedExpression{
			aliasTable.Col(schema.ItemTableCreatedAtColName).Desc(),
			aliasTable.Col(schema.ItemTableIDColName).Desc(),
		}
	case OrderByName:
		nameExpr, err := (NameOnlyColumn{DB: s.db}).SelectExpr(alias, lang)
		if err != nil {
			return nil, err
		}

		orderByExp = []exp.OrderedExpression{
			nameExpr.Asc(),
			aliasTable.Col(schema.ItemTableBodyColName).Asc(),
			aliasTable.Col(schema.ItemTableSpecIDColName).Asc(),
			aliasTable.Col(schema.ItemTableBeginOrderCacheColName).Asc(),
			aliasTable.Col(schema.ItemTableEndOrderCacheColName).Asc(),
		}
	case OrderByDescendantsParentsCount:
		orderByExp = []exp.OrderedExpression{goqu.C(colDescendantsParentsCount).Desc()}
	case OrderByStarCount:
		orderByExp = []exp.OrderedExpression{goqu.C(colStarCount).Desc()}
	case OrderByItemParentParentTimestamp:
		orderByExp = []exp.OrderedExpression{goqu.C(colItemParentParentTimestamp).Desc()}
	case OrderByAge:
		nameExpr, err := (NameOnlyColumn{DB: s.db}).SelectExpr(alias, lang)
		if err != nil {
			return nil, err
		}

		orderByExp = []exp.OrderedExpression{
			aliasTable.Col(schema.ItemTableBeginOrderCacheColName).Asc(),
			aliasTable.Col(schema.ItemTableEndOrderCacheColName).Asc(),
			nameExpr.Asc(),
			aliasTable.Col(schema.ItemTableBodyColName).Asc(),
			aliasTable.Col(schema.ItemTableSpecIDColName).Asc(),
		}
	case OrderByIDDesc:
		orderByExp = []exp.OrderedExpression{aliasTable.Col(schema.ItemTableIDColName).Desc()}
	case OrderByIDAsc:
		orderByExp = []exp.OrderedExpression{aliasTable.Col(schema.ItemTableIDColName).Asc()}
	case OrderByAttrsUserValuesUpdateDate:
		orderByExp = []exp.OrderedExpression{goqu.C(colAttrsUserValuesUpdateDate).Desc()}
	case OrderByNone:
	}

	return orderByExp, nil
}

func (s *Repository) wrappedSelectColumns(orderBy OrderBy) map[string]Column {
	columns := map[string]Column{
		schema.ItemTableIDColName: s.idColumn,
	}

	switch orderBy {
	case OrderByDescendantsCount, OrderByDescendantsCountBrands:
		columns[colDescendantsCount] = s.descendantsCountColumn
	case OrderByChildsCount:
		columns[colChildsCount] = s.childsCountColumn
	case OrderByDescendantPicturesCount:
		columns[colDescendantPicturesCount] = s.descendantPicturesCountColumn
	case OrderByDescendantsParentsCount:
		columns[colDescendantsParentsCount] = s.descendantsParentsCountColumn
	case OrderByStarCount:
		columns[colStarCount] = s.starCountColumn
	case OrderByItemParentParentTimestamp:
		columns[colItemParentParentTimestamp] = s.itemParentParentTimestampColumn
	case OrderByAttrsUserValuesUpdateDate:
		columns[colAttrsUserValuesUpdateDate] = s.attrsUserValuesUpdateDateColumn
	case OrderByName, OrderByCreatedAt, OrderByAge, OrderByIDDesc, OrderByIDAsc, OrderByNone:
	}

	return columns
}

// needsItemLanguageCache reports whether a List() query needs the item_language_cache join at
// all: either an output column resolves it - not just NameOnly (and anything columnsByFields also
// maps to it: NameText/NameHTML/Meta), but also NameDefault, whose comparison against the
// resolved name reads the same cache - or the requested SQL ordering does (OrderByName/OrderByAge
// go through s.nameColumn, see wrappedOrderBy/wrapperOrderBy/orderBy). Deferring to
// columnsByFields itself, rather than duplicating its condition, keeps this from silently
// drifting out of sync with it.
func (s *Repository) needsItemLanguageCache(fields *ItemFields, orderBy OrderBy) bool {
	if orderBy == OrderByName || orderBy == OrderByAge {
		return true
	}

	if fields == nil {
		return false
	}

	columns := s.columnsByFields(fields, false)
	_, nameOnly := columns[colNameOnly]
	_, nameDefault := columns[colNameDefault]

	return nameOnly || nameDefault
}

// joinItemLanguageCache adds the item_language_cache join for a List() query stage, only when
// something in that stage will actually reference it (see needsItemLanguageCache).
func (s *Repository) joinItemLanguageCache(
	sqSelect *goqu.SelectDataset, alias string, fields *ItemFields, orderBy OrderBy, lang string,
) *goqu.SelectDataset {
	if !s.needsItemLanguageCache(fields, orderBy) {
		return sqSelect
	}

	sqSelect = LeftJoinItemLanguageCache(sqSelect, alias, lang)

	// Both List() query stages already GROUP BY item.id for other columns, so the join's own
	// primary key needs to be listed too (see GroupByItemLanguageCacheCols).
	return sqSelect.GroupByAppend(GroupByItemLanguageCacheCols(alias)...)
}

type parentInfo struct {
	Diff   int64
	Tuning bool
	Sport  bool
	Design bool
}

func (s *Repository) namePreferLanguage(
	ctx context.Context,
	parentID, itemID int64,
	lang string,
) (string, error) {
	res := ""

	success, err := s.db.Select(schema.ItemParentLanguageTableNameCol).
		From(schema.ItemParentLanguageTable).
		Where(
			schema.ItemParentLanguageTableItemIDCol.Eq(itemID),
			schema.ItemParentLanguageTableParentIDCol.Eq(parentID),
			schema.Length(schema.ItemParentLanguageTableNameCol).Gt(0),
		).
		Order(goqu.L("?", schema.ItemParentLanguageTableLanguageCol.Eq(lang)).Desc()).
		ScanValContext(ctx, &res)
	if err != nil {
		return "", fmt.Errorf("items.namePreferLanguage: scan result: %w", err)
	}

	if !success {
		return "", nil
	}

	return res, nil
}

func (s *Repository) extractCatname(
	ctx context.Context,
	brandRow, vehicleRow schema.ItemRow,
) (string, error) {
	var err error

	diffName, err := s.namePreferLanguage(ctx, brandRow.ID, vehicleRow.ID, schema.CatnameLanguageCode)
	if err != nil {
		return "", err
	}

	if len(diffName) == 0 {
		diffName, err = s.itemParentLanguage.ExtractName(ctx, brandRow, vehicleRow, schema.CatnameLanguageCode)
		if err != nil {
			return "", err
		}
	}

	return s.availableCatname(ctx, vehicleRow.ID, brandRow.ID, filter.SanitizeFilename(diffName))
}

func (s *Repository) availableCatname(ctx context.Context, itemID, parentID int64, base string) (string, error) {
	chars := []rune(base)

	for i := 0; ; i++ {
		suffix := ""
		if i > 0 {
			suffix = "_" + strconv.Itoa(i)
		}

		candidate := string(chars[:min(len(chars), schema.ItemParentMaxCatname-len(suffix))]) + suffix

		allowed, err := s.isAllowedCatname(ctx, itemID, parentID, candidate)
		if err != nil {
			return "", err
		}

		if allowed {
			return candidate, nil
		}
	}
}

type sortedColumnMapItem struct {
	key string
	col Column
}

func toSortedColumns(cols map[string]Column) []sortedColumnMapItem {
	res := make([]sortedColumnMapItem, 0, len(cols))
	for colName, col := range cols {
		res = append(res, sortedColumnMapItem{key: colName, col: col})
	}

	sort.SliceStable(res, func(i, j int) bool {
		return res[i].key < res[j].key
	})

	return res
}

func (s *Repository) isAllowedCombination(
	itemTypeID, parentItemTypeID schema.ItemTableItemTypeID,
) bool {
	itemTypes, ok := schema.AllowedTypeCombinations[parentItemTypeID]
	if !ok {
		return false
	}

	return util.Contains(itemTypes, itemTypeID)
}

func (s *Repository) isAllowedCatname(
	ctx context.Context,
	itemID, parentID int64,
	catname string,
) (bool, error) {
	if len(catname) == 0 {
		return false, nil
	}

	if util.Contains(catnameBlacklist, catname) {
		return false, nil
	}

	var exists bool

	success, err := s.db.Select(goqu.V(true)).From(schema.ItemParentTable).Where(
		schema.ItemParentTableParentIDCol.Eq(parentID),
		schema.ItemParentTableCatnameCol.Eq(catname),
		schema.ItemParentTableItemIDCol.Neq(itemID),
	).ScanValContext(ctx, &exists)
	if err != nil {
		return false, fmt.Errorf("items.isAllowedCatname: scan result: %w", err)
	}

	return !success || !exists, nil
}

func (s *Repository) checkParentCycle(ctx context.Context, itemID, parentID int64) error {
	if itemID == parentID {
		return ErrSelfParent
	}

	const name = "ancestors"

	ancestors := goqu.T(name)
	id := ancestors.Col(schema.ItemParentTableParentIDColName)
	parents := s.db.From(schema.ItemParentTable).Select(schema.ItemParentTableParentIDCol)
	root := parents.Where(schema.ItemParentTableItemIDCol.Eq(parentID))
	step := parents.Join(ancestors, goqu.On(schema.ItemParentTableItemIDCol.Eq(id)))

	var found bool

	_, err := s.db.From(ancestors).WithRecursive(name, root.Union(step)).Select(goqu.V(true)).
		Where(id.Eq(itemID)).Limit(1).ScanValContext(ctx, &found)
	if err != nil {
		return fmt.Errorf("check ancestor: %w", err)
	}

	if found {
		return ErrItemParentCycle
	}

	return nil
}

func (s *Repository) updateInheritance(
	ctx context.Context,
	id int64,
	previous *schema.ItemRow,
	visited map[int64]bool,
) error {
	var car schema.ItemRow

	found, err := s.db.From(schema.ItemTable).Select(
		schema.ItemTableIDCol, schema.ItemTableIsConceptCol, schema.ItemTableIsConceptInheritCol,
		schema.ItemTableEngineInheritCol, schema.ItemTableEngineItemIDCol,
		schema.ItemTableSpecInheritCol, schema.ItemTableSpecIDCol,
	).Where(schema.ItemTableIDCol.Eq(id)).ForNoKeyUpdate(goqu.Wait).ScanStructContext(ctx, &car)
	if err != nil {
		return fmt.Errorf("read inheritance: %w", err)
	}

	if !found {
		return ErrItemNotFound
	}

	if previous == nil {
		previous = &car
	}

	changed, err := s.updateItemInheritance(ctx, car, *previous)
	if err != nil {
		return err
	}
	// A shared descendant must be revisited if a second parent changes later.
	if !changed && (visited == nil || visited[id]) {
		return nil
	}

	if visited != nil {
		visited[id] = true
	}

	var children []int64

	err = s.db.From(schema.ItemParentTable).Select(schema.ItemParentTableItemIDCol).
		Where(schema.ItemParentTableParentIDCol.Eq(id)).
		Order(schema.ItemParentTableItemIDCol.Asc()).ScanValsContext(ctx, &children)
	if err != nil {
		return fmt.Errorf("read inheritance children: %w", err)
	}

	for _, child := range children {
		if err := s.updateInheritance(ctx, child, nil, visited); err != nil {
			return err
		}
	}

	return nil
}

func (s *Repository) updateItemInheritance(ctx context.Context, car, previous schema.ItemRow) (bool, error) {
	var parents []schema.ItemRow

	err := s.db.Select(
		schema.ItemTableIsConceptCol, schema.ItemTableEngineItemIDCol, schema.ItemTableSpecIDCol,
	).
		From(schema.ItemTable).
		Join(schema.ItemParentTable, goqu.On(schema.ItemTableIDCol.Eq(schema.ItemParentTableParentIDCol))).
		Where(schema.ItemParentTableItemIDCol.Eq(car.ID)).
		ScanStructsContext(ctx, &parents)
	if err != nil {
		return false, fmt.Errorf("items.updateItemInheritance: scan rows: %w", err)
	}

	set := goqu.Record{}

	inheritConcept(car, parents, set)

	inheritEngine(car, parents, set)

	inheritSpec(car, parents, set)

	if len(set) > 0 {
		_, err = s.db.Update(schema.ItemTable).Set(set).Where(schema.ItemTableIDCol.Eq(car.ID)).
			Returning(schema.ItemTableEngineItemIDCol, schema.ItemTableSpecIDCol, schema.ItemTableIsConceptCol).
			Executor().ScanStructContext(ctx, &car)
		if err != nil {
			return false, fmt.Errorf("write inherited fields: %w", err)
		}
	}

	engineChanged := car.EngineItemID != previous.EngineItemID
	if engineChanged {
		s.engineChanges = append(s.engineChanges, previous.ID)
	}

	return engineChanged || car.SpecID != previous.SpecID || car.IsConcept != previous.IsConcept, nil
}

func inheritSpec(car schema.ItemRow, parents []schema.ItemRow, set goqu.Record) {
	if car.SpecInherit {
		specsMap := make(map[int32]int)

		for _, parent := range parents {
			specID := parent.SpecID
			if specID.Valid {
				specsMap[specID.Int32]++
			}
		}

		// select top
		selectedID := util.KeyOfMapMaxValue(specsMap)

		var oldSpecID int32
		if car.SpecID.Valid {
			oldSpecID = car.SpecID.Int32
		}

		if oldSpecID != selectedID {
			set[schema.ItemTableSpecIDColName] = sql.NullInt32{
				Int32: selectedID,
				Valid: selectedID > 0,
			}
		}
	}
}

func inheritEngine(car schema.ItemRow, parents []schema.ItemRow, set goqu.Record) {
	if car.EngineInherit {
		enginesMap := make(map[int64]int)

		for _, parent := range parents {
			engineID := parent.EngineItemID
			if engineID.Valid {
				enginesMap[engineID.Int64]++
			}
		}

		// select top
		selectedID := util.KeyOfMapMaxValue(enginesMap)

		var oldEngineID int64
		if car.EngineItemID.Valid {
			oldEngineID = car.EngineItemID.Int64
		}

		if oldEngineID != selectedID {
			set[schema.ItemTableEngineItemIDColName] = sql.NullInt64{
				Int64: selectedID,
				Valid: selectedID > 0,
			}
		}
	}
}

func inheritConcept(car schema.ItemRow, parents []schema.ItemRow, set goqu.Record) {
	if car.IsConceptInherit {
		isConcept := false

		for _, parent := range parents {
			if parent.IsConcept {
				isConcept = true

				break
			}
		}

		if car.IsConcept != isConcept {
			set[schema.ItemTableIsConceptColName] = isConcept
		}
	}
}

func (s *Repository) getParentRows(
	ctx context.Context,
	itemID int64,
	stockFirst bool,
) ([]schema.ItemParentRow, error) {
	sqSelect := s.db.Select(schema.ItemParentTableParentIDCol).
		From(schema.ItemParentTable).
		Where(
			schema.ItemParentTableItemIDCol.Eq(itemID),
		)

	if stockFirst {
		sqSelect = sqSelect.Order(
			goqu.L("?", schema.ItemParentTableTypeCol.Eq(schema.ItemParentTypeDefault)).Desc(),
		)
	}

	var rows []schema.ItemParentRow

	err := sqSelect.ScanStructsContext(ctx, &rows)

	return rows, errutil.Wrap(err, "items.getParentRows: scan rows")
}

func (s *Repository) refreshAuto(ctx context.Context, parentID, itemID int64) (bool, error) {
	err := s.itemParentLanguage.RefreshItemParentLanguage2(ctx, parentID, itemID)
	if err != nil {
		return false, err
	}

	var bvRow schema.ItemParentRow

	success, err := s.db.Select(schema.ItemParentTableManualCatnameCol).
		From(schema.ItemParentTable).
		Where(
			schema.ItemParentTableItemIDCol.Eq(itemID),
			schema.ItemParentTableParentIDCol.Eq(parentID),
		).
		ScanStructContext(ctx, &bvRow)
	if err != nil {
		return false, fmt.Errorf("items.refreshAuto: scan result: %w", err)
	}

	if !success {
		return false, nil
	}

	if bvRow.ManualCatname {
		return true, nil
	}

	brandRow, err := s.Item(
		ctx,
		&query.ItemListOptions{ItemID: parentID},
		&ItemFields{NameText: true},
	)
	if err != nil {
		return false, err
	}

	vehicleRow, err := s.Item(
		ctx,
		&query.ItemListOptions{ItemID: itemID},
		&ItemFields{NameText: true},
	)
	if err != nil {
		return false, err
	}

	catname, err := s.extractCatname(ctx, brandRow.ItemRow, vehicleRow.ItemRow)
	if err != nil {
		return false, err
	}

	if len(catname) == 0 {
		return false, nil
	}

	_, err = s.db.Update(schema.ItemParentTable).Set(goqu.Record{
		schema.ItemParentTableCatnameColName: catname,
	}).Where(
		schema.ItemParentTableItemIDCol.Eq(itemID),
		schema.ItemParentTableParentIDCol.Eq(parentID),
	).Executor().ExecContext(ctx)
	if err != nil {
		return false, fmt.Errorf("items.refreshAuto: execute statement: %w", err)
	}

	return true, nil
}

func (s *Repository) setItemLanguageName(
	ctx context.Context,
	itemID int64,
	lang, name string,
) error {
	if itemID == 0 {
		return ErrItemNotFound
	}

	_, err := s.db.Insert(schema.ItemLanguageTable).Rows(goqu.Record{
		schema.ItemLanguageTableItemIDColName:   itemID,
		schema.ItemLanguageTableLanguageColName: lang,
		schema.ItemLanguageTableNameColName: sql.NullString{
			String: name,
			Valid:  len(name) > 0,
		},
	}).OnConflict(goqu.DoUpdate(
		schema.ItemLanguageTableItemIDColName+","+schema.ItemLanguageTableLanguageColName,
		goqu.Record{
			schema.ItemLanguageTableNameColName: schema.Excluded(schema.ItemLanguageTableNameColName),
		},
	)).Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("items.setItemLanguageName: execute statement: %w", err)
	}

	return s.recomputeItemLanguageCache(ctx, itemID)
}

// recomputeItemLanguageCache rebuilds item_language_cache for itemID from the current
// item_language rows, one resolved name per cachedLanguages entry. Called from every write path
// that can change item_language.name for this item (setItemLanguageName, UpdateItemLanguage) and
// unconditionally from CreateItem, so a freshly created item always has a consistent (possibly
// empty) cache instead of a stale or missing one.
func (s *Repository) recomputeItemLanguageCache(ctx context.Context, itemID int64) error {
	var rows []schema.ItemLanguageRow

	err := s.db.Select(schema.ItemLanguageTableLanguageCol, schema.ItemLanguageTableNameCol).
		From(schema.ItemLanguageTable).
		Where(schema.ItemLanguageTableItemIDCol.Eq(itemID)).
		ScanStructsContext(ctx, &rows)
	if err != nil {
		return fmt.Errorf("items.recomputeItemLanguageCache: scan rows: %w", err)
	}

	names := make(map[string]string, len(rows))

	for _, row := range rows {
		if row.Name.Valid && len(row.Name.String) > 0 {
			names[row.Language] = row.Name.String
		}
	}

	records := make([]any, 0, len(cachedLanguages))
	resolvedLangs := make([]string, 0, len(cachedLanguages))

	for lang := range cachedLanguages {
		name := resolveByPriority(names, lang)
		if name == "" {
			continue
		}

		resolvedLangs = append(resolvedLangs, lang)
		records = append(records, goqu.Record{
			schema.ItemLanguageCacheTableItemIDColName:   itemID,
			schema.ItemLanguageCacheTableLanguageColName: lang,
			schema.ItemLanguageCacheTableNameColName:     name,
		})
	}

	if len(records) > 0 {
		_, err = s.db.Insert(schema.ItemLanguageCacheTable).Rows(records...).OnConflict(goqu.DoUpdate(
			schema.ItemLanguageCacheTableItemIDColName+","+schema.ItemLanguageCacheTableLanguageColName,
			goqu.Record{
				schema.ItemLanguageCacheTableNameColName: schema.Excluded(schema.ItemLanguageCacheTableNameColName),
			},
		)).Executor().ExecContext(ctx)
		if err != nil {
			return fmt.Errorf("items.recomputeItemLanguageCache: execute statement: %w", err)
		}
	}

	// Drop only languages that no longer resolve to any name (e.g. the last item_language row
	// for that fallback chain was cleared) - everything still resolved was just upserted above in
	// place, not deleted and reinserted.
	deleteQuery := s.db.Delete(schema.ItemLanguageCacheTable).
		Where(schema.ItemLanguageCacheTableItemIDCol.Eq(itemID))

	if len(resolvedLangs) > 0 {
		deleteQuery = deleteQuery.Where(schema.ItemLanguageCacheTableLanguageCol.NotIn(resolvedLangs))
	}

	_, err = deleteQuery.Executor().ExecContext(ctx)

	return errutil.Wrap(err, "items.recomputeItemLanguageCache: execute statement")
}

func (s *Repository) refreshLanguageNames(ctx context.Context, itemID int64) error {
	err := s.itemParentLanguage.UpdateAutoNamesForParentsAndChilds(ctx, itemID)
	if err != nil {
		return err
	}

	err = s.recomputeItemLanguageCache(ctx, itemID)
	if err != nil {
		return err
	}

	return nil
}

func (s *Repository) addNameColumns(fields *ItemFields, columns map[string]Column) {
	if fields.NameText || fields.NameHTML || fields.Meta {
		columns[schema.ItemTableBeginYearColName] = s.beginYearColumn
		columns[schema.ItemTableEndYearColName] = s.endYearColumn
		columns[schema.ItemTableBeginMonthColName] = s.beginMonthColumn
		columns[schema.ItemTableEndMonthColName] = s.endMonthColumn
		columns[schema.ItemTableBeginModelYearColName] = s.beginModelYearColumn
		columns[schema.ItemTableEndModelYearColName] = s.endModelYearColumn
		columns[schema.ItemTableBeginModelYearFractionColName] = s.beginModelYearFractionColumn
		columns[schema.ItemTableEndModelYearFractionColName] = s.endModelYearFractionColumn
		columns[schema.ItemTableTodayColName] = s.todayColumn
		columns[schema.ItemTableBodyColName] = s.bodyColumn

		if fields.NameText || fields.NameHTML {
			columns[colSpecShortName] = s.specShortNameColumn
		}
	}

	if fields.NameHTML {
		columns[colSpecName] = s.specNameColumn
	}
}

func (s *Repository) addPictureColumns(
	fields *ItemFields,
	aggregateDescendantPictures bool,
	columns map[string]Column,
) {
	if fields.DescendantPicturesCount {
		columns[colDescendantPicturesCount] = &DescendantPicturesCountColumn{Preaggregated: aggregateDescendantPictures}
	}

	if fields.InboxPicturesCount {
		columns[colInboxPicturesCount] = s.inboxPicturesCountColumn
	}

	if fields.AcceptedPicturesCount {
		column := *s.acceptedPicturesCountColumn
		if fields.AcceptedPicturesContentOnly {
			column.typeID = schema.PictureItemTypeContent
		}

		columns[colAcceptedPicturesCount] = column
	}

	if fields.ExactPicturesCount {
		columns[colExactPicturesCount] = s.exactPicturesCountColumn
	}

	if fields.CommentsAttentionsCount {
		columns[colCommentsAttentionsCount] = s.commentsAttentionsCountColumn
	}
}

func (s *Repository) addHierarchyColumns(fields *ItemFields, columns map[string]Column) {
	if fields.ChildItemsCount {
		columns[colChildItemsCount] = s.childItemsCountColumn
	}

	if fields.NewChildItemsCount {
		columns[colNewChildItemsCount] = s.newChildItemsCountColumn
	}

	if fields.DescendantsParentsCount {
		columns[colDescendantsParentsCount] = s.descendantsParentsCountColumn
	}

	if fields.NewDescendantsParentsCount {
		columns[colNewDescendantsParentsCount] = s.newDescendantsParentsCountColumn
	}

	if fields.ChildsCount {
		columns[colChildsCount] = ChildsCountColumn{
			db:        s.db,
			groupsFor: fields.ChildGroupsFor,
			exclude:   fields.ChildGroupsExclude,
		}
	}

	if fields.ParentsCount {
		columns[colParentsCount] = s.parentsCountColumn
	}

	if fields.DescendantsCount {
		columns[colDescendantsCount] = s.descendantsCountColumn
	}

	if fields.NewCategoryItemsCount {
		columns[colNewDescendantsCount] = NewDescendantsCountColumn{db: s.db, byLink: true}
	} else if fields.NewDescendantsCount {
		columns[colNewDescendantsCount] = s.newDescendantsCountColumn
	}

	if fields.DescendantTwinsGroupsCount {
		columns[colDescendantTwinsGroupsCount] = s.descendantTwinsGroupsCountColumn
	}
}

func (s *Repository) saveItemLanguage(ctx context.Context, set goqu.Record, itemID int64, lang string) error {
	onConflict := goqu.Record{}
	for col := range set {
		onConflict[col] = schema.Excluded(col)
	}

	set[schema.ItemLanguageTableItemIDColName] = itemID
	set[schema.ItemLanguageTableLanguageColName] = lang

	_, err := s.db.Insert(schema.ItemLanguageTable).Rows(set).OnConflict(goqu.DoUpdate(
		schema.ItemLanguageTableItemIDColName+","+schema.ItemLanguageTableLanguageColName,
		onConflict,
	)).Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("save item language: %w", err)
	}

	_, err = s.RefreshAutoByVehicle(ctx, itemID)
	if err != nil {
		return err
	}

	return nil
}

func (s *Repository) directCataloguePaths(
	ctx context.Context,
	id int64,
	options CataloguePathOptions,
) ([]CataloguePathResult, error) {
	result := make([]CataloguePathResult, 0)

	if options.ToBrandID == 0 || id == options.ToBrandID {
		var brandCatname sql.NullString

		success, err := s.db.Select(schema.ItemTableCatnameCol).From(schema.ItemTable).Where(
			schema.ItemTableIDCol.Eq(id),
			schema.ItemTableItemTypeIDCol.Eq(schema.ItemTableItemTypeIDBrand),
		).ScanValContext(ctx, &brandCatname)
		if err != nil {
			return nil, fmt.Errorf("read catalogue brand: %w", err)
		}

		if success {
			result = append(result, CataloguePathResult{
				Type:         CataloguePathResultTypeBrand,
				BrandCatname: util.NullStringToString(brandCatname),
				CarCatname:   "",
				Path:         []string{},
				Stock:        true,
			})

			if options.BreakOnFirst {
				return result, nil
			}
		}
	}

	if options.ToBrand {
		return result, nil
	}

	var category schema.ItemRow

	success, err := s.db.Select(schema.ItemTableIDCol, schema.ItemTableCatnameCol, schema.ItemTableItemTypeIDCol).
		From(schema.ItemTable).
		Where(
			schema.ItemTableIDCol.Eq(id),
			schema.ItemTableItemTypeIDCol.In(
				[]schema.ItemTableItemTypeID{
					schema.ItemTableItemTypeIDCategory,
					schema.ItemTableItemTypeIDPerson,
				},
			),
		).
		ScanStructContext(ctx, &category)
	if err != nil {
		return nil, fmt.Errorf("read catalogue category: %w", err)
	}

	if !success {
		return result, nil
	}

	switch category.ItemTypeID {
	case schema.ItemTableItemTypeIDCategory:
		result = append(result, CataloguePathResult{
			Type:            CataloguePathResultTypeCategory,
			CategoryCatname: util.NullStringToString(category.Catname),
		})

	case schema.ItemTableItemTypeIDPerson:
		result = append(result, CataloguePathResult{
			Type: CataloguePathResultTypePerson,
			ID:   category.ID,
		})

	case schema.ItemTableItemTypeIDVehicle,
		schema.ItemTableItemTypeIDEngine,
		schema.ItemTableItemTypeIDTwins,
		schema.ItemTableItemTypeIDBrand,
		schema.ItemTableItemTypeIDFactory,
		schema.ItemTableItemTypeIDMuseum,
		schema.ItemTableItemTypeIDCopyright:
	}

	return result, nil
}
