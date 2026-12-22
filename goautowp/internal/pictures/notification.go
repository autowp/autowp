package pictures

import (
	"context"

	"github.com/autowp/goautowp/internal/dbtx"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
)

// PictureNotificationRecipients selects the current picture and qualifying chats.
// Both enqueue and delivery use this query so their eligibility rules stay identical.
func PictureNotificationRecipients(db *goqu.Database, id int64, status schema.PictureStatus) *goqu.SelectDataset {
	recipients := db.From(schema.PictureTable).
		Join(schema.PictureItemTable, goqu.On(schema.PictureItemTablePictureIDCol.Eq(schema.PictureTableIDCol))).
		Join(schema.ItemParentCacheTable, goqu.On(schema.ItemParentCacheTableItemIDCol.Eq(schema.PictureItemTableItemIDCol))).
		Join(schema.ItemTable, goqu.On(schema.ItemTableIDCol.Eq(schema.ItemParentCacheTableParentIDCol))).
		Join(schema.TelegramBrandTable, goqu.On(schema.TelegramBrandTableItemIDCol.Eq(schema.ItemTableIDCol))).
		LeftJoin(schema.TelegramChatTable, goqu.On(schema.TelegramChatTableChatIDCol.Eq(schema.TelegramBrandTableChatIDCol))).
		LeftJoin(schema.UserTable, goqu.On(schema.UserTableIDCol.Eq(schema.TelegramChatTableUserIDCol))).
		Where(schema.PictureTableIDCol.Eq(id), schema.PictureTableStatusCol.Eq(status),
			schema.ItemTableItemTypeIDCol.Eq(schema.ItemTableItemTypeIDBrand),
			goqu.Or(
				schema.PictureTableOwnerIDCol.IsNull(), schema.TelegramChatTableUserIDCol.IsNull(),
				schema.PictureTableOwnerIDCol.Neq(schema.TelegramChatTableUserIDCol),
			),
		).
		Distinct()
	if status == schema.PictureStatusInbox {
		return recipients.Where(schema.TelegramBrandTableInboxCol.IsTrue(), schema.UserTableDeletedCol.IsFalse())
	}

	return recipients.Where(schema.TelegramBrandTableNewCol.IsTrue())
}

func queuePictureRecipients(ctx context.Context, tx *goqu.TxDatabase, id int64, status schema.PictureStatus) error {
	recipients := PictureNotificationRecipients(
		dbtx.Database(tx),
		id,
		status,
	).Select(schema.TelegramBrandTableChatIDCol,
		goqu.COALESCE(schema.UserTableLanguageCol, ""), schema.PictureTableIdentityCol, schema.PictureTableIDCol,
		goqu.V(string(status)), schema.TelegramChatTableUserIDCol)
	_, err := tx.Insert(schema.TelegramPictureDelivery).Cols(schema.TelegramPictureDeliveryChat.GetCol(),
		schema.TelegramPictureDeliveryLanguage.GetCol(), schema.TelegramPictureDeliveryIdentity.GetCol(),
		schema.TelegramPictureDeliveryPicture.GetCol(), schema.TelegramPictureDeliveryStatus.GetCol(),
		schema.TelegramPictureDeliveryUser.GetCol()).FromQuery(recipients).Executor().ExecContext(ctx)

	return errutil.Wrap(err, "queue picture notification recipients")
}
