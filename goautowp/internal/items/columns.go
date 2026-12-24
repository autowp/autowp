package items

import (
	"fmt"

	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
)

const sqlExists = "EXISTS"

type AliaseableExpression interface {
	exp.Expression
	exp.Aliaseable
	exp.Orderable
}

type Column interface {
	SelectExpr(alias, lang string) (AliaseableExpression, error)
	GroupByExpr() any
}

type DescendantsCountColumn struct {
	db *goqu.Database
}

func (s DescendantsCountColumn) SelectExpr(alias, _ string) (AliaseableExpression, error) {
	options := query.ItemParentCacheListOptions{
		ParentIDExpr: goqu.T(alias).Col(schema.ItemTableIDColName),
		ExcludeSelf:  true,
	}

	sqSelect, err := options.CountSelect(s.db, query.ItemParentCacheAlias)
	if err != nil {
		return nil, fmt.Errorf("items.SelectExpr: count descendants: %w", err)
	}

	return goqu.L("?", sqSelect), nil
}

func (s DescendantsCountColumn) GroupByExpr() any {
	return nil
}

// NewLinkedItems lists recent vehicle and engine links. Factories count direct
// links, while a category includes links anywhere in its subtree.
func NewLinkedItems(parent *Item) query.ItemListOptions {
	return linkedItems(goqu.V(parent.ID), parent.ItemTypeID == schema.ItemTableItemTypeIDFactory)
}

func linkedItems(parent exp.Expression, direct bool) query.ItemListOptions {
	links := &query.ItemParentListOptions{LinkedInDays: NewDays}
	if direct {
		links.ParentIDExpr = parent
	} else {
		links.ItemParentCacheAncestorByParentID = &query.ItemParentCacheListOptions{ParentIDExpr: parent}
	}

	return query.ItemListOptions{
		TypeID: []schema.ItemTableItemTypeID{
			schema.ItemTableItemTypeIDVehicle,
			schema.ItemTableItemTypeIDEngine,
		},
		ItemParentParent: links,
	}
}

type NewDescendantsCountColumn struct {
	byLink bool
	db     *goqu.Database
}

func (s NewDescendantsCountColumn) SelectExpr(
	alias, _ string,
) (AliaseableExpression, error) {
	options := query.ItemListOptions{
		Alias: alias + "product2",
		ItemParentCacheAncestor: &query.ItemParentCacheListOptions{
			ParentIDExpr: goqu.T(alias).Col(schema.ItemTableIDColName),
			ExcludeSelf:  true,
		},
		CreatedInDays: NewDays,
	}

	if s.byLink {
		options = linkedItems(goqu.T(alias).Col(schema.ItemTableIDColName), false)
		options.Alias = alias + "linked"
	}

	sqSelect, err := options.CountDistinctSelect(s.db, query.ItemAlias)
	if err != nil {
		return nil, fmt.Errorf("items.SelectExpr: CountDistinctSelect: %w", err)
	}

	return goqu.L("?", sqSelect), nil
}

func (s NewDescendantsCountColumn) GroupByExpr() any {
	return nil
}

type DescendantTwinsGroupsCountColumn struct {
	db *goqu.Database
}

func (s DescendantTwinsGroupsCountColumn) SelectExpr(
	alias, _ string,
) (AliaseableExpression, error) {
	options := query.ItemListOptions{
		Alias:  alias + "dtgc",
		TypeID: []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDTwins},
		ItemParentCacheDescendant: &query.ItemParentCacheListOptions{
			ItemParentCacheAncestorByItemID: &query.ItemParentCacheListOptions{
				ItemsByParentID: &query.ItemListOptions{
					ItemIDExpr: goqu.T(alias).Col(schema.ItemTableIDColName),
				},
			},
		},
	}

	sqSelect, err := options.CountSelect(s.db, query.ItemAlias)
	if err != nil {
		return nil, fmt.Errorf("items.SelectExpr: count twin groups: %w", err)
	}

	return goqu.L("?", sqSelect), nil
}

func (s DescendantTwinsGroupsCountColumn) GroupByExpr() any {
	return nil
}

type DescendantPicturesCountColumn struct {
	Preaggregated bool
}

func (s DescendantPicturesCountColumn) SelectExpr(
	alias, _ string,
) (AliaseableExpression, error) {
	if s.Preaggregated {
		return goqu.MAX(goqu.T(query.AppendItemParentCacheAlias(alias, "d")).
			Col(query.DescendantPicturesCountColumn)), nil
	}

	piTableAlias := query.AppendPictureItemAlias(
		query.AppendItemParentCacheAlias(alias, "d"), "i",
	)

	return goqu.COUNT(
		goqu.DISTINCT(goqu.T(piTableAlias).Col(schema.PictureItemTablePictureIDColName)),
	), nil
}

func (s DescendantPicturesCountColumn) GroupByExpr() any {
	return nil
}

type ChildsCountColumn struct {
	groupsFor schema.ItemTableItemTypeID
	exclude   int64
	db        *goqu.Database
}

func (s ChildsCountColumn) SelectExpr(alias, _ string) (AliaseableExpression, error) {
	options := query.ItemParentListOptions{
		ParentIDExpr: goqu.T(alias).Col(schema.ItemTableIDColName),
	}

	if s.groupsFor != 0 {
		options.ChildItems = &query.ItemListOptions{
			IsGroup:              true,
			ParentTypesOf:        s.groupsFor,
			ExcludeSelfAndChilds: s.exclude,
		}
	}

	sqSelect, err := options.CountSelect(s.db, query.ItemParentAlias)
	if err != nil {
		return nil, fmt.Errorf("items.SelectExpr: count children: %w", err)
	}

	return goqu.L("?", sqSelect), nil
}

func (s ChildsCountColumn) GroupByExpr() any {
	return nil
}

type ParentsCountColumn struct {
	db *goqu.Database
}

func (s ParentsCountColumn) SelectExpr(alias, _ string) (AliaseableExpression, error) {
	options := query.ItemParentListOptions{
		ItemIDExpr: goqu.T(alias).Col(schema.ItemTableIDColName),
	}

	sqSelect, err := options.CountSelect(s.db, query.ItemParentAlias)
	if err != nil {
		return nil, fmt.Errorf("items.SelectExpr: count parents: %w", err)
	}

	return goqu.L("?", sqSelect), nil
}

func (s ParentsCountColumn) GroupByExpr() any {
	return nil
}

type TextstorageRefColumn struct {
	db  *goqu.Database
	col string
}

func (s TextstorageRefColumn) SelectExpr(alias, lang string) (AliaseableExpression, error) {
	ilAlias := alias + "_" + s.col

	orderExpr, err := langPriorityOrderExpr(
		goqu.T(ilAlias).Col(schema.ItemLanguageTableLanguageColName),
		lang,
	)
	if err != nil {
		return nil, err
	}

	return goqu.L("?", s.db.Select(schema.TextstorageTextTableTextCol).
			From(schema.ItemLanguageTable.As(ilAlias)).
			Join(
				schema.TextstorageTextTable,
				goqu.On(goqu.T(ilAlias).Col(s.col).Eq(schema.TextstorageTextTableIDCol)),
			).
			Where(
				goqu.T(ilAlias).
					Col(schema.ItemLanguageTableItemIDColName).
					Eq(goqu.T(alias).Col(schema.ItemTableIDColName)),
				schema.Length(schema.TextstorageTextTableTextCol).Gt(0),
			).
			Order(orderExpr).
			Limit(1)),
		nil
}

func (s TextstorageRefColumn) GroupByExpr() any {
	return nil
}

type NameDefaultColumn struct {
	db *goqu.Database
}

// SelectExpr selects the item's original name ("xx") when it differs from the cached
// display name and an empty string otherwise. It requires the same cache join as
// NameOnlyColumn.SelectExpr.
func (s NameDefaultColumn) SelectExpr(alias, _ string) (AliaseableExpression, error) {
	il1Alias := alias + "il1"
	il1AliasTable := goqu.T(il1Alias)
	joinAlias := itemLanguageCacheJoinAlias(alias)

	return goqu.COALESCE(
		s.db.Select(il1AliasTable.Col(schema.ItemLanguageTableNameColName)).
			From(schema.ItemLanguageTable.As(il1Alias)).
			Where(
				il1AliasTable.Col(schema.ItemLanguageTableItemIDColName).
					Eq(goqu.T(alias).Col(schema.ItemTableIDColName)),
				il1AliasTable.Col(schema.ItemLanguageTableLanguageColName).
					Eq(schema.DefaultLanguageCode),
				il1AliasTable.Col(schema.ItemLanguageTableNameColName).
					Neq(goqu.T(joinAlias).Col(schema.ItemLanguageCacheTableNameColName)),
			).
			Limit(1),
		goqu.V(""),
	), nil
}

func (s NameDefaultColumn) GroupByExpr() any {
	return nil
}

type NameOnlyColumn struct {
	DB *goqu.Database
}

// itemLanguageCacheJoinAlias is the alias LeftJoinItemLanguageCache joins item_language_cache
// under for a given item table alias - shared with NameOnlyColumn.SelectExpr so the two agree on
// where to find it without the Column interface needing to carry join information itself.
func itemLanguageCacheJoinAlias(alias string) string {
	return alias + "_ilc"
}

// LeftJoinItemLanguageCache LEFT JOINs item_language_cache under itemLanguageCacheJoinAlias(alias),
// scoped to the normalized cache language - matching what NameOnlyColumn.SelectExpr expects to
// find there. Every caller of NameOnlyColumn.SelectExpr(alias, lang) (directly, or indirectly via
// Repository.List/s.nameColumn/s.nameOnlyColumn) must add this join for that exact alias first;
// SelectExpr itself has no way to add it, since it only returns an expression, not a query to
// mutate. Exported because callers outside this package (pictures, attrs, the grpc map handler)
// build their own item-name queries via NameOnlyColumn directly.
func LeftJoinItemLanguageCache(
	sqSelect *goqu.SelectDataset, alias, lang string,
) *goqu.SelectDataset {
	joinAlias := itemLanguageCacheJoinAlias(alias)
	cacheLang := NormalizeCacheLanguage(lang)

	return sqSelect.LeftJoin(
		schema.ItemLanguageCacheTable.As(joinAlias),
		goqu.On(
			goqu.T(joinAlias).Col(schema.ItemLanguageCacheTableItemIDColName).
				Eq(goqu.T(alias).Col(schema.ItemTableIDColName)),
			goqu.T(joinAlias).Col(schema.ItemLanguageCacheTableLanguageColName).Eq(cacheLang),
		),
	)
}

// GroupByItemLanguageCacheCols returns item_language_cache's full primary key for the join under
// alias - Postgres only allows using another column of a joined table (here, .name) outside an
// aggregate when that table's own declared primary key is listed in GROUP BY. Callers that build
// a query with any GROUP BY at all (see Repository.List, ItemParentSelect, TopUserBrands) must
// append these; callers with no GROUP BY at all don't need it - a plain joined column is fine on
// its own as long as nothing else in that query forces group-by/aggregate semantics.
func GroupByItemLanguageCacheCols(alias string) []any {
	joinAlias := itemLanguageCacheJoinAlias(alias)

	return []any{
		goqu.T(joinAlias).Col(schema.ItemLanguageCacheTableItemIDColName),
		goqu.T(joinAlias).Col(schema.ItemLanguageCacheTableLanguageColName),
	}
}

func (s NameOnlyColumn) SelectExpr(alias, _ string) (AliaseableExpression, error) {
	joinAlias := itemLanguageCacheJoinAlias(alias)

	// The caller is expected to have already LEFT JOINed item_language_cache under joinAlias
	// (LeftJoinItemLanguageCache), filtered to this row's normalized language - at most one
	// matching row. No fallback to the legacy item.name column: item_language is the single
	// source of truth for display names (same as NameDefaultColumn), so no cached row reads as ""
	// rather than reviving a stale item.name.
	return goqu.COALESCE(
		goqu.T(joinAlias).Col(schema.ItemLanguageCacheTableNameColName),
		goqu.V(""),
	), nil
}

func (s NameOnlyColumn) GroupByExpr() any {
	return nil
}

type CommentsAttentionsCountColumn struct {
	db *goqu.Database
}

func (s CommentsAttentionsCountColumn) SelectExpr(
	alias, _ string,
) (AliaseableExpression, error) {
	opts := query.CommentMessageListOptions{
		Attention:   schema.CommentMessageModeratorAttentionRequired,
		CommentType: schema.CommentMessageTypeIDPictures,
		PictureItems: &query.PictureItemListOptions{
			ItemParentCacheAncestor: &query.ItemParentCacheListOptions{
				ParentIDExpr: goqu.T(alias).Col(schema.ItemTableIDColName),
			},
		},
	}

	sqSelect, err := opts.CountSelect(s.db, query.CommentMessageAlias)
	if err != nil {
		return nil, fmt.Errorf("items.SelectExpr: count comment alerts: %w", err)
	}

	return goqu.L("?", sqSelect), nil
}

func (s CommentsAttentionsCountColumn) GroupByExpr() any {
	return nil
}

type StatusPicturesCountColumn struct {
	typeID schema.PictureItemType
	status schema.PictureStatus
	db     *goqu.Database
}

func (s StatusPicturesCountColumn) SelectExpr(
	alias, _ string,
) (AliaseableExpression, error) {
	opts := query.PictureListOptions{
		Status: s.status,
		PictureItem: &query.PictureItemListOptions{
			TypeID: s.typeID,
			ItemParentCacheAncestor: &query.ItemParentCacheListOptions{
				ParentIDExpr: goqu.T(alias).Col(schema.ItemTableIDColName),
			},
		},
	}

	sqSelect, err := opts.CountSelect(s.db, query.PictureAlias)
	if err != nil {
		return nil, fmt.Errorf("items.SelectExpr: count pictures by status: %w", err)
	}

	return goqu.L("?", sqSelect), nil
}

func (s StatusPicturesCountColumn) GroupByExpr() any {
	return nil
}

type ExactPicturesCountColumn struct {
	db *goqu.Database
}

func (s ExactPicturesCountColumn) SelectExpr(alias, _ string) (AliaseableExpression, error) {
	opts := query.PictureListOptions{
		PictureItem: &query.PictureItemListOptions{
			ItemIDExpr: goqu.T(alias).Col(schema.ItemTableIDColName),
		},
	}

	sqSelect, err := opts.CountSelect(s.db, query.PictureAlias)
	if err != nil {
		return nil, fmt.Errorf("items.SelectExpr: count exact pictures: %w", err)
	}

	return goqu.L("?", sqSelect), nil
}

func (s ExactPicturesCountColumn) GroupByExpr() any {
	return nil
}

type MostsActiveColumn struct {
	mostsMinCarsCount int
	db                *goqu.Database
}

func (s MostsActiveColumn) SelectExpr(alias, _ string) (AliaseableExpression, error) {
	opts := query.ItemParentCacheListOptions{
		ItemsByParentID: &query.ItemListOptions{
			ItemIDExpr: goqu.T(alias).Col(schema.ItemTableIDColName),
		},
	}

	sqSelect, err := opts.CountSelect(s.db, query.ItemParentCacheAlias)
	if err != nil {
		return nil, fmt.Errorf("items.SelectExpr: count active rankings: %w", err)
	}

	return goqu.L("? >= ?", sqSelect, s.mostsMinCarsCount), nil
}

func (s MostsActiveColumn) GroupByExpr() any {
	return nil
}

type DescendantsParentsCountColumn struct{}

func (s DescendantsParentsCountColumn) SelectExpr(
	alias, _ string,
) (AliaseableExpression, error) {
	cAlias := query.AppendItemParentAlias(
		query.AppendItemParentCacheAlias(alias, "d"), "p",
	)

	return goqu.COUNT(goqu.DISTINCT(goqu.T(cAlias).Col(schema.ItemParentTableParentIDColName))), nil
}

func (s DescendantsParentsCountColumn) GroupByExpr() any {
	return nil
}

type NewDescendantsParentsCountColumn struct{}

func (s NewDescendantsParentsCountColumn) SelectExpr(
	alias, _ string,
) (AliaseableExpression, error) {
	cAlias := query.AppendItemAlias(
		query.AppendItemParentAlias(
			query.AppendItemParentCacheAlias(alias, "d"), "p",
		),
		"p",
	)
	cAliasTable := goqu.T(cAlias)

	return goqu.L(
		"COUNT(DISTINCT ?) FILTER (WHERE ?)",
		cAliasTable.Col(schema.ItemTableIDColName),
		cAliasTable.Col(schema.ItemTableCreatedAtColName).Gt(
			goqu.L("NOW() - INTERVAL ?", fmt.Sprintf("%d DAY", NewDays)),
		),
	), nil
}

func (s NewDescendantsParentsCountColumn) GroupByExpr() any {
	return nil
}

type ChildItemsCountColumn struct{}

func (s ChildItemsCountColumn) SelectExpr(alias, _ string) (AliaseableExpression, error) {
	ipcAlias := query.AppendItemParentAlias(alias, "c")
	ipcAliasTable := goqu.T(ipcAlias)

	return goqu.COUNT(goqu.DISTINCT(ipcAliasTable.Col(schema.ItemParentTableItemIDColName))), nil
}

func (s ChildItemsCountColumn) GroupByExpr() any {
	return nil
}

type NewChildItemsCountColumn struct{}

func (s NewChildItemsCountColumn) SelectExpr(alias, _ string) (AliaseableExpression, error) {
	ipcAlias := query.AppendItemParentAlias(alias, "c")
	ipcAliasTable := goqu.T(ipcAlias)

	return goqu.L(
		"COUNT(DISTINCT ?) FILTER (WHERE ?)",
		ipcAliasTable.Col(schema.ItemParentTableItemIDColName),
		ipcAliasTable.Col(schema.ItemParentTableTimestampColName).Gt(
			goqu.L("NOW() - INTERVAL ?", fmt.Sprintf("%d DAY", NewDays)),
		),
	), nil
}

func (s NewChildItemsCountColumn) GroupByExpr() any {
	return nil
}

type SimpleColumn struct {
	col string
}

func (s SimpleColumn) SelectExpr(alias, _ string) (AliaseableExpression, error) {
	return goqu.T(alias).Col(s.col), nil
}

func (s SimpleColumn) GroupByExpr() any {
	return nil
}

type SpecNameColumn struct{}

func (s SpecNameColumn) SelectExpr(_, _ string) (AliaseableExpression, error) {
	return schema.SpecTableNameCol, nil
}

func (s SpecNameColumn) GroupByExpr() any {
	return schema.SpecTableNameCol
}

type SpecShortNameColumn struct{}

func (s SpecShortNameColumn) SelectExpr(_, _ string) (AliaseableExpression, error) {
	return schema.SpecTableShortNameCol, nil
}

func (s SpecShortNameColumn) GroupByExpr() any {
	return schema.SpecTableShortNameCol
}

type StarCountColumn struct{}

func (s StarCountColumn) SelectExpr(_, _ string) (AliaseableExpression, error) {
	return goqu.COUNT(goqu.Star()), nil
}

func (s StarCountColumn) GroupByExpr() any {
	return nil
}

type ItemParentParentTimestampColumn struct{}

func (s ItemParentParentTimestampColumn) SelectExpr(
	_, _ string,
) (AliaseableExpression, error) {
	return goqu.MAX(
			goqu.T(query.AppendItemParentAlias(query.ItemAlias, "p")).
				Col(schema.ItemParentTableTimestampColName),
		),
		nil
}

func (s ItemParentParentTimestampColumn) GroupByExpr() any {
	return nil
}

type AttrsUserValuesUpdateDateColumn struct{}

func (s AttrsUserValuesUpdateDateColumn) SelectExpr(
	_, _ string,
) (AliaseableExpression, error) {
	return goqu.MAX(
			goqu.T(query.AppendAttrsUserValuesAlias(query.ItemAlias)).
				Col(schema.AttrsUserValuesTableUpdateDateColName),
		),
		nil
}

func (s AttrsUserValuesUpdateDateColumn) GroupByExpr() any {
	return nil
}

type HasChildSpecsColumn struct {
	db *goqu.Database
}

func (s HasChildSpecsColumn) SelectExpr(alias, _ string) (AliaseableExpression, error) {
	return goqu.Func(sqlExists,
		s.db.Select(goqu.V(true)).
			From(schema.ItemParentTable).
			Join(schema.AttrsValuesTable, goqu.On(
				schema.ItemParentTableItemIDCol.Eq(schema.AttrsValuesTableItemIDCol),
			)).
			Where(schema.ItemParentTableParentIDCol.Eq(goqu.T(alias).Col(schema.ItemTableIDColName))).
			Limit(1),
	), nil
}

func (s HasChildSpecsColumn) GroupByExpr() any {
	return nil
}

type HasSpecsColumn struct {
	db *goqu.Database
}

func (s HasSpecsColumn) SelectExpr(alias, _ string) (AliaseableExpression, error) {
	return goqu.Func(sqlExists,
		s.db.Select(goqu.V(true)).
			From(schema.AttrsValuesTable).
			Where(schema.AttrsValuesTableItemIDCol.Eq(goqu.T(alias).Col(schema.ItemTableIDColName))).
			Limit(1),
	), nil
}

func (s HasSpecsColumn) GroupByExpr() any {
	return nil
}
