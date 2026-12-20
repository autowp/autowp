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
	"github.com/autowp/goautowp/internal/frontend"
	"github.com/autowp/goautowp/internal/hosts"
	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/messaging"
	"github.com/autowp/goautowp/internal/pictures"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/users"
	"github.com/doug-martin/goqu/v9"
	"github.com/gin-gonic/gin"
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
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
	botMu               sync.Mutex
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

	var chatIDs []int64

	err := s.db.Select(schema.TelegramChatTableChatIDCol).
		From(schema.TelegramChatTable).
		Where(
			schema.TelegramChatTableUserIDCol.Eq(userID),
			schema.TelegramChatTableMessagesCol.IsTrue(),
		).
		ScanValsContext(ctx, &chatIDs)
	if err != nil {
		return fmt.Errorf("telegram.NotifyMessage: scan rows: %w", err)
	}

	for _, chatID := range chatIDs {
		uri, err := s.getURIByChatID(ctx, chatID)
		if err != nil {
			return err
		}

		uri.Path = "/account/messages"

		if fromID <= 0 {
			q := uri.Query()
			q.Add("folder", "system")
			uri.RawQuery = q.Encode()
		}

		telegramMessage := fmt.Sprintf(
			"%s: \n%s\n\n%s",
			fromName,
			text,
			uri.String(),
		)

		err = s.sendMessage(ctx, telegramMessage, chatID)
		if err != nil {
			return err
		}
	}

	return nil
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

	var chatIDs []int64

	err = s.db.Select(schema.TelegramBrandTableChatIDCol).From(schema.TelegramBrandTable).Where(
		schema.TelegramBrandTableItemIDCol.In(itemIDsSelect),
		schema.TelegramBrandTableNewCol.IsTrue(),
		schema.TelegramBrandTableChatIDCol.NotIn(
			s.db.Select(schema.TelegramChatTableChatIDCol).
				From(schema.TelegramChatTable).
				Join(schema.PictureTable, goqu.On(schema.TelegramChatTableUserIDCol.Eq(schema.PictureTableOwnerIDCol))).
				Where(schema.PictureTableIDCol.Eq(picture.ID)),
		),
		schema.TelegramBrandTableChatIDCol.IsNotNull(),
	).ScanValsContext(ctx, &chatIDs)
	if err != nil {
		return fmt.Errorf("telegram.NotifyPicture: scan rows: %w", err)
	}

	ctx = context.WithoutCancel(ctx)

	for _, chatID := range chatIDs {
		uri, err := s.getURIByChatID(ctx, chatID)
		if err != nil {
			return err
		}

		err = s.sendMessage(ctx, frontend.PictureURL(uri, picture.Identity), chatID)
		if err != nil {
			return err
		}
	}

	return nil
}

func (s *Service) WebhookInfo() error {
	bot, err := s.getBotAPI()
	if err != nil {
		return err
	}

	wh, err := bot.GetWebhookInfo()
	if err != nil {
		return fmt.Errorf("telegram.WebhookInfo: GetWebhookInfo: %w", err)
	}

	logging.Info("URL: " + wh.URL)
	logging.Info("LastErrorMessage: " + wh.LastErrorMessage)
	logging.Infof("LastErrorDate: %d", wh.LastErrorDate)
	logging.Info("IPAddress: " + wh.IPAddress)
	logging.Infof("AllowedUpdates: %v", wh.AllowedUpdates)
	logging.Infof("HasCustomCertificate: %v", wh.HasCustomCertificate)
	logging.Infof("PendingUpdateCount: %d", wh.PendingUpdateCount)
	logging.Infof("MaxConnections: %d", wh.MaxConnections)

	return nil
}

func (s *Service) RegisterWebhook() error {
	bot, err := s.getBotAPI()
	if err != nil {
		return err
	}

	wh, err := tgbotapi.NewWebhook(s.config.WebHook)
	if err != nil {
		return fmt.Errorf("telegram.RegisterWebhook: NewWebhook: %w", err)
	}

	res, err := bot.Request(wh)
	if err != nil {
		return fmt.Errorf("telegram.RegisterWebhook: Request: %w", err)
	}

	if res.Ok {
		logging.Infof("Webhook successfully registered: %s", res.Description)
	} else {
		logging.Errorf("Failed to register webhook: %d: %s", res.ErrorCode, res.Description)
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

		bot, err := s.getBotAPI()
		if err != nil {
			ctx.String(http.StatusInternalServerError, err.Error())

			return
		}

		update, err := bot.HandleUpdate(ctx.Request)
		if err != nil {
			ctx.String(http.StatusBadRequest, err.Error())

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

		err = s.handleUpdate(ctx, update)
		if err != nil {
			logging.Errorf("telegram webhook error: %s", err.Error())
			ctx.String(http.StatusInternalServerError, err.Error())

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

		var chatIDs []int64

		sqSelect := s.db.Select(schema.TelegramBrandTableChatIDCol).
			From(schema.TelegramBrandTable).
			Join(schema.TelegramChatTable, goqu.On(schema.TelegramBrandTableChatIDCol.Eq(schema.TelegramChatTableChatIDCol))).
			Join(schema.UserTable, goqu.On(schema.TelegramChatTableUserIDCol.Eq(schema.UserTableIDCol))).
			Where(
				schema.TelegramBrandTableItemIDCol.In(brandIDs),
				schema.TelegramBrandTableInboxCol.IsTrue(),
				schema.UserTableDeletedCol.IsFalse(),
			)
		if picture.OwnerID.Valid {
			sqSelect = sqSelect.Where(schema.UserTableIDCol.Neq(picture.OwnerID.Int64))
		}

		err = sqSelect.ScanValsContext(ctx, &chatIDs)
		if err != nil {
			return fmt.Errorf("telegram.NotifyInbox: scan rows: %w", err)
		}

		for _, chatID := range chatIDs {
			uri, err := s.getURIByChatID(ctx, chatID)
			if err != nil {
				return err
			}

			err = s.sendMessage(ctx, frontend.PictureURL(uri, picture.Identity), chatID)
			if err != nil {
				return err
			}
		}
	}

	return nil
}

func (s *Service) enableMockMode() {
	s.mockModeEnabled = true
}

func (s *Service) getBotAPI() (*tgbotapi.BotAPI, error) {
	s.botMu.Lock()
	defer s.botMu.Unlock()

	if s.botAPI == nil {
		bot, err := tgbotapi.NewBotAPIWithClient(s.config.AccessToken, tgbotapi.APIEndpoint, s.botClient)
		if err != nil {
			return nil, fmt.Errorf("NewBotAPI(): %w", err)
		}

		s.botAPI = bot
	}

	return s.botAPI, nil
}

func (s *Service) getURIByChatID(ctx context.Context, chatID int64) (*url.URL, error) {
	if chatID > 0 {
		language := ""

		success, err := s.db.Select(schema.UserTableLanguageCol).
			From(schema.UserTable).
			Join(schema.TelegramChatTable, goqu.On(schema.UserTableIDCol.Eq(schema.TelegramChatTableUserIDCol))).
			Where(schema.TelegramChatTableChatIDCol.Eq(chatID)).
			ScanValContext(ctx, &language)
		if err != nil {
			return nil, fmt.Errorf("telegram.getURIByChatID: scan result: %w", err)
		}

		if success && len(language) > 0 {
			result, err := s.hostsManager.URIByLanguage(language)

			return result, errutil.Wrap(err, "telegram.getURIByChatID: URIByLanguage")
		}
	}

	result, err := url.Parse("https://wheelsage.org")

	return result, errutil.Wrap(err, "telegram.getURIByChatID: Parse")
}

type telegramRequest func(*http.Request) (*http.Response, error)

func (f telegramRequest) Do(req *http.Request) (*http.Response, error) { return f(req) }

func (s *Service) sendMessage(ctx context.Context, text string, chat int64) error {
	bot, err := s.getBotAPI()
	if err != nil {
		return err
	}

	if chat <= 0 {
		return errChatIDNotProvide
	}

	mc := tgbotapi.NewMessage(chat, text)

	// Bind only this send to the caller's deadline. Other goroutines share bot.
	sender := *bot
	sender.Client = telegramRequest(func(req *http.Request) (*http.Response, error) {
		response, err := bot.Client.Do(req.WithContext(ctx))

		return response, errutil.Wrap(err, "send Telegram request")
	})

	_, err = sender.Send(mc)
	if err != nil {
		if strings.Contains(err.Error(), "deactivated") {
			return s.unsubscribeChat(ctx, chat)
		}

		if strings.Contains(err.Error(), "blocked") {
			return s.unsubscribeChat(ctx, chat)
		}
	}

	return errutil.Wrap(err, "telegram.sendMessage: Send")
}

func (s *Service) unsubscribeChat(ctx context.Context, chatID int64) error {
	_, err := s.db.Delete(schema.TelegramBrandTable).
		Where(schema.TelegramBrandTableChatIDCol.Eq(chatID)).
		Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("telegram.unsubscribeChat: execute statement: %w", err)
	}

	_, err = s.db.Delete(schema.TelegramChatTable).
		Where(schema.TelegramChatTableChatIDCol.Eq(chatID)).
		Executor().ExecContext(ctx)

	return errutil.Wrap(err, "telegram.unsubscribeChat: execute statement")
}

func (s *Service) replyWithMessage(update *tgbotapi.Update, text string) error {
	if s.mockModeEnabled {
		logging.Debugf("Mock reply: `%s`", text)

		return nil
	}

	bot, err := s.getBotAPI()
	if err != nil {
		return err
	}

	_, err = bot.Send(tgbotapi.MessageConfig{
		ChatID:                update.Message.Chat.ID,
		Text:                  text,
		DisableWebPagePreview: false,
	})

	return errutil.Wrap(err, "telegram.replyWithMessage: Send")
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
		return s.replyWithMessage(
			update,
			fmt.Sprintf(
				"You need to identify your account with /%s command to use that service",
				commandMe,
			),
		)
	}

	if len(args) == 0 {
		return s.replyWithMessage(
			update,
			fmt.Sprintf("Please, type brand name. For Example /%s BMW", cmd),
		)
	}

	brandRow, err := s.itemRepository.Item(ctx, &query.ItemListOptions{
		TypeID: []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDBrand},
		Name:   args,
	}, &items.ItemFields{NameOnly: true})
	if errors.Is(err, items.ErrItemNotFound) {
		return s.replyWithMessage(update, fmt.Sprintf(`Brand "%s" not found`, args))
	}

	if err != nil {
		return fmt.Errorf("telegram.handleInboxCommand: Item: %w", err)
	}

	var telegramBrandRow schema.TelegramBrandRow

	success, err = s.db.Select(schema.TelegramBrandTableInboxCol).
		From(schema.TelegramBrandTable).
		Where(
			schema.TelegramBrandTableItemIDCol.Eq(brandRow.ID),
			schema.TelegramBrandTableChatIDCol.Eq(chatID),
		).
		ScanStructContext(ctx, &telegramBrandRow)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("telegram.handleInboxCommand: scan result: %w", err)
	}

	ctx = context.WithoutCancel(ctx)

	if success && telegramBrandRow.Inbox {
		_, err = s.db.Update(schema.TelegramBrandTable).Set(goqu.Record{
			schema.TelegramBrandTableInboxColName: false,
		}).Where(
			schema.TelegramBrandTableItemIDCol.Eq(brandRow.ID),
			schema.TelegramBrandTableChatIDCol.Eq(chatID),
		).Executor().ExecContext(ctx)
		if err != nil {
			return fmt.Errorf("telegram.handleInboxCommand: execute statement: %w", err)
		}

		return s.replyWithMessage(
			update,
			fmt.Sprintf("Successful unsubscribed from `%s`", brandRow.NameOnly),
		)
	}

	_, err = s.db.Insert(schema.TelegramBrandTable).
		Rows(goqu.Record{
			schema.TelegramBrandTableInboxColName:  true,
			schema.TelegramBrandTableItemIDColName: brandRow.ID,
			schema.TelegramBrandTableChatIDColName: chatID,
		}).
		OnConflict(goqu.DoUpdate(
			schema.TelegramBrandTableItemIDColName+","+schema.TelegramBrandTableChatIDColName,
			goqu.Record{
				schema.TelegramBrandTableInboxColName: schema.Excluded(schema.TelegramBrandTableInboxColName),
			},
		)).
		Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("telegram.handleInboxCommand: execute statement: %w", err)
	}

	return s.replyWithMessage(
		update,
		fmt.Sprintf("Successful subscribed to `%s`", brandRow.NameOnly),
	)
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
	chatID := update.Message.Chat.ID

	if len(args) == 0 {
		return s.replyWithMessage(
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
			return s.replyWithMessage(update, fmt.Sprintf(`Brand "%s" not found`, args))
		}

		return fmt.Errorf("telegram.handleNewCommand: Item: %w", err)
	}

	var telegramBrandRow schema.TelegramBrandRow

	success, err := s.db.Select(schema.TelegramBrandTableNewCol).
		From(schema.TelegramBrandTable).
		Where(
			schema.TelegramBrandTableItemIDCol.Eq(brandRow.ID),
			schema.TelegramBrandTableChatIDCol.Eq(chatID),
		).
		ScanStructContext(ctx, &telegramBrandRow)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("telegram.handleNewCommand: scan result: %w", err)
	}

	ctx = context.WithoutCancel(ctx)

	if success && telegramBrandRow.New {
		_, err = s.db.Update(schema.TelegramBrandTable).Set(goqu.Record{
			schema.TelegramBrandTableNewColName: false,
		}).Where(
			schema.TelegramBrandTableItemIDCol.Eq(brandRow.ID),
			schema.TelegramBrandTableChatIDCol.Eq(chatID),
		).Executor().ExecContext(ctx)
		if err != nil {
			return fmt.Errorf("telegram.handleNewCommand: execute statement: %w", err)
		}

		return s.replyWithMessage(
			update,
			fmt.Sprintf("Successful unsubscribed from `%s`", brandRow.NameOnly),
		)
	}

	_, err = s.db.Insert(schema.TelegramBrandTable).
		Rows(goqu.Record{
			schema.TelegramBrandTableNewColName:    true,
			schema.TelegramBrandTableItemIDColName: brandRow.ID,
			schema.TelegramBrandTableChatIDColName: chatID,
		}).
		OnConflict(goqu.DoUpdate(
			schema.TelegramBrandTableItemIDColName+","+schema.TelegramBrandTableChatIDColName,
			goqu.Record{
				schema.TelegramBrandTableNewColName: schema.Excluded(schema.TelegramBrandTableNewColName),
			},
		)).
		Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("telegram.handleNewCommand: execute statement: %w", err)
	}

	return s.replyWithMessage(
		update,
		fmt.Sprintf("Successful subscribed to `%s`", brandRow.NameOnly),
	)
}

func (s *Service) handleMessagesCommand(ctx context.Context, update *tgbotapi.Update) error {
	if update.Message == nil {
		return errUpdateMessageMissing
	}

	if update.Message.Chat == nil {
		return errUpdateMessageChatMissing
	}

	chatID := update.Message.Chat.ID

	var exists bool

	success, err := s.db.Select(goqu.V(true)).
		From(schema.TelegramChatTable).
		Join(schema.UserTable, goqu.On(schema.TelegramChatTableUserIDCol.Eq(schema.UserTableIDCol))).
		Where(
			schema.UserTableDeletedCol.IsFalse(),
			schema.TelegramChatTableChatIDCol.Eq(chatID),
		).ScanValContext(ctx, &exists)
	if err != nil {
		return fmt.Errorf("telegram.handleMessagesCommand: scan result: %w", err)
	}

	if !success || !exists {
		return s.replyWithMessage(
			update,
			fmt.Sprintf(
				"You need to identify your account with /%s command to use that service",
				commandMe,
			),
		)
	}

	value := update.Message.CommandArguments() == "on"
	ctx = context.WithoutCancel(ctx)

	_, err = s.db.Update(schema.TelegramChatTable).
		Set(goqu.Record{
			schema.TelegramChatTableMessagesColName: value,
		}).
		Where(schema.TelegramChatTableChatIDCol.Eq(chatID)).
		Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("telegram.handleMessagesCommand: execute statement: %w", err)
	}

	cmd := update.Message.Command()

	if value {
		return s.replyWithMessage(
			update,
			fmt.Sprintf(
				"Subscription to new personal messages is enabled. Send `/%s off` to disable",
				cmd,
			),
		)
	}

	return s.replyWithMessage(
		update,
		fmt.Sprintf(
			"Subscription to new personal messages is disabled. Send `/%s on` to enable",
			cmd,
		),
	)
}

func (s *Service) handleStartCommand(update *tgbotapi.Update) error {
	return s.replyWithMessage(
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

	var telegramChatRow schema.TelegramChatRow

	telegramChatRowFound, err := s.db.Select(
		schema.TelegramChatTableChatIDCol,
		schema.TelegramChatTableUserIDCol,
		schema.TelegramChatTableTokenCol,
	).
		From(schema.TelegramChatTable).
		Where(schema.TelegramChatTableChatIDCol.Eq(chatID)).
		ScanStructContext(ctx, &telegramChatRow)
	if err != nil {
		return fmt.Errorf("telegram.handleMeCommand: scan result: %w", err)
	}

	if len(args) == 0 {
		return s.replyWithIdentity(ctx, update, cmd, telegramChatRow, telegramChatRowFound)
	}

	userID, err := strconv.ParseInt(args[0], 10, 64)
	if err != nil {
		return s.replyWithMessage(update, err.Error())
	}

	userRow, err := s.userRepository.User(
		ctx,
		&query.UserListOptions{ID: userID},
		users.UserFields{},
		users.OrderByNone,
	)
	if err != nil {
		if errors.Is(err, users.ErrUserNotFound) {
			return s.replyWithMessage(update, fmt.Sprintf(`User "%s" not found`, args[0]))
		}

		return fmt.Errorf("telegram.handleMeCommand: User: %w", err)
	}

	if len(args) == 1 {
		return s.requestIdentification(ctx, update, cmd, chatID, userRow)
	}

	token := args[1]

	if !telegramChatRowFound || !telegramChatRow.Token.Valid ||
		!strings.EqualFold(telegramChatRow.Token.String, token) {
		return s.replyWithMessage(
			update,
			fmt.Sprintf("Token not matched. Try again with `/%s %d`", cmd, userRow.ID),
		)
	}

	ctx = context.WithoutCancel(ctx)

	_, err = s.db.Update(schema.TelegramChatTable).
		Set(goqu.Record{
			schema.TelegramChatTableTokenColName:  nil,
			schema.TelegramChatTableUserIDColName: userRow.ID,
		}).
		Where(schema.TelegramChatTableChatIDCol.Eq(chatID)).
		Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("telegram.handleMeCommand: execute statement: %w", err)
	}

	return s.replyWithMessage(update, fmt.Sprintf("Complete. Nice to see you, `%s`", userRow.Name))
}

func (s *Service) handleUpdate(ctx context.Context, update *tgbotapi.Update) error {
	switch update.Message.Command() {
	case commandMe:
		return s.handleMeCommand(ctx, update)
	case commandStart:
		return s.handleStartCommand(update)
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
	update *tgbotapi.Update,
	cmd string,
	chatID int64,
	userRow *schema.UsersRow,
) error {
	token := GenerateSecureToken(tokenLength)
	ctx = context.WithoutCancel(ctx)

	_, err := s.db.Insert(schema.TelegramChatTable).
		Rows(goqu.Record{
			schema.TelegramChatTableTokenColName:  token,
			schema.TelegramChatTableChatIDColName: chatID,
		}).
		OnConflict(goqu.DoUpdate(
			schema.TelegramChatTableChatIDColName,
			goqu.Record{
				schema.TelegramChatTableTokenColName: schema.Excluded(schema.TelegramChatTableTokenColName),
			},
		)).
		Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("save identification token: %w", err)
	}

	err = s.messagingRepository.CreateMessage(
		ctx,
		0,
		userRow.ID,
		fmt.Sprintf(
			"To complete identifications type `/%s %d %s` to @autowp_bot",
			cmd,
			userRow.ID,
			token,
		),
	)
	if err != nil {
		return fmt.Errorf("send identification message: %w", err)
	}

	return s.replyWithMessage(update, "Check your personal messages / system notifications")
}

func (s *Service) replyWithIdentity(
	ctx context.Context,
	update *tgbotapi.Update,
	cmd string,
	telegramChatRow schema.TelegramChatRow,
	telegramChatRowFound bool,
) error {
	if !telegramChatRowFound || !telegramChatRow.UserID.Valid {
		return s.replyWithMessage(update, fmt.Sprintf(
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

		return s.replyWithMessage(update, "You identified as "+userRow.Name)
	}

	return nil
}
