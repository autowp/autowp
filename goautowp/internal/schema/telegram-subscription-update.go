package schema

import "github.com/doug-martin/goqu/v9"

const (
	TelegramSubscriptionUpdateTableName      = "telegram_subscription_update"
	TelegramSubscriptionUpdateIDColName      = "update_id"
	TelegramSubscriptionUpdateEnabledColName = "enabled"
)

var (
	TelegramSubscriptionUpdateTable      = goqu.T(TelegramSubscriptionUpdateTableName)
	TelegramSubscriptionUpdateIDCol      = TelegramSubscriptionUpdateTable.Col(TelegramSubscriptionUpdateIDColName)
	TelegramSubscriptionUpdateEnabledCol = TelegramSubscriptionUpdateTable.Col(
		TelegramSubscriptionUpdateEnabledColName,
	)
	TelegramSubscriptionUpdateCreatedAtCol = TelegramSubscriptionUpdateTable.Col("created_at")
)
