package pictures

import (
	"testing"

	"github.com/autowp/goautowp/internal/query"
	"github.com/doug-martin/goqu/v9"
	"github.com/stretchr/testify/require"
)

func TestPictureColumnOrder(t *testing.T) {
	t.Parallel()

	repo := &Repository{}
	base := goqu.From(query.PictureAlias).Select(goqu.C("id"))

	for _, tc := range []struct {
		order  OrderBy
		clause string
	}{
		{OrderByNone, ""},
		{OrderByCreatedAtStrictDesc, " ORDER BY \"p\".\"created_at\" DESC NULLS LAST"},
		{OrderByCreatedAtDesc, " ORDER BY \"p\".\"created_at\" DESC NULLS LAST, \"p\".\"id\" DESC"},
		{OrderByIDAsc, " ORDER BY \"p\".\"id\" ASC"},
	} {
		dataset, grouped, err := repo.orderBy(base, &query.PictureListOptions{}, tc.order, true)
		require.NoError(t, err)
		require.True(t, grouped)

		statement, _, err := dataset.ToSQL()
		require.NoError(t, err)
		require.Equal(t, "SELECT \"id\" FROM \"p\""+tc.clause, statement)
	}
}
