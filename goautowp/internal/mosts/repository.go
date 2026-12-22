package mosts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/autowp/goautowp/internal/attrs"
	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
)

const htmlLineBreak = "<br />"

const mostsLimit = 7

var (
	// ErrVehicleTypeNotFound identifies an unknown vehicle type in the rating URL.
	ErrVehicleTypeNotFound = errors.New("unknown vehicle type")
	ErrRatingNotFound      = errors.New("unknown rating")
	ErrYearsRangeNotFound  = errors.New("years range not found")
	errLanguageNotProvided = errors.New("language not provided")
)

type Repository struct {
	db              *goqu.Database
	itemsRepository *items.Repository
	attrsRepository *attrs.Repository
}

type ItemsOptions struct {
	Language string
	Most     string
	Years    string
	CarType  string
	BrandID  int64
}

type MostData struct {
	UnitID int64
	Cars   []MostDataCar
}

type MostDataCar struct {
	ItemID    int64
	ValueHTML string
}

type ResultItem struct {
	Item      *items.Item
	ValueHTML string
}

type Adapter interface {
	Items(
		ctx context.Context, db *goqu.Database, attrsRepository *attrs.Repository, listOptions *query.ItemListOptions,
		lang string,
	) (*MostData, error)
}

func NewRepository(
	db *goqu.Database, itemsRepository *items.Repository, attrsRepository *attrs.Repository,
) *Repository {
	return &Repository{
		db:              db,
		itemsRepository: itemsRepository,
		attrsRepository: attrsRepository,
	}
}

func (s *Repository) Items(
	ctx context.Context, options ItemsOptions, fields *items.ItemFields,
) ([]ResultItem, int64, error) {
	lang := options.Language
	if len(lang) == 0 {
		return nil, 0, errLanguageNotProvided
	}

	ratingIndex := slices.IndexFunc(ratings, func(r Rating) bool {
		return options.Most == r.CatName
	})

	if ratingIndex == -1 {
		return nil, 0, fmt.Errorf("%w: `%s`", ErrRatingNotFound, options.Most)
	}

	rating := ratings[ratingIndex]

	var (
		carType   *schema.VehicleTypeRow
		carTypeID int64
		err       error
	)

	if len(options.CarType) > 0 {
		carType, err = s.itemsRepository.VehicleType(
			ctx,
			&query.VehicleTypeListOptions{Catname: options.CarType},
		)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, 0, fmt.Errorf("%w: %s", ErrVehicleTypeNotFound, options.CarType)
		}

		if err != nil {
			return nil, 0, fmt.Errorf("mosts.Repository.Items: VehicleType: %w", err)
		}
	}

	cYear, err := resolvePeriod(options.Years, time.Now().Year())
	if err != nil {
		return nil, 0, err
	}

	if carType != nil {
		carTypeID = carType.ID
	}

	listOptions := query.ItemListOptions{
		TypeID:   []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDVehicle},
		Limit:    mostsLimit,
		Language: lang,
		YearsRange: query.YearsRange{
			Min: cYear.MinYear,
			Max: cYear.MaxYear,
		},
	}

	if carTypeID > 0 {
		listOptions.VehicleTypeAncestorID = carTypeID
	}

	if options.BrandID > 0 {
		listOptions.ItemParentCacheAncestor = &query.ItemParentCacheListOptions{
			ParentID:      options.BrandID,
			ExcludeTuning: true,
		}
	}

	data, err := rating.Adapter.Items(ctx, s.db, s.attrsRepository, &listOptions, lang)
	if err != nil {
		return nil, 0, fmt.Errorf("mosts.Repository.Items: %w", err)
	}

	res, err := s.ratingItems(ctx, fields, lang, data, listOptions.Limit)
	if err != nil {
		return nil, 0, err
	}

	return res, data.UnitID, nil
}

type RatingsMenuItem struct {
	Name    string
	Catname string
}

func (s *Repository) RatingsMenu() []RatingsMenuItem {
	result := make([]RatingsMenuItem, 0, len(ratings))
	for _, most := range ratings {
		result = append(result, RatingsMenuItem{
			Name:    "most/" + most.CatName,
			Catname: most.CatName,
		})
	}

	return result
}

type CarTypesItem struct {
	NameRp  string
	Catname string
	Childs  []CarTypesItem
}

func (s *Repository) VehicleTypes(ctx context.Context, brandID int64) ([]CarTypesItem, error) {
	listOptions := query.VehicleTypeListOptions{NoParent: true}

	if brandID > 0 {
		listOptions.Childs = &query.VehicleTypeParentsListOptions{
			ItemVehicleTypeByID: &query.ItemVehicleTypeListOptions{
				ItemParentCacheAncestor: &query.ItemParentCacheListOptions{
					ParentID: brandID,
				},
			},
		}
	}

	rows, err := s.itemsRepository.VehicleTypes(ctx, &listOptions)
	if err != nil {
		return nil, fmt.Errorf("mosts.VehicleTypes: %w", err)
	}

	parentIDs := make([]int64, 0, len(rows))
	for _, row := range rows {
		parentIDs = append(parentIDs, row.ID)
	}

	children, err := s.itemsRepository.VehicleTypesByParentIDs(ctx, parentIDs, query.VehicleTypeListOptions{
		Childs: listOptions.Childs,
	})
	if err != nil {
		return nil, fmt.Errorf("mosts.VehicleTypes: VehicleTypesByParentIDs: %w", err)
	}

	carTypes := make([]CarTypesItem, 0, len(rows))

	for _, row := range rows {
		srows := children[row.ID]

		childs := make([]CarTypesItem, 0, len(srows))

		for _, srow := range srows {
			childs = append(childs, CarTypesItem{
				Catname: srow.Catname,
				NameRp:  srow.NameRp,
			})
		}

		carTypes = append(carTypes, CarTypesItem{
			Catname: row.Catname,
			NameRp:  row.NameRp,
			Childs:  childs,
		})
	}

	return carTypes, nil
}

func (s *Repository) ratingItems(
	ctx context.Context,
	fields *items.ItemFields,
	lang string,
	data *MostData,
	limit uint32,
) ([]ResultItem, error) {
	itemIDs := make([]int64, 0, len(data.Cars))
	for _, car := range data.Cars {
		itemIDs = append(itemIDs, car.ItemID)
	}

	itemsMap := make(map[int64]*items.Item, len(itemIDs))

	if len(itemIDs) > 0 {
		rows, _, err := s.itemsRepository.List(ctx, &query.ItemListOptions{
			Language: lang,
			ItemIDs:  itemIDs,
			Limit:    limit,
		}, fields, items.OrderByNone, false)
		if err != nil {
			return nil, fmt.Errorf("list rating items: %w", err)
		}

		for _, row := range rows {
			itemsMap[row.ID] = row
		}
	}

	res := make([]ResultItem, 0, len(data.Cars))

	for _, car := range data.Cars {
		item, ok := itemsMap[car.ItemID]
		if ok {
			res = append(res, ResultItem{
				Item:      item,
				ValueHTML: car.ValueHTML,
			})
		}
	}

	return res, nil
}

const scoreAlias = "size_value"

// Rank each model once, using its best score across the two measurements.
func rankedIDs(
	ctx context.Context,
	db *goqu.Database,
	selects []*goqu.SelectDataset,
	ascending bool,
	limit uint32,
) ([]int64, error) {
	score := goqu.C(scoreAlias)

	order := goqu.MAX(score).Desc()
	if ascending {
		order = goqu.MIN(score).Asc()
	}

	id := goqu.C(schema.ItemTableIDColName)

	var ids []int64

	err := db.Select(id).
		From(selects[0].UnionAll(selects[1]).As("measurements")).
		GroupBy(id).
		Order(order, id.Asc()).
		Limit(uint(limit)).
		ScanValsContext(ctx, &ids)
	if err != nil {
		return nil, fmt.Errorf("mosts.rankedIDs: %w", err)
	}

	return ids, nil
}
