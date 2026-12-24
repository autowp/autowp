package telegram

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
)

type groupMovedError struct{ to int64 }

func (e *groupMovedError) Error() string { return "telegram group migrated" }

func (s *Service) migrateGroup(ctx context.Context, from, to int64) error {
	if from >= 0 || to >= 0 || from == to {
		return nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin Telegram group migration: %w", err)
	}

	defer func() { _ = tx.Rollback() }()
	// Serialize this rare move with INSERT ... SELECT during photo enqueue and
	// with subscription changes. No Telegram request runs under these locks.
	_, err = tx.ExecContext(
		ctx,
		"LOCK TABLE "+schema.TelegramPictureDeliveryTableName+", "+schema.TelegramBrandTableName+", "+
			schema.TelegramChatTableName+" IN SHARE ROW EXCLUSIVE MODE",
	)
	if err != nil {
		return fmt.Errorf("lock Telegram group migration: %w", err)
	}

	_, err = tx.Insert(schema.TelegramGroupMigration).
		Cols(schema.TelegramMigrationOldCol.GetCol(), schema.TelegramMigrationNewCol.GetCol()).
		Vals(goqu.Vals{from, to}).
		OnConflict(goqu.DoNothing()).
		Executor().
		ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("record supergroup address: %w", err)
	}

	keepInbox, err := moveGroupIdentity(ctx, tx, from, to)
	if err != nil {
		return err
	}

	if err := mergeGroupBrands(ctx, tx, from, to, keepInbox); err != nil {
		return err
	}

	destinationEvents := tx.From(schema.TelegramGroupRecipient).Select(schema.TelegramGroupRecipientEventCol).
		Where(schema.TelegramGroupRecipientChatCol.Eq(to))

	_, err = tx.Delete(schema.TelegramPictureDelivery).Where(schema.TelegramPictureDeliveryChatCol.Eq(from),
		schema.TelegramPictureDeliveryEventCol.In(destinationEvents)).Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("merge duplicate group deliveries: %w", err)
	}
	// Keep retry deadlines and RabbitMQ job IDs across the move.
	_, err = tx.Update(schema.TelegramPictureDelivery).Set(goqu.Record{
		schema.TelegramPictureDeliveryChatColName: to,
	}).Where(schema.TelegramPictureDeliveryChatCol.Eq(from)).Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("move queued Telegram pictures: %w", err)
	}

	if err := unsubscribeChatTx(ctx, tx, from); err != nil {
		return err
	}

	return errutil.Wrap(tx.Commit(), "commit Telegram group migration")
}

func mergeGroupBrands(ctx context.Context, tx *goqu.TxDatabase, from, to int64, keepInbox bool) error {
	const (
		chat    = schema.TelegramBrandTableChatIDColName
		item    = schema.TelegramBrandTableItemIDColName
		newFlag = schema.TelegramBrandTableNewColName
		inbox   = schema.TelegramBrandTableInboxColName
	)

	subscriptions := tx.From(schema.TelegramBrandTable).Select(goqu.V(to), schema.TelegramBrandTableItemIDCol,
		schema.TelegramBrandTableNewCol, goqu.And(goqu.V(keepInbox).IsTrue(), schema.TelegramBrandTableInboxCol.IsTrue())).
		Where(schema.TelegramBrandTableChatIDCol.Eq(from))

	_, err := tx.Insert(schema.TelegramBrandTable).
		Cols(chat, item, newFlag, inbox).
		FromQuery(subscriptions).
		OnConflict(goqu.DoUpdate(chat+","+item, goqu.Record{
			newFlag: goqu.Or(schema.TelegramBrandTableNewCol.IsTrue(), schema.Excluded(newFlag).IsTrue()),
			inbox:   goqu.Or(schema.TelegramBrandTableInboxCol.IsTrue(), schema.Excluded(inbox).IsTrue()),
		})).
		Executor().
		ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("merge Telegram brand subscriptions: %w", err)
	}

	return nil
}

func moveGroupIdentity(ctx context.Context, tx *goqu.TxDatabase, from, to int64) (bool, error) {
	var previous sql.NullInt64

	original := tx.From(schema.TelegramChatTable).Where(schema.TelegramChatTableChatIDCol.Eq(from))

	found, err := original.Select(schema.TelegramChatTableUserIDCol).ScanValContext(ctx, &previous)
	if err != nil {
		return false, fmt.Errorf("read previous Telegram identity: %w", err)
	}

	if !found {
		return false, nil
	}

	var current sql.NullInt64

	exists, err := tx.From(schema.TelegramChatTable).
		Where(schema.TelegramChatTableChatIDCol.Eq(to)).
		Select(schema.TelegramChatTableUserIDCol).
		ScanValContext(ctx, &current)
	if err != nil {
		return false, fmt.Errorf("read supergroup identity: %w", err)
	}

	if exists {
		return previous.Valid && previous == current, nil
	}

	_, err = tx.Update(schema.TelegramChatTable).Set(goqu.Record{schema.TelegramChatTableChatIDColName: to}).
		Where(schema.TelegramChatTableChatIDCol.Eq(from)).Executor().ExecContext(ctx)

	return previous.Valid, errutil.Wrap(err, "move Telegram group identity")
}

func (s *Service) updateGroupMembership(ctx context.Context, chatID int64, date, updateID int, removed bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin group unsubscribe: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	current, err := recordGroupActivity(ctx, tx, chatID, date, updateID)
	if err != nil {
		return err
	}

	if !current || !removed {
		return errutil.Wrap(tx.Commit(), "commit group membership")
	}
	// Retrying this webhook after the bot was invited back must not clear
	// subscriptions created after its original removal.
	var claimed int64

	fresh, err := tx.Insert(schema.TelegramSubscriptionUpdateTable).Rows(goqu.Record{
		schema.TelegramSubscriptionUpdateIDColName: updateID, schema.TelegramSubscriptionUpdateEnabledColName: false,
	}).OnConflict(goqu.DoNothing()).Returning(schema.TelegramSubscriptionUpdateIDCol).
		Executor().ScanValContext(ctx, &claimed)
	if err != nil {
		return fmt.Errorf("claim group unsubscribe: %w", err)
	}

	if !fresh {
		return nil
	}

	if err := unsubscribeChatTx(ctx, tx, chatID); err != nil {
		return err
	}

	return errutil.Wrap(tx.Commit(), "commit group unsubscribe")
}

func recordGroupActivity(ctx context.Context, tx *goqu.TxDatabase, chatID int64, date, updateID int) (bool, error) {
	latest := goqu.Or(
		schema.TelegramMembershipDateCol.Lt(date),
		goqu.And(schema.TelegramMembershipDateCol.Eq(date), schema.TelegramMembershipUpdateCol.Lt(updateID)),
	)

	var stored int64

	found, err := tx.Insert(schema.TelegramGroupMembership).
		Cols(
			schema.TelegramMembershipChatColName,
			schema.TelegramMembershipDateColName,
			schema.TelegramMembershipUpdateColName,
		).
		Vals(goqu.Vals{chatID, date, updateID}).
		OnConflict(goqu.DoUpdate(schema.TelegramMembershipChatColName, goqu.Record{
			schema.TelegramMembershipDateColName: date, schema.TelegramMembershipUpdateColName: updateID,
		}).Where(latest)).Returning(schema.TelegramMembershipChatCol).Executor().ScanValContext(ctx, &stored)

	return found, errutil.Wrap(err, "record latest Telegram group activity")
}

func resolveGroup(ctx context.Context, aliases *goqu.SelectDataset, chatID int64) (int64, error) {
	var destination int64

	found, err := aliases.Select(schema.TelegramMigrationNewCol).
		Where(schema.TelegramMigrationOldCol.Eq(chatID)).
		ScanValContext(ctx, &destination)
	if err != nil {
		return 0, fmt.Errorf("resolve migrated group: %w", err)
	}

	if found {
		return destination, nil
	}

	return chatID, nil
}
