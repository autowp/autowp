package query

import (
	"errors"
	"fmt"
	"strconv"
	"time"

	"cloud.google.com/go/civil"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
)

var errNoTimezone = errors.New("timezone not provided")

const (
	PictureAlias = "p"
)

func AppendPictureAlias(alias string) string {
	return alias + "_" + PictureAlias
}

type PictureListOptions struct {
	VisibleOnly           bool
	ViewerID              int64
	Status                schema.PictureStatus
	Statuses              []schema.PictureStatus
	OwnerID               int64
	PictureItem           *PictureItemListOptions
	ID                    int64
	IDs                   []int64
	IDGt                  int64
	IDLt                  int64
	ExcludeID             int64
	ExcludeIDs            []int64
	HasCopyrights         bool
	HasNoCopyrights       bool
	Limit                 uint32
	Page                  uint32
	AcceptedInDays        int32
	CreatedAt             *civil.Date
	CreatedAtLt           *time.Time
	CreatedAtGte          *time.Time
	AcceptDate            *civil.Date
	AcceptDateLt          *time.Time
	AcceptDateGte         *time.Time
	AddedFrom             *civil.Date
	Timezone              *time.Location
	Identity              string
	CommentTopic          *CommentTopicListOptions
	HasNoComments         bool
	HasPoint              bool
	HasNoPoint            bool
	HasNoPictureItem      bool
	ReplacePicture        *PictureListOptions
	HasNoReplacePicture   bool
	PictureModerVote      *PictureModerVoteListOptions
	HasNoPictureModerVote bool
	DfDistance            *DfDistanceListOptions
	HasSpecialName        bool
	Licenses              []schema.PictureLicense
}

func (s *PictureListOptions) Clone() *PictureListOptions {
	if s == nil {
		return nil
	}

	clone := *s

	clone.PictureItem = s.PictureItem.Clone()
	clone.CreatedAt = s.CreatedAt
	clone.CreatedAtLt = s.CreatedAtLt
	clone.CreatedAtGte = s.CreatedAtGte
	clone.AcceptDate = s.AcceptDate
	clone.AcceptDateLt = s.AcceptDateLt
	clone.AcceptDateGte = s.AcceptDateGte
	clone.AddedFrom = s.AddedFrom
	clone.Timezone = s.Timezone
	clone.CommentTopic = s.CommentTopic.Clone()
	clone.ReplacePicture = s.ReplacePicture.Clone()
	clone.PictureModerVote = s.PictureModerVote.Clone()
	clone.DfDistance = s.DfDistance.Clone()

	return &clone
}

func (s *PictureListOptions) Select(db *goqu.Database, alias string) (*goqu.SelectDataset, error) {
	return s.apply(
		alias,
		db.Select().From(schema.PictureTable.As(alias)),
	)
}

func (s *PictureListOptions) CountSelect(
	db *goqu.Database,
	alias string,
) (*goqu.SelectDataset, error) {
	sqSelect, err := s.Select(db, alias)
	if err != nil {
		return nil, err
	}

	if s.IsIDUnique() {
		return sqSelect.Select(goqu.COUNT(goqu.Star())), nil
	}

	return sqSelect.Select(
		goqu.COUNT(goqu.DISTINCT(goqu.T(alias).Col(schema.PictureTableIDColName))),
	), nil
}

func (s *PictureListOptions) IsIDUnique() bool {
	if s == nil {
		return true
	}

	return (s.PictureItem == nil || s.PictureItem.IsPictureIDUnique()) &&
		s.PictureModerVote == nil &&
		s.DfDistance == nil
}

func (s *PictureListOptions) JoinToIDAndApply(
	srcCol exp.IdentifierExpression, alias string, sqSelect *goqu.SelectDataset,
) (*goqu.SelectDataset, error) {
	if s == nil {
		return sqSelect, nil
	}

	return s.apply(
		alias,
		sqSelect.Join(
			schema.PictureTable.As(alias),
			goqu.On(
				srcCol.Eq(goqu.T(alias).Col(schema.PictureTableIDColName)),
			),
		),
	)
}

func (s *PictureListOptions) PictureItemAlias(alias string, idx int) string {
	return AppendPictureItemAlias(alias, strconv.Itoa(idx))
}

func (s *PictureListOptions) visibility(table exp.IdentifierExpression) exp.Expression {
	public := table.Col(schema.PictureTableStatusColName).In(schema.PictureStatusInbox, schema.PictureStatusAccepted)
	if s.ViewerID == 0 {
		return public
	}

	return goqu.Or(public, table.Col(schema.PictureTableOwnerIDColName).Eq(s.ViewerID))
}

func (s *PictureListOptions) applyPictureFilters(
	sqSelect *goqu.SelectDataset, aliasTable exp.IdentifierExpression,
) *goqu.SelectDataset {
	idCol := aliasTable.Col(schema.PictureTableIDColName)

	sqSelect = s.applyIDFilters(sqSelect, idCol)
	if s.VisibleOnly {
		sqSelect = sqSelect.Where(s.visibility(aliasTable))
	}

	if s.Identity != "" {
		sqSelect = sqSelect.Where(aliasTable.Col(schema.PictureTableIdentityColName).Eq(s.Identity))
	}

	if s.Status != "" {
		sqSelect = sqSelect.Where(aliasTable.Col(schema.PictureTableStatusColName).Eq(s.Status))
	}

	if len(s.Statuses) > 0 {
		sqSelect = sqSelect.Where(aliasTable.Col(schema.PictureTableStatusColName).In(s.Statuses))
	}

	if len(s.Licenses) > 0 {
		sqSelect = sqSelect.Where(aliasTable.Col(schema.PictureTableLicenseIDColName).In(s.Licenses))
	}

	if s.OwnerID != 0 {
		sqSelect = sqSelect.Where(aliasTable.Col(schema.PictureTableOwnerIDColName).Eq(s.OwnerID))
	}

	return sqSelect
}

func (s *PictureListOptions) apply(
	alias string,
	sqSelect *goqu.SelectDataset,
) (*goqu.SelectDataset, error) {
	var (
		err        error
		aliasTable = goqu.T(alias)
		idCol      = aliasTable.Col(schema.PictureTableIDColName)
	)

	sqSelect = s.applyPictureFilters(sqSelect, aliasTable)

	if s.PictureItem != nil {
		sqSelect, err = s.PictureItem.JoinToPictureIDAndApply(
			idCol,
			s.PictureItemAlias(alias, 0),
			sqSelect,
		)
		if err != nil {
			return nil, err
		}
	}

	sqSelect = s.applyHasCopyrights(alias, sqSelect)

	sqSelect, err = s.applyCreatedAt(alias, sqSelect)
	if err != nil {
		return nil, err
	}

	sqSelect, err = s.applyAcceptDate(alias, sqSelect)
	if err != nil {
		return nil, err
	}

	if s.CommentTopic != nil {
		topic := *s.CommentTopic
		topic.TypeID = schema.CommentMessageTypeIDPictures

		sqSelect = topic.JoinToItemIDAndApply(
			idCol,
			AppendCommentTopicAlias(alias),
			sqSelect,
		)
	}

	sqSelect = s.applyHasNoComments(alias, sqSelect)

	if s.HasPoint {
		sqSelect = sqSelect.Where(aliasTable.Col(schema.PictureTablePointColName).IsNotNull())
	}

	if s.HasNoPoint {
		sqSelect = sqSelect.Where(aliasTable.Col(schema.PictureTablePointColName).IsNull())
	}

	sqSelect = s.applyHasNoPictureItem(alias, sqSelect)

	sqSelect, err = s.ReplacePicture.JoinToIDAndApply(
		aliasTable.Col(schema.PictureTableReplacePictureIDColName),
		AppendPictureAlias(alias),
		sqSelect,
	)
	if err != nil {
		return nil, err
	}

	sqSelect = s.applyHasNoReplacePicture(alias, sqSelect)

	sqSelect = s.PictureModerVote.JoinToPictureIDAndApply(
		idCol,
		AppendPictureModerVoteAlias(alias),
		sqSelect,
	)

	if s.HasNoPictureModerVote {
		pmvAlias := alias + "no_pmv"
		pmvAliasTable := goqu.T(pmvAlias)

		sqSelect = sqSelect.LeftJoin(
			schema.PictureModerVoteTable.As(pmvAlias),
			goqu.On(idCol.Eq(pmvAliasTable.Col(schema.PictureModerVoteTablePictureIDColName))),
		).Where(pmvAliasTable.Col(schema.PictureModerVoteTablePictureIDColName).IsNull())
	}

	sqSelect, err = s.DfDistance.JoinToSrcPictureIDAndApply(
		idCol,
		AppendDfDistanceAlias(alias),
		sqSelect,
	)
	if err != nil {
		return nil, err
	}

	if s.HasSpecialName {
		sqSelect = sqSelect.Where(
			aliasTable.Col(schema.PictureTableNameColName).IsNotNull(),
			aliasTable.Col(schema.PictureTableNameColName).Neq(""),
		)
	}

	return sqSelect, nil
}

func (s *PictureListOptions) applyCreatedAt(
	alias string,
	sqSelect *goqu.SelectDataset,
) (*goqu.SelectDataset, error) {
	var (
		err          error
		aliasTable   = goqu.T(alias)
		createdAtCol = aliasTable.Col(schema.PictureTableCreatedAtColName)
	)

	if s.AddedFrom != nil {
		if s.Timezone == nil {
			return nil, errNoTimezone
		}

		sqSelect = sqSelect.Where(
			createdAtCol.Gte(s.AddedFrom.In(s.Timezone).In(time.UTC).Format(time.RFC3339)),
		)
	}

	if s.CreatedAt != nil {
		sqSelect, err = s.setDateFilter(sqSelect, createdAtCol, *s.CreatedAt, s.Timezone)
		if err != nil {
			return nil, err
		}
	}

	if s.CreatedAtLt != nil {
		if s.Timezone == nil {
			return nil, errNoTimezone
		}

		sqSelect = sqSelect.Where(createdAtCol.Lt(s.CreatedAtLt.In(time.UTC).Format(time.RFC3339)))
	}

	if s.CreatedAtGte != nil {
		if s.Timezone == nil {
			return nil, errNoTimezone
		}

		sqSelect = sqSelect.Where(createdAtCol.Gte(s.CreatedAtGte.In(time.UTC).Format(time.RFC3339)))
	}

	return sqSelect, nil
}

func (s *PictureListOptions) applyAcceptDate(
	alias string,
	sqSelect *goqu.SelectDataset,
) (*goqu.SelectDataset, error) {
	var (
		err           error
		aliasTable    = goqu.T(alias)
		acceptDateCol = aliasTable.Col(schema.PictureTableAcceptDatetimeColName)
	)

	if s.AcceptedInDays > 0 {
		sqSelect = sqSelect.Where(
			acceptDateCol.Gt(
				goqu.L("CURRENT_DATE - INTERVAL ?", fmt.Sprintf(dayIntervalFormat, s.AcceptedInDays)),
			),
		)
	}

	if s.AcceptDate != nil {
		sqSelect, err = s.setDateFilter(sqSelect, acceptDateCol, *s.AcceptDate, s.Timezone)
		if err != nil {
			return nil, err
		}
	}

	if s.AcceptDateLt != nil {
		if s.Timezone == nil {
			return nil, errNoTimezone
		}

		sqSelect = sqSelect.Where(
			acceptDateCol.Lt(s.AcceptDateLt.In(time.UTC).Format(time.RFC3339)),
		)
	}

	if s.AcceptDateGte != nil {
		if s.Timezone == nil {
			return nil, errNoTimezone
		}

		sqSelect = sqSelect.Where(
			acceptDateCol.Gte(s.AcceptDateGte.In(time.UTC).Format(time.RFC3339)),
		)
	}

	return sqSelect, nil
}

func (s *PictureListOptions) applyHasNoReplacePicture(
	alias string,
	sqSelect *goqu.SelectDataset,
) *goqu.SelectDataset {
	if !s.HasNoReplacePicture {
		return sqSelect
	}

	return sqSelect.Where(goqu.T(alias).Col(schema.PictureTableReplacePictureIDColName).IsNull())
}

func (s *PictureListOptions) applyHasNoPictureItem(
	alias string,
	sqSelect *goqu.SelectDataset,
) *goqu.SelectDataset {
	if !s.HasNoPictureItem {
		return sqSelect
	}

	idCol := goqu.T(alias).Col(schema.PictureTableIDColName)
	piAlias := alias + "no_pi"
	piAliasTable := goqu.T(piAlias)

	return sqSelect.LeftJoin(
		schema.PictureItemTable.As(piAlias),
		goqu.On(idCol.Eq(piAliasTable.Col(schema.PictureItemTablePictureIDColName))),
	).Where(piAliasTable.Col(schema.PictureItemTablePictureIDColName).IsNull())
}

func (s *PictureListOptions) applyHasNoComments(
	alias string,
	sqSelect *goqu.SelectDataset,
) *goqu.SelectDataset {
	if !s.HasNoComments {
		return sqSelect
	}

	idCol := goqu.T(alias).Col(schema.PictureTableIDColName)
	ctAlias := AppendCommentTopicAlias(alias)

	ctAliasTable := goqu.T(ctAlias)
	if s.CommentTopic != nil {
		return sqSelect.Where(ctAliasTable.Col(schema.CommentTopicTableMessagesColName).Eq(0))
	}

	return sqSelect.LeftJoin(
		schema.CommentTopicTable.As(ctAlias),
		goqu.On(
			idCol.Eq(ctAliasTable.Col(schema.CommentTopicTableItemIDColName)),
			ctAliasTable.Col(schema.CommentTopicTableTypeIDColName).
				Eq(schema.CommentMessageTypeIDPictures),
		),
	).Where(
		goqu.Or(
			ctAliasTable.Col(schema.CommentTopicTableItemIDColName).IsNull(),
			ctAliasTable.Col(schema.CommentTopicTableMessagesColName).Eq(0),
		),
	)
}

func (s *PictureListOptions) applyHasCopyrights(
	alias string,
	sqSelect *goqu.SelectDataset,
) *goqu.SelectDataset {
	if !s.HasCopyrights && !s.HasNoCopyrights {
		return sqSelect
	}

	aliasTable := goqu.T(alias)
	crAlias := alias + "_cr"
	crAliasTable := goqu.T(crAlias)

	onCondition := goqu.On(
		aliasTable.Col(schema.PictureTableCopyrightsTextIDColName).
			Eq(crAliasTable.Col(schema.TextstorageTextTableIDColName)),
	)

	if s.HasCopyrights {
		// A picture can only match if a copyrights row actually exists, so an inner join lets
		// the planner filter rows before the text comparison instead of joining everything.
		return sqSelect.Join(schema.TextstorageTextTable.As(crAlias), onCondition).Where(
			crAliasTable.Col(schema.TextstorageTextTableTextColName).IsNotNull(),
			crAliasTable.Col(schema.TextstorageTextTableTextColName).Neq(""),
		)
	}

	return sqSelect.LeftJoin(schema.TextstorageTextTable.As(crAlias), onCondition).Where(
		goqu.Or(
			crAliasTable.Col(schema.TextstorageTextTableTextColName).IsNull(),
			crAliasTable.Col(schema.TextstorageTextTableTextColName).Eq(""),
		),
	)
}

func (s *PictureListOptions) setDateFilter(
	sqSelect *goqu.SelectDataset,
	column exp.IdentifierExpression,
	date civil.Date,
	timezone *time.Location,
) (*goqu.SelectDataset, error) {
	if s.Timezone == nil {
		return nil, errNoTimezone
	}

	return sqSelect.Where(
		column.Gte(date.In(timezone).In(time.UTC).Format(time.RFC3339)),
		column.Lt(date.In(timezone).AddDate(0, 0, 1).In(time.UTC).Format(time.RFC3339)),
	), nil
}

func (s *PictureListOptions) applyIDFilters(
	sqSelect *goqu.SelectDataset,
	idCol exp.IdentifierExpression,
) *goqu.SelectDataset {
	if s.ID != 0 {
		sqSelect = sqSelect.Where(idCol.Eq(s.ID))
	}

	if len(s.IDs) > 0 {
		sqSelect = sqSelect.Where(idCol.In(s.IDs))
	}

	if s.IDGt != 0 {
		sqSelect = sqSelect.Where(idCol.Gt(s.IDGt))
	}

	if s.IDLt != 0 {
		sqSelect = sqSelect.Where(idCol.Lt(s.IDLt))
	}

	if s.ExcludeID != 0 {
		sqSelect = sqSelect.Where(idCol.Neq(s.ExcludeID))
	}

	if len(s.ExcludeIDs) > 0 {
		sqSelect = sqSelect.Where(idCol.NotIn(s.ExcludeIDs))
	}

	return sqSelect
}
