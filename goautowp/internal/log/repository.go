package log

import (
	"context"
	"fmt"
	"time"

	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/util"
	"github.com/doug-martin/goqu/v9"
)

const eventsPerPage = 40

type Article struct {
	ID      int64  `db:"article_id"`
	Name    string `db:"name"`
	Catname string `db:"catname"`
}

type Event struct {
	ID          int64     `db:"id"`
	UserID      int64     `db:"user_id"`
	CreatedAt   time.Time `db:"created_at"`
	Description string    `db:"description"`
	Articles    []Article `db:"-"`
	Items       []int64   `db:"-"`
	Pictures    []int64   `db:"-"`
}

type ListOptions struct {
	ArticleID int64
	ItemID    int64
	PictureID int64
	UserID    int64
	Page      uint32
}

type Repository struct {
	db *goqu.Database
}

func NewRepository(db *goqu.Database) *Repository {
	return &Repository{
		db: db,
	}
}

func (s *Repository) Events(
	ctx context.Context,
	options ListOptions,
) ([]Event, *util.Pages, error) {
	sqSelect := s.db.Select(schema.LogEventTableIDCol, schema.LogEventTableUserIDCol,
		schema.LogEventTableCreatedAtCol, schema.LogEventTableDescriptionCol).
		From(schema.LogEventTable).
		Order(schema.LogEventTableCreatedAtCol.Desc(), schema.LogEventTableIDCol.Desc())

	if options.ArticleID != 0 {
		sqSelect = sqSelect.
			Join(schema.LogEventArticleTable,
				goqu.On(schema.LogEventTableIDCol.Eq(schema.LogEventArticleTableLogEventIDCol))).
			Where(schema.LogEventArticleTableArticleIDCol.Eq(options.ArticleID))
	}

	if options.ItemID != 0 {
		sqSelect = sqSelect.
			Join(schema.LogEventItemTable,
				goqu.On(schema.LogEventTableIDCol.Eq(schema.LogEventItemTableLogEventIDCol))).
			Where(schema.LogEventItemTableItemIDCol.Eq(options.ItemID))
	}

	if options.PictureID != 0 {
		sqSelect = sqSelect.
			Join(schema.LogEventPictureTable,
				goqu.On(schema.LogEventTableIDCol.Eq(schema.LogEventPictureTableLogEventIDCol))).
			Where(schema.LogEventPictureTablePictureIDCol.Eq(options.PictureID))
	}

	if options.UserID != 0 {
		sqSelect = sqSelect.Where(schema.LogEventTableUserIDCol.Eq(options.UserID))
	}

	paginator, err := util.NewPaginator(sqSelect, eventsPerPage, options.Page)
	if err != nil {
		return nil, nil, fmt.Errorf("log.Events: NewPaginator: %w", err)
	}

	pages, err := paginator.GetPages(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("log.Events: GetPages: %w", err)
	}

	sqSelect, err = paginator.GetCurrentItems(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("log.Events: GetCurrentItems: %w", err)
	}

	var rows []Event

	err = sqSelect.ScanStructsContext(ctx, &rows)
	if err != nil {
		return nil, nil, fmt.Errorf("log.Events: scan rows: %w", err)
	}

	if err := s.preloadEventLinks(ctx, rows); err != nil {
		return nil, nil, err
	}

	return rows, pages, nil
}
