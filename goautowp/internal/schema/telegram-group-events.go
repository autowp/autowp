package schema

import "github.com/doug-martin/goqu/v9"

const (
	TelegramMembershipChatColName      = "chat_id"
	TelegramMembershipDateColName      = "event_date"
	TelegramMembershipUpdateColName    = "update_id"
	TelegramGroupRecipientEventColName = "event_id"
	TelegramGroupRecipientChatColName  = "chat_id"
)

var (
	TelegramGroupMigration         = goqu.T("telegram_group_migration")
	TelegramMigrationOldCol        = TelegramGroupMigration.Col("old_chat_id")
	TelegramMigrationNewCol        = TelegramGroupMigration.Col("new_chat_id")
	TelegramGroupMembership        = goqu.T("telegram_group_membership")
	TelegramMembershipChatCol      = TelegramGroupMembership.Col(TelegramMembershipChatColName)
	TelegramMembershipDateCol      = TelegramGroupMembership.Col(TelegramMembershipDateColName)
	TelegramMembershipUpdateCol    = TelegramGroupMembership.Col(TelegramMembershipUpdateColName)
	TelegramGroupRecipient         = goqu.T("telegram_picture_group_recipient")
	TelegramGroupRecipientEventCol = TelegramGroupRecipient.Col(TelegramGroupRecipientEventColName)
	TelegramGroupRecipientChatCol  = TelegramGroupRecipient.Col(TelegramGroupRecipientChatColName)
)
