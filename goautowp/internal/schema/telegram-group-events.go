package schema

import "github.com/doug-martin/goqu/v9"

const (
	TelegramMembershipChatName      = "chat_id"
	TelegramMembershipDateName      = "event_date"
	TelegramMembershipUpdateName    = "update_id"
	TelegramGroupRecipientEventName = "event_id"
	TelegramGroupRecipientChatName  = "chat_id"
)

var (
	TelegramGroupMigration      = goqu.T("telegram_group_migration")
	TelegramMigrationOld        = TelegramGroupMigration.Col("old_chat_id")
	TelegramMigrationNew        = TelegramGroupMigration.Col("new_chat_id")
	TelegramGroupMembership     = goqu.T("telegram_group_membership")
	TelegramMembershipChat      = TelegramGroupMembership.Col(TelegramMembershipChatName)
	TelegramMembershipDate      = TelegramGroupMembership.Col(TelegramMembershipDateName)
	TelegramMembershipUpdate    = TelegramGroupMembership.Col(TelegramMembershipUpdateName)
	TelegramGroupRecipient      = goqu.T("telegram_picture_group_recipient")
	TelegramGroupRecipientEvent = TelegramGroupRecipient.Col(TelegramGroupRecipientEventName)
	TelegramGroupRecipientChat  = TelegramGroupRecipient.Col(TelegramGroupRecipientChatName)
)
