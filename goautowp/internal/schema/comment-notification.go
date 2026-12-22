package schema

import "github.com/doug-martin/goqu/v9"

const (
	CommentRecipientAttemptsName     = "attempts"
	CommentNotificationPublishedName = "published"
	CommentNotificationLeaseName     = "lease_until"
	CommentNotificationAttemptsName  = "attempts"
)

var (
	CommentNotification          = goqu.T("comment_notification")
	CommentNotificationID        = CommentNotification.Col("comment_id")
	CommentNotificationRecipient = goqu.T("comment_notification_recipient")
	CommentRecipientComment      = CommentNotificationRecipient.Col("comment_id")
	CommentRecipientUser         = CommentNotificationRecipient.Col("user_id")
	CommentRecipientAttempts     = CommentNotificationRecipient.Col(CommentRecipientAttemptsName)
	CommentRecipientReply        = CommentNotificationRecipient.Col("reply")
)
