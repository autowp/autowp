package mosts

import (
	"fmt"
	"time"

	"github.com/autowp/goautowp/internal/query"
)

const hundred = 100

type YearsRange struct {
	Name    string
	Folder  string
	MinYear int
	MaxYear int
}

const (
	presentFolder      = "today"
	firstDecade        = 1920
	firstPartialDecade = 2020
	decade             = 10
)

func (s *Repository) YearsMenu() []YearsRange {
	return yearsMenu(time.Now().Year())
}

func yearsMenu(current int) []YearsRange {
	periods := []YearsRange{{
		Name: "mosts/period/before1920", Folder: "before1920", MaxYear: firstDecade - 1,
	}}

	for start := firstDecade; start < current; start += decade {
		// Keep the address fixed while the displayed period grows each January.
		end := start + decade - 1
		period := decadeRange(start, min(current-1, end))
		period.Folder = yearFolder(start, end)
		periods = append(periods, period)
	}

	return append(periods,
		YearsRange{Name: "mosts/period/present", Folder: presentFolder, MinYear: current, MaxYear: current},
		YearsRange{Name: "mosts/period/all-time"},
	)
}

func (period YearsRange) filter(now time.Time) query.YearsRange {
	if period.Folder == presentFolder {
		return query.YearsRange{OnDate: now}
	}

	return query.YearsRange{Min: period.MinYear, Max: period.MaxYear}
}

func yearFolder(start, end int) string {
	return fmt.Sprintf("%d-%02d", start, end%hundred)
}

func decadeRange(start, end int) YearsRange {
	folder := yearFolder(start, end)

	return YearsRange{Name: "mosts/period/" + folder, Folder: folder, MinYear: start, MaxYear: end}
}

func resolvePeriod(folder string, current int) (YearsRange, error) {
	for _, period := range yearsMenu(current) {
		if period.Folder == folder {
			return period, nil
		}
	}

	// Older menus published the last completed year in the URL (e.g. 2020-24).
	for year := firstPartialDecade; year < current; year++ {
		start := year - year%decade
		if yearFolder(start, year) == folder {
			return decadeRange(start, year), nil
		}
	}

	return YearsRange{}, fmt.Errorf("%w: %s", ErrYearsRangeNotFound, folder)
}
