package pictures

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"  // GIF support
	_ "image/jpeg" // JPEG support
	_ "image/png"  // PNG support
	"io"
	"maps"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"cloud.google.com/go/civil"
	"github.com/autowp/goautowp/internal/comments"
	"github.com/autowp/goautowp/internal/compliance"
	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/duplicatequeue"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/image/sampler"
	"github.com/autowp/goautowp/internal/image/storage"
	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/textstorage"
	"github.com/autowp/goautowp/internal/util"
	"github.com/autowp/goautowp/internal/validation"
	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
	_ "github.com/gen2brain/avif" // AVIF support
	"github.com/paulmach/orb"
	_ "golang.org/x/image/bmp"  // BMP support
	_ "golang.org/x/image/webp" // WEBP support
)

const (
	pictureSelectErrorFormat = "PictureSelect(): %w"
	boolOrFunction           = "BOOL_OR"
)

var (
	errIsAllowedForPictureItemContentOnly = errors.New(
		"is allowed only for picture-item-content",
	)
	errJoinNeededToSortByPerspective = errors.New(
		"can't sort by perspective: need a join with picture_item",
	)
	errJoinNeededToSortByDfDistanceSimilarity = errors.New(
		"can't sort by df-distance-similarity: need a join with df_distance",
	)
	errJoinNeededToSortByPictureModerVote = errors.New(
		"can't sort by df-distance-similarity: need a join with picture_moder_vote",
	)
	errCombinationNotAllowed = errors.New("combination not allowed")
	errImageIDIsNil          = errors.New("image_id is null")
	ErrInvalidImage          = errors.New("invalid image")
	errUnsupportedImageType  = errors.New("unsupported image type")
	errNoRowsReturned        = errors.New("no rows returned")
)

var (
	prefixedPerspectives = []int32{
		schema.PerspectiveInterior, schema.PerspectiveFrontPanel, schema.PerspectiveIDUnderTheHood,
		schema.PerspectiveDashboard, schema.PerspectiveBoot, schema.PerspectiveLogo, schema.PerspectiveMascot,
		schema.PerspectiveSketch, schema.PerspectiveChassis,
	}
	specsTopPerspectives = []int64{
		schema.PerspectiveFrontStrict, schema.PerspectiveFront, schema.Perspective3Div4Left,
		schema.Perspective3Div4Right, schema.PerspectiveLeftStrict, schema.PerspectiveRightStrict,
		schema.PerspectiveBack, schema.PerspectiveRight, schema.PerspectiveLeft, schema.PerspectiveBackStrict,
		schema.PerspectiveInterior,
	}
	specsBottomPerspectives = []int64{
		schema.PerspectiveBackStrict, schema.PerspectiveBack, schema.PerspectiveCutaway, schema.PerspectiveFrontPanel,
		schema.PerspectiveInterior,
	}
	frontPerspectives = []int64{
		schema.Perspective3Div4Left,
		schema.Perspective3Div4Right,
		schema.PerspectiveFront,
	}
)

// DuplicateFinderInputMessage InputMessage.
type DuplicateFinderInputMessage struct {
	PictureID int64  `json:"picture_id"`
	URL       string `json:"url"`
}

type VoteSummary struct {
	Value    int32
	Positive int32
	Negative int32
}

type RatingUser struct {
	OwnerID int64 `db:"owner_id"`
	Volume  int64 `db:"volume"`
}

type RatingFan struct {
	UserID int64 `db:"user_id"`
	Volume int64 `db:"volume"`
}

type Repository struct {
	db                    *goqu.Database
	viewRecorder          *viewRecorder
	imageStorage          *storage.Storage
	textStorageRepository *textstorage.Repository
	itemsRepository       *items.Repository
	complianceRepository  *compliance.Repository
	perspectiveCache      map[int32][]int32
	perspectiveCacheMutex sync.Mutex
	rabbitMQ              string
	dfConfig              config.DuplicateFinderConfig
	afterPictureAccepted  func(ctx context.Context) error

	afterPictureAcceptedAchievements func(ctx context.Context, ownerID sql.NullInt64, moderatorID int64) error
	afterPictureQueuedForRemoval     func(ctx context.Context, moderatorID int64) error
}

type PictureFields struct {
	NameText bool
}

type OrderBy = int

const (
	OrderByNone OrderBy = iota
	OrderByCreatedAtDesc
	OrderByCreatedAtAsc
	OrderByCreatedAtStrictDesc
	OrderByCreatedAtStrictAsc
	OrderByResolutionDesc
	OrderByResolutionAsc
	OrderByFilesizeDesc
	OrderByFilesizeAsc
	OrderByComments
	OrderByViews
	OrderByModerVotes
	OrderByRemovingDate
	OrderByLikes
	OrderByDislikes
	OrderByStatus
	OrderByAcceptDatetimeDesc
	OrderByAcceptDatetimeAsc
	OrderByAcceptDatetimeStrictDesc
	OrderByAcceptDatetimeStrictAsc
	OrderByPerspectives
	OrderByDfDistanceSimilarity
	OrderByTopPerspectives
	OrderByBottomPerspectives
	OrderByIDDesc
	OrderByIDAsc
	OrderByFrontPerspectives
	OrderByPerspectivesGroupPerspectives
	OrderByVotesAndPerspectivesGroupPerspectives
	OrderByAncestorStockFrontFirst
	OrderByRandom
)

type PictureItemOrderBy = int

const (
	PictureItemOrderByNone PictureItemOrderBy = iota
	PictureItemOrderByFrontPerspectivesFirst
)

const (
	queueLifetimeDays   = 7
	pictureWriteTimeout = 2 * time.Minute
	queueBatchSize      = 1000

	ImageMaxFileSize = 1024 * 1024 * 100
	ImageMinWidth    = 640
	ImageMinHeight   = 360
	ImageMaxWidth    = 10000
	ImageMaxHeight   = 10000

	authorSuggestionRawValueMaxLen = 255
)

type RepositoryDependencies struct {
	DB                               *goqu.Database
	ImageStorage                     *storage.Storage
	TextStorageRepository            *textstorage.Repository
	ItemsRepository                  *items.Repository
	ComplianceRepository             *compliance.Repository
	RabbitMQ                         string
	DuplicateFinderConfig            config.DuplicateFinderConfig
	AfterPictureAccepted             func(ctx context.Context) error
	AfterPictureAcceptedAchievements func(ctx context.Context, ownerID sql.NullInt64, moderatorID int64) error
	AfterPictureQueuedForRemoval     func(ctx context.Context, moderatorID int64) error
}

func NewRepository(deps RepositoryDependencies) *Repository {
	repository := &Repository{
		db:                    deps.DB,
		imageStorage:          deps.ImageStorage,
		textStorageRepository: deps.TextStorageRepository,
		itemsRepository:       deps.ItemsRepository,
		complianceRepository:  deps.ComplianceRepository,
		perspectiveCache:      make(map[int32][]int32),
		perspectiveCacheMutex: sync.Mutex{},
		rabbitMQ:              deps.RabbitMQ,
		dfConfig:              deps.DuplicateFinderConfig,
		afterPictureAccepted:  deps.AfterPictureAccepted,

		afterPictureAcceptedAchievements: deps.AfterPictureAcceptedAchievements,
		afterPictureQueuedForRemoval:     deps.AfterPictureQueuedForRemoval,
	}
	repository.viewRecorder = newViewRecorder(repository)

	return repository
}

func (s *Repository) PictureViews(ctx context.Context, id int64) (int32, error) {
	var res int32

	success, err := s.db.Select(schema.PictureViewTableViewsCol).
		From(schema.PictureViewTable).
		Where(schema.PictureViewTablePictureIDCol.Eq(id)).
		ScanValContext(ctx, &res)
	if err != nil || !success {
		return 0, errutil.Wrap(err, "pictures.PictureViews: scan result")
	}

	return res, nil
}

// PictureViewsBatch returns the view count for each of the given pictures in one query. Pictures
// with no picture_view row are simply absent from the map (treat as zero).
func (s *Repository) PictureViewsBatch(ctx context.Context, ids []int64) (map[int64]int32, error) {
	result := make(map[int64]int32, len(ids))

	if len(ids) == 0 {
		return result, nil
	}

	var rows []struct {
		PictureID int64 `db:"picture_id"`
		Views     int32 `db:"views"`
	}

	err := s.db.Select(schema.PictureViewTablePictureIDCol, schema.PictureViewTableViewsCol).
		From(schema.PictureViewTable).
		Where(schema.PictureViewTablePictureIDCol.In(ids)).
		ScanStructsContext(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("pictures.PictureViewsBatch: scan rows: %w", err)
	}

	for _, row := range rows {
		result[row.PictureID] = row.Views
	}

	return result, nil
}

// IncView buffers a view without retaining the request context.
// RunViewRecorder persists accepted views using the service lifecycle context.
func (s *Repository) IncView(_ context.Context, id int64) error {
	return s.viewRecorder.record(id)
}

func (s *Repository) Status(ctx context.Context, id int64) (schema.PictureStatus, error) {
	var status schema.PictureStatus

	success, err := s.db.Select(schema.PictureTableStatusCol).
		From(schema.PictureTable).
		Where(schema.PictureTableIDCol.Eq(id)).
		ScanValContext(ctx, &status)
	if err != nil {
		return "", fmt.Errorf("pictures.Status: scan result: %w", err)
	}

	if !success {
		return "", sql.ErrNoRows
	}

	return status, nil
}

func (s *Repository) SetStatus(
	ctx context.Context,
	id int64,
	status schema.PictureStatus,
	userID int64,
) error {
	_, err := s.db.Update(schema.PictureTable).
		Set(goqu.Record{
			schema.PictureTableStatusColName:             status,
			schema.PictureTableChangeStatusUserIDColName: userID,
		}).
		Where(schema.PictureTableIDCol.Eq(id)).
		Executor().ExecContext(ctx)

	return errutil.Wrap(err, "pictures.SetStatus: execute statement")
}

func (s *Repository) GetVote(ctx context.Context, id, userID int64) (*VoteSummary, error) {
	var value int32
	if userID > 0 {
		success, err := s.db.Select(schema.PictureVoteTableValueCol).
			From(schema.PictureVoteTable).
			Where(
				schema.PictureVoteTablePictureIDCol.Eq(id),
				schema.PictureVoteTableUserIDCol.Eq(userID),
			).
			ScanValContext(ctx, &value)
		if err != nil {
			return nil, fmt.Errorf("pictures.GetVote: scan result: %w", err)
		}

		if !success {
			value = 0
		}
	}

	st := struct {
		Positive int32 `db:"positive"`
		Negative int32 `db:"negative"`
	}{}

	success, err := s.db.Select(schema.PictureVoteSummaryTablePositiveCol, schema.PictureVoteSummaryTableNegativeCol).
		From(schema.PictureVoteSummaryTable).
		Where(schema.PictureVoteSummaryTablePictureIDCol.Eq(id)).
		ScanStructContext(ctx, &st)
	if err != nil {
		return nil, fmt.Errorf("pictures.GetVote: scan result: %w", err)
	}

	if !success {
		st.Positive = 0
		st.Negative = 0
	}

	return &VoteSummary{
		Value:    value,
		Positive: st.Positive,
		Negative: st.Negative,
	}, nil
}

// GetVotesBatch returns a vote summary for each of the given pictures in two queries (one for the
// per-picture positive/negative totals, one for this user's own vote) instead of the pair GetVote
// runs per picture. Every requested id gets an entry, zero-valued when there is no data.
func (s *Repository) GetVotesBatch(
	ctx context.Context, ids []int64, userID int64,
) (map[int64]*VoteSummary, error) {
	result := make(map[int64]*VoteSummary, len(ids))

	for _, id := range ids {
		result[id] = &VoteSummary{}
	}

	if len(ids) == 0 {
		return result, nil
	}

	var summaryRows []struct {
		PictureID int64 `db:"picture_id"`
		Positive  int32 `db:"positive"`
		Negative  int32 `db:"negative"`
	}

	err := s.db.Select(
		schema.PictureVoteSummaryTablePictureIDCol,
		schema.PictureVoteSummaryTablePositiveCol,
		schema.PictureVoteSummaryTableNegativeCol,
	).
		From(schema.PictureVoteSummaryTable).
		Where(schema.PictureVoteSummaryTablePictureIDCol.In(ids)).
		ScanStructsContext(ctx, &summaryRows)
	if err != nil {
		return nil, fmt.Errorf("pictures.GetVotesBatch: scan rows: %w", err)
	}

	for _, row := range summaryRows {
		if summary, ok := result[row.PictureID]; ok {
			summary.Positive = row.Positive
			summary.Negative = row.Negative
		}
	}

	if userID > 0 {
		var voteRows []struct {
			PictureID int64 `db:"picture_id"`
			Value     int32 `db:"value"`
		}

		err = s.db.Select(schema.PictureVoteTablePictureIDCol, schema.PictureVoteTableValueCol).
			From(schema.PictureVoteTable).
			Where(
				schema.PictureVoteTablePictureIDCol.In(ids),
				schema.PictureVoteTableUserIDCol.Eq(userID),
			).
			ScanStructsContext(ctx, &voteRows)
		if err != nil {
			return nil, fmt.Errorf("pictures.GetVotesBatch: scan rows: %w", err)
		}

		for _, row := range voteRows {
			if summary, ok := result[row.PictureID]; ok {
				summary.Value = row.Value
			}
		}
	}

	return result, nil
}

func (s *Repository) Vote(ctx context.Context, id int64, value int32, userID int64) error {
	normalizedValue := 1
	if value < 0 {
		normalizedValue = -1
	}

	ctx = context.WithoutCancel(ctx)

	_, err := s.db.Insert(schema.PictureVoteTable).Rows(goqu.Record{
		schema.PictureVoteTablePictureIDColName: id,
		schema.PictureVoteTableUserIDColName:    userID,
		schema.PictureVoteTableValueColName:     normalizedValue,
		schema.PictureVoteTableTimestampColName: schema.Now(),
	}).OnConflict(goqu.DoUpdate(
		schema.PictureVoteTablePictureIDColName+","+schema.PictureVoteTableUserIDColName,
		goqu.Record{
			schema.PictureVoteTableValueColName:     schema.Excluded(schema.PictureVoteTableValueColName),
			schema.PictureVoteTableTimestampColName: schema.Excluded(schema.PictureVoteTableTimestampColName),
		},
	)).Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("pictures.Vote: execute statement: %w", err)
	}

	return s.updatePictureSummary(ctx, id)
}

func (s *Repository) CreateModerVoteTemplate(
	ctx context.Context, tpl schema.PictureModerVoteTemplateRow,
) (schema.PictureModerVoteTemplateRow, error) {
	if tpl.Vote < 0 {
		tpl.Vote = -1
	}

	if tpl.Vote > 0 {
		tpl.Vote = 1
	}

	success, err := s.db.Insert(schema.PictureModerVoteTemplateTable).
		Rows(tpl).
		Returning(schema.PictureModerVoteTemplateTableIDCol).
		Executor().
		ScanValContext(ctx, &tpl.ID)
	if err != nil {
		return tpl, fmt.Errorf("pictures.CreateModerVoteTemplate: scan result: %w", err)
	}

	if !success {
		return tpl, errNoRowsReturned
	}

	return tpl, errutil.Wrap(err, "pictures.CreateModerVoteTemplate: scan result")
}

func (s *Repository) DeleteModerVoteTemplate(ctx context.Context, id, userID int64) error {
	_, err := s.db.Delete(schema.PictureModerVoteTemplateTable).
		Where(
			schema.PictureModerVoteTemplateTableUserIDCol.Eq(userID),
			schema.PictureModerVoteTemplateTableIDCol.Eq(id),
		).Executor().ExecContext(ctx)

	return errutil.Wrap(err, "pictures.DeleteModerVoteTemplate: execute statement")
}

func (s *Repository) IsModerVoteTemplateExists(
	ctx context.Context,
	userID int64,
	reason string,
) (bool, error) {
	var id int64

	success, err := s.db.Select(schema.PictureModerVoteTemplateTableIDCol).
		From(schema.PictureModerVoteTemplateTable).
		Where(
			schema.PictureModerVoteTemplateTableUserIDCol.Eq(userID),
			schema.PictureModerVoteTemplateTableReasonCol.Eq(reason),
		).
		ScanValContext(ctx, &id)

	return success, errutil.Wrap(err, "pictures.IsModerVoteTemplateExists: scan result")
}

func (s *Repository) GetModerVoteTemplates(
	ctx context.Context, userID int64,
) ([]schema.PictureModerVoteTemplateRow, error) {
	var rows []schema.PictureModerVoteTemplateRow

	err := s.db.Select(
		schema.PictureModerVoteTemplateTableIDCol,
		schema.PictureModerVoteTemplateTableReasonCol,
		schema.PictureModerVoteTemplateTableVoteCol,
	).
		From(schema.PictureModerVoteTemplateTable).
		Where(schema.PictureModerVoteTemplateTableUserIDCol.Eq(userID)).
		Order(schema.PictureModerVoteTemplateTableReasonCol.Asc()).
		Executor().ScanStructsContext(ctx, &rows)

	return rows, errutil.Wrap(err, "pictures.GetModerVoteTemplates: scan rows")
}

func (s *Repository) Count(ctx context.Context, options *query.PictureListOptions) (int, error) {
	var count int

	sqSelect, err := options.CountSelect(s.db, query.PictureAlias)
	if err != nil {
		return 0, fmt.Errorf("pictures.Count: CountSelect: %w", err)
	}

	success, err := sqSelect.Executor().ScanValContext(ctx, &count)
	if err != nil {
		return 0, fmt.Errorf("pictures.Count: scan result: %w", err)
	}

	if !success {
		return 0, sql.ErrNoRows
	}

	return count, nil
}

// AcceptedContentCountByItemID counts, per item, the accepted CONTENT pictures linked to that
// item within the given accept-date window. One grouped query for the whole set instead of a
// Count() per item.
func (s *Repository) AcceptedContentCountByItemID(
	ctx context.Context,
	itemIDs []int64,
	acceptDate civil.Date,
	timezone *time.Location,
) (map[int64]int32, error) {
	result := make(map[int64]int32, len(itemIDs))

	if len(itemIDs) == 0 {
		return result, nil
	}

	options := query.PictureListOptions{
		Status:     schema.PictureStatusAccepted,
		AcceptDate: &acceptDate,
		Timezone:   timezone,
		PictureItem: &query.PictureItemListOptions{
			ItemIDs: itemIDs,
			TypeID:  schema.PictureItemTypeContent,
		},
	}

	sqSelect, err := options.Select(s.db, query.PictureAlias)
	if err != nil {
		return nil, fmt.Errorf("pictures.AcceptedContentCountByItemID: Select: %w", err)
	}

	itemIDCol := goqu.T(query.AppendPictureItemAlias(query.PictureAlias, "0")).
		Col(schema.PictureItemTableItemIDColName)

	var rows []struct {
		ItemID int64 `db:"item_id"`
		Count  int32 `db:"count"`
	}

	err = sqSelect.
		Select(
			itemIDCol.As("item_id"),
			goqu.COUNT(goqu.DISTINCT(goqu.T(query.PictureAlias).Col(schema.PictureTableIDColName))).
				As(schema.CountAlias),
		).
		GroupBy(itemIDCol).
		ScanStructsContext(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("pictures.AcceptedContentCountByItemID: scan rows: %w", err)
	}

	for _, row := range rows {
		result[row.ItemID] = row.Count
	}

	return result, nil
}

func (s *Repository) TopLikes(ctx context.Context, limit uint) ([]RatingUser, error) {
	rows := make([]RatingUser, 0)

	const volumeAlias = "volume"

	err := s.db.Select(schema.PictureTableOwnerIDCol, goqu.SUM(schema.PictureVoteTableValueCol).As(volumeAlias)).
		From(schema.PictureTable).
		Join(schema.PictureVoteTable, goqu.On(schema.PictureTableIDCol.Eq(schema.PictureVoteTablePictureIDCol))).
		Join(schema.UserTable, goqu.On(schema.PictureTableOwnerIDCol.Eq(schema.UserTableIDCol))).
		Where(
			schema.PictureTableOwnerIDCol.Neq(schema.PictureVoteTableUserIDCol),
			schema.UserTableDeletedCol.IsFalse(),
		).
		GroupBy(schema.PictureTableOwnerIDCol).
		Order(goqu.C(volumeAlias).Desc()).
		Limit(limit).
		ScanStructsContext(ctx, &rows)

	return rows, errutil.Wrap(err, "pictures.TopLikes: scan rows")
}

func (s *Repository) TopOwnerFans(
	ctx context.Context,
	userID int64,
	limit uint,
) ([]RatingFan, error) {
	rows := make([]RatingFan, 0)

	const volumeAlias = "volume"

	err := s.db.Select(schema.PictureVoteTableUserIDCol, goqu.COUNT(goqu.Star()).As(volumeAlias)).
		From(schema.PictureTable).
		Join(schema.PictureVoteTable, goqu.On(schema.PictureTableIDCol.Eq(schema.PictureVoteTablePictureIDCol))).
		Join(schema.UserTable, goqu.On(schema.PictureVoteTableUserIDCol.Eq(schema.UserTableIDCol))).
		Where(
			schema.PictureTableOwnerIDCol.Eq(userID),
			schema.UserTableDeletedCol.IsFalse(),
		).
		GroupBy(schema.PictureVoteTableUserIDCol).
		Order(goqu.C(volumeAlias).Desc()).
		Limit(limit).
		ScanStructsContext(ctx, &rows)

	return rows, errutil.Wrap(err, "pictures.TopOwnerFans: scan rows")
}

func (s *Repository) DeleteModerVote(
	ctx context.Context,
	pictureID, userID int64,
) (bool, error) {
	res, err := s.db.Delete(schema.PictureModerVoteTable).
		Where(
			schema.PictureModerVoteTableUserIDCol.Eq(userID),
			schema.PictureModerVoteTablePictureIDCol.Eq(pictureID),
		).Executor().ExecContext(ctx)
	if err != nil {
		return false, fmt.Errorf("pictures.DeleteModerVote: execute statement: %w", err)
	}

	affected, err := res.RowsAffected()

	return affected > 0, errutil.Wrap(err, "pictures.DeleteModerVote: read affected row count")
}

func (s *Repository) CreateModerVote(
	ctx context.Context, pictureID, userID int64, vote uint8, reason string,
) (bool, error) {
	res, err := s.db.Insert(schema.PictureModerVoteTable).Rows(goqu.Record{
		schema.PictureModerVoteTablePictureIDColName: pictureID,
		schema.PictureModerVoteTableUserIDColName:    userID,
		schema.PictureModerVoteTableVoteColName:      vote,
		schema.PictureModerVoteTableReasonColName:    reason,
		schema.PictureModerVoteTableDayDateColName:   schema.Now(),
	}).OnConflict(
		goqu.DoUpdate(
			schema.PictureModerVoteTablePictureIDColName+","+schema.PictureModerVoteTableUserIDColName,
			goqu.Record{
				schema.PictureModerVoteTableVoteColName:    schema.Excluded(schema.PictureModerVoteTableVoteColName),
				schema.PictureModerVoteTableReasonColName:  schema.Excluded(schema.PictureModerVoteTableReasonColName),
				schema.PictureModerVoteTableDayDateColName: schema.Excluded(schema.PictureModerVoteTableDayDateColName),
			},
		)).Executor().ExecContext(ctx)
	if err != nil {
		return false, fmt.Errorf("pictures.CreateModerVote: execute statement: %w", err)
	}

	affected, err := res.RowsAffected()

	return affected > 0, errutil.Wrap(err, "pictures.CreateModerVote: read affected row count")
}

func (s *Repository) ModerVoteCount(ctx context.Context, pictureID int64) (int32, int32, error) {
	st := struct {
		Sum   sql.NullInt32 `db:"sum"`
		Count int32         `db:"count"`
	}{}

	success, err := s.db.Select(
		goqu.SUM(goqu.L("CASE WHEN ? > 0 THEN 1 ELSE -1 END", schema.PictureModerVoteTableVoteCol)).As("sum"),
		goqu.COUNT(goqu.Star()).As(schema.CountAlias),
	).
		From(schema.PictureModerVoteTable).
		Where(schema.PictureModerVoteTablePictureIDCol.Eq(pictureID)).
		GroupBy().
		ScanStructContext(ctx, &st)
	if err != nil {
		return 0, 0, fmt.Errorf("pictures.ModerVoteCount: scan result: %w", err)
	}

	if !success {
		return 0, 0, nil
	}

	if !st.Sum.Valid {
		st.Sum.Int32 = 0
	}

	return st.Count, st.Sum.Int32, nil
}

func (s *Repository) HasModerVote(
	ctx context.Context,
	pictureID, userID int64,
) (bool, error) {
	res := false

	success, err := s.db.Select(goqu.V(true)).
		From(schema.PictureModerVoteTable).
		Where(
			schema.PictureModerVoteTablePictureIDCol.Eq(pictureID),
			schema.PictureModerVoteTableUserIDCol.Eq(userID),
		).
		ScanValContext(ctx, &res)

	return success && res, errutil.Wrap(err, "pictures.HasModerVote: scan result")
}

func (s *Repository) PictureSelect(
	options *query.PictureListOptions, _ *PictureFields, order OrderBy,
) (*goqu.SelectDataset, error) {
	var (
		err        error
		alias      = query.PictureAlias
		aliasTable = goqu.T(alias)
	)

	sqSelect, err := options.Select(s.db, alias)
	if err != nil {
		return nil, fmt.Errorf("pictures.PictureSelect: Select: %w", err)
	}

	sqSelect = sqSelect.Select(
		aliasTable.Col(schema.PictureTableIDColName),
		aliasTable.Col(schema.PictureTableOwnerIDColName),
		aliasTable.Col(schema.PictureTableChangeStatusUserIDColName),
		aliasTable.Col(schema.PictureTableIdentityColName),
		aliasTable.Col(schema.PictureTableStatusColName),
		aliasTable.Col(schema.PictureTableImageIDColName),
		aliasTable.Col(schema.PictureTablePointColName),
		aliasTable.Col(schema.PictureTableCopyrightsTextIDColName),
		aliasTable.Col(schema.PictureTableAcceptDatetimeColName),
		aliasTable.Col(schema.PictureTableReplacePictureIDColName),
		aliasTable.Col(schema.PictureTableWidthColName),
		aliasTable.Col(schema.PictureTableHeightColName),
		aliasTable.Col(schema.PictureTableNameColName),
		aliasTable.Col(schema.PictureTableCreatedAtColName),
		aliasTable.Col(schema.PictureTableTakenDayColName),
		aliasTable.Col(schema.PictureTableTakenMonthColName),
		aliasTable.Col(schema.PictureTableTakenYearColName),
		aliasTable.Col(schema.PictureTableIPColName),
		aliasTable.Col(schema.PictureTableDPIXColName),
		aliasTable.Col(schema.PictureTableDPIYColName),
		aliasTable.Col(schema.PictureTableLicenseIDColName),
		aliasTable.Col(schema.PictureTableSourceURLColName),
		aliasTable.Col(schema.PictureTableChangeSourceURLUserIDColName),
		aliasTable.Col(schema.PictureTableChangeSourceURLDateColName),
		aliasTable.Col(schema.PictureTableAuthorSuppressionIDColName),
	)

	groupBy := !options.IsIDUnique()

	sqSelect, groupBy, err = s.orderBy(sqSelect, options, order, groupBy)
	if err != nil {
		return nil, err
	}

	if groupBy {
		sqSelect = sqSelect.GroupByAppend(aliasTable.Col(schema.PictureTableIDColName))
	}

	return sqSelect, nil
}

func (s *Repository) Exists(ctx context.Context, options *query.PictureListOptions) (bool, error) {
	sqSelect, err := s.PictureSelect(options, nil, OrderByNone)
	if err != nil {
		return false, fmt.Errorf(pictureSelectErrorFormat, err)
	}

	exists := false

	success, err := s.db.Select(goqu.Exists(sqSelect.Select(goqu.V(true)))).ScanValContext(ctx, &exists)

	return success && exists, errutil.Wrap(err, "pictures.Exists: scan result")
}

func (s *Repository) PicturesPaginator(
	options *query.PictureListOptions, fields *PictureFields, order OrderBy,
) (*util.Paginator, error) {
	sqSelect, err := s.PictureSelect(options, fields, order)
	if err != nil {
		return nil, fmt.Errorf(pictureSelectErrorFormat, err)
	}

	result, err := util.NewPaginator(sqSelect, options.Limit, options.Page)

	return result, errutil.Wrap(err, "pictures.PicturesPaginator: NewPaginator")
}

func (s *Repository) Pictures(
	ctx context.Context,
	options *query.PictureListOptions,
	fields *PictureFields,
	order OrderBy,
	pagination bool,
) ([]*schema.PictureRow, *util.Pages, error) {
	var (
		sqSelect *goqu.SelectDataset
		pages    *util.Pages
		err      error
		res      []*schema.PictureRow
	)

	if pagination {
		paginator, err := s.PicturesPaginator(options, fields, order)
		if err != nil {
			return nil, nil, fmt.Errorf("PicturesPaginator(): %w", err)
		}

		pages, err = paginator.GetPages(ctx)
		if err != nil {
			return nil, nil, fmt.Errorf("pictures.Pictures: GetPages: %w", err)
		}

		sqSelect, err = paginator.GetCurrentItems(ctx)
		if err != nil {
			return nil, nil, fmt.Errorf("pictures.Pictures: GetCurrentItems: %w", err)
		}
	} else {
		sqSelect, err = s.PictureSelect(options, fields, order)
		if err != nil {
			return nil, nil, fmt.Errorf(pictureSelectErrorFormat, err)
		}

		if options.Limit > 0 {
			sqSelect = sqSelect.Limit(uint(options.Limit))
		}
	}

	err = sqSelect.ScanStructsContext(ctx, &res)

	return res, pages, errutil.Wrap(err, "pictures.Pictures: scan rows")
}

func (s *Repository) Picture(
	ctx context.Context, options *query.PictureListOptions, fields *PictureFields, order OrderBy,
) (*schema.PictureRow, error) {
	options.Limit = 1

	rows, _, err := s.Pictures(ctx, options, fields, order, false)
	if err != nil {
		return nil, fmt.Errorf("Pictures(): %w", err)
	}

	if len(rows) == 0 {
		return nil, sql.ErrNoRows
	}

	return rows[0], nil
}

func (s *Repository) Normalize(ctx context.Context, id int64) error {
	if id == 0 {
		return sql.ErrNoRows
	}

	pic, err := s.Picture(ctx, &query.PictureListOptions{ID: id}, nil, OrderByNone)
	if err != nil {
		return err
	}

	if !pic.ImageID.Valid {
		return nil
	}

	imageID := int(pic.ImageID.Int64)
	if err := s.imageStorage.Normalize(ctx, imageID); err != nil {
		return fmt.Errorf("edit picture: %w", err)
	}

	return s.reindexEdited(ctx, id, imageID)
}

// StripAuthorEXIF removes EXIF metadata (Artist/Copyright, and everything else) from the stored
// original image of each picture in pictureIDs. Part of the GDPR SuppressAuthor flow: served
// formatted variants already strip metadata (defaults.yaml `strip: true`), but the archived
// original itself is directly reachable (the gallery download control links straight to it) and
// still carries whatever the uploader's camera/software wrote into Artist/Copyright.
// authorNames should be every localized spelling of the person's name (see
// items.Repository.ItemLanguageList), not just one resolved name - the stored EXIF/IPTC/XMP may
// carry whichever language variant the uploader/camera happened to write. Only pictures whose
// stored original actually mentions one of them anywhere in its metadata are rewritten - unrelated
// metadata (camera model, other legitimate credits) on pictures that merely lost this author's
// catalogue link is left alone.
// Each image is a separate S3 round trip plus an ImageMagick decode/re-encode, so an author
// credited on thousands of pictures can take much longer than any request timeout - callers run
// this in the background (see ItemsGRPCServer.SuppressAuthor) rather than awaiting it inline. A
// single image's failure (missing object, corrupt file, ...) is logged and does not abort the
// rest of the batch; a summary is logged when done since there is no other progress channel for
// a background admin action like this one.
func (s *Repository) StripAuthorEXIF(ctx context.Context, pictureIDs []int64, authorNames []string) error {
	if len(pictureIDs) == 0 {
		return nil
	}

	var rows []schema.PictureRow

	err := s.db.Select(schema.PictureTableIDCol, schema.PictureTableImageIDCol).
		From(schema.PictureTable).
		Where(schema.PictureTableIDCol.In(pictureIDs), schema.PictureTableImageIDCol.IsNotNull()).
		ScanStructsContext(ctx, &rows)
	if err != nil {
		return fmt.Errorf("pictures.StripAuthorEXIF: scan rows: %w", err)
	}

	stripped, failed := 0, 0

	for _, row := range rows {
		imageID := row.ImageID.Int64

		matched, stripErr := s.imageStorage.StripEXIFIfContains(ctx, int(imageID), authorNames)
		if stripErr != nil {
			failed++

			logging.Warnf("StripAuthorEXIF: image %d: %s", imageID, stripErr.Error())

			continue
		}

		if matched {
			stripped++

			if err := s.reindexEdited(ctx, row.ID, int(imageID)); err != nil {
				logging.Warnf("queue edited picture %d: %s", row.ID, err)
			}
		}
	}

	logging.Infof(
		"StripAuthorEXIF: done, %d/%d images stripped, %d failed", stripped, len(rows), failed,
	)

	return nil
}

func (s *Repository) Flop(ctx context.Context, id int64) error {
	if id == 0 {
		return sql.ErrNoRows
	}

	pic, err := s.Picture(ctx, &query.PictureListOptions{ID: id}, nil, OrderByNone)
	if err != nil {
		return err
	}

	if !pic.ImageID.Valid {
		return nil
	}

	imageID := int(pic.ImageID.Int64)
	if err := s.imageStorage.Flop(ctx, imageID); err != nil {
		return fmt.Errorf("edit picture: %w", err)
	}

	return s.reindexEdited(ctx, id, imageID)
}

func (s *Repository) Repair(ctx context.Context, id int64) error {
	var imageID int

	success, err := s.db.Select(schema.PictureTableImageIDCol).
		From(schema.PictureTable).
		Where(
			schema.PictureTableIDCol.Eq(id),
			schema.PictureTableImageIDCol.IsNotNull(),
		).
		ScanValContext(ctx, &imageID)
	if err != nil {
		return fmt.Errorf("pictures.Repair: scan result: %w", err)
	}

	if !success {
		return nil
	}

	return errutil.Wrap(s.imageStorage.Flush(ctx, storage.FlushOptions{Image: imageID}), "pictures.Repair: Flush")
}

func (s *Repository) SetPictureItemArea(
	ctx context.Context,
	pictureID, itemID int64,
	pictureItemType schema.PictureItemType,
	area PictureItemArea,
) error {
	if pictureItemType != schema.PictureItemTypeContent {
		return errIsAllowedForPictureItemContentOnly
	}

	pic := schema.PictureRow{}

	success, err := s.db.Select(schema.PictureTableWidthCol, schema.PictureTableHeightCol).
		From(schema.PictureTable).
		Where(schema.PictureTableIDCol.Eq(pictureID)).
		ScanStructContext(ctx, &pic)
	if err != nil {
		return fmt.Errorf("pictures.SetPictureItemArea: scan result: %w", err)
	}

	if !success {
		return sql.ErrNoRows
	}

	picItem := schema.PictureItemRow{}

	success, err = s.db.Select(
		schema.PictureItemTableCropLeftCol,
		schema.PictureItemTableCropTopCol,
		schema.PictureItemTableCropWidthCol,
		schema.PictureItemTableCropHeightCol,
		schema.PictureItemTableTypeCol,
	).
		From(schema.PictureItemTable).
		Where(
			schema.PictureItemTablePictureIDCol.Eq(pictureID),
			schema.PictureItemTableItemIDCol.Eq(itemID),
			schema.PictureItemTableTypeCol.Eq(pictureItemType),
		).ScanStructContext(ctx, &picItem)
	if err != nil {
		return fmt.Errorf("pictures.SetPictureItemArea: scan result: %w", err)
	}

	if !success {
		return sql.ErrNoRows
	}

	area = PictureItemArea(util.IntersectBounds(util.Rect[uint16](area), util.Rect[uint16]{
		Left:   0,
		Top:    0,
		Width:  pic.Width,
		Height: pic.Height,
	}))

	isFull := area.Left == 0 && area.Top == 0 && area.Width == pic.Width &&
		area.Height == pic.Height
	isEmpty := area.Height == 0 || area.Width == 0
	valid := !isEmpty && !isFull

	picItem.CropLeft = sql.NullInt32{
		Valid: valid,
		Int32: int32(area.Left),
	}
	picItem.CropTop = sql.NullInt32{
		Valid: valid,
		Int32: int32(area.Top),
	}
	picItem.CropWidth = sql.NullInt32{
		Valid: valid,
		Int32: int32(area.Width),
	}
	picItem.CropHeight = sql.NullInt32{
		Valid: valid,
		Int32: int32(area.Height),
	}

	_, err = s.db.Update(schema.PictureItemTable).
		Set(goqu.Record{
			schema.PictureItemTableCropLeftColName:   picItem.CropLeft,
			schema.PictureItemTableCropTopColName:    picItem.CropTop,
			schema.PictureItemTableCropWidthColName:  picItem.CropWidth,
			schema.PictureItemTableCropHeightColName: picItem.CropHeight,
		}).
		Where(
			schema.PictureItemTablePictureIDCol.Eq(pictureID),
			schema.PictureItemTableItemIDCol.Eq(itemID),
			schema.PictureItemTableTypeCol.Eq(pictureItemType),
		).
		Executor().ExecContext(ctx)

	return errutil.Wrap(err, "pictures.SetPictureItemArea: execute statement")
}

func (s *Repository) SetPictureItemPerspective(
	ctx context.Context,
	pictureID, itemID int64,
	pictureItemType schema.PictureItemType,
	perspective int32,
	userID int64,
) error {
	if pictureItemType != schema.PictureItemTypeContent {
		return errIsAllowedForPictureItemContentOnly
	}

	_, err := s.db.Update(schema.PictureItemTable).
		Set(goqu.Record{
			schema.PictureItemTablePerspectiveIDColName: sql.NullInt32{
				Valid: perspective > 0,
				Int32: perspective,
			},
			schema.PictureItemTablePerspectiveUserIDColName: sql.NullInt64{
				Valid: userID > 0,
				Int64: userID,
			},
		}).
		Where(
			schema.PictureItemTablePictureIDCol.Eq(pictureID),
			schema.PictureItemTableItemIDCol.Eq(itemID),
			schema.PictureItemTableTypeCol.Eq(pictureItemType),
		).
		Executor().ExecContext(ctx)

	return errutil.Wrap(err, "pictures.SetPictureItemPerspective: execute statement")
}

func (s *Repository) SetPictureItemItemID(
	ctx context.Context,
	pictureID, itemID int64,
	pictureItemType schema.PictureItemType,
	dstItemID, userID int64,
) error {
	isAllowed, err := s.isAllowedTypeByItemID(ctx, dstItemID, pictureItemType)
	if err != nil {
		return err
	}

	if !isAllowed {
		return errCombinationNotAllowed
	}

	ctx = context.WithoutCancel(ctx)

	// Moving a picture to a different item re-attributes the association to whoever performed
	// the move, same as if they'd created it fresh against the new item.
	res, err := s.db.Update(schema.PictureItemTable).
		Set(goqu.Record{
			schema.PictureItemTableItemIDColName: dstItemID,
			schema.PictureItemTableAddUserIDColName: sql.NullInt64{
				Valid: userID > 0,
				Int64: userID,
			},
		}).
		Where(
			schema.PictureItemTablePictureIDCol.Eq(pictureID),
			schema.PictureItemTableItemIDCol.Eq(itemID),
			schema.PictureItemTableTypeCol.Eq(pictureItemType),
		).
		Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("pictures.SetPictureItemItemID: execute statement: %w", err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("pictures.SetPictureItemItemID: read affected row count: %w", err)
	}

	if affected > 0 {
		err = s.updateContentCount(ctx, pictureID)
		if err != nil {
			return err
		}
	}

	return nil
}

func (s *Repository) DeletePictureItemsByPicture(
	ctx context.Context,
	pictureID int64,
) (bool, error) {
	ctx = context.WithoutCancel(ctx)

	res, err := s.db.Delete(schema.PictureItemTable).Where(
		schema.PictureItemTablePictureIDCol.Eq(pictureID),
	).Executor().ExecContext(ctx)
	if err != nil {
		return false, fmt.Errorf("pictures.DeletePictureItemsByPicture: execute statement: %w", err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("pictures.DeletePictureItemsByPicture: read affected row count: %w", err)
	}

	if affected > 0 {
		err = s.updateContentCount(ctx, pictureID)
		if err != nil {
			return false, err
		}
	}

	return affected > 0, nil
}

func (s *Repository) DeletePictureItem(
	ctx context.Context, pictureID, itemID int64, pictureItemType schema.PictureItemType,
) (bool, error) {
	ctx = context.WithoutCancel(ctx)

	res, err := s.db.Delete(schema.PictureItemTable).Where(
		schema.PictureItemTablePictureIDCol.Eq(pictureID),
		schema.PictureItemTableItemIDCol.Eq(itemID),
		schema.PictureItemTableTypeCol.Eq(pictureItemType),
	).Executor().ExecContext(ctx)
	if err != nil {
		return false, fmt.Errorf("pictures.DeletePictureItem: execute statement: %w", err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("pictures.DeletePictureItem: read affected row count: %w", err)
	}

	if affected > 0 {
		err = s.updateContentCount(ctx, pictureID)
		if err != nil {
			return false, err
		}
	}

	return affected > 0, nil
}

// DeletePictureItemsByItemAndType removes every picture_item link of the given type pointing at
// itemID (e.g. clearing all AUTHOR credits for a person, see the GDPR SuppressAuthor flow). Returns
// the affected picture ids.
func (s *Repository) DeletePictureItemsByItemAndType(
	ctx context.Context, itemID int64, pictureItemType schema.PictureItemType,
) ([]int64, error) {
	ctx = context.WithoutCancel(ctx)

	var pictureIDs []int64

	err := s.db.Select(schema.PictureItemTablePictureIDCol).
		From(schema.PictureItemTable).
		Where(
			schema.PictureItemTableItemIDCol.Eq(itemID),
			schema.PictureItemTableTypeCol.Eq(pictureItemType),
		).
		ScanValsContext(ctx, &pictureIDs)
	if err != nil {
		return nil, fmt.Errorf("pictures.DeletePictureItemsByItemAndType: scan rows: %w", err)
	}

	if len(pictureIDs) == 0 {
		return nil, nil
	}

	_, err = s.db.Delete(schema.PictureItemTable).Where(
		schema.PictureItemTableItemIDCol.Eq(itemID),
		schema.PictureItemTableTypeCol.Eq(pictureItemType),
	).Executor().ExecContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("pictures.DeletePictureItemsByItemAndType: execute statement: %w", err)
	}

	for _, pictureID := range pictureIDs {
		if err = s.updateContentCount(ctx, pictureID); err != nil {
			return nil, err
		}
	}

	return pictureIDs, nil
}

// SetAuthorSuppression flags pictureIDs as having had their author credit removed under the GDPR
// SuppressAuthor flow, linking to objectionID. Exposed publicly only as a plain "author withheld"
// boolean (see Picture.author_withheld / picture-extractor.go) - never the objection id itself -
// so a moderator or the picture's owner who does not know about the case sees why the author
// field is empty instead of innocently re-adding it.
func (s *Repository) SetAuthorSuppression(ctx context.Context, pictureIDs []int64, objectionID int64) error {
	if len(pictureIDs) == 0 {
		return nil
	}

	ctx = context.WithoutCancel(ctx)

	_, err := s.db.Update(schema.PictureTable).
		Set(goqu.Record{schema.PictureTableAuthorSuppressionIDColName: objectionID}).
		Where(schema.PictureTableIDCol.In(pictureIDs)).
		Executor().ExecContext(ctx)

	return errutil.Wrap(err, "pictures.SetAuthorSuppression: execute statement")
}

// PicturesSuppressedByObjection returns ids and identities of pictures whose author credit was
// removed under the given GDPR case (picture.author_suppression_id) - the /moder/gdpr-objections
// reverse lookup. Identity is returned alongside id because the public picture route is
// /picture/:identity, not /picture/:id - a moderator handing a GDPR Art. 15 requester an
// id-based link would send them to a 404.
func (s *Repository) PicturesSuppressedByObjection(
	ctx context.Context, objectionID int64,
) ([]int64, []string, error) {
	var rows []struct {
		ID       int64  `db:"id"`
		Identity string `db:"identity"`
	}

	err := s.db.Select(schema.PictureTableIDCol, schema.PictureTableIdentityCol).
		From(schema.PictureTable).
		Where(schema.PictureTableAuthorSuppressionIDCol.Eq(objectionID)).
		Order(schema.PictureTableIDCol.Asc()).
		ScanStructsContext(ctx, &rows)
	if err != nil {
		return nil, nil, fmt.Errorf("pictures.PicturesSuppressedByObjection: scan rows: %w", err)
	}

	ids := make([]int64, len(rows))
	identities := make([]string, len(rows))

	for i, row := range rows {
		ids[i] = row.ID
		identities[i] = row.Identity
	}

	return ids, identities, nil
}

// PictureAuthorSuppressed reports whether a picture's author credit was withheld under a GDPR
// case (picture.author_suppression_id is set). Used to block CreatePictureItem from re-attaching
// *any* author to it, not just the specific name that was suppressed - an empty author field on
// such a picture is a deliberate outcome, not a gap to fill in.
func (s *Repository) PictureAuthorSuppressed(ctx context.Context, pictureID int64) (bool, error) {
	var suppressed bool

	_, err := s.db.Select(goqu.L("? IS NOT NULL", schema.PictureTableAuthorSuppressionIDCol)).
		From(schema.PictureTable).
		Where(schema.PictureTableIDCol.Eq(pictureID)).
		ScanValContext(ctx, &suppressed)

	return suppressed, errutil.Wrap(err, "pictures.PictureAuthorSuppressed: scan result")
}

// FindPicturesWithCopyrightsTextContaining returns ids of pictures whose free-text copyrights
// block (EXIF Copyright-tag derived, see processEXIF) contains any of names as a case-insensitive
// substring. Callers pass every localized spelling of a person's name (see
// items.Repository.ItemLanguageList), not just one resolved name, since the copyrights text may
// quote whichever language variant the uploader/camera happened to write. Used by the GDPR
// SuppressAuthor flow to surface existing copyrights text that a moderator should review/edit by
// hand - that field is freeform and may legitimately mention several names, so it is never
// auto-edited, only reported.
func (s *Repository) FindPicturesWithCopyrightsTextContaining(ctx context.Context, names []string) ([]int64, error) {
	conditions := make([]goqu.Expression, 0, len(names))

	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}

		conditions = append(conditions, goqu.L("? ILIKE ?", schema.TextstorageTextTableTextCol, "%"+name+"%"))
	}

	if len(conditions) == 0 {
		return nil, nil
	}

	var ids []int64

	err := s.db.Select(schema.PictureTableIDCol).
		Distinct().
		From(schema.PictureTable).
		Join(
			schema.TextstorageTextTable,
			goqu.On(schema.PictureTableCopyrightsTextIDCol.Eq(schema.TextstorageTextTableIDCol)),
		).
		Where(goqu.Or(conditions...)).
		Order(schema.PictureTableIDCol.Asc()).
		ScanValsContext(ctx, &ids)

	return ids, errutil.Wrap(err, "pictures.FindPicturesWithCopyrightsTextContaining: scan rows")
}

func (s *Repository) CreatePictureItem(
	ctx context.Context,
	pictureID, itemID int64,
	pictureItemType schema.PictureItemType,
	perspective int32,
	addUserID int64,
) (bool, error) {
	isAllowed, err := s.isAllowedTypeByItemID(ctx, itemID, pictureItemType)
	if err != nil {
		return false, err
	}

	if !isAllowed {
		return false, errCombinationNotAllowed
	}

	ctx = context.WithoutCancel(ctx)

	res, err := s.db.Insert(schema.PictureItemTable).Rows(goqu.Record{
		schema.PictureItemTablePictureIDColName: pictureID,
		schema.PictureItemTableItemIDColName:    itemID,
		schema.PictureItemTableTypeColName:      pictureItemType,
		schema.PictureItemTablePerspectiveIDColName: sql.NullInt32{
			Valid: perspective > 0,
			Int32: perspective,
		},
		schema.PictureItemTableAddUserIDColName: sql.NullInt64{
			Valid: addUserID > 0,
			Int64: addUserID,
		},
	}).OnConflict(goqu.DoNothing()).Executor().ExecContext(ctx)
	if err != nil {
		return false, fmt.Errorf("pictures.CreatePictureItem: execute statement: %w", err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("pictures.CreatePictureItem: read affected row count: %w", err)
	}

	if affected > 0 {
		err = s.updateContentCount(ctx, pictureID)
		if err != nil {
			return false, err
		}
	}

	return affected > 0, nil
}

func (s *Repository) SetPictureCrop(ctx context.Context, pictureID int64, area sampler.Crop) error {
	if pictureID == 0 {
		return sql.ErrNoRows
	}

	pic, err := s.Picture(ctx, &query.PictureListOptions{ID: pictureID}, nil, OrderByNone)
	if err != nil {
		return err
	}

	if !pic.ImageID.Valid {
		return errImageIDIsNil
	}

	return errutil.Wrap(
		s.imageStorage.SetImageCrop(ctx, int(pic.ImageID.Int64), area),
		"pictures.SetPictureCrop: SetImageCrop",
	)
}

func (s *Repository) ClearReplacePicture(ctx context.Context, pictureID int64) (bool, error) {
	res, err := s.db.Update(schema.PictureTable).
		Set(goqu.Record{
			schema.PictureTableReplacePictureIDColName: nil,
		}).
		Where(schema.PictureTableIDCol.Eq(pictureID)).
		Executor().ExecContext(ctx)
	if err != nil {
		return false, fmt.Errorf("pictures.ClearReplacePicture: execute statement: %w", err)
	}

	affected, err := res.RowsAffected()

	return affected > 0, errutil.Wrap(err, "pictures.ClearReplacePicture: read affected row count")
}

func (s *Repository) SetPicturePoint(
	ctx context.Context,
	pictureID int64,
	point *orb.Point,
) (bool, error) {
	var pointExpr goqu.Expression

	if point != nil {
		pointExpr = goqu.L("ST_Point(?, ?, ?)::geography", point.Lon(), point.Lat(), schema.SRID)
	}

	res, err := util.ExecAndRetryOnDeadlock(ctx,
		s.db.Update(schema.PictureTable).
			Set(goqu.Record{schema.PictureTablePointColName: pointExpr}).
			Where(schema.PictureTableIDCol.Eq(pictureID)).
			Executor(),
	)
	if err != nil {
		return false, fmt.Errorf("pictures.SetPicturePoint: execute statement: %w", err)
	}

	affected, err := res.RowsAffected()

	return affected > 0, errutil.Wrap(err, "pictures.SetPicturePoint: read affected row count")
}

func (s *Repository) SetPictureLicense(ctx context.Context, pictureID int64, license schema.PictureLicense) error {
	_, err := util.ExecAndRetryOnDeadlock(ctx,
		s.db.Update(schema.PictureTable).
			Set(goqu.Record{schema.PictureTableLicenseIDColName: license}).
			Where(schema.PictureTableIDCol.Eq(pictureID)).
			Executor(),
	)

	return errutil.Wrap(err, "pictures.SetPictureLicense: execute statement")
}

func (s *Repository) SetPictureSourceURL(
	ctx context.Context, pictureID int64, sourceURL string, userID int64,
) error {
	_, err := util.ExecAndRetryOnDeadlock(ctx,
		s.db.Update(schema.PictureTable).
			Set(goqu.Record{
				schema.PictureTableSourceURLColName: sql.NullString{String: sourceURL, Valid: len(sourceURL) > 0},
				schema.PictureTableChangeSourceURLUserIDColName: sql.NullInt64{
					Int64: userID, Valid: userID > 0,
				},
				schema.PictureTableChangeSourceURLDateColName: sql.NullTime{Time: time.Now(), Valid: true},
			}).
			Where(schema.PictureTableIDCol.Eq(pictureID)).
			Executor(),
	)

	return errutil.Wrap(err, "pictures.SetPictureSourceURL: execute statement")
}

func (s *Repository) UpdatePicture(
	ctx context.Context,
	pictureID int64,
	name string,
	takenYear int16,
	takenMonth, takenDay int8,
	mask []string,
) (bool, error) {
	set := goqu.Record{}

	if util.Contains(mask, "special_name") {
		set[schema.PictureTableNameColName] = sql.NullString{
			String: name,
			Valid:  len(name) > 0,
		}
	}

	if util.Contains(mask, "taken_date") {
		set[schema.PictureTableTakenYearColName] = sql.NullInt16{
			Int16: takenYear,
			Valid: takenYear > 0,
		}
		set[schema.PictureTableTakenMonthColName] = sql.NullInt16{
			Int16: int16(takenMonth),
			Valid: takenMonth > 0,
		}
		set[schema.PictureTableTakenDayColName] = sql.NullInt16{
			Int16: int16(takenDay),
			Valid: takenDay > 0,
		}
	}

	if len(set) == 0 {
		return false, nil
	}

	res, err := s.db.Update(schema.PictureTable).
		Set(set).
		Where(schema.PictureTableIDCol.Eq(pictureID)).
		Executor().ExecContext(ctx)
	if err != nil {
		return false, fmt.Errorf("pictures.UpdatePicture: execute statement: %w", err)
	}

	affected, err := res.RowsAffected()

	return affected > 0, errutil.Wrap(err, "pictures.UpdatePicture: read affected row count")
}

func (s *Repository) SetPictureCopyrights(
	ctx context.Context, pictureID int64, text string, userID int64,
) (bool, int32, error) {
	if pictureID == 0 {
		return false, 0, sql.ErrNoRows
	}

	picture, err := s.Picture(ctx, &query.PictureListOptions{ID: pictureID}, nil, OrderByNone)
	if err != nil {
		return false, 0, err
	}

	ctx = context.WithoutCancel(ctx)

	if picture.CopyrightsTextID.Valid {
		textID := picture.CopyrightsTextID.Int32

		err = s.textStorageRepository.SetText(ctx, textID, text, userID)
		if err != nil {
			return false, 0, fmt.Errorf("pictures.SetPictureCopyrights: SetText: %w", err)
		}

		return true, textID, nil
	}

	if text == "" {
		return false, 0, nil
	}

	textID, err := s.textStorageRepository.CreateText(ctx, text, userID)
	if err != nil {
		return false, 0, fmt.Errorf("pictures.SetPictureCopyrights: CreateText: %w", err)
	}

	_, err = s.db.Update(schema.PictureTable).
		Set(goqu.Record{
			schema.PictureTableCopyrightsTextIDColName: textID,
		}).
		Where(schema.PictureTableIDCol.Eq(pictureID)).
		Executor().ExecContext(ctx)
	if err != nil {
		return false, 0, fmt.Errorf("pictures.SetPictureCopyrights: execute statement: %w", err)
	}

	return true, textID, nil
}

func (s *Repository) CanAccept(ctx context.Context, row *schema.PictureRow) (bool, error) {
	if row.Status != schema.PictureStatusInbox {
		return false, nil
	}

	votes, err := s.NegativeVotesCount(ctx, row.ID)

	return votes <= 0, err
}

func (s *Repository) CanDelete(ctx context.Context, row *schema.PictureRow) (bool, error) {
	if row.Status != schema.PictureStatusInbox {
		return false, nil
	}

	votes, err := s.PositiveVotesCount(ctx, row.ID)

	return votes <= 0, err
}

func (s *Repository) NegativeVotes(
	ctx context.Context,
	pictureID int64,
) ([]schema.PictureModerVoteRow, error) {
	var sts []schema.PictureModerVoteRow

	err := s.db.Select(schema.PictureModerVoteTableUserIDCol, schema.PictureModerVoteTableReasonCol).
		From(schema.PictureModerVoteTable).
		Where(
			schema.PictureModerVoteTablePictureIDCol.Eq(pictureID),
			schema.PictureModerVoteTableVoteCol.Eq(0),
		).
		ScanStructsContext(ctx, &sts)

	return sts, errutil.Wrap(err, "pictures.NegativeVotes: scan rows")
}

func (s *Repository) NegativeVotesCount(ctx context.Context, pictureID int64) (int, error) {
	count, err := s.db.From(schema.PictureModerVoteTable).Where(
		schema.PictureModerVoteTablePictureIDCol.Eq(pictureID),
		schema.PictureModerVoteTableVoteCol.Eq(0),
	).CountContext(ctx)

	return int(count), err
}

func (s *Repository) PositiveVotesCount(ctx context.Context, pictureID int64) (int, error) {
	count, err := s.db.From(schema.PictureModerVoteTable).Where(
		schema.PictureModerVoteTablePictureIDCol.Eq(pictureID),
		schema.PictureModerVoteTableVoteCol.Gt(0),
	).CountContext(ctx)

	return int(count), err
}

func (s *Repository) HasVote(ctx context.Context, pictureID, userID int64) (bool, error) {
	var exists bool

	success, err := s.db.Select(goqu.V(true)).From(schema.PictureModerVoteTable).Where(
		schema.PictureModerVoteTablePictureIDCol.Eq(pictureID),
		schema.PictureModerVoteTableUserIDCol.Eq(userID),
	).ScanValContext(ctx, &exists)

	return success && exists, errutil.Wrap(err, "pictures.HasVote: scan result")
}

func (s *Repository) Accept(
	ctx context.Context,
	pictureID, userID int64,
) (bool, bool, error) {
	isFirstTimeAccepted := false

	if pictureID == 0 {
		return false, false, sql.ErrNoRows
	}

	picture, err := s.Picture(ctx, &query.PictureListOptions{ID: pictureID}, nil, OrderByNone)
	if err != nil {
		return false, false, err
	}

	rec := goqu.Record{
		schema.PictureTableStatusColName:             schema.PictureStatusAccepted,
		schema.PictureTableChangeStatusUserIDColName: userID,
	}

	if !picture.AcceptDatetime.Valid {
		rec[schema.PictureTableAcceptDatetimeColName] = schema.Now()
		isFirstTimeAccepted = true
	}

	res, err := s.db.Update(schema.PictureTable).Set(rec).
		Where(schema.PictureTableIDCol.Eq(pictureID)).
		Executor().ExecContext(ctx)
	if err != nil {
		return false, false, fmt.Errorf("pictures.Accept: execute statement: %w", err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return isFirstTimeAccepted, false, fmt.Errorf("pictures.Accept: read affected row count: %w", err)
	}

	success := affected > 0

	// Only notify the "new pictures" live-reload channel the first time a picture
	// becomes accepted (i.e. when accept_datetime is newly set) — that's the only case
	// where the index page's accept-datetime-ordered list actually changes.
	if success && isFirstTimeAccepted {
		if err := s.afterPictureAccepted(ctx); err != nil {
			return isFirstTimeAccepted, success, err
		}

		if err := s.afterPictureAcceptedAchievements(ctx, picture.OwnerID, userID); err != nil {
			return isFirstTimeAccepted, success, err
		}
	}

	return isFirstTimeAccepted, success, nil
}

func (s *Repository) QueueRemove(ctx context.Context, pictureID, userID int64) (bool, error) {
	res, err := s.db.Update(schema.PictureTable).Set(goqu.Record{
		schema.PictureTableStatusColName:             schema.PictureStatusRemoving,
		schema.PictureTableRemovingDateColName:       schema.Now(),
		schema.PictureTableChangeStatusUserIDColName: userID,
	}).
		Where(schema.PictureTableIDCol.Eq(pictureID)).
		Executor().ExecContext(ctx)
	if err != nil {
		return false, fmt.Errorf("pictures.QueueRemove: execute statement: %w", err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("pictures.QueueRemove: read affected row count: %w", err)
	}

	success := affected > 0
	if success {
		if err := s.afterPictureQueuedForRemoval(ctx, userID); err != nil {
			return false, err
		}
	}

	return success, nil
}

func (s *Repository) PictureItemSelect(
	options *query.PictureItemListOptions,
) (*goqu.SelectDataset, error) {
	alias := query.PictureItemAlias
	aliasTable := goqu.T(alias)

	sqSelect, err := options.Select(s.db, alias)
	if err != nil {
		return nil, fmt.Errorf("pictures.PictureItemSelect: Select: %w", err)
	}

	return sqSelect.Select(
		aliasTable.Col(schema.PictureItemTablePictureIDColName),
		aliasTable.Col(schema.PictureItemTableItemIDColName),
		aliasTable.Col(schema.PictureItemTableTypeColName),
		aliasTable.Col(schema.PictureItemTableCropLeftColName),
		aliasTable.Col(schema.PictureItemTableCropTopColName),
		aliasTable.Col(schema.PictureItemTableCropWidthColName),
		aliasTable.Col(schema.PictureItemTableCropHeightColName),
		aliasTable.Col(schema.PictureItemTablePerspectiveIDColName),
		aliasTable.Col(schema.PictureItemTableAddUserIDColName),
		aliasTable.Col(schema.PictureItemTablePerspectiveUserIDColName),
		aliasTable.Col(schema.PictureItemTableCreatedAtColName),
	), nil
}

func (s *Repository) PictureItem(
	ctx context.Context, options *query.PictureItemListOptions,
) (*schema.PictureItemRow, error) {
	var row schema.PictureItemRow

	sqSelect, err := s.PictureItemSelect(options)
	if err != nil {
		return nil, err
	}

	success, err := sqSelect.Limit(1).ScanStructContext(ctx, &row)
	if err != nil {
		return nil, fmt.Errorf("pictures.PictureItem: scan result: %w", err)
	}

	if !success {
		return nil, sql.ErrNoRows
	}

	return &row, nil
}

func (s *Repository) PictureItemsBatch(
	ctx context.Context, options []*query.PictureItemListOptions, limit uint32,
) ([]*schema.PictureItemRow, error) {
	var (
		rows     []*schema.PictureItemRow
		sqSelect *goqu.SelectDataset
		err      error
	)

	for _, cOptions := range options {
		prev := sqSelect

		sqSelect, err = s.PictureItemSelect(cOptions)
		if err != nil {
			return nil, err
		}

		if limit > 0 {
			sqSelect = sqSelect.Limit(uint(limit))
		}

		if prev != nil {
			sqSelect = prev.UnionAll(sqSelect)
		}
	}

	if sqSelect == nil {
		return rows, nil
	}

	err = sqSelect.ScanStructsContext(ctx, &rows)

	return rows, errutil.Wrap(err, "pictures.PictureItemsBatch: scan rows")
}

func (s *Repository) PictureItems(
	ctx context.Context,
	options *query.PictureItemListOptions,
	order PictureItemOrderBy,
	limit uint32,
) ([]*schema.PictureItemRow, error) {
	var rows []*schema.PictureItemRow

	sqSelect, err := s.PictureItemSelect(options)
	if err != nil {
		return nil, err
	}

	switch order {
	case PictureItemOrderByNone:
	case PictureItemOrderByFrontPerspectivesFirst:
		perspectives := frontPerspectives

		orderExprs := make([]exp.OrderedExpression, 0, len(perspectives))

		for _, pid := range perspectives {
			orderExprs = append(orderExprs, goqu.L(
				"?",
				goqu.T(query.PictureItemAlias).
					Col(schema.PictureItemTablePerspectiveIDColName).
					Eq(pid),
			).Desc())
		}

		sqSelect = sqSelect.Order(orderExprs...)
	}

	if limit > 0 {
		sqSelect = sqSelect.Limit(uint(limit))
	}

	err = sqSelect.ScanStructsContext(ctx, &rows)

	return rows, errutil.Wrap(err, "pictures.PictureItems: scan rows")
}

type NameDataOptions struct {
	Language string
}

func (s *Repository) NameData(
	ctx context.Context, rows []*schema.PictureRow, options NameDataOptions,
) (map[int64]PictureNameFormatterOptions, error) {
	var (
		result = make(map[int64]PictureNameFormatterOptions, len(rows))
		// prefetch
		itemIDs        = make(map[int64]int32)
		perspectiveIDs = make(map[int32]bool)
	)

	if err := s.collectNameIDs(ctx, rows, itemIDs, perspectiveIDs); err != nil {
		return nil, err
	}

	itemsCache := make(map[int64]items.ItemNameFormatterOptions)
	itemTypes := make(map[int64]schema.ItemTableItemTypeID)

	if len(itemIDs) > 0 {
		itemRows, _, err := s.itemsRepository.List(ctx, &query.ItemListOptions{
			ItemIDs:  slices.Collect(maps.Keys(itemIDs)),
			Language: options.Language,
		}, &items.ItemFields{
			NameOnly: true,
			NameText: true,
			NameHTML: true,
		}, items.OrderByNone, false)
		if err != nil {
			return nil, fmt.Errorf("pictures.NameData: List: %w", err)
		}

		for _, row := range itemRows {
			itemTypes[row.ID] = row.ItemTypeID
			itemsCache[row.ID] = items.ItemNameFormatterOptions{
				BeginModelYear:         util.NullInt32ToScalar(row.BeginModelYear),
				EndModelYear:           util.NullInt32ToScalar(row.EndModelYear),
				BeginModelYearFraction: util.NullStringToString(row.BeginModelYearFraction),
				EndModelYearFraction:   util.NullStringToString(row.EndModelYearFraction),
				Spec:                   row.SpecShortName,
				SpecFull:               row.SpecName,
				Body:                   row.Body,
				Name:                   row.NameOnly,
				BeginYear:              util.NullInt32ToScalar(row.BeginYear),
				EndYear:                util.NullInt32ToScalar(row.EndYear),
				Today:                  util.NullBoolToBoolPtr(row.Today),
				BeginMonth:             util.NullInt16ToScalar(row.BeginMonth),
				EndMonth:               util.NullInt16ToScalar(row.EndMonth),
			}
		}
	}

	perspectives, err := s.PerspectivesPairs(ctx, slices.Collect(maps.Keys(perspectiveIDs)))
	if err != nil {
		return nil, err
	}

	for _, row := range rows {
		if row.Name.Valid && row.Name.String != "" {
			result[row.ID] = PictureNameFormatterOptions{
				Name: row.Name.String,
			}

			continue
		}

		pictureItemRows, err := s.PictureItems(ctx, &query.PictureItemListOptions{
			PictureID: row.ID,
			TypeID:    schema.PictureItemTypeContent,
		}, PictureItemOrderByNone, 0)
		if err != nil {
			return nil, err
		}

		slices.SortFunc(pictureItemRows, func(rowA, rowB *schema.PictureItemRow) int {
			return cmp.Compare(itemIDs[rowA.ItemID], itemIDs[rowB.ItemID])
		})

		resultItems := make([]PictureNameFormatterItem, 0)

		for _, pictureItemRow := range pictureItemRows {
			itemID := pictureItemRow.ItemID
			perspectiveID := pictureItemRow.PerspectiveID

			item := itemsCache[itemID]

			perspective := ""

			if perspectiveID.Valid {
				perspective = perspectives[perspectiveID.Int32]
			}

			resultItems = append(resultItems, PictureNameFormatterItem{
				Item:        item,
				ItemTypeID:  itemTypes[itemID],
				Perspective: perspective,
			})
		}

		result[row.ID] = PictureNameFormatterOptions{
			Items: resultItems,
		}
	}

	return result, nil
}

func (s *Repository) PerspectivesPairs(ctx context.Context, ids []int32) (map[int32]string, error) {
	result := make(map[int32]string, len(ids))

	if len(ids) == 0 {
		return result, nil
	}

	var rows []schema.PerspectiveRow

	err := s.db.Select(schema.PerspectiveTableIDCol, schema.PerspectiveTableNameCol).
		From(schema.PerspectiveTable).
		Where(schema.PerspectiveTableIDCol.In(ids)).
		Order(schema.PerspectiveTablePositionCol.Asc()).
		ScanStructsContext(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("pictures.PerspectivesPairs: scan rows: %w", err)
	}

	for _, row := range rows {
		result[row.ID] = row.Name
	}

	return result, nil
}

func (s *Repository) DfIndex(ctx context.Context) error {
	var sts []struct {
		ID      int64 `db:"id"`
		ImageID int64 `db:"image_id"`
	}

	err := s.db.Select(schema.PictureTableIDCol, schema.PictureTableImageIDCol).
		From(schema.PictureTable).
		LeftJoin(schema.DfHashTable, goqu.On(schema.PictureTableIDCol.Eq(schema.DfHashTablePictureIDCol))).
		Where(
			schema.DfHashTablePictureIDCol.IsNull(),
			schema.PictureTableImageIDCol.IsNotNull(),
		).
		ScanStructsContext(ctx, &sts)
	if err != nil {
		return fmt.Errorf("pictures.DfIndex: scan rows: %w", err)
	}

	rabbitMQ, err := util.ConnectRabbitMQ(s.rabbitMQ)
	if err != nil {
		return fmt.Errorf("pictures.DfIndex: ConnectRabbitMQ: %w", err)
	}

	defer util.Close(rabbitMQ)

	publisher, err := duplicatequeue.NewPublisher(rabbitMQ, s.dfConfig.Queue)
	if err != nil {
		return fmt.Errorf("pictures.DfIndex: Channel: %w", err)
	}
	defer util.Close(publisher)

	for _, st := range sts {
		logging.Infof("%d / %d", st.ID, st.ImageID)

		err = s.doQueueIndexImage(ctx, publisher, st.ID, int(st.ImageID))
		if err != nil {
			return err
		}
	}

	return nil
}

func (s *Repository) DfDistanceSelect(
	options *query.DfDistanceListOptions,
) (*goqu.SelectDataset, error) {
	alias := query.DfDistanceAlias
	aliasTable := goqu.T(alias)

	sqSelect, err := options.Select(s.db, alias)
	if err != nil {
		return nil, fmt.Errorf("pictures.DfDistanceSelect: Select: %w", err)
	}

	return sqSelect.Select(
		aliasTable.Col(schema.DfDistanceTableSrcPictureIDColName),
		aliasTable.Col(schema.DfDistanceTableDstPictureIDColName),
		aliasTable.Col(schema.DfDistanceTableDistanceColName),
	), nil
}

func (s *Repository) DfDistances(
	ctx context.Context, options *query.DfDistanceListOptions, limit uint32,
) ([]*schema.DfDistanceRow, error) {
	var rows []*schema.DfDistanceRow

	sqSelect, err := s.DfDistanceSelect(options)
	if err != nil {
		return nil, err
	}

	err = sqSelect.Limit(uint(limit)).ScanStructsContext(ctx, &rows)

	return rows, errutil.Wrap(err, "pictures.DfDistances: scan rows")
}

func (s *Repository) PictureModerVoteSelect(
	options *query.PictureModerVoteListOptions,
) *goqu.SelectDataset {
	alias := query.PictureModerVoteAlias
	aliasTable := goqu.T(alias)

	return options.Select(s.db, alias).Select(
		aliasTable.Col(schema.PictureModerVoteTablePictureIDColName),
		aliasTable.Col(schema.PictureModerVoteTableUserIDColName),
		aliasTable.Col(schema.PictureModerVoteTableVoteColName),
		aliasTable.Col(schema.PictureModerVoteTableReasonColName),
	)
}

func (s *Repository) PictureModerVotes(
	ctx context.Context, options *query.PictureModerVoteListOptions,
) ([]*schema.PictureModerVoteRow, error) {
	var rows []*schema.PictureModerVoteRow

	err := s.PictureModerVoteSelect(options).ScanStructsContext(ctx, &rows)

	return rows, errutil.Wrap(err, "pictures.PictureModerVotes: scan rows")
}

func (s *Repository) PerspectivePageGroupIDs(ctx context.Context, pageID int32) ([]int32, error) {
	s.perspectiveCacheMutex.Lock()
	defer s.perspectiveCacheMutex.Unlock()

	if ids, ok := s.perspectiveCache[pageID]; ok {
		return ids, nil
	}

	ids, err := s.perspectivePageGroupIDs(ctx, pageID)
	if err != nil {
		return nil, err
	}

	s.perspectiveCache[pageID] = ids

	return ids, nil
}

func (s *Repository) CorrectAllFileNames(ctx context.Context) error {
	const perPage = 100

	for i := 0; ; i++ {
		logging.Infof("Page %d", i)

		var sts []struct {
			ID       int64  `db:"id"`
			Filepath string `db:"filepath"`
		}

		err := s.db.Select(schema.PictureTableIDCol, schema.ImageTableFilepathCol).
			From(schema.PictureTable).
			Join(schema.ImageTable, goqu.On(schema.PictureTableImageIDCol.Eq(schema.ImageTableIDCol))).
			Order(schema.PictureTableIDCol.Asc()).
			Offset(uint(i*perPage)).
			Limit(perPage).ScanStructsContext(ctx, &sts)
		if err != nil {
			return fmt.Errorf("pictures.CorrectAllFileNames: scan rows: %w", err)
		}

		if len(sts) == 0 {
			break
		}

		for _, row := range sts {
			pattern, err := s.FileNamePattern(ctx, row.ID)
			if err != nil {
				return err
			}

			match := strings.Contains(row.Filepath, pattern)
			if match {
				logging.Infof("%d# %s is ok", row.ID, row.Filepath)
			} else {
				logging.Infof("%d# %s not match pattern %s", row.ID, row.Filepath, pattern)

				err = s.CorrectFileNames(ctx, row.ID)
				if err != nil {
					return err
				}
			}
		}
	}

	return nil
}

func (s *Repository) CorrectFileNames(ctx context.Context, id int64) error {
	picture, err := s.Picture(ctx, &query.PictureListOptions{
		ID: id,
	}, nil, OrderByNone)
	if err != nil {
		return err
	}

	if picture.ImageID.Valid {
		pattern, err := s.FileNamePattern(ctx, picture.ID)
		if err != nil {
			return err
		}

		err = s.imageStorage.ChangeImageName(
			ctx,
			int(picture.ImageID.Int64),
			storage.GenerateOptions{
				Pattern: pattern,
			},
		)
		if err != nil {
			return fmt.Errorf("pictures.CorrectFileNames: ChangeImageName: %w", err)
		}
	}

	return nil
}

func (s *Repository) FileNamePattern(ctx context.Context, pictureID int64) (string, error) {
	const (
		maxFilenameNumber = 9999
		maxPictureItems   = 3
	)

	random := rand.New( //nolint:gosec // Generate a public filename.
		rand.NewPCG(uint64(time.Now().UnixNano()), uint64(time.Now().UnixNano())),
	)
	result := strconv.FormatInt(int64((random.Uint32()%maxFilenameNumber)+1), 10)

	filenameFilter := validation.StringSanitizeFilename{}

	var (
		pictureItemInfos []filenameItem
		nameCol          = items.NameOnlyColumn{DB: s.db}
	)

	nameColExpr, err := nameCol.SelectExpr(schema.ItemTableName, schema.CatnameLanguageCode)
	if err != nil {
		return "", fmt.Errorf("pictures.FileNamePattern: SelectExpr: %w", err)
	}

	err = items.LeftJoinItemLanguageCache(
		s.db.Select(schema.ItemTableIDCol, nameColExpr.As("name"), schema.PictureItemTableTypeCol).
			From(schema.ItemTable),
		schema.ItemTableName,
		schema.CatnameLanguageCode,
	).
		Join(schema.PictureItemTable, goqu.On(schema.ItemTableIDCol.Eq(schema.PictureItemTableItemIDCol))).
		Where(schema.PictureItemTablePictureIDCol.Eq(pictureID)).
		Order(goqu.L("?", schema.PictureItemTableTypeCol.Eq(schema.PictureItemTypeContent)).Desc()).
		Limit(maxPictureItems).
		ScanStructsContext(ctx, &pictureItemInfos)
	if err != nil {
		return "", fmt.Errorf("pictures.FileNamePattern: scan rows: %w", err)
	}

	primaryItems := make([]filenameItem, 0, len(pictureItemInfos))

	for _, item := range pictureItemInfos {
		if item.PictureItemTypeID == schema.PictureItemTypeContent {
			primaryItems = append(primaryItems, item)
		}
	}

	switch {
	case len(primaryItems) > 1:
		result, err = s.multipleItemFilename(ctx, pictureID, primaryItems, filenameFilter)
		if err != nil {
			return "", err
		}
	case len(primaryItems) == 1:
		result, err = s.singleItemFilename(ctx, primaryItems, filenameFilter)
		if err != nil {
			return "", err
		}
	case len(pictureItemInfos) > 0:
		parts := make([]string, 0)

		for _, pictureItemInfo := range pictureItemInfos {
			if pictureItemInfo.Name.Valid {
				parts = append(parts, filenameFilter.FilterString(pictureItemInfo.Name.String))
			}
		}

		folder := strings.Join(parts, "/")
		firstChar := folder[:1]
		result = firstChar + "/" + folder
	}

	return strings.ReplaceAll(result, "//", "/"), nil
}

type filenameItem struct {
	ID                int64                  `db:"id"`
	Name              sql.NullString         `db:"name"`
	PictureItemTypeID schema.PictureItemType `db:"type"`
}

func expiredPictures() exp.Expression {
	return goqu.And(schema.PictureTableStatusCol.Eq(schema.PictureStatusRemoving),
		goqu.Or(schema.PictureTableRemovingDateCol.IsNull(),
			schema.PictureTableRemovingDateCol.Lt(goqu.L("CURRENT_DATE - ?::integer", queueLifetimeDays))))
}

func (s *Repository) ClearQueue(ctx context.Context) error {
	var ids []int64

	err := s.db.Select(schema.PictureTableIDCol).From(schema.PictureTable).Where(expiredPictures()).
		Order(schema.PictureTableIDCol.Asc()).Limit(queueBatchSize).ScanValsContext(ctx, &ids)
	if err != nil {
		return fmt.Errorf("list expired pictures: %w", err)
	}

	for _, id := range ids {
		if err := s.clearExpiredPicture(ctx, id); err != nil {
			return err
		}
	}

	return nil
}

// pictureInsertParams holds the fields AddPictureFromReader needs to build the new picture row -
// pulled out solely to keep that already-long function's insert statement from adding to its own
// line count and Halstead volume (golangci-lint's maintidx check).
type pictureInsertParams struct {
	fileSize         int
	height           int
	identity         string
	imageID          int
	license          schema.PictureLicense
	remoteAddr       string
	replacePictureID int64
	sourceURL        string
	userID           int64
	width            int
}

func newPictureRow(params pictureInsertParams) goqu.Record {
	return goqu.Record{
		schema.PictureTableImageIDColName:      params.imageID,
		schema.PictureTableWidthColName:        params.width,
		schema.PictureTableHeightColName:       params.height,
		schema.PictureTableOwnerIDColName:      params.userID,
		schema.PictureTableCreatedAtColName:    schema.Now(),
		schema.PictureTableFilesizeColName:     params.fileSize,
		schema.PictureTableStatusColName:       schema.PictureStatusInbox,
		schema.PictureTableRemovingDateColName: nil,
		schema.PictureTableIPColName:           goqu.Func("INET", params.remoteAddr),
		schema.PictureTableIdentityColName:     params.identity,
		schema.PictureTableReplacePictureIDColName: sql.NullInt64{
			Int64: params.replacePictureID,
			Valid: params.replacePictureID > 0,
		},
		schema.PictureTableLicenseIDColName: params.license,
		schema.PictureTableSourceURLColName: sql.NullString{
			String: params.sourceURL,
			Valid:  len(params.sourceURL) > 0,
		},
		schema.PictureTableChangeSourceURLUserIDColName: sql.NullInt64{
			Int64: params.userID, Valid: len(params.sourceURL) > 0 && params.userID > 0,
		},
		schema.PictureTableChangeSourceURLDateColName: sql.NullTime{
			Time: time.Now(), Valid: len(params.sourceURL) > 0,
		},
	}
}

type UploadOptions struct {
	UserID           int64
	RemoteAddr       string
	ItemID           int64
	PerspectiveID    int32
	ReplacePictureID int64
	AuthorID         int64
	License          schema.PictureLicense
	SourceURL        string
}

func (s *Repository) AddPictureFromReader(
	ctx context.Context,
	handle io.ReadSeeker,
	opts UploadOptions,
) (int64, error) {
	imageConfig, imageType, fileSize, err := readPictureInfo(handle)
	if err != nil {
		return 0, err
	}

	if err := ctx.Err(); err != nil {
		return 0, fmt.Errorf("before picture upload: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), pictureWriteTimeout)
	defer cancel()

	imageID, err := s.imageStorage.AddImageFromReader(
		ctx,
		handle,
		"picture",
		storage.GenerateOptions{
			Extension: imageType,
			Pattern:   fmt.Sprintf("autowp_%d", rand.Int()), //nolint:gosec // Vary the storage filename.
		},
	)
	if err != nil {
		return 0, fmt.Errorf("pictures.AddPictureFromReader: AddImageFromReader: %w", err)
	}

	pictureID, err := s.insertUpload(ctx, imageID, imageConfig, opts)
	if err != nil {
		return 0, errors.Join(err, s.removeUpload(ctx, imageID))
	}

	if err := s.attachPictureItems(ctx, pictureID, opts); err != nil {
		return 0, err
	}

	// rename file to new
	pattern, err := s.FileNamePattern(ctx, pictureID)
	if err != nil {
		return 0, err
	}

	err = s.imageStorage.ChangeImageName(ctx, imageID, storage.GenerateOptions{
		Pattern: pattern,
	})
	if err != nil {
		return 0, fmt.Errorf("pictures.AddPictureFromReader: ChangeImageName: %w", err)
	}

	_, err = handle.Seek(0, 0)
	if err != nil {
		return 0, fmt.Errorf("pictures.AddPictureFromReader: Seek: %w", err)
	}

	err = s.processEXIF(ctx, pictureID, imageType, handle, fileSize, opts.UserID, opts.AuthorID > 0)
	if err != nil {
		return 0, err
	}

	err = s.queueIndexImage(ctx, pictureID, imageID)
	if err != nil {
		return 0, err
	}

	err = s.generateDefaultThumbnails(ctx, imageID)
	if err != nil {
		return 0, err
	}

	return pictureID, nil
}

func readPictureInfo(handle io.ReadSeeker) (image.Config, string, int64, error) {
	imageConfig, imageType, err := image.DecodeConfig(handle)
	if err != nil {
		if errors.Is(err, image.ErrFormat) {
			return image.Config{}, "", 0, fmt.Errorf("%w: %w", ErrInvalidImage, err)
		}

		return image.Config{}, "", 0, fmt.Errorf("decode picture configuration: %w", err)
	}

	if imageConfig.Width < ImageMinWidth || imageConfig.Height < ImageMinHeight {
		return image.Config{}, "", 0, fmt.Errorf(
			"%w: minimum expected size for image should be '%dx%d' but '%dx%d' detected",
			ErrInvalidImage,
			ImageMinWidth,
			ImageMinHeight,
			imageConfig.Width,
			imageConfig.Height,
		)
	}

	if imageConfig.Width > ImageMaxWidth || imageConfig.Height > ImageMaxHeight {
		return image.Config{}, "", 0, fmt.Errorf(
			"%w: maximum expected size for image should be '%dx%d' but '%dx%d' detected",
			ErrInvalidImage, ImageMaxWidth, ImageMaxHeight, imageConfig.Width, imageConfig.Height,
		)
	}

	_, err = handle.Seek(0, 0)
	if err != nil {
		return image.Config{}, "", 0, fmt.Errorf("rewind picture: %w", err)
	}

	switch imageType {
	case sampler.GoFormatJPEG, sampler.GoFormatPNG, sampler.GoFormatAVIF, sampler.GoFormatWebP:

	default:
		return image.Config{}, "", 0, errUnsupportedImageType
	}
	// detect size
	fileSize, err := handle.Seek(0, io.SeekEnd)
	if err != nil {
		return image.Config{}, "", 0, fmt.Errorf("measure picture: %w", err)
	}

	_, err = handle.Seek(0, 0)
	if err != nil {
		return image.Config{}, "", 0, fmt.Errorf("rewind picture: %w", err)
	}

	return imageConfig, imageType, fileSize, nil
}

func (s *Repository) updatePictureSummary(ctx context.Context, id int64) error {
	_, err := s.db.Insert(schema.PictureVoteSummaryTable).Rows(goqu.Record{
		schema.PictureVoteSummaryTablePictureIDColName: id,
		schema.PictureVoteSummaryTablePositiveColName: s.db.Select(goqu.COUNT(goqu.Star())).
			From(schema.PictureVoteTable).
			Where(schema.PictureVoteTablePictureIDCol.Eq(id), schema.PictureVoteTableValueCol.Gt(0)),
		schema.PictureVoteSummaryTableNegativeColName: s.db.Select(goqu.COUNT(goqu.Star())).
			From(schema.PictureVoteTable).
			Where(schema.PictureVoteTablePictureIDCol.Eq(id), schema.PictureVoteTableValueCol.Lt(0)),
	}).OnConflict(goqu.DoUpdate(schema.PictureVoteSummaryTablePictureIDColName, goqu.Record{
		schema.PictureVoteSummaryTablePositiveColName: schema.Excluded(schema.PictureVoteSummaryTablePositiveColName),
		schema.PictureVoteSummaryTableNegativeColName: schema.Excluded(schema.PictureVoteSummaryTableNegativeColName),
	})).Executor().ExecContext(ctx)

	return errutil.Wrap(err, "pictures.updatePictureSummary: execute statement")
}

func (s *Repository) orderBy(
	sqSelect *goqu.SelectDataset, options *query.PictureListOptions, order OrderBy, groupBy bool,
) (*goqu.SelectDataset, bool, error) {
	var (
		alias      = query.PictureAlias
		aliasTable = goqu.T(alias)
	)

	switch order {
	case OrderByComments:
		ctoAlias := alias + "cto"
		col := goqu.T(ctoAlias).Col(schema.CommentTopicTableMessagesColName)
		sqSelect = sqSelect.
			LeftJoin(schema.CommentTopicTable.As(ctoAlias), goqu.On(
				aliasTable.Col(schema.PictureTableIDColName).Eq(
					goqu.T(ctoAlias).Col(schema.CommentTopicTableItemIDColName),
				),
				goqu.T(ctoAlias).
					Col(schema.CommentTopicTableTypeIDColName).
					Eq(schema.CommentMessageTypeIDPictures),
			)).
			GroupBy(col).
			Order(col.Desc())
		groupBy = true
	case OrderByViews:
		pvoAlias := alias + "pvo"
		col := goqu.T(pvoAlias).Col(schema.PictureViewTableViewsColName)
		sqSelect = sqSelect.
			LeftJoin(schema.PictureViewTable.As(pvoAlias), goqu.On(
				aliasTable.Col(schema.PictureTableIDColName).Eq(
					goqu.T(pvoAlias).Col(schema.PictureViewTablePictureIDColName),
				),
			)).
			GroupBy(col).
			Order(col.Desc())
		groupBy = true
	case OrderByModerVotes:
		if options.PictureModerVote == nil {
			return nil, false, errJoinNeededToSortByPictureModerVote
		}

		pmvAlias := query.AppendPictureModerVoteAlias(alias)
		sqSelect = sqSelect.Order(
			goqu.MAX(goqu.T(pmvAlias).Col(schema.PictureModerVoteTableDayDateColName)).Asc(),
		)

	case OrderByLikes:
		pvsAlias := alias + "pvs"
		col := goqu.T(pvsAlias).Col(schema.PictureVoteSummaryTablePositiveColName)
		sqSelect = sqSelect.
			LeftJoin(schema.PictureVoteSummaryTable.As(pvsAlias), goqu.On(
				aliasTable.Col(schema.PictureTableIDColName).Eq(
					goqu.T(pvsAlias).Col(schema.PictureVoteSummaryTablePictureIDColName),
				),
			)).
			GroupBy(col).
			Order(
				col.Desc().NullsLast(),
				aliasTable.Col(schema.PictureTableCreatedAtColName).Desc().NullsLast(),
				aliasTable.Col(schema.PictureTableIDColName).Desc(),
			)
		groupBy = true
	case OrderByDislikes:
		pvsAlias := alias + "pvs"
		col := goqu.T(pvsAlias).Col(schema.PictureVoteSummaryTableNegativeColName)
		sqSelect = sqSelect.
			LeftJoin(schema.PictureVoteSummaryTable.As(pvsAlias), goqu.On(
				aliasTable.Col(schema.PictureTableIDColName).Eq(
					goqu.T(pvsAlias).Col(schema.PictureVoteSummaryTablePictureIDColName),
				),
			)).
			GroupBy(col).
			Order(
				col.Desc().NullsLast(),
				aliasTable.Col(schema.PictureTableCreatedAtColName).Desc().NullsLast(),
				aliasTable.Col(schema.PictureTableIDColName).Desc(),
			)
		groupBy = true

	case OrderByDfDistanceSimilarity:
		if options.DfDistance == nil {
			return nil, false, errJoinNeededToSortByDfDistanceSimilarity
		}

		dfDistanceAlias := query.AppendDfDistanceAlias(alias)
		sqSelect = sqSelect.Order(
			goqu.MIN(goqu.T(dfDistanceAlias).Col(schema.DfDistanceTableDistanceColName)).Asc(),
		)
	case OrderByVotesAndPerspectivesGroupPerspectives:
		if options.PictureItem == nil || options.PictureItem.ItemParentCacheAncestor == nil ||
			options.PictureItem.PerspectiveGroupPerspective == nil {
			return nil, false, errJoinNeededToSortByPerspective
		}

		var (
			piAlias                 = options.PictureItemAlias(alias, 0)
			ipcaAlias               = options.PictureItem.ItemParentCacheAncestorAlias(piAlias)
			pgpAlias                = query.AppendPerspectiveGroupPerspectiveAlias(piAlias)
			col       exp.Orderable = goqu.T(pgpAlias).Col(schema.PerspectiveGroupPerspectiveTablePositionColName)
		)

		if !options.IsIDUnique() {
			col = goqu.MAX(col)
		}

		sqSelect = sqSelect.
			Join(schema.PictureVoteSummaryTable, goqu.On(
				aliasTable.Col(schema.PictureTableIDColName).
					Eq(schema.PictureVoteSummaryTablePictureIDCol),
			)).
			GroupBy(schema.PictureVoteSummaryTablePositiveCol).
			Order(
				goqu.Func(boolOrFunction, goqu.T(ipcaAlias).Col(schema.ItemParentCacheTableSportColName)).Asc(),
				goqu.Func(boolOrFunction, goqu.T(ipcaAlias).Col(schema.ItemParentCacheTableTuningColName)).Asc(),
				col.Asc(),
				schema.PictureVoteSummaryTablePositiveCol.Desc(),
				aliasTable.Col(schema.PictureTableWidthColName).Desc(),
				aliasTable.Col(schema.PictureTableHeightColName).Desc(),
			)
		groupBy = true

	case OrderByPerspectivesGroupPerspectives:
		return orderByGroupPerspectives(sqSelect, options, groupBy)
	case OrderByPerspectives:
		if options.PictureItem == nil {
			return nil, false, errJoinNeededToSortByPerspective
		}

		piAlias := options.PictureItemAlias(alias, 0)

		groupBy = true
		sqSelect = sqSelect.
			LeftJoin(schema.PerspectiveTable, goqu.On(
				goqu.T(piAlias).
					Col(schema.PictureItemTablePerspectiveIDColName).
					Eq(schema.PerspectiveTableIDCol),
			)).
			Order(
				goqu.MIN(schema.PerspectiveTablePositionCol).Asc(),
				aliasTable.Col(schema.PictureTableWidthColName).Desc(),
				aliasTable.Col(schema.PictureTableHeightColName).Desc(),
				aliasTable.Col(schema.PictureTableCreatedAtColName).Desc().NullsLast(),
				aliasTable.Col(schema.PictureTableIDColName).Desc(),
			)
	case OrderByTopPerspectives, OrderByBottomPerspectives, OrderByFrontPerspectives:
		return orderBySelectedPerspectives(sqSelect, options, order, groupBy)

	case OrderByAncestorStockFrontFirst:
		if options.PictureItem == nil || options.PictureItem.ItemParentCacheAncestor == nil ||
			options.PictureItem.ItemParentCacheAncestor.ItemsByParentID == nil {
			return nil, false, errJoinNeededToSortByPerspective
		}

		piAlias := options.PictureItemAlias(alias, 0)
		ipcaAlias := options.PictureItem.ItemParentCacheAncestorAlias(piAlias)
		iAlias := options.PictureItem.ItemParentCacheAncestor.ItemsByParentIDAlias(ipcaAlias)
		perspectiveIDCol := goqu.MAX(
			goqu.T(piAlias).Col(schema.PictureItemTablePerspectiveIDColName),
		)

		sqSelect = sqSelect.Order(
			goqu.Func(boolOrFunction, goqu.T(ipcaAlias).Col(schema.ItemParentCacheTableTuningColName)).Asc(),
			goqu.Func(boolOrFunction, goqu.T(ipcaAlias).Col(schema.ItemParentCacheTableSportColName)).Asc(),
			goqu.Func(boolOrFunction, goqu.T(iAlias).Col(schema.ItemTableIsConceptColName)).Asc(),
			goqu.L("?", perspectiveIDCol.Eq(schema.PerspectiveFrontStrict)).Desc(),
			goqu.L("?", perspectiveIDCol.Eq(schema.PerspectiveFront)).Desc(),
			goqu.L("?", perspectiveIDCol.Eq(schema.Perspective3Div4Left)).Desc(),
			goqu.L("?", perspectiveIDCol.Eq(schema.Perspective3Div4Right)).Desc(),
		)
	case OrderByRandom:
		sqSelect = sqSelect.Order(goqu.Func("RANDOM").Asc())
	default:
		sqSelect = orderByPictureColumns(sqSelect, order)
	}

	return sqSelect, groupBy, nil
}

func orderBySelectedPerspectives(
	sqSelect *goqu.SelectDataset,
	options *query.PictureListOptions,
	order OrderBy,
	groupBy bool,
) (*goqu.SelectDataset, bool, error) {
	alias := query.PictureAlias

	if options.PictureItem == nil {
		return nil, false, errJoinNeededToSortByPerspective
	}

	var perspectives []int64

	switch order {
	case OrderByBottomPerspectives:
		perspectives = specsBottomPerspectives
	case OrderByFrontPerspectives:
		perspectives = frontPerspectives
	default:
		perspectives = specsTopPerspectives
	}

	orderExprs := make([]exp.OrderedExpression, 0, len(perspectives))
	piAlias := options.PictureItemAlias(alias, 0)

	for _, pid := range perspectives {
		var expr exp.Comparable = goqu.T(piAlias).Col(schema.PictureItemTablePerspectiveIDColName)

		if groupBy {
			expr = goqu.MAX(expr)
		}

		orderExprs = append(orderExprs, goqu.L("?", expr.Eq(pid)).Desc())
	}

	sqSelect = sqSelect.Order(orderExprs...)

	return sqSelect, groupBy, nil
}

func orderByGroupPerspectives(
	sqSelect *goqu.SelectDataset,
	options *query.PictureListOptions,
	groupBy bool,
) (*goqu.SelectDataset, bool, error) {
	var (
		alias      = query.PictureAlias
		aliasTable = goqu.T(alias)
	)

	if options.PictureItem == nil {
		return nil, false, errJoinNeededToSortByPerspective
	}

	var exps []exp.OrderedExpression

	piAlias := options.PictureItemAlias(alias, 0)

	if options.PictureItem.ItemID == 0 && options.PictureItem.ItemParentCacheAncestor != nil {
		if options.PictureItem.ItemParentCacheAncestor.ItemsByItemID == nil {
			return nil, false, errJoinNeededToSortByPerspective
		}

		ipcaAlias := options.PictureItem.ItemParentCacheAncestorAlias(piAlias)
		iAlias := options.PictureItem.ItemParentCacheAncestor.ItemsByItemIDAlias(ipcaAlias)
		exps = append(
			exps,
			goqu.Func(boolOrFunction, goqu.T(iAlias).Col(schema.ItemTableIsConceptColName)).Asc(),
		)
		exps = append(
			exps,
			goqu.Func(boolOrFunction, goqu.T(ipcaAlias).Col(schema.ItemParentCacheTableSportColName)).Asc(),
		)
		exps = append(
			exps,
			goqu.Func(boolOrFunction, goqu.T(ipcaAlias).Col(schema.ItemParentCacheTableTuningColName)).Asc(),
		)
	}

	if options.PictureItem.PerspectiveGroupPerspective != nil {
		var (
			pgpAlias               = query.AppendPerspectiveGroupPerspectiveAlias(piAlias)
			col      exp.Orderable = goqu.T(pgpAlias).Col(schema.PerspectiveGroupPerspectiveTablePositionColName)
		)

		if !options.IsIDUnique() {
			col = goqu.MAX(col)
		}

		exps = append(exps, col.Asc())
	}

	exps = append(
		[]exp.OrderedExpression{aliasTable.Col(schema.PictureTableContentCountColName).Asc()},
		exps...)
	exps = append(exps,
		aliasTable.Col(schema.PictureTableWidthColName).Desc(),
		aliasTable.Col(schema.PictureTableHeightColName).Desc(),
	)

	sqSelect = sqSelect.Order(exps...)

	return sqSelect, groupBy, nil
}

func (s *Repository) isAllowedTypeByItemID(
	ctx context.Context, itemID int64, pictureItemType schema.PictureItemType,
) (bool, error) {
	var itemTypeID schema.ItemTableItemTypeID

	success, err := s.db.Select(schema.ItemTableItemTypeIDCol).
		From(schema.ItemTable).Where(schema.ItemTableIDCol.Eq(itemID)).
		ScanValContext(ctx, &itemTypeID)
	if err != nil {
		return false, fmt.Errorf("pictures.isAllowedTypeByItemID: scan result: %w", err)
	}

	if !success {
		return false, sql.ErrNoRows
	}

	return s.isAllowedType(itemTypeID, pictureItemType), nil
}

func (s *Repository) isAllowedType(
	itemTypeID schema.ItemTableItemTypeID,
	pictureItemType schema.PictureItemType,
) bool {
	allowed := map[schema.ItemTableItemTypeID][]schema.PictureItemType{
		schema.ItemTableItemTypeIDBrand: {
			schema.PictureItemTypeContent,
			schema.PictureItemTypeCopyrights,
		},
		schema.ItemTableItemTypeIDCategory: {schema.PictureItemTypeContent},
		schema.ItemTableItemTypeIDEngine:   {schema.PictureItemTypeContent},
		schema.ItemTableItemTypeIDFactory:  {schema.PictureItemTypeContent},
		schema.ItemTableItemTypeIDVehicle:  {schema.PictureItemTypeContent},
		schema.ItemTableItemTypeIDTwins:    {schema.PictureItemTypeContent},
		schema.ItemTableItemTypeIDMuseum:   {schema.PictureItemTypeContent},
		schema.ItemTableItemTypeIDPerson: {
			schema.PictureItemTypeContent, schema.PictureItemTypeAuthor, schema.PictureItemTypeCopyrights,
		},
		schema.ItemTableItemTypeIDCopyright: {schema.PictureItemTypeCopyrights},
	}

	pictureItemTypes, ok := allowed[itemTypeID]
	if !ok {
		return false
	}

	return util.Contains(pictureItemTypes, pictureItemType)
}

func (s *Repository) updateContentCount(ctx context.Context, pictureID int64) error {
	_, err := s.db.Update(schema.PictureTable).
		Set(goqu.Record{
			schema.PictureTableContentCountColName: s.db.Select(goqu.COUNT(goqu.Star())).
				From(schema.PictureItemTable).
				Where(
					schema.PictureItemTablePictureIDCol.Eq(pictureID),
					schema.PictureItemTableTypeCol.Eq(schema.PictureItemTypeContent),
				),
		}).
		Where(schema.PictureTableIDCol.Eq(pictureID)).
		Executor().ExecContext(ctx)

	return errutil.Wrap(err, "pictures.updateContentCount: execute statement")
}

func (s *Repository) queueIndexImage(ctx context.Context, id int64, imageID int) error {
	rabbitMQ, err := util.ConnectRabbitMQ(s.rabbitMQ)
	if err != nil {
		return fmt.Errorf("pictures.queueIndexImage: ConnectRabbitMQ: %w", err)
	}

	defer util.Close(rabbitMQ)

	publisher, err := duplicatequeue.NewPublisher(rabbitMQ, s.dfConfig.Queue)
	if err != nil {
		return fmt.Errorf("pictures.queueIndexImage: Channel: %w", err)
	}
	defer util.Close(publisher)

	return s.doQueueIndexImage(ctx, publisher, id, imageID)
}

func (s *Repository) doQueueIndexImage(
	ctx context.Context,
	publisher *duplicatequeue.Publisher,
	id int64,
	imageID int,
) error {
	// Resolve the current path after ChangeImageName has committed.
	img, err := s.imageStorage.Image(ctx, imageID)
	if err != nil {
		return fmt.Errorf("resolve indexing URL: %w", err)
	}

	msg := DuplicateFinderInputMessage{PictureID: id, URL: img.Src()}

	body, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("pictures.doQueueIndexImage: marshal: %w", err)
	}

	return errutil.Wrap(publisher.Publish(ctx, body), "queue duplicate detection")
}

func (s *Repository) perspectivePageGroupIDs(
	ctx context.Context, pageID int32,
) ([]int32, error) {
	var ids []int32

	err := s.db.Select(schema.PerspectiveGroupTableIDCol).
		From(schema.PerspectiveGroupTable).
		Where(schema.PerspectiveGroupTablePageIDCol.Eq(pageID)).
		Order(schema.PerspectiveGroupTablePositionCol.Asc()).
		ScanValsContext(ctx, &ids)

	return ids, errutil.Wrap(err, "pictures.perspectivePageGroupIDs: scan rows")
}

func (s *Repository) generateDefaultThumbnails(ctx context.Context, imageID int) error {
	_, err := s.imageStorage.FormattedImage(ctx, imageID, "picture-thumb-medium")
	if err != nil {
		return fmt.Errorf("generateDefaultThumbnails(): %w", err)
	}

	return nil
}

func (s *Repository) processEXIF(
	ctx context.Context,
	pictureID int64,
	imageType string,
	handle io.ReadSeeker,
	fileSize, userID int64,
	authorLinked bool,
) error {
	// EXIF is best-effort metadata (date, GPS, author hint). A missing or malformed EXIF block
	// must never fail the upload - the dsoprea parser reports several "no data" / partial-parse
	// conditions as errors that are not exif.ErrNoExif, and some real-world files hit them.
	extractedEXIF, err := extractFromEXIF(imageType, handle, fileSize)
	if err != nil {
		logging.Warnf("processEXIF: skipping EXIF for picture %d: %s", pictureID, err)

		extractedEXIF = exifExtractedValues{}
	}

	skipCopyrightsText, err := s.processEXIFAuthor(ctx, pictureID, extractedEXIF, authorLinked, userID)
	if err != nil {
		return err
	}

	set := goqu.Record{}

	if len(extractedEXIF.copyrights) > 0 && !skipCopyrightsText {
		objection, blocked, err := s.complianceRepository.FindInText(ctx, extractedEXIF.copyrights)
		if err != nil {
			return fmt.Errorf("pictures.processEXIF: FindInText: %w", err)
		}

		if blocked {
			logging.Warnf(
				"processEXIF: picture %d EXIF copyrights text withheld (matches gdpr_objection %d)",
				pictureID, objection.ID,
			)

			if err = s.complianceRepository.RecordHit(ctx, objection.ID); err != nil {
				return fmt.Errorf("pictures.processEXIF: RecordHit: %w", err)
			}
		} else {
			textID, err := s.textStorageRepository.CreateText(ctx, extractedEXIF.copyrights, userID)
			if err != nil {
				return fmt.Errorf("pictures.processEXIF: CreateText: %w", err)
			}

			set[schema.PictureTableCopyrightsTextIDColName] = textID
		}
	}

	if extractedEXIF.gpsInfo != nil {
		lng := extractedEXIF.gpsInfo.Longitude.Decimal()
		lat := extractedEXIF.gpsInfo.Latitude.Decimal()

		if !math.IsNaN(lat) && !math.IsNaN(lng) {
			set[schema.PictureTablePointColName] = goqu.L("ST_Point(?, ?, ?)::geography", lng, lat, schema.SRID)
		}
	}

	if !extractedEXIF.dateTimeTake.IsZero() {
		set[schema.PictureTableTakenYearColName] = extractedEXIF.dateTimeTake.Year()
		set[schema.PictureTableTakenMonthColName] = extractedEXIF.dateTimeTake.Month()
		set[schema.PictureTableTakenDayColName] = extractedEXIF.dateTimeTake.Day()
	}

	if len(set) > 0 {
		_, err = s.db.Update(schema.PictureTable).Set(set).
			Where(schema.PictureTableIDCol.Eq(pictureID)).
			Executor().ExecContext(ctx)
		if err != nil {
			return fmt.Errorf("pictures.processEXIF: execute statement: %w", err)
		}
	}

	return nil
}

// processEXIFAuthor derives author candidates from the EXIF Artist tag (falling back to Copyright
// only when Artist is empty), stores them as advisory suggestions, and — when the uploader left
// the author unset and there is exactly one catalogue match — links that author right away.
//
// Its bool return reports whether the caller should skip saving extractedEXIF.copyrights as the
// picture's free-text copyrights block: when Artist was empty, the Copyright tag doubled as the
// author source, and an unambiguous match was found there, the linked author already conveys that
// exact text - copying it into copyrights too would just duplicate it.
func (s *Repository) processEXIFAuthor(
	ctx context.Context, pictureID int64, extractedEXIF exifExtractedValues, authorLinked bool, userID int64,
) (bool, error) {
	source := schema.PictureAuthorSuggestionSourceEXIFArtist
	rawValue := strings.TrimSpace(extractedEXIF.artist)

	if rawValue == "" {
		source = schema.PictureAuthorSuggestionSourceEXIFCopyright
		rawValue = strings.TrimSpace(extractedEXIF.copyrights)
	}

	if rawValue == "" {
		return false, nil
	}

	personIDs, err := s.ResolveAuthorPersons(ctx, rawValue)
	if err != nil {
		return false, err
	}

	if len(personIDs) == 0 {
		return false, nil
	}

	matchedName := NormalizeAuthorName(rawValue)
	if runes := []rune(matchedName); len(runes) > authorSuggestionRawValueMaxLen {
		matchedName = string(runes[:authorSuggestionRawValueMaxLen])
	}

	rows := make([]schema.PictureAuthorSuggestionRow, 0, len(personIDs))
	for _, personID := range personIDs {
		rows = append(rows, schema.PictureAuthorSuggestionRow{
			ItemID:   personID,
			Source:   source,
			RawValue: matchedName,
		})
	}

	if err = s.SetPictureAuthorSuggestions(ctx, pictureID, rows); err != nil {
		return false, err
	}

	if !authorLinked && len(personIDs) == 1 {
		if _, err = s.CreatePictureItem(
			ctx, pictureID, personIDs[0], schema.PictureItemTypeAuthor, 0, userID,
		); err != nil {
			return false, err
		}
	}

	return source == schema.PictureAuthorSuggestionSourceEXIFCopyright && len(personIDs) == 1, nil
}

func (s *Repository) randomIdentity() string {
	alpha := []rune("abcdefghijklmnopqrstuvwxyz")
	alphaNum := []rune("abcdefghijklmnopqrstuvwxyz0123456789")

	res := make([]rune, schema.PicturesTableIdentityLength)
	res[0] = alpha[rand.IntN(len(alpha))] //nolint:gosec // Public picture slug, not a credential.

	for i := 1; i < schema.PicturesTableIdentityLength; i++ {
		res[i] = alphaNum[rand.IntN(len(alphaNum))] //nolint:gosec // Public picture slug, not a credential.
	}

	return string(res)
}

func (s *Repository) generateIdentity(ctx context.Context) (string, error) {
	var (
		exists   = true
		identity string
		err      error
	)

	for exists {
		identity = s.randomIdentity()

		exists, err = s.Exists(ctx, &query.PictureListOptions{
			Identity: identity,
		})
		if err != nil {
			return "", err
		}
	}

	return identity, nil
}

func (s *Repository) singleItemFilename(
	ctx context.Context,
	primaryItems []filenameItem,
	filenameFilter validation.StringSanitizeFilename,
) (string, error) {
	var result string

	primaryItem := primaryItems[0]
	carCatname := ""

	if primaryItem.Name.Valid {
		carCatname = filenameFilter.FilterString(primaryItem.Name.String)
	}

	brands, _, err := s.itemsRepository.List(ctx, &query.ItemListOptions{
		TypeID: []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDBrand},
		ItemParentCacheDescendant: &query.ItemParentCacheListOptions{
			ItemID: primaryItem.ID,
		},
	}, nil, 0, false)
	if err != nil {
		return "", fmt.Errorf("list picture brands: %w", err)
	}

	switch {
	case len(brands) > 1:
		parts := make([]string, 0)

		for _, brand := range brands {
			if brand.Catname.Valid {
				parts = append(parts, filenameFilter.FilterString(brand.Catname.String))
			}
		}

		slices.Sort(parts)

		carFolder := carCatname

		for _, part := range parts {
			part = strings.ReplaceAll(part, "-", "_")
			carFolder = strings.ReplaceAll(carFolder, part, "")
		}

		carFolder = strings.ReplaceAll(carFolder, "__", "_")
		carFolder = strings.Trim(carFolder, "_-")

		brandsFolder := strings.Join(parts, "/")
		firstChar := brandsFolder[:1]

		result = firstChar + "/" + brandsFolder + "/" + carFolder + "/" + carCatname
	case len(brands) == 1:
		brand := brands[0]
		brandFolder := ""
		stripBrandFolder := ""

		if brand.Catname.Valid {
			brandFolder = filenameFilter.FilterString(brand.Catname.String)
			stripBrandFolder = strings.ReplaceAll(brandFolder, "-", "_")
		}

		firstChar := brandFolder[:1]
		carFolder := carCatname
		carFolder = strings.Trim(strings.ReplaceAll(carFolder, stripBrandFolder, ""), "_-")

		result = strings.Join([]string{
			firstChar,
			brandFolder,
			carFolder,
			carCatname,
		}, "/")
	default:
		carFolder := ""
		if primaryItem.Name.Valid {
			carFolder = filenameFilter.FilterString(primaryItem.Name.String)
		}

		firstChar := carFolder[:1]
		result = firstChar + "/" + carFolder + "/" + carCatname
	}

	return result, nil
}

func (s *Repository) multipleItemFilename(
	ctx context.Context,
	pictureID int64,
	primaryItems []filenameItem,
	filenameFilter validation.StringSanitizeFilename,
) (string, error) {
	var result string

	brands, _, err := s.itemsRepository.List(ctx, &query.ItemListOptions{
		TypeID: []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDBrand},
		ItemParentCacheDescendant: &query.ItemParentCacheListOptions{
			PictureItemsByItemID: &query.PictureItemListOptions{
				PictureID: pictureID,
			},
		},
	}, nil, 0, false)
	if err != nil {
		return "", fmt.Errorf("list picture brands: %w", err)
	}

	parts := make([]string, 0)

	for _, brand := range brands {
		if brand.Catname.Valid {
			parts = append(parts, filenameFilter.FilterString(brand.Catname.String))
		}
	}

	slices.Sort(parts)

	brandsFolder := strings.Join(parts, "/")
	parts = make([]string, 0)

	for _, item := range primaryItems {
		if item.Name.Valid {
			parts = append(parts, filenameFilter.FilterString(item.Name.String))
		}
	}

	itemCatname := strings.Join(parts, "/")
	itemFilename := strings.Join(parts, "_")

	result = itemCatname + "/" + itemFilename
	if len(brandsFolder) > 0 {
		result = brandsFolder + "/" + result
	}

	firstChar := result[:1]
	result = firstChar + "/" + result

	return result, nil
}

func (s *Repository) collectNameIDs(
	ctx context.Context,
	rows []*schema.PictureRow,
	itemIDs map[int64]int32,
	perspectiveIDs map[int32]bool,
) error {
	for _, row := range rows {
		var pictureItemRows []schema.PictureItemRow

		err := s.db.Select(
			schema.PictureItemTableItemIDCol, schema.PictureItemTableCropLeftCol,
			schema.PictureItemTablePerspectiveIDCol,
		).
			From(schema.PictureItemTable).
			Where(
				schema.PictureItemTablePictureIDCol.Eq(row.ID),
				schema.PictureItemTableTypeCol.Eq(schema.PictureItemTypeContent),
			).
			ScanStructsContext(ctx, &pictureItemRows)
		if err != nil {
			return fmt.Errorf("read picture items: %w", err)
		}

		for _, pictureItemRow := range pictureItemRows {
			itemIDs[pictureItemRow.ItemID] = util.NullInt32ToScalar(pictureItemRow.CropLeft)

			if pictureItemRow.PerspectiveID.Valid &&
				util.Contains(prefixedPerspectives, pictureItemRow.PerspectiveID.Int32) {
				perspectiveIDs[pictureItemRow.PerspectiveID.Int32] = true
			}
		}
	}

	return nil
}

func (s *Repository) attachPictureItems(ctx context.Context, pictureID int64, opts UploadOptions) error {
	if opts.ItemID > 0 {
		_, err := s.CreatePictureItem(
			ctx,
			pictureID,
			opts.ItemID,
			schema.PictureItemTypeContent,
			opts.PerspectiveID,
			opts.UserID,
		)
		if err != nil {
			return err
		}
	} else if opts.ReplacePictureID > 0 {
		itemsData, err := s.PictureItems(ctx, &query.PictureItemListOptions{
			PictureID: opts.ReplacePictureID,
		}, PictureItemOrderByNone, 0)
		if err != nil {
			return err
		}

		for _, item := range itemsData {
			var perspectiveID int32
			if item.PerspectiveID.Valid {
				perspectiveID = item.PerspectiveID.Int32
			}

			_, err := s.CreatePictureItem(ctx, pictureID, item.ItemID, item.Type, perspectiveID, opts.UserID)
			if err != nil {
				return err
			}
		}
	}

	if opts.AuthorID > 0 {
		_, err := s.CreatePictureItem(ctx, pictureID, opts.AuthorID, schema.PictureItemTypeAuthor, 0, opts.UserID)
		if err != nil {
			return err
		}
	}

	return nil
}

func orderByPictureColumns(sqSelect *goqu.SelectDataset, order OrderBy) *goqu.SelectDataset {
	aliasTable := goqu.T(query.PictureAlias)

	switch order {
	case OrderByCreatedAtStrictDesc:
		sqSelect = sqSelect.Order(aliasTable.Col(schema.PictureTableCreatedAtColName).Desc().NullsLast())
	case OrderByCreatedAtStrictAsc:
		sqSelect = sqSelect.Order(aliasTable.Col(schema.PictureTableCreatedAtColName).Asc().NullsLast())
	case OrderByCreatedAtDesc:
		sqSelect = sqSelect.Order(
			aliasTable.Col(schema.PictureTableCreatedAtColName).Desc().NullsLast(),
			aliasTable.Col(schema.PictureTableIDColName).Desc(),
		)
	case OrderByCreatedAtAsc:
		sqSelect = sqSelect.Order(
			aliasTable.Col(schema.PictureTableCreatedAtColName).Asc().NullsLast(),
			aliasTable.Col(schema.PictureTableIDColName).Asc(),
		)
	case OrderByResolutionDesc:
		sqSelect = sqSelect.Order(
			aliasTable.Col(schema.PictureTableWidthColName).Desc(),
			aliasTable.Col(schema.PictureTableHeightColName).Desc(),
			aliasTable.Col(schema.PictureTableCreatedAtColName).Desc().NullsLast(),
			aliasTable.Col(schema.PictureTableIDColName).Desc(),
		)
	case OrderByResolutionAsc:
		sqSelect = sqSelect.Order(
			aliasTable.Col(schema.PictureTableWidthColName).Asc(),
			aliasTable.Col(schema.PictureTableHeightColName).Asc(),
		)
	case OrderByFilesizeDesc:
		sqSelect = sqSelect.Order(aliasTable.Col(schema.PictureTableFilesizeColName).Desc())
	case OrderByFilesizeAsc:
		sqSelect = sqSelect.Order(aliasTable.Col(schema.PictureTableFilesizeColName).Asc())
	case OrderByRemovingDate:
		sqSelect = sqSelect.Order(
			aliasTable.Col(schema.PictureTableRemovingDateColName).Desc().NullsLast(),
			aliasTable.Col(schema.PictureTableIDColName).Asc(),
		)
	case OrderByStatus:
		sqSelect = sqSelect.Order(aliasTable.Col(schema.PictureTableStatusColName).Asc())
	case OrderByAcceptDatetimeStrictAsc:
		sqSelect = sqSelect.Order(aliasTable.Col(schema.PictureTableAcceptDatetimeColName).Asc().NullsLast())
	case OrderByAcceptDatetimeStrictDesc:
		sqSelect = sqSelect.Order(aliasTable.Col(schema.PictureTableAcceptDatetimeColName).Desc().NullsLast())
	case OrderByAcceptDatetimeAsc:
		sqSelect = sqSelect.Order(
			aliasTable.Col(schema.PictureTableAcceptDatetimeColName).Asc().NullsLast(),
			aliasTable.Col(schema.PictureTableCreatedAtColName).Asc().NullsLast(),
			aliasTable.Col(schema.PictureTableIDColName).Asc(),
		)
	case OrderByAcceptDatetimeDesc:
		sqSelect = sqSelect.Order(
			aliasTable.Col(schema.PictureTableAcceptDatetimeColName).Desc().NullsLast(),
			aliasTable.Col(schema.PictureTableCreatedAtColName).Desc().NullsLast(),
			aliasTable.Col(schema.PictureTableIDColName).Desc(),
		)
	case OrderByIDDesc:
		sqSelect = sqSelect.Order(aliasTable.Col(schema.PictureTableIDColName).Desc())

	case OrderByIDAsc:
		sqSelect = sqSelect.Order(aliasTable.Col(schema.PictureTableIDColName).Asc())
	}

	return sqSelect
}

func (s *Repository) insertUpload(
	ctx context.Context,
	imageID int,
	dims image.Config,
	opts UploadOptions,
) (int64, error) {
	img, err := s.imageStorage.Image(ctx, imageID)
	if err != nil {
		return 0, fmt.Errorf("pictures.AddPictureFromReader: Image: %w", err)
	}

	identity, err := s.generateIdentity(ctx)
	if err != nil {
		return 0, err
	}

	var pictureID int64

	// add record to db
	success, err := s.db.Insert(schema.PictureTable).
		Rows(newPictureRow(pictureInsertParams{
			fileSize:         int(img.FileSize()),
			height:           dims.Height,
			identity:         identity,
			imageID:          imageID,
			license:          opts.License,
			remoteAddr:       opts.RemoteAddr,
			replacePictureID: opts.ReplacePictureID,
			sourceURL:        opts.SourceURL,
			userID:           opts.UserID,
			width:            dims.Width,
		})).
		Returning(schema.PictureTableIDCol).Executor().ScanValContext(ctx, &pictureID)
	if err != nil {
		return 0, fmt.Errorf("pictures.AddPictureFromReader: scan result: %w", err)
	}

	if !success {
		return 0, errNoRowsReturned
	}

	return pictureID, nil
}

func (s *Repository) reindexEdited(ctx context.Context, id int64, imageID int) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), pictureWriteTimeout)
	defer cancel()

	return s.queueIndexImage(ctx, id, imageID)
}

func (s *Repository) clearExpiredPicture(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin picture cleanup: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var pic schema.PictureRow

	found, err := tx.Select(schema.PictureTableImageIDCol).From(schema.PictureTable).
		Where(schema.PictureTableIDCol.Eq(id), expiredPictures()).ForUpdate(goqu.Wait).ScanStructContext(ctx, &pic)
	if err != nil {
		return fmt.Errorf("lock expired picture: %w", err)
	}

	if !found {
		return nil
	}

	_, err = tx.Delete(schema.PictureItemTable).
		Where(schema.PictureItemTablePictureIDCol.Eq(id)).
		Executor().
		ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("remove picture links: %w", err)
	}

	if err := comments.DeleteTopicTx(ctx, tx, schema.CommentMessageTypeIDPictures, id); err != nil {
		return fmt.Errorf("remove picture discussion: %w", err)
	}

	_, err = tx.Delete(schema.PictureTable).Where(schema.PictureTableIDCol.Eq(id)).Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("remove expired picture: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit picture cleanup: %w", err)
	}

	if !pic.ImageID.Valid {
		return nil
	}

	return s.removeUpload(ctx, int(pic.ImageID.Int64))
}

func (s *Repository) removeUpload(ctx context.Context, id int) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), pictureWriteTimeout)
	defer cancel()

	return errutil.Wrap(s.imageStorage.RemoveImage(ctx, id), "remove picture image")
}
