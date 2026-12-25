package email

import (
	"context"
	"fmt"
	"strings"

	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/wneessen/go-mail"
)

// Sender calls beforeSend, when provided, after connecting and before transmitting
// the message. An error from beforeSend cancels transmission.
type Sender interface {
	Send(ctx context.Context, from string, to []string, subject, body, replyTo string, beforeSend func() error) error
}

type SMTPSender struct {
	Config config.SMTPConfig
}

type MockSender struct {
	Body string
}

func (s *SMTPSender) Send(
	ctx context.Context,
	from string,
	to []string,
	subject, body, replyTo string,
	beforeSend func() error,
) error {
	msg := mail.NewMsg()
	if err := msg.From(from); err != nil {
		return fmt.Errorf("set email sender: %w", err)
	}

	if err := msg.To(to...); err != nil {
		return fmt.Errorf("set email recipients: %w", err)
	}

	if replyTo != "" {
		if err := msg.ReplyTo(replyTo); err != nil {
			return fmt.Errorf("set email reply-to: %w", err)
		}
	}

	msg.Subject(subject)
	msg.SetBodyString(mail.TypeTextPlain, body)

	options := []mail.Option{mail.WithPort(s.Config.Port)}
	if s.Config.SSL {
		options = append(options, mail.WithSSL())
	}

	if s.Config.Username != "" {
		options = append(options,
			mail.WithSMTPAuth(mail.SMTPAuthAutoDiscover),
			mail.WithUsername(s.Config.Username),
			mail.WithPassword(s.Config.Password),
		)
	}

	client, err := mail.NewClient(s.Config.Hostname, options...)
	if err != nil {
		return fmt.Errorf("create SMTP client: %w", err)
	}

	connection, err := client.DialToSMTPClientWithContext(ctx)
	if err != nil {
		return fmt.Errorf("connect to SMTP: %w", err)
	}

	defer func() {
		if closeErr := client.CloseWithSMTPClient(connection); closeErr != nil {
			logging.Warnf("close SMTP connection: %s", closeErr)
		}
	}()

	if beforeSend != nil {
		if err := beforeSend(); err != nil {
			return err
		}
	}

	if err = client.SendWithSMTPClient(connection, msg); err != nil {
		return fmt.Errorf("send email: %w", err)
	}

	return nil
}

func (s *MockSender) Send(
	_ context.Context,
	from string,
	to []string,
	subject, body, _ string,
	beforeSend func() error,
) error {
	if beforeSend != nil {
		if err := beforeSend(); err != nil {
			return err
		}
	}

	logging.Debugf("Subject: %s\nFrom: %s\nTo: %s\n%s", subject, from, strings.Join(to, ", "), body)
	s.Body = body

	return nil
}
