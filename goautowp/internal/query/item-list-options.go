package query

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/util"
	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
)

const (
	nowMinusIntervalSQL = "NOW() - INTERVAL ?"
	dayIntervalFormat   = "%d DAY"
)

const (
	itemParentNoParentAliasSuffix = "_ipnp"
	ItemAlias                     = "i"
)

var autocompleteRegexp = regexp.MustCompile(
	`^(([0-9]{4})([-–]([^[:space:]]{2,4}))?[[:space:]]+)?(.*?)( \((.+)\))?( '([0-9]{4})(–(.+))?)?$`,
)

func AppendItemAlias(alias, suffix string) string {
	return alias + "_" + ItemAlias + suffix
}

type YearsRange struct {
	OnDate time.Time
	Min    int
	Max    int
}

type ItemListOptions struct {
	Alias                        string
	Language                     string
	ItemID                       int64
	ExcludeID                    int64
	ItemIDs                      []int64
	ItemIDExpr                   goqu.Expression
	TypeID                       []schema.ItemTableItemTypeID
	PictureItems                 *PictureItemListOptions
	PreviewPictures              *PictureItemListOptions
	Limit                        uint32
	Page                         uint32
	SortByName                   bool
	ItemParentChild              *ItemParentListOptions
	ItemParentParent             *ItemParentListOptions
	ItemParentCacheDescendant    *ItemParentCacheListOptions
	AggregateDescendantPictures  bool
	ItemParentCacheAncestor      *ItemParentCacheListOptions
	NoParents                    bool
	Catname                      string
	Name                         string
	NameExclude                  string
	IsConcept                    bool
	IsNotConcept                 bool
	IsNotConceptInherited        bool
	EngineItemID                 int64
	HasBeginYear                 bool
	HasEndYear                   bool
	HasBeginMonth                bool
	HasEndMonth                  bool
	HasLogo                      bool
	CreatedInDays                int
	VehicleTypeAncestorID        int64
	ExcludeVehicleTypeAncestorID []int64
	ParentTypesOf                schema.ItemTableItemTypeID
	IsGroup                      bool
	ExcludeSelfAndChilds         int64
	Autocomplete                 string
	SuggestionsTo                int64
	EngineItem                   *ItemListOptions
	Dateless                     bool
	Dateful                      bool
	SpecID                       int64
	BeginYear                    int32
	EndYear                      int32
	Text                         string
	NoVehicleType                bool
	ItemVehicleType              *ItemVehicleTypeListOptions
	AttrsUserValues              *AttrsUserValueListOptions
	AttrsUserValuesCountGte      int
	YearsRange                   YearsRange
	NameFirstChar                string
	NameFirstCharAnyLanguage     bool
}

func ItemParentNoParentAlias(alias string) string {
	return alias + itemParentNoParentAliasSuffix
}

func (s *ItemListOptions) Clone() *ItemListOptions {
	if s == nil {
		return nil
	}

	clone := *s

	clone.PictureItems = s.PictureItems.Clone()
	clone.PreviewPictures = s.PreviewPictures.Clone()
	clone.ItemParentChild = s.ItemParentChild.Clone()
	clone.ItemParentParent = s.ItemParentParent.Clone()
	clone.ItemParentCacheDescendant = s.ItemParentCacheDescendant.Clone()
	clone.ItemParentCacheAncestor = s.ItemParentCacheAncestor.Clone()
	clone.EngineItem = s.EngineItem.Clone()

	return &clone
}

func (s *ItemListOptions) IsIDUnique() bool {
	return (s.PictureItems == nil || s.PictureItems.IsItemIDUnique()) &&
		(s.ItemParentChild == nil) && // || s.ItemParentChild.IsXXXIDUnique()
		(s.ItemParentParent == nil) && // || s.ItemParentParent.IsXXXIDUnique()
		(s.ItemParentCacheDescendant == nil) && // || s.ItemParentCacheDescendant.IsXXXIDUnique()
		(s.ItemParentCacheAncestor == nil) && // || s.ItemParentCacheDescendant.IsXXXIDUnique()
		(s.ItemVehicleType == nil) && // || s.ItemVehicleType.IsXXXIDUnique()
		(s.AttrsUserValues == nil) && // || s.AttrsUserValues.IsXXXIDUnique()
		(s.VehicleTypeAncestorID == 0)
}

func (s *ItemListOptions) Select(db *goqu.Database, alias string) (*goqu.SelectDataset, error) {
	var err error

	if s.Alias != "" {
		alias = s.Alias
	}

	sqSelect := db.Select().From(schema.ItemTable.As(alias))
	sqSelect, _, err = s.apply(alias, sqSelect)

	return sqSelect, err
}

func (s *ItemListOptions) ExistsSelect(
	db *goqu.Database,
	alias string,
) (*goqu.SelectDataset, error) {
	sqSelect, err := s.Select(db, alias)
	if err != nil {
		return nil, err
	}

	return sqSelect.Select(goqu.V(true)), nil
}

func (s *ItemListOptions) CountSelect(
	db *goqu.Database,
	alias string,
) (*goqu.SelectDataset, error) {
	sqSelect, err := s.Select(db, alias)
	if err != nil {
		return nil, err
	}

	return sqSelect.Select(goqu.COUNT(goqu.Star())), nil
}

func (s *ItemListOptions) CountDistinctSelect(
	db *goqu.Database,
	alias string,
) (*goqu.SelectDataset, error) {
	if s.Alias != "" {
		alias = s.Alias
	}

	sqSelect, err := s.Select(db, alias)
	if err != nil {
		return nil, err
	}

	return sqSelect.Select(
		goqu.COUNT(goqu.DISTINCT(goqu.T(alias).Col(schema.ItemTableIDColName))),
	), nil
}

func (s *ItemListOptions) JoinToIDAndApply(
	srcCol exp.IdentifierExpression, alias string, sqSelect *goqu.SelectDataset,
) (*goqu.SelectDataset, bool, error) {
	if s == nil {
		return sqSelect, false, nil
	}

	return s.apply(
		alias,
		sqSelect.Join(
			schema.ItemTable.As(alias),
			goqu.On(srcCol.Eq(goqu.T(alias).Col(schema.ItemTableIDColName))),
		),
	)
}

func (s *ItemListOptions) apply(
	alias string,
	sqSelect *goqu.SelectDataset,
) (*goqu.SelectDataset, bool, error) {
	var (
		err        error
		groupBy    = false
		aliasTable = goqu.T(alias)
		aliasIDCol = aliasTable.Col(schema.ItemTableIDColName)
	)

	sqSelect = s.applyItemFilters(alias, sqSelect, aliasTable, aliasIDCol)

	sqSelect = s.applyName(alias, sqSelect)
	sqSelect = s.applyNameFirstChar(alias, sqSelect)

	sqSelect = s.applyDateAndSpecFilters(sqSelect, aliasTable)

	if s.HasLogo {
		sqSelect = sqSelect.Where(aliasTable.Col(schema.ItemTableLogoIDColName).IsNotNull())
	}

	if s.IsGroup {
		sqSelect = sqSelect.Where(aliasTable.Col(schema.ItemTableIsGroupColName).IsTrue())
	}

	var subGroupBy bool

	sqSelect, subGroupBy, err = s.applyJoins(alias, sqSelect)
	if err != nil {
		return nil, false, err
	}

	if subGroupBy {
		groupBy = true
	}

	sqSelect, subGroupBy = s.applySuggestionsTo(alias, sqSelect)
	if subGroupBy {
		groupBy = true
	}

	sqSelect, subGroupBy = s.applyAutocompleteFilter(alias, sqSelect)
	if subGroupBy {
		groupBy = true
	}

	if s.AttrsUserValues != nil {
		groupBy = true

		sqSelect = s.AttrsUserValues.JoinToItemIDAndApply(
			aliasIDCol,
			AppendAttrsUserValuesAlias(alias),
			sqSelect,
		)
	}

	if s.AttrsUserValuesCountGte > 0 {
		auvAlias := AppendAttrsUserValuesAlias(alias)
		sqSelect = sqSelect.Having(
			goqu.COUNT(goqu.T(auvAlias).Col(schema.AttrsUserValuesTableItemIDColName)).
				Gte(s.AttrsUserValuesCountGte),
		)
	}

	sqSelect = s.applyYearRange(sqSelect, aliasTable)

	return sqSelect, groupBy, nil
}

func (s *ItemListOptions) applyJoins(
	alias string, sqSelect *goqu.SelectDataset,
) (*goqu.SelectDataset, bool, error) {
	var (
		err        error
		groupBy    bool
		subGroupBy bool
		aliasTable = goqu.T(alias)
		idCol      = aliasTable.Col(schema.ItemTableIDColName)
	)

	sqSelect, subGroupBy = s.applyVehicleTypeAncestorID(alias, sqSelect)
	if subGroupBy {
		groupBy = true
	}

	sqSelect, subGroupBy = s.applyExcludeVehicleTypeAncestorID(alias, sqSelect)
	if subGroupBy {
		groupBy = true
	}

	if s.ItemParentChild != nil {
		groupBy = true

		sqSelect, _, err = s.ItemParentChild.JoinToParentIDAndApply(
			idCol,
			AppendItemParentAlias(alias, "c"),
			sqSelect,
		)
		if err != nil {
			return nil, false, err
		}
	}

	sqSelect, subGroupBy, err = s.applyItemParentParent(alias, sqSelect)
	if err != nil {
		return nil, false, err
	}

	if subGroupBy {
		groupBy = true
	}

	if s.PictureItems != nil {
		groupBy = true

		sqSelect, err = s.PictureItems.JoinToItemIDAndApply(
			idCol,
			AppendPictureItemAlias(alias, ""),
			sqSelect,
		)
		if err != nil {
			return nil, false, err
		}
	}

	if s.ItemParentCacheDescendant != nil {
		groupBy = true

		sqSelect, err = s.joinDescendantCache(sqSelect, alias, idCol)
		if err != nil {
			return nil, false, err
		}
	}

	if s.ItemParentCacheAncestor != nil {
		groupBy = true

		sqSelect, err = s.ItemParentCacheAncestor.JoinToItemIDAndApply(
			idCol,
			AppendItemParentCacheAlias(alias, "a"),
			sqSelect,
		)
		if err != nil {
			return nil, false, err
		}
	}

	if s.NoParents {
		ipnpAlias := ItemParentNoParentAlias(alias)
		sqSelect = sqSelect.
			LeftJoin(
				schema.ItemParentTable.As(ipnpAlias),
				goqu.On(idCol.Eq(goqu.T(ipnpAlias).Col(schema.ItemParentTableItemIDColName))),
			).
			Where(goqu.T(ipnpAlias).Col(schema.ItemParentTableParentIDColName).IsNull())
	}

	if s.EngineItem != nil {
		sqSelect, subGroupBy, err = s.EngineItem.JoinToIDAndApply(
			aliasTable.Col(
				schema.ItemTableEngineItemIDColName,
			),
			AppendItemAlias(alias, ""),
			sqSelect,
		)
		if err != nil {
			return nil, false, err
		}

		if subGroupBy {
			groupBy = true
		}
	}

	if len(s.Text) > 0 {
		ilsAlias := "ils"
		ilsAliasTable := goqu.T(ilsAlias)
		ttsAlias := "tts"
		ttsAliasTable := goqu.T(ttsAlias)

		sqSelect = sqSelect.
			Join(schema.ItemLanguageTable.As(ilsAlias), goqu.On(
				aliasTable.Col(schema.ItemTableIDColName).
					Eq(ilsAliasTable.Col(schema.ItemLanguageTableItemIDColName)),
			),
			).
			Join(schema.TextstorageTextTable.As(ttsAlias), goqu.On(
				ilsAliasTable.Col(schema.ItemLanguageTableTextIDColName).Eq(
					ttsAliasTable.Col(schema.TextstorageTextTableIDColName),
				),
			)).
			Where(ttsAliasTable.Col(schema.TextstorageTextTableTextColName).ILike("%" + s.Text + "%"))

		groupBy = true
	}

	if s.NoVehicleType {
		nvvAlias := "nvv"
		nvvAliasTable := goqu.T(nvvAlias)

		sqSelect = sqSelect.
			LeftJoin(schema.ItemVehicleTypeTable.As(nvvAlias), goqu.On(
				aliasTable.Col(schema.ItemTableIDColName).Eq(
					nvvAliasTable.Col(schema.ItemVehicleTypeTableItemIDColName),
				),
			)).
			Where(nvvAliasTable.Col(schema.ItemVehicleTypeTableItemIDColName).IsNull())
	}

	if s.ItemVehicleType != nil {
		groupBy = true

		sqSelect, err = s.ItemVehicleType.JoinToVehicleIDAndApply(
			idCol,
			AppendItemVehicleTypeAlias(alias),
			sqSelect,
		)
		if err != nil {
			return nil, false, err
		}
	}

	sqSelect = s.applyExcludeSelfAndChilds(alias, sqSelect)

	return sqSelect, groupBy, err
}

func (s *ItemListOptions) applyItemParentParent(
	alias string, sqSelect *goqu.SelectDataset,
) (*goqu.SelectDataset, bool, error) {
	var (
		err        error
		groupBy    = false
		aliasTable = goqu.T(alias)
	)

	if s.ItemParentParent != nil {
		groupBy = true

		sqSelect, _, err = s.ItemParentParent.JoinToItemIDAndApply(
			aliasTable.Col(schema.ItemTableIDColName),
			AppendItemParentAlias(alias, "p"),
			sqSelect,
		)
		if err != nil {
			return nil, false, err
		}
	}

	return sqSelect, groupBy, nil
}

func (s *ItemListOptions) applyVehicleTypeAncestorID(
	alias string, sqSelect *goqu.SelectDataset,
) (*goqu.SelectDataset, bool) {
	groupBy := false

	if s.VehicleTypeAncestorID > 0 {
		aliasTable := goqu.T(alias)
		groupBy = true
		sqSelect = sqSelect.
			Join(
				schema.ItemVehicleTypeTable,
				goqu.On(aliasTable.Col(schema.ItemTableIDColName).Eq(schema.ItemVehicleTypeTableItemIDCol)),
			).
			Join(
				schema.VehicleTypeParentTable,
				goqu.On(schema.ItemVehicleTypeTableVehicleTypeIDCol.Eq(schema.VehicleTypeParentTableIDCol)),
			).
			Where(schema.VehicleTypeParentTableParentIDCol.Eq(s.VehicleTypeAncestorID))
	}

	return sqSelect, groupBy
}

func (s *ItemListOptions) applyName(
	alias string, sqSelect *goqu.SelectDataset,
) *goqu.SelectDataset {
	if len(s.Name) > 0 {
		subSelect := sqSelect.ClearSelect().
			ClearLimit().
			ClearOffset().
			ClearOrder().
			ClearWhere().
			GroupBy().
			FromSelf()

		ilmAlias := "ilm"
		ilmAliasTable := goqu.T(ilmAlias)

		// WHERE EXISTS(SELECT item_id FROM item_language WHERE item.id = item_id AND name ILIKE ?)
		sqSelect = sqSelect.Where(
			goqu.Exists(
				subSelect.
					From(schema.ItemLanguageTable.As(ilmAlias)).
					Where(
						goqu.T(alias).Col(schema.ItemTableIDColName).Eq(
							ilmAliasTable.Col(schema.ItemLanguageTableItemIDColName),
						),
						ilmAliasTable.Col(schema.ItemLanguageTableNameColName).ILike(s.Name),
					),
			),
		)
	}

	if len(s.NameExclude) > 0 {
		subSelect := sqSelect.ClearSelect().
			ClearLimit().
			ClearOffset().
			ClearOrder().
			ClearWhere().
			GroupBy().
			FromSelf()

		ilmAlias := "ilmn"
		ilmAliasTable := goqu.T(ilmAlias)

		// WHERE NOT EXISTS(SELECT item_id FROM item_language WHERE item.id = item_id AND name ILIKE ?)
		sqSelect = sqSelect.Where(
			goqu.L(
				"NOT EXISTS ?",
				subSelect.
					From(schema.ItemLanguageTable.As(ilmAlias)).
					Where(
						goqu.T(alias).Col(schema.ItemTableIDColName).Eq(
							ilmAliasTable.Col(schema.ItemLanguageTableItemIDColName),
						),
						ilmAliasTable.Col(schema.ItemLanguageTableNameColName).ILike(s.NameExclude),
					),
			),
		)
	}

	return sqSelect
}

// NameInitial is shared by the alphabet and its filter. Compare a literal character, including % and _.
func NameInitial(name exp.IdentifierExpression) exp.SQLFunctionExpression {
	return goqu.Func("UPPER", goqu.Func("LEFT", name, 1))
}

func (s *ItemListOptions) applyNameFirstChar(alias string, sqSelect *goqu.SelectDataset) *goqu.SelectDataset {
	if s.NameFirstChar == "" {
		return sqSelect
	}

	names := goqu.T(alias + "_initial")
	id := goqu.T(alias).Col(schema.ItemTableIDColName)

	initial := goqu.Func("UPPER", goqu.V(s.NameFirstChar))
	if s.NameFirstCharAnyLanguage {
		// The moderation alphabet includes every translation.
		return sqSelect.Where(goqu.Exists(goqu.From(schema.ItemLanguageTable.As(names)).Select(goqu.V(1)).Where(
			names.Col(schema.ItemLanguageTableItemIDColName).Eq(id),
			NameInitial(names.Col(schema.ItemLanguageTableNameColName)).Eq(initial),
		)))
	}

	return sqSelect.Join(schema.ItemLanguageCacheTable.As(names), goqu.On(
		names.Col(schema.ItemLanguageCacheTableItemIDColName).Eq(id),
		names.Col(schema.ItemLanguageCacheTableLanguageColName).Eq(s.Language),
		NameInitial(names.Col(schema.ItemLanguageCacheTableNameColName)).Eq(initial),
	))
}

func (s *ItemListOptions) applyExcludeSelfAndChilds(
	alias string, sqSelect *goqu.SelectDataset,
) *goqu.SelectDataset {
	if s.ExcludeSelfAndChilds != 0 {
		aliasTable := goqu.T(alias)
		esacAlias := "esac"
		esacAliasTable := goqu.T(esacAlias)
		esacAliasTableItemIDCol := esacAliasTable.Col(schema.ItemParentCacheTableItemIDColName)
		sqSelect = sqSelect.
			LeftJoin(schema.ItemParentCacheTable.As(esacAlias), goqu.On(
				aliasTable.Col(schema.ItemTableIDColName).Eq(esacAliasTableItemIDCol),
				esacAliasTable.Col(schema.ItemParentCacheTableParentIDColName).
					Eq(s.ExcludeSelfAndChilds),
			)).
			Where(esacAliasTableItemIDCol.IsNull())
	}

	return sqSelect
}

func (s *ItemListOptions) applySuggestionsTo(
	alias string, sqSelect *goqu.SelectDataset,
) (*goqu.SelectDataset, bool) {
	groupBy := false
	if s.SuggestionsTo != 0 {
		groupBy = true
		aliasTable := goqu.T(alias)
		aliasIDCol := aliasTable.Col(schema.ItemTableIDColName)
		subSelect := sqSelect.ClearSelect().
			ClearLimit().
			ClearOffset().
			ClearOrder().
			ClearWhere().
			GroupBy().
			FromSelf()
		ilsAlias := alias + "ils"
		ils2Alias := alias + "ils2"
		ilsAliasTable := goqu.T(ilsAlias)

		sqSelect = sqSelect.
			Join(schema.ItemLanguageTable.As(ilsAlias), goqu.On(
				aliasIDCol.Eq(ilsAliasTable.Col(schema.ItemLanguageTableItemIDColName)),
			)).
			Join(schema.ItemLanguageTable.As(ils2Alias), goqu.On(
				goqu.Func("STRPOS", ilsAliasTable.Col(schema.ItemLanguageTableNameColName),
					goqu.T(ils2Alias).Col(schema.ItemLanguageTableNameColName)).Gt(0),
			)).
			Where(
				aliasTable.Col(schema.ItemTableItemTypeIDColName).
					Eq(schema.ItemTableItemTypeIDBrand),
				ilsAliasTable.Col(schema.ItemLanguageTableItemIDColName).Eq(s.SuggestionsTo),
				aliasIDCol.In(
					subSelect.Select(schema.ItemTableIDCol).
						From(schema.ItemTable).
						Join(schema.ItemParentCacheTable, goqu.On(schema.ItemTableIDCol.Eq(schema.ItemParentCacheTableParentIDCol))).
						Where(
							schema.ItemTableItemTypeIDCol.Eq(schema.ItemTableItemTypeIDBrand),
							schema.ItemParentCacheTableItemIDCol.Eq(s.SuggestionsTo),
						),
				),
			)
	}

	return sqSelect, groupBy
}

func (s *ItemListOptions) applyExcludeVehicleTypeAncestorID(
	alias string, sqSelect *goqu.SelectDataset,
) (*goqu.SelectDataset, bool) {
	if len(s.ExcludeVehicleTypeAncestorID) == 0 {
		return sqSelect, false
	}

	aliasTable := goqu.T(alias)
	subSelect := sqSelect.ClearSelect().
		ClearLimit().
		ClearOffset().
		ClearOrder().
		ClearWhere().
		GroupBy().
		FromSelf()
	subSelect = subSelect.Select(schema.VehicleTypeParentTableIDCol).
		From(schema.VehicleTypeParentTable).
		Where(schema.VehicleTypeParentTableParentIDCol.In(s.ExcludeVehicleTypeAncestorID))

	return sqSelect.
			LeftJoin(
				schema.ItemVehicleTypeTable,
				goqu.On(aliasTable.Col(schema.ItemTableIDColName).Eq(schema.ItemVehicleTypeTableItemIDCol)),
			).
			Where(
				goqu.Or(
					schema.ItemVehicleTypeTableVehicleTypeIDCol.NotIn(subSelect),
					schema.ItemVehicleTypeTableVehicleTypeIDCol.IsNull(),
				),
			),
		true
}

func (s *ItemListOptions) applyAutocompleteFilter(
	alias string, sqSelect *goqu.SelectDataset,
) (*goqu.SelectDataset, bool) {
	if s.Autocomplete == "" {
		return sqSelect, false
	}

	query := s.Autocomplete

	var (
		beginYear      int
		endYear        int
		today          = false
		body           string
		beginModelYear int
		endModelYear   int
	)

	match := autocompleteRegexp.FindStringSubmatch(query)

	if match != nil {
		query = strings.TrimSpace(match[5])
		body = strings.TrimSpace(match[7])

		beginYear, endYear, today = parseAutocompleteYears(match[9], match[11])

		var currentModel bool

		beginModelYear, endModelYear, currentModel = parseAutocompleteYears(match[2], match[4])
		today = today || currentModel
	}

	aliasTable := goqu.T(alias)
	groupBy := false

	if query != "" {
		groupBy = true
		ilAlias := alias + "il"
		ilAliasTable := goqu.T(ilAlias)
		sqSelect = sqSelect.
			Join(schema.ItemLanguageTable.As(ilAlias), goqu.On(
				aliasTable.Col(schema.ItemTableIDColName).
					Eq(ilAliasTable.Col(schema.ItemLanguageTableItemIDColName)),
			)).
			Where(ilAliasTable.Col(schema.ItemLanguageTableNameColName).ILike(query + "%"))
	}

	if beginYear > 0 {
		sqSelect = sqSelect.Where(aliasTable.Col(schema.ItemTableBeginYearColName).Eq(beginYear))
	}

	if today {
		sqSelect = sqSelect.Where(aliasTable.Col(schema.ItemTableTodayColName).IsTrue())
	} else if endYear > 0 {
		sqSelect = sqSelect.Where(aliasTable.Col(schema.ItemTableEndYearColName).Eq(endYear))
	}

	if body != "" {
		sqSelect = sqSelect.Where(aliasTable.Col(schema.ItemTableBodyColName).ILike(body + "%"))
	}

	if beginModelYear > 0 {
		sqSelect = sqSelect.Where(
			aliasTable.Col(schema.ItemTableBeginModelYearColName).Eq(beginModelYear),
		)
	}

	if endModelYear > 0 {
		sqSelect = sqSelect.Where(
			aliasTable.Col(schema.ItemTableEndModelYearColName).Eq(endModelYear),
		)
	}

	return sqSelect, groupBy
}

func parseAutocompleteYears(start, end string) (int, int, bool) {
	beginYear, err := strconv.Atoi(start)
	if err != nil {
		beginYear = 0
	}

	if end == "н.в." {
		return beginYear, 0, true
	}

	endYear, err := strconv.Atoi(end)
	if err != nil {
		endYear = 0
	}

	if len(end) == 2 {
		const century = 100

		endYear += beginYear - beginYear%century
	}

	return beginYear, endYear, false
}

func (s *ItemListOptions) applyParentTypesOf(
	alias string, sqSelect *goqu.SelectDataset,
) *goqu.SelectDataset {
	aliasTable := goqu.T(alias)

	if s.ParentTypesOf != 0 {
		parentTypes := make([]schema.ItemTableItemTypeID, 0)

		for parentType, childTypes := range schema.AllowedTypeCombinations {
			if util.Contains(childTypes, s.ParentTypesOf) {
				parentTypes = append(parentTypes, parentType)
			}
		}

		if len(parentTypes) > 0 {
			sqSelect = sqSelect.Where(
				aliasTable.Col(schema.ItemTableItemTypeIDColName).In(parentTypes),
			)
		} else {
			sqSelect = sqSelect.Where(goqu.V(false))
		}
	}

	return sqSelect
}

func (s *ItemListOptions) applyYearRange(
	sqSelect *goqu.SelectDataset,
	aliasTable exp.IdentifierExpression,
) *goqu.SelectDataset {
	if s.YearsRange == (YearsRange{}) {
		return sqSelect
	}

	boc := aliasTable.Col(schema.ItemTableBeginOrderCacheColName)
	eoc := aliasTable.Col(schema.ItemTableEndOrderCacheColName)
	ongoing := aliasTable.Col(schema.ItemTableTodayColName).IsTrue()

	// For ongoing production the cached end can be the start date.
	if !s.YearsRange.OnDate.IsZero() {
		date := s.YearsRange.OnDate.Format(time.DateOnly)

		return sqSelect.Where(boc.Lte(date), goqu.Or(ongoing, eoc.Gte(date)))
	}

	var (
		minDate = fmt.Sprintf("%04d-01-01", s.YearsRange.Min)
		maxDate = fmt.Sprintf("%04d-12-31", s.YearsRange.Max)
	)

	if s.YearsRange.Min > 0 {
		if s.YearsRange.Max > 0 {
			sqSelect = sqSelect.Where(goqu.Or(
				goqu.And(boc.Gte(minDate), boc.Lte(maxDate)),
				goqu.And(eoc.Gte(minDate), eoc.Lte(maxDate)),
				goqu.And(boc.Lt(minDate), goqu.Or(ongoing, eoc.Gt(maxDate))),
			))
		} else {
			sqSelect = sqSelect.Where(goqu.Or(
				eoc.Gte(minDate),
				ongoing,
			))
		}
	} else if s.YearsRange.Max > 0 {
		sqSelect = sqSelect.Where(goqu.Or(
			boc.Lte(maxDate),
			eoc.Lte(maxDate),
		))
	}

	return sqSelect
}

func (s *ItemListOptions) applyDateAndSpecFilters(
	sqSelect *goqu.SelectDataset,
	aliasTable exp.IdentifierExpression,
) *goqu.SelectDataset {
	if s.Dateless {
		sqSelect = sqSelect.Where(
			aliasTable.Col(schema.ItemTableBeginYearColName).IsNull(),
			aliasTable.Col(schema.ItemTableBeginModelYearColName).IsNull(),
		)
	}

	if s.Dateful {
		sqSelect = sqSelect.Where(
			goqu.Or(
				aliasTable.Col(schema.ItemTableBeginYearColName).IsNotNull(),
				aliasTable.Col(schema.ItemTableBeginModelYearColName).IsNotNull(),
			),
		)
	}

	if s.SpecID > 0 {
		sqSelect = sqSelect.Where(aliasTable.Col(schema.ItemTableSpecIDColName).Eq(s.SpecID))
	}

	if s.BeginYear > 0 {
		sqSelect = sqSelect.Where(aliasTable.Col(schema.ItemTableBeginYearColName).Eq(s.BeginYear))
	}

	if s.EndYear > 0 {
		sqSelect = sqSelect.Where(aliasTable.Col(schema.ItemTableEndYearColName).Eq(s.EndYear))
	}

	if s.HasBeginYear {
		sqSelect = sqSelect.Where(aliasTable.Col(schema.ItemTableBeginYearColName).Gt(0))
	}

	if s.HasEndYear {
		sqSelect = sqSelect.Where(aliasTable.Col(schema.ItemTableEndYearColName).Gt(0))
	}

	if s.HasBeginMonth {
		sqSelect = sqSelect.Where(aliasTable.Col(schema.ItemTableBeginMonthColName).Gt(0))
	}

	if s.HasEndMonth {
		sqSelect = sqSelect.Where(aliasTable.Col(schema.ItemTableEndMonthColName).Gt(0))
	}

	return sqSelect
}

func (s *ItemListOptions) applyItemFilters(
	alias string,
	sqSelect *goqu.SelectDataset,
	aliasTable, aliasIDCol exp.IdentifierExpression,
) *goqu.SelectDataset {
	if s.ItemID > 0 {
		sqSelect = sqSelect.Where(aliasIDCol.Eq(s.ItemID))
	}

	if s.ExcludeID != 0 {
		sqSelect = sqSelect.Where(aliasIDCol.Neq(s.ExcludeID))
	}

	if len(s.ItemIDs) > 0 {
		sqSelect = sqSelect.Where(aliasIDCol.In(s.ItemIDs))
	}

	if s.ItemIDExpr != nil {
		sqSelect = sqSelect.Where(aliasIDCol.Eq(s.ItemIDExpr))
	}

	if len(s.TypeID) > 0 {
		sqSelect = sqSelect.Where(aliasTable.Col(schema.ItemTableItemTypeIDColName).In(s.TypeID))
	}

	sqSelect = s.applyParentTypesOf(alias, sqSelect)

	if s.CreatedInDays > 0 {
		sqSelect = sqSelect.Where(aliasTable.Col(schema.ItemTableCreatedAtColName).Gt(
			goqu.L(nowMinusIntervalSQL, fmt.Sprintf(dayIntervalFormat, s.CreatedInDays)),
		))
	}

	if len(s.Catname) > 0 {
		sqSelect = sqSelect.Where(aliasTable.Col(schema.ItemTableCatnameColName).Eq(s.Catname))
	}

	if s.IsConcept {
		sqSelect = sqSelect.Where(aliasTable.Col(schema.ItemTableIsConceptColName).IsTrue())
	}

	if s.IsNotConcept {
		sqSelect = sqSelect.Where(aliasTable.Col(schema.ItemTableIsConceptColName).IsFalse())
	}

	if s.IsNotConceptInherited {
		sqSelect = sqSelect.Where(aliasTable.Col(schema.ItemTableIsConceptInheritColName).IsFalse())
	}

	if s.EngineItemID > 0 {
		sqSelect = sqSelect.Where(
			aliasTable.Col(schema.ItemTableEngineItemIDColName).Eq(s.EngineItemID),
		)
	}

	return sqSelect
}

func (s *ItemListOptions) joinDescendantCache(
	sqSelect *goqu.SelectDataset,
	alias string,
	idCol exp.IdentifierExpression,
) (*goqu.SelectDataset, error) {
	if s.AggregateDescendantPictures {
		return s.ItemParentCacheDescendant.JoinPictureCountsToParentID(
			idCol,
			AppendItemParentCacheAlias(alias, "d"),
			sqSelect,
			s,
		)
	}

	return s.ItemParentCacheDescendant.JoinToParentIDAndApply(
		idCol, AppendItemParentCacheAlias(alias, "d"), sqSelect,
	)
}
