package items

import (
	"testing"

	"github.com/nicksnyder/go-i18n/v2/i18n"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/language"
)

func TestRenderYearsHTMLEscapesTranslation(t *testing.T) {
	t.Parallel()

	bundle := i18n.NewBundle(language.English)
	require.NoError(t, bundle.AddMessages(language.English, &i18n.Message{
		ID: "present-time-abbr", Other: "<b>now</b>",
	}))

	today := true
	result, err := RenderYearsHTML(&today, 2000, 1, 0, 0, i18n.NewLocalizer(bundle, "en"))
	require.NoError(t, err)
	require.Contains(t, result, "<small")
	require.Contains(t, result, "&lt;b&gt;now&lt;/b&gt;")
}

func TestRenderYearsRanges(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name                 string
		beginYear, endYear   int32
		beginMonth, endMonth int16
		text, html           string
	}{
		{"same month", 2001, 2001, 3, 3, "03.2001", "03.2001"},
		{"same year", 2001, 2001, 3, 7, "03–07.2001", `<small class="month">03–07.</small>2001`},
		{"different centuries", 1999, 2001, 0, 0, "1999–2001", "1999–2001"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			localizer := i18n.NewLocalizer(i18n.NewBundle(language.English), "en")
			text, err := renderYears(nil, test.beginYear, test.beginMonth, test.endYear, test.endMonth, localizer)
			require.NoError(t, err)
			require.Equal(t, test.text, text)

			html, err := RenderYearsHTML(nil, test.beginYear, test.beginMonth, test.endYear, test.endMonth, localizer)
			require.NoError(t, err)
			require.Equal(t, test.html, html)
		})
	}
}
