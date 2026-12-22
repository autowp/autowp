package items

import (
	"context"
	"fmt"
	"strings"

	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
)

type CataloguePathNode struct {
	ID      int64                 `db:"id"`
	IsGroup bool                  `db:"is_group"`
	Type    schema.ItemParentType `db:"type"`
}

// ResolveCataloguePath follows exactly one edge per URL segment, starting at the brand.
func (s *Repository) ResolveCataloguePath(
	ctx context.Context,
	brand string,
	path []string,
) ([]CataloguePathNode, error) {
	const name = "catalogue_path"

	branch := goqu.T(name)
	depth := branch.Col("depth")
	root := s.db.From(schema.ItemTable).
		Select(schema.ItemTableIDCol, schema.ItemTableIsGroupCol,
			goqu.V(0).As("depth"), goqu.V(0).As(schema.ItemParentTableTypeColName)).
		Where(schema.ItemTableCatnameCol.Eq(brand), schema.ItemTableItemTypeIDCol.Eq(schema.ItemTableItemTypeIDBrand))
	child := s.db.From(schema.ItemParentTable).
		Join(branch, goqu.On(schema.ItemParentTableParentIDCol.Eq(branch.Col(schema.ItemTableIDColName)))).
		Join(schema.ItemTable, goqu.On(schema.ItemTableIDCol.Eq(schema.ItemParentTableItemIDCol))).
		Select(schema.ItemTableIDCol, schema.ItemTableIsGroupCol,
			goqu.L("? + 1", depth), goqu.Cast(schema.ItemParentTableTypeCol, "integer")).
		Where(
			schema.ItemParentTableCatnameCol.Eq(goqu.L("(string_to_array(?, '/'))[? + 1]", strings.Join(path, "/"), depth)),
			depth.Lt(len(path)),
		)

	var nodes []CataloguePathNode

	err := s.db.From(branch).WithRecursive(name, root.UnionAll(child)).
		Select(branch.Col(schema.ItemTableIDColName), branch.Col(schema.ItemTableIsGroupColName),
			branch.Col(schema.ItemParentTableTypeColName)).
		Order(depth.Asc()).ScanStructsContext(ctx, &nodes)
	if err != nil {
		return nil, fmt.Errorf("items.ResolveCataloguePath: %w", err)
	}

	if len(nodes) != len(path)+1 {
		return nil, ErrItemNotFound
	}

	return nodes, nil
}
