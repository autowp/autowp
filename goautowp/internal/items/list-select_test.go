package items_test

import (
	"testing"

	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/testutil"
	"github.com/stretchr/testify/require"
)

func TestBrandLookupWithoutPaginator(t *testing.T) {
	t.Parallel()

	db, _, logger := testutil.NewPostgres(t, "../..")
	repository := items.NewRepository(db, 0, nil, nil, nil)
	options := &query.ItemListOptions{
		Catname:  "brand-lookup-without-paginator",
		TypeID:   []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDBrand},
		Language: schema.EnglishLanguageCode,
		Limit:    1,
	}

	_, pages, err := repository.List(t.Context(), options, &items.ItemFields{NameOnly: true}, items.OrderByName, false)
	require.NoError(t, err)
	require.Nil(t, pages)
	require.EqualValues(t, 1, logger.Queries.Load())
}

func TestPersonSuggestionsWithoutCount(t *testing.T) {
	t.Parallel()
	db, pool, logger := testutil.NewPostgres(t, "../..")
	ctx := t.Context()
	_, err := pool.ExecContext(ctx, `
		CREATE TEMP TABLE item (LIKE public.item INCLUDING DEFAULTS);
		ALTER TABLE item ADD PRIMARY KEY (id);
		CREATE TEMP TABLE item_language (item_id bigint, name text);`)
	require.NoError(t, err)
	_, err = pool.ExecContext(
		ctx,
		`INSERT INTO item (id, item_type_id, body, produced_exactly) SELECT id, $1, '', false FROM generate_series(1, 13) id`,
		schema.ItemTableItemTypeIDPerson,
	)
	require.NoError(t, err)
	_, err = pool.ExecContext(ctx, `INSERT INTO item_language
		SELECT id, CASE WHEN id = 13 THEN 'Other' ELSE 'Name%_\suffix' END FROM item`)
	require.NoError(t, err)

	repo := items.NewRepository(db, 0, nil, nil, nil)
	options := &query.ItemListOptions{
		TypeID: []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDPerson},
		Name:   `%\%\_\\%`,
		Limit:  10,
	}

	for _, page := range []uint32{0, 1} {
		options.Page = page

		logger.Queries.Store(0)

		rows, pages, err := repo.List(ctx, options, nil, items.OrderByIDAsc, false)
		require.NoError(t, err)
		require.Nil(t, pages)
		require.Len(t, rows, 10)
		require.EqualValues(t, 1, logger.Queries.Load())
	}

	options.Page = 99
	rows, pages, err := repo.List(ctx, options, nil, items.OrderByIDAsc, true)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	require.EqualValues(t, 2, pages.Current)
	require.EqualValues(t, 12, pages.TotalItemCount)
}
