package itemofday

import (
	"database/sql"
	"math/rand"
	"testing"
	"time"

	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	_ "github.com/doug-martin/goqu/v9/dialect/postgres" // enable postgres dialect
	_ "github.com/lib/pq"                               // enable postgres driver
	"github.com/stretchr/testify/require"
)

func seededPicker() *rand.Rand {
	return rand.New(rand.NewSource(1)) //nolint:gosec // Fixed seed for repeatable sampling.
}

func TestCompletenessWeight(t *testing.T) {
	t.Parallel()

	require.InDelta(t, 1.0, completenessWeight(0), 0.0001)
	require.InDelta(t, 4.0, completenessWeight(5), 0.0001)
	require.InDelta(t, 7.0, completenessWeight(10), 0.0001)
	// Beyond the cap the weight stops growing - a section with 40 fully-documented pictures gets
	// no extra pull over one with exactly 10.
	require.InDelta(t, 7.0, completenessWeight(40), 0.0001)
}

func TestPickWeightedFavorsHigherWeight(t *testing.T) {
	t.Parallel()

	candidates := []weightedCandidate{
		{ItemID: 1, CompleteCount: 0},  // weight 1
		{ItemID: 2, CompleteCount: 5},  // weight 4
		{ItemID: 3, CompleteCount: 10}, // weight 7
	}

	rng := seededPicker()

	const trials = 20000

	counts := map[int64]int{}

	for range trials {
		index, found := pickWeightedIndex(candidates, rng)
		require.True(t, found)

		counts[candidates[index].ItemID]++
	}

	// Weights 1:4:7 sum to 12 - expected shares are 1/12, 4/12, 7/12 of the trials. Generous
	// tolerance (the point is "clearly favors higher weight", not pinning the RNG's exact output).
	require.InDelta(t, float64(trials)*1/12, counts[1], float64(trials)*0.03)
	require.InDelta(t, float64(trials)*4/12, counts[2], float64(trials)*0.03)
	require.InDelta(t, float64(trials)*7/12, counts[3], float64(trials)*0.03)

	// The fully-documented item (weight 7) must come out ahead of the undocumented one (weight 1)
	// by roughly the ratio of their weights, not just "some" bias.
	require.Greater(t, counts[3], counts[1]*5)
}

func TestPickWeightedEmpty(t *testing.T) {
	t.Parallel()

	_, found := pickWeightedIndex(nil, seededPicker())
	require.False(t, found)
}

func createRepository(t *testing.T) *Repository {
	t.Helper()

	cfg := config.LoadConfig("../..")

	db, err := sql.Open("postgres", cfg.PostgresDSN)
	require.NoError(t, err)
	db.SetMaxOpenConns(2)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	goquDB := goqu.New("postgres", db)

	s := NewRepository(goquDB)

	return s
}

func TestPickItemOfDay(t *testing.T) {
	t.Parallel()

	s := createRepository(t)
	_, err := s.Pick(t.Context())
	require.NoError(t, err)
}

func calendarRepository(t *testing.T) *Repository {
	t.Helper()

	ctx := t.Context()
	db, err := sql.Open("postgres", config.LoadConfig("../..").PostgresDSN)
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	_, err = db.ExecContext(ctx, `CREATE TEMP TABLE of_day(day_date date primary key,item_id bigint,user_id bigint);
 INSERT INTO of_day VALUES ('2026-12-30',1,NULL),('2026-12-31',NULL,NULL),('2027-01-01',2,NULL);
 CREATE TEMP TABLE item(id bigint primary key);
 INSERT INTO item VALUES (3),(4);
 CREATE TEMP TABLE item_parent_cache(item_id bigint,parent_id bigint);
 INSERT INTO item_parent_cache VALUES(3,3),(4,4),(3,5);
 CREATE TEMP TABLE picture_item(item_id bigint,picture_id bigint,type int);
 INSERT INTO picture_item VALUES (3,1,1),(3,2,2),(3,3,3),(4,4,1);
 CREATE TEMP TABLE picture(id bigint,status text);
 INSERT INTO picture VALUES (1,'accepted'),(2,'accepted'),(3,'accepted'),(4,'accepted');
 CREATE TEMP TABLE yoomoney_operation(operation_id text primary key,label text,review_reason text);`)
	require.NoError(t, err)

	repo := NewRepository(goqu.New("postgres", db))
	repo.now = func() time.Time { return time.Date(2027, 1, 1, 1, 0, 0, 0, time.FixedZone("MSK", 3*3600)) }

	return repo
}

func TestPickOccupiedDay(t *testing.T) {
	t.Parallel()

	repo := calendarRepository(t)
	// The temporary item table lacks year columns, so running the candidate query would fail.
	repo.now = func() time.Time { return time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC) }
	assigned, err := repo.Pick(t.Context())
	require.NoError(t, err)
	require.False(t, assigned)
}

func TestPickRetriesStaleCandidate(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	repo := calendarRepository(t)
	repo.SetMinPictures(1)
	day := repo.now().UTC().Truncate(utcDay)

	// Seed 1 selects the second of two equally weighted items first.
	rng := seededPicker()
	candidates := []weightedCandidate{{ItemID: 3}, {ItemID: 4}}
	assigned, err := repo.SetItemOfDay(ctx, day.AddDate(0, 0, 2), 4, 0)
	require.NoError(t, err)
	require.True(t, assigned)

	assigned, err = repo.pickFrom(ctx, day, candidates, rng)
	require.NoError(t, err)
	require.True(t, assigned)

	current, err := repo.Current(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 3, current.ItemID)

	assigned, err = repo.pickFrom(ctx, day.AddDate(0, 0, 3), []weightedCandidate{{ItemID: 3}, {ItemID: 4}}, rng)
	require.NoError(t, err)
	require.False(t, assigned)
}

func TestPickStopsOnClaimedDay(t *testing.T) {
	t.Parallel()

	repo := calendarRepository(t)
	repo.SetMinPictures(1)
	day := repo.now().UTC().Truncate(utcDay).AddDate(0, 0, 1)
	rng := seededPicker()

	assigned, err := repo.pickFrom(t.Context(), day, []weightedCandidate{{ItemID: 3}, {ItemID: 4}}, rng)
	require.NoError(t, err)
	require.False(t, assigned)

	repo.now = func() time.Time { return day }
	current, err := repo.Current(t.Context())
	require.NoError(t, err)
	require.EqualValues(t, 2, current.ItemID)
}

func TestCalendarUTC(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	repo := calendarRepository(t)
	today := repo.now().UTC().Truncate(utcDay)
	days, err := repo.NextDates(ctx)
	require.NoError(t, err)
	require.Len(t, days, 10)
	require.Equal(t, today, days[0].Date)
	require.True(t, days[0].Free)
	require.False(t, days[1].Free)
	available, err := repo.IsAvailableDate(ctx, days[1].Date)
	require.NoError(t, err)
	require.False(t, available)

	current, err := repo.Current(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, current.ItemID)

	eligible, err := repo.IsComplies(ctx, 3)
	require.NoError(t, err)
	require.False(t, eligible)

	ids, err := repo.PictureItems(ctx, 1)
	require.NoError(t, err)
	require.ElementsMatch(t, []int64{3, 5}, ids)
	repo.SetMinPictures(1)

	review := func(id string, day time.Time, itemID int64, reason error) {
		t.Helper()

		for range 2 {
			require.NoError(t, repo.AssignPaid(ctx, day, itemID, 0, id, "order"))
		}

		var actual string

		found, err := repo.db.From(schema.YooMoneyOperationTable).
			Select(schema.YooMoneyOperationTable.Col(schema.YooMoneyReviewReasonColName)).
			Where(schema.YooMoneyOperationIDCol.Eq(id)).ScanValContext(ctx, &actual)
		require.NoError(t, err)
		require.True(t, found)
		require.Equal(t, reason.Error(), actual)
	}
	review("busy", days[1].Date, 3, ErrDateNotAvailable)
	review("missing", today, 999, errNotEligible)
	review("late", today.AddDate(0, 0, -1), 3, errOutsideCalendar)

	require.NoError(t, repo.AssignPaid(ctx, today, 3, 0, "operation", "order"))
	current, err = repo.Current(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 3, current.ItemID)

	assigned, err := repo.SetItemOfDay(ctx, today, 4, 0)
	require.NoError(t, err)
	require.False(t, assigned)

	repo.now = func() time.Time { return today.AddDate(0, 0, 15) }
	require.NoError(t, repo.AssignPaid(ctx, today, 3, 0, "operation", "order"))
	require.ErrorIs(t, repo.AssignPaid(ctx, today, 3, 0, "operation", "another"), errOperationConflict)
}
