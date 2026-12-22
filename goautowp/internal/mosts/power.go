package mosts

import (
	"context"
	"fmt"
	"html"
	"strconv"
	"strings"

	"github.com/autowp/goautowp/internal/attrs"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	"github.com/nicksnyder/go-i18n/v2/i18n"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
	"golang.org/x/text/number"
)

const cm3PerLiter = 1000

type Power struct {
	OrderAsc                  bool
	PowerAttribute            int64
	TurboAttribute            int64
	VolumeAttribute           int64
	CylindersLayoutAttribute  int64
	CylindersCountAttribute   int64
	ValvePerCylinderAttribute int64
}

func (s Power) Items(
	ctx context.Context,
	db *goqu.Database,
	attrsRepository *attrs.Repository,
	listOptions *query.ItemListOptions,
	lang string,
) (*MostData, error) {
	powerAttr, err := attrsRepository.Attribute(ctx, s.PowerAttribute)
	if err != nil {
		return nil, fmt.Errorf("mosts.Power.Items: Attribute: %w", err)
	}

	if powerAttr == nil {
		return nil, errAttributeNotFound
	}

	valueTable, err := attrs.ValueTableByType(powerAttr.TypeID.AttributeTypeID)
	if err != nil {
		return nil, fmt.Errorf("mosts.Power.Items: ValueTableByType: %w", err)
	}

	orderExpr := valueTable.ValueCol.Desc()
	if s.OrderAsc {
		orderExpr = valueTable.ValueCol.Asc()
	}

	sqSelect, err := listOptions.Select(db, query.ItemAlias)
	if err != nil {
		return nil, fmt.Errorf("mosts.Power.Items: Select: %w", err)
	}

	iAliasTable := goqu.T(query.ItemAlias)
	itemIDCol := iAliasTable.Col(schema.ItemTableIDColName)

	var ranked []struct {
		ID    int64 `db:"id"`
		Power int32 `db:"value"`
	}

	err = sqSelect.
		Select(itemIDCol, valueTable.ValueCol).
		Join(valueTable.Table, goqu.On(itemIDCol.Eq(valueTable.ItemIDCol))).
		Where(
			valueTable.AttributeIDCol.Eq(s.PowerAttribute),
			valueTable.ValueCol.Gt(0),
		).
		Order(orderExpr, itemIDCol.Asc()).
		GroupBy(itemIDCol, valueTable.ValueCol).
		Limit(uint(listOptions.Limit)).
		ScanStructsContext(ctx, &ranked)
	if err != nil {
		return nil, fmt.Errorf("mosts.Power.Items: scan rows: %w", err)
	}

	labels, err := localizePower(attrsRepository.Localizer(lang))
	if err != nil {
		return nil, err
	}

	attributes := [...]int64{
		s.TurboAttribute,
		s.VolumeAttribute,
		s.CylindersLayoutAttribute,
		s.CylindersCountAttribute,
		s.ValvePerCylinderAttribute,
	}

	requests := make([]schema.AttrsValueRow, 0, len(ranked)*len(attributes))
	for _, car := range ranked {
		for _, attribute := range attributes {
			requests = append(
				requests,
				schema.AttrsValueRow{ItemID: car.ID, AttributeID: attribute},
			)
		}
	}

	details, err := attrsRepository.ActualValuesText(ctx, requests, lang)
	if err != nil {
		return nil, fmt.Errorf("mosts.Power.Items: load engine details: %w", err)
	}

	printer := message.NewPrinter(language.Make(lang))

	result := make([]MostDataCar, 0, len(ranked))
	for index, car := range ranked {
		values := make(map[int64]attrs.ValueText, len(attributes))
		for offset, attribute := range attributes {
			values[attribute] = details[index*len(attributes)+offset]
		}

		result = append(result, MostDataCar{
			ItemID:    car.ID,
			ValueHTML: s.formatEngine(labels, printer.Sprint(number.Decimal(car.Power)), values),
		})
	}

	return &MostData{
		UnitID: 0,
		Cars:   result,
	}, nil
}

func (s Power) formatEngine(
	labels powerLabels,
	power string,
	values map[int64]attrs.ValueText,
) string {
	turbo := values[s.TurboAttribute]
	cyl := s.cylinders(
		values[s.CylindersLayoutAttribute].Text,
		values[s.CylindersCountAttribute].Value.IntValue,
		values[s.ValvePerCylinderAttribute].Value.IntValue,
	)

	return labels.formatPower(
		power,
		cyl,
		labels.turboDescription(turbo.Text, turbo.Value.ListValue),
		values[s.VolumeAttribute].Value.IntValue,
	)
}

func (l powerLabels) turboDescription(turbo string, ids []int64) string {
	for _, turboValueItem := range ids {
		switch turboValueItem {
		case schema.EngineTurboNone:
			turbo = ""
		case schema.EngineTurboYes:
			turbo = l.turbo
		default:
			if len(turbo) > 0 {
				turbo = l.turbo + " " + turbo
			}
		}
	}

	return turbo
}

func (s Power) cylinders(layout string, cylinders, valvePerCylinder int32) string {
	var result string

	if len(layout) > 0 {
		if cylinders > 0 {
			result = layout + strconv.FormatInt(int64(cylinders), 10)
		} else {
			result = layout + "?"
		}
	} else {
		if cylinders > 0 {
			result = strconv.FormatInt(int64(cylinders), 10)
		} else {
			result = ""
		}
	}

	if valvePerCylinder > 0 {
		result += "/" + strconv.FormatInt(int64(valvePerCylinder), 10)
	}

	return result
}

func (l powerLabels) formatPower(value, cyl, turbo string, volume int32) string {
	valueHTML := value
	valueHTML += ` <span class="unit">` + html.EscapeString(l.hp) + `</span>`

	if len(cyl) > 0 || len(turbo) > 0 || volume > 0 {
		components := make([]string, 0)

		if len(cyl) > 0 {
			components = append(components, html.EscapeString(cyl))
		}

		if volume > 0 {
			components = append(
				components,
				fmt.Sprintf(
					`%0.1f <span class="unit">%s</span>`,
					float64(volume)/cm3PerLiter, html.EscapeString(l.liter),
				),
			)
		}

		if len(turbo) > 0 {
			components = append(components, html.EscapeString(turbo))
		}

		valueHTML += `<p class="note">` + strings.Join(components, ", ") + "</p>"
	}

	return valueHTML
}

type powerLabels struct {
	hp, liter, turbo string
}

func localizePower(localizer *i18n.Localizer) (powerLabels, error) {
	hp, err := localizer.Localize(&i18n.LocalizeConfig{MessageID: "specs/unit/5/abbr"})
	if err != nil {
		return powerLabels{}, fmt.Errorf("localize horsepower: %w", err)
	}

	liter, err := localizer.Localize(&i18n.LocalizeConfig{MessageID: "specs/unit/12/abbr"})
	if err != nil {
		return powerLabels{}, fmt.Errorf("localize liter: %w", err)
	}

	turbo, err := localizer.Localize(&i18n.LocalizeConfig{MessageID: "specs/attrs/22/99"})
	if err != nil {
		return powerLabels{}, fmt.Errorf("localize turbo: %w", err)
	}

	return powerLabels{hp: hp, liter: liter, turbo: turbo}, nil
}
