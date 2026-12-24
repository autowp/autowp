package telegram

import (
	"context"
	"errors"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/frontend"
	"github.com/autowp/goautowp/internal/jobqueue"
	"github.com/autowp/goautowp/internal/pictures"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	amqp "github.com/rabbitmq/amqp091-go"
)

func (s *Service) pictureOutbox() jobqueue.Outbox {
	return jobqueue.Outbox{
		DB:            s.db,
		Table:         schema.TelegramPictureDelivery,
		Key:           schema.TelegramPictureDeliveryIDCol,
		Queue:         "telegram-picture-notifications",
		PublishedName: schema.TelegramPictureDeliveryPublishedColName,
		LeaseName:     schema.TelegramPictureDeliveryLeaseColName,
	}
}

func (s *Service) RunPictureDelivery(ctx context.Context, broker string, publish bool) {
	s.pictureOutbox().Run(ctx, broker, publish, s.deliverPicture)
}

func (s *Service) deliverPicture(ctx context.Context, msg amqp.Delivery) error {
	return s.deliverChat(ctx, msg, s.pictureOutbox(), []any{
		schema.TelegramPictureDeliveryChatCol,
		schema.TelegramPictureDeliveryPictureCol,
		schema.TelegramPictureDeliveryStatusCol,
		schema.TelegramPictureDeliveryUserCol,
		schema.TelegramPictureDeliveryLeaseCol,
	}, s.sendPictureJob)
}

func (s *Service) sendPictureJob(ctx context.Context, job deliveryJob) error {
	status := schema.PictureStatus(job.Status.String)
	if !job.Picture.Valid || (status != schema.PictureStatusInbox && status != schema.PictureStatusAccepted) {
		return errLegacyPictureJob
	}

	recipients := pictures.PictureNotificationRecipients(s.db, job.Picture.Int64, status).
		Where(schema.TelegramBrandTableChatIDCol.Eq(job.Chat)).
		Select(schema.PictureTableIdentityCol, goqu.COALESCE(schema.UserTableLanguageCol, "").As("language"))
	if status == schema.PictureStatusInbox {
		if !job.User.Valid {
			return errLegacyPictureJob
		}

		recipients = recipients.Where(schema.TelegramChatTableUserIDCol.Eq(job.User.Int64))
	}

	var (
		target struct {
			Identity string `db:"identity"`
			Language string `db:"language"`
		}
		found bool
	)

	err := retryDeliveryStore(ctx, func() error {
		var err error

		found, err = recipients.Executor().ScanStructContext(ctx, &target)

		return errutil.Wrap(err, "check current picture subscription")
	})
	if err != nil || !found {
		return err
	}

	uri := s.chatURI(target.Language)

	sendCtx, cancel := context.WithTimeout(ctx, telegramTimeout)
	defer cancel()

	err = s.sendToChat(sendCtx, frontend.PictureURL(uri, target.Identity), job.Chat)
	if moved, ok := errors.AsType[*groupMovedError](err); ok && job.Chat < 0 {
		return s.migrateGroup(ctx, job.Chat, moved.to)
	}

	return err
}
