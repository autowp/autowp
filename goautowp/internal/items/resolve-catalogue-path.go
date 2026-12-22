package items

import (
	"context"
	"fmt"
	"strings"

	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
)

type CataloguePathNode struct {
	Leaf    bool                  `db:"leaf"`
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
	return s.resolveItemPath(ctx, brand, path, schema.ItemTableItemTypeIDBrand)
}

func (s *Repository) resolveItemPath(
	ctx context.Context, catname string, path []string, rootType schema.ItemTableItemTypeID,
) ([]CataloguePathNode, error) {
	const name = "catalogue_path"

	branch := goqu.T(name)
	depth := branch.Col("depth")
	root := s.db.From(schema.ItemTable).
		Select(schema.ItemTableIDCol, schema.ItemTableIsGroupCol,
			goqu.V(0).As("depth"), goqu.V(0).As(schema.ItemParentTableTypeColName)).
		Where(schema.ItemTableCatnameCol.Eq(catname), schema.ItemTableItemTypeIDCol.Eq(rootType))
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

	selection := s.db.From(branch).WithRecursive(name, root.UnionAll(child)).
		Select(branch.Col(schema.ItemTableIDColName), branch.Col(schema.ItemTableIsGroupColName),
			branch.Col(schema.ItemParentTableTypeColName)).
		Order(depth.Asc())

	if rootType == schema.ItemTableItemTypeIDCategory {
		children := s.db.From(schema.ItemParentTable).Select(goqu.V(1)).
			Where(schema.ItemParentTableParentIDCol.Eq(branch.Col(schema.ItemTableIDColName)))
		selection = selection.Join(schema.ItemTable,
			goqu.On(schema.ItemTableIDCol.Eq(branch.Col(schema.ItemTableIDColName)))).
			SelectAppend(goqu.L("? AND NOT EXISTS ?", schema.ItemTableItemTypeIDCol.Neq(rootType), children).As("leaf"))
	}

	err := selection.ScanStructsContext(ctx, &nodes)
	if err != nil {
		return nil, fmt.Errorf("items.ResolveCataloguePath: %w", err)
	}

	if len(nodes) != len(path)+1 {
		return nil, ErrItemNotFound
	}

	return nodes, nil
}

// ResolveCategoryPath prepends category ancestors to the exact path in the URL.
func (s *Repository) ResolveCategoryPath(
	ctx context.Context,
	category string,
	path []string,
) ([]CataloguePathNode, error) {
	nodes, err := s.resolveItemPath(ctx, category, path, schema.ItemTableItemTypeIDCategory)
	if err != nil {
		return nil, err
	}

	const name = "category_ancestors"

	chain := goqu.T(name)
	id := chain.Col(schema.ItemTableIDColName)
	visited := chain.Col("visited")
	parent := goqu.T("next_parent").Col(schema.ItemTableIDColName)
	root := s.db.From(schema.ItemTable).
		Select(schema.ItemTableIDCol, goqu.L("ARRAY[?]", schema.ItemTableIDCol).As("visited")).
		Where(schema.ItemTableIDCol.Eq(nodes[0].ID))
	// Choose a stable parent if several categories contain this category.
	next := s.db.From(schema.ItemParentTable).
		Join(schema.ItemTable, goqu.On(schema.ItemTableIDCol.Eq(schema.ItemParentTableParentIDCol))).
		Select(schema.ItemTableIDCol).
		Where(schema.ItemParentTableItemIDCol.Eq(id), schema.ItemTableItemTypeIDCol.Eq(schema.ItemTableItemTypeIDCategory)).
		Order(schema.ItemTableIDCol.Asc()).Limit(1).As("next_parent")
	step := s.db.From(chain).Join(goqu.Lateral(next), goqu.On(goqu.V(true))).
		Select(parent, goqu.L("? || ?", visited, parent)).Where(goqu.L("? <> ALL(?)", parent, visited))

	ancestors := make([]CataloguePathNode, 0, len(nodes))

	err = s.db.From(chain).WithRecursive(name, root.UnionAll(step)).Select(id).
		Where(id.Neq(nodes[0].ID)).Order(goqu.Func("cardinality", visited).Desc()).ScanStructsContext(ctx, &ancestors)
	if err != nil {
		return nil, fmt.Errorf("read category ancestors: %w", err)
	}

	return append(ancestors, nodes...), nil
}
