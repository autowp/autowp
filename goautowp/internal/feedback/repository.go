package feedback

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/email"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// A receipt contains only a payload digest. Its expiration bounds storage and the retry window.
const receiptTTL = 24 * time.Hour

var (
	ErrPending     = errors.New("feedback delivery in progress")
	ErrConflict    = errors.New("request ID already used for different feedback")
	finishDelivery = redis.NewScript(`
 if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
 if ARGV[2] == '' then return redis.call('DEL', KEYS[1]) end
 redis.call('SET', KEYS[1], ARGV[2], 'KEEPTTL')
 return 1`)
)

// Repository Main Object.
type Repository struct {
	redis       *redis.Client
	config      config.FeedbackConfig
	emailSender email.Sender
}

// CreateFeedbackRequest CreateFeedbackRequest.
type CreateFeedbackRequest struct {
	Name       string `json:"name"`
	Email      string `json:"email"`
	Message    string `json:"message"`
	RequestID  string
	ReporterID int64
}

// NewRepository constructor.
func NewRepository(
	config config.FeedbackConfig,
	emailSender email.Sender,
	client *redis.Client,
) *Repository {
	return &Repository{
		config:      config,
		redis:       client,
		emailSender: emailSender,
	}
}

func (s *Repository) Create(ctx context.Context, request CreateFeedbackRequest) error {
	if request.RequestID == "" {
		return s.send(request)
	}

	digest := fmt.Sprintf(
		"%x",
		sha256.Sum256(
			fmt.Appendf(nil, "%d %q %q %q", request.ReporterID, request.Name, request.Email, request.Message),
		),
	)
	key := "feedback:submission:" + request.RequestID
	pending := digest + ":" + uuid.NewString()

	previous, err := s.redis.SetArgs(ctx, key, pending, redis.SetArgs{Mode: "NX", Get: true, TTL: receiptTTL}).Result()
	switch {
	case errors.Is(err, redis.Nil):
	// This caller reserved the submission.
	case err != nil:
		return fmt.Errorf("reserve feedback: %w", err)
	case previous == digest:
		return nil
	case strings.HasPrefix(previous, digest+":"):
		return ErrPending
	default:
		return ErrConflict
	}

	sendErr := s.send(request)

	result := digest
	if sendErr != nil {
		result = ""
	}

	// Finish the reservation even when the browser disconnected during SMTP delivery.
	const receiptTimeout = 5 * time.Second

	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), receiptTimeout)
	defer cancel()

	if err := finishDelivery.Run(finishCtx, s.redis, []string{key}, pending, result).Err(); err != nil {
		logging.Errorf("finish feedback delivery receipt: %s", err)
	}

	return sendErr
}

func (s *Repository) send(
	request CreateFeedbackRequest,
) error {
	message := fmt.Sprintf(
		"Имя: %s\nE-mail: %s\nСообщение:\n%s",
		request.Name,
		request.Email,
		request.Message,
	)

	return errutil.Wrap(
		s.emailSender.Send(s.config.From, s.config.To, s.config.Subject, message, request.Email),
		"feedback.Create: Send",
	)
}
