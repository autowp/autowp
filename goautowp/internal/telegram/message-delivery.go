package telegram

import (
	"context"
	"database/sql"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/jobqueue"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	amqp "github.com/rabbitmq/amqp091-go"
)

func (s *Service) messageOutbox() jobqueue.Outbox {
	return jobqueue.Outbox{
		DB:            s.db,
		Table:         schema.TelegramMessageDelivery,
		Key:           schema.TelegramMessageDeliveryID,
		Queue:         "telegram-message-notifications",
		PublishedName: schema.TelegramMessageDeliveryPublishedName,
		LeaseName:     schema.TelegramMessageDeliveryLeaseName,
	}
}

func (s *Service) RunMessageDelivery(ctx context.Context, broker string, publish bool) {
	s.messageOutbox().Run(ctx, broker, publish, s.deliverMessage)
}

func (s *Service) deliverMessage(ctx context.Context, msg amqp.Delivery) error {
	return s.deliverChat(
		ctx,
		msg,
		s.messageOutbox(),
		[]any{
			schema.TelegramMessageDeliveryMessage,
			schema.TelegramMessageDeliveryChat,
			schema.TelegramMessageDeliveryLease,
		},
		s.sendMessageJob,
	)
}

func (s *Service) sendMessageJob(ctx context.Context, job deliveryJob) error {
	sender := goqu.T("sender")

	var (
		target struct {
			FromID   sql.NullInt64 `db:"from_user_id"`
			Name     string        `db:"sender_name"`
			Text     string        `db:"contents"`
			Language string        `db:"language"`
		}
		found bool
	)

	err := retryDeliveryStore(ctx, func() error {
		var err error

		recipient := schema.TelegramChatTableUserIDCol
		found, err = s.db.From(schema.PersonalMessageTable).
			Join(schema.TelegramChatTable, goqu.On(recipient.Eq(schema.PersonalMessageTableToUserIDCol))).
			Join(schema.UserTable, goqu.On(schema.UserTableIDCol.Eq(recipient))).
			LeftJoin(schema.UserTable.As("sender"),
				goqu.On(sender.Col(schema.UserTableIDColName).Eq(schema.PersonalMessageTableFromUserIDCol))).
			Select(schema.PersonalMessageTableFromUserIDCol, schema.PersonalMessageTableContentsCol, schema.UserTableLanguageCol,
				goqu.COALESCE(sender.Col(schema.UserTableNameColName), "New personal message").As("sender_name")).
			Where(schema.PersonalMessageTableIDCol.Eq(job.Message), schema.TelegramChatTableChatIDCol.Eq(job.Chat),
				schema.TelegramChatTableMessagesCol.IsTrue(), schema.UserTableDeletedCol.IsFalse(),
				schema.PersonalMessageTableDeletedByToCol.IsFalse()).ScanStructContext(ctx, &target)

		return errutil.Wrap(err, "check current message subscription")
	})
	if err != nil || !found {
		return err
	}

	body := s.messageBody(target.Language, target.Name, target.Text, !target.FromID.Valid)

	sendCtx, cancel := context.WithTimeout(ctx, telegramTimeout)
	defer cancel()

	return s.sendToChat(sendCtx, body, job.Chat)
}
