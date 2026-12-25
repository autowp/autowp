package users

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/Nerzal/gocloak/v14"
	"github.com/Nerzal/gocloak/v14/pkg/jwx"
	"github.com/autowp/goautowp/internal/audit"
	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/image/sampler"
	"github.com/autowp/goautowp/internal/image/storage"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/util"
	"github.com/doug-martin/goqu/v9"
	_ "github.com/doug-martin/goqu/v9/dialect/postgres" // enable postgres dialect
	"github.com/doug-martin/goqu/v9/exp"
	"gopkg.in/gographics/imagick.v3/imagick"
)

const (
	inetFunction          = "INET"
	sentMessagesAlias     = "pmf"
	receivedMessagesAlias = "pmt"
)

const (
	baseDailyVotes            = 10
	lastOnlineUpdateThreshold = 5 * time.Second
	UserPhotoMaxFileSize      = 4194304
	UserPhotoMinWidth         = 50
	UserPhotoMinHeight        = 50
)

const deleteUnusedBatchSize = 100

var (
	ErrUserNotFound     = errors.New("user not found")
	ErrFormatNotFound   = errors.New("format not found")
	ErrLanguageNotFound = errors.New("language is not defined")
)

type Claims struct {
	jwx.Claims

	Audience       any            `json:"aud,omitempty"`
	Locale         string         `json:"locale,omitempty"`
	ResourceAccess ResourceAccess `json:"resource_access"`
}

type ResourceAccess struct {
	Autowp AutowpResourceAccess `json:"autowp"`
}

type AutowpResourceAccess struct {
	Roles []string `json:"roles,omitempty"`
}

const KeycloakExternalAccountID = "keycloak"

// TermsVersion is the current revision of the Terms of Service. Bump it whenever the Terms change
// materially: a user whose stored terms_version is below this (or NULL) is asked to accept again
// by the in-app gate. Keep in sync with the "Last updated" date in the frontend terms.component.
const TermsVersion = 1

// ConsentPolicyVersion matches ConsentService.VERSION in the frontend.
const ConsentPolicyVersion = 1

// CreateUserOptions CreateUserOptions.
type CreateUserOptions struct {
	UserName        string `json:"user_name"`
	FirstName       string `json:"first_name"`
	LastName        string `json:"last_name"`
	Email           string `json:"email"`
	Timezone        string `json:"timezone"`
	Language        string `json:"language"`
	Password        string `json:"password"`
	PasswordConfirm string `json:"password_confirm"`
	Captcha         string `json:"captcha"`
}

type UserFields struct {
	ProfileList        bool
	PublicContactsOnly bool
	Email              bool
	Timezone           bool
	Language           bool
	VotesPerDay        bool
	VotesLeft          bool
	RegDate            bool
	LastOnline         bool
	Accounts           bool
	PicturesAdded      bool
	LastIP             bool
	Login              bool
	Contacts           bool
}

type OrderBy int

const (
	OrderByNone OrderBy = iota
	OrderByPicturesTotalDesc
	OrderBySpecsVolumeDesc
	OrderByDeletedName
	OrderByName
	OrderByID
)

// Repository Main Object.
type Repository struct {
	db              *goqu.Database
	languages       map[string]config.LanguageConfig
	keycloak        *gocloak.GoCloak
	keycloakConfig  config.KeycloakConfig
	messageInterval int64
	imageStorage    *storage.Storage
	visits          visitCache
	imports         userImports
}

// UserPreferences object.
type UserPreferences struct {
	BlockedByTarget              bool `db:"blocked_by_target"              json:"blocked_by_target"`
	DisableCommentsNotifications bool `db:"disable_comments_notifications" json:"disable_comments_notifications"`
	Blacklist                    bool `db:"blacklist"                      json:"blacklist"`
}

// NewRepository constructor.
func NewRepository(
	db *goqu.Database,
	languages map[string]config.LanguageConfig,
	keyCloak *gocloak.GoCloak,
	keyCloakConfig config.KeycloakConfig,
	messageInterval int64,
	imageStorage *storage.Storage,
) *Repository {
	return &Repository{
		db:              db,
		languages:       languages,
		keycloak:        keyCloak,
		keycloakConfig:  keyCloakConfig,
		messageInterval: messageInterval,
		imageStorage:    imageStorage,
	}
}

func (s *Repository) User(
	ctx context.Context, options *query.UserListOptions, fields UserFields, orderBy OrderBy,
) (*schema.UsersRow, error) {
	users, _, err := s.Users(ctx, options, fields, orderBy)
	if err != nil {
		return nil, err
	}

	if len(users) == 0 {
		return nil, ErrUserNotFound
	}

	return &users[0], nil
}

func (s *Repository) UserIDByIdentity(ctx context.Context, identity string) (int64, error) {
	var userID int64

	success, err := s.db.From(schema.UserTable).Select(schema.UserTableIDCol).
		Where(schema.UserTableIdentityCol.Eq(identity)).
		ScanValContext(ctx, &userID)
	if err != nil {
		return 0, fmt.Errorf("users.UserIDByIdentity: scan result: %w", err)
	}

	if !success {
		return 0, nil
	}

	return userID, nil
}

func (s *Repository) Users(
	ctx context.Context, options *query.UserListOptions, fields UserFields, orderBy OrderBy,
) ([]schema.UsersRow, *util.Pages, error) {
	var err error

	result := make([]schema.UsersRow, 0)

	var row schema.UsersRow

	valuePtrs := []any{
		&row.ID, &row.Name, &row.Deleted, &row.Identity, &row.LastOnline, &row.Green, &row.SpecsWeight, &row.Img,
		&row.EMail, &row.TermsVersion,
		&row.ContactsPublic,
	}

	alias := query.UserTableAlias
	aliasTable := goqu.T(alias)

	columns := []any{
		aliasTable.Col(schema.UserTableIDColName), aliasTable.Col(schema.UserTableNameColName),
		aliasTable.Col(
			schema.UserTableDeletedColName,
		), aliasTable.Col(schema.UserTableIdentityColName),
		aliasTable.Col(
			schema.UserTableLastOnlineColName,
		), aliasTable.Col(schema.UserTableGreenColName),
		aliasTable.Col(
			schema.UserTableSpecsWeightColName,
		), aliasTable.Col(schema.UserTableImgColName),
		aliasTable.Col(
			schema.UserTableEmailColName,
		), aliasTable.Col(schema.UserTableTermsVersionColName),
		aliasTable.Col(schema.UserTableContactsPublicColName),
	}

	if fields.Contacts {
		valuePtrs = append(valuePtrs, &row.ContactsRevision)
		columns = append(columns, aliasTable.Col(schema.UserTableContactsRevisionColName))
	}

	if !fields.ProfileList {
		valuePtrs = append(valuePtrs, &row.PicturesTotal, &row.SpecsVolume, &row.UUID)
		columns = append(columns, aliasTable.Col(schema.UserTablePicturesTotalColName),
			aliasTable.Col(schema.UserTableSpecsVolumeColName), aliasTable.Col(schema.UserTableUUIDColName))
	}

	if fields.VotesLeft {
		valuePtrs = append(valuePtrs, &row.VotesLeft)
		columns = append(columns, aliasTable.Col(schema.UserTableVotesLeftColName))
	}

	if fields.VotesPerDay {
		valuePtrs = append(valuePtrs, &row.VotesPerDay)
		columns = append(columns, aliasTable.Col(schema.UserTableVotesPerDayColName))
	}

	if fields.Language || !fields.ProfileList {
		valuePtrs = append(valuePtrs, &row.Language)
		columns = append(columns, aliasTable.Col(schema.UserTableLanguageColName))
	}

	if fields.Timezone {
		valuePtrs = append(valuePtrs, &row.Timezone)
		columns = append(columns, aliasTable.Col(schema.UserTableTimezoneColName))
	}

	if fields.RegDate {
		valuePtrs = append(valuePtrs, &row.RegDate)
		columns = append(columns, aliasTable.Col(schema.UserTableRegDateColName))
	}

	if fields.PicturesAdded {
		valuePtrs = append(valuePtrs, &row.PicturesAdded)
		columns = append(columns, aliasTable.Col(schema.UserTablePicturesAddedColName))
	}

	if fields.LastIP {
		valuePtrs = append(valuePtrs, &row.LastIP)
		columns = append(
			columns,
			aliasTable.Col(schema.UserTableLastIPColName),
		)
	}

	if fields.Login {
		valuePtrs = append(valuePtrs, &row.Login)
		columns = append(columns, aliasTable.Col(schema.UserTableLoginColName))
	}

	sqSelect := options.Select(s.db, alias).Select(columns...)

	switch orderBy {
	case OrderByNone:
	case OrderByID:
		sqSelect = sqSelect.Order(aliasTable.Col(schema.UserTableIDColName).Asc())
	case OrderByPicturesTotalDesc:
		sqSelect = sqSelect.Order(
			aliasTable.Col(schema.UserTablePicturesTotalColName).Desc(),
			aliasTable.Col(schema.UserTableIDColName).Asc(),
		)
	case OrderBySpecsVolumeDesc:
		sqSelect = sqSelect.Order(
			aliasTable.Col(schema.UserTableSpecsVolumeColName).Desc(),
			aliasTable.Col(schema.UserTableIDColName).Asc(),
		)
	case OrderByName:
		sqSelect = sqSelect.Order(
			aliasTable.Col(schema.UserTableNameColName).Asc(),
			aliasTable.Col(schema.UserTableIDColName).Asc(),
		)
	case OrderByDeletedName:
		sqSelect = sqSelect.Order(
			aliasTable.Col(schema.UserTableDeletedColName).Asc(),
			aliasTable.Col(schema.UserTableNameColName).Asc(),
			aliasTable.Col(schema.UserTableIDColName).Asc(),
		)
	}

	var pages *util.Pages

	if options.Limit > 0 {
		paginator, err := util.NewPaginator(sqSelect, options.Limit, options.Page)
		if err != nil {
			return nil, nil, fmt.Errorf("users.Users: NewPaginator: %w", err)
		}

		pages, err = paginator.GetPages(ctx)
		if err != nil {
			return nil, nil, fmt.Errorf("users.Users: GetPages: %w", err)
		}

		sqSelect, err = paginator.GetCurrentItems(ctx)
		if err != nil {
			return nil, nil, fmt.Errorf("users.Users: GetCurrentItems: %w", err)
		}
	} else if options.MaxRows > 0 {
		sqSelect = sqSelect.Limit(uint(options.MaxRows))
	}

	rows, err := sqSelect.Executor().QueryContext(ctx) //nolint:sqlclosecheck // Deferred util.Close handles rows.
	if errors.Is(err, sql.ErrNoRows) {
		return result, pages, nil
	}

	if err != nil {
		return nil, nil, fmt.Errorf("users.Users: query rows: %w", err)
	}

	defer util.Close(rows)

	for rows.Next() {
		err = rows.Scan(valuePtrs...)
		if err != nil {
			return nil, nil, fmt.Errorf("users.Users: scan row: %w", err)
		}

		result = append(result, row)
	}

	if err = rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("users.Users: iterate rows: %w", err)
	}

	if fields.Contacts {
		if err = s.fillContacts(ctx, result, fields.PublicContactsOnly); err != nil {
			return nil, nil, err
		}
	}

	return result, pages, nil
}

// ResetDailyVotes computes and applies both values in one statement. Inactive
// users keep their current daily limit, but receive the same refill as before.
func (s *Repository) ResetDailyVotes(ctx context.Context) (int64, error) {
	avg := s.db.Select(goqu.COALESCE(goqu.AVG(schema.CommentMessageTableVoteCol), 0)).
		From(schema.CommentMessageTable).
		Where(schema.CommentMessageTableAuthorIDCol.Eq(schema.UserTableIDCol), schema.CommentMessageTableVoteCol.Neq(0))

	const limitsAlias, dailyAlias = "limits", "daily"

	pictures := s.db.Select(goqu.COUNT(goqu.Star())).From(schema.PictureTable).
		Where(schema.PictureTableOwnerIDCol.Eq(schema.UserTableIDCol),
			schema.PictureTableStatusCol.Eq(schema.PictureStatusAccepted))
	active := schema.UserTableLastOnlineCol.Gt(goqu.L("NOW() - INTERVAL '3 MONTH'"))
	limit := goqu.L("GREATEST(0, ROUND(? + COALESCE(EXTRACT(YEAR FROM AGE(?)), 0) + (?) + (?) / 100.0))",
		baseDailyVotes, schema.UserTableRegDateCol, avg, pictures)
	daily := goqu.Case().When(active, limit).Else(schema.UserTableVotesPerDayCol)
	limits := s.db.From(schema.UserTable).Select(schema.UserTableIDCol, daily.As(dailyAlias)).
		Where(schema.UserTableDeletedCol.IsFalse(),
			goqu.Or(active, schema.UserTableVotesLeftCol.Neq(schema.UserTableVotesPerDayCol))).
		As(limitsAlias)
	source := goqu.T(limitsAlias)

	return execRowsAffected(ctx, s.db.Update(schema.UserTable).From(limits).
		Set(goqu.Record{
			schema.UserTableVotesLeftColName:   source.Col(dailyAlias),
			schema.UserTableVotesPerDayColName: source.Col(dailyAlias),
		}).Where(schema.UserTableDeletedCol.IsFalse(), schema.UserTableIDCol.Eq(source.Col(schema.UserTableIDColName))),
	)
}

func InvalidateSpecsVolumeTx(ctx context.Context, tx *goqu.TxDatabase, userID int64) error {
	_, err := tx.Update(schema.UserTable).Set(goqu.Record{schema.UserTableSpecsVolumeValidColName: false}).
		Where(schema.UserTableIDCol.Eq(userID)).Executor().ExecContext(ctx)

	return errutil.Wrap(err, "invalidate specs volume")
}

// InvalidateAllSpecsVolumes marks every non-deleted user's specs_volume as
// stale. One-off backfill for users whose specs_volume was frozen by a bug
// where attrs_user_values changes never invalidated it (see
// InvalidateSpecsVolume); the next UpdateSpecsVolumes call recomputes
// everyone marked here.
func (s *Repository) InvalidateAllSpecsVolumes(ctx context.Context) error {
	_, err := s.db.Update(schema.UserTable).Set(goqu.Record{
		schema.UserTableSpecsVolumeValidColName: false,
	}).Where(schema.UserTableDeletedCol.IsFalse()).Executor().ExecContext(ctx)

	return errutil.Wrap(err, "users.InvalidateAllSpecsVolumes: execute statement")
}

func (s *Repository) UpdateSpecsVolumes(ctx context.Context) error {
	var lastID int64
	for {
		next, err := s.updateVolumeBatch(ctx, lastID)
		if err != nil {
			return err
		}

		if next == lastID {
			return nil
		}

		lastID = next
	}
}

func (s *Repository) ExportUsersToKeycloak(ctx context.Context) error {
	var ids []int64

	err := s.db.Select(schema.UserTableIDCol).From(schema.UserTable).Where(
		schema.UserTableDeletedCol.IsFalse(), schema.UserTableUUIDCol.IsNull(),
		goqu.Or(
			schema.Length(schema.UserTableLoginCol).Gt(0),
			schema.Length(schema.UserTableEmailCol).Gt(0),
			schema.Length(schema.UserTableEmailToCheckCol).Gt(0),
		),
	).Order(schema.UserTableIDCol.Desc()).ScanValsContext(ctx, &ids)
	if err != nil {
		return fmt.Errorf("users.ExportUsersToKeycloak: scan rows: %w", err)
	}

	for _, userID := range ids {
		guid, err := s.ensureUserExportedToKeycloak(ctx, userID)
		if err != nil {
			logging.Debugf("Error exporting user %d", userID)

			return err
		}

		if guid != "" {
			logging.Debugf("User %d exported to keycloak as %s", userID, guid)
		}
	}

	return nil
}

func (s *Repository) SetDisableUserCommentsNotifications(
	ctx context.Context,
	userID, toUserID int64,
	disabled bool,
) error {
	return s.setUserPreference(ctx, userID, toUserID, schema.UserUserPreferencesTableDCNColName, disabled)
}

// SetUserBlacklist adds toUserID to userID's blacklist (or removes it). A blacklisted user
// cannot send userID personal messages, and userID stops receiving reply-comment notifications
// caused by that user.
func (s *Repository) SetUserBlacklist(
	ctx context.Context,
	userID, toUserID int64,
	blacklisted bool,
) error {
	return s.setUserPreference(ctx, userID, toUserID, schema.UserUserPreferencesTableBlacklistColName, blacklisted)
}

func (s *Repository) UserPreferences(ctx context.Context, userID, toUserID int64) (*UserPreferences, error) {
	var row UserPreferences

	reverse := schema.UserUserPreferencesTable.As("reverse_pref")
	blocked := schema.UserUserPreferencesTableBlacklistColName
	disabled := schema.UserUserPreferencesTableDCNColName

	found, err := s.db.From(schema.UserTable).Select(
		goqu.COALESCE(schema.UserUserPreferencesTableDCNCol, false).As(disabled),
		goqu.COALESCE(schema.UserUserPreferencesTableBlacklistCol, false).As(blocked),
		goqu.COALESCE(reverse.Col(blocked), false).As("blocked_by_target"),
	).LeftJoin(schema.UserUserPreferencesTable, goqu.On(
		schema.UserUserPreferencesTableUserIDCol.Eq(userID),
		schema.UserUserPreferencesTableToUserIDCol.Eq(schema.UserTableIDCol),
	)).LeftJoin(reverse, goqu.On(
		reverse.Col(schema.UserUserPreferencesTableUserIDColName).Eq(schema.UserTableIDCol),
		reverse.Col(schema.UserUserPreferencesTableToUserIDColName).Eq(userID),
	)).
		Where(schema.UserTableIDCol.Eq(toUserID), schema.UserTableDeletedCol.IsFalse()).ScanStructContext(ctx, &row)
	if err != nil {
		return nil, fmt.Errorf("read user preferences: %w", err)
	}

	if !found {
		return nil, ErrUserNotFound
	}

	return &row, nil
}

func IncForumTopicsTx(ctx context.Context, tx *goqu.TxDatabase, userID int64) error {
	_, err := tx.Update(schema.UserTable).
		Set(incForumTopicsRecord()).
		Where(schema.UserTableIDCol.Eq(userID)).
		Executor().ExecContext(ctx)

	return errutil.Wrap(err, "users.IncForumTopics: execute statement")
}

func RecordMessageTx(ctx context.Context, tx *goqu.TxDatabase, userID int64, forum bool) error {
	record := touchLastMessageRecord()
	if forum {
		record = incForumMessagesRecord()
	}

	_, err := tx.Update(schema.UserTable).
		Set(record).
		Where(schema.UserTableIDCol.Eq(userID)).
		Executor().
		ExecContext(ctx)

	return errutil.Wrap(err, "record user message")
}

func (s *Repository) NextMessageTime(ctx context.Context, tx *goqu.TxDatabase, userID int64) (time.Time, error) {
	if s.messageInterval <= 0 {
		return time.Time{}, nil
	}

	st := struct {
		LastMessageTime   sql.NullTime `db:"last_message_time"`
		RegDate           sql.NullTime `db:"reg_date"`
		MessagingInterval int64        `db:"messaging_interval"`
	}{}

	success, err := tx.Select(
		schema.UserTableLastMessageTimeCol,
		schema.UserTableRegDateCol,
		schema.UserTableMessagingIntervalCol,
	).
		From(schema.UserTable).
		Where(schema.UserTableIDCol.Eq(userID)).
		ScanStructContext(ctx, &st)
	if err != nil {
		return time.Time{}, fmt.Errorf("users.NextMessageTime: scan result: %w", err)
	}

	if !success {
		return time.Time{}, nil
	}

	if st.LastMessageTime.Valid {
		st.MessagingInterval = s.messagingInterval(st.RegDate.Time, st.MessagingInterval)
		if st.MessagingInterval > 0 {
			interval := time.Second * time.Duration(st.MessagingInterval)

			return st.LastMessageTime.Time.Add(interval), nil
		}
	}

	return time.Time{}, nil
}

func (s *Repository) RegisterVisit(ctx context.Context, userID int64, ip net.IP) error {
	// Own the bytes while this call may wait behind another visit for the user.
	ip = slices.Clone(ip)

	return s.visits.register(ctx, userID, ip.String(), func(ctx context.Context) (time.Time, error) {
		return s.registerVisit(ctx, userID, ip)
	})
}

func (s *Repository) UserLanguage(ctx context.Context, userID int64) (string, error) {
	language := ""

	success, err := s.db.Select(schema.UserTableLanguageCol).
		From(schema.UserTable).
		Where(schema.UserTableIDCol.Eq(userID)).
		ScanValContext(ctx, &language)
	if err != nil {
		return "", fmt.Errorf("users.UserLanguage: scan result: %w", err)
	}

	if !success {
		return "", ErrUserNotFound
	}

	return language, nil
}

func (s *Repository) RefreshPicturesCount(ctx context.Context, userID int64) error {
	_, err := s.db.Update(schema.UserTable).Set(goqu.Record{
		schema.UserTablePicturesTotalColName: s.db.Select(goqu.COUNT(goqu.Star())).
			From(schema.PictureTable).
			Where(
				schema.PictureTableOwnerIDCol.Eq(userID),
				schema.PictureTableStatusCol.Eq(schema.PictureStatusAccepted),
			),
	}).
		Where(schema.UserTableIDCol.Eq(userID)).Executor().ExecContext(ctx)

	return errutil.Wrap(err, "users.RefreshPicturesCount: execute statement")
}

func (s *Repository) UserAccounts(
	ctx context.Context, userID int64,
) ([]*schema.UserAccountRow, *string, error) {
	var rows []struct {
		schema.UserAccountRow

		Email *string `db:"email"`
	}

	err := s.db.From(schema.UserAccountTable).
		Select(schema.UserAccountTable.All(), schema.UserTableEmailCol.As("email")).
		Join(schema.UserTable, goqu.On(schema.UserTableIDCol.Eq(schema.UserAccountTableUserIDCol))).
		Where(schema.UserAccountTableUserIDCol.Eq(userID)).
		Order(schema.UserAccountTableIDCol.Asc()).
		ScanStructsContext(ctx, &rows)
	if err != nil {
		return nil, nil, fmt.Errorf("users.UserAccounts: %w", err)
	}

	accounts := make([]*schema.UserAccountRow, len(rows))

	var email *string

	for i := range rows {
		accounts[i] = &rows[i].UserAccountRow
		email = rows[i].Email
	}

	return accounts, email, nil
}

func (s *Repository) DeletePhoto(ctx context.Context, userID, actor int64) (bool, error) {
	row, err := s.User(ctx, &query.UserListOptions{ID: userID}, UserFields{}, OrderByNone)
	if err != nil {
		return false, err
	}

	if row.Img == nil {
		return false, nil
	}

	return s.deletePhotoIfCurrent(ctx, userID, actor, *row.Img)
}

func (s *Repository) SetUserPhoto(ctx context.Context, userID int64, file io.ReadSeeker) error {
	if userID <= 0 {
		return sql.ErrNoRows
	}

	user, err := s.User(ctx, &query.UserListOptions{
		ID:      userID,
		Deleted: util.BoolPtr(false),
	}, UserFields{}, OrderByNone)
	if err != nil {
		return err
	}

	format := s.imageStorage.Format("photo")
	if format == nil {
		return ErrFormatNotFound
	}

	mw := imagick.NewMagickWand()
	defer mw.Destroy()

	imgBytes, err := io.ReadAll(file)
	if err != nil {
		return fmt.Errorf("users.SetUserPhoto: ReadAll: %w", err)
	}

	err = mw.ReadImageBlob(imgBytes)
	if err != nil {
		return fmt.Errorf("users.SetUserPhoto: ReadImageBlob: %w", err)
	}

	imageSampler := s.imageStorage.Sampler()

	mwConverted, err := imageSampler.ConvertImage(mw, sampler.Crop{}, *format)
	if err != nil {
		return fmt.Errorf("users.SetUserPhoto: ConvertImage: %w", err)
	}

	defer mwConverted.Destroy()

	replacement := storage.Replacement{
		Table:  schema.UserTable,
		Column: schema.UserTableImgColName,
		Owner: goqu.And(
			schema.UserTableIDCol.Eq(user.ID),
			schema.UserTableDeletedCol.IsFalse(),
		),
		NotFound: ErrUserNotFound,
	}

	_, err = s.imageStorage.AddImageFromImagick(
		ctx,
		mwConverted,
		"user",
		storage.GenerateOptions{Attach: replacement.Attach},
	)
	if err != nil {
		return fmt.Errorf("save avatar: %w", err)
	}

	if err := replacement.Cleanup(ctx, s.imageStorage); err != nil {
		logging.Errorf("clean up replaced avatar for user %d: %s", userID, err)
	}

	return nil
}

func (s *Repository) DeleteUnused(ctx context.Context) error {
	var ids []int64

	err := unusedUsers(s.db.From(schema.UserTable).Select(schema.UserTableIDCol)).
		Order(schema.UserTableIDCol.Asc()).
		Limit(deleteUnusedBatchSize).
		ScanValsContext(ctx, &ids)
	if err != nil {
		return fmt.Errorf("users.DeleteUnused: scan rows: %w", err)
	}

	for _, id := range ids {
		deleted, err := s.deleteUser(ctx, id, 0, true)
		if err != nil {
			return err
		}

		if deleted {
			logging.Warnf("Deleted unused user %d", id)
		}
	}

	return nil
}

func inactivityCutoff() exp.LiteralExpression {
	return goqu.L("NOW() - INTERVAL '2 YEAR'")
}

func unusedUsers(query *goqu.SelectDataset) *goqu.SelectDataset {
	return query.
		LeftJoin(schema.AttrsUserValuesTable, goqu.On(schema.UserTableIDCol.Eq(schema.AttrsUserValuesTableUserIDCol))).
		LeftJoin(schema.CommentMessageTable, goqu.On(schema.UserTableIDCol.Eq(schema.CommentMessageTableAuthorIDCol))).
		LeftJoin(schema.ForumsTopicsTable, goqu.On(schema.UserTableIDCol.Eq(schema.ForumsTopicsTableAuthorIDCol))).
		LeftJoin(schema.PictureTable, goqu.On(schema.UserTableIDCol.Eq(schema.PictureTableOwnerIDCol))).
		LeftJoin(schema.VotingVariantVoteTable, goqu.On(
			schema.UserTableIDCol.Eq(schema.VotingVariantVoteTableUserIDCol),
		)).
		LeftJoin(schema.PersonalMessageTable.As(sentMessagesAlias), goqu.On(
			schema.UserTableIDCol.Eq(goqu.T(sentMessagesAlias).Col(schema.PersonalMessageTableFromUserIDColName)),
		)).
		LeftJoin(schema.PersonalMessageTable.As(receivedMessagesAlias), goqu.On(
			schema.UserTableIDCol.Eq(goqu.T(receivedMessagesAlias).Col(schema.PersonalMessageTableToUserIDColName)),
		)).
		LeftJoin(schema.LogEventTable, goqu.On(schema.UserTableIDCol.Eq(schema.LogEventTableUserIDCol))).
		Where(
			schema.UserTableDeletedCol.IsFalse(),
			schema.UserTableLastOnlineCol.Lt(inactivityCutoff()),
			schema.AttrsUserValuesTableUserIDCol.IsNull(),
			schema.CommentMessageTableAuthorIDCol.IsNull(),
			schema.ForumsTopicsTableAuthorIDCol.IsNull(),
			schema.PictureTableOwnerIDCol.IsNull(),
			schema.VotingVariantVoteTableUserIDCol.IsNull(),
			goqu.T(sentMessagesAlias).Col(schema.PersonalMessageTableFromUserIDColName).IsNull(),
			goqu.T(receivedMessagesAlias).Col(schema.PersonalMessageTableToUserIDColName).IsNull(),
			schema.LogEventTableUserIDCol.IsNull(),
		)
}

// ipRetentionMonths is how long a poster's IP address is kept on their contributions before
// AnonymizeOldContentIPs clears it. It is a moderation aid (ban-evasion, sock-puppets) whose
// value decays within weeks, so the privacy policy commits to at most six months.
const ipRetentionMonths = 6

// AnonymizeOldContentIPs nulls the IP address recorded against comments, pictures and forum
// topics older than ipRetentionMonths. Run daily from SchedulerDaily; returns the number of
// rows changed across all three tables.
func (s *Repository) AnonymizeOldContentIPs(ctx context.Context) (int64, error) {
	cutoff := goqu.L("NOW() - make_interval(months => ?)", ipRetentionMonths)

	commentsAffected, err := execRowsAffected(ctx, s.db.Update(schema.CommentMessageTable).
		Set(goqu.Record{schema.CommentMessageTableIPColName: nil}).
		Where(schema.CommentMessageTableIPCol.IsNotNull(), schema.CommentMessageTableDatetimeCol.Lt(cutoff)))
	if err != nil {
		return 0, err
	}

	picturesAffected, err := execRowsAffected(ctx, s.db.Update(schema.PictureTable).
		Set(goqu.Record{schema.PictureTableIPColName: nil}).
		Where(schema.PictureTableIPCol.IsNotNull(), schema.PictureTableCreatedAtCol.Lt(cutoff)))
	if err != nil {
		return 0, err
	}

	topicsAffected, err := execRowsAffected(ctx, s.db.Update(schema.ForumsTopicsTable).
		Set(goqu.Record{schema.ForumsTopicsTableAuthorIPColName: nil}).
		Where(schema.ForumsTopicsTableAuthorIPCol.IsNotNull(), schema.ForumsTopicsTableCreatedAtCol.Lt(cutoff)))
	if err != nil {
		return 0, err
	}

	return commentsAffected + picturesAffected + topicsAffected, nil
}

func execRowsAffected(ctx context.Context, upd *goqu.UpdateDataset) (int64, error) {
	res, err := upd.Executor().ExecContext(ctx)
	if err != nil {
		return 0, fmt.Errorf("users.execRowsAffected: execute statement: %w", err)
	}

	result, err := res.RowsAffected()

	return result, errutil.Wrap(err, "users.execRowsAffected: read affected row count")
}

func IncrementUploadsTx(ctx context.Context, tx *goqu.TxDatabase, id int64) error {
	_, err := tx.Update(schema.UserTable).
		Set(goqu.Record{
			schema.UserTablePicturesAddedColName: goqu.L("? + 1", schema.UserTablePicturesAddedCol),
		}).
		Where(schema.UserTableIDCol.Eq(id)).
		Executor().ExecContext(ctx)

	return errutil.Wrap(err, "users.IncrementUploads: execute statement")
}

// RecordConsent appends the user's current cookie-consent choice to user_consent_log. The table
// is append-only: one row per decision, kept for GDPR Art. 7(1) accountability.
func (s *Repository) RecordConsent(ctx context.Context, userID int64, analytics bool, policyVersion int32) error {
	_, err := s.db.Insert(schema.UserConsentLogTable).Rows(goqu.Record{
		schema.UserConsentLogTableUserIDColName:        userID,
		schema.UserConsentLogTableAnalyticsColName:     analytics,
		schema.UserConsentLogTablePolicyVersionColName: policyVersion,
	}).Executor().ExecContext(ctx)

	return errutil.Wrap(err, "users.RecordConsent: execute statement")
}

// AcceptTerms records that the user has accepted the current TermsVersion of the Terms of Service.
// Retrying a successful acceptance must preserve its timestamp.
func (s *Repository) AcceptTerms(ctx context.Context, userID int64) error {
	active := goqu.And(schema.UserTableIDCol.Eq(userID), schema.UserTableDeletedCol.IsFalse())
	version := schema.UserTableTermsVersionCol

	affected, err := execRowsAffected(ctx, s.db.Update(schema.UserTable).Set(goqu.Record{
		schema.UserTableTermsVersionColName:    TermsVersion,
		schema.UserTableTermsAcceptedAtColName: schema.Now(),
	}).Where(active, goqu.Or(version.IsNull(), version.Lt(TermsVersion))))
	if err != nil || affected > 0 {
		return err
	}

	var accepted bool

	found, err := s.db.From(schema.UserTable).Where(active).Select(goqu.V(true)).ScanValContext(ctx, &accepted)
	if err != nil {
		return fmt.Errorf("check accepted terms: %w", err)
	}

	if !found {
		return ErrUserNotFound
	}

	return nil
}

// consentLogRetentionYears is how long a consent record is kept. It survives account deletion
// (Art. 17(3)(e): defence of legal claims), but not forever - a complaint that old is out of time.
const consentLogRetentionYears = 3

// PurgeOldConsentLog deletes consent records older than consentLogRetentionYears. Run daily from
// SchedulerDaily; returns the number of rows removed.
func (s *Repository) PurgeOldConsentLog(ctx context.Context) (int64, error) {
	res, err := s.db.Delete(schema.UserConsentLogTable).
		Where(schema.UserConsentLogTableCreatedAtCol.Lt(
			goqu.L("NOW() - make_interval(years => ?)", consentLogRetentionYears),
		)).
		Executor().ExecContext(ctx)
	if err != nil {
		return 0, fmt.Errorf("users.PurgeOldConsentLog: execute statement: %w", err)
	}

	result, err := res.RowsAffected()

	return result, errutil.Wrap(err, "users.PurgeOldConsentLog: read affected row count")
}

func incForumTopicsRecord() goqu.Record {
	r := incForumMessagesRecord()
	r[schema.UserTableForumsTopicsColName] = goqu.L(schema.UserTableForumsTopicsColName + " + 1")

	return r
}

func incForumMessagesRecord() goqu.Record {
	r := touchLastMessageRecord()
	r[schema.UserTableForumsMessagesColName] = goqu.L(
		schema.UserTableForumsMessagesColName + " + 1",
	)

	return r
}

func touchLastMessageRecord() goqu.Record {
	return goqu.Record{schema.UserTableLastMessageTimeColName: schema.Now()}
}

func fullName(firstName, lastName, username string) string {
	result := strings.TrimSpace(firstName + " " + lastName)
	if len(result) == 0 {
		result = username
	}

	return result
}

func (s *Repository) messagingInterval(regDate time.Time, messagingInterval int64) int64 {
	if regDate.IsZero() {
		return s.messageInterval
	}

	tenDaysBefore := time.Now().AddDate(0, 0, -10)
	if tenDaysBefore.After(regDate) {
		return messagingInterval
	}

	return util.Max(messagingInterval, s.messageInterval)
}

func (s *Repository) setUserPreference(ctx context.Context, userID, toUserID int64, column string, value bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin preference change: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	// Lock both accounts in ID order. Sends lock the recipient FOR SHARE.
	var ids []int64

	query := tx.From(schema.UserTable).Select(schema.UserTableIDCol).
		Where(schema.UserTableIDCol.In(userID, toUserID))
	if value {
		query = query.Where(schema.UserTableDeletedCol.IsFalse())
	} else {
		// Allow removal of a stale preference for a deleted target.
		query = query.Where(goqu.Or(schema.UserTableDeletedCol.IsFalse(), schema.UserTableIDCol.Eq(toUserID)))
	}

	err = query.Order(schema.UserTableIDCol.Asc()).ForNoKeyUpdate(goqu.Wait).ScanValsContext(ctx, &ids)
	if err != nil {
		return fmt.Errorf("lock preference accounts: %w", err)
	}

	if len(ids) != 2 {
		return ErrUserNotFound
	}

	owner, target := schema.UserUserPreferencesTableUserIDColName, schema.UserUserPreferencesTableToUserIDColName

	change := tx.Update(schema.UserUserPreferencesTable).Set(goqu.Record{column: false}).Where(
		schema.UserUserPreferencesTableUserIDCol.Eq(userID), schema.UserUserPreferencesTableToUserIDCol.Eq(toUserID),
		schema.UserUserPreferencesTable.Col(column).IsTrue()).Executor()
	if value {
		change = tx.Insert(schema.UserUserPreferencesTable).
			Rows(goqu.Record{owner: userID, target: toUserID, column: true}).
			OnConflict(goqu.DoUpdate(owner+", "+target, goqu.Record{column: true})).
			Executor()
	}

	if _, err = change.ExecContext(ctx); err != nil {
		return fmt.Errorf("write preference: %w", err)
	}

	return errutil.Wrap(tx.Commit(), "commit preference change")
}

// fillContacts loads user_contact rows for the given users and attaches them to each row's
// Contacts slice, ordered by platform id for a stable render.
func (s *Repository) fillContacts(ctx context.Context, rows []schema.UsersRow, publicOnly bool) error {
	ids := make([]int64, 0, len(rows))
	for i := range rows {
		if !publicOnly || rows[i].ContactsPublic {
			ids = append(ids, rows[i].ID)
		}
	}

	if len(ids) == 0 {
		return nil
	}

	var contacts []schema.UserContactRow

	query := s.db.Select(
		schema.UserContactTableUserIDCol,
		schema.UserContactTablePlatformCol,
		schema.UserContactTableUsernameCol,
	).
		From(schema.UserContactTable).
		Where(schema.UserContactTableUserIDCol.In(ids)).
		Order(
			schema.UserContactTableUserIDCol.Asc(),
			schema.UserContactTablePlatformCol.Asc(),
		)
	if publicOnly {
		query = query.InnerJoin(
			schema.UserTable,
			goqu.On(
				schema.UserTableIDCol.Eq(schema.UserContactTableUserIDCol),
				schema.UserTable.Col(schema.UserTableContactsPublicColName).IsTrue(),
			),
		)
	}

	err := query.ScanStructsContext(ctx, &contacts)
	if err != nil {
		return fmt.Errorf("users.fillContacts: scan rows: %w", err)
	}

	byUser := make(map[int64][]schema.UserContactRow, len(rows))
	for _, contact := range contacts {
		byUser[contact.UserID] = append(byUser[contact.UserID], contact)
	}

	for i := range rows {
		rows[i].Contacts = byUser[rows[i].ID]
	}

	return nil
}

func (s *Repository) registerVisit(ctx context.Context, userID int64, ip net.IP) (time.Time, error) {
	st := struct {
		LastOnline sql.NullTime `db:"last_online"`
		LastIP     *net.IP      `db:"last_ip"`
	}{}

	success, err := s.db.Select(schema.UserTableLastOnlineCol, schema.UserTableLastIPCol).
		From(schema.UserTable).
		Where(schema.UserTableIDCol.Eq(userID), schema.UserTableDeletedCol.IsFalse()).
		ScanStructContext(ctx, &st)
	if err != nil {
		return time.Time{}, fmt.Errorf("users.registerVisit: scan result: %w", err)
	}

	if !success {
		return time.Time{}, nil
	}

	now := time.Now()
	until := st.LastOnline.Time.Add(lastOnlineUpdateThreshold)
	set := goqu.Record{}

	if !st.LastOnline.Valid ||
		until.Before(now) {
		set[schema.UserTableLastOnlineColName] = schema.Now()
		until = now.Add(lastOnlineUpdateThreshold)
	}

	if ip != nil && (st.LastIP == nil || !st.LastIP.Equal(ip)) {
		set[schema.UserTableLastIPColName] = goqu.Func(inetFunction, ip.String())
	}

	if len(set) > 0 {
		_, err = s.db.Update(schema.UserTable).
			Set(set).
			Where(schema.UserTableIDCol.Eq(userID), schema.UserTableDeletedCol.IsFalse()).
			Executor().
			ExecContext(ctx)
		if err != nil {
			return time.Time{}, fmt.Errorf("users.registerVisit: execute statement: %w", err)
		}
	}

	// A recent database timestamp keeps its existing deadline. In particular,
	// an IP-only change must not postpone the next last_online update.
	if maximum := now.Add(lastOnlineUpdateThreshold); until.After(maximum) {
		until = maximum
	}

	return until, nil
}

func (s *Repository) deletePhotoIfCurrent(ctx context.Context, userID, actor int64, imageID int) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin avatar removal: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.Update(schema.UserTable).Set(goqu.Record{schema.UserTableImgColName: nil}).
		Where(schema.UserTableIDCol.Eq(userID), schema.UserTableImgCol.Eq(imageID)).Executor().ExecContext(ctx)
	if err != nil {
		return false, fmt.Errorf("detach avatar: %w", err)
	}

	count, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("check avatar deletion: %w", err)
	}

	if count == 0 {
		return false, nil
	}

	if err := audit.AddTx(
		ctx,
		tx,
		audit.Event{
			UserID:  actor,
			Message: fmt.Sprintf("Удаление фотографии пользователя №%d", userID),
			Users:   []int64{userID},
		},
	); err != nil {
		return false, fmt.Errorf("record avatar removal: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit avatar removal: %w", err)
	}

	if err := s.imageStorage.RemoveDetached(ctx, imageID); err != nil {
		logging.Errorf("remove detached avatar %d of user %d: %s", imageID, userID, err)
	}

	return true, nil
}

func (s *Repository) updateVolumeBatch(ctx context.Context, lastID int64) (int64, error) {
	const batchSize = 250

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin specs volume batch: %w", err)
	}

	defer func() { _ = tx.Rollback() }()

	var ids []int64

	err = tx.From(schema.UserTable).Select(schema.UserTableIDCol).
		Where(schema.UserTableIDCol.Gt(lastID), schema.UserTableSpecsVolumeValidCol.IsFalse(),
			schema.UserTableDeletedCol.IsFalse()).
		Order(schema.UserTableIDCol.Asc()).Limit(batchSize).ForNoKeyUpdate(goqu.Wait).ScanValsContext(ctx, &ids)
	if err != nil {
		return 0, fmt.Errorf("lock stale volumes: %w", err)
	}

	if len(ids) == 0 {
		return lastID, nil
	}
	// Count after the locks are held. Concurrent writes either become visible
	// here or invalidate the volume after this transaction commits.
	count := tx.From(schema.AttrsUserValuesTable).Select(goqu.COUNT(goqu.Star())).
		Where(schema.AttrsUserValuesTableUserIDCol.Eq(schema.UserTableIDCol))

	_, err = tx.Update(schema.UserTable).Set(goqu.Record{
		schema.UserTableSpecsVolumeColName: count, schema.UserTableSpecsVolumeValidColName: true,
	}).Where(schema.UserTableIDCol.In(ids)).Executor().ExecContext(ctx)
	if err != nil {
		return 0, fmt.Errorf("update specs volumes: %w", err)
	}

	return ids[len(ids)-1], errutil.Wrap(tx.Commit(), "commit specs volume batch")
}
