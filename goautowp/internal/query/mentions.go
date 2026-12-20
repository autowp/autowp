package query

import (
	"strings"

	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
)

var escapeMention = strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")

// MentionConditions matches literal names, including punctuation in aliases.
func MentionConditions(column exp.IdentifierExpression, names []string) []goqu.Expression {
	conditions := make([]goqu.Expression, 0, len(names))
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name != "" {
			conditions = append(conditions, goqu.L("? ILIKE ? ESCAPE '!'", column, "%"+escapeMention.Replace(name)+"%"))
		}
	}

	return conditions
}
