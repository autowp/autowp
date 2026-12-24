package telegram

import (
	"context"
	"database/sql"
	"strconv"
	"strings"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/jobqueue"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	amqp "github.com/rabbitmq/amqp091-go"
)

// Keep the template shared with the writer so outstanding identity messages
// (including those queued before this check existed) can be validated.
const (
	identityMessagePrefix = "To complete identifications type `/" + commandMe + " "
	identityMessageSuffix = "` to @autowp_bot"
)

func (s *Service) messageOutbox() jobqueue.Outbox {
	return jobqueue.Outbox{
		DB:            s.db,
		Table:         schema.TelegramMessageDelivery,
		Key:           schema.TelegramMessageDeliveryIDCol,
		Queue:         "telegram-message-notifications",
		PublishedName: schema.TelegramMessageDeliveryPublishedColName,
		LeaseName:     schema.TelegramMessageDeliveryLeaseColName,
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
			schema.TelegramMessageDeliveryMessageCol,
			schema.TelegramMessageDeliveryChatCol,
			schema.TelegramMessageDeliveryLeaseCol,
		},
		s.sendMessageJob,
	)
}

func (s *Service) sendMessageJob(ctx context.Context, job deliveryJob) error {
	sender := goqu.T("sender")

	var (
		target struct {
			Recipient int64         `db:"to_user_id"`
			FromID    sql.NullInt64 `db:"from_user_id"`
			Name      string        `db:"sender_name"`
			Text      string        `db:"contents"`
			Language  string        `db:"language"`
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
			Select(schema.PersonalMessageTableToUserIDCol,
				schema.PersonalMessageTableFromUserIDCol, schema.PersonalMessageTableContentsCol, schema.UserTableLanguageCol,
				goqu.COALESCE(sender.Col(schema.UserTableNameColName), "New personal message").As("sender_name")).
			Where(schema.PersonalMessageTableIDCol.Eq(job.Message), schema.TelegramChatTableChatIDCol.Eq(job.Chat),
				schema.TelegramChatTableMessagesCol.IsTrue(), schema.UserTableDeletedCol.IsFalse(),
				schema.PersonalMessageTableDeletedByToCol.IsFalse()).ScanStructContext(ctx, &target)

		return errutil.Wrap(err, "check current message subscription")
	})
	if err != nil || !found {
		return err
	}

	if !target.FromID.Valid && strings.HasPrefix(target.Text, identityMessagePrefix) {
		current, err := s.currentIdentityMessage(ctx, target.Recipient, target.Text)
		if err != nil || !current {
			return err
		}
	}

	body := s.messageBody(target.Language, target.Name, target.Text, !target.FromID.Valid)

	sendCtx, cancel := context.WithTimeout(ctx, telegramTimeout)
	defer cancel()

	return s.sendToChat(sendCtx, body, job.Chat)
}

func (s *Service) currentIdentityMessage(ctx context.Context, userID int64, text string) (bool, error) {
	prefix := identityMessagePrefix + strconv.FormatInt(userID, 10) + " "

	code, ok := strings.CutPrefix(text, prefix)
	if !ok {
		return false, nil
	}

	code, ok = strings.CutSuffix(code, identityMessageSuffix)
	if !ok {
		return false, nil
	}

	sendDeadline := goqu.L("CURRENT_TIMESTAMP + ? * INTERVAL '1 second'", int(telegramTimeout.Seconds()))
	query := s.db.From(schema.TelegramChatTable).Select(goqu.V(true)).
		Where(
			schema.TelegramChatPendingUserCol.Eq(userID),
			schema.TelegramChatTableTokenCol.Eq(code),
			schema.TelegramChatExpiresCol.Gt(sendDeadline),
		).Prepared(true)

	var valid bool

	err := retryDeliveryStore(ctx, func() error {
		_, err := query.ScanValContext(ctx, &valid)

		return errutil.Wrap(err, "check pending identity code")
	})

	return valid, err
}
