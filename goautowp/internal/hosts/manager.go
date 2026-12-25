package hosts

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"

	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/schema"
	"golang.org/x/text/language"
)

var errHostForLanguageNotFound = errors.New("host for language not found")

type Manager struct {
	languages map[string]config.LanguageConfig
	matcher   language.Matcher
	locales   []string
}

func NewManager(languages map[string]config.LanguageConfig) *Manager {
	locales := make([]string, 0, len(languages))
	if _, ok := languages[schema.EnglishLanguageCode]; ok {
		locales = append(locales, schema.EnglishLanguageCode)
	}

	for _, key := range slices.Sorted(maps.Keys(languages)) {
		if key != schema.EnglishLanguageCode {
			locales = append(locales, key)
		}
	}

	tags := make([]language.Tag, len(locales))
	for i, key := range locales {
		tags[i] = language.Make(key)
	}

	return &Manager{
		matcher:   language.NewMatcher(tags),
		locales:   locales,
		languages: languages,
	}
}

func (s *Manager) PreferredLanguage(header string) string {
	if len(s.locales) == 0 {
		return schema.EnglishLanguageCode
	}

	tags, _, _ := language.ParseAcceptLanguage(header)
	_, idx, _ := s.matcher.Match(tags...)

	return s.locales[idx]
}

func (s *Manager) URIByLanguage(lang string) (*url.URL, error) {
	langConfig, ok := s.languages[lang]

	if !ok {
		return nil, fmt.Errorf("%w: `%s`", errHostForLanguageNotFound, lang)
	}

	result, err := url.Parse("https://" + langConfig.Hostname)

	return result, errutil.Wrap(err, "hosts.URIByLanguage: Parse")
}

func (s *Manager) TimezoneByLanguage(lang string) (string, error) {
	langConfig, ok := s.languages[lang]

	if !ok {
		return "", fmt.Errorf("%w: `%s`", errHostForLanguageNotFound, lang)
	}

	return langConfig.Timezone, nil
}
