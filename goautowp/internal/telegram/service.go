package telegram

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/hosts"
	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/jobqueue"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/messaging"
	"github.com/autowp/goautowp/internal/pictures"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/users"
	"github.com/doug-martin/goqu/v9"
	"github.com/gin-gonic/gin"
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"golang.org/x/sync/errgroup"
)

const (
	commandHelpFormat = "/%s - %s\n"
	commandMe         = "me"
	commandStart      = "start"
	commandNew        = "new"
	commandMessages   = "messages"
	commandInbox      = "inbox"

	commandMeDescription       = "Command to identify you as autowp.ru user"
	commandNewDescription      = "Subscribe to new pictures"
	commandStartDescription    = "Start Command to get you started"
	commandMessagesDescription = "Enable/disable personal messages"
	commandInboxDescription    = "Subscribe to inbox pictures"

	tokenLength     = 20
	telegramTimeout = 10 * time.Second
)

var (
	errTokenGeneration          = errors.New("could not generate identification token")
	errChatIDNotProvide         = errors.New("`chat_id` not provided")
	errUpdateMessageMissing     = errors.New("update.message is nil")
	errUpdateMessageChatMissing = errors.New("update.message.chat is nil")
)

var spacesRegExp = regexp.MustCompile(`[[:space:]]+`)

type Service struct {
	config              config.TelegramConfig
	db                  *goqu.Database
	hostsManager        *hosts.Manager
	botAPI              *tgbotapi.BotAPI
	botInitOnce         sync.Once
	botLock             chan struct{}
	botClient           tgbotapi.HTTPClient
	userRepository      *users.Repository
	itemRepository      *items.Repository
	picturesRepository  *pictures.Repository
	messagingRepository *messaging.Repository
	mockModeEnabled     bool
}

func NewService(
	config config.TelegramConfig,
	db *goqu.Database,
	hostsManager *hosts.Manager,
	userRepository *users.Repository,
	itemRepository *items.Repository,
	messagingRepository *messaging.Repository,
	picturesRepository *pictures.Repository,
) *Service {
	return &Service{
		config:              config,
		botClient:           &http.Client{Timeout: telegramTimeout},
		db:                  db,
		hostsManager:        hostsManager,
		userRepository:      userRepository,
		itemRepository:      itemRepository,
		messagingRepository: messagingRepository,
		mockModeEnabled:     false,
		picturesRepository:  picturesRepository,
	}
}

func (s *Service) NotifyMessage(
	ctx context.Context,
	fromID, userID int64,
	text string,
) error {
	return s.notifyChats(ctx, fromID, userID, text, 0)
}

func (s *Service) NotifyAchievement(ctx context.Context, messageID, userID int64, text string) error {
	return s.notifyChats(ctx, 0, userID, text, messageID)
}

func (s *Service) NotifyPicture(
	ctx context.Context, picture *schema.PictureRow, itemRepository *items.Repository,
) error {
	itemIDsSelect, err := itemRepository.IDsSelect(query.ItemListOptions{
		TypeID: []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDBrand},
		ItemParentCacheDescendant: &query.ItemParentCacheListOptions{
			PictureItemsByItemID: &query.PictureItemListOptions{
				PictureID: picture.ID,
			},
		},
	})
	if err != nil {
		return fmt.Errorf("telegram.NotifyPicture: IDsSelect: %w", err)
	}

	return s.enqueuePicture(ctx, s.newPictureChats(picture.ID, itemIDsSelect), picture.Identity)
}

func (s *Service) WebhookInfo(ctx context.Context) error {
	bot, err := s.getBotAPI(ctx)
	if err != nil {
		return err
	}

	wh, err := bot.GetWebhookInfo()
	if err != nil {
		return fmt.Errorf("telegram.WebhookInfo: GetWebhookInfo: %w", safeTelegramError(err))
	}

	logging.Infof("Webhook configured: %t", wh.URL != "")

	logging.Infof("LastErrorDate: %d", wh.LastErrorDate)
	logging.Info("IPAddress: " + wh.IPAddress)
	logging.Infof("AllowedUpdates: %v", wh.AllowedUpdates)
	logging.Infof("HasCustomCertificate: %v", wh.HasCustomCertificate)
	logging.Infof("PendingUpdateCount: %d", wh.PendingUpdateCount)
	logging.Infof("MaxConnections: %d", wh.MaxConnections)

	return nil
}

func (s *Service) RegisterWebhook(ctx context.Context) error {
	bot, err := s.getBotAPI(ctx)
	if err != nil {
		return err
	}

	wh, err := tgbotapi.NewWebhook(s.config.WebHook)
	if err != nil {
		return fmt.Errorf("telegram.RegisterWebhook: NewWebhook: %w", safeTelegramError(err))
	}

	res, err := bot.Request(wh)
	if err != nil {
		return fmt.Errorf("telegram.RegisterWebhook: Request: %w", safeTelegramError(err))
	}

	if res.Ok {
		logging.Info("Webhook successfully registered")
	} else {
		logging.Errorf("Failed to register webhook: %d", res.ErrorCode)
	}

	return nil
}

func GenerateSecureToken(length int) string {
	b := make([]byte, length)
	if _, err := rand.Read(b); err != nil {
		return ""
	}

	return hex.EncodeToString(b)
}

func (s *Service) SetupRouter(router *gin.Engine) {
	router.POST("/telegram/webhook/token/:token", func(ctx *gin.Context) {
		if ctx.Param("token") != s.config.WebhookToken {
			ctx.Status(http.StatusForbidden)

			return
		}

		bot, err := s.getBotAPI(ctx.Request.Context())
		if err != nil {
			ctx.Status(http.StatusInternalServerError)

			return
		}

		update, err := bot.HandleUpdate(ctx.Request)
		if err != nil {
			ctx.Status(http.StatusBadRequest)

			return
		}

		if update.Message == nil { // ignore any non-Message updates
			ctx.String(http.StatusOK, "empty update")

			return
		}

		if !update.Message.IsCommand() { // ignore any non-command Messages
			ctx.String(http.StatusOK, "is not command")

			return
		}

		err = s.handleUpdate(ctx.Request.Context(), update)
		if err != nil {
			logging.Errorf("telegram webhook error: %s", err.Error())
			ctx.Status(http.StatusInternalServerError)

			return
		}

		ctx.String(http.StatusOK, "success")
	})
}

func (s *Service) NotifyInbox(ctx context.Context, pictureID int64) error {
	if pictureID == 0 {
		return nil
	}

	brandIDs, err := s.itemRepository.IDs(ctx, query.ItemListOptions{
		TypeID: []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDBrand},
		ItemParentCacheDescendant: &query.ItemParentCacheListOptions{
			PictureItemsByItemID: &query.PictureItemListOptions{
				PictureID: pictureID,
			},
		},
	})
	if err != nil {
		return fmt.Errorf("telegram.NotifyInbox: IDs: %w", err)
	}

	if len(brandIDs) > 0 {
		picture, err := s.picturesRepository.Picture(
			ctx,
			&query.PictureListOptions{ID: pictureID},
			nil,
			pictures.OrderByNone,
		)
		if err != nil {
			return fmt.Errorf("telegram.NotifyInbox: Picture: %w", err)
		}

		return s.enqueuePicture(ctx, s.inboxPictureChats(picture.OwnerID, brandIDs), picture.Identity)
	}

	return nil
}

type notificationChat struct {
	ID       int64  `db:"chat_id"`
	Language string `db:"language"`
}

const parallelChats = 4

func (s *Service) newPictureChats(
	pictureID int64,
	itemIDsSelect *goqu.SelectDataset,
) *goqu.SelectDataset {
	return s.db.Select(schema.TelegramBrandTableChatIDCol, goqu.COALESCE(schema.UserTableLanguageCol, "").As("language")).
		Distinct().
		From(schema.TelegramBrandTable).
		LeftJoin(schema.TelegramChatTable, goqu.On(schema.TelegramBrandTableChatIDCol.Eq(schema.TelegramChatTableChatIDCol))).
		LeftJoin(schema.UserTable, goqu.On(schema.TelegramChatTableUserIDCol.Eq(schema.UserTableIDCol))).
		Where(
			schema.TelegramBrandTableItemIDCol.In(itemIDsSelect),
			schema.TelegramBrandTableNewCol.IsTrue(),
			schema.TelegramBrandTableChatIDCol.NotIn(
				s.db.Select(schema.TelegramChatTableChatIDCol).
					From(schema.TelegramChatTable).
					Join(schema.PictureTable, goqu.On(schema.TelegramChatTableUserIDCol.Eq(schema.PictureTableOwnerIDCol))).
					Where(schema.PictureTableIDCol.Eq(pictureID)),
			),
			schema.TelegramBrandTableChatIDCol.IsNotNull(),
		)
}

func (s *Service) inboxPictureChats(
	ownerID sql.NullInt64,
	brandIDs []int64,
) *goqu.SelectDataset {
	sqSelect := s.db.Select(
		schema.TelegramBrandTableChatIDCol, goqu.COALESCE(schema.UserTableLanguageCol, "").As("language"),
	).
		Distinct().
		From(schema.TelegramBrandTable).
		Join(schema.TelegramChatTable, goqu.On(schema.TelegramBrandTableChatIDCol.Eq(schema.TelegramChatTableChatIDCol))).
		Join(schema.UserTable, goqu.On(schema.TelegramChatTableUserIDCol.Eq(schema.UserTableIDCol))).
		Where(
			schema.TelegramBrandTableItemIDCol.In(brandIDs),
			schema.TelegramBrandTableInboxCol.IsTrue(),
			schema.UserTableDeletedCol.IsFalse(),
		)
	if ownerID.Valid {
		sqSelect = sqSelect.Where(schema.UserTableIDCol.Neq(ownerID.Int64))
	}

	return sqSelect
}

func (s *Service) notifyChats(ctx context.Context, fromID, userID int64, text string, messageID int64) error {
	fromName := "New personal message"

	if fromID > 0 {
		success, err := s.db.Select(schema.UserTableNameCol).
			From(schema.UserTable).
			Where(schema.UserTableIDCol.Eq(fromID)).
			ScanValContext(ctx, &fromName)
		if err != nil {
			return fmt.Errorf("telegram.NotifyMessage: scan result: %w", err)
		}

		if !success {
			return sql.ErrNoRows
		}
	}

	var chatsWithLanguage []notificationChat

	chats := s.db.Select(schema.TelegramChatTableChatIDCol, schema.UserTableLanguageCol).
		From(schema.TelegramChatTable).
		Join(schema.UserTable, goqu.On(schema.TelegramChatTableUserIDCol.Eq(schema.UserTableIDCol))).
		Where(
			schema.TelegramChatTableChatIDCol.Gt(0), schema.TelegramChatTableUserIDCol.Eq(userID),
			schema.TelegramChatTableMessagesCol.IsTrue(),
		)
	if messageID != 0 {
		delivered := s.db.From(schema.AchievementChatDeliveryTable).Select(schema.AchievementChatDeliveryChat).
			Where(schema.AchievementChatDeliveryMessage.Eq(messageID))
		chats = chats.Where(schema.TelegramChatTableChatIDCol.NotIn(delivered))
	}

	err := chats.ScanStructsContext(ctx, &chatsWithLanguage)
	if err != nil {
		return fmt.Errorf("telegram.NotifyMessage: scan rows: %w", err)
	}

	// Allow unrelated chats to make progress while a Telegram request times out.

	var workers errgroup.Group
	workers.SetLimit(parallelChats)

	var (
		retryMu     sync.Mutex
		latestRetry *jobqueue.RetryAfterError
	)

	for _, chat := range chatsWithLanguage {
		chatID := chat.ID

		workers.Go(func() error {
			body, err := s.messageBody(chat.Language, fromName, text, fromID == 0)
			if err != nil {
				return err
			}

			if err := s.sendMessage(
				ctx,
				body,
				chatID,
			); err != nil {
				if delay, ok := errors.AsType[*jobqueue.RetryAfterError](err); ok {
					retryMu.Lock()
					if latestRetry == nil || latestRetry.Until.Before(delay.Until) {
						latestRetry = delay
					}
					retryMu.Unlock()
				}

				return err
			}

			if messageID == 0 {
				return nil
			}

			checkpoint, cancel := context.WithTimeout(context.WithoutCancel(ctx), telegramTimeout)
			defer cancel()

			_, err = s.db.Insert(schema.AchievementChatDeliveryTable).
				Cols(schema.AchievementChatDeliveryMessage.GetCol(), schema.AchievementChatDeliveryChat.GetCol()).
				Vals(goqu.Vals{messageID, chatID}).OnConflict(goqu.DoNothing()).Executor().ExecContext(checkpoint)

			return errutil.Wrap(err, "record achievement chat delivery")
		})
	}

	err = workers.Wait()

	if latestRetry != nil {
		return latestRetry
	}

	return errutil.Wrap(err, "notify Telegram chats")
}

func (s *Service) messageBody(language, fromName, text string, system bool) (string, error) {
	uri, err := s.chatURI(language)
	if err != nil {
		return "", err
	}

	uri.Path = "/account/messages"
	if system {
		q := uri.Query()
		q.Set("folder", "system")
		uri.RawQuery = q.Encode()
	}

	return fmt.Sprintf("%s: \n%s\n\n%s", fromName, text, uri.String()), nil
}

func (s *Service) enableMockMode() {
	s.mockModeEnabled = true
}

func (s *Service) getBotAPI(ctx context.Context) (*tgbotapi.BotAPI, error) {
	s.botInitOnce.Do(func() { s.botLock = make(chan struct{}, 1) })

	select {
	case s.botLock <- struct{}{}:
		defer func() { <-s.botLock }()
	case <-ctx.Done():
		return nil, fmt.Errorf("initialize Telegram bot: %w", ctx.Err())
	}

	if s.botAPI == nil {
		bot, err := tgbotapi.NewBotAPIWithClient(
			s.config.AccessToken,
			tgbotapi.APIEndpoint,
			s.clientWithContext(ctx),
		)
		if err != nil {
			return nil, fmt.Errorf("initialize Telegram bot: %w", safeTelegramError(err))
		}

		bot.Client = s.botClient
		s.botAPI = bot
	}

	return s.botAPI, nil
}

func (s *Service) chatURI(language string) (*url.URL, error) {
	if language == "" {
		return &url.URL{Scheme: "https", Host: "wheelsage.org"}, nil
	}

	uri, err := s.hostsManager.URIByLanguage(language)

	return uri, errutil.Wrap(err, "resolve Telegram language")
}

type telegramRequest func(*http.Request) (*http.Response, error)

func (f telegramRequest) Do(req *http.Request) (*http.Response, error) { return f(req) }

func (s *Service) clientWithContext(ctx context.Context) tgbotapi.HTTPClient {
	return telegramRequest(func(req *http.Request) (*http.Response, error) {
		resp, err := s.botClient.Do(req.WithContext(ctx))

		return resp, safeTelegramError(err)
	})
}

func (s *Service) sendMessage(ctx context.Context, text string, chat int64) error {
	err := s.sendToChat(ctx, text, chat)
	if errors.Is(err, errBlockedChat) {
		return s.unsubscribeChat(ctx, chat)
	}

	return err
}

var errBlockedChat = errors.New("telegram chat unavailable")

func (s *Service) sendToChat(ctx context.Context, text string, chat int64) error {
	bot, err := s.getBotAPI(ctx)
	if err != nil {
		return err
	}

	if chat == 0 {
		return errChatIDNotProvide
	}

	mc := tgbotapi.NewMessage(chat, text)

	// Bind only this send to the caller's deadline. Other goroutines share bot.
	sender := *bot
	sender.Client = s.clientWithContext(ctx)

	_, err = sender.Send(mc)

	var apiErr *tgbotapi.Error
	if errors.As(err, &apiErr) && apiErr.Code == http.StatusForbidden &&
		(strings.Contains(apiErr.Message, "deactivated") || strings.Contains(apiErr.Message, "blocked")) {
		return errBlockedChat
	}

	return errutil.Wrap(safeTelegramError(err), "telegram.sendMessage: Send")
}

var (
	errTelegramRequest  = errors.New("telegram request failed")
	errTelegramRejected = errors.New("telegram request rejected")
)

// The SDK's transport errors include the request URL, which contains the bot token.
func safeTelegramError(err error) error {
	var apiErr *tgbotapi.Error
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	case errors.As(err, &apiErr):
		if apiErr.Code == http.StatusTooManyRequests && apiErr.RetryAfter > 0 {
			return &jobqueue.RetryAfterError{Until: time.Now().Add(time.Duration(apiErr.RetryAfter) * time.Second)}
		}

		if apiErr.Code >= 400 && apiErr.Code < 500 && apiErr.Code != http.StatusTooManyRequests {
			return fmt.Errorf("%w (API code %d)", errTelegramRejected, apiErr.Code)
		}

		return fmt.Errorf("%w (API code %d)", errTelegramRequest, apiErr.Code)
	default:
		return errTelegramRequest
	}
}

func (s *Service) unsubscribeChat(ctx context.Context, chatID int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin Telegram unsubscribe: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := unsubscribeChatTx(ctx, tx, chatID); err != nil {
		return err
	}

	return errutil.Wrap(tx.Commit(), "commit Telegram unsubscribe")
}

func unsubscribeChatTx(ctx context.Context, tx *goqu.TxDatabase, chatID int64) error {
	_, err := tx.Delete(schema.TelegramBrandTable).
		Where(schema.TelegramBrandTableChatIDCol.Eq(chatID)).
		Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("telegram.unsubscribeChat: execute statement: %w", err)
	}

	_, err = tx.Delete(schema.TelegramChatTable).
		Where(schema.TelegramChatTableChatIDCol.Eq(chatID)).
		Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("delete Telegram chat: %w", err)
	}

	return nil
}

func (s *Service) replyWithMessage(ctx context.Context, update *tgbotapi.Update, text string) error {
	if s.mockModeEnabled {
		logging.Debugf("Mock reply: `%s`", text)

		return nil
	}

	bot, err := s.getBotAPI(ctx)
	if err != nil {
		return err
	}

	sender := *bot
	sender.Client = s.clientWithContext(ctx)
	_, err = sender.Send(tgbotapi.MessageConfig{
		ChatID:                update.Message.Chat.ID,
		Text:                  text,
		DisableWebPagePreview: false,
	})

	return errutil.Wrap(safeTelegramError(err), "telegram.replyWithMessage: Send")
}

func (s *Service) handleInboxCommand(ctx context.Context, update *tgbotapi.Update) error {
	if update.Message == nil {
		return errUpdateMessageMissing
	}

	if update.Message.Chat == nil {
		return errUpdateMessageChatMissing
	}

	chatID := update.Message.Chat.ID
	args := strings.TrimSpace(update.Message.CommandArguments())
	cmd := update.Message.Command()

	var exists bool

	success, err := s.db.Select(goqu.V(true)).
		From(schema.TelegramChatTable).
		Join(schema.UserTable, goqu.On(schema.TelegramChatTableUserIDCol.Eq(schema.UserTableIDCol))).
		Where(
			schema.UserTableDeletedCol.IsFalse(),
			schema.TelegramChatTableChatIDCol.Eq(chatID),
		).ScanValContext(ctx, &exists)
	if err != nil {
		return fmt.Errorf("telegram.handleInboxCommand: scan result: %w", err)
	}

	if !success || !exists {
		return s.replyWithMessage(ctx,
			update,
			fmt.Sprintf(
				"You need to identify your account with /%s command to use that service",
				commandMe,
			),
		)
	}

	if len(args) == 0 {
		return s.replyWithMessage(ctx,
			update,
			fmt.Sprintf("Please, type brand name. For Example /%s BMW", cmd),
		)
	}

	brandRow, err := s.itemRepository.Item(ctx, &query.ItemListOptions{
		TypeID: []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDBrand},
		Name:   args,
	}, &items.ItemFields{NameOnly: true})
	if errors.Is(err, items.ErrItemNotFound) {
		return s.replyWithMessage(ctx, update, fmt.Sprintf(`Brand "%s" not found`, args))
	}

	if err != nil {
		return fmt.Errorf("telegram.handleInboxCommand: Item: %w", err)
	}

	return s.changeBrandSubscription(ctx, update, brandRow.ID, brandRow.NameOnly, schema.TelegramBrandTableInboxColName)
}

func (s *Service) handleNewCommand(ctx context.Context, update *tgbotapi.Update) error {
	if update.Message == nil {
		return errUpdateMessageMissing
	}

	if update.Message.Chat == nil {
		return errUpdateMessageChatMissing
	}

	args := strings.TrimSpace(update.Message.CommandArguments())
	cmd := update.Message.Command()

	if len(args) == 0 {
		return s.replyWithMessage(ctx,
			update,
			fmt.Sprintf("Please, type brand name. For Example /%s BMW", cmd),
		)
	}

	brandRow, err := s.itemRepository.Item(ctx, &query.ItemListOptions{
		TypeID: []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDBrand},
		Name:   args,
	}, &items.ItemFields{NameOnly: true})
	if err != nil {
		if errors.Is(err, items.ErrItemNotFound) {
			return s.replyWithMessage(ctx, update, fmt.Sprintf(`Brand "%s" not found`, args))
		}

		return fmt.Errorf("telegram.handleNewCommand: Item: %w", err)
	}

	return s.changeBrandSubscription(ctx, update, brandRow.ID, brandRow.NameOnly, schema.TelegramBrandTableNewColName)
}

func (s *Service) handleMessagesCommand(ctx context.Context, update *tgbotapi.Update) error {
	if update.Message == nil {
		return errUpdateMessageMissing
	}

	if update.Message.Chat == nil {
		return errUpdateMessageChatMissing
	}

	chatID := update.Message.Chat.ID

	if chatID < 0 {
		return s.replyWithMessage(ctx, update, "Use /messages in a private chat with the bot.")
	}

	var enabled bool

	activeUsers := s.db.From(schema.UserTable).Select(schema.UserTableIDCol).Where(schema.UserTableDeletedCol.IsFalse())
	chat := goqu.And(schema.TelegramChatTableChatIDCol.Eq(chatID), schema.TelegramChatTableUserIDCol.In(activeUsers))

	var (
		found bool
		err   error
	)

	switch arg := strings.ToLower(strings.TrimSpace(update.Message.CommandArguments())); arg {
	case "":
		found, err = s.db.From(schema.TelegramChatTable).
			Select(schema.TelegramChatTableMessagesCol).
			Where(chat).
			ScanValContext(ctx, &enabled)
	case "on", "off":
		found, err = s.db.Update(schema.TelegramChatTable).
			Set(goqu.Record{
				schema.TelegramChatTableMessagesColName:  arg == "on",
				schema.TelegramChatMessagesCommandIDName: update.Message.MessageID,
			}).
			Where(goqu.Or(
				schema.TelegramChatMessagesCommandID.IsNull(),
				schema.TelegramChatMessagesCommandID.Lt(update.Message.MessageID),
			)).
			Where(chat).
			Returning(schema.TelegramChatTableMessagesCol).
			Executor().
			ScanValContext(ctx, &enabled)
		if err == nil && !found {
			found, err = s.db.From(schema.TelegramChatTable).
				Select(schema.TelegramChatTableMessagesCol).
				Where(chat).
				ScanValContext(ctx, &enabled)
		}
	default:
		return s.replyWithMessage(ctx, update, "Use /messages on or /messages off.")
	}

	if err != nil {
		return fmt.Errorf("read or update message subscription: %w", err)
	}

	if !found {
		return s.replyWithMessage(ctx,
			update,
			fmt.Sprintf("You need to identify your account with /%s command to use that service", commandMe),
		)
	}

	cmd := update.Message.Command()

	if enabled {
		return s.replyWithMessage(ctx,
			update,
			fmt.Sprintf(
				"Subscription to new personal messages is enabled. Send `/%s off` to disable",
				cmd,
			),
		)
	}

	return s.replyWithMessage(ctx,
		update,
		fmt.Sprintf(
			"Subscription to new personal messages is disabled. Send `/%s on` to enable",
			cmd,
		),
	)
}

func (s *Service) handleStartCommand(ctx context.Context, update *tgbotapi.Update) error {
	return s.replyWithMessage(ctx,
		update,
		"Hello! Welcome to our bot, Here are our available commands:"+
			fmt.Sprintf(commandHelpFormat, commandStart, commandStartDescription)+
			fmt.Sprintf(commandHelpFormat, commandMe, commandMeDescription)+
			fmt.Sprintf(commandHelpFormat, commandMessages, commandMessagesDescription)+
			fmt.Sprintf(commandHelpFormat, commandNew, commandNewDescription)+
			fmt.Sprintf(commandHelpFormat, commandInbox, commandInboxDescription),
	)
}

func (s *Service) handleMeCommand(ctx context.Context, update *tgbotapi.Update) error {
	if update.Message == nil {
		return errUpdateMessageMissing
	}

	if update.Message.Chat == nil {
		return errUpdateMessageChatMissing
	}

	args := spacesRegExp.Split(strings.TrimSpace(update.Message.CommandArguments()), -1)
	if args[0] == "" {
		args = []string{}
	}

	cmd := update.Message.Command()
	chatID := update.Message.Chat.ID

	if len(args) == 0 {
		var telegramChatRow schema.TelegramChatRow

		telegramChatRowFound, err := s.db.Select(
			schema.TelegramChatTableChatIDCol,
			schema.TelegramChatTableUserIDCol,
		).
			From(schema.TelegramChatTable).
			Where(schema.TelegramChatTableChatIDCol.Eq(chatID)).
			ScanStructContext(ctx, &telegramChatRow)
		if err != nil {
			return fmt.Errorf("telegram.handleMeCommand: scan result: %w", err)
		}

		return s.replyWithIdentity(ctx, update, cmd, telegramChatRow, telegramChatRowFound)
	}

	userID, err := strconv.ParseInt(args[0], 10, 64)
	if err != nil {
		return s.replyWithMessage(ctx, update, err.Error())
	}

	if userID <= 0 {
		return s.replyWithMessage(ctx, update, "Invalid account ID")
	}

	reply, err := s.identityUpdate(ctx, update.UpdateID, chatID, userID, args[1:])
	if err != nil {
		return err
	}

	return s.replyWithMessage(ctx, update, reply)
}

func (s *Service) identityUpdate(
	ctx context.Context,
	updateID int,
	chatID, userID int64,
	args []string,
) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("begin Telegram identification: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	table := schema.TelegramIdentityUpdateTable

	var reply string

	fresh, err := tx.Insert(table).
		Cols(schema.TelegramIdentityUpdateID.GetCol(), schema.TelegramIdentityUpdateChat.GetCol()).
		Vals(goqu.Vals{updateID, chatID}).
		OnConflict(goqu.DoNothing()).
		Returning(schema.TelegramIdentityUpdateReply).
		Executor().
		ScanValContext(ctx, &reply)
	if err != nil {
		return "", fmt.Errorf("claim identity update: %w", err)
	}

	receipt := goqu.And(schema.TelegramIdentityUpdateID.Eq(updateID), schema.TelegramIdentityUpdateChat.Eq(chatID))
	if !fresh {
		found, err := tx.From(table).
			Select(schema.TelegramIdentityUpdateReply).
			Where(receipt).
			ScanValContext(ctx, &reply)
		if err != nil {
			return "", fmt.Errorf("read identity reply: %w", err)
		}

		if !found {
			return "", sql.ErrNoRows
		}

		return reply, nil
	}

	reply, notify, err := s.identify(ctx, tx, chatID, userID, args)
	if err != nil {
		return "", err
	}

	_, err = tx.Update(table).Set(goqu.Record{schema.TelegramIdentityUpdateReplyName: reply}).Where(receipt).
		Executor().ExecContext(ctx)
	if err != nil {
		return "", fmt.Errorf("record identity reply: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("commit Telegram identification: %w", err)
	}

	if notify != nil {
		notify()
	}

	return reply, nil
}

func (s *Service) identify(
	ctx context.Context,
	tx *goqu.TxDatabase,
	chatID, userID int64,
	args []string,
) (string, func(), error) {
	var name string

	found, err := tx.From(schema.UserTable).Select(schema.UserTableNameCol).
		Where(schema.UserTableIDCol.Eq(userID), schema.UserTableDeletedCol.IsFalse()).
		ForShare(goqu.Wait).ScanValContext(ctx, &name)
	if err != nil {
		return "", nil, fmt.Errorf("read Telegram account: %w", err)
	}

	if !found {
		return fmt.Sprintf(`User "%d" not found`, userID), nil, nil
	}

	if len(args) == 0 {
		notify, err := s.requestIdentification(ctx, tx, chatID, userID)

		return "Check your personal messages / system notifications", notify, err
	}

	matched, err := confirmIdentity(ctx, tx, chatID, userID, args[0])
	if err != nil {
		return "", nil, err
	}

	if !matched {
		return fmt.Sprintf("Token not matched. Try again with `/%s %d`", commandMe, userID), nil, nil
	}

	return fmt.Sprintf("Complete. Nice to see you, `%s`", name), nil, nil
}

func confirmIdentity(ctx context.Context, tx *goqu.TxDatabase, chatID, userID int64, token string) (bool, error) {
	var active int64

	found, err := tx.Update(schema.TelegramChatTable).Set(goqu.Record{
		schema.TelegramChatTableTokenColName: nil, schema.TelegramChatPendingUserColName: nil,
		schema.TelegramChatExpiresColName: nil, schema.TelegramChatTableUserIDColName: userID,
	}).Where(schema.TelegramChatTableChatIDCol.Eq(chatID), schema.TelegramChatPendingUserCol.Eq(userID),
		schema.TelegramChatTableTokenCol.Eq(strings.ToLower(token)), schema.TelegramChatExpiresCol.Gt(schema.Now())).
		Returning(schema.TelegramChatTableUserIDCol).Executor().ScanValContext(ctx, &active)
	if err != nil {
		return false, fmt.Errorf("confirm Telegram identity: %w", err)
	}

	return found, nil
}

func (s *Service) handleUpdate(ctx context.Context, update *tgbotapi.Update) error {
	switch update.Message.Command() {
	case commandMe:
		return s.handleMeCommand(ctx, update)
	case commandStart:
		return s.handleStartCommand(ctx, update)
	case commandMessages:
		return s.handleMessagesCommand(ctx, update)
	case commandNew:
		return s.handleNewCommand(ctx, update)
	case commandInbox:
		return s.handleInboxCommand(ctx, update)
	}

	return nil
}

func (s *Service) requestIdentification(
	ctx context.Context,
	tx *goqu.TxDatabase,
	chatID, userID int64,
) (func(), error) {
	token := GenerateSecureToken(tokenLength)
	if token == "" {
		return nil, errTokenGeneration
	}

	_, err := tx.Insert(schema.TelegramChatTable).
		Rows(goqu.Record{
			schema.TelegramChatTableTokenColName:  token,
			schema.TelegramChatPendingUserColName: userID,
			schema.TelegramChatExpiresColName:     goqu.L("CURRENT_TIMESTAMP + INTERVAL '15 minutes'"),
			schema.TelegramChatTableChatIDColName: chatID,
		}).
		OnConflict(goqu.DoUpdate(
			schema.TelegramChatTableChatIDColName,
			goqu.Record{
				schema.TelegramChatTableTokenColName:  schema.Excluded(schema.TelegramChatTableTokenColName),
				schema.TelegramChatPendingUserColName: schema.Excluded(schema.TelegramChatPendingUserColName),
				schema.TelegramChatExpiresColName:     schema.Excluded(schema.TelegramChatExpiresColName),
			},
		)).
		Executor().ExecContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("save identification token: %w", err)
	}

	notify, err := s.messagingRepository.StoreSystemMessageTx(ctx, tx, userID, fmt.Sprintf(
		"To complete identifications type `/%s %d %s` to @autowp_bot", commandMe, userID, token))

	return notify, errutil.Wrap(err, "store identification message")
}

func (s *Service) replyWithIdentity(
	ctx context.Context,
	update *tgbotapi.Update,
	cmd string,
	telegramChatRow schema.TelegramChatRow,
	telegramChatRowFound bool,
) error {
	if !telegramChatRowFound || !telegramChatRow.UserID.Valid {
		return s.replyWithMessage(ctx, update, fmt.Sprintf(
			`Use this command to identify you as autowp.ru user.\n`+
				`For example type "/%s 12345" to identify you as user number 12345`,
			cmd,
		))
	}

	if telegramChatRow.UserID.Int64 > 0 {
		userRow, err := s.userRepository.User(
			ctx,
			&query.UserListOptions{ID: telegramChatRow.UserID.Int64},
			users.UserFields{},
			users.OrderByNone,
		)
		if err != nil {
			return fmt.Errorf("load Telegram user: %w", err)
		}

		return s.replyWithMessage(ctx, update, "You identified as "+userRow.Name)
	}

	return nil
}
