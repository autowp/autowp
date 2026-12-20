package mosts

import (
	"testing"

	"github.com/autowp/goautowp/internal/i18nbundle"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/stretchr/testify/require"
)

func TestPowerLabels(t *testing.T) {
	t.Parallel()

	bundle, err := i18nbundle.New()
	require.NoError(t, err)

	for _, tc := range []struct{ lang, hp, liter, turbo string }{
		{"fr", "cv", "ℓ", "turbo"},
		{"ja", "hp", "l", "ターボチャージャー"},
		{"it", "cavalli (hp)", "l", "turbo"},
		{"ru", "л.с.", "л", "турбонаддув"},
		{"en", "hp", "l", "turbo"},
		{"zh", "马力", "升", "涡轮增压"},
		{"uk", "к.с.", "л", "турбонаддув"},
		{"de", "hp", "l", "Turboaufladung"},
		{"es", "hp", "l", "turbo"},
		{"he", "כ״ס", "ל׳", "טורבו"},
		{"be", "к.с.", "л", "турбанаддзіманне"},
		{"pt-br", "hp", "l", "turbo"},
	} {
		labels, err := localizePower(bundle.Localizer(tc.lang))
		require.NoError(t, err)
		require.Empty(t, labels.turboDescription("none", []int64{schema.EngineTurboNone}))
		require.Equal(t, tc.turbo, labels.turboDescription("yes", []int64{schema.EngineTurboYes}))

		turbo := labels.turboDescription("×2", []int64{schema.EngineTurboX2})
		require.Equal(t, "200 <span class=\"unit\">"+tc.hp+"</span><p class=\"note\">"+
			"2.0 <span class=\"unit\">"+tc.liter+"</span>, "+tc.turbo+" ×2</p>",
			labels.formatPower("200", "", turbo, 2000))
	}
}
