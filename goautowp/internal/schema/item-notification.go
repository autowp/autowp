package schema

import "github.com/doug-martin/goqu/v9"

const (
	ItemRecipientGenerationsColName  = "generations"
	ItemNotificationRenderedColName  = "rendered"
	ItemNotificationPublishedColName = "published"
	ItemNotificationLeaseColName     = "lease_until"
	ItemRecipientAttemptsColName     = "attempts"
)

var (
	ItemRecipientGenerationsCol = ItemRecipient.Col(ItemRecipientGenerationsColName)
	ItemNotificationRenderedCol = ItemNotification.Col(ItemNotificationRenderedColName)
	ItemNotification            = goqu.T("item_notification")
	ItemNotificationIDCol       = ItemNotification.Col("id")
	ItemNotificationEditorCol   = ItemNotification.Col("editor_id")
	ItemNotificationPayloadCol  = ItemNotification.Col("payload")
	ItemRecipient               = goqu.T("item_notification_recipient")
	ItemRecipientEventCol       = ItemRecipient.Col("notification_id")
	ItemRecipientUserCol        = ItemRecipient.Col("user_id")
	ItemRecipientAttemptsCol    = ItemRecipient.Col(ItemRecipientAttemptsColName)
)
