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

	var itemIDs []int64

	err = sqSelect.
		Select(itemIDCol).
		Join(valueTable.Table, goqu.On(itemIDCol.Eq(valueTable.ItemIDCol))).
		Where(
			valueTable.AttributeIDCol.Eq(s.PowerAttribute),
			valueTable.ValueCol.Gt(0),
		).
		Order(orderExpr).
		GroupBy(itemIDCol, valueTable.ValueCol).
		Limit(uint(listOptions.Limit)).
		ScanValsContext(ctx, &itemIDs)
	if err != nil {
		return nil, fmt.Errorf("mosts.Power.Items: scan rows: %w", err)
	}

	labels, err := localizePower(attrsRepository.Localizer(lang))
	if err != nil {
		return nil, err
	}

	result := make([]MostDataCar, 0, len(itemIDs))

	for _, itemID := range itemIDs {
		_, value, err := attrsRepository.ActualValueText(ctx, s.PowerAttribute, itemID, lang)
		if err != nil {
			return nil, fmt.Errorf("mosts.Power.Items: load power: %w", err)
		}

		turboValue, turbo, err := attrsRepository.ActualValueText(
			ctx,
			s.TurboAttribute,
			itemID,
			lang,
		)
		if err != nil {
			return nil, fmt.Errorf("mosts.Power.Items: load turbo: %w", err)
		}

		turbo = labels.turboDescription(turbo, turboValue.ListValue)

		volume, err := attrsRepository.ActualValue(ctx, s.VolumeAttribute, itemID)
		if err != nil {
			return nil, fmt.Errorf("mosts.Power.Items: load volume: %w", err)
		}

		_, cylindersLayout, err := attrsRepository.ActualValueText(
			ctx,
			s.CylindersLayoutAttribute,
			itemID,
			lang,
		)
		if err != nil {
			return nil, fmt.Errorf("mosts.Power.Items: load cylinder layout: %w", err)
		}

		cylindersCount, err := attrsRepository.ActualValue(ctx, s.CylindersCountAttribute, itemID)
		if err != nil {
			return nil, fmt.Errorf("mosts.Power.Items: load cylinder count: %w", err)
		}

		valvePerCylinder, err := attrsRepository.ActualValue(
			ctx,
			s.ValvePerCylinderAttribute,
			itemID,
		)
		if err != nil {
			return nil, fmt.Errorf("mosts.Power.Items: load valves per cylinder: %w", err)
		}

		cyl := s.cylinders(cylindersLayout, cylindersCount.IntValue, valvePerCylinder.IntValue)

		valueHTML := labels.formatPower(value, cyl, turbo, volume.IntValue)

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
