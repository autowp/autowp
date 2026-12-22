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
