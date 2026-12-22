package schema

import "github.com/doug-martin/goqu/v9"

const (
	MessageSubmissionCreatedColName         = "created_at"
	AchievementNotificationLeaseColName     = "lease_until"
	AchievementNotificationPublishedColName = "published"
)

var (
	MessageSubmissionTable           = goqu.T("message_submission")
	MessageSubmissionSender          = MessageSubmissionTable.Col("sender_id")
	MessageSubmissionCreated         = MessageSubmissionTable.Col(MessageSubmissionCreatedColName)
	AchievementChatDeliveryTable     = goqu.T("achievement_chat_delivery")
	AchievementChatDeliveryMessage   = AchievementChatDeliveryTable.Col("message_id")
	AchievementChatDeliveryChat      = AchievementChatDeliveryTable.Col("chat_id")
	MessageSubmissionRequest         = MessageSubmissionTable.Col("request_id")
	MessageSubmissionRecipient       = MessageSubmissionTable.Col("recipient_id")
	MessageSubmissionHash            = MessageSubmissionTable.Col("text_hash")
	AchievementNotificationTable     = goqu.T("achievement_notification")
	AchievementNotificationMessage   = AchievementNotificationTable.Col("message_id")
	AchievementNotificationPublished = AchievementNotificationTable.Col(AchievementNotificationPublishedColName)
	AchievementNotificationLease     = AchievementNotificationTable.Col(AchievementNotificationLeaseColName)
)
