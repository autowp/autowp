package telegram

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

func (s *Service) brandCommand(ctx context.Context, update *tgbotapi.Update, args, column string) error {
	cmd := update.Message.Command()
	if args == "" {
		return s.replyWithMessage(ctx, update, fmt.Sprintf("Please, type brand name. For Example /%s BMW", cmd))
	}

	var enabled bool

	found, err := s.db.From(schema.TelegramSubscriptionUpdateTable).Select(schema.TelegramSubscriptionUpdateEnabledCol).
		Where(schema.TelegramSubscriptionUpdateIDCol.Eq(update.UpdateID)).ScanValContext(ctx, &enabled)
	if err != nil {
		return fmt.Errorf("read previous subscription result: %w", err)
	}

	if found {
		return s.replyBrandSubscription(ctx, update, args, enabled)
	}

	brands := s.db.From(schema.ItemTable).
		Select(schema.ItemTableIDCol).
		Where(schema.ItemTableItemTypeIDCol.Eq(schema.ItemTableItemTypeIDBrand))
	if id, err := strconv.ParseInt(strings.TrimPrefix(args, "#"), 10, 64); strings.HasPrefix(args, "#") && err == nil {
		brands = brands.Where(schema.ItemTableIDCol.Eq(id))
	} else {
		brands = brands.Join(schema.ItemLanguageTable, goqu.On(schema.ItemLanguageTableItemIDCol.Eq(schema.ItemTableIDCol))).
			Where(goqu.Func("LOWER", schema.ItemLanguageTableNameCol).Eq(goqu.Func("LOWER", args))).
			Distinct()
	}

	const maxSuggestions = 20

	var ids []int64
	if err := brands.Order(schema.ItemTableIDCol.Asc()).Limit(maxSuggestions).ScanValsContext(ctx, &ids); err != nil {
		return fmt.Errorf("resolve subscription brand: %w", err)
	}

	switch len(ids) {
	case 0:
		return s.replyWithMessage(ctx, update, fmt.Sprintf(`Brand "%s" not found`, args))
	case 1:
		return s.changeBrandSubscription(ctx, update, ids[0], args, column)
	default:
		var reply strings.Builder
		reply.WriteString("Multiple brands match. Specify the catalogue ID:")

		for _, id := range ids {
			_, _ = fmt.Fprintf(&reply, "\n/%s #%d", cmd, id)
		}

		return s.replyWithMessage(ctx, update, reply.String())
	}
}

func (s *Service) changeBrandSubscription(
	ctx context.Context,
	update *tgbotapi.Update,
	itemID int64,
	name, column string,
) error {
	enabled, err := s.toggleSubscription(
		ctx,
		update.UpdateID,
		update.Message.Date,
		update.Message.Chat.ID,
		itemID,
		column,
	)
	if err != nil {
		return err
	}

	return s.replyBrandSubscription(ctx, update, name, enabled)
}

func (s *Service) replyBrandSubscription(
	ctx context.Context,
	update *tgbotapi.Update,
	name string,
	enabled bool,
) error {
	if enabled {
		return s.replyWithMessage(ctx, update, fmt.Sprintf("Successful subscribed to `%s`", name))
	}

	return s.replyWithMessage(ctx, update, fmt.Sprintf("Successful unsubscribed from `%s`", name))
}

// Persist the outcome before replying. A retried webhook can resend the reply
// without toggling the subscription a second time.
func (s *Service) toggleSubscription(
	ctx context.Context,
	updateID, date int,
	chatID, itemID int64,
	column string,
) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin Telegram subscription: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var enabled bool

	fresh, err := tx.Insert(schema.TelegramSubscriptionUpdateTable).Rows(goqu.Record{
		schema.TelegramSubscriptionUpdateIDColName:      updateID,
		schema.TelegramSubscriptionUpdateEnabledColName: false,
	}).
		OnConflict(goqu.DoNothing()).
		Returning(schema.TelegramSubscriptionUpdateEnabledCol).
		Executor().
		ScanValContext(ctx, &enabled)
	if err != nil {
		return false, fmt.Errorf("claim subscription update: %w", err)
	}

	if !fresh {
		_, err = tx.Select(schema.TelegramSubscriptionUpdateEnabledCol).
			From(schema.TelegramSubscriptionUpdateTable).
			Where(schema.TelegramSubscriptionUpdateIDCol.Eq(updateID)).
			ScanValContext(ctx, &enabled)

		return enabled, errutil.Wrap(err, "read previous subscription result")
	}

	if chatID < 0 {
		// Take the same writer lock acquired implicitly by the toggle before
		// reading the alias: migration either moves our toggle or commits first.
		if _, err := tx.ExecContext(
			ctx,
			"LOCK TABLE "+schema.TelegramBrandTableName+" IN ROW EXCLUSIVE MODE",
		); err != nil {
			return false, fmt.Errorf("lock group subscription: %w", err)
		}

		chatID, err = resolveGroup(ctx, tx.From(schema.TelegramGroupMigration), chatID)
		if err != nil {
			return false, err
		}

		if _, err := recordGroupActivity(ctx, tx, chatID, date, updateID); err != nil {
			return false, err
		}
	}

	field := schema.TelegramBrandTable.Col(column)

	_, err = tx.Insert(schema.TelegramBrandTable).Rows(goqu.Record{
		schema.TelegramBrandTableItemIDColName: itemID,
		schema.TelegramBrandTableChatIDColName: chatID,
		column:                                 true,
	}).
		OnConflict(goqu.DoUpdate(
			schema.TelegramBrandTableItemIDColName+","+schema.TelegramBrandTableChatIDColName,
			goqu.Record{column: goqu.L("NOT ?", field)},
		)).
		Returning(field).
		Executor().
		ScanValContext(ctx, &enabled)
	if err != nil {
		return false, fmt.Errorf("toggle brand subscription: %w", err)
	}

	_, err = tx.Update(schema.TelegramSubscriptionUpdateTable).
		Set(goqu.Record{schema.TelegramSubscriptionUpdateEnabledColName: enabled}).
		Where(schema.TelegramSubscriptionUpdateIDCol.Eq(updateID)).
		Executor().
		ExecContext(ctx)
	if err != nil {
		return false, fmt.Errorf("record subscription result: %w", err)
	}

	return enabled, errutil.Wrap(tx.Commit(), "commit Telegram subscription")
}

func PurgeSubscriptionUpdates(ctx context.Context, db *goqu.Database) error {
	const retention = 7 * 24 * time.Hour

	_, err := db.Delete(schema.TelegramSubscriptionUpdateTable).
		Where(schema.TelegramSubscriptionUpdateCreatedAtCol.Lt(time.Now().Add(-retention))).
		Executor().
		ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("purge Telegram subscription updates: %w", err)
	}

	_, err = db.Delete(schema.TelegramIdentityUpdateTable).
		Where(schema.TelegramIdentityUpdateCreatedCol.Lt(time.Now().Add(-retention))).
		Executor().
		ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("purge Telegram identity updates: %w", err)
	}

	pending := db.From(schema.TelegramPictureDelivery).
		Select(schema.TelegramPictureDeliveryEventCol).
		Where(schema.TelegramPictureDeliveryEventCol.IsNotNull())
	_, err = db.Delete(schema.TelegramGroupRecipient).
		Where(schema.TelegramGroupRecipientEventCol.NotIn(pending)).
		Executor().
		ExecContext(ctx)

	return errutil.Wrap(err, "purge completed group audiences")
}
