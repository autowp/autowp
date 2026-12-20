package pictures

import (
	"fmt"
	"html"

	"github.com/autowp/goautowp/internal/errutil"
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

func (s *PictureNameFormatter) FormatText(
	picture PictureNameFormatterOptions, lang string,
) (string, error) {
	if picture.Name != "" {
		return picture.Name, nil
	}

	if len(picture.Items) > 1 {
		item, err := s.sharedPictureItem(picture.Items, lang)
		if err != nil {
			return "", err
		}

		result, err := s.ItemNameFormatter.FormatText(item, lang)

		return result, errutil.Wrap(err, "pictures.FormatText")
	}

	if len(picture.Items) == 1 {
		item := picture.Items[0]
		prefix := ""

		if item.Perspective != "" {
			localizer := s.i18nBundle.Localizer(lang)

			translated, err := localizer.Localize(&i18n.LocalizeConfig{MessageID: item.Perspective})
			if err != nil {
				return "", fmt.Errorf("pictures.FormatText: localize message: %w", err)
			}

			prefix = util.TitleCase(translated, s.i18nBundle.Tag(lang)) + " "
		}

		formatted, err := s.ItemNameFormatter.FormatText(item.Item, lang)
		if err != nil {
			return "", fmt.Errorf("pictures.FormatText: %w", err)
		}

		return prefix + formatted, nil
	}

	return "Picture", nil
}

func (s *PictureNameFormatter) FormatHTML(
	picture PictureNameFormatterOptions, lang string,
) (string, error) {
	if picture.Name != "" {
		return html.EscapeString(picture.Name), nil
	}

	if len(picture.Items) > 1 {
		item, err := s.sharedPictureItem(picture.Items, lang)
		if err != nil {
			return "", err
		}

		result, err := s.ItemNameFormatter.FormatHTML(item, lang)

		return result, errutil.Wrap(err, "pictures.FormatHTML")
	}

	if len(picture.Items) == 1 {
		item := picture.Items[0]
		prefix := ""

		if item.Perspective != "" {
			localizer := s.i18nBundle.Localizer(lang)

			translated, err := localizer.Localize(&i18n.LocalizeConfig{MessageID: item.Perspective})
			if err != nil {
				return "", fmt.Errorf("pictures.FormatHTML: localize message: %w", err)
			}

			prefix = html.EscapeString(util.TitleCase(translated, s.i18nBundle.Tag(lang))) + " "
		}

		formatted, err := s.ItemNameFormatter.FormatHTML(item.Item, lang)
		if err != nil {
			return "", fmt.Errorf("pictures.FormatHTML: %w", err)
		}

		return prefix + formatted, nil
	}

	return "Picture", nil
}
