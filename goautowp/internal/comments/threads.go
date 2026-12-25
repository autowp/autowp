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
	"golang.org/x/sync/errgroup"
)

const (
	MaxReplies    = 50
	maxReplyDepth = 21
)

// ReplyRows bounds recursion even for cycles and deduplicates overlapping branches in the outer query.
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

	const depth = "depth"

	root := keys.SelectAppend(goqu.L("0").As(depth)).Where(id.In(ids))
	child := keys.SelectAppend(goqu.L("? + 1", tree.Col(depth)).As(depth)).
		Where(tree.Col(depth).Lt(maxReplyDepth),
			schema.CommentMessageTableParentIDCol.Eq(tree.Col(schema.CommentMessageTableIDColName)),
			schema.CommentMessageTableTypeIDCol.Eq(tree.Col(schema.CommentMessageTableTypeIDColName)),
			schema.CommentMessageTableItemIDCol.Eq(tree.Col(schema.CommentMessageTableItemIDColName))).
		Order(schema.CommentMessageTableDatetimeCol.Desc(), id.Desc()).
		Limit(MaxReplies).
		As(childAlias)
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

	var (
		pictures, articles map[int64]string
		items              map[int64]schema.ItemTableItemTypeID
	)

	group, ctx := errgroup.WithContext(ctx)
	group.Go(func() error {
		var err error

		pictures, err = routeKeys[string](
			ctx,
			s.db,
			schema.PictureTable,
			schema.PictureTableIDCol,
			schema.PictureTableIdentityCol,
			ids[schema.CommentMessageTypeIDPictures],
		)

		return err
	})
	group.Go(func() error {
		var err error

		items, err = routeKeys[schema.ItemTableItemTypeID](
			ctx,
			s.db,
			schema.ItemTable,
			schema.ItemTableIDCol,
			schema.ItemTableItemTypeIDCol,
			ids[schema.CommentMessageTypeIDItems],
		)

		return err
	})
	group.Go(func() error {
		var err error

		articles, err = routeKeys[string](
			ctx,
			s.db,
			schema.ArticleTable,
			schema.ArticleTableIDCol,
			schema.ArticleTableCatnameCol,
			ids[schema.CommentMessageTypeIDArticles],
		)

		return err
	})

	if err := group.Wait(); err != nil {
		return nil, fmt.Errorf("read route batches: %w", err)
	}

	routes := make(map[int64][]string, len(rows))
	for _, row := range rows {
		id := row.ItemID
		switch row.TypeID {
		case schema.CommentMessageTypeIDPictures:
			if identity, ok := pictures[id]; ok {
				routes[row.ID] = frontend.PictureRoute(identity)
			}
		case schema.CommentMessageTypeIDItems:
			if route, routeErr := itemMessageRoute(id, items[id]); routeErr == nil {
				routes[row.ID] = route
			}
		case schema.CommentMessageTypeIDArticles:
			if slug, ok := articles[id]; ok {
				routes[row.ID] = frontend.ArticleRoute(slug)
			}
		case schema.CommentMessageTypeIDForums:
			routes[row.ID] = frontend.ForumsMessageRoute(row.ID)
		case schema.CommentMessageTypeIDVotings:
			routes[row.ID] = frontend.VotingRoute(id)
		default:
			// A legacy target without a route must not hide other previews.
			continue
		}
	}

	return routes, nil
}
