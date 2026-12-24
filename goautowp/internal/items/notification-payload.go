package items

import (
	"database/sql"
)

// Keep the queued format independent of database projections. Omitted nullable
// values must remain distinct from explicit zeros and false when rendering a diff.
type notificationPayload struct {
	EngineNames map[int64]map[string]string `json:"engine_names,omitempty"`
	Item        *notificationItem           `json:"item"`
	From        *notificationItem           `json:"from,omitempty"`
	To          *notificationItem           `json:"to,omitempty"`
	Previous    *notificationItem           `json:"previous,omitempty"`
	OldName     string                      `json:"old_name,omitempty"`
	NewName     string                      `json:"new_name,omitempty"`
	Language    string                      `json:"language,omitempty"`
	Changes     []string                    `json:"changes,omitempty"`
}

func (event Notification) payload() notificationPayload {
	return notificationPayload{
		EngineNames: event.EngineNames,
		Item:        snapshotItem(event.Item), From: snapshotItem(event.From), To: snapshotItem(event.To),
		Previous: snapshotItem(event.Previous), OldName: event.OldName, NewName: event.NewName,
		Language: event.Language, Changes: event.Changes,
	}
}

func (p notificationPayload) event() Notification {
	return Notification{
		EngineNames: p.EngineNames,
		Item:        p.Item.item(), From: p.From.item(), To: p.To.item(), Previous: p.Previous.item(),
		OldName: p.OldName, NewName: p.NewName, Language: p.Language, Changes: p.Changes,
	}
}

type notificationItem struct {
	ID                     int64   `json:"id,omitempty"`
	NameOnly               string  `json:"name_only,omitempty"`
	SpecName               string  `json:"spec_name,omitempty"`
	SpecShortName          string  `json:"spec_short_name,omitempty"`
	Catname                *string `json:"catname,omitempty"`
	Body                   string  `json:"body,omitempty"`
	BeginYear              *int32  `json:"begin_year,omitempty"`
	EndYear                *int32  `json:"end_year,omitempty"`
	BeginModelYear         *int32  `json:"begin_model_year,omitempty"`
	EndModelYear           *int32  `json:"end_model_year,omitempty"`
	SpecID                 *int32  `json:"spec_id,omitempty"`
	BeginMonth             *int16  `json:"begin_month,omitempty"`
	EndMonth               *int16  `json:"end_month,omitempty"`
	EngineItemID           *int64  `json:"engine_item_id,omitempty"`
	EngineInherit          bool    `json:"engine_inherit,omitempty"`
	Today                  *bool   `json:"today,omitempty"`
	IsConcept              bool    `json:"is_concept,omitempty"`
	IsConceptInherit       bool    `json:"is_concept_inherit,omitempty"`
	BeginModelYearFraction *string `json:"begin_model_year_fraction,omitempty"`
	EndModelYearFraction   *string `json:"end_model_year_fraction,omitempty"`
	Produced               *int32  `json:"produced,omitempty"`
	ProducedExactly        bool    `json:"produced_exactly,omitempty"`
	IsGroup                bool    `json:"is_group,omitempty"`
	SpecInherit            bool    `json:"spec_inherit,omitempty"`
}

func optional[T any](value T, valid bool) *T {
	if !valid {
		return nil
	}

	return &value
}

func valueOrZero[T any](value *T) T {
	if value == nil {
		var zero T

		return zero
	}

	return *value
}

func notificationString(value *string) sql.NullString {
	return sql.NullString{String: valueOrZero(value), Valid: value != nil}
}

func snapshotItem(row *Item) *notificationItem {
	if row == nil {
		return nil
	}

	return &notificationItem{
		ID:                     row.ID,
		NameOnly:               row.NameOnly,
		SpecName:               row.SpecName,
		SpecShortName:          row.SpecShortName,
		Catname:                optional(row.Catname.String, row.Catname.Valid),
		Body:                   row.Body,
		BeginYear:              optional(row.BeginYear.Int32, row.BeginYear.Valid),
		EndYear:                optional(row.EndYear.Int32, row.EndYear.Valid),
		BeginModelYear:         optional(row.BeginModelYear.Int32, row.BeginModelYear.Valid),
		EndModelYear:           optional(row.EndModelYear.Int32, row.EndModelYear.Valid),
		SpecID:                 optional(row.SpecID.Int32, row.SpecID.Valid),
		BeginMonth:             optional(row.BeginMonth.Int16, row.BeginMonth.Valid),
		EndMonth:               optional(row.EndMonth.Int16, row.EndMonth.Valid),
		EngineItemID:           optional(row.EngineItemID.Int64, row.EngineItemID.Valid),
		EngineInherit:          row.EngineInherit,
		Today:                  optional(row.Today.Bool, row.Today.Valid),
		IsConcept:              row.IsConcept,
		IsConceptInherit:       row.IsConceptInherit,
		BeginModelYearFraction: optional(row.BeginModelYearFraction.String, row.BeginModelYearFraction.Valid),
		EndModelYearFraction:   optional(row.EndModelYearFraction.String, row.EndModelYearFraction.Valid),
		Produced:               optional(row.Produced.Int32, row.Produced.Valid),
		ProducedExactly:        row.ProducedExactly,
		IsGroup:                row.IsGroup,
		SpecInherit:            row.SpecInherit,
	}
}

func (data *notificationItem) item() *Item {
	if data == nil {
		return nil
	}

	return &Item{
		NameOnly:      data.NameOnly,
		SpecName:      data.SpecName,
		SpecShortName: data.SpecShortName,
		ID:            data.ID,
		Catname:       notificationString(data.Catname),
		Body:          data.Body,
		BeginYear:     sql.NullInt32{Int32: valueOrZero(data.BeginYear), Valid: data.BeginYear != nil},
		EndYear:       sql.NullInt32{Int32: valueOrZero(data.EndYear), Valid: data.EndYear != nil},
		BeginModelYear: sql.NullInt32{
			Int32: valueOrZero(data.BeginModelYear),
			Valid: data.BeginModelYear != nil,
		},
		EndModelYear:           sql.NullInt32{Int32: valueOrZero(data.EndModelYear), Valid: data.EndModelYear != nil},
		SpecID:                 sql.NullInt32{Int32: valueOrZero(data.SpecID), Valid: data.SpecID != nil},
		BeginMonth:             sql.NullInt16{Int16: valueOrZero(data.BeginMonth), Valid: data.BeginMonth != nil},
		EndMonth:               sql.NullInt16{Int16: valueOrZero(data.EndMonth), Valid: data.EndMonth != nil},
		EngineItemID:           sql.NullInt64{Int64: valueOrZero(data.EngineItemID), Valid: data.EngineItemID != nil},
		EngineInherit:          data.EngineInherit,
		Today:                  sql.NullBool{Bool: valueOrZero(data.Today), Valid: data.Today != nil},
		IsConcept:              data.IsConcept,
		IsConceptInherit:       data.IsConceptInherit,
		BeginModelYearFraction: notificationString(data.BeginModelYearFraction),
		EndModelYearFraction:   notificationString(data.EndModelYearFraction),
		Produced:               sql.NullInt32{Int32: valueOrZero(data.Produced), Valid: data.Produced != nil},
		ProducedExactly:        data.ProducedExactly,
		IsGroup:                data.IsGroup,
		SpecInherit:            data.SpecInherit,
	}
}
