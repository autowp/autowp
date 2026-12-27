package achievements

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/frontend"
	"github.com/autowp/goautowp/internal/hosts"
	"github.com/autowp/goautowp/internal/i18nbundle"
	"github.com/autowp/goautowp/internal/messaging"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/users"
	"github.com/doug-martin/goqu/v9"
	"github.com/nicksnyder/go-i18n/v2/i18n"
)

const (
	achievementGrantedMessageID     = "pm/achievement-granted"
	achievementMessageProfileURLKey = "ProfileURL"
	achievementMessageNameKey       = "Achievement"
	achievementNameMessageIDPrefix  = "achievement/"

	topPicturesContributorLimit = 10
)

// Metric identifies one of the four persisted, ever-incrementing per-user counters in
// user_achievement_progress. Distinct from achievement `code`, which is per-tier — a
// metric spans an entire 5-rung series.
type Metric string

const (
	MetricPictureInspector Metric = "picture-inspector"
	MetricPictureBuster    Metric = "picture-buster"
	MetricSpecMaster       Metric = "spec-master"
	MetricCommentator      Metric = "commentator"
)

// tier is the shared shape for every 5-rung series (Picture Inspector, Picture Buster,
// Spec Master, Commentator), using the same Bronze/Silver/Gold/Platinum/Diamond ladder
// as most ranked-game tier systems. code is the achievement code for this specific rung —
// used both to look up the frontend icon/name and, in Progress, to report which code a
// user is working toward next.
type tier struct {
	threshold     int64
	achievementID int32
	code          string
}

var pictureInspectorTiers = []tier{
	{100, schema.AchievementIDPictureInspectorBronze, "picture-inspector-bronze"},
	{1000, schema.AchievementIDPictureInspectorSilver, "picture-inspector-silver"},
	{10000, schema.AchievementIDPictureInspectorGold, "picture-inspector-gold"},
	{100000, schema.AchievementIDPictureInspectorPlatinum, "picture-inspector-platinum"},
	{1000000, schema.AchievementIDPictureInspectorDiamond, "picture-inspector-diamond"},
}

var pictureBusterTiers = []tier{
	{100, schema.AchievementIDPictureBusterBronze, "picture-buster-bronze"},
	{1000, schema.AchievementIDPictureBusterSilver, "picture-buster-silver"},
	{10000, schema.AchievementIDPictureBusterGold, "picture-buster-gold"},
	{100000, schema.AchievementIDPictureBusterPlatinum, "picture-buster-platinum"},
	{1000000, schema.AchievementIDPictureBusterDiamond, "picture-buster-diamond"},
}

var specMasterTiers = []tier{
	{100, schema.AchievementIDSpecMasterBronze, "spec-master-bronze"},
	{1000, schema.AchievementIDSpecMasterSilver, "spec-master-silver"},
	{10000, schema.AchievementIDSpecMasterGold, "spec-master-gold"},
	{100000, schema.AchievementIDSpecMasterPlatinum, "spec-master-platinum"},
	{1000000, schema.AchievementIDSpecMasterDiamond, "spec-master-diamond"},
}

var commentatorTiers = []tier{
	{100, schema.AchievementIDCommentatorBronze, "commentator-bronze"},
	{1000, schema.AchievementIDCommentatorSilver, "commentator-silver"},
	{10000, schema.AchievementIDCommentatorGold, "commentator-gold"},
	{100000, schema.AchievementIDCommentatorPlatinum, "commentator-platinum"},
	{1000000, schema.AchievementIDCommentatorDiamond, "commentator-diamond"},
}

// tieredSeries maps each metric to its 5-rung ladder, so Progress can iterate all four
// generically instead of hand-rolling four near-identical blocks.
var tieredSeries = map[Metric][]tier{
	MetricPictureInspector: pictureInspectorTiers,
	MetricPictureBuster:    pictureBusterTiers,
	MetricSpecMaster:       specMasterTiers,
	MetricCommentator:      commentatorTiers,
}

type Repository struct {
	db                  *goqu.Database
	usersRepository     *users.Repository
	messagingRepository *messaging.Repository
	hostManager         *hosts.Manager
	i18n                *i18nbundle.I18n
}

func NewRepository(
	db *goqu.Database,
	usersRepository *users.Repository,
	messagingRepository *messaging.Repository,
	hostManager *hosts.Manager,
	i18n *i18nbundle.I18n,
) *Repository {
	return &Repository{
		db:                  db,
		usersRepository:     usersRepository,
		messagingRepository: messagingRepository,
		hostManager:         hostManager,
		i18n:                i18n,
	}
}

// Grant returns true only for a newly committed award.
func (s *Repository) Grant(ctx context.Context, userID int64, achievementID int32) (bool, error) {
	var granted bool

	err := s.withAwards(ctx, func(batch *awards) error {
		user, found, err := batch.activeUser(ctx, userID)
		if err != nil || !found {
			return err
		}

		granted, err = batch.grant(ctx, user, achievementID)

		return err
	})

	return granted && err == nil, err
}

func (s *Repository) GrantPictureAcceptedTx(
	ctx context.Context,
	tx *goqu.TxDatabase,
	ownerID sql.NullInt64,
	moderatorID int64,
) (func(), error) {
	batch := &awards{repo: s, tx: tx}
	if ownerID.Valid {
		user, found, err := batch.activeUser(ctx, ownerID.Int64)
		if err != nil {
			return nil, err
		}

		if found {
			if _, err := batch.grant(ctx, user, schema.AchievementIDPicturesContributor); err != nil {
				return nil, err
			}
		}
	}

	if err := batch.increment(ctx, moderatorID, MetricPictureInspector, pictureInspectorTiers); err != nil {
		return nil, err
	}

	return batch.notify, nil
}

func (s *Repository) GrantCommentPostedTx(ctx context.Context, tx *goqu.TxDatabase, id int64) (func(), error) {
	return s.incrementTx(ctx, tx, id, MetricCommentator, commentatorTiers)
}

func (s *Repository) GrantPictureQueuedForRemovalTx(
	ctx context.Context,
	tx *goqu.TxDatabase,
	id int64,
) (func(), error) {
	return s.incrementTx(ctx, tx, id, MetricPictureBuster, pictureBusterTiers)
}

// GrantSpecValueSetTx participates in the attribute write transaction.
func (s *Repository) GrantSpecValueSetTx(ctx context.Context, tx *goqu.TxDatabase, userID int64) (func(), error) {
	return s.incrementTx(ctx, tx, userID, MetricSpecMaster, specMasterTiers)
}

// GrantSpecValueSet is called from attrs.Repository once per successful SetUserValue
// call that actually wrote a new-or-changed value (gated by the caller, not here).
func (s *Repository) GrantSpecValueSet(ctx context.Context, userID int64) error {
	return s.incrementAndGrant(ctx, userID, MetricSpecMaster, specMasterTiers)
}

// GrantCommentPosted is called from comments.Repository once per successful Add call.
func (s *Repository) GrantCommentPosted(ctx context.Context, authorID int64) error {
	return s.incrementAndGrant(ctx, authorID, MetricCommentator, commentatorTiers)
}

// RecomputeTopPicturesContributors is the daily scheduled leaderboard check.
func (s *Repository) RecomputeTopPicturesContributors(ctx context.Context) (int, error) {
	falseRef, trueRef := false, true

	rows, _, err := s.usersRepository.Users(ctx, &query.UserListOptions{
		Deleted:     &falseRef,
		MaxRows:     topPicturesContributorLimit,
		HasPictures: &trueRef,
	}, users.UserFields{}, users.OrderByPicturesTotalDesc)
	if err != nil {
		return 0, fmt.Errorf("achievements.RecomputeTopPicturesContributors: Users: %w", err)
	}

	grantedCount := 0

	for _, row := range rows {
		granted, err := s.Grant(ctx, row.ID, schema.AchievementIDTopPicturesContributor)
		if err != nil {
			return grantedCount, err
		}

		if granted {
			grantedCount++
		}
	}

	return grantedCount, nil
}

// RecomputeVeteranBadges is the daily scheduled check for the time-based Veteran
// achievement (10+ years since registration) — like the leaderboard, this can't be
// event-triggered since nothing "happens" at the 10-year mark.
func (s *Repository) RecomputeVeteranBadges(ctx context.Context) (int, error) {
	const batchSize = 200

	var (
		total  int
		lastID int64
	)

	for {
		var granted int

		done := false

		err := s.withAwards(ctx, func(batch *awards) error {
			already := batch.tx.From(schema.UserAchievementTable).Select(schema.UserAchievementTableUserIDCol).
				Where(schema.UserAchievementTableAchievementIDCol.Eq(schema.AchievementIDVeteran))

			var recipients []schema.UsersRow

			err := batch.tx.From(schema.UserTable).
				Select(schema.UserTableIDCol, schema.UserTableLanguageCol, schema.UserTableIdentityCol).
				Where(schema.UserTableIDCol.Gt(lastID), schema.UserTableIDCol.NotIn(already),
					schema.UserTableDeletedCol.IsFalse(),
					schema.UserTableRegDateCol.Lte(goqu.L("NOW() - INTERVAL '10 years'"))).
				Order(schema.UserTableIDCol.Asc()).
				Limit(batchSize).ForShare(goqu.Wait).ScanStructsContext(ctx, &recipients)
			if err != nil {
				return fmt.Errorf("select veterans: %w", err)
			}

			done = len(recipients) < batchSize
			if len(recipients) == 0 {
				return nil
			}

			lastID = recipients[len(recipients)-1].ID
			granted, err = batch.grantBatch(ctx, recipients, schema.AchievementIDVeteran)

			return err
		})
		if err != nil {
			return total, err
		}

		total += granted
		if done {
			return total, nil
		}
	}
}

// SeriesProgress reports how far a user has gotten toward the next tier they haven't
// earned yet in one of the four 5-rung series. Code is that next tier's achievement code
// (reusing the same code -> icon/name frontend mapping as earned badges, just for a badge
// not yet earned).
type SeriesProgress struct {
	Code      string
	Current   int64
	Threshold int64
}

// readProgress computes, for each tiered series, the next not-yet-earned tier and how close
// userID is to it — one query against the persisted user_achievement_progress counters,
// not four live COUNTs against source tables. A series is omitted entirely if the user
// has no counter row at all (never done that action) — this is what keeps a random
// visitor's profile from showing "0/100 Bronze Picture Inspector"; a non-moderator has
// no `picture-inspector` row, so Picture Inspector/Picture Buster progress only ever
// appears for users who've actually moderated. Also omitted if every tier in the series is already earned
// (maxed out). "Top pictures contributor" and "Veteran" are intentionally not part of
// this (rank-relative / date-based, no clean incremental "current/threshold" to show).
func readProgress(
	ctx context.Context, countersQuery *goqu.SelectDataset, userID int64, earnedCodes map[string]bool,
) ([]SeriesProgress, error) {
	var counters []schema.UserAchievementProgressRow

	err := countersQuery.Select(schema.UserAchievementProgressTableMetricCol, schema.UserAchievementProgressTableCountCol).
		Join(schema.UserTable, goqu.On(schema.UserAchievementProgressTableUserIDCol.Eq(schema.UserTableIDCol))).
		Where(schema.UserTableDeletedCol.IsFalse(), schema.UserAchievementProgressTableUserIDCol.Eq(userID)).
		ScanStructsContext(ctx, &counters)
	if err != nil {
		return nil, fmt.Errorf("achievements.Progress: scan rows: %w", err)
	}

	var result []SeriesProgress

	for _, counter := range counters {
		tiers, ok := tieredSeries[Metric(counter.Metric)]
		if !ok {
			continue
		}

		for _, rung := range tiers {
			if earnedCodes[rung.code] {
				continue
			}

			if counter.Count < rung.threshold {
				result = append(
					result,
					SeriesProgress{Code: rung.code, Current: counter.Count, Threshold: rung.threshold},
				)
			}

			break // first not-yet-earned tier is "next"; stop scanning this series either way
		}
	}

	return result, nil
}

// UserAchievementsResult is what powers the public profile page — no auth; any visitor
// may request it for any user. Earned and Progress are both keyed by achievement code so
// the frontend can use one code -> icon/name lookup for both earned badges and in-progress
// ones. Earned lists only the highest earned tier of each tiered series — a Gold
// Commentator badge already implies Bronze and Silver, so showing those too is just noise.
type UserAchievementsResult struct {
	Earned   []schema.UserAchievementCodeRow
	Progress []SeriesProgress
}

func (s *Repository) UserAchievements(ctx context.Context, userID int64) (*UserAchievementsResult, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("begin achievement snapshot: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var earned []schema.UserAchievementCodeRow

	err = tx.Select(schema.AchievementTableCodeCol, schema.UserAchievementTableCreatedAtCol).
		From(schema.UserAchievementTable).
		Join(schema.AchievementTable, goqu.On(schema.UserAchievementTableAchievementIDCol.Eq(schema.AchievementTableIDCol))).
		Join(schema.UserTable, goqu.On(schema.UserAchievementTableUserIDCol.Eq(schema.UserTableIDCol))).
		Where(schema.UserTableDeletedCol.IsFalse(), schema.UserAchievementTableUserIDCol.Eq(userID)).
		Order(schema.AchievementTableIDCol.Asc()).
		ScanStructsContext(ctx, &earned)
	if err != nil {
		return nil, fmt.Errorf("achievements.UserAchievements: scan rows: %w", err)
	}

	earnedCodes := make(map[string]bool, len(earned))
	for _, row := range earned {
		earnedCodes[row.Code] = true
	}

	progress, err := readProgress(ctx, tx.From(schema.UserAchievementProgressTable), userID, earnedCodes)
	if err != nil {
		return nil, err
	}

	if len(earned) == 0 && len(progress) == 0 {
		var id int64

		found, err := tx.From(schema.UserTable).Select(schema.UserTableIDCol).
			Where(schema.UserTableIDCol.Eq(userID)).ScanValContext(ctx, &id)
		if err != nil {
			return nil, fmt.Errorf("check achievement owner: %w", err)
		}

		if !found {
			return nil, sql.ErrNoRows
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("finish achievement snapshot: %w", err)
	}

	return &UserAchievementsResult{Earned: withoutSupersededTiers(earned, earnedCodes), Progress: progress}, nil
}

// withoutSupersededTiers drops every earned tier that a higher earned tier of the same
// series supersedes, keeping the original order of what remains.
func withoutSupersededTiers(
	earned []schema.UserAchievementCodeRow, earnedCodes map[string]bool,
) []schema.UserAchievementCodeRow {
	superseded := make(map[string]bool)

	for _, tiers := range tieredSeries {
		for i := len(tiers) - 1; i > 0; i-- {
			if !earnedCodes[tiers[i].code] {
				continue
			}

			for _, lower := range tiers[:i] {
				superseded[lower.code] = true
			}

			break // highest earned tier found; every lower one is already marked
		}
	}

	result := make([]schema.UserAchievementCodeRow, 0, len(earned))

	for _, row := range earned {
		if !superseded[row.Code] {
			result = append(result, row)
		}
	}

	return result
}

// AchievementCounts powers the /achievements catalog page's "N users have earned this"
// display — no auth, public. LEFT JOIN so an achievement nobody has earned yet still
// appears with count 0 rather than being omitted.
func (s *Repository) AchievementCounts(ctx context.Context) ([]schema.AchievementCountRow, error) {
	var rows []schema.AchievementCountRow

	err := s.db.Select(
		schema.AchievementTableCodeCol,
		goqu.COUNT(schema.UserTableIDCol).As("count"),
	).
		From(schema.AchievementTable).
		LeftJoin(schema.UserAchievementTable, goqu.On(
			schema.AchievementTableIDCol.Eq(schema.UserAchievementTableAchievementIDCol),
		)).
		LeftJoin(schema.UserTable, goqu.On(schema.UserAchievementTableUserIDCol.Eq(schema.UserTableIDCol),
			schema.UserTableDeletedCol.IsFalse())).
		GroupBy(schema.AchievementTableIDCol).
		Order(schema.AchievementTableIDCol.Asc()).
		ScanStructsContext(ctx, &rows)

	return rows, errutil.Wrap(err, "achievements.AchievementCounts: scan rows")
}

type awards struct {
	repo          *Repository
	tx            *goqu.TxDatabase
	notifications []func()
}

func (s *Repository) withAwards(ctx context.Context, apply func(*awards) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin awards: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	batch := &awards{repo: s, tx: tx}
	if err := apply(batch); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit awards: %w", err)
	}

	batch.notify()

	return nil
}

func (s *Repository) incrementAndGrant(ctx context.Context, userID int64, metric Metric, tiers []tier) error {
	return s.withAwards(ctx, func(batch *awards) error { return batch.increment(ctx, userID, metric, tiers) })
}

func (s *awards) notify() {
	for _, notify := range s.notifications {
		notify()
	}
}

func (s *awards) activeUser(ctx context.Context, id int64) (*schema.UsersRow, bool, error) {
	var user schema.UsersRow

	found, err := s.tx.Select(schema.UserTableIDCol, schema.UserTableLanguageCol, schema.UserTableIdentityCol).
		From(schema.UserTable).
		Where(schema.UserTableIDCol.Eq(id), schema.UserTableDeletedCol.IsFalse()).
		ForShare(goqu.Wait).
		ScanStructContext(ctx, &user)
	if err != nil {
		return nil, false, fmt.Errorf("lock award recipient: %w", err)
	}

	return &user, found, nil
}

func (s *awards) grant(ctx context.Context, user *schema.UsersRow, achievementID int32) (bool, error) {
	count, err := s.grantBatch(ctx, []schema.UsersRow{*user}, achievementID)

	return count > 0, err
}

func (s *awards) grantBatch(ctx context.Context, recipients []schema.UsersRow, achievementID int32) (int, error) {
	records := make([]goqu.Record, 0, len(recipients))

	byID := make(map[int64]schema.UsersRow, len(recipients))
	for _, user := range recipients {
		byID[user.ID] = user
		records = append(records, goqu.Record{
			schema.UserAchievementTableUserIDColName:        user.ID,
			schema.UserAchievementTableAchievementIDColName: achievementID,
			schema.UserAchievementTableCreatedAtColName:     schema.Now(),
		})
	}

	var granted []int64

	err := s.tx.Insert(schema.UserAchievementTable).Rows(records).OnConflict(goqu.DoNothing()).
		Returning(schema.UserAchievementTableUserIDCol).Executor().ScanValsContext(ctx, &granted)
	if err != nil {
		return 0, fmt.Errorf("grant achievement: %w", err)
	}

	if len(granted) == 0 {
		return 0, nil
	}

	var row schema.AchievementRow

	found, err := s.tx.Select(schema.AchievementTableCodeCol, schema.AchievementTableLabelCol).
		From(schema.AchievementTable).Where(schema.AchievementTableIDCol.Eq(achievementID)).ScanStructContext(ctx, &row)
	if err != nil {
		return 0, fmt.Errorf("read achievement: %w", err)
	}

	if !found {
		return 0, sql.ErrNoRows
	}

	messages := make([]messaging.SystemMessage, 0, len(granted))
	for _, id := range granted {
		user := byID[id]

		uri, err := s.repo.hostManager.URIByLanguage(user.Language)
		if err != nil {
			return 0, fmt.Errorf("achievement profile URL: %w", err)
		}

		messages = append(messages, messaging.SystemMessage{
			ToID: id, Language: user.Language, Message: i18n.LocalizeConfig{
				DefaultMessage: &i18n.Message{ID: achievementGrantedMessageID},
				TemplateData: map[string]any{
					achievementMessageProfileURLKey: frontend.UserURL(uri, id, user.Identity) + "#achievements",
					achievementMessageNameKey:       s.achievementName(row, user.Language),
				},
			},
		})
	}

	notify, err := s.repo.messagingRepository.SystemMessagesTx(ctx, s.tx, messages)
	if err != nil {
		return 0, fmt.Errorf("store achievement notification: %w", err)
	}

	s.notifications = append(s.notifications, notify)

	return len(granted), nil
}

func (s *awards) achievementName(row schema.AchievementRow, lang string) string {
	name, err := s.repo.i18n.Localizer(lang).Localize(&i18n.LocalizeConfig{
		DefaultMessage: &i18n.Message{ID: achievementNameMessageIDPrefix + row.Code},
	})
	if err != nil {
		return row.Label
	}

	return name
}

func (s *awards) increment(ctx context.Context, userID int64, metric Metric, tiers []tier) error {
	user, found, err := s.activeUser(ctx, userID)
	if err != nil || !found {
		return err
	}

	var count int64

	_, err = s.tx.Insert(schema.UserAchievementProgressTable).Rows(goqu.Record{
		schema.UserAchievementProgressTableUserIDColName:    userID,
		schema.UserAchievementProgressTableMetricColName:    string(metric),
		schema.UserAchievementProgressTableCountColName:     1,
		schema.UserAchievementProgressTableUpdatedAtColName: schema.Now(),
	}).OnConflict(goqu.DoUpdate(
		schema.UserAchievementProgressTableUserIDColName+","+schema.UserAchievementProgressTableMetricColName,
		goqu.Record{
			schema.UserAchievementProgressTableCountColName: goqu.L(
				"? + 1", schema.UserAchievementProgressTableCountCol,
			),
			schema.UserAchievementProgressTableUpdatedAtColName: schema.Now(),
		},
	)).Returning(schema.UserAchievementProgressTableCountCol).Executor().ScanValContext(ctx, &count)
	if err != nil {
		return fmt.Errorf("achievements.incrementAndGrant: scan result: %w", err)
	}

	for _, rung := range tiers {
		if count < rung.threshold {
			break // ascending; below one rung means below every higher rung too
		}

		if _, err = s.grant(ctx, user, rung.achievementID); err != nil {
			return err
		}
	}

	return nil
}

func (s *Repository) incrementTx(
	ctx context.Context,
	tx *goqu.TxDatabase,
	id int64,
	metric Metric,
	tiers []tier,
) (func(), error) {
	batch := &awards{repo: s, tx: tx}
	if err := batch.increment(ctx, id, metric, tiers); err != nil {
		return nil, err
	}

	return batch.notify, nil
}
