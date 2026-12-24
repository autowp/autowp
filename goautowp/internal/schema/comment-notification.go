package schema

import "github.com/doug-martin/goqu/v9"

const (
	CommentRecipientAttemptsColName     = "attempts"
	CommentNotificationPublishedColName = "published"
	CommentNotificationLeaseColName     = "lease_until"
	CommentNotificationAttemptsColName  = "attempts"
)

var (
	CommentNotification          = goqu.T("comment_notification")
	CommentNotificationIDCol     = CommentNotification.Col("comment_id")
	CommentNotificationRecipient = goqu.T("comment_notification_recipient")
	CommentRecipientCommentCol   = CommentNotificationRecipient.Col("comment_id")
	CommentRecipientUserCol      = CommentNotificationRecipient.Col("user_id")
	CommentRecipientAttemptsCol  = CommentNotificationRecipient.Col(CommentRecipientAttemptsColName)
	CommentRecipientReplyCol     = CommentNotificationRecipient.Col("reply")
)
