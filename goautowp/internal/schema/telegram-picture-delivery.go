package schema

import "github.com/doug-martin/goqu/v9"

const (
	TelegramPictureDeliveryTableName     = "telegram_picture_delivery"
	TelegramPictureDeliveryEventName     = "event_id"
	TelegramPictureDeliveryChatName      = "chat_id"
	TelegramPictureDeliveryLanguageName  = "language"
	TelegramPictureDeliveryPublishedName = "published"
	TelegramPictureDeliveryLeaseName     = "lease_until"
)

var (
	TelegramPictureDelivery         = goqu.T(TelegramPictureDeliveryTableName)
	TelegramPictureDeliveryEvent    = TelegramPictureDelivery.Col(TelegramPictureDeliveryEventName)
	TelegramPictureDeliveryPicture  = TelegramPictureDelivery.Col("picture_id")
	TelegramPictureDeliveryStatus   = TelegramPictureDelivery.Col("event_status")
	TelegramPictureDeliveryUser     = TelegramPictureDelivery.Col("recipient_user_id")
	TelegramPictureDeliveryID       = TelegramPictureDelivery.Col("id")
	TelegramPictureDeliveryChat     = TelegramPictureDelivery.Col(TelegramPictureDeliveryChatName)
	TelegramPictureDeliveryLanguage = TelegramPictureDelivery.Col(TelegramPictureDeliveryLanguageName)
	TelegramPictureDeliveryIdentity = TelegramPictureDelivery.Col("picture_identity")
	TelegramPictureDeliveryLease    = TelegramPictureDelivery.Col(TelegramPictureDeliveryLeaseName)
)
