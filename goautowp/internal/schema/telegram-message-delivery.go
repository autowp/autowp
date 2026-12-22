package schema

import "github.com/doug-martin/goqu/v9"

const (
	TelegramMessageDeliveryMessageName   = "message_id"
	TelegramMessageDeliveryChatName      = "chat_id"
	TelegramMessageDeliveryPublishedName = "published"
	TelegramMessageDeliveryLeaseName     = "lease_until"
)

var (
	TelegramMessageDelivery        = goqu.T("telegram_message_delivery")
	TelegramMessageDeliveryID      = TelegramMessageDelivery.Col("id")
	TelegramMessageDeliveryMessage = TelegramMessageDelivery.Col(TelegramMessageDeliveryMessageName)
	TelegramMessageDeliveryChat    = TelegramMessageDelivery.Col(TelegramMessageDeliveryChatName)
	TelegramMessageDeliveryLease   = TelegramMessageDelivery.Col(TelegramMessageDeliveryLeaseName)
)
