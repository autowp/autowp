package i18nbundle

import (
	"encoding/json/v2"
	"maps"
	"regexp"
	"strings"
	"testing"
	"text/template"

	"github.com/stretchr/testify/require"
)

func readMessages(t *testing.T, name string) map[string]string {
	t.Helper()

	data, err := LocaleFS.ReadFile(name)
	require.NoError(t, err)

	// json/v2 rejects duplicate keys. Pointers distinguish null from a deliberately empty string.
	var entries map[string]*string

	require.NoError(t, json.Unmarshal(data, &entries))
	require.NotEmpty(t, entries)

	messages := make(map[string]string, len(entries))
	for key, value := range entries {
		require.NotNil(t, value, "null message %q", key)
		messages[key] = *value
	}

	return messages
}

// go-i18n parses templates lazily. Check every translation before it can fail at Localize time.
func TestMessagesParseAsTemplates(t *testing.T) {
	t.Parallel()

	files, err := LocaleFS.ReadDir(".")
	require.NoError(t, err)

	for _, file := range files {
		t.Run(file.Name(), func(t *testing.T) {
			t.Parallel()

			for id, value := range readMessages(t, file.Name()) {
				_, err := template.New(id).Parse(value)
				require.NoErrorf(t, err, "message %q: %q", id, value)
			}
		})
	}
}

func TestMessagesComplete(t *testing.T) {
	t.Parallel()

	source := readMessages(t, "en.json")
	files, err := LocaleFS.ReadDir(".")
	require.NoError(t, err)

	fields := regexp.MustCompile(`{{\s*\.(\w+)\s*}}`)
	placeholders := func(message string) []string {
		matches := fields.FindAllStringSubmatch(message, -1)
		names := make([]string, 0, len(matches))

		for _, match := range matches {
			names = append(names, match[1])
		}

		return names
	}

	for _, file := range files {
		if file.Name() == "en.json" {
			continue
		}

		t.Run(file.Name(), func(t *testing.T) {
			t.Parallel()

			expected := maps.Clone(source)
			// FormatList needs a second conjunction for these two languages.
			switch file.Name() {
			case "es.json":
				expected["list/last-separator-before-i"] = source["list/last-separator"]
			case "he.json":
				expected["list/last-separator-before-non-hebrew"] = source["list/last-separator"]
			}

			translated := readMessages(t, file.Name())
			requireTranslations(t, expected, translated, placeholders)
		})
	}
}

func requireTranslations(
	t *testing.T,
	expected, translated map[string]string,
	placeholders func(message string) []string,
) {
	t.Helper()

	for key := range translated {
		_, ok := expected[key]
		require.Truef(t, ok, "unexpected message %q", key)
	}

	for key, original := range expected {
		value, ok := translated[key]
		require.Truef(t, ok, "missing message %q", key)

		if original != "" {
			require.NotEmptyf(t, strings.TrimSpace(value), "empty translation for %q", key)
		}

		require.ElementsMatch(t, placeholders(original), placeholders(value), "message %q", key)
	}
}
