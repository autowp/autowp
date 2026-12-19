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
