package schema

import "github.com/doug-martin/goqu/v9"

const (
	CopyrightPublishedColName = "published"
	CopyrightLeaseColName     = "lease_until"
	CopyrightAttemptsColName  = "attempts"
)

var (
	CopyrightNotification      = goqu.T("picture_copyright_notification")
	CopyrightNotificationIDCol = CopyrightNotification.Col("id")
	CopyrightPictureCol        = CopyrightNotification.Col("picture_id")
	CopyrightEditorCol         = CopyrightNotification.Col("editor_id")
	CopyrightRecipientCol      = CopyrightNotification.Col("recipient_id")
	CopyrightAttemptsCol       = CopyrightNotification.Col(CopyrightAttemptsColName)
)
