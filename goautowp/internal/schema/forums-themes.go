package schema

import (
	"database/sql"

	"github.com/doug-martin/goqu/v9"
)

const (
	ForumsThemesTableName                 = "forums_themes"
	ForumsThemesTableDisableTopicsColName = "disable_topics"
	ForumsThemesTableTopicsColName        = "topics"
	ForumsThemesTableMessagesColName      = "messages"
)

var (
	ForumsThemesTable                 = goqu.T(ForumsThemesTableName)
	ForumsThemesTableIDCol            = ForumsThemesTable.Col("id")
	ForumsThemesTableNameCol          = ForumsThemesTable.Col(nameColumn)
	ForumsThemesTableTopicsCol        = ForumsThemesTable.Col(ForumsThemesTableTopicsColName)
	ForumsThemesTableMessagesCol      = ForumsThemesTable.Col(ForumsThemesTableMessagesColName)
	ForumsThemesTableDisableTopicsCol = ForumsThemesTable.Col(ForumsThemesTableDisableTopicsColName)
	ForumsThemesTableDescriptionCol   = ForumsThemesTable.Col(descriptionColumn)
	ForumsThemesTableIsModeratorCol   = ForumsThemesTable.Col("is_moderator")
	ForumsThemesTablePositionCol      = ForumsThemesTable.Col(positionColumn)
	ForumsThemesTableParentIDCol      = ForumsThemesTable.Col(parentIDColumn)
)

type ForumsThemeRow struct {
	ParentID      sql.NullInt64 `db:"parent_id"`
	ID            int64         `db:"id"             goqu:"pk,skipinsert"`
	Name          string        `db:"name"`
	TopicsCount   int32         `db:"topics"`
	MessagesCount int32         `db:"messages"`
	DisableTopics bool          `db:"disable_topics"`
	Description   string        `db:"description"`
}
