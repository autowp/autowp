package items

import (
	"testing"

	"github.com/autowp/goautowp/internal/schema"
	"github.com/stretchr/testify/require"
)

func TestItemScanRow(t *testing.T) {
	t.Parallel()

	var row itemScanRow
	require.Same(t, &row.item.ID, row.destination(schema.ItemTableIDColName))
	require.Same(t, &row.item.NameOnly, row.destination(colNameOnly))
	require.Same(t, &row.groupID, row.destination(batchGroupAlias))
	require.Same(t, &row.position, row.destination(batchPositionAlias))
	require.Same(t, &row.description, row.destination(colDescription))
	require.Nil(t, row.destination("unknown"))

	row.item.ID = 1
	require.NoError(t, row.description.Scan("first"))
	first := row.snapshot()

	row.item.ID = 2
	require.NoError(t, row.description.Scan(nil))
	second := row.snapshot()

	require.Equal(t, int64(1), first.ID)
	require.Equal(t, "first", first.Description)
	require.Equal(t, int64(2), second.ID)
	require.Empty(t, second.Description)
}
