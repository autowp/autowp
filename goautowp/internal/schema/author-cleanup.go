package schema

import "github.com/doug-martin/goqu/v9"

const (
	AuthorCleanupTableName               = "author_cleanup_outbox"
	AuthorCleanupTableIDColName          = "id"
	AuthorCleanupTableObjectionIDColName = "objection_id"
	AuthorCleanupTableKindColName        = "kind"
	AuthorCleanupTablePictureIDColName   = "picture_id"
)

var (
	AuthorCleanupTable               = goqu.T(AuthorCleanupTableName)
	AuthorCleanupTableIDCol          = AuthorCleanupTable.Col(AuthorCleanupTableIDColName)
	AuthorCleanupTableObjectionIDCol = AuthorCleanupTable.Col(AuthorCleanupTableObjectionIDColName)
	AuthorCleanupTableKindCol        = AuthorCleanupTable.Col(AuthorCleanupTableKindColName)
	AuthorCleanupTablePictureIDCol   = AuthorCleanupTable.Col(AuthorCleanupTablePictureIDColName)
)
