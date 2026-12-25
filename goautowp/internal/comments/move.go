package comments

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/autowp/goautowp/internal/errutil"
	forumstats "github.com/autowp/goautowp/internal/forums/stats"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
)

var ErrNonForumMessage = errors.New("only forum messages can be moved")

type messageMove struct {
	id, source, destination int64
	kind                    schema.CommentMessageType
}

func (s *Repository) MoveMessage(
	ctx context.Context,
	commentID, expectedTopicID int64,
	dstType schema.CommentMessageType,
	dstItemID int64,
) error {
	move := messageMove{id: commentID, source: expectedTopicID, destination: dstItemID, kind: dstType}

	return s.withCommentTx(ctx, func(tx *goqu.TxDatabase) error {
		return move.run(ctx, tx)
	})
}

func (m messageMove) run(ctx context.Context, tx *goqu.TxDatabase) error {
	var row schema.CommentMessageRow

	found, err := tx.Select(schema.CommentMessageTableItemIDCol, schema.CommentMessageTableTypeIDCol).
		From(schema.CommentMessageTable).
		Where(schema.CommentMessageTableIDCol.Eq(m.id)).
		ScanStructContext(ctx, &row)
	if err != nil {
		return fmt.Errorf("find source topic: %w", err)
	}

	if !found {
		return ErrMessageNotFound
	}

	if row.TypeID != schema.CommentMessageTypeIDForums {
		return ErrNonForumMessage
	}

	if m.source != row.ItemID {
		return ErrMessageChanged
	}

	if m.kind == schema.CommentMessageTypeIDForums && m.destination == m.source {
		return nil
	}

	themes, err := m.lockTopics(ctx, tx)
	if err != nil {
		return err
	}

	if err := m.transfer(ctx, tx); err != nil {
		return err
	}

	if err := refreshTopic(ctx, tx, schema.CommentMessageTypeIDForums, m.source); err != nil {
		return err
	}

	if err := refreshTopic(ctx, tx, m.kind, m.destination); err != nil {
		return err
	}

	if len(themes) > 0 {
		return errutil.Wrap(forumstats.Refresh(ctx, tx, themes...), "refresh themes after moving comments")
	}

	return nil
}

// Inserts take FOR SHARE on the topic. Lock both topics in ID order before
// discovering descendants so a concurrent reply cannot escape the move.
func (m messageMove) lockTopics(ctx context.Context, tx *goqu.TxDatabase) ([]int64, error) {
	ids := []int64{m.source}
	if m.kind == schema.CommentMessageTypeIDForums {
		ids = append(ids, m.destination)
	}

	if err := m.lockDestination(ctx, tx); err != nil {
		return nil, err
	}

	var topics []struct {
		ID     int64                    `db:"id"`
		Status schema.ForumsTopicStatus `db:"status"`
		Theme  sql.NullInt64            `db:"theme_id"`
	}

	err := tx.Select(schema.ForumsTopicsTableIDCol, schema.ForumsTopicsTableStatusCol, schema.ForumsTopicsTableThemeIDCol).
		From(schema.ForumsTopicsTable).
		Where(schema.ForumsTopicsTableIDCol.In(ids)).
		Order(schema.ForumsTopicsTableIDCol.Asc()).
		ForUpdate(goqu.Wait).
		ScanStructsContext(ctx, &topics)
	if err != nil {
		return nil, fmt.Errorf("lock forum topics: %w", err)
	}

	if len(topics) != len(ids) {
		return nil, sql.ErrNoRows
	}

	var themes []int64

	for _, topic := range topics {
		if topic.Status == schema.ForumsTopicStatusDeleted ||
			(topic.ID != m.source && topic.Status != schema.ForumsTopicStatusNormal) {
			return nil, ErrForumsTopicClosed
		}

		if topic.Theme.Valid {
			themes = append(themes, topic.Theme.Int64)
		}
	}

	return themes, nil
}

func (m messageMove) lockDestination(ctx context.Context, tx *goqu.TxDatabase) error {
	var ds *goqu.SelectDataset

	switch m.kind {
	case schema.CommentMessageTypeIDForums:
		return nil // Locked together with the source in lockTopics.
	case schema.CommentMessageTypeIDPictures:
		return checkPicture(ctx, tx.From(schema.PictureTable).ForShare(goqu.Wait), m.destination)
	case schema.CommentMessageTypeIDItems:
		ds = tx.From(schema.ItemTable).Where(schema.ItemTableIDCol.Eq(m.destination))
	case schema.CommentMessageTypeIDArticles:
		ds = tx.From(schema.ArticleTable).Where(schema.ArticleTableIDCol.Eq(m.destination))
	case schema.CommentMessageTypeIDVotings:
		ds = tx.From(schema.VotingTable).Where(schema.VotingTableIDCol.Eq(m.destination))
	default:
		return errInvalidType
	}

	var one int

	found, err := ds.Select(goqu.L("1")).ForShare(goqu.Wait).ScanValContext(ctx, &one)
	if err != nil {
		return fmt.Errorf("lock move destination: %w", err)
	}

	if !found {
		return sql.ErrNoRows
	}

	return nil
}

func (m messageMove) transfer(ctx context.Context, tx *goqu.TxDatabase) error {
	id := schema.CommentMessageTableIDCol
	parent := schema.CommentMessageTableParentIDCol
	source := tx.From(schema.CommentMessageTable).
		Where(schema.CommentMessageTableTypeIDCol.Eq(schema.CommentMessageTypeIDForums),
			schema.CommentMessageTableItemIDCol.Eq(m.source))
	// Recheck the source after waiting for any earlier move.
	var root schema.CommentMessageRow

	found, err := source.Select(parent).Where(id.Eq(m.id)).ForUpdate(goqu.Wait).ScanStructContext(ctx, &root)
	if err != nil {
		return fmt.Errorf("lock moved comment: %w", err)
	}

	if !found {
		return ErrMessageChanged
	}

	branch := goqu.T("branch")
	children := source.Select(id).Join(branch, goqu.On(parent.Eq(branch.Col(schema.CommentMessageTableIDColName))))
	tree := source.Select(id).Where(id.Eq(m.id)).Union(children)

	_, err = tx.Update(schema.CommentMessageTable).WithRecursive("branch", tree).Set(goqu.Record{
		schema.CommentMessageTableTypeIDColName:   m.kind,
		schema.CommentMessageTableItemIDColName:   m.destination,
		schema.CommentMessageTableParentIDColName: goqu.Case().When(id.Eq(m.id), nil).Else(parent),
	}).Where(id.In(tx.From(branch).Select(branch.Col(schema.CommentMessageTableIDColName)))).Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("move comment branch: %w", err)
	}

	if !root.ParentID.Valid {
		return nil
	}

	_, err = tx.Select(id).
		From(schema.CommentMessageTable).
		Where(id.Eq(root.ParentID.Int64)).
		ForUpdate(goqu.Wait).
		Executor().
		ExecContext(ctx)
	if err != nil {
		return errutil.Wrap(err, "lock former parent")
	}

	return updateMessageRepliesCount(ctx, tx, root.ParentID.Int64)
}
