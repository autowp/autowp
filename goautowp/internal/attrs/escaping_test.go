package attrs

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSpecEscaping(t *testing.T) {
	t.Parallel()

	table := CarSpecTable{
		Items: []CarSpecTableItem{{Name: "<b>A & B</b>", YearsHTML: `<small class="month">01.</small>2000`}},
	}
	markup, err := table.Render()
	require.NoError(t, err)
	require.Contains(t, markup, "&lt;b&gt;A &amp; B&lt;/b&gt;")
	require.Contains(t, markup, `<small class="month">01.</small>2000`)

	placement := EnginePlacement{Placement: 1, Orientation: 2}
	require.Equal(t, "&lt;b&gt;, A &amp; B", string(placement.Render(nil, map[int64]string{1: "<b>", 2: "A & B"}, nil)))
}
