package forums

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/autowp/goautowp/internal/comments"
	"github.com/autowp/goautowp/internal/errutil"
	forumstats "github.com/autowp/goautowp/internal/forums/stats"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/users"
	"github.com/autowp/goautowp/internal/util"
	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
	"golang.org/x/sync/errgroup"
)

var (
	ErrTopicChanged                          = errors.New("forum topic changed")
	errNoRowsReturned                        = errors.New("no rows returned")
	ErrTopicsInThemeDisabled                 = errors.New("topics in this theme is disabled")
	ErrCantDeleteTopicWithModeratorAttention = errors.New(
		"cannot delete topic with moderator attention requirement",
	)
)

var visibleTopicStatuses = []string{
	string(schema.ForumsTopicStatusNormal),
	string(schema.ForumsTopicStatusClosed),
}

type Repository struct {
	db                 *goqu.Database
	commentsRepository *comments.Repository
}

func NewRepository(db *goqu.Database, commentsRepository *comments.Repository) *Repository {
	return &Repository{
		db:                 db,
		commentsRepository: commentsRepository,
	}
}

func subscribedTopics(ds *goqu.SelectDataset, userID int64) *goqu.SelectDataset {
	return ds.Join(schema.CommentTopicSubscribeTable, goqu.On(
		schema.ForumsTopicsTableIDCol.Eq(schema.CommentTopicSubscribeTableItemIDCol),
		schema.CommentTopicSubscribeTableTypeIDCol.Eq(schema.CommentMessageTypeIDForums),
		schema.CommentTopicSubscribeTableUserIDCol.Eq(userID)))
}

func (s *Repository) GetUserSummary(ctx context.Context, userID int64, moder bool) (int, error) {
	result, err := subscribedTopics(s.topicsSelect(moder), userID).CountContext(ctx)
	if err != nil {
		return 0, fmt.Errorf("forums.GetUserSummary: count rows: %w", err)
	}

	return int(result), nil
}

type NewTopic struct {
	ThemeID   int64
	Name      string
	Subscribe bool
	Post      comments.AddOptions
}

func (s *Repository) AddTopic(ctx context.Context, opts NewTopic) (int64, error) {
	var (
		topicID int64
		notify  func()
	)

	err := s.withTopicTx(ctx, func(tx *goqu.TxDatabase) error {
		opts.Post.ItemID = opts.ThemeID

		var err error

		topicID, err = s.commentsRepository.Reserve(ctx, tx, opts.Post, opts.Name, opts.Subscribe)
		if err != nil || topicID != 0 {
			return errutil.Wrap(err, "reserve forum topic")
		}

		themes, err := forumstats.LockThemes(ctx, tx, opts.ThemeID)
		if err != nil {
			return fmt.Errorf("prepare new forum topic: %w", err)
		}

		topicID, err = insertTopic(ctx, tx, opts)
		if err != nil {
			return err
		}

		if err := opts.Post.SaveResult(ctx, tx, topicID); err != nil {
			return fmt.Errorf("save forum topic submission: %w", err)
		}

		opts.Post.TypeID = schema.CommentMessageTypeIDForums
		opts.Post.ItemID = topicID

		if err := comments.AddFirstPostTx(ctx, tx, opts.Post, opts.Subscribe); err != nil {
			return fmt.Errorf("save first forum post: %w", err)
		}

		if err := users.IncForumTopicsTx(ctx, tx, opts.Post.UserID); err != nil {
			return fmt.Errorf("count forum topic: %w", err)
		}

		if err := themes.Refresh(ctx, tx); err != nil {
			return fmt.Errorf("refresh themes after creating topic: %w", err)
		}

		notify, err = s.commentsRepository.AwardCommentTx(ctx, tx, opts.Post.UserID)

		return errutil.Wrap(err, "award first post")
	})
	if err != nil {
		return 0, err
	}

	if notify != nil {
		notify()
	}

	return topicID, nil
}

func checkDestination(ctx context.Context, tx *goqu.TxDatabase, themeID int64) error {
	var disableTopics bool

	success, err := tx.Select(schema.ForumsThemesTableDisableTopicsCol).
		From(schema.ForumsThemesTable).
		Where(schema.ForumsThemesTableIDCol.Eq(themeID)).
		ForNoKeyUpdate(goqu.Wait).ScanValContext(ctx, &disableTopics)
	if err != nil {
		return fmt.Errorf("forums.checkDestination: scan result: %w", err)
	}

	if !success {
		return sql.ErrNoRows
	}

	if disableTopics {
		return ErrTopicsInThemeDisabled
	}

	return nil
}

func insertTopic(ctx context.Context, tx *goqu.TxDatabase, opts NewTopic) (int64, error) {
	if err := checkDestination(ctx, tx, opts.ThemeID); err != nil {
		return 0, err
	}

	var topicID int64

	success, err := tx.Insert(schema.ForumsTopicsTable).
		Cols(schema.ForumsTopicsTableThemeIDColName, schema.ForumsTopicsTableNameColName,
			schema.ForumsTopicsTableAuthorIDColName, schema.ForumsTopicsTableAuthorIPColName,
			schema.ForumsTopicsTableCreatedAtColName, schema.ForumsTopicsTableViewsColName,
			schema.ForumsTopicsTableStatusColName).
		Vals(goqu.Vals{
			opts.ThemeID,
			opts.Name,
			opts.Post.UserID,
			goqu.Func("INET", opts.Post.RemoteAddr),
			goqu.Func("NOW"),
			0,
			schema.ForumsTopicStatusNormal,
		}).
		Returning(schema.ForumsTopicsTableIDCol).
		Executor().ScanValContext(ctx, &topicID)
	if err != nil {
		return 0, fmt.Errorf("forums.AddTopic: scan result: %w", err)
	}

	if !success {
		return 0, errNoRowsReturned
	}

	return topicID, nil
}

func (s *Repository) Close(ctx context.Context, id int64) error {
	return s.setStatus(ctx, id, string(schema.ForumsTopicStatusClosed))
}

func (s *Repository) Open(ctx context.Context, id int64) error {
	return s.setStatus(ctx, id, string(schema.ForumsTopicStatusNormal))
}

func (s *Repository) Delete(ctx context.Context, id int64) error {
	return s.setStatus(ctx, id, string(schema.ForumsTopicStatusDeleted))
}

type TopicUpdate struct {
	ExpectedThemeID int64
	ExpectedStatus  string
	ThemeID         *int64
	Status          *string
}

func (s *Repository) UpdateTopic(ctx context.Context, id int64, change TopicUpdate) error {
	return s.withTopicTx(ctx, func(tx *goqu.TxDatabase) error {
		return change.apply(ctx, tx, id)
	})
}

func (change TopicUpdate) unchanged(row schema.ForumsTopicRow) bool {
	return (change.ThemeID == nil || *change.ThemeID == row.ThemeID) &&
		(change.Status == nil || *change.Status == row.Status)
}

func (change TopicUpdate) record() (goqu.Record, bool) {
	rec := goqu.Record{}
	if change.ThemeID != nil {
		rec[schema.ForumsTopicsTableThemeIDColName] = *change.ThemeID
	}

	deleting := change.Status != nil && *change.Status == string(schema.ForumsTopicStatusDeleted)
	if change.Status != nil {
		rec[schema.ForumsTopicsTableStatusColName] = *change.Status

		rec[schema.ForumsTopicsTableDeletedAtColName] = nil
		if deleting {
			rec[schema.ForumsTopicsTableDeletedAtColName] = goqu.COALESCE(
				schema.ForumsTopicsTableDeletedAtCol,
				schema.Now(),
			)
		}
	}

	return rec, deleting
}

func (change TopicUpdate) apply(ctx context.Context, tx *goqu.TxDatabase, id int64) error {
	var row schema.ForumsTopicRow

	found, err := tx.Select(schema.ForumsTopicsTableThemeIDCol, schema.ForumsTopicsTableStatusCol).
		From(schema.ForumsTopicsTable).
		Where(schema.ForumsTopicsTableIDCol.Eq(id)).
		ForUpdate(goqu.Wait).
		ScanStructContext(ctx, &row)
	if err != nil {
		return fmt.Errorf("lock forum topic: %w", err)
	}

	if !found {
		return sql.ErrNoRows
	}

	if change.unchanged(row) {
		return nil
	}

	if (change.ExpectedThemeID != 0 && row.ThemeID != change.ExpectedThemeID) ||
		(change.ExpectedStatus != "" && row.Status != change.ExpectedStatus) {
		return ErrTopicChanged
	}

	rec, deleting := change.record()
	oldTheme := sql.NullInt64{Int64: row.ThemeID, Valid: row.ThemeID != 0}

	locked, err := lockTopicThemes(ctx, tx, oldTheme, rec)
	if err != nil {
		return err
	}

	_, err = tx.Update(schema.ForumsTopicsTable).
		Set(rec).
		Where(schema.ForumsTopicsTableIDCol.Eq(id)).
		Executor().
		ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("update forum topic: %w", err)
	}

	// The status update holds the topic lock, so a new reply cannot slip past this check.
	if deleting {
		if err := checkTopicDeletion(ctx, tx, id); err != nil {
			return err
		}
	}

	if len(locked) == 0 {
		return nil
	}

	return errutil.Wrap(locked.Refresh(ctx, tx), "refresh updated forum topic statistics")
}

func lockTopicThemes(
	ctx context.Context,
	tx *goqu.TxDatabase,
	old sql.NullInt64,
	rec goqu.Record,
) (forumstats.LockedThemes, error) {
	var ids []int64
	if old.Valid {
		ids = append(ids, old.Int64)
	}

	destination, moving := rec[schema.ForumsTopicsTableThemeIDColName].(int64)
	if moving {
		ids = append(ids, destination)
	}

	if len(ids) == 0 {
		return nil, nil
	}

	locked, err := forumstats.LockThemes(ctx, tx, ids...)
	if err != nil {
		return nil, fmt.Errorf("lock topic themes: %w", err)
	}

	if moving && destination != old.Int64 {
		if err := checkDestination(ctx, tx, destination); err != nil {
			return nil, err
		}
	}

	return locked, nil
}

func checkTopicDeletion(ctx context.Context, tx *goqu.TxDatabase, id int64) error {
	var message int64

	attention, err := tx.Select(goqu.V(1)).From(schema.CommentMessageTable).Where(
		schema.CommentMessageTableItemIDCol.Eq(id),
		schema.CommentMessageTableTypeIDCol.Eq(schema.CommentMessageTypeIDForums),
		schema.CommentMessageTableModeratorAttentionCol.Eq(schema.CommentMessageModeratorAttentionRequired),
	).ScanValContext(ctx, &message)
	if err != nil {
		return fmt.Errorf("check forum topic moderation: %w", err)
	}

	if attention {
		return ErrCantDeleteTopicWithModeratorAttention
	}

	return nil
}

func (s *Repository) Theme(ctx context.Context, themeID int64, isModerator bool) (*schema.ForumsThemeRow, error) {
	sqSelect := s.db.Select(
		schema.ForumsThemesTableIDCol,
		schema.ForumsThemesTableNameCol,
		schema.ForumsThemesTableTopicsCol,
		schema.ForumsThemesTableMessagesCol,
		schema.ForumsThemesTableDisableTopicsCol,
		schema.ForumsThemesTableDescriptionCol,
	).
		From(schema.ForumsThemesTable).
		Where(schema.ForumsThemesTableIDCol.Eq(themeID))

	if !isModerator {
		sqSelect = sqSelect.Where(schema.ForumsThemesTableIsModeratorCol.IsFalse())
	}

	var row schema.ForumsThemeRow

	success, err := sqSelect.ScanStructContext(ctx, &row)
	if err != nil {
		return nil, fmt.Errorf("forums.Theme: scan result: %w", err)
	}

	if !success {
		return nil, nil //nolint:nilnil // A missing row is a normal lookup result.
	}

	return &row, nil
}

type ThemeOptions struct {
	ParentID  int64
	Moderator bool
	Recursive bool
	Summary   bool
}

func (s *Repository) Themes(ctx context.Context, opts ThemeOptions) ([]*schema.ForumsThemeRow, error) {
	sqSelect := s.db.Select(
		schema.ForumsThemesTableIDCol,
		schema.ForumsThemesTableNameCol,
		schema.ForumsThemesTableTopicsCol,
		schema.ForumsThemesTableMessagesCol,
		schema.ForumsThemesTableDisableTopicsCol,
		schema.ForumsThemesTableDescriptionCol,
		schema.ForumsThemesTableParentIDCol,
	).
		From(schema.ForumsThemesTable).
		Order(schema.ForumsThemesTablePositionCol.Asc(), schema.ForumsThemesTableIDCol.Asc())

	parent := schema.ForumsThemesTableParentIDCol

	var direct exp.Expression = parent.IsNull()
	if opts.ParentID > 0 {
		direct = parent.Eq(opts.ParentID)
	}

	switch {
	case opts.Recursive:
		if opts.ParentID > 0 {
			descendants := s.db.From(schema.ForumsThemeParentTable).
				Select(schema.ForumsThemeParentTableForumThemeIDCol).
				Where(schema.ForumsThemeParentTableParentIDCol.Eq(opts.ParentID))
			sqSelect = sqSelect.Where(schema.ForumsThemesTableIDCol.In(descendants))
		}
	case opts.Summary:
		children := s.db.From(schema.ForumsThemesTable).Select(schema.ForumsThemesTableIDCol).Where(direct)
		sqSelect = sqSelect.Where(goqu.Or(direct, parent.In(children)))
	default:
		sqSelect = sqSelect.Where(direct)
	}

	if !opts.Moderator {
		sqSelect = sqSelect.Where(schema.ForumsThemesTableIsModeratorCol.IsFalse())
	}

	rows := make([]*schema.ForumsThemeRow, 0)

	err := sqSelect.ScanStructsContext(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("forums.Themes: scan rows: %w", err)
	}

	return rows, nil
}

func (s *Repository) Topic(
	ctx context.Context,
	topicID, userID int64,
	isModerator bool,
) (*schema.ForumsTopicRow, error) {
	sqSelect := s.topicsSelect(isModerator).
		Where(schema.ForumsTopicsTableIDCol.Eq(topicID)).
		Limit(1)

	topic := schema.ForumsTopicRow{}

	success, err := sqSelect.ScanStructContext(ctx, &topic)
	if err != nil {
		return nil, fmt.Errorf("forums.Topic: scan result: %w", err)
	}

	if !success {
		return nil, nil //nolint:nilnil // A missing row is a normal lookup result.
	}

	err = s.prepareTopic(ctx, &topic, userID)
	if err != nil {
		return nil, err
	}

	return &topic, nil
}

func (s *Repository) LastTopic(
	ctx context.Context,
	themeID, userID int64,
	isModerator bool,
) (*schema.ForumsTopicRow, error) {
	sqSelect := s.withLastMessage(s.topicsSelect(isModerator), schema.ForumsTopicsTableIDCol).
		Join(
			schema.ForumsThemeParentTable,
			goqu.On(schema.ForumsTopicsTableThemeIDCol.Eq(schema.ForumsThemeParentTableForumThemeIDCol)),
		).
		Where(schema.ForumsThemeParentTableParentIDCol.Eq(themeID), goqu.C(lastIDColName).IsNotNull()).
		Order(goqu.C(lastTimeColName).Desc(), goqu.C(lastIDColName).Desc()).
		Limit(1)

	topic := schema.ForumsTopicRow{}

	success, err := sqSelect.ScanStructContext(ctx, &topic)
	if err != nil {
		return nil, fmt.Errorf("forums.LastTopic: scan result: %w", err)
	}

	if !success {
		return nil, nil //nolint:nilnil // A missing row is a normal lookup result.
	}

	err = s.prepareTopic(ctx, &topic, userID)
	if err != nil {
		return nil, err
	}

	return &topic, nil
}

func (s *Repository) LastMessage(
	ctx context.Context,
	topicID int64,
	isModerator, canViewIP bool,
) (*schema.CommentMessageRow, error) {
	columns := []any{
		schema.CommentMessageTableIDCol, schema.CommentMessageTableTypeIDCol,
		schema.CommentMessageTableItemIDCol, schema.CommentMessageTableParentIDCol,
		schema.CommentMessageTableDatetimeCol, schema.CommentMessageTableDeletedCol,
		schema.CommentMessageTableModeratorAttentionCol, schema.CommentMessageTableAuthorIDCol,
	}

	if canViewIP {
		columns = append(columns, schema.CommentMessageTableIPCol)
	}

	topics := s.topicsSelect(isModerator).
		Select(schema.ForumsTopicsTableIDCol).
		Where(schema.ForumsTopicsTableIDCol.Eq(topicID))
	sqSelect := s.db.Select(columns...).From(schema.CommentMessageTable).
		Where(
			schema.CommentMessageTableItemIDCol.In(topics),
			schema.CommentMessageTableTypeIDCol.Eq(schema.CommentMessageTypeIDForums),
			schema.CommentMessageTableDeletedCol.IsFalse(),
		).
		Order(schema.CommentMessageTableDatetimeCol.Desc(), schema.CommentMessageTableIDCol.Desc()).Limit(1)

	row := schema.CommentMessageRow{}

	success, err := sqSelect.ScanStructContext(ctx, &row)
	if err != nil {
		return nil, fmt.Errorf("forums.LastMessage: scan result: %w", err)
	}

	if !success {
		return nil, nil //nolint:nilnil // A missing row is a normal lookup result.
	}

	return &row, nil
}

type TopicOptions struct {
	IncludeLastMessage bool
	ThemeID            int64
	UserID             int64
	Moderator          bool
	Subscription       bool
	Page               int32
	Brief              bool
	OpenOnly           bool
}

func (s *Repository) Topics(ctx context.Context, opts TopicOptions) ([]*schema.ForumsTopicRow, *util.Pages, error) {
	sqSelect := s.topicsSelect(opts.Moderator).
		Order(schema.CommentTopicTableLastUpdateCol.Desc(), schema.ForumsTopicsTableIDCol.Desc())

	if opts.ThemeID > 0 {
		sqSelect = sqSelect.Where(schema.ForumsTopicsTableThemeIDCol.Eq(opts.ThemeID))
	}

	if opts.OpenOnly {
		sqSelect = sqSelect.Where(schema.ForumsTopicsTableStatusCol.Eq(schema.ForumsTopicStatusNormal))
	}

	if opts.Subscription {
		sqSelect = subscribedTopics(sqSelect, opts.UserID)
	}

	if opts.Brief {
		sqSelect = sqSelect.Select(schema.ForumsTopicsTableIDCol, schema.ForumsTopicsTableNameCol)
	}

	rows := make([]*schema.ForumsTopicRow, 0)

	paginator := util.Paginator{
		SQLSelect:         sqSelect,
		CurrentPageNumber: opts.Page,
		ItemCountPerPage:  util.DefaultItemCountPerPage,
	}

	sqSelect, err := paginator.GetCurrentItems(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("forums.Topics: GetCurrentItems: %w", err)
	}

	if opts.IncludeLastMessage && !opts.Brief {
		page := goqu.T("page")
		sqSelect = s.db.From(sqSelect.SelectAppend(schema.CommentTopicTableLastUpdateCol).As("page")).
			Select(page.All()).
			Order(page.Col(schema.CommentTopicTableLastUpdateColName).Desc(), page.Col(schema.ForumsTopicsTableIDColName).Desc())
		sqSelect = s.withLastMessage(sqSelect, page.Col(schema.ForumsTopicsTableIDColName))
	}

	err = sqSelect.ScanStructsContext(ctx, &rows)
	if err != nil {
		return nil, nil, fmt.Errorf("forums.Topics: scan rows: %w", err)
	}

	if !opts.Brief {
		if err := s.prepareTopics(ctx, rows, opts.UserID, opts.Subscription); err != nil {
			return nil, nil, err
		}
	}

	pages, err := paginator.GetPages(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("forums.Topics: GetPages: %w", err)
	}

	return rows, pages, nil
}

const (
	deletedTopicsRetentionDays = 30
	deletedTopicsPurgeBatch    = 1000
)

// PurgeDeletedTopics permanently removes topics (and their comments) that have sat in the
// soft-deleted state for longer than deletedTopicsRetentionDays. Returns how many were removed.
func (s *Repository) PurgeDeletedTopics(ctx context.Context) (int64, error) {
	id := schema.ForumsTopicsTableIDCol
	query := s.db.Select(id).From(schema.ForumsTopicsTable).
		Where(expiredTopic()).Order(id.Asc()).Limit(deletedTopicsPurgeBatch)

	var (
		removed, after int64
		failures       []error
	)

	for {
		var ids []int64
		if err := query.Where(id.Gt(after)).ScanValsContext(ctx, &ids); err != nil {
			return removed, errors.Join(append(failures, fmt.Errorf("list expired forum topics: %w", err))...)
		}

		for _, topicID := range ids {
			if err := ctx.Err(); err != nil {
				return removed, errors.Join(append(failures, err)...)
			}

			ok, err := s.purgeTopic(ctx, topicID)
			if err != nil {
				failures = append(failures, fmt.Errorf("purge topic %d: %w", topicID, err))
			} else if ok {
				removed++
			}

			after = topicID
		}

		if len(ids) < deletedTopicsPurgeBatch {
			return removed, errors.Join(failures...)
		}
	}
}

func expiredTopic() exp.Expression {
	return goqu.And(
		schema.ForumsTopicsTableStatusCol.Eq(string(schema.ForumsTopicStatusDeleted)),
		schema.ForumsTopicsTableDeletedAtCol.Lt(
			goqu.L("? - ? * interval '1 day'", schema.Now(), deletedTopicsRetentionDays),
		),
	)
}

const (
	lastIDColName   = "last_id"
	lastTimeColName = "last_time"
)

type ThemeTopic struct {
	schema.ForumLastMessage

	ParentID int64  `db:"parent_id"`
	ID       int64  `db:"id"`
	Name     string `db:"name"`
}

func (s *Repository) LastTopics(ctx context.Context, ids []int64, moder bool) ([]ThemeTopic, error) {
	if len(ids) == 0 {
		return nil, nil
	}

	parent := schema.ForumsThemeParentTableParentIDCol

	var rows []ThemeTopic

	topics := s.topicsSelect(moder).
		Join(schema.ForumsThemeParentTable,
			goqu.On(schema.ForumsTopicsTableThemeIDCol.Eq(schema.ForumsThemeParentTableForumThemeIDCol))).
		Select(parent, schema.ForumsTopicsTableIDCol, schema.ForumsTopicsTableNameCol).
		Distinct(parent).
		Where(parent.In(ids)).
		Where(goqu.C(lastIDColName).IsNotNull())
	err := s.withLastMessage(topics, schema.ForumsTopicsTableIDCol).
		Order(parent.Asc(), goqu.C(lastTimeColName).Desc(), goqu.C(lastIDColName).Desc()).
		ScanStructsContext(ctx, &rows)

	return rows, errutil.Wrap(err, "forums.LastTopics")
}

func (s *Repository) withLastMessage(ds *goqu.SelectDataset, id exp.IdentifierExpression) *goqu.SelectDataset {
	last := s.db.From(schema.CommentMessageTable).Select(schema.CommentMessageTableIDCol.As(lastIDColName),
		schema.CommentMessageTableAuthorIDCol.As("last_author"),
		schema.CommentMessageTableDatetimeCol.As(lastTimeColName)).
		Where(
			schema.CommentMessageTableItemIDCol.Eq(id),
			schema.CommentMessageTableTypeIDCol.Eq(schema.CommentMessageTypeIDForums),
			schema.CommentMessageTableDeletedCol.IsFalse(),
		).
		Order(schema.CommentMessageTableDatetimeCol.Desc(), schema.CommentMessageTableIDCol.Desc()).
		Limit(1).As("latest")

	return ds.LeftJoin(goqu.Lateral(last), goqu.On(goqu.V(true))).SelectAppend(goqu.T("latest").All())
}

func (s *Repository) purgeTopic(ctx context.Context, id int64) (bool, error) {
	var deletedID int64

	err := s.withTopicTx(ctx, func(tx *goqu.TxDatabase) error {
		// A concurrent restore wins if it commits before this conditional deletion.
		found, err := tx.Delete(schema.ForumsTopicsTable).
			Where(schema.ForumsTopicsTableIDCol.Eq(id), expiredTopic()).
			Returning(schema.ForumsTopicsTableIDCol).Executor().ScanValContext(ctx, &deletedID)
		if err != nil {
			return fmt.Errorf("delete expired forum topic: %w", err)
		}

		if !found {
			return nil
		}

		return errutil.Wrap(comments.DeleteTopicTx(ctx, tx, schema.CommentMessageTypeIDForums, id), "delete discussion")
	})

	return deletedID != 0 && err == nil, err
}

func (s *Repository) withTopicTx(ctx context.Context, fn func(*goqu.TxDatabase) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin forum transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := fn(tx); err != nil {
		return err
	}

	return errutil.Wrap(tx.Commit(), "commit forum transaction")
}

func (s *Repository) setStatus(ctx context.Context, id int64, status string) error {
	return s.UpdateTopic(ctx, id, TopicUpdate{Status: &status})
}

func (s *Repository) prepareTopics(
	ctx context.Context,
	topics []*schema.ForumsTopicRow,
	userID int64,
	subscribed bool,
) error {
	if len(topics) == 0 || userID == 0 {
		return nil
	}

	ids := make([]int64, len(topics))
	for i, topic := range topics {
		ids[i] = topic.ID
	}

	var (
		unread        map[int64]int32
		subscriptions map[int64]bool
	)

	lookups := []func(context.Context) error{func(ctx context.Context) error {
		var err error

		unread, err = s.unreadCounts(ctx, ids, userID)

		return err
	}}
	if !subscribed {
		lookups = append(lookups, func(ctx context.Context) error {
			var err error

			subscriptions, err = s.commentsRepository.SubscribedTopics(
				ctx,
				userID,
				schema.CommentMessageTypeIDForums,
				ids,
			)

			return errutil.Wrap(err, "load topic subscriptions")
		})
	}

	if err := runLookups(ctx, lookups); err != nil {
		return err
	}

	for _, topic := range topics {
		topic.NewMessages = topic.Messages
		if count, ok := unread[topic.ID]; ok {
			topic.NewMessages = min(count, topic.Messages)
		}

		topic.Subscription = subscribed || subscriptions[topic.ID]
	}

	return nil
}

// An absent view means every message is new. Keep viewed topics with zero unread messages.
func (s *Repository) unreadCounts(ctx context.Context, ids []int64, userID int64) (map[int64]int32, error) {
	item := schema.CommentTopicViewTableItemIDCol

	var rows []struct {
		ID     int64 `db:"item_id"`
		Unread int32 `db:"unread"`
	}

	err := s.db.From(schema.CommentTopicViewTable).LeftJoin(schema.CommentMessageTable, goqu.On(
		schema.CommentMessageTableTypeIDCol.Eq(schema.CommentTopicViewTableTypeIDCol),
		schema.CommentMessageTableItemIDCol.Eq(item),
		schema.CommentMessageTableDatetimeCol.Gt(schema.CommentTopicViewTableTimestampCol))).
		Select(item, goqu.COUNT(schema.CommentMessageTableDatetimeCol).As("unread")).
		Where(schema.CommentTopicViewTableTypeIDCol.Eq(schema.CommentMessageTypeIDForums), item.In(ids),
			schema.CommentTopicViewTableUserIDCol.Eq(userID)).GroupBy(item).ScanStructsContext(ctx, &rows)
	if err != nil {
		return nil, fmt.Errorf("read unread message counts: %w", err)
	}

	result := make(map[int64]int32, len(rows))
	for _, row := range rows {
		result[row.ID] = row.Unread
	}

	return result, nil
}

func (s *Repository) prepareTopic(ctx context.Context, topic *schema.ForumsTopicRow, userID int64) error {
	return s.prepareTopics(ctx, []*schema.ForumsTopicRow{topic}, userID, false)
}

func (s *Repository) topicsSelect(isModerator bool) *goqu.SelectDataset {
	sqSelect := s.db.Select(
		schema.CommentTopicTableMessagesCol,
		schema.ForumsTopicsTableIDCol,
		schema.ForumsTopicsTableNameCol,
		schema.ForumsTopicsTableStatusCol,
		schema.ForumsTopicsTableCreatedAtCol,
		schema.ForumsTopicsTableAuthorIDCol,
		schema.ForumsTopicsTableThemeIDCol,
	).
		From(schema.ForumsTopicsTable).
		Join(schema.CommentTopicTable, goqu.On(
			schema.ForumsTopicsTableIDCol.Eq(schema.CommentTopicTableItemIDCol),
			schema.CommentTopicTableTypeIDCol.Eq(schema.CommentMessageTypeIDForums),
		)).
		Where(schema.ForumsTopicsTableStatusCol.In(visibleTopicStatuses))

	if !isModerator {
		sqSelect = sqSelect.
			Join(
				schema.ForumsThemesTable,
				goqu.On(schema.ForumsTopicsTableThemeIDCol.Eq(schema.ForumsThemesTableIDCol)),
			).
			Where(schema.ForumsThemesTableIsModeratorCol.IsFalse())
	}

	return sqSelect
}

// Topic enrichment has at most two independent reads. Join both before exposing their results.
func runLookups(ctx context.Context, lookups []func(context.Context) error) error {
	group, groupCtx := errgroup.WithContext(ctx)
	for _, lookup := range lookups {
		group.Go(func() error { return lookup(groupCtx) })
	}

	return errutil.Wrap(group.Wait(), "forums.runLookups")
}
