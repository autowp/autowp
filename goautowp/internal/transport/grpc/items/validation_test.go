package items

import (
	"testing"

	"github.com/autowp/goautowp/api/pb"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

func TestValidateItemMaskedFields(t *testing.T) {
	t.Parallel()

	item := &pb.Item{
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
		Name:       "  Example    car  ", Body: "  unused  ", BeginMonth: 13, EndMonth: 14,
		EndYear: 2001, Today: wrapperspb.Bool(true),
	}
	violations, err := validateItem(t.Context(), item, nil, []string{"name", "today", "begin_month", "end_month"}, nil)
	require.NoError(t, err)
	require.Equal(t, "Example car", item.GetName())
	require.Equal(t, "  unused  ", item.GetBody())
	require.False(t, item.GetToday().GetValue())
	require.Len(t, violations, 2)
	require.Equal(t, "begin_month", violations[0].GetField())
	require.Equal(t, "end_month", violations[1].GetField())
}

func TestValidateItemEmptyMask(t *testing.T) {
	t.Parallel()

	item := &pb.Item{ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE, Name: "  untouched ", BeginMonth: 13}
	violations, err := validateItem(t.Context(), item, nil, []string{}, nil)
	require.NoError(t, err)
	require.Empty(t, violations)
	require.Equal(t, "  untouched ", item.GetName())
}

func TestValidateItemModelYearRange(t *testing.T) {
	t.Parallel()

	item := &pb.Item{
		ItemTypeId:     pb.ItemType_ITEM_TYPE_VEHICLE,
		BeginModelYear: 2005, EndModelYear: 2004,
		BeginModelYearFraction: " ½ ", EndModelYearFraction: " ¼ ",
	}
	mask := []string{beginModelYearField, beginModelYearFractionField, endModelYearField}
	violations, err := validateItem(t.Context(), item, nil, mask, nil)
	require.NoError(t, err)
	require.Len(t, violations, 2)
	require.Equal(t, beginModelYearField, violations[0].GetField())
	require.Equal(t, endModelYearField, violations[1].GetField())
	require.Equal(t, "½", item.GetBeginModelYearFraction())
	require.Equal(t, " ¼ ", item.GetEndModelYearFraction())
}
