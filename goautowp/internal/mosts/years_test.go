package mosts

import (
	"testing"
	"time"

	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/testutil"
	"github.com/doug-martin/goqu/v9"
	"github.com/stretchr/testify/require"
)

func TestRatingPeriods(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		year   int
		folder string
		name   string
		end    int
	}{
		{2026, "2020-29", "2020-25", 2025},
		{2027, "2020-29", "2020-26", 2026},
		{2030, "2020-29", "2020-29", 2029},
		{2031, "2030-39", "2030-30", 2030},
		{2031, "2020-25", "2020-25", 2025},
		{2026, "2020-24", "2020-24", 2024},
		{2026, "2000-09", "2000-09", 2009},
	} {
		period, err := resolvePeriod(tc.folder, tc.year)
		require.NoError(t, err)
		require.Equal(t, tc.end, period.MaxYear)
		require.Equal(t, "mosts/period/"+tc.name, period.Name)
		require.Equal(t, tc.folder, period.Folder)
	}

	for _, folder := range []string{"2020-26", "2021-24", "2030-39", "invalid"} {
		_, err := resolvePeriod(folder, 2026)
		require.ErrorIs(t, err, ErrYearsRangeNotFound)
	}
}

func TestRatingProductionDates(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	db, pool, _ := testutil.NewPostgres(t, "../..")
	_, err := pool.ExecContext(ctx, `
 CREATE TEMP TABLE item (id bigint, begin_order_cache date, end_order_cache date, today boolean);
 INSERT INTO item VALUES
  (1, '2018-01-01', '2018-01-01', true),
  (2, '2026-07-01', '2026-07-01', true),
  (3, '2027-01-01', '2028-12-31', false),
  (4, '2020-01-01', '2026-05-31', false),
  (5, '2026-06-01', '2026-06-30', false),
  (6, '2022-01-01', NULL, true);
 `)
	require.NoError(t, err)

	now := time.Date(2026, time.June, 30, 12, 0, 0, 0, time.UTC)
	for folder, want := range map[string][]int64{
		"today":   {1, 5, 6},
		"2020-29": {1, 4, 6},
		"2010-19": {1},
		"":        {1, 2, 3, 4, 5, 6},
	} {
		period, err := resolvePeriod(folder, now.Year())
		require.NoError(t, err)

		options := query.ItemListOptions{YearsRange: period.filter(now)}
		dataset, err := options.Select(db, query.ItemAlias)
		require.NoError(t, err)

		var ids []int64

		err = dataset.Select(goqu.T(query.ItemAlias).Col(schema.ItemTableIDColName)).ScanValsContext(ctx, &ids)
		require.NoError(t, err)
		require.ElementsMatch(t, want, ids, folder)
	}
}
