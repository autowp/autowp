package itemofday

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math/rand"
	"time"

	"github.com/autowp/goautowp/internal/dbtx"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
)

var (
	errItemIDMustBeDefined = errors.New("itemID must be defined")
	ErrDateNotAvailable    = errors.New("date is not available")
	errOperationConflict   = errors.New("operation already recorded with different label")
	errContributorMissing  = errors.New("contributor unavailable")
	errOutsideCalendar     = errors.New("date outside booking window")
	errInvalidOperation    = errors.New("missing payment operation ID")
	errNotEligible         = errors.New("item does not qualify for vehicle of the day")
)

const (
	utcDay                  = 24 * time.Hour
	calendarDays            = 10
	defaultMinPictures      = 3
	YoomoneyLabelDateFormat = time.DateOnly

	picturesCountAlias = "p_count"
	completeCountAlias = "p_complete_count"

	// The weighted-random pick in Pick() favors items whose accepted pictures have both an
	// author and a non-unknown licence ("fully documented"): weight ramps linearly from 1 (no
	// fully-documented pictures) to completeCountMaxWeight at completeCountCap such pictures, then
	// stops growing - a section with e.g. 40 fully-documented pictures gets no extra pull beyond
	// the cap over one with 10, so it can't come to dominate the daily pick. The 1->7 span over
	// [0,10] is chosen so a section with 5 fully-documented pictures - the point actually asked
	// for - lands at 4x the baseline weight.
	completeCountCap       = 10
	completeCountMaxWeight = 7.0
)

type Repository struct {
	db          *goqu.Database
	now         func() time.Time
	minPictures int
}

type NextDate struct {
	Date time.Time
	Free bool
}

type CandidateRecord struct {
	ItemID int64 `db:"id"`
	Count  int64 `db:"p_count"`
}

type weightedCandidate struct {
	ItemID        int64 `db:"id"`
	CompleteCount int64 `db:"p_complete_count"`
}

// completenessWeight is the weighted-random pick's relative pull for an item whose accepted
// pictures include completeCount "fully documented" ones (both a credited author and a
// non-unknown licence): a linear ramp from 1 (none) to completeCountMaxWeight at
// completeCountCap such pictures, capped beyond that so a section that happens to have e.g. 40
// fully-documented pictures gets no extra pull over one with 10 - it can't come to dominate the
// daily pick. The 1->7 span over [0,10] is chosen so 5 fully-documented pictures lands at 4x the
// baseline weight.
func completenessWeight(completeCount int64) float64 {
	if completeCount > completeCountCap {
		completeCount = completeCountCap
	}

	return 1 + (completeCountMaxWeight-1)*float64(completeCount)/float64(completeCountCap)
}

// pickWeightedIndex samples proportionally to the number of documented pictures, with a baseline and cap.
func pickWeightedIndex(candidates []weightedCandidate, rng *rand.Rand) (int, bool) {
	total := 0.0
	for _, c := range candidates {
		total += completenessWeight(c.CompleteCount)
	}

	if total <= 0 {
		return 0, false
	}

	threshold := rng.Float64() * total

	sum := 0.0
	for i, c := range candidates {
		sum += completenessWeight(c.CompleteCount)
		if threshold < sum {
			return i, true
		}
	}

	// Floating-point rounding can leave threshold a hair below total after the loop above -
	// the last candidate is the correct pick either way.
	return len(candidates) - 1, true
}

func NewRepository(db *goqu.Database) *Repository {
	return &Repository{
		db:          db,
		now:         time.Now,
		minPictures: defaultMinPictures,
	}
}

func (s *Repository) SetMinPictures(value int) {
	s.minPictures = value
}

func (s *Repository) NextDates(ctx context.Context) ([]NextDate, error) {
	today := s.now().UTC().Truncate(utcDay)

	var occupied []time.Time

	err := s.db.From(schema.OfDayTable).Select(schema.OfDayTableDayDateCol).Where(
		schema.OfDayTableDayDateCol.Gte(today.Format(time.DateOnly)),
		schema.OfDayTableDayDateCol.Lt(today.AddDate(0, 0, calendarDays).Format(time.DateOnly)),
		schema.OfDayTableItemIDCol.IsNotNull(),
	).ScanValsContext(ctx, &occupied)
	if err != nil {
		return nil, fmt.Errorf("read occupied dates: %w", err)
	}

	busy := make(map[string]bool, len(occupied))
	for _, day := range occupied {
		busy[day.Format(time.DateOnly)] = true
	}

	result := make([]NextDate, calendarDays)
	for i := range result {
		day := today.AddDate(0, 0, i)
		result[i] = NextDate{Date: day, Free: !busy[day.Format(time.DateOnly)]}
	}

	return result, nil
}

func (s *Repository) IsAvailableDate(ctx context.Context, date time.Time) (bool, error) {
	days, err := s.NextDates(ctx)
	if err != nil {
		return false, err
	}

	target := date.UTC().Truncate(utcDay)

	for _, day := range days {
		if day.Date.Equal(target) {
			return day.Free, nil
		}
	}

	return false, nil
}

func (s *Repository) Pick(ctx context.Context) (bool, error) {
	day := s.now().UTC().Truncate(utcDay)

	var currentID int64

	occupied, err := s.db.From(schema.OfDayTable).Select(schema.OfDayTableItemIDCol).Where(
		schema.OfDayTableDayDateCol.Eq(day.Format(time.DateOnly)),
		schema.OfDayTableItemIDCol.IsNotNull(),
	).Executor().ScanValContext(ctx, &currentID)
	if err != nil {
		return false, fmt.Errorf("check current calendar day: %w", err)
	}

	if occupied {
		return false, nil
	}

	candidates, err := s.candidates(ctx)
	if err != nil {
		return false, err
	}

	rng := rand.New(rand.NewSource(time.Now().UnixNano())) //nolint:gosec // Random item selection only.

	return s.pickFrom(ctx, day, candidates, rng)
}

func (s *Repository) CandidateQuery() *goqu.SelectDataset {
	sqSelect := s.db.Select(
		schema.ItemTableIDCol,
		goqu.COUNT(goqu.DISTINCT(schema.PictureTableIDCol)).As(picturesCountAlias),
	).
		From(schema.ItemTable).
		Join(schema.ItemParentCacheTable, goqu.On(schema.ItemTableIDCol.Eq(schema.ItemParentCacheTableParentIDCol))).
		Join(schema.PictureItemTable, goqu.On(schema.ItemParentCacheTableItemIDCol.Eq(schema.PictureItemTableItemIDCol))).
		Join(schema.PictureTable, goqu.On(schema.PictureItemTablePictureIDCol.Eq(schema.PictureTableIDCol))).
		Where(
			schema.PictureTableStatusCol.Eq(schema.PictureStatusAccepted),
			schema.PictureItemTableTypeCol.Eq(schema.PictureItemTypeContent),
			schema.ItemTableIDCol.NotIn(
				s.db.Select(schema.OfDayTableItemIDCol).
					From(schema.OfDayTable).
					Where(schema.OfDayTableItemIDCol.IsNotNull()),
			),
		).
		GroupBy(schema.ItemTableIDCol).
		Having(goqu.COUNT(goqu.DISTINCT(schema.PictureTableIDCol)).Gte(s.minPictures))

	return sqSelect
}

func (s *Repository) IsComplies(ctx context.Context, itemID int64) (bool, error) {
	if itemID == 0 {
		return false, errItemIDMustBeDefined
	}

	sqSelect := s.CandidateQuery().Where(schema.ItemTableIDCol.Eq(itemID))

	rec := CandidateRecord{}

	success, err := sqSelect.Executor().ScanStructContext(ctx, &rec)
	if err != nil {
		return false, fmt.Errorf("itemofday.IsComplies: scan result: %w", err)
	}

	if !success {
		return false, nil
	}

	return rec.ItemID != 0, nil
}

func (s *Repository) SetItemOfDay(
	ctx context.Context,
	dateTime time.Time,
	itemID, userID int64,
) (bool, error) {
	err := s.tryAssign(ctx, dateTime, itemID, userID)
	if errors.Is(err, ErrDateNotAvailable) || errors.Is(err, errNotEligible) {
		return false, nil
	}

	return err == nil, err
}

// AssignPaid acknowledges a verified payment only after an appointment or a review reason is durable.
// A retry must be recognized even after its day leaves the calendar.
func (s *Repository) AssignPaid(
	ctx context.Context,
	day time.Time,
	itemID, userID int64,
	operationID, label string,
) error {
	if operationID == "" {
		return errInvalidOperation
	}

	var review error

	err := dbtx.Within(ctx, s.db, func(tx *goqu.TxDatabase) error {
		duplicate, err := recordOperation(ctx, tx, operationID, label)
		if err != nil || duplicate {
			return err
		}

		writer := *s
		writer.db = dbtx.Database(tx)

		err = writer.placePayment(ctx, tx, day, itemID, userID)
		if !requiresReview(err) {
			return err
		}

		review = err
		_, err = tx.Update(schema.YooMoneyOperationTable).Set(goqu.Record{
			schema.YooMoneyReviewReasonColName: review.Error(),
		}).Where(schema.YooMoneyOperationIDCol.Eq(operationID)).Executor().ExecContext(ctx)

		return errutil.Wrap(err, "record paid assignment conflict")
	})
	if err != nil {
		return errutil.Wrap(err, "assign paid vehicle of the day")
	}

	if review != nil {
		logging.Warnf("YooMoney operation %q requires manual review: %s", operationID, review)
	}

	return nil
}

// PictureItems includes both direct associations and their catalogue ancestors.
func (s *Repository) PictureItems(ctx context.Context, pictureID int64) ([]int64, error) {
	direct := s.db.From(schema.PictureItemTable).Select(schema.PictureItemTableItemIDCol).
		Where(schema.PictureItemTablePictureIDCol.Eq(pictureID))
	ancestors := s.db.From(schema.ItemParentCacheTable).Select(schema.ItemParentCacheTableParentIDCol).
		Where(schema.ItemParentCacheTableItemIDCol.In(direct))

	var ids []int64

	err := direct.Union(ancestors).ScanValsContext(ctx, &ids)

	return ids, errutil.Wrap(err, "read featured picture items")
}

func (s *Repository) Ancestors(ctx context.Context, ids []int64) ([]int64, error) {
	var parents []int64

	err := s.db.From(schema.ItemParentCacheTable).Select(schema.ItemParentCacheTableParentIDCol).Distinct().
		Where(schema.ItemParentCacheTableItemIDCol.In(ids), schema.ItemParentCacheTableParentIDCol.NotIn(ids)).
		ScanValsContext(ctx, &parents)

	return parents, errutil.Wrap(err, "read featured ancestors")
}

func (s *Repository) Current(ctx context.Context) (*schema.OfDayRow, error) {
	var st schema.OfDayRow

	success, err := s.db.Select(schema.OfDayTableItemIDCol, schema.OfDayTableUserIDCol).
		From(schema.OfDayTable).
		Where(schema.OfDayTableDayDateCol.Lte(s.now().UTC().Format(time.DateOnly)), schema.OfDayTableItemIDCol.IsNotNull()).
		Order(schema.OfDayTableDayDateCol.Desc()).
		Limit(1).
		ScanStructContext(ctx, &st)
	if err != nil {
		return nil, fmt.Errorf("itemofday.Current: scan result: %w", err)
	}

	if !success {
		return nil, sql.ErrNoRows
	}

	return &st, nil
}

func (s *Repository) pickFrom(
	ctx context.Context,
	day time.Time,
	candidates []weightedCandidate,
	rng *rand.Rand,
) (bool, error) {
	for len(candidates) > 0 {
		index, found := pickWeightedIndex(candidates, rng)
		if !found {
			break
		}

		id := candidates[index].ItemID

		err := s.tryAssign(ctx, day, id, 0)
		switch {
		case errors.Is(err, errNotEligible):
			// A concurrent change invalidated this candidate. Retry without replacement.
			last := len(candidates) - 1
			candidates[index] = candidates[last]
			candidates = candidates[:last]
		case errors.Is(err, ErrDateNotAvailable):
			return false, nil
		case err != nil:
			return false, err
		default:
			logging.Infof("ItemOfDay: selected item %d", id)

			return true, nil
		}
	}

	logging.Warning("ItemOfDay: candidate not found")

	return false, nil
}

func (s *Repository) tryAssign(ctx context.Context, dateTime time.Time, itemID, userID int64) error {
	err := dbtx.Within(ctx, s.db, func(tx *goqu.TxDatabase) error {
		writer := *s
		writer.db = dbtx.Database(tx)

		return writer.assignCandidate(ctx, tx, dateTime, itemID, userID)
	})

	return errutil.Wrap(err, "assign vehicle of the day")
}

func (s *Repository) candidates(ctx context.Context) ([]weightedCandidate, error) {
	// A picture counts as "fully documented" once it has both a credited author (a picture_item
	// row of type Author - independent of the plain item/picture join in CandidateQuery, which
	// only ever matches the picture's content link) and a non-unknown licence.
	authorExists := s.db.Select(goqu.L("1")).
		From(schema.PictureItemTable).
		Where(
			schema.PictureItemTablePictureIDCol.Eq(schema.PictureTableIDCol),
			schema.PictureItemTableTypeCol.Eq(schema.PictureItemTypeAuthor),
		)

	// Replace CandidateQuery's projection rather than appending to it: weightedCandidate only
	// needs id and the complete-count, and goqu's ScanStructs errors on any returned column
	// (p_count) that has no matching struct field. The GROUP BY / HAVING from CandidateQuery
	// stay - HAVING refers to the aggregate expression itself, not the dropped alias.
	sqSelect := s.CandidateQuery().
		Where(goqu.Or(
			goqu.And(
				schema.ItemTableBeginYearCol.Gt(0),
				schema.ItemTableEndYearCol.Gt(0),
			),
			goqu.And(
				schema.ItemTableBeginModelYearCol.Gt(0),
				schema.ItemTableEndModelYearCol.Gt(0),
			),
		)).
		Select(
			schema.ItemTableIDCol,
			goqu.L(
				"COUNT(DISTINCT ?) FILTER (WHERE ? != ? AND EXISTS ?)",
				schema.PictureTableIDCol, schema.PictureTableLicenseIDCol, schema.PictureLicenseUnknown, authorExists,
			).As(completeCountAlias),
		)

	// The full candidate list is small (once-a-day job, over the count of catalogue items with
	// >= minPictures accepted pictures) - picking the weighted draw in Go is far simpler and more
	// testable than encoding it as a single SQL ORDER BY expression, and there's no latency budget
	// here worth trading that away for.
	var candidates []weightedCandidate

	err := sqSelect.Executor().ScanStructsContext(ctx, &candidates)
	if err != nil {
		return nil, fmt.Errorf("itemofday.candidates: scan rows: %w", err)
	}

	return candidates, nil
}

func requiresReview(err error) bool {
	return errors.Is(err, ErrDateNotAvailable) || errors.Is(err, errOutsideCalendar) ||
		errors.Is(err, errNotEligible) || errors.Is(err, errContributorMissing)
}

func (s *Repository) placePayment(ctx context.Context, tx *goqu.TxDatabase, day time.Time, itemID, userID int64) error {
	today := s.now().UTC().Truncate(utcDay)
	if day.Before(today) || !day.Before(today.AddDate(0, 0, calendarDays)) {
		return errOutsideCalendar
	}

	free, err := s.IsAvailableDate(ctx, day)
	if err != nil {
		return err
	}

	if !free {
		return ErrDateNotAvailable
	}

	if userID > 0 {
		var contributor int64

		found, err := tx.From(schema.UserTable).Select(schema.UserTableIDCol).
			Where(schema.UserTableIDCol.Eq(userID), schema.UserTableDeletedCol.IsFalse()).
			ForShare(goqu.Wait).ScanValContext(ctx, &contributor)
		if err != nil {
			return fmt.Errorf("check contributor: %w", err)
		}

		if !found {
			return errContributorMissing
		}
	}

	return s.assignCandidate(ctx, tx, day, itemID, userID)
}

func (s *Repository) assignCandidate(
	ctx context.Context, tx *goqu.TxDatabase, day time.Time, itemID, userID int64,
) error {
	// Serialize the eligibility check for application writes only. Manual
	// calendar entries can still reuse an item on other dates.
	var locked int64

	found, err := tx.From(schema.ItemTable).Select(schema.ItemTableIDCol).
		Where(schema.ItemTableIDCol.Eq(itemID)).ForNoKeyUpdate(goqu.Wait).ScanValContext(ctx, &locked)
	if err != nil {
		return fmt.Errorf("lock candidate: %w", err)
	}

	if !found {
		return errNotEligible
	}

	eligible, err := s.IsComplies(ctx, itemID)
	if err != nil {
		return err
	}

	if !eligible {
		return errNotEligible
	}

	return claimDay(ctx, tx, day, itemID, userID)
}

func recordOperation(ctx context.Context, tx *goqu.TxDatabase, id, label string) (bool, error) {
	var inserted string

	ok, err := tx.Insert(schema.YooMoneyOperationTable).Rows(goqu.Record{
		schema.YooMoneyOperationIDColName: id, schema.YooMoneyOperationLabelColName: label,
	}).OnConflict(goqu.DoNothing()).Returning(schema.YooMoneyOperationIDCol).Executor().ScanValContext(ctx, &inserted)
	if err != nil {
		return false, fmt.Errorf("record payment: %w", err)
	}

	if ok {
		return false, nil
	}

	var previous string

	found, err := tx.From(schema.YooMoneyOperationTable).Select(schema.YooMoneyOperationLabelCol).
		Where(schema.YooMoneyOperationIDCol.Eq(id)).ScanValContext(ctx, &previous)
	if err != nil {
		return false, fmt.Errorf("read payment receipt: %w", err)
	}

	if !found || previous != label {
		return false, errOperationConflict
	}

	return true, nil
}

func claimDay(ctx context.Context, tx *goqu.TxDatabase, day time.Time, itemID, userID int64) error {
	user := sql.NullInt64{Int64: userID, Valid: userID > 0}

	res, err := tx.Insert(schema.OfDayTable).Rows(goqu.Record{
		schema.OfDayTableDayDateColName: day.UTC().Format(time.DateOnly),
		schema.OfDayTableItemIDColName:  itemID,
		schema.OfDayTableUserIDColName:  user,
	}).OnConflict(goqu.DoUpdate(schema.OfDayTableDayDateColName, goqu.Record{
		schema.OfDayTableItemIDColName: itemID, schema.OfDayTableUserIDColName: user,
	}).Where(schema.OfDayTableItemIDCol.IsNull())).Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("claim calendar day: %w", err)
	}

	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("read calendar result: %w", err)
	}

	if n == 0 {
		return ErrDateNotAvailable
	}

	return nil
}
