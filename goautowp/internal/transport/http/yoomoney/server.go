package yoomoney

import (
	"context"
	"crypto/sha1" //nolint:gosec // YooMoney specifies SHA-1 for notifications.
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/autowp/goautowp/internal/itemofday"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/gin-gonic/gin"
	decimal2 "github.com/shopspring/decimal"
)

var (
	errNotificationSecretNotConfigured  = errors.New("notification secret not configured")
	errFailedToSetItemOfDay             = errors.New("failed to set item of day")
	errUnacceptedPayment                = errors.New("unaccepted payment")
	errDateNotAvailable                 = errors.New("date is not available")
	errItemIDCantBeZero                 = errors.New("item_id can't be 0")
	errSha1NotProvided                  = errors.New("sha1_hash not provided")
	errSha1NotMatched                   = errors.New("sha1 hash not matched")
	errOnlyRubIsSupported               = errors.New("only RUB currency is supported")
	errPriceIsGreaterThanWithdrawAmount = errors.New("price is greater than withdraw_amount")
	errLabelNotMatchedByRegexp          = errors.New("label not matched by regular expression")
)

var vodLabelRegexp = regexp.MustCompile(`^vod/(\d{4}-\d{2}-\d{2})/(\d+)/(\d+)$`)

type Server struct {
	price              decimal2.Decimal
	notificationSecret string
	itemOfDay          *itemofday.Repository
}

func NewServer(
	price, notificationSecret string,
	itemOfDay *itemofday.Repository,
) (*Server, error) {
	decPrice, err := decimal2.NewFromString(price)
	if err != nil {
		return nil, fmt.Errorf("yoomoney.NewServer: NewFromString: %w", err)
	}

	return &Server{
		price:              decPrice,
		notificationSecret: notificationSecret,
		itemOfDay:          itemOfDay,
	}, nil
}

const RUB = "643"

//nolint:tagalign // golines aligns optional binding tags by key.
type Webhook struct {
	NotificationType string `binding:"required" form:"notification_type" json:"notification_type"`
	OperationID      string `binding:"required" form:"operation_id"      json:"operation_id"`
	Amount           string `binding:"required" form:"amount"            json:"amount"`
	WithdrawAmount   string `                   form:"withdraw_amount"   json:"withdraw_amount"`
	Currency         string `binding:"required" form:"currency"          json:"currency"`
	Datetime         string `binding:"required" form:"datetime"          json:"datetime"`
	Sender           string `                   form:"sender"            json:"sender"`
	Codepro          string `binding:"required" form:"codepro"           json:"codepro"`
	Label            string `                   form:"label"             json:"label"`
	SHA1Hash         string `binding:"required" form:"sha1_hash"         json:"sha1_hash"`
	TestNotification bool   `                   form:"test_notification" json:"test_notification"`
	Unaccepted       bool   `                   form:"unaccepted"        json:"unaccepted"`
}

func (s *Server) Hash(fields Webhook) (string, error) {
	if s.notificationSecret == "" {
		return "", errNotificationSecretNotConfigured
	}

	str := strings.Join([]string{
		fields.NotificationType,
		fields.OperationID,
		fields.Amount,
		fields.Currency,
		fields.Datetime,
		fields.Sender,
		fields.Codepro,
		s.notificationSecret,
		fields.Label,
	}, "&")

	h := sha1.New() //nolint:gosec // YooMoney specifies SHA-1 for notifications.
	h.Write([]byte(str))
	sha1hash := h.Sum(nil)

	return hex.EncodeToString(sha1hash[0:sha1.Size]), nil
}

func (s *Server) Handle(ctx context.Context, fields Webhook) error {
	sha1hashStr, err := s.Hash(fields)
	if err != nil {
		return err
	}

	if fields.SHA1Hash == "" {
		return errSha1NotProvided
	}

	if !strings.EqualFold(sha1hashStr, fields.SHA1Hash) {
		return errSha1NotMatched
	}

	if fields.Currency != RUB {
		return errOnlyRubIsSupported
	}

	withdrawAmount, err := decimal2.NewFromString(fields.WithdrawAmount)
	if err != nil {
		return fmt.Errorf("yoomoney.Handle: NewFromString: %w", err)
	}

	if s.price.GreaterThan(withdrawAmount) {
		return errPriceIsGreaterThanWithdrawAmount
	}

	matches := vodLabelRegexp.FindStringSubmatch(fields.Label)
	if len(matches) < 2 {
		return errLabelNotMatchedByRegexp
	}

	dateTime, err := time.Parse(itemofday.YoomoneyLabelDateFormat, matches[1])
	if err != nil {
		return fmt.Errorf("failed to parse date in label: %w", err)
	}

	IsAvailableDate, err := s.itemOfDay.IsAvailableDate(ctx, dateTime)
	if err != nil {
		return fmt.Errorf("yoomoney.Handle: IsAvailableDate: %w", err)
	}

	if !IsAvailableDate {
		return errDateNotAvailable
	}

	itemID, err := strconv.ParseInt(matches[2], 10, 0)
	if err != nil {
		return fmt.Errorf("yoomoney.Handle: ParseInt: %w", err)
	}

	userID, err := strconv.ParseInt(matches[3], 10, 0)
	if err != nil {
		return fmt.Errorf("yoomoney.Handle: ParseInt: %w", err)
	}

	if itemID == 0 {
		return errItemIDCantBeZero
	}

	if fields.Unaccepted {
		return errUnacceptedPayment
	}

	success, err := s.itemOfDay.SetItemOfDay(ctx, dateTime, itemID, userID)
	if err != nil {
		return fmt.Errorf("yoomoney.Handle: SetItemOfDay: %w", err)
	}

	if !success {
		return errFailedToSetItemOfDay
	}

	return nil
}

func (s *Server) SetupRouter(_ context.Context, r *gin.Engine) {
	r.POST("/yoomoney/informing", func(ctx *gin.Context) { //nolint:contextcheck // Gin supplies the request context.
		var fields Webhook

		if err := ctx.ShouldBind(&fields); err != nil {
			logging.Warnf("yoomoney bad request: %s", err.Error())
			ctx.Status(http.StatusBadRequest)

			return
		}

		if err := s.Handle(ctx, fields); err != nil {
			logging.Warnf("yoomoney: %s", err.Error())
			ctx.String(http.StatusInternalServerError, err.Error())

			return
		}

		logging.Info("yoomoney: success")
		ctx.Status(http.StatusOK)
	})
}
