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

	chatIDs, err := s.newPictureChats(ctx, picture.ID, itemIDsSelect)
	if err != nil {
		return err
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

		chatIDs, err := s.inboxPictureChats(ctx, picture.OwnerID, brandIDs)
		if err != nil {
			return err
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

func (s *Service) newPictureChats(
	ctx context.Context,
	pictureID int64,
	itemIDsSelect *goqu.SelectDataset,
) ([]int64, error) {
	var chatIDs []int64

	err := s.db.Select(schema.TelegramBrandTableChatIDCol).Distinct().From(schema.TelegramBrandTable).Where(
		schema.TelegramBrandTableItemIDCol.In(itemIDsSelect),
		schema.TelegramBrandTableNewCol.IsTrue(),
		schema.TelegramBrandTableChatIDCol.NotIn(
			s.db.Select(schema.TelegramChatTableChatIDCol).
				From(schema.TelegramChatTable).
				Join(schema.PictureTable, goqu.On(schema.TelegramChatTableUserIDCol.Eq(schema.PictureTableOwnerIDCol))).
				Where(schema.PictureTableIDCol.Eq(pictureID)),
		),
		schema.TelegramBrandTableChatIDCol.IsNotNull(),
	).ScanValsContext(ctx, &chatIDs)

	return chatIDs, errutil.Wrap(err, "select new picture chats")
}

func (s *Service) inboxPictureChats(ctx context.Context, ownerID sql.NullInt64, brandIDs []int64) ([]int64, error) {
	var chatIDs []int64

	sqSelect := s.db.Select(schema.TelegramBrandTableChatIDCol).Distinct().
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

	err := sqSelect.ScanValsContext(ctx, &chatIDs)

	return chatIDs, errutil.Wrap(err, "select inbox picture chats")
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

	var chatIDs []int64

	chats := s.db.Select(schema.TelegramChatTableChatIDCol).From(schema.TelegramChatTable).
		Where(schema.TelegramChatTableUserIDCol.Eq(userID), schema.TelegramChatTableMessagesCol.IsTrue())
	if messageID != 0 {
		delivered := s.db.From(schema.AchievementChatDeliveryTable).Select(schema.AchievementChatDeliveryChat).
			Where(schema.AchievementChatDeliveryMessage.Eq(messageID))
		chats = chats.Where(schema.TelegramChatTableChatIDCol.NotIn(delivered))
	}

	err := chats.ScanValsContext(ctx, &chatIDs)
	if err != nil {
		return fmt.Errorf("telegram.NotifyMessage: scan rows: %w", err)
	}

	// Allow unrelated chats to make progress while a Telegram request times out.
	const parallelChats = 4

	var workers errgroup.Group
	workers.SetLimit(parallelChats)

	for _, chatID := range chatIDs {
		workers.Go(func() error {
			uri, err := s.getURIByChatID(ctx, chatID)
			if err != nil {
				return err
			}

			uri.Path = "/account/messages"
			if fromID == 0 {
				q := uri.Query()
				q.Set("folder", "system")
				uri.RawQuery = q.Encode()
			}

			if err := s.sendMessage(
				ctx,
				fmt.Sprintf("%s: \n%s\n\n%s", fromName, text, uri.String()),
				chatID,
			); err != nil {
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

	return errutil.Wrap(workers.Wait(), "notify Telegram chats")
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
			Set(goqu.Record{schema.TelegramChatTableMessagesColName: arg == "on"}).
			Where(chat).
			Returning(schema.TelegramChatTableMessagesCol).
			Executor().
			ScanValContext(ctx, &enabled)
	default:
		return s.replyWithMessage(update, "Use /messages on or /messages off.")
	}

	if err != nil {
		return fmt.Errorf("read or update message subscription: %w", err)
	}

	if !found {
		return s.replyWithMessage(
			update,
			fmt.Sprintf("You need to identify your account with /%s command to use that service", commandMe),
		)
	}

	cmd := update.Message.Command()

	if enabled {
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
		return s.replyWithMessage(update, err.Error())
	}

	if userID <= 0 {
		return s.replyWithMessage(update, "Invalid account ID")
	}

	notDeleted := false

	userRow, err := s.userRepository.User(
		ctx,
		&query.UserListOptions{ID: userID, Deleted: &notDeleted},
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

	matched, err := s.confirmIdentity(ctx, chatID, userRow.ID, args[1])
	if err != nil {
		return err
	}

	if !matched {
		return s.replyWithMessage(update, fmt.Sprintf("Token not matched. Try again with `/%s %d`", cmd, userRow.ID))
	}

	return s.replyWithMessage(update, fmt.Sprintf("Complete. Nice to see you, `%s`", userRow.Name))
}

func (s *Service) confirmIdentity(ctx context.Context, chatID, userID int64, token string) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin Telegram identification: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var active int64

	found, err := tx.From(schema.UserTable).
		Select(schema.UserTableIDCol).
		Where(schema.UserTableIDCol.Eq(userID), schema.UserTableDeletedCol.IsFalse()).
		ForShare(goqu.Wait).
		ScanValContext(ctx, &active)
	if err != nil {
		return false, fmt.Errorf("check Telegram account: %w", err)
	}

	if !found {
		return false, nil
	}

	found, err = tx.Update(schema.TelegramChatTable).Set(goqu.Record{
		schema.TelegramChatTableTokenColName: nil, schema.TelegramChatPendingUserColName: nil,
		schema.TelegramChatExpiresColName: nil, schema.TelegramChatTableUserIDColName: userID,
	}).Where(schema.TelegramChatTableChatIDCol.Eq(chatID), schema.TelegramChatPendingUserCol.Eq(userID),
		schema.TelegramChatTableTokenCol.Eq(strings.ToLower(token)), schema.TelegramChatExpiresCol.Gt(schema.Now())).
		Returning(schema.TelegramChatTableUserIDCol).Executor().ScanValContext(ctx, &active)
	if err != nil {
		return false, fmt.Errorf("confirm Telegram identity: %w", err)
	}

	return found, errutil.Wrap(tx.Commit(), "commit Telegram identification")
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
	if token == "" {
		return errTokenGeneration
	}

	_, err := s.db.Insert(schema.TelegramChatTable).
		Rows(goqu.Record{
			schema.TelegramChatTableTokenColName:  token,
			schema.TelegramChatPendingUserColName: userRow.ID,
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
