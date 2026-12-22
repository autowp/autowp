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
	errNoRowsReturned                        = errors.New("no rows returned")
	ErrTopicsInThemeDisabled                 = errors.New("topics in this theme is disabled")
	errCantDeleteTopicWithModeratorAttention = errors.New(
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

func (s *Repository) GetUserSummary(ctx context.Context, userID int64) (int, error) {
	result, err := s.db.From(schema.ForumsTopicsTable).
		Join(
			schema.CommentTopicSubscribeTable,
			goqu.On(schema.ForumsTopicsTableIDCol.Eq(schema.CommentTopicSubscribeTableItemIDCol)),
		).
		Join(
			schema.CommentTopicTable,
			goqu.On(schema.ForumsTopicsTableIDCol.Eq(schema.CommentTopicTableItemIDCol)),
		).
		Where(
			schema.CommentTopicSubscribeTableUserIDCol.Eq(userID),
			schema.CommentTopicTableTypeIDCol.Eq(schema.CommentMessageTypeIDForums),
			schema.CommentTopicSubscribeTableTypeIDCol.Eq(schema.CommentMessageTypeIDForums),
		).CountContext(ctx)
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
		themes, err := forumstats.LockThemes(ctx, tx, opts.ThemeID)
		if err != nil {
			return fmt.Errorf("prepare new forum topic: %w", err)
		}

		topicID, err = insertTopic(ctx, tx, opts)
		if err != nil {
			return err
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
	ThemeID *int64
	Status  *string
}

func (s *Repository) UpdateTopic(ctx context.Context, id int64, change TopicUpdate) error {
	rec, deleting := change.record()
	if len(rec) == 0 {
		return nil
	}

	return s.withTopicTx(ctx, func(tx *goqu.TxDatabase) error {
		return updateTopicTx(ctx, tx, id, rec, deleting)
	})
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
			rec[schema.ForumsTopicsTableDeletedAtColName] = schema.Now()
		}
	}

	return rec, deleting
}

func updateTopicTx(ctx context.Context, tx *goqu.TxDatabase, id int64, rec goqu.Record, deleting bool) error {
	var oldTheme sql.NullInt64

	found, err := tx.Select(schema.ForumsTopicsTableThemeIDCol).From(schema.ForumsTopicsTable).
		Where(schema.ForumsTopicsTableIDCol.Eq(id)).ForUpdate(goqu.Wait).ScanValContext(ctx, &oldTheme)
	if err != nil {
		return fmt.Errorf("lock forum topic: %w", err)
	}

	if !found {
		return sql.ErrNoRows
	}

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
		return errCantDeleteTopicWithModeratorAttention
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
	sqSelect := s.topicsSelect(isModerator).
		Join(
			schema.ForumsThemeParentTable,
			goqu.On(schema.ForumsTopicsTableThemeIDCol.Eq(schema.ForumsThemeParentTableForumThemeIDCol)),
		).
		Where(schema.ForumsThemeParentTableParentIDCol.Eq(themeID)).
		Order(schema.CommentTopicTableLastUpdateCol.Desc(), schema.ForumsTopicsTableIDCol.Desc()).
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

	sqSelect := s.db.Select(columns...).
		From(schema.CommentMessageTable).
		Join(
			schema.ForumsTopicsTable,
			goqu.On(schema.CommentMessageTableItemIDCol.Eq(schema.ForumsTopicsTableIDCol)),
		).
		Join(
			schema.ForumsThemeParentTable,
			goqu.On(schema.ForumsTopicsTableThemeIDCol.Eq(schema.ForumsThemeParentTableForumThemeIDCol)),
		).
		Where(
			schema.ForumsTopicsTableStatusCol.In(visibleTopicStatuses),
			schema.ForumsTopicsTableIDCol.Eq(topicID),
			schema.CommentMessageTableTypeIDCol.Eq(schema.CommentMessageTypeIDForums),
		).
		Order(schema.CommentMessageTableDatetimeCol.Desc(), schema.CommentMessageTableIDCol.Desc()).
		Limit(1)

	if !isModerator {
		sqSelect = sqSelect.
			Join(
				schema.ForumsThemesTable,
				goqu.On(schema.ForumsThemeParentTableParentIDCol.Eq(schema.ForumsThemesTableIDCol)),
			).
			Where(schema.ForumsThemesTableIsModeratorCol.IsFalse())
	}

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
	ThemeID      int64
	UserID       int64
	Moderator    bool
	Subscription bool
	Page         int32
	Brief        bool
	OpenOnly     bool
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
		sqSelect = sqSelect.Join(
			schema.CommentTopicSubscribeTable,
			goqu.On(
				schema.ForumsTopicsTableIDCol.Eq(schema.CommentTopicSubscribeTableItemIDCol),
				schema.CommentTopicSubscribeTableTypeIDCol.Eq(schema.CommentMessageTypeIDForums),
			),
		).
			Where(schema.CommentTopicSubscribeTableUserIDCol.Eq(opts.UserID))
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

	err = sqSelect.ScanStructsContext(ctx, &rows)
	if err != nil {
		return nil, nil, fmt.Errorf("forums.Topics: scan rows: %w", err)
	}

	if !opts.Brief {
		if err := s.prepareTopics(ctx, rows, opts.UserID); err != nil {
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
	var ids []int64

	err := s.db.Select(schema.ForumsTopicsTableIDCol).From(schema.ForumsTopicsTable).
		Where(expiredTopic()).Order(schema.ForumsTopicsTableIDCol.Asc()).
		Limit(deletedTopicsPurgeBatch).ScanValsContext(ctx, &ids)
	if err != nil {
		return 0, fmt.Errorf("list expired forum topics: %w", err)
	}

	var removed int64

	for _, id := range ids {
		ok, err := s.purgeTopic(ctx, id)
		if err != nil {
			return removed, err
		}

		if ok {
			removed++
		}
	}

	return removed, nil
}

func expiredTopic() exp.Expression {
	return goqu.And(
		schema.ForumsTopicsTableStatusCol.Eq(string(schema.ForumsTopicStatusDeleted)),
		schema.ForumsTopicsTableDeletedAtCol.Lt(
			goqu.L("? - ? * interval '1 day'", schema.Now(), deletedTopicsRetentionDays),
		),
	)
}

type ThemeTopic struct {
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

	err := s.topicsSelect(moder).
		Join(schema.ForumsThemeParentTable,
			goqu.On(schema.ForumsTopicsTableThemeIDCol.Eq(schema.ForumsThemeParentTableForumThemeIDCol))).
		Select(parent, schema.ForumsTopicsTableIDCol, schema.ForumsTopicsTableNameCol).
		Distinct(parent).
		Where(parent.In(ids)).
		Order(parent.Asc(), schema.CommentTopicTableLastUpdateCol.Desc(), schema.ForumsTopicsTableIDCol.Desc()).
		ScanStructsContext(ctx, &rows)

	return rows, errutil.Wrap(err, "forums.LastTopics")
}

func (s *Repository) LastMessages(ctx context.Context, ids []int64, moder bool) ([]schema.CommentMessageRow, error) {
	if len(ids) == 0 {
		return nil, nil
	}

	item := schema.CommentMessageTableItemIDCol
	topics := s.topicsSelect(moder).Select(schema.ForumsTopicsTableIDCol).Where(schema.ForumsTopicsTableIDCol.In(ids))

	var rows []schema.CommentMessageRow

	err := s.db.From(schema.CommentMessageTable).
		Select(item, schema.CommentMessageTableIDCol,
			schema.CommentMessageTableDatetimeCol, schema.CommentMessageTableAuthorIDCol).
		Distinct(item).
		Where(item.In(topics), schema.CommentMessageTableTypeIDCol.Eq(schema.CommentMessageTypeIDForums)).
		Order(item.Asc(), schema.CommentMessageTableDatetimeCol.Desc(), schema.CommentMessageTableIDCol.Desc()).
		ScanStructsContext(ctx, &rows)

	return rows, errutil.Wrap(err, "forums.LastMessages")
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

func (s *Repository) prepareTopics(ctx context.Context, topics []*schema.ForumsTopicRow, userID int64) error {
	if len(topics) == 0 {
		return nil
	}

	ids := make([]int64, 0, len(topics))
	for _, topic := range topics {
		ids = append(ids, topic.ID)
	}

	var (
		stats         map[int64]comments.TopicStat
		subscriptions map[int64]bool
	)

	lookups := []func(context.Context) error{
		func(ctx context.Context) error {
			var err error

			stats, err = s.commentsRepository.TopicsStatForUser(ctx, schema.CommentMessageTypeIDForums, ids, userID)

			return errutil.Wrap(err, "forums.prepareTopics: TopicsStatForUser")
		},
	}
	if userID > 0 {
		lookups = append(lookups, func(ctx context.Context) error {
			var err error

			subscriptions, err = s.commentsRepository.SubscribedTopics(
				ctx, userID, schema.CommentMessageTypeIDForums, ids,
			)

			return errutil.Wrap(err, "forums.prepareTopics: SubscribedTopics")
		})
	}

	if err := runLookups(ctx, lookups); err != nil {
		return err
	}

	for _, topic := range topics {
		topic.Messages = stats[topic.ID].Messages
		if userID > 0 {
			topic.NewMessages = stats[topic.ID].NewMessages
			topic.Subscription = subscriptions[topic.ID]
		}
	}

	return nil
}

func (s *Repository) prepareTopic(ctx context.Context, topic *schema.ForumsTopicRow, userID int64) error {
	return runLookups(ctx, s.topicLookups(topic, userID))
}

// Single-topic reads use the same bounded runner as list batches. Each lookup
// owns distinct fields, read only after all lookups finish.
func (s *Repository) topicLookups(topic *schema.ForumsTopicRow, userID int64) []func(context.Context) error {
	if userID > 0 {
		return []func(context.Context) error{
			func(ctx context.Context) error {
				stat, err := s.commentsRepository.TopicStatForUser(
					ctx, schema.CommentMessageTypeIDForums, topic.ID, userID,
				)
				if err != nil {
					return fmt.Errorf("forums.topicLookups: TopicStatForUser: %w", err)
				}

				topic.Messages = stat.Messages
				topic.NewMessages = stat.NewMessages

				return nil
			},
			func(ctx context.Context) error {
				subscription, err := s.commentsRepository.IsSubscribed(
					ctx, userID, schema.CommentMessageTypeIDForums, topic.ID,
				)
				if err != nil {
					return fmt.Errorf("forums.topicLookups: IsSubscribed: %w", err)
				}

				topic.Subscription = subscription

				return nil
			},
		}
	}

	return []func(context.Context) error{
		func(ctx context.Context) error {
			messages, err := s.commentsRepository.TopicStat(ctx, schema.CommentMessageTypeIDForums, topic.ID)
			if err != nil {
				return fmt.Errorf("forums.topicLookups: TopicStat: %w", err)
			}

			topic.Messages = messages

			return nil
		},
	}
}

func (s *Repository) topicsSelect(isModerator bool) *goqu.SelectDataset {
	sqSelect := s.db.Select(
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
