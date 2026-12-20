package schema

import (
	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
)

const (
	nameColumn        = "name"
	parentIDColumn    = "parent_id"
	userIDColumn      = "user_id"
	positionColumn    = "position"
	descriptionColumn = "description"
	CountAlias        = "count"
)

func Excluded(i string) exp.LiteralExpression {
	return goqu.L("EXCLUDED." + i)
}

func Now() exp.SQLFunctionExpression {
	return goqu.Func("NOW")
}

func Length(value exp.Expression) exp.SQLFunctionExpression {
	return goqu.Func("LENGTH", value)
}
