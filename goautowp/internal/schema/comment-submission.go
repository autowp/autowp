package schema

import "github.com/doug-martin/goqu/v9"

const (
	CommentSubmissionResultColName  = "result_id"
	CommentSubmissionUserColName    = "user_id"
	CommentSubmissionRequestColName = "request_id"
	CommentSubmissionHashColName    = "payload_hash"
	CommentSubmissionCreatedColName = "created_at"
)

var (
	CommentSubmissionTable      = goqu.T("comment_submission")
	CommentSubmissionUserCol    = CommentSubmissionTable.Col(CommentSubmissionUserColName)
	CommentSubmissionRequestCol = CommentSubmissionTable.Col(CommentSubmissionRequestColName)
	CommentSubmissionHashCol    = CommentSubmissionTable.Col(CommentSubmissionHashColName)
	CommentSubmissionResultCol  = CommentSubmissionTable.Col(CommentSubmissionResultColName)
	CommentSubmissionCreatedCol = CommentSubmissionTable.Col(CommentSubmissionCreatedColName)
)
