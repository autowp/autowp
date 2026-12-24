package schema

import "github.com/doug-martin/goqu/v9"

const (
	TelegramMessageDeliveryMessageColName   = "message_id"
	TelegramMessageDeliveryChatColName      = "chat_id"
	TelegramMessageDeliveryPublishedColName = "published"
	TelegramMessageDeliveryLeaseColName     = "lease_until"
)

var (
	TelegramMessageDelivery           = goqu.T("telegram_message_delivery")
	TelegramMessageDeliveryIDCol      = TelegramMessageDelivery.Col("id")
	TelegramMessageDeliveryMessageCol = TelegramMessageDelivery.Col(TelegramMessageDeliveryMessageColName)
	TelegramMessageDeliveryChatCol    = TelegramMessageDelivery.Col(TelegramMessageDeliveryChatColName)
	TelegramMessageDeliveryLeaseCol   = TelegramMessageDelivery.Col(TelegramMessageDeliveryLeaseColName)
)
