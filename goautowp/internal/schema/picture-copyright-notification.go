package schema

import "github.com/doug-martin/goqu/v9"

const (
	CopyrightPublishedName = "published"
	CopyrightLeaseName     = "lease_until"
	CopyrightAttemptsName  = "attempts"
)

var (
	CopyrightNotification   = goqu.T("picture_copyright_notification")
	CopyrightNotificationID = CopyrightNotification.Col("id")
	CopyrightPicture        = CopyrightNotification.Col("picture_id")
	CopyrightEditor         = CopyrightNotification.Col("editor_id")
	CopyrightRecipient      = CopyrightNotification.Col("recipient_id")
	CopyrightAttempts       = CopyrightNotification.Col(CopyrightAttemptsName)
)
