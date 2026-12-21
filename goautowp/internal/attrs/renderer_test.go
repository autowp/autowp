package attrs

import (
	"database/sql"
	"testing"

	"github.com/autowp/goautowp/internal/schema"
	"github.com/stretchr/testify/require"
)

func TestVolumeRenderers(t *testing.T) {
	t.Parallel()

	unitID := sql.NullInt64{Int64: 12, Valid: true}
	units := map[int64]I18nUnit{12: {Name: "литры", Abbr: "л"}}

	const suffix = " " + `<span class="unit" title="литры">л</span>`

	boot := BootVolume{Min: 1, Max: 2}
	attribute := &AttributeRow{UnitID: unitID}
	require.Equal(t, "≤ 500"+suffix, string(boot.Render(attribute, map[int64]string{2: "500"}, units)))

	tank := FuelTank{Primary: 58, Secondary: 59}
	attribute = &AttributeRow{Childs: []*AttributeRow{
		{ID: tank.Primary, UnitID: unitID},
		{ID: tank.Secondary, UnitID: unitID},
	}}
	require.Equal(t, "50+20"+suffix, string(tank.Render(attribute, map[int64]string{58: "50", 59: "20"}, units)))
	require.Equal(t, "20"+suffix, string(tank.Render(attribute, map[int64]string{59: "20"}, units)))
}

func TestEmptySpecificationParts(t *testing.T) {
	t.Parallel()

	repo := &Repository{}
	values, err := repo.actualValuesToText(t.Context(), map[int64]map[int64]Value{
		1: {schema.FrontWheelRadiusAttr: {Valid: true, IsEmpty: true}},
	}, "en")
	require.NoError(t, err)

	table := CarSpecTable{Items: []CarSpecTableItem{{Values: values[1]}}}
	wheel := &AttributeRow{ID: schema.FrontWheelAttr}
	cells, filled := table.Cells(wheel)
	require.False(t, filled)
	require.Empty(t, cells[0].Value)

	values[1][schema.FrontWheelTyreWidthAttr] = "205"
	cells, filled = table.Cells(wheel)
	require.True(t, filled)
	require.Equal(t, "205/?? R??", string(cells[0].Value))
}
