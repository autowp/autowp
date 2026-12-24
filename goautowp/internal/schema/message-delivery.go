package schema

import "github.com/doug-martin/goqu/v9"

const (
	MessageSubmissionCreatedColName         = "created_at"
	AchievementNotificationLeaseColName     = "lease_until"
	AchievementNotificationPublishedColName = "published"
)

var (
	MessageSubmissionTable              = goqu.T("message_submission")
	MessageSubmissionSenderCol          = MessageSubmissionTable.Col("sender_id")
	MessageSubmissionCreatedCol         = MessageSubmissionTable.Col(MessageSubmissionCreatedColName)
	AchievementChatDeliveryTable        = goqu.T("achievement_chat_delivery")
	AchievementChatDeliveryMessageCol   = AchievementChatDeliveryTable.Col("message_id")
	AchievementChatDeliveryChatCol      = AchievementChatDeliveryTable.Col("chat_id")
	MessageSubmissionRequestCol         = MessageSubmissionTable.Col("request_id")
	MessageSubmissionRecipientCol       = MessageSubmissionTable.Col("recipient_id")
	MessageSubmissionHashCol            = MessageSubmissionTable.Col("text_hash")
	AchievementNotificationTable        = goqu.T("achievement_notification")
	AchievementNotificationMessageCol   = AchievementNotificationTable.Col("message_id")
	AchievementNotificationPublishedCol = AchievementNotificationTable.Col(AchievementNotificationPublishedColName)
	AchievementNotificationLeaseCol     = AchievementNotificationTable.Col(AchievementNotificationLeaseColName)
)
