package util

import (
	"context"
	"math"
	"testing"

	"github.com/doug-martin/goqu/v9"
	"github.com/stretchr/testify/require"
)

func TestCount32(t *testing.T) {
	t.Parallel()

	for _, value := range []int64{0, 1, math.MaxInt32} {
		count, err := Count32(value)
		require.NoError(t, err)
		require.Equal(t, value, int64(count))
	}

	for _, value := range []int64{-1, math.MaxInt32 + 1, math.MaxInt64} {
		_, err := Count32(value)
		require.ErrorIs(t, err, ErrCountOutOfRange)
	}

	_, err := CountResult32(0, context.Canceled)
	require.ErrorIs(t, err, context.Canceled)
}

func TestPaginatorBounds(t *testing.T) {
	t.Parallel()

	ds := goqu.From("items")
	for _, params := range [][2]uint32{{math.MaxUint32, 1}, {1, math.MaxInt32 + 1}} {
		_, err := NewPaginator(ds, params[0], params[1])
		require.ErrorIs(t, err, ErrInvalidPagination)
	}

	paginator, err := NewPaginator(ds, 2, math.MaxInt32)
	require.NoError(t, err)

	paginator.itemCountCalculated = true
	paginator.itemCount = math.MaxInt32
	pages, err := paginator.GetPages(t.Context())
	require.NoError(t, err)
	require.EqualValues(t, 1073741824, pages.PageCount)
	require.Equal(t, pages.PageCount, pages.Current)
	query, err := paginator.GetCurrentItems(t.Context())
	require.NoError(t, err)
	sql, _, err := query.ToSQL()
	require.NoError(t, err)
	require.Contains(t, sql, "LIMIT 2 OFFSET 2147483646")
}

func TestPaginatorEmpty(t *testing.T) {
	t.Parallel()

	for _, limit := range []int32{0, math.MaxInt32} {
		paginator := Paginator{
			SQLSelect:           goqu.From("items"),
			ItemCountPerPage:    limit,
			CurrentPageNumber:   math.MaxInt32,
			itemCountCalculated: true,
		}
		pages, err := paginator.GetPages(t.Context())
		require.NoError(t, err)
		require.Zero(t, pages.PageCount)
		require.EqualValues(t, 1, pages.Current)
		query, err := paginator.GetCurrentItems(t.Context())
		require.NoError(t, err)
		sql, _, err := query.ToSQL()
		require.NoError(t, err)
		require.NotContains(t, sql, "OFFSET")
	}

	paginator := Paginator{ItemCountPerPage: -1, itemCountCalculated: true}
	_, err := paginator.GetCurrentItems(t.Context())
	require.ErrorIs(t, err, ErrInvalidPagination)
}
