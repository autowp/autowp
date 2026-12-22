package mosts

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/autowp/goautowp/internal/attrs"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
)

type WheelAxis struct {
	Tyrewidth  int64
	Tyreseries int64
	Radius     int64
}

type Wheelsize struct {
	Front    WheelAxis
	Rear     WheelAxis
	OrderAsc bool
}

func (s Wheelsize) Items(
	ctx context.Context,
	db *goqu.Database,
	attrsRepository *attrs.Repository,
	listOptions *query.ItemListOptions,
	lang string,
) (*MostData, error) {
	selects := make([]*goqu.SelectDataset, 0, 2)

	for _, axis := range []WheelAxis{s.Front, s.Rear} {
		axisSelect, err := s.axisSelect(ctx, db, attrsRepository, listOptions, axis)
		if err != nil {
			return nil, err
		}

		selects = append(selects, axisSelect)
	}

	ids, err := rankedIDs(ctx, db, selects, s.OrderAsc, listOptions.Limit)
	if err != nil {
		return nil, err
	}

	values, err := ratingValues(ctx, attrsRepository, ids, lang, s.Front.Tyrewidth, s.Front.Tyreseries, s.Front.Radius,
		s.Rear.Tyrewidth, s.Rear.Tyreseries, s.Rear.Radius)
	if err != nil {
		return nil, err
	}

	result := make([]MostDataCar, 0, len(ids))
	for _, id := range ids {
		result = append(result, MostDataCar{ItemID: id, ValueHTML: s.wheelSizeText(values[id])})
	}

	return &MostData{Cars: result}, nil
}

func (s Wheelsize) axisSelect(ctx context.Context, db *goqu.Database, attrsRepository *attrs.Repository,
	listOptions *query.ItemListOptions, wheel WheelAxis,
) (*goqu.SelectDataset, error) {
	tyrewidth, err := attrsRepository.Attribute(ctx, wheel.Tyrewidth)
	if err != nil {
		return nil, fmt.Errorf("mosts.Wheelsize.Items: tyre width Attribute: %w", err)
	}

	if tyrewidth == nil {
		return nil, errAttributeNotFound
	}

	tyrewidthValueTable, err := attrs.ValueTableByType(tyrewidth.TypeID.AttributeTypeID)
	if err != nil {
		return nil, fmt.Errorf("mosts.Wheelsize.Items: tyre width ValueTableByType: %w", err)
	}

	tyreseries, err := attrsRepository.Attribute(ctx, wheel.Tyreseries)
	if err != nil {
		return nil, fmt.Errorf("mosts.Wheelsize.Items: tyre series Attribute: %w", err)
	}

	if tyreseries == nil {
		return nil, errAttributeNotFound
	}

	tyreseriesValueTable, err := attrs.ValueTableByType(tyreseries.TypeID.AttributeTypeID)
	if err != nil {
		return nil, fmt.Errorf("mosts.Wheelsize.Items: tyre series ValueTableByType: %w", err)
	}

	radius, err := attrsRepository.Attribute(ctx, wheel.Radius)
	if err != nil {
		return nil, fmt.Errorf("mosts.Wheelsize.Items: radius Attribute: %w", err)
	}

	if radius == nil {
		return nil, errAttributeNotFound
	}

	radiusValueTable, err := attrs.ValueTableByType(radius.TypeID.AttributeTypeID)
	if err != nil {
		return nil, fmt.Errorf("mosts.Wheelsize.Items: radius ValueTableByType: %w", err)
	}

	const (
		tyrewidthAlias  = "tyrewidth"
		tyreseriesAlias = "tyreseries"
		radiusAlias     = "radius"
	)

	var (
		tyrewidthAliasTable  = goqu.T(tyrewidthAlias)
		tyreseriesAliasTable = goqu.T(tyreseriesAlias)
		radiusAliasTable     = goqu.T(radiusAlias)

		tyrewidthValCol  = tyrewidthAliasTable.Col(tyrewidthValueTable.ValueColName)
		tyreseriesValCol = tyreseriesAliasTable.Col(tyreseriesValueTable.ValueColName)
		radiusValCol     = radiusAliasTable.Col(radiusValueTable.ValueColName)

		iAliasTable = goqu.T(query.ItemAlias)
		itemIDCol   = iAliasTable.Col(schema.ItemTableIDColName)
	)

	orderCol := goqu.L("0.02 * ? * ? + ? * 25.4", tyrewidthValCol, tyreseriesValCol, radiusValCol)
	orderExpr := orderCol.Desc()

	if s.OrderAsc {
		orderExpr = orderCol.Asc()
	}

	sqSelect, err := listOptions.Select(db, query.ItemAlias)
	if err != nil {
		return nil, fmt.Errorf("mosts.Wheelsize.Items: Select: %w", err)
	}

	return sqSelect.
		Select(itemIDCol, orderCol.As(scoreAlias)).
		Join(tyrewidthValueTable.Table.As(tyrewidthAlias), goqu.On(
			itemIDCol.Eq(tyrewidthAliasTable.Col(tyrewidthValueTable.ItemIDColName)),
			tyrewidthAliasTable.Col(tyrewidthValueTable.AttributeIDColName).Eq(wheel.Tyrewidth),
			tyrewidthValCol.Gt(0),
		)).
		Join(tyreseriesValueTable.Table.As(tyreseriesAlias), goqu.On(
			itemIDCol.Eq(tyreseriesAliasTable.Col(tyreseriesValueTable.ItemIDColName)),
			tyreseriesAliasTable.Col(tyreseriesValueTable.AttributeIDColName).Eq(wheel.Tyreseries),
			tyreseriesValCol.Gt(0),
		)).
		Join(radiusValueTable.Table.As(radiusAlias), goqu.On(
			itemIDCol.Eq(radiusAliasTable.Col(radiusValueTable.ItemIDColName)),
			radiusAliasTable.Col(radiusValueTable.AttributeIDColName).Eq(wheel.Radius),
			radiusValCol.Gt(0),
		)).
		Order(orderExpr, itemIDCol.Asc()).
		GroupBy(itemIDCol, tyrewidthValCol, tyreseriesValCol, radiusValCol).
		Limit(uint(listOptions.Limit)), nil
}

func (s Wheelsize) wheelSizeText(values itemValues) string {
	text := make([]string, 0, 2)

	for _, wheel := range []WheelAxis{s.Front, s.Rear} {
		size := attrs.WheelSize{
			Width:  values[wheel.Tyrewidth].Value.IntValue,
			Series: values[wheel.Tyreseries].Value.IntValue,
			Radius: values[wheel.Radius].Value.FloatValue,
		}

		if size.Width <= 0 || size.Series <= 0 || size.Radius <= 0 {
			continue
		}

		value := size.TyreName()
		if !slices.Contains(text, value) {
			text = append(text, value)
		}
	}

	return strings.Join(text, htmlLineBreak)
}
