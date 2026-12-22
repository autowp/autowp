package items

import (
	"context"
	"fmt"

	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/util"
	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
)

func (s *Repository) listSelect(
	ctx context.Context, options *query.ItemListOptions, fields *ItemFields, orderBy OrderBy, pagination, first bool,
) (*goqu.SelectDataset, *util.Pages, error) {
	var err error

	alias := query.ItemAlias
	aliasTable := goqu.T(alias)

	err = s.isFieldsValid(options, fields, orderBy)
	if err != nil {
		return nil, nil, err
	}

	if options.SortByName && (fields == nil || !fields.NameOnly) {
		return nil, nil, fmt.Errorf("%w: NameOnly for SortByName", errFieldsIsRequired)
	}

	if options.NameFirstChar != "" {
		options = options.Clone()
		options.Language = NormalizeCacheLanguage(options.Language)
	}

	if canAggregateDescendantPictures(options, fields, orderBy) {
		options = options.Clone()
		options.AggregateDescendantPictures = true
	}

	sqSelect, err := options.Select(s.db, alias)
	if err != nil {
		return nil, nil, fmt.Errorf("items.listSelect: Select: %w", err)
	}

	sqSelect = sqSelect.GroupBy(aliasTable.Col(schema.ItemTableIDColName))

	// Must come after GroupBy above: goqu's GroupBy() replaces the clause rather than appending,
	// so an earlier GroupByAppend here (from joinItemLanguageCache) would be wiped out by it.
	sqSelect = s.joinItemLanguageCache(sqSelect, alias, fields, orderBy, options.Language)

	var pages *util.Pages

	outAlias := query.ItemAlias

	if options.Limit > 0 {
		sqSelect, pages, err = s.selectItemPage(ctx, options, orderBy, pagination, first, sqSelect)
		if err != nil {
			return nil, nil, err
		}

		sqSelect, err = s.joinWrappedItems(options, fields, orderBy, sqSelect)
		if err != nil {
			return nil, nil, err
		}

		outAlias = schema.ItemTableName
	} else {
		sqSelect, err = s.selectUnpagedItems(options, fields, orderBy, sqSelect)
		if err != nil {
			return nil, nil, err
		}
	}

	outTable := goqu.T(outAlias)

	if fields != nil && (fields.NameText || fields.NameHTML) {
		sqSelect = sqSelect.LeftJoin(
			schema.SpecTable,
			goqu.On(outTable.Col(schema.ItemTableSpecIDColName).Eq(schema.SpecTableIDCol)),
		)
	}

	return sqSelect, pages, nil
}

func wrappedSelectExpressions(columns map[string]Column, language string) ([]any, error) {
	expressions := make([]any, 0, len(columns))

	for _, column := range toSortedColumns(columns) {
		expr, err := column.col.SelectExpr(query.ItemAlias, language)
		if err != nil {
			return nil, fmt.Errorf("items.wrappedSelectExpressions: SelectExpr: %w", err)
		}

		expressions = append(expressions, expr.As(column.key))
	}

	return expressions, nil
}

func (s *Repository) selectItemPage(
	ctx context.Context,
	options *query.ItemListOptions,
	orderBy OrderBy,
	pagination, first bool,
	sqSelect *goqu.SelectDataset,
) (*goqu.SelectDataset, *util.Pages, error) {
	var pages *util.Pages

	wrappedOrderBy, err := s.wrappedOrderBy(query.ItemAlias, orderBy, options.Language)
	if err != nil {
		return nil, nil, err
	}

	if len(wrappedOrderBy) > 0 {
		sqSelect = sqSelect.Order(stableItemOrder(query.ItemAlias, orderBy, wrappedOrderBy)...)
	}

	paginator, err := util.NewPaginator(sqSelect, options.Limit, options.Page)
	if err != nil {
		return nil, nil, fmt.Errorf("create item paginator: %w", err)
	}

	if pagination {
		pages, err = paginator.GetPages(ctx)
		if err != nil {
			return nil, nil, fmt.Errorf("read item pages: %w", err)
		}
	}

	if first {
		// A first-match selection always uses page one; counting cannot change it.
		sqSelect = sqSelect.Offset(0).Limit(1)
	} else {
		sqSelect, err = paginator.GetCurrentItems(ctx)
		if err != nil {
			return nil, nil, fmt.Errorf("read current items: %w", err)
		}
	}

	return sqSelect, pages, nil
}

func (s *Repository) selectUnpagedItems(
	options *query.ItemListOptions,
	fields *ItemFields,
	orderBy OrderBy,
	sqSelect *goqu.SelectDataset,
) (*goqu.SelectDataset, error) {
	orderByExpr, err := s.orderBy(query.ItemAlias, orderBy, options.Language)
	if err != nil {
		return nil, err
	}

	if len(orderByExpr) > 0 {
		sqSelect = sqSelect.Order(stableItemOrder(query.ItemAlias, orderBy, orderByExpr)...)
	}

	columns := s.columnsByFields(fields, options.AggregateDescendantPictures)

	res := make([]any, 0, len(columns))

	for _, mapItem := range toSortedColumns(columns) {
		expr, err := mapItem.col.SelectExpr(query.ItemAlias, options.Language)
		if err != nil {
			return nil, fmt.Errorf("select item column: %w", err)
		}

		res = append(res, expr.As(mapItem.key))

		groupByExpr := mapItem.col.GroupByExpr()
		if groupByExpr != nil {
			sqSelect = sqSelect.GroupByAppend(groupByExpr)
		}
	}

	sqSelect = sqSelect.Select(res...)

	return sqSelect, nil
}

func (s *Repository) joinWrappedItems(
	options *query.ItemListOptions,
	fields *ItemFields,
	orderBy OrderBy,
	sqSelect *goqu.SelectDataset,
) (*goqu.SelectDataset, error) {
	// implements deferred join pattern
	wrappedAlias := "wrapped"
	wrappedIDCol := goqu.T(wrappedAlias).Col(schema.ItemTableIDColName)
	wrappedColumns := s.wrappedSelectColumns(orderBy)

	wrappedColumnsExpr, err := wrappedSelectExpressions(wrappedColumns, options.Language)
	if err != nil {
		return nil, err
	}

	wrapperColumnsExpr, groupByColumnsExpr, err := s.wrapperExpressions(options, fields, wrappedAlias, wrappedColumns)
	if err != nil {
		return nil, err
	}

	options.Alias = schema.ItemTableName

	wrappedSqSelect := sqSelect

	sqSelect, err = options.Select(s.db, options.Alias)
	if err != nil {
		return nil, fmt.Errorf("build outer item query: %w", err)
	}

	sqSelect = sqSelect.Select(wrapperColumnsExpr...).
		From(schema.ItemTable).
		Join(wrappedSqSelect.Select(wrappedColumnsExpr...).As(wrappedAlias), goqu.On(
			schema.ItemTableIDCol.Eq(wrappedIDCol),
		)).
		GroupBy(schema.ItemTableIDCol).
		GroupByAppend(groupByColumnsExpr...)

	// Must come after the chain above: goqu's From()/GroupBy() replace their clause rather
	// than appending, so an earlier join/GroupByAppend here (from joinItemLanguageCache)
	// would be wiped out by them.
	sqSelect = s.joinItemLanguageCache(sqSelect, options.Alias, fields, orderBy, options.Language)

	wrapperOrderBy, groupBy, err := s.wrapperOrderBy(schema.ItemTableName, wrappedAlias, orderBy, options.Language)
	if err != nil {
		return nil, err
	}

	if len(wrapperOrderBy) > 0 {
		sqSelect = sqSelect.Order(stableItemOrder(schema.ItemTableName, orderBy, wrapperOrderBy)...)
		if len(groupBy) > 0 {
			sqSelect = sqSelect.GroupByAppend(groupBy...)
		}
	}

	return sqSelect, nil
}

func (s *Repository) wrapperExpressions(
	options *query.ItemListOptions,
	fields *ItemFields,
	wrappedAlias string,
	wrappedColumns map[string]Column,
) ([]any, []any, error) {
	wrapperColumns := s.columnsByFields(fields, options.AggregateDescendantPictures)
	wrapperColumnsExpr := make([]any, 0, len(wrapperColumns))
	groupByColumnsExpr := make([]any, 0, len(wrapperColumns))

	for _, mapItem := range toSortedColumns(wrapperColumns) {
		var (
			err  error
			expr AliaseableExpression
		)

		_, isWrapped := wrappedColumns[mapItem.key]
		if isWrapped && mapItem.key != schema.ItemTableIDColName {
			expr = goqu.T(wrappedAlias).Col(mapItem.key)
		} else {
			expr, err = mapItem.col.SelectExpr(schema.ItemTableName, options.Language)
			if err != nil {
				return nil, nil, fmt.Errorf("select wrapper column: %w", err)
			}
		}

		groupByExpr := mapItem.col.GroupByExpr()

		if groupByExpr != nil {
			groupByColumnsExpr = append(groupByColumnsExpr, groupByExpr)
		}

		wrapperColumnsExpr = append(wrapperColumnsExpr, expr.As(mapItem.key))
	}

	return wrapperColumnsExpr, groupByColumnsExpr, nil
}

// Apply the same tie-breaker before LIMIT and when reading the selected page.
func stableItemOrder(alias string, order OrderBy, expressions []exp.OrderedExpression) []exp.OrderedExpression {
	switch order {
	case OrderByDescendantsCount, OrderByDescendantsCountBrands, OrderByDescendantsParentsCount,
		OrderByStarCount, OrderByItemParentParentTimestamp, OrderByChildsCount, OrderByDescendantPicturesCount,
		OrderByAttrsUserValuesUpdateDate, OrderByAge, OrderByName:
		return append(expressions, goqu.T(alias).Col(schema.ItemTableIDColName).Asc())
	case OrderByNone,
		OrderByIDAsc,
		OrderByIDDesc,
		OrderByCreatedAt:
		return expressions
	}

	return expressions
}
