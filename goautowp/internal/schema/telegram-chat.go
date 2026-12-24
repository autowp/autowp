package schema

import (
	"database/sql"

	"github.com/doug-martin/goqu/v9"
)

const (
	TelegramChatTableName = "telegram_chat"

	TelegramChatTableChatIDColName       = "chat_id"
	TelegramChatTableUserIDColName       = "user_id"
	TelegramChatPendingUserColName       = "pending_user_id"
	TelegramChatExpiresColName           = "token_expires_at"
	TelegramChatTableTokenColName        = "token"
	TelegramChatMessagesCommandIDColName = "messages_command_id"
	TelegramChatTableMessagesColName     = "messages"
)

var (
	TelegramChatTable                = goqu.T(TelegramChatTableName)
	TelegramChatTableChatIDCol       = TelegramChatTable.Col(TelegramChatTableChatIDColName)
	TelegramChatTableUserIDCol       = TelegramChatTable.Col(TelegramChatTableUserIDColName)
	TelegramChatPendingUserCol       = TelegramChatTable.Col(TelegramChatPendingUserColName)
	TelegramChatExpiresCol           = TelegramChatTable.Col(TelegramChatExpiresColName)
	TelegramChatTableTokenCol        = TelegramChatTable.Col(TelegramChatTableTokenColName)
	TelegramChatMessagesCommandIDCol = TelegramChatTable.Col(TelegramChatMessagesCommandIDColName)
	TelegramChatTableMessagesCol     = TelegramChatTable.Col(TelegramChatTableMessagesColName)
)

const TelegramIdentityUpdateCreatedColName = "created_at"

const TelegramIdentityUpdateReplyColName = "reply"

var (
	TelegramIdentityUpdateTable      = goqu.T("telegram_identity_update")
	TelegramIdentityUpdateIDCol      = TelegramIdentityUpdateTable.Col("update_id")
	TelegramIdentityUpdateChatCol    = TelegramIdentityUpdateTable.Col("chat_id")
	TelegramIdentityUpdateReplyCol   = TelegramIdentityUpdateTable.Col(TelegramIdentityUpdateReplyColName)
	TelegramIdentityUpdateCreatedCol = TelegramIdentityUpdateTable.Col(TelegramIdentityUpdateCreatedColName)
)

type TelegramChatRow struct {
	ChatID int64          `db:"chat_id"`
	UserID sql.NullInt64  `db:"user_id"`
	Token  sql.NullString `db:"token"`
}
