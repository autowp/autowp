package items

import (
	"database/sql"
	"fmt"
	"sort"

	"github.com/autowp/goautowp/internal/schema"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

type itemScanRow struct {
	item              Item
	groupID, position int64
	specName          sql.NullString
	specShortName     sql.NullString
	description       sql.NullString
	fullText          sql.NullString
	fullName          sql.NullString
}

func scanItemRows(rows *sql.Rows) ([]*Item, []int64, error) {
	columnNames, err := rows.Columns()
	if err != nil {
		return nil, nil, fmt.Errorf("items.scanItemRows: Columns: %w", err)
	}

	var (
		row    itemScanRow
		result []*Item
		groups []int64
	)

	// The projection is fixed for this result set. Bind it once and copy each scanned item.
	destinations := make([]any, len(columnNames))
	for i, name := range columnNames {
		destinations[i] = row.destination(name)
	}

	for rows.Next() {
		if err = rows.Scan(destinations...); err != nil {
			return nil, nil, fmt.Errorf("items.scanItemRows: scan row: %w", err)
		}

		result = append(result, row.snapshot())
		groups = append(groups, row.groupID)
	}

	if err = rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("items.scanItemRows: iterate rows: %w", err)
	}

	return result, groups, nil
}

func (r *itemScanRow) snapshot() *Item {
	item := r.item
	item.SpecName = r.specName.String
	item.SpecShortName = r.specShortName.String
	item.Description = r.description.String
	item.FullText = r.fullText.String
	item.FullName = r.fullName.String

	return &item
}

func (r *itemScanRow) destination(name string) any {
	switch name {
	case schema.ItemTableIDColName:
		return &r.item.ID
	case schema.ItemTableCatnameColName:
		return &r.item.Catname
	case schema.ItemTableFullNameColName:
		return &r.fullName
	case schema.ItemTableEngineItemIDColName:
		return &r.item.EngineItemID
	case schema.ItemTableEngineInheritColName:
		return &r.item.EngineInherit
	case schema.ItemTableItemTypeIDColName:
		return &r.item.ItemTypeID
	case schema.ItemTableIsGroupColName:
		return &r.item.IsGroup
	case schema.ItemTableIsConceptColName:
		return &r.item.IsConcept
	case schema.ItemTableIsConceptInheritColName:
		return &r.item.IsConceptInherit
	case schema.ItemTableSpecIDColName:
		return &r.item.SpecID
	case schema.ItemTableSpecInheritColName:
		return &r.item.SpecInherit
	case schema.ItemTableBeginYearColName:
		return &r.item.BeginYear
	case schema.ItemTableEndYearColName:
		return &r.item.EndYear
	case schema.ItemTableBeginMonthColName:
		return &r.item.BeginMonth
	case schema.ItemTableEndMonthColName:
		return &r.item.EndMonth
	case schema.ItemTableBeginModelYearColName:
		return &r.item.BeginModelYear
	case schema.ItemTableEndModelYearColName:
		return &r.item.EndModelYear
	case schema.ItemTableBeginModelYearFractionColName:
		return &r.item.BeginModelYearFraction
	case schema.ItemTableEndModelYearFractionColName:
		return &r.item.EndModelYearFraction
	case schema.ItemTableTodayColName:
		return &r.item.Today
	case schema.ItemTableBodyColName:
		return &r.item.Body
	case schema.ItemTableLogoIDColName:
		return &r.item.LogoID
	case schema.ItemTableProducedColName:
		return &r.item.Produced
	case schema.ItemTableProducedExactlyColName:
		return &r.item.ProducedExactly
	default:
		return r.projectionDestination(name)
	}
}

func (r *itemScanRow) projectionDestination(name string) any {
	switch name {
	case batchGroupAlias:
		return &r.groupID
	case batchPositionAlias:
		return &r.position
	case colNameOnly:
		return &r.item.NameOnly
	case colNameDefault:
		return &r.item.NameDefault
	case colDescription:
		return &r.description
	case colFullText:
		return &r.fullText
	case colDescendantsParentsCount:
		return &r.item.DescendantsParentsCount
	case colNewDescendantsParentsCount:
		return &r.item.NewDescendantsParentsCount
	case colDescendantsCount:
		return &r.item.DescendantsCount
	case colNewDescendantsCount:
		return &r.item.NewDescendantsCount
	case colChildItemsCount:
		return &r.item.ChildItemsCount
	case colNewChildItemsCount:
		return &r.item.NewChildItemsCount
	case colSpecName:
		return &r.specName
	case colSpecShortName:
		return &r.specShortName
	case colDescendantPicturesCount:
		return &r.item.DescendantPicturesCount
	case colChildsCount:
		return &r.item.ChildsCount
	case colParentsCount:
		return &r.item.ParentsCount
	case colDescendantTwinsGroupsCount:
		return &r.item.DescendantTwinsGroupsCount
	case colInboxPicturesCount:
		return &r.item.InboxPicturesCount
	case colMostsActive:
		return &r.item.MostsActive
	case colCommentsAttentionsCount:
		return &r.item.CommentsAttentionsCount
	case colAcceptedPicturesCount:
		return &r.item.AcceptedPicturesCount
	case colExactPicturesCount:
		return &r.item.ExactPicturesCount
	case colHasChildSpecs:
		return &r.item.HasChildSpecs
	case colHasSpecs:
		return &r.item.HasSpecs
	default:
		return nil
	}
}

func sortItemsByName(result []*Item, lang string) {
	tag := language.English

	switch lang {
	case schema.RussianLanguageCode:
		tag = language.Russian
	case schema.SimplifiedChineseLanguageCode:
		tag = language.SimplifiedChinese
	case schema.FrenchLanguageCode:
		tag = language.French
	case schema.SpanishLanguageCode:
		tag = language.Spanish
	case schema.UkrainianLanguageCode:
		tag = language.Ukrainian
	case schema.BelarusianLanguageCode:
		tag = language.Russian
	case schema.PortugueseBrazilianLanguageCode:
		tag = language.BrazilianPortuguese
	case schema.HebrewLanguageCode:
		tag = language.Hebrew
	}

	cl := collate.New(tag, collate.IgnoreCase, collate.IgnoreDiacritics)

	sort.SliceStable(result, func(i, j int) bool {
		iName := result[i].NameOnly
		jName := result[j].NameOnly

		switch lang {
		case schema.RussianLanguageCode, schema.UkrainianLanguageCode, schema.BelarusianLanguageCode:
			aIsCyrillic := CyrillicRegexp.MatchString(iName)
			bIsCyrillic := CyrillicRegexp.MatchString(jName)

			if aIsCyrillic != bIsCyrillic {
				return aIsCyrillic
			}
		case schema.SimplifiedChineseLanguageCode:
			aIsHan := HanRegexp.MatchString(iName)
			bIsHan := HanRegexp.MatchString(jName)

			if aIsHan != bIsHan {
				return aIsHan
			}
		}

		return cl.CompareString(iName, jName) == -1
	})
}
