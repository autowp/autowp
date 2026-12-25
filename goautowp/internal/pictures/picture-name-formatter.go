package pictures

import (
	"fmt"
	"html"

	"github.com/autowp/goautowp/internal/i18nbundle"
	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/util"
	"github.com/nicksnyder/go-i18n/v2/i18n"
)

type PictureNameFormatter struct {
	ItemNameFormatter *items.ItemNameFormatter
	i18nBundle        *i18nbundle.I18n
}

func NewPictureNameFormatter(
	itemNameFormatter *items.ItemNameFormatter, i18nBundle *i18nbundle.I18n,
) *PictureNameFormatter {
	return &PictureNameFormatter{
		ItemNameFormatter: itemNameFormatter,
		i18nBundle:        i18nBundle,
	}
}

type PictureNameFormatterOptions struct {
	Name  string
	Items []PictureNameFormatterItem
}

type PictureNameFormatterItem struct {
	Item        items.ItemNameFormatterOptions
	ItemTypeID  schema.ItemTableItemTypeID
	Perspective string
}

func (s *PictureNameFormatter) FormatText(picture PictureNameFormatterOptions, lang string) (string, error) {
	text, _, err := s.Format(picture, lang, true, false)

	return text, err
}

func (s *PictureNameFormatter) FormatHTML(picture PictureNameFormatterOptions, lang string) (string, error) {
	_, rendered, err := s.Format(picture, lang, false, true)

	return rendered, err
}

func (s *PictureNameFormatter) Format(
	picture PictureNameFormatterOptions, lang string, wantText, wantHTML bool,
) (string, string, error) {
	var text, rendered string

	if picture.Name != "" || len(picture.Items) == 0 {
		name := picture.Name
		if name == "" {
			translated, err := s.i18nBundle.Localizer(lang).
				Localize(&i18n.LocalizeConfig{MessageID: "picture/untitled"})
			if err != nil {
				return "", "", fmt.Errorf("localize picture name: %w", err)
			}

			name = translated
		}

		if wantText {
			text = name
		}

		if wantHTML {
			rendered = html.EscapeString(name)
		}

		return text, rendered, nil
	}

	item, prefix, err := s.nameParts(picture.Items, lang)
	if err != nil {
		return "", "", err
	}

	if wantText {
		formatted, err := s.ItemNameFormatter.FormatText(item, lang)
		if err != nil {
			return "", "", fmt.Errorf("format picture name: %w", err)
		}

		text = prefix + formatted
	}

	if wantHTML {
		formatted, err := s.ItemNameFormatter.FormatHTML(item, lang)
		if err != nil {
			return "", "", fmt.Errorf("format picture HTML: %w", err)
		}

		rendered = html.EscapeString(prefix) + formatted
	}

	return text, rendered, nil
}

func (s *PictureNameFormatter) nameParts(
	links []PictureNameFormatterItem, lang string,
) (items.ItemNameFormatterOptions, string, error) {
	if len(links) > 1 {
		item, err := s.sharedPictureItem(links, lang)

		return item, "", err
	}

	link := links[0]
	if link.Perspective == "" {
		return link.Item, "", nil
	}

	translated, err := s.i18nBundle.Localizer(lang).Localize(&i18n.LocalizeConfig{MessageID: link.Perspective})
	if err != nil {
		return link.Item, "", fmt.Errorf("localize perspective: %w", err)
	}

	return link.Item, util.TitleCase(translated, s.i18nBundle.Tag(lang)) + " ", nil
}
