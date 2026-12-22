package mosts

import (
	"testing"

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
