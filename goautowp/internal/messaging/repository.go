package messaging

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/i18nbundle"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/util"
	"github.com/doug-martin/goqu/v9"
	"github.com/nicksnyder/go-i18n/v2/i18n"
)

var (
	ErrSubmissionConflict  = errors.New("request ID already used for a different message")
	ErrParticipantNotFound = errors.New("message participant not found")
	ErrSenderBlocked       = errors.New("the recipient does not accept messages from you")
	errMessageIsEmpty      = errors.New("message is empty")
	errTooLongMessage      = errors.New("too long message")
)

type Options struct {
	AllMessagesLink   bool
	checkInboxReplies bool
	admin             bool
}

const (
	listChangeTimeout = 5 * time.Second
	MaxText           = 2000
	MessagesPerPage   = 20
)

type Repository struct {
	db                  *goqu.Database
	listChangedCallback ListChangedCallback
	reads               chan wsEvent
	i18n                *i18nbundle.I18n
}

type Message struct {
	ID               int64
	AuthorID         *int64
	Text             string
	IsNew            bool
	CanDelete        bool
	Date             time.Time
	CanReply         bool
	DialogCount      int32
	AllMessagesLink  bool
	ToUserID         int64
	DialogWithUserID int64
}

// ListChangedCallback is invoked after a message create/read/delete/clear commits, naming the
// users whose message list just changed (for a live-reload notification, not for
// delivering message content).
type ListChangedCallback func(ctx context.Context, userIDs []int64) error

func NewRepository(
	db *goqu.Database,
	listChangedCallback ListChangedCallback,
	i18n *i18nbundle.I18n,
) *Repository {
	return &Repository{
		db:                  db,
		listChangedCallback: listChangedCallback,
		i18n:                i18n,
	}
}

func (s *Repository) GetUserNewMessagesCount(ctx context.Context, userID int64) (int32, error) {
	paginator := util.Paginator{
		SQLSelect: s.getReceivedSelect(userID).
			Where(schema.PersonalMessageTableReadenCol.IsNotTrue()),
	}

	result, err := paginator.GetTotalItemCount(ctx)

	return result, errutil.Wrap(err, "messaging.GetUserNewMessagesCount: GetTotalItemCount")
}

type Summary struct {
	InboxCount     int32 `db:"inbox"`
	InboxNewCount  int32 `db:"inbox_new"`
	SentCount      int32 `db:"sent"`
	SystemCount    int32 `db:"system"`
	SystemNewCount int32 `db:"system_new"`
}

func (s *Repository) GetSummary(ctx context.Context, userID int64) (Summary, error) {
	const countIf = "COUNT(*) FILTER (WHERE ?)"

	from := schema.PersonalMessageTableFromUserIDCol
	received := goqu.And(
		schema.PersonalMessageTableToUserIDCol.Eq(userID),
		schema.PersonalMessageTableDeletedByToCol.IsFalse(),
	)
	sent := goqu.And(from.Eq(userID), schema.PersonalMessageTableDeletedByFromCol.IsNotTrue())
	inbox := goqu.And(received, from.IsNotNull())
	system := goqu.And(received, from.IsNull())
	unread := schema.PersonalMessageTableReadenCol.IsNotTrue()

	var summary Summary

	_, err := s.db.From(schema.PersonalMessageTable).Select(
		goqu.L(countIf, inbox).As("inbox"),
		goqu.L(countIf, goqu.And(inbox, unread)).As("inbox_new"),
		goqu.L(countIf, sent).As("sent"),
		goqu.L(countIf, system).As("system"),
		goqu.L(countIf, goqu.And(system, unread)).As("system_new"),
	).Where(goqu.Or(received, sent)).ScanStructContext(ctx, &summary)

	return summary, errutil.Wrap(err, "get message summary")
}

func (s *Repository) GetDialogCount(
	ctx context.Context,
	userID, withUserID int64,
) (int32, error) {
	paginator := util.Paginator{
		SQLSelect: s.getDialogSelect(userID, withUserID),
	}

	result, err := paginator.GetTotalItemCount(ctx)

	return result, errutil.Wrap(err, "messaging.GetDialogCount: GetTotalItemCount")
}

func (s *Repository) DeleteMessage(ctx context.Context, userID, messageID int64) error {
	from := schema.PersonalMessageTableFromUserIDCol.Eq(userID)
	to := schema.PersonalMessageTableToUserIDCol.Eq(userID)

	result, err := s.db.Update(schema.PersonalMessageTable).Set(goqu.Record{
		schema.PersonalMessageTableDeletedByFromColName: goqu.Case().
			When(from, true).
			Else(schema.PersonalMessageTableDeletedByFromCol),
		schema.PersonalMessageTableDeletedByToColName: goqu.Case().
			When(to, true).
			Else(schema.PersonalMessageTableDeletedByToCol),
	}).Where(schema.PersonalMessageTableIDCol.Eq(messageID), goqu.Or(
		goqu.And(from, schema.PersonalMessageTableDeletedByFromCol.IsNotTrue()),
		goqu.And(to, schema.PersonalMessageTableDeletedByToCol.IsNotTrue()),
	)).Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("delete message: %w", err)
	}

	return s.notifyChangedRows(ctx, userID, result)
}

func (s *Repository) ClearSent(ctx context.Context, userID int64) error {
	result, err := s.db.Update(schema.PersonalMessageTable).
		Set(goqu.Record{schema.PersonalMessageTableDeletedByFromColName: true}).
		Where(schema.PersonalMessageTableFromUserIDCol.Eq(userID), schema.PersonalMessageTableDeletedByFromCol.IsNotTrue()).
		Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("messaging.ClearSent: execute statement: %w", err)
	}

	return s.notifyChangedRows(ctx, userID, result)
}

func (s *Repository) ClearSystem(ctx context.Context, userID int64) error {
	result, err := s.db.Delete(schema.PersonalMessageTable).
		Where(
			schema.PersonalMessageTableToUserIDCol.Eq(userID),
			schema.PersonalMessageTableFromUserIDCol.IsNull(),
		).
		Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("messaging.ClearSystem: execute statement: %w", err)
	}

	return s.notifyChangedRows(ctx, userID, result)
}

func (s *Repository) CreateMessageFromTemplate(
	ctx context.Context,
	fromUserID, toUserID int64,
	messageID string,
	templateData map[string]any,
	lang string,
) error {
	localizer := s.i18n.Localizer(lang)

	text, err := localizer.Localize(&i18n.LocalizeConfig{
		DefaultMessage: &i18n.Message{ID: messageID},
		TemplateData:   templateData,
	})
	if err != nil {
		return fmt.Errorf("messaging.CreateMessageFromTemplate: localize message: %w", err)
	}

	err = s.CreateMessage(ctx, fromUserID, toUserID, text)
	// A deleted subscriber must not interrupt delivery to the remaining subscribers.
	if fromUserID == 0 && errors.Is(err, ErrParticipantNotFound) {
		return nil
	}

	return err
}

type SystemMessage struct {
	ToID     int64
	Language string
	Message  i18n.LocalizeConfig
}

// SystemMessagesTx stores messages for recipients locked by the caller.
// Invoke the returned function only after committing the transaction.
func (s *Repository) SystemMessagesTx(
	ctx context.Context,
	tx *goqu.TxDatabase,
	messages []SystemMessage,
) (func(), error) {
	rows := make([]goqu.Record, 0, len(messages))

	recipients := make([]int64, 0, len(messages))
	for _, msg := range messages {
		text, err := s.i18n.Localizer(msg.Language).Localize(&msg.Message)
		if err != nil {
			return nil, fmt.Errorf("localize system message: %w", err)
		}

		text = strings.TrimSpace(text)
		if text == "" {
			return nil, errMessageIsEmpty
		}

		if utf8.RuneCountInString(text) > MaxText {
			return nil, errTooLongMessage
		}

		recipients = append(recipients, msg.ToID)
		rows = append(rows, messageRecord(0, msg.ToID, text))
	}

	var ids []int64
	if err := tx.Insert(schema.PersonalMessageTable).Rows(rows).Returning(schema.PersonalMessageTableIDCol).
		Executor().ScanValsContext(ctx, &ids); err != nil {
		return nil, fmt.Errorf("store achievement messages: %w", err)
	}

	jobs := make([][]any, 0, len(ids))
	for _, id := range ids {
		jobs = append(jobs, goqu.Vals{id})
	}

	if _, err := tx.Insert(schema.AchievementNotificationTable).Cols(schema.AchievementNotificationMessageCol.GetCol()).
		Vals(jobs...).Executor().ExecContext(ctx); err != nil {
		return nil, fmt.Errorf("schedule achievement notifications: %w", err)
	}

	return func() { s.NotifyRecipients(ctx, recipients) }, nil
}

// NotifyRecipients publishes one change for a committed batch, even on worker cancellation.
func (s *Repository) NotifyRecipients(ctx context.Context, recipients []int64) {
	if len(recipients) == 0 || s.listChangedCallback == nil {
		return
	}

	notify, cancel := context.WithTimeout(context.WithoutCancel(ctx), listChangeTimeout)
	defer cancel()

	if err := s.listChangedCallback(notify, recipients); err != nil {
		logging.Errorf("publish message changes: %v", err)
	}
}

// ModerationAppealMessageID is the standard "a moderator did this, here is how to contest it"
// line. Templates for takedowns / restrictions / bans reference it as {{.Appeal}}, and
// CreateModerationMessageFromTemplate fills it in.
const ModerationAppealMessageID = "pm/moderation-appeal"

// CreateModerationMessageFromTemplate is CreateMessageFromTemplate for a moderator decision: it
// always makes a localized {{.Appeal}} available so the recipient is told who acted and how to
// contest it (DSA Art. 17 statement of reasons).
func (s *Repository) CreateModerationMessageFromTemplate(
	ctx context.Context,
	fromUserID, toUserID int64,
	messageID string,
	templateData map[string]any,
	lang string,
) error {
	appeal, err := s.i18n.Localizer(lang).Localize(&i18n.LocalizeConfig{
		DefaultMessage: &i18n.Message{ID: ModerationAppealMessageID},
	})
	if err != nil {
		return fmt.Errorf("messaging.CreateModerationMessageFromTemplate: localize message: %w", err)
	}

	if templateData == nil {
		templateData = map[string]any{}
	}

	templateData["Appeal"] = appeal

	return s.CreateMessageFromTemplate(ctx, fromUserID, toUserID, messageID, templateData, lang)
}

func (s *Repository) CreateMessage(
	ctx context.Context,
	fromUserID, toUserID int64,
	text string,
) error {
	return s.Send(ctx, fromUserID, toUserID, text, SendOptions{})
}

func (s *Repository) StoreTemplateTx(
	ctx context.Context,
	tx *goqu.TxDatabase,
	userID int64,
	lang, key string,
	data map[string]any,
) (func(), error) {
	text, err := s.i18n.Localizer(lang).
		Localize(&i18n.LocalizeConfig{DefaultMessage: &i18n.Message{ID: key}, TemplateData: data})
	if err != nil {
		return nil, fmt.Errorf("localize notification: %w", err)
	}

	if err := s.StoreNotificationTx(ctx, tx, userID, text); err != nil {
		return nil, err
	}

	return func() { s.notifyCreated(ctx, 0, userID) }, nil
}

// StoreNotificationTx requires a call to NotifyRecipients after commit.
func (s *Repository) StoreNotificationTx(ctx context.Context, tx *goqu.TxDatabase, userID int64, text string) error {
	if err := lockParticipants(ctx, tx, 0, userID); err != nil {
		return err
	}

	return storeMessageTx(ctx, tx, 0, userID, text)
}

// StoreSystemMessageTx inserts a system message for a recipient already locked by the caller.
// Invoke the returned notification only after commit.
func (s *Repository) StoreSystemMessageTx(
	ctx context.Context,
	tx *goqu.TxDatabase,
	userID int64,
	text string,
) (func(), error) {
	if err := storeMessageTx(ctx, tx, 0, userID, text); err != nil {
		return nil, err
	}

	return func() { s.notifyCreated(ctx, 0, userID) }, nil
}

type SendOptions struct {
	Admin     bool
	RequestID string
}

func (s *Repository) Send(ctx context.Context, fromUserID, toUserID int64, text string, options SendOptions) error {
	text = strings.TrimSpace(text)
	msgLength := utf8.RuneCountInString(text)

	if msgLength <= 0 {
		return errMessageIsEmpty
	}

	if msgLength > MaxText {
		return errTooLongMessage
	}

	if err := ctx.Err(); err != nil {
		return fmt.Errorf("before sending message: %w", err)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin message: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := lockParticipants(ctx, tx, fromUserID, toUserID); err != nil {
		return err
	}

	if options.RequestID != "" {
		fresh, err := reserveSubmission(ctx, tx, fromUserID, toUserID, options.RequestID, text)
		if err != nil || !fresh {
			return err
		}
	}

	if !options.Admin && fromUserID != 0 {
		blocked, err := isBlacklisted(ctx, tx.From(schema.UserUserPreferencesTable), toUserID, fromUserID)
		if err != nil {
			return err
		}

		if blocked {
			return ErrSenderBlocked
		}
	}

	if err := storeMessageTx(ctx, tx, fromUserID, toUserID, text); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit message: %w", err)
	}
	// Persistence is final. A failed notification must not invite a second send.
	s.notifyCreated(ctx, fromUserID, toUserID)

	return nil
}

// IsBlacklisted reports whether byUserID has blacklisted targetUserID (in which case
// targetUserID may not send byUserID personal messages).
func (s *Repository) IsBlacklisted(
	ctx context.Context,
	byUserID, targetUserID int64,
) (bool, error) {
	return isBlacklisted(ctx, s.db.From(schema.UserUserPreferencesTable), byUserID, targetUserID)
}

func (s *Repository) CanSendTo(ctx context.Context, userID, recipientID int64, admin bool) (bool, error) {
	var id int64

	found, err := s.replyRecipients(userID, admin).Where(schema.UserTableIDCol.Eq(recipientID)).ScanValContext(ctx, &id)
	if err != nil {
		return false, fmt.Errorf("load dialog recipient: %w", err)
	}

	return found, nil
}

func (s *Repository) GetInbox(
	ctx context.Context,
	userID int64,
	page int32,
	admin bool,
) ([]Message, *util.Pages, error) {
	paginator := util.Paginator{
		SQLSelect:         s.getInboxSelect(userID),
		ItemCountPerPage:  MessagesPerPage,
		CurrentPageNumber: page,
	}

	return s.getBox(ctx, userID, paginator, Options{AllMessagesLink: true, checkInboxReplies: true, admin: admin})
}

func (s *Repository) GetSentbox(
	ctx context.Context,
	userID int64,
	page int32,
) ([]Message, *util.Pages, error) {
	paginator := util.Paginator{
		SQLSelect:         s.getSentSelect(userID),
		ItemCountPerPage:  MessagesPerPage,
		CurrentPageNumber: page,
	}

	return s.getBox(ctx, userID, paginator, Options{AllMessagesLink: true})
}

func (s *Repository) GetSystembox(
	ctx context.Context,
	userID int64,
	page int32,
) ([]Message, *util.Pages, error) {
	paginator := util.Paginator{
		SQLSelect:         s.getSystemSelect(userID),
		ItemCountPerPage:  MessagesPerPage,
		CurrentPageNumber: page,
	}

	return s.getBox(ctx, userID, paginator, Options{AllMessagesLink: false})
}

func (s *Repository) GetDialogbox(
	ctx context.Context,
	userID, withUserID int64,
	page int32,
) ([]Message, *util.Pages, error) {
	paginator := util.Paginator{
		SQLSelect:         s.getDialogSelect(userID, withUserID),
		ItemCountPerPage:  MessagesPerPage,
		CurrentPageNumber: page,
	}

	return s.getBox(ctx, userID, paginator, Options{AllMessagesLink: false})
}

func (s *Repository) PurgeSubmissions(ctx context.Context) error {
	const retention = 7 * 24 * time.Hour

	_, err := s.db.Delete(schema.MessageSubmissionTable).
		Where(schema.MessageSubmissionCreatedCol.Lt(time.Now().Add(-retention))).
		Executor().
		ExecContext(ctx)

	return errutil.Wrap(err, "purge expired message submissions")
}

func (s *Repository) Recycle(ctx context.Context) (int64, error) {
	res, err := s.db.Delete(schema.PersonalMessageTable).Where(
		schema.PersonalMessageTableDeletedByToCol.IsTrue(),
		goqu.Or(
			schema.PersonalMessageTableDeletedByFromCol.IsTrue(),
			schema.PersonalMessageTableFromUserIDCol.IsNull(),
		),
	).Executor().ExecContext(ctx)
	if err != nil {
		return 0, fmt.Errorf("messaging.Recycle: execute statement: %w", err)
	}

	result, err := res.RowsAffected()

	return result, errutil.Wrap(err, "messaging.Recycle: read affected row count")
}

func (s *Repository) RecycleSystem(ctx context.Context) (int64, error) {
	res, err := s.db.Delete(schema.PersonalMessageTable).Where(
		schema.PersonalMessageTableFromUserIDCol.IsNull(),
		schema.PersonalMessageTableCreatedAtCol.Lt(
			goqu.L("NOW() - INTERVAL '6 MONTH'"),
		),
	).Executor().ExecContext(ctx)
	if err != nil {
		return 0, fmt.Errorf("messaging.RecycleSystem: execute statement: %w", err)
	}

	result, err := res.RowsAffected()

	return result, errutil.Wrap(err, "messaging.RecycleSystem: read affected row count")
}

// FOR SHARE conflicts with both account deletion and SetUserBlacklist's
// FOR NO KEY UPDATE. Check preferences in the next statement to see any
// blacklist change that committed while acquiring these locks.
func lockParticipants(ctx context.Context, tx *goqu.TxDatabase, fromID, toID int64) error {
	ids := []int64{toID}
	if fromID != 0 && fromID != toID {
		ids = append(ids, fromID)
	}

	var active []int64

	err := tx.From(schema.UserTable).Select(schema.UserTableIDCol).
		Where(schema.UserTableIDCol.In(ids), schema.UserTableDeletedCol.IsFalse()).
		Order(schema.UserTableIDCol.Asc()).ForShare(goqu.Wait).ScanValsContext(ctx, &active)
	if err != nil {
		return fmt.Errorf("lock message participants: %w", err)
	}

	if len(active) != len(ids) {
		return ErrParticipantNotFound
	}

	return nil
}

func isBlacklisted(ctx context.Context, query *goqu.SelectDataset, byUserID, targetUserID int64) (bool, error) {
	if byUserID == 0 || targetUserID == 0 {
		return false, nil
	}

	var blacklisted bool

	success, err := query.Select(schema.UserUserPreferencesTableBlacklistCol).
		Where(
			schema.UserUserPreferencesTableUserIDCol.Eq(byUserID),
			schema.UserUserPreferencesTableToUserIDCol.Eq(targetUserID),
		).ScanValContext(ctx, &blacklisted)
	if err != nil {
		return false, fmt.Errorf("messaging.IsBlacklisted: scan result: %w", err)
	}

	return success && blacklisted, nil
}

func (s *Repository) notifyCreated(ctx context.Context, fromID, toID int64) {
	const timeout = 30 * time.Second

	notify, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()

	ids := []int64{toID}
	if fromID != 0 && fromID != toID {
		ids = append(ids, fromID)
	}

	if s.listChangedCallback != nil {
		if err := s.listChangedCallback(notify, ids); err != nil {
			logging.Errorf("publish message list change: %s", err)
		}
	}
}

func (s *Repository) notifyChangedRows(ctx context.Context, userID int64, result sql.Result) error {
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count changed messages: %w", err)
	}

	if affected > 0 && s.listChangedCallback != nil {
		const timeout = 5 * time.Second

		notify, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
		defer cancel()

		if err := s.listChangedCallback(notify, []int64{userID}); err != nil {
			logging.Errorf("publish message list change: %s", err)
		}
	}

	return nil
}

func (s *Repository) markReadenRows(
	ctx context.Context,
	rows []schema.PersonalMessageRow,
	userID int64,
) error {
	ids := make([]int64, 0)

	for _, msg := range rows {
		if (!msg.Readen) && (msg.ToUserID == userID) {
			ids = append(ids, msg.ID)
		}
	}

	if len(ids) == 0 {
		return nil
	}

	result, err := s.db.Update(schema.PersonalMessageTable).
		Set(goqu.Record{schema.PersonalMessageTableReadenColName: true}).
		Where(schema.PersonalMessageTableIDCol.In(ids), schema.PersonalMessageTableToUserIDCol.Eq(userID),
			schema.PersonalMessageTableReadenCol.IsNotTrue(), schema.PersonalMessageTableDeletedByToCol.IsNotTrue()).
		Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("mark messages read: %w", err)
	}

	if s.reads == nil {
		return s.notifyChangedRows(ctx, userID, result)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count read messages: %w", err)
	}

	if affected > 0 {
		s.enqueueRead(ctx, userID)
	}

	return nil
}

func (s *Repository) getBox(
	ctx context.Context,
	userID int64,
	paginator util.Paginator,
	options Options,
) ([]Message, *util.Pages, error) {
	ds, err := paginator.GetCurrentItems(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("messaging.getBox: GetCurrentItems: %w", err)
	}

	var msgs []schema.PersonalMessageRow

	err = ds.ScanStructsContext(ctx, &msgs)
	if err != nil {
		return nil, nil, fmt.Errorf("messaging.getBox: scan rows: %w", err)
	}

	pages, err := paginator.GetPages(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("messaging.getBox: GetPages: %w", err)
	}

	list, err := s.prepareList(ctx, userID, msgs, options)
	if err != nil {
		return nil, nil, err
	}

	if options.checkInboxReplies {
		if err := s.setInboxReplyAvailability(ctx, userID, list, options.admin); err != nil {
			return nil, nil, err
		}
	}

	if userID > 0 {
		err = s.markReadenRows(ctx, msgs, userID)
		if err != nil {
			return nil, nil, err
		}
	}

	return list, pages, nil
}

func (s *Repository) getReceivedSelect(userID int64) *goqu.SelectDataset {
	return s.db.From(schema.PersonalMessageTable).
		Where(
			schema.PersonalMessageTableToUserIDCol.Eq(userID),
			schema.PersonalMessageTableDeletedByToCol.IsFalse(),
		).
		Order(schema.PersonalMessageTableCreatedAtCol.Desc(), schema.PersonalMessageTableIDCol.Desc())
}

func (s *Repository) getSystemSelect(userID int64) *goqu.SelectDataset {
	return s.getReceivedSelect(userID).Where(schema.PersonalMessageTableFromUserIDCol.IsNull())
}

func (s *Repository) getInboxSelect(userID int64) *goqu.SelectDataset {
	return s.getReceivedSelect(userID).Where(schema.PersonalMessageTableFromUserIDCol.IsNotNull())
}

func (s *Repository) getSentSelect(userID int64) *goqu.SelectDataset {
	return s.db.From(schema.PersonalMessageTable).
		Where(
			schema.PersonalMessageTableFromUserIDCol.Eq(userID),
			schema.PersonalMessageTableDeletedByFromCol.IsNotTrue(),
		).
		Order(schema.PersonalMessageTableCreatedAtCol.Desc(), schema.PersonalMessageTableIDCol.Desc())
}

func (s *Repository) getDialogSelect(userID, withUserID int64) *goqu.SelectDataset {
	return s.db.From(schema.PersonalMessageTable).
		Where(
			goqu.Or(
				goqu.And(
					schema.PersonalMessageTableFromUserIDCol.Eq(userID),
					schema.PersonalMessageTableToUserIDCol.Eq(withUserID),
					schema.PersonalMessageTableDeletedByFromCol.IsNotTrue(),
				),
				goqu.And(
					schema.PersonalMessageTableFromUserIDCol.Eq(withUserID),
					schema.PersonalMessageTableToUserIDCol.Eq(userID),
					schema.PersonalMessageTableDeletedByToCol.IsNotTrue(),
				),
			),
		).
		Order(schema.PersonalMessageTableCreatedAtCol.Desc(), schema.PersonalMessageTableIDCol.Desc())
}

func (s *Repository) prepareList(
	ctx context.Context,
	userID int64,
	rows []schema.PersonalMessageRow,
	options Options,
) ([]Message, error) {
	messages := make([]Message, len(rows))

	for idx, msg := range rows {
		isNew := msg.ToUserID == userID && !msg.Readen
		canDelete := msg.FromUserID.Valid && msg.FromUserID.Int64 == userID ||
			msg.ToUserID == userID
		authorIsMe := msg.FromUserID.Valid && msg.FromUserID.Int64 == userID
		canReply := msg.FromUserID.Valid && !authorIsMe

		dialogWithUserID := dialogPartnerID(userID, msg)

		messages[idx] = Message{
			ID:               msg.ID,
			AuthorID:         util.SQLNullInt64ToPtr(msg.FromUserID),
			Text:             msg.Contents,
			IsNew:            isNew,
			CanDelete:        canDelete,
			Date:             msg.CreatedAt,
			CanReply:         canReply,
			DialogCount:      0,
			AllMessagesLink:  options.AllMessagesLink,
			ToUserID:         msg.ToUserID,
			DialogWithUserID: dialogWithUserID,
		}
	}

	if options.AllMessagesLink {
		peers := make(map[int64]struct{})

		for _, message := range messages {
			if message.DialogWithUserID != 0 {
				peers[message.DialogWithUserID] = struct{}{}
			}
		}

		counts, err := s.dialogCounts(ctx, userID, slices.Collect(maps.Keys(peers)))
		if err != nil {
			return messages, err
		}

		for index := range messages {
			messages[index].DialogCount = counts[messages[index].DialogWithUserID]
		}
	}

	return messages, nil
}

func (s *Repository) setInboxReplyAvailability(
	ctx context.Context,
	userID int64,
	messages []Message,
	admin bool,
) error {
	peers := make(map[int64]bool)

	for _, message := range messages {
		if message.CanReply {
			peers[message.DialogWithUserID] = false
		}
	}

	if len(peers) == 0 {
		return nil
	}

	active := s.replyRecipients(userID, admin).Where(schema.UserTableIDCol.In(slices.Collect(maps.Keys(peers))))

	var ids []int64
	if err := active.ScanValsContext(ctx, &ids); err != nil {
		return fmt.Errorf("load inbox reply recipients: %w", err)
	}

	for _, id := range ids {
		peers[id] = true
	}

	for i, message := range messages {
		messages[i].CanReply = message.CanReply && peers[message.DialogWithUserID]
	}

	return nil
}

func (s *Repository) replyRecipients(userID int64, admin bool) *goqu.SelectDataset {
	active := s.db.From(schema.UserTable).Select(schema.UserTableIDCol).
		Where(schema.UserTableDeletedCol.IsFalse())
	if !admin {
		blocked := s.db.From(schema.UserUserPreferencesTable).Select(schema.UserUserPreferencesTableUserIDCol).
			Where(schema.UserUserPreferencesTableToUserIDCol.Eq(userID), schema.UserUserPreferencesTableBlacklistCol.IsTrue())
		active = active.Where(schema.UserTableIDCol.NotIn(blocked))
	}

	return active
}

func dialogPartnerID(userID int64, msg schema.PersonalMessageRow) int64 {
	var dialogWithUserID int64

	if msg.ToUserID == userID {
		if msg.FromUserID.Valid {
			dialogWithUserID = msg.FromUserID.Int64
		}
	} else {
		dialogWithUserID = msg.ToUserID
	}

	return dialogWithUserID
}

func messageRecord(fromUserID, toUserID int64, text string) goqu.Record {
	nullableFromUserID := sql.NullInt64{Int64: fromUserID, Valid: fromUserID != 0}

	return goqu.Record{
		schema.PersonalMessageTableFromUserIDColName: nullableFromUserID,
		schema.PersonalMessageTableToUserIDColName:   toUserID,
		schema.PersonalMessageTableContentsColName:   text,
		schema.PersonalMessageTableCreatedAtColName:  goqu.Func("NOW"),
		schema.PersonalMessageTableReadenColName:     false,
	}
}

func storeMessageTx(ctx context.Context, tx *goqu.TxDatabase, fromID, toID int64, text string) error {
	var messageID int64

	_, err := tx.Insert(schema.PersonalMessageTable).
		Rows(messageRecord(fromID, toID, text)).
		Returning(schema.PersonalMessageTableIDCol).
		Executor().
		ScanValContext(ctx, &messageID)
	if err != nil {
		return fmt.Errorf("store message: %w", err)
	}

	chats := tx.From(schema.TelegramChatTable).Select(goqu.V(messageID), schema.TelegramChatTableChatIDCol).
		Where(
			schema.TelegramChatTableUserIDCol.Eq(toID),
			schema.TelegramChatTableMessagesCol.IsTrue(),
			schema.TelegramChatTableChatIDCol.Gt(0),
		)
	_, err = tx.Insert(schema.TelegramMessageDelivery).
		Cols(schema.TelegramMessageDeliveryMessageCol.GetCol(), schema.TelegramMessageDeliveryChatCol.GetCol()).
		FromQuery(chats).
		Executor().
		ExecContext(ctx)

	return errutil.Wrap(err, "queue personal message notifications")
}

func reserveSubmission(
	ctx context.Context,
	tx *goqu.TxDatabase,
	sender, recipient int64,
	requestID, text string,
) (bool, error) {
	digest := sha256.Sum256([]byte(text))
	table := schema.MessageSubmissionTable

	res, err := tx.Insert(table).
		Prepared(true).
		Cols(schema.MessageSubmissionSenderCol.GetCol(), schema.MessageSubmissionRequestCol.GetCol(),
			schema.MessageSubmissionRecipientCol.GetCol(), schema.MessageSubmissionHashCol.GetCol()).
		Vals(goqu.Vals{sender, requestID, recipient, digest[:]}).
		OnConflict(goqu.DoNothing()).
		Executor().
		ExecContext(ctx)
	if err != nil {
		return false, fmt.Errorf("reserve message submission: %w", err)
	}

	count, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("count reserved submissions: %w", err)
	}

	if count > 0 {
		return true, nil
	}

	var id int64

	found, err := tx.From(table).Prepared(true).Select(schema.MessageSubmissionSenderCol).Where(
		schema.MessageSubmissionSenderCol.Eq(sender), schema.MessageSubmissionRequestCol.Eq(requestID),
		schema.MessageSubmissionRecipientCol.Eq(recipient), schema.MessageSubmissionHashCol.Eq(digest[:]),
	).ScanValContext(ctx, &id)
	if err != nil {
		return false, fmt.Errorf("read previous submission: %w", err)
	}

	if !found {
		return false, ErrSubmissionConflict
	}

	return false, nil
}
