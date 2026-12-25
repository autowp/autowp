package schema

import "github.com/doug-martin/goqu/v9"

const (
	CommentTopicSubscribeTableSentMessageIDColName = "sent_message_id"
	CommentTopicSubscribeTableName                 = "comment_topic_subscribe"
	CommentTopicSubscribeTableItemIDColName        = "item_id"
	CommentTopicSubscribeTableTypeIDColName        = "type_id"
	CommentTopicSubscribeTableUserIDColName        = "user_id"
	CommentTopicSubscribeTableSentColName          = "sent"
)

var (
	CommentTopicSubscribeTableSentMessageIDCol = CommentTopicSubscribeTable.Col(
		CommentTopicSubscribeTableSentMessageIDColName,
	)
	CommentTopicSubscribeSinceCol       = CommentTopicSubscribeTable.Col("subscribed_at")
	CommentTopicSubscribeTable          = goqu.T(CommentTopicSubscribeTableName)
	CommentTopicSubscribeTableSentCol   = CommentTopicSubscribeTable.Col(CommentTopicSubscribeTableSentColName)
	CommentTopicSubscribeTableItemIDCol = CommentTopicSubscribeTable.Col(
		CommentTopicSubscribeTableItemIDColName,
	)
	CommentTopicSubscribeTableTypeIDCol = CommentTopicSubscribeTable.Col(
		CommentTopicSubscribeTableTypeIDColName,
	)
	CommentTopicSubscribeTableUserIDCol = CommentTopicSubscribeTable.Col(
		CommentTopicSubscribeTableUserIDColName,
	)
)
