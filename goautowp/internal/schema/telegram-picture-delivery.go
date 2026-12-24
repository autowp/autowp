package schema

import "github.com/doug-martin/goqu/v9"

const (
	TelegramPictureDeliveryTableName        = "telegram_picture_delivery"
	TelegramPictureDeliveryEventColName     = "event_id"
	TelegramPictureDeliveryChatColName      = "chat_id"
	TelegramPictureDeliveryLanguageColName  = "language"
	TelegramPictureDeliveryPublishedColName = "published"
	TelegramPictureDeliveryLeaseColName     = "lease_until"
)

var (
	TelegramPictureDelivery            = goqu.T(TelegramPictureDeliveryTableName)
	TelegramPictureDeliveryEventCol    = TelegramPictureDelivery.Col(TelegramPictureDeliveryEventColName)
	TelegramPictureDeliveryPictureCol  = TelegramPictureDelivery.Col("picture_id")
	TelegramPictureDeliveryStatusCol   = TelegramPictureDelivery.Col("event_status")
	TelegramPictureDeliveryUserCol     = TelegramPictureDelivery.Col("recipient_user_id")
	TelegramPictureDeliveryIDCol       = TelegramPictureDelivery.Col("id")
	TelegramPictureDeliveryChatCol     = TelegramPictureDelivery.Col(TelegramPictureDeliveryChatColName)
	TelegramPictureDeliveryLanguageCol = TelegramPictureDelivery.Col(TelegramPictureDeliveryLanguageColName)
	TelegramPictureDeliveryIdentityCol = TelegramPictureDelivery.Col("picture_identity")
	TelegramPictureDeliveryLeaseCol    = TelegramPictureDelivery.Col(TelegramPictureDeliveryLeaseColName)
)
