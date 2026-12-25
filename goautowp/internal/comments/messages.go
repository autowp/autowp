package comments

import (
	"context"
	"fmt"

	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/util"
	"github.com/doug-martin/goqu/v9/exp"
)

type OrderBy uint8

const (
	OrderByNone OrderBy = iota
	OrderByDateAsc
	OrderByDateDesc
	OrderByVoteAsc
	OrderByVoteDesc
)

func (s *Repository) Messages(ctx context.Context, request Request) ([]*schema.CommentMessageRow, *util.Pages, error) {
	paginator := s.Paginator(request)

	if request.SkipPaginator && request.PerPage > 0 && request.Page <= 1 {
		var rows []*schema.CommentMessageRow

		err := paginator.SQLSelect.Limit(uint(request.PerPage)).ScanStructsContext(ctx, &rows)
		if err != nil {
			return nil, nil, fmt.Errorf("read recent comments: %w", err)
		}

		return rows, &util.Pages{}, nil
	}

	// The ID filter bounds the complete result, including when some IDs no longer exist.
	if len(request.IDs) > 0 && request.PerPage > 0 && int(request.PerPage) >= len(request.IDs) && request.Page <= 1 {
		rows := make([]*schema.CommentMessageRow, 0, len(request.IDs))
		if err := paginator.SQLSelect.ScanStructsContext(ctx, &rows); err != nil {
			return nil, nil, fmt.Errorf("read comments by ID: %w", err)
		}

		count, err := util.Count32(int64(len(rows)))
		if err != nil {
			return nil, nil, fmt.Errorf("count comments by ID: %w", err)
		}

		pages := &util.Pages{ItemCountPerPage: request.PerPage, Current: 1, TotalItemCount: count}
		if count > 0 {
			pages.PageCount = 1
		}

		return rows, pages, nil
	}

	query, err := paginator.GetCurrentItems(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("comments.Messages: GetCurrentItems: %w", err)
	}

	rows := make([]*schema.CommentMessageRow, 0)
	if err := query.ScanStructsContext(ctx, &rows); err != nil {
		return nil, nil, fmt.Errorf("comments.Messages: scan rows: %w", err)
	}

	pages, err := paginator.GetPages(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("comments.Messages: GetPages: %w", err)
	}

	return rows, pages, nil
}

func (s Request) order() []exp.OrderedExpression {
	switch s.OrderBy {
	case OrderByDateAsc:
		return []exp.OrderedExpression{
			schema.CommentMessageTableDatetimeCol.Asc(),
			schema.CommentMessageTableIDCol.Asc(),
		}
	case OrderByDateDesc:
		return []exp.OrderedExpression{
			schema.CommentMessageTableDatetimeCol.Desc(),
			schema.CommentMessageTableIDCol.Desc(),
		}
	case OrderByVoteAsc:
		return []exp.OrderedExpression{
			schema.CommentMessageTableVoteCol.Asc(),
			schema.CommentMessageTableDatetimeCol.Desc(),
			schema.CommentMessageTableIDCol.Desc(),
		}
	case OrderByVoteDesc:
		return []exp.OrderedExpression{
			schema.CommentMessageTableVoteCol.Desc(),
			schema.CommentMessageTableDatetimeCol.Desc(),
			schema.CommentMessageTableIDCol.Desc(),
		}
	case OrderByNone:
		return s.Order
	}

	return s.Order
}
