package items

import (
	"context"
	"fmt"
	"strings"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/frontend"
	"github.com/autowp/goautowp/internal/items"
	"github.com/nicksnyder/go-i18n/v2/i18n"
)

func (s *Server) NotificationDelivery() items.NotificationDelivery {
	return items.NotificationDelivery{
		Repository: s.repository,
		Messages:   s.messagingRepository,
		Render:     s.notificationText,
	}
}

func (s *Server) notificationText(
	ctx context.Context,
	row items.NotificationRow,
	event items.Notification,
	lang string,
) (string, error) {
	uri, err := s.hostManager.URIByLanguage(lang)
	if err != nil {
		return "", fmt.Errorf("catalogue host: %w", err)
	}

	name, err := s.formatItemNameText(event.Item, lang)
	if err != nil {
		return "", err
	}

	data := map[string]any{
		messageUserURL:      frontend.UserURL(uri, row.Editor, row.Identity),
		messageItemName:     name,
		messageItemModerURL: frontend.ItemModerURL(uri, event.Item.ID),
	}
	for prefix, item := range map[string]*items.Item{"From": event.From, "To": event.To} {
		if item == nil {
			continue
		}

		label, err := s.formatItemNameText(item, lang)
		if err != nil {
			return "", err
		}

		data[prefix+"Name"] = label
		data[prefix+"URL"] = frontend.ItemModerURL(uri, item.ID)
		data["ParentItemName"] = label
		data["ParentItemModerURL"] = data[prefix+"URL"]
	}

	key, err := s.notificationTemplate(ctx, event, lang, data)
	if err != nil {
		return "", err
	}

	text, err := s.i18n.Localizer(lang).
		Localize(&i18n.LocalizeConfig{DefaultMessage: &i18n.Message{ID: key}, TemplateData: data})

	return text, errutil.Wrap(err, "render catalogue change")
}

func (s *Server) notificationTemplate(
	ctx context.Context,
	event items.Notification,
	lang string,
	data map[string]any,
) (string, error) {
	switch {
	case event.From != nil && event.To != nil:
		return "pm/item-moved", nil
	case event.From != nil:
		return "pm/user-%s-removed-item-%s-%s-from-item-%s-%s", nil
	case event.To != nil:
		return "pm/user-%s-adds-item-%s-%s-to-item-%s-%s", nil
	case event.Previous != nil:
		changes, err := s.buildChangesMessage(
			ctx, event.Previous.ItemRow, event.Item.ItemRow, event.OldName, event.NewName, lang,
		)
		if err != nil {
			return "", err
		}

		data["Changes"] = strings.Join(changes, "\n")

		return "pm/user-%s-edited-vehicle-meta-data-%s-%s-%s", nil
	default:
		changes := make([]string, 0, len(event.Changes))

		localizer := s.i18n.Localizer(lang)
		for _, field := range event.Changes {
			label, err := localizer.Localize(&i18n.LocalizeConfig{DefaultMessage: &i18n.Message{ID: field}})
			if err != nil {
				return "", fmt.Errorf("translate field %s: %w", field, err)
			}

			changes = append(changes, label+" ("+event.Language+")")
		}

		data["Changes"] = strings.Join(changes, "\n")

		return "pm/user-%s-edited-item-language-%s-%s", nil
	}
}
