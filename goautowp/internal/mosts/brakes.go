package mosts

import (
	"context"
	"fmt"
	"html"
	"slices"
	"strings"

	"github.com/autowp/goautowp/internal/attrs"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	"github.com/nicksnyder/go-i18n/v2/i18n"
)

type BrakesAxis struct {
	Diameter  int64
	Thickness int64
}

type Brakes struct {
	Front    BrakesAxis
	Rear     BrakesAxis
	OrderAsc bool
}

func (s Brakes) Items(
	ctx context.Context,
	db *goqu.Database,
	attrsRepository *attrs.Repository,
	listOptions *query.ItemListOptions,
	lang string,
) (*MostData, error) {
	rear := s.Rear
	front := s.Front

	const (
		diameterAlias  = "diameter"
		thicknessAlias = "thickness"
	)

	diameterAliasTable := goqu.T(diameterAlias)
	thicknessAliasTable := goqu.T(thicknessAlias)
	iAliasTable := goqu.T(query.ItemAlias)
	itemIDCol := iAliasTable.Col(schema.ItemTableIDColName)
	scoreCol := goqu.C(scoreAlias)

	orderExp := scoreCol.Desc()
	if s.OrderAsc {
		orderExp = scoreCol.Asc()
	}

	selects := make([]*goqu.SelectDataset, 0)

	for _, axis := range []BrakesAxis{rear, front} {
		axisSelect, err := listOptions.Select(db, query.ItemAlias)
		if err != nil {
			return nil, fmt.Errorf("mosts.Brakes.Items: Select: %w", err)
		}

		diameter, err := attrsRepository.Attribute(ctx, axis.Diameter)
		if err != nil {
			return nil, fmt.Errorf("mosts.Brakes.Items: Attribute: %w", err)
		}

		if diameter == nil {
			return nil, errAttributeNotFound
		}

		diameterValueTable, err := attrs.ValueTableByType(diameter.TypeID.AttributeTypeID)
		if err != nil {
			return nil, fmt.Errorf("mosts.Brakes.Items: ValueTableByType: %w", err)
		}

		thickness, err := attrsRepository.Attribute(ctx, axis.Thickness)
		if err != nil {
			return nil, fmt.Errorf("mosts.Brakes.Items: Attribute: %w", err)
		}

		if thickness == nil {
			return nil, errAttributeNotFound
		}

		thicknessValueTable, err := attrs.ValueTableByType(thickness.TypeID.AttributeTypeID)
		if err != nil {
			return nil, fmt.Errorf("mosts.Brakes.Items: ValueTableByType: %w", err)
		}

		axisSelect = axisSelect.Select(
			itemIDCol,
			goqu.L("? * ?",
				diameterAliasTable.Col(diameterValueTable.ValueColName),
				thicknessAliasTable.Col(thicknessValueTable.ValueColName),
			).As(scoreAlias),
		).
			Join(diameterValueTable.Table.As(diameterAlias), goqu.On(
				itemIDCol.Eq(diameterAliasTable.Col(diameterValueTable.ItemIDColName)),
				diameterAliasTable.Col(diameterValueTable.AttributeIDColName).Eq(axis.Diameter),
				diameterAliasTable.Col(diameterValueTable.ValueColName).Gt(0),
			)).
			Join(thicknessValueTable.Table.As(thicknessAlias), goqu.On(
				itemIDCol.Eq(thicknessAliasTable.Col(thicknessValueTable.ItemIDColName)),
				thicknessAliasTable.Col(thicknessValueTable.AttributeIDColName).Eq(axis.Thickness),
				thicknessAliasTable.Col(thicknessValueTable.ValueColName).Gt(0),
			)).
			GroupBy(itemIDCol, scoreCol).
			Order(orderExp, itemIDCol.Asc()).
			Limit(uint(listOptions.Limit))

		selects = append(selects, axisSelect)
	}

	itemIDs, err := rankedIDs(ctx, db, selects, s.OrderAsc, listOptions.Limit)
	if err != nil {
		return nil, err
	}

	unit, err := attrsRepository.Localizer(lang).Localize(&i18n.LocalizeConfig{MessageID: "specs/unit/1/abbr"})
	if err != nil {
		return nil, fmt.Errorf("localize millimeters: %w", err)
	}

	values, err := ratingValues(
		ctx,
		attrsRepository,
		itemIDs,
		lang,
		front.Diameter,
		front.Thickness,
		rear.Diameter,
		rear.Thickness,
	)
	if err != nil {
		return nil, err
	}

	result := make([]MostDataCar, 0, len(itemIDs))
	for _, itemID := range itemIDs {
		valueHTML := s.brakesHTML(values[itemID], unit)
		result = append(result, MostDataCar{
			ItemID:    itemID,
			ValueHTML: valueHTML,
		})
	}

	return &MostData{
		UnitID: 0,
		Cars:   result,
	}, nil
}

func (s Brakes) brakesHTML(values itemValues, unit string) string {
	text := make([]string, 0, 2)

	for _, axis := range []BrakesAxis{s.Front, s.Rear} {
		diameter := values[axis.Diameter]

		thickness := values[axis.Thickness]
		if diameter.Value.FloatValue <= 0 || thickness.Value.FloatValue <= 0 {
			continue
		}

		value := html.EscapeString(diameter.Text) + " × " + html.EscapeString(thickness.Text) +
			` <span class="unit">` + html.EscapeString(unit) + `</span>`
		if !slices.Contains(text, value) {
			text = append(text, value)
		}
	}

	return strings.Join(text, htmlLineBreak)
}
