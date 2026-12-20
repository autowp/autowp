package itemofdaycache

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCacheLanguage(t *testing.T) {
	t.Parallel()

	cache := New(nil, nil, []string{"ru", "pt"}, nil, nil)
	for lang, expected := range map[string]string{
		"": "en", "unknown": "en", "RU": "ru", "pt": "pt", "pt_BR": "pt-br", "pt-BR": "pt-br",
	} {
		actual := cache.cacheLanguage(lang)
		require.Equal(t, expected, actual)
		require.Contains(t, cache.contentLanguages, actual)
	}
}
