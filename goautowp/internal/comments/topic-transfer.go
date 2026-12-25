package comments

import (
	"context"
	"fmt"

	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
)

const greatest = "GREATEST"

func movePictureTopicReaders(ctx context.Context, tx *goqu.TxDatabase, source, destination int64) error {
	const (
		kind  = schema.CommentMessageTypeIDPictures
		moved = "moved"
		key   = "item_id,type_id,user_id"
	)

	views := tx.Delete(schema.CommentTopicViewTable).
		Where(schema.CommentTopicViewTableItemIDCol.Eq(source), schema.CommentTopicViewTableTypeIDCol.Eq(kind)).
		Returning(
			goqu.C(schema.CommentTopicViewTableUserIDColName),
			goqu.C(schema.CommentTopicViewTableTimestampColName),
		)

	_, err := tx.Insert(schema.CommentTopicViewTable).
		With(moved, views).
		Cols(
			schema.CommentTopicViewTableItemIDColName,
			schema.CommentTopicViewTableTypeIDColName,
			schema.CommentTopicViewTableUserIDColName,
			schema.CommentTopicViewTableTimestampColName,
		).
		FromQuery(tx.From(moved).Select(
			goqu.V(destination),
			goqu.V(kind),
			goqu.C(schema.CommentTopicViewTableUserIDColName),
			goqu.C(schema.CommentTopicViewTableTimestampColName),
		)).
		OnConflict(goqu.DoUpdate(key, goqu.Record{
			schema.CommentTopicViewTableTimestampColName: goqu.Func(
				greatest,
				schema.CommentTopicViewTableTimestampCol,
				schema.Excluded(schema.CommentTopicViewTableTimestampColName),
			),
		})).
		Executor().
		ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("move picture view rows: %w", err)
	}

	subscriptions := tx.Delete(schema.CommentTopicSubscribeTable).
		Where(schema.CommentTopicSubscribeTableItemIDCol.Eq(source), schema.CommentTopicSubscribeTableTypeIDCol.Eq(kind)).
		Returning(
			goqu.C(schema.CommentTopicSubscribeTableUserIDColName),
			goqu.C(schema.CommentTopicSubscribeTableSentColName),
			goqu.C(schema.CommentTopicSubscribeTableSinceColName),
			goqu.C(schema.CommentTopicSubscribeTableSentMessageIDColName),
		)

	_, err = tx.Insert(schema.CommentTopicSubscribeTable).
		With(moved, subscriptions).
		Cols(
			schema.CommentTopicSubscribeTableItemIDColName,
			schema.CommentTopicSubscribeTableTypeIDColName,
			schema.CommentTopicSubscribeTableUserIDColName,
			schema.CommentTopicSubscribeTableSentColName,
			schema.CommentTopicSubscribeTableSinceColName,
			schema.CommentTopicSubscribeTableSentMessageIDColName,
		).
		FromQuery(tx.From(moved).Select(
			goqu.V(destination),
			goqu.V(kind),
			goqu.C(schema.CommentTopicSubscribeTableUserIDColName),
			goqu.C(schema.CommentTopicSubscribeTableSentColName),
			goqu.C(schema.CommentTopicSubscribeTableSinceColName),
			goqu.C(schema.CommentTopicSubscribeTableSentMessageIDColName),
		)).
		OnConflict(goqu.DoUpdate(key, goqu.Record{
			schema.CommentTopicSubscribeTableSentColName: goqu.L(
				"? OR ?",
				schema.CommentTopicSubscribeTableSentCol,
				schema.Excluded(schema.CommentTopicSubscribeTableSentColName),
			),
			schema.CommentTopicSubscribeTableSinceColName: goqu.Func(
				"LEAST",
				schema.CommentTopicSubscribeSinceCol,
				schema.Excluded(schema.CommentTopicSubscribeTableSinceColName),
			),
			schema.CommentTopicSubscribeTableSentMessageIDColName: goqu.Func(
				greatest,
				schema.CommentTopicSubscribeTableSentMessageIDCol,
				schema.Excluded(schema.CommentTopicSubscribeTableSentMessageIDColName),
			),
		})).
		Executor().
		ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("move picture subscriptions: %w", err)
	}

	return nil
}
