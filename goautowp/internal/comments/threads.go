package comments

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/autowp/goautowp/internal/frontend"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
)

const MaxReplies = 500

// ReplyRows follows each parent only within its discussion. UNION deduplicates
// overlapping roots and terminates even if a damaged parent chain loops.
func (s *Repository) ReplyRows(ctx context.Context, ids []int64, fields Request) ([]*schema.CommentMessageRow, error) {
	if len(ids) == 0 {
		return nil, nil
	}

	const (
		name       = "thread"
		childAlias = "child"
	)

	tree := goqu.T(name)
	id := schema.CommentMessageTableIDCol
	keys := s.db.From(schema.CommentMessageTable).
		Select(id, schema.CommentMessageTableTypeIDCol, schema.CommentMessageTableItemIDCol)
	root := keys.Where(id.In(ids))
	child := keys.Where(schema.CommentMessageTableParentIDCol.Eq(tree.Col(schema.CommentMessageTableIDColName)),
		schema.CommentMessageTableTypeIDCol.Eq(tree.Col(schema.CommentMessageTableTypeIDColName)),
		schema.CommentMessageTableItemIDCol.Eq(tree.Col(schema.CommentMessageTableItemIDColName))).
		Order(schema.CommentMessageTableDatetimeCol.Desc(), id.Desc()).Limit(MaxReplies).As(childAlias)
	step := s.db.From(tree).Join(goqu.Lateral(child), goqu.On(goqu.V(true))).Select(goqu.T(childAlias).All())

	var rows []*schema.CommentMessageRow

	err := s.db.From(schema.CommentMessageTable).WithRecursive(name, root.Union(step)).
		Select(s.columns(fields.FetchMessage, fields.FetchVote, fields.FetchIP)...).
		Where(id.In(s.db.From(tree).Select(tree.Col(schema.CommentMessageTableIDColName))), id.NotIn(ids)).
		ScanStructsContext(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("read reply tree: %w", err)
	}

	return rows, nil
}

func routeKeys[T any](
	ctx context.Context,
	db *goqu.Database,
	table, id, key exp.IdentifierExpression,
	ids []int64,
) (map[int64]T, error) {
	values := make(map[int64]T)
	if len(ids) == 0 {
		return values, nil
	}

	var rows []struct {
		ID    int64 `db:"id"`
		Value T     `db:"value"`
	}

	unique := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		unique[id] = struct{}{}
	}

	err := db.From(table).
		Select(id, key.As("value")).
		Where(id.In(slices.Collect(maps.Keys(unique)))).
		ScanStructsContext(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("read comment route keys: %w", err)
	}

	for _, row := range rows {
		values[row.ID] = row.Value
	}

	return values, nil
}

func (s *Repository) MessageRoutes(ctx context.Context, rows []*schema.CommentMessageRow) (map[int64][]string, error) {
	ids := make(map[schema.CommentMessageType][]int64)
	for _, row := range rows {
		ids[row.TypeID] = append(ids[row.TypeID], row.ItemID)
	}

	pictures, err := routeKeys[string](
		ctx,
		s.db,
		schema.PictureTable,
		schema.PictureTableIDCol,
		schema.PictureTableIdentityCol,
		ids[schema.CommentMessageTypeIDPictures],
	)
	if err != nil {
		return nil, err
	}

	items, err := routeKeys[schema.ItemTableItemTypeID](
		ctx,
		s.db,
		schema.ItemTable,
		schema.ItemTableIDCol,
		schema.ItemTableItemTypeIDCol,
		ids[schema.CommentMessageTypeIDItems],
	)
	if err != nil {
		return nil, err
	}

	articles, err := routeKeys[string](
		ctx,
		s.db,
		schema.ArticleTable,
		schema.ArticleTableIDCol,
		schema.ArticleTableCatnameCol,
		ids[schema.CommentMessageTypeIDArticles],
	)
	if err != nil {
		return nil, err
	}

	routes := make(map[int64][]string, len(rows))
	for _, row := range rows {
		id := row.ItemID
		switch row.TypeID {
		case schema.CommentMessageTypeIDPictures:
			identity, ok := pictures[id]
			if !ok {
				return nil, fmt.Errorf(idErrorFormat, errPictureNotFound, id)
			}

			routes[row.ID] = frontend.PictureRoute(identity)
		case schema.CommentMessageTypeIDItems:
			kind, ok := items[id]
			if !ok {
				return nil, fmt.Errorf(idErrorFormat, errItemNotFound, id)
			}

			routes[row.ID], err = itemMessageRoute(id, kind)
			if err != nil {
				return nil, err
			}
		case schema.CommentMessageTypeIDArticles:
			slug, ok := articles[id]
			if !ok {
				return nil, fmt.Errorf(idErrorFormat, errArticleNotFound, id)
			}

			routes[row.ID] = frontend.ArticleRoute(slug)
		case schema.CommentMessageTypeIDForums:
			routes[row.ID] = frontend.ForumsMessageRoute(row.ID)
		case schema.CommentMessageTypeIDVotings:
			routes[row.ID] = frontend.VotingRoute(id)
		default:
			return nil, fmt.Errorf(idErrorFormat, errUnknownTypeID, row.TypeID)
		}
	}

	return routes, nil
}
