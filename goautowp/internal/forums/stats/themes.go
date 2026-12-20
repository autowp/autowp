package stats

import (
	"context"
	"fmt"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
)

func Refresh(ctx context.Context, tx *goqu.TxDatabase, themeIDs ...int64) error {
	ids, err := LockThemes(ctx, tx, themeIDs...)
	if err != nil {
		return err
	}

	return ids.Refresh(ctx, tx)
}

type LockedThemes []int64

func LockThemes(ctx context.Context, tx *goqu.TxDatabase, themeIDs ...int64) (LockedThemes, error) {
	ancestors := tx.Select(schema.ForumsThemeParentTableParentIDCol).From(schema.ForumsThemeParentTable).
		Where(schema.ForumsThemeParentTableForumThemeIDCol.In(themeIDs))

	var ids []int64
	// Lock overlapping theme hierarchies in a stable order before counting.
	err := tx.Select(schema.ForumsThemesTableIDCol).From(schema.ForumsThemesTable).
		Where(schema.ForumsThemesTableIDCol.In(ancestors)).Order(schema.ForumsThemesTableIDCol.Asc()).
		ForNoKeyUpdate(goqu.Wait).ScanValsContext(ctx, &ids)
	if err != nil {
		return nil, fmt.Errorf("lock forum themes: %w", err)
	}

	return ids, nil
}

func (ids LockedThemes) Refresh(ctx context.Context, tx *goqu.TxDatabase) error {
	topicsSelect := tx.Select(goqu.COUNT(goqu.Star())).
		From(schema.ForumsTopicsTable).
		Join(
			schema.ForumsThemeParentTable,
			goqu.On(schema.ForumsTopicsTableThemeIDCol.Eq(schema.ForumsThemeParentTableForumThemeIDCol)),
		).
		Where(
			schema.ForumsThemeParentTableParentIDCol.Eq(schema.ForumsThemesTableIDCol),
			schema.ForumsTopicsTableStatusCol.In(schema.ForumsTopicStatusNormal, schema.ForumsTopicStatusClosed),
		)

	messagesSelect := topicsSelect.
		Join(
			schema.CommentMessageTable,
			goqu.On(schema.ForumsTopicsTableIDCol.Eq(schema.CommentMessageTableItemIDCol)),
		).
		Where(schema.CommentMessageTableTypeIDCol.Eq(schema.CommentMessageTypeIDForums))

	_, err := tx.Update(schema.ForumsThemesTable).Set(goqu.Record{
		schema.ForumsThemesTableTopicsColName:   topicsSelect,
		schema.ForumsThemesTableMessagesColName: messagesSelect,
	}).
		Where(schema.ForumsThemesTableIDCol.In(ids)).
		Executor().ExecContext(ctx)

	return errutil.Wrap(err, "forums.updateThemeStat: execute statement")
}
