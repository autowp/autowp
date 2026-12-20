package users

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/util"
	"github.com/doug-martin/goqu/v9"
	"golang.org/x/sync/singleflight"
)

const (
	userImportTimeout         = 10 * time.Second
	userImportCacheTTL        = 5 * time.Second
	userImportCacheMaxEntries = 10000
)

var errUnexpectedImportResult = errors.New("unexpected user import result")

// Only values that affect database synchronization participate in equality.
// Roles are still taken from each verified token by Auth.ValidateToken.
type userImportInput struct {
	uuid     string
	email    string
	name     string
	ip       string
	green    bool
	locale   string
	timezone string
}

type userImportResult struct {
	input    userImportInput
	id       int64
	revision uint64
}

type userImportCacheEntry struct {
	input userImportInput
	id    int64
	until time.Time
}

// User IDs are cached only after successful profile synchronization. Token
// verification and authorization roles stay outside this process-local cache.
// A revision change prevents an in-flight import from repopulating invalidated data.
type userImports struct {
	group    singleflight.Group
	mutex    sync.Mutex
	entries  map[string]userImportCacheEntry
	revision uint64
}

func (s *userImports) ensure(
	ctx context.Context, input userImportInput,
	importUser func(context.Context, userImportInput) (int64, error),
) (int64, error) {
	for {
		if err := ctx.Err(); err != nil {
			return 0, fmt.Errorf("users.ensure: %w", err)
		}

		pending := s.group.DoChan(input.uuid, func() (any, error) {
			return s.synchronize(ctx, input, importUser)
		})

		select {
		case <-ctx.Done():
			return 0, errutil.Wrap(ctx.Err(), "users.ensure")
		case completed := <-pending:
			result, ok := completed.Val.(userImportResult)
			if !ok {
				return 0, errUnexpectedImportResult
			}

			if result.input != input {
				// A request with different claims/IP must apply its own update after
				// the current synchronization, rather than reusing its result or error.
				continue
			}

			s.mutex.Lock()
			current := result.revision == s.revision
			s.mutex.Unlock()

			if !current {
				continue
			}

			return result.id, completed.Err
		}
	}
}

func (s *Repository) EnsureUserImported(
	ctx context.Context,
	claims Claims,
	ip net.IP,
) (int64, error) {
	locale := strings.ToLower(claims.Locale)

	language, ok := s.languages[locale]
	if !ok {
		locale = schema.EnglishLanguageCode
		language, ok = s.languages[schema.EnglishLanguageCode]
	}

	if !ok {
		return 0, fmt.Errorf("%w: `%s`", ErrLanguageNotFound, locale)
	}

	input := userImportInput{
		uuid:     claims.Subject,
		email:    claims.Email,
		name:     fullName(claims.GivenName, claims.FamilyName, claims.PreferredUsername),
		ip:       ip.String(),
		green:    util.Contains(claims.ResourceAccess.Autowp.Roles, RoleGreenUser),
		locale:   locale,
		timezone: language.Timezone,
	}

	return s.imports.ensure(ctx, input, s.ensureUserImported)
}

func (s *Repository) ensureUserImported(ctx context.Context, input userImportInput) (int64, error) {
	logging.Debugf("Ensure user `%s` imported", input.uuid)

	// Common path: the user was already imported. Update the mutable fields with a
	// plain UPDATE, which does not touch the `id` identity sequence. An
	// `INSERT ... ON CONFLICT DO UPDATE` would advance the sequence on every call
	// (Postgres evaluates the identity default before detecting the conflict).
	var userID int64

	found, err := s.db.Update(schema.UserTable).
		Set(goqu.Record{
			// Mark a returning user active before the separate visit update.
			schema.UserTableLastOnlineColName: goqu.Case().
				When(schema.UserTableLastOnlineCol.Lt(inactivityCutoff()), schema.Now()).
				Else(schema.UserTableLastOnlineCol),
			schema.UserTableEmailColName:  input.email,
			schema.UserTableNameColName:   input.name,
			schema.UserTableLastIPColName: goqu.Func(inetFunction, input.ip),
			schema.UserTableGreenColName:  input.green,
		}).
		Where(schema.UserTableUUIDCol.Eq(input.uuid), schema.UserTableDeletedCol.IsFalse()).
		Returning(schema.UserTableIDColName).
		Executor().ScanValContext(ctx, &userID)
	if err != nil {
		return 0, fmt.Errorf("users.ensureUserImported: scan result: %w", err)
	}

	if found {
		return userID, nil
	}

	// A new user has no contributions or account age. Write the initial
	// weight and votes in the insert only, never on a concurrent login.
	return s.insertUser(ctx, input)
}

func (s *Repository) insertUser(ctx context.Context, input userImportInput) (int64, error) {
	const initialSpecsWeight = 1.5

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin registration: %w", err)
	}

	defer func() { _ = tx.Rollback() }()

	var userID int64

	success, err := tx.Insert(schema.UserTable).
		Rows(goqu.Record{
			schema.UserTableSpecsWeightColName:    initialSpecsWeight,
			schema.UserTableVotesPerDayColName:    baseDailyVotes,
			schema.UserTableVotesLeftColName:      baseDailyVotes,
			schema.UserTableLoginColName:          nil,
			schema.UserTableEmailColName:          input.email,
			schema.UserTablePasswordColName:       nil,
			schema.UserTableEmailToCheckColName:   nil,
			schema.UserTableHideEmailColName:      true,
			schema.UserTableEmailCheckCodeColName: nil,
			schema.UserTableNameColName:           input.name,
			schema.UserTableRegDateColName:        schema.Now(),
			schema.UserTableLastOnlineColName:     schema.Now(),
			schema.UserTableTimezoneColName:       input.timezone,
			schema.UserTableLastIPColName:         goqu.Func(inetFunction, input.ip),
			schema.UserTableLanguageColName:       input.locale,
			schema.UserTableGreenColName:          input.green,
			schema.UserTableUUIDColName:           input.uuid,
		}).
		OnConflict(goqu.DoUpdate(schema.UserTableUUIDColName, goqu.Record{
			schema.UserTableEmailColName:  schema.Excluded(schema.UserTableEmailColName),
			schema.UserTableNameColName:   schema.Excluded(schema.UserTableNameColName),
			schema.UserTableLastIPColName: schema.Excluded(schema.UserTableLastIPColName),
			schema.UserTableGreenColName:  schema.Excluded(schema.UserTableGreenColName),
		}).Where(schema.UserTableDeletedCol.IsFalse())).
		Returning(schema.UserTableIDCol).
		Executor().ScanValContext(ctx, &userID)
	if err != nil {
		return 0, fmt.Errorf("users.ensureUserImported: scan result: %w", err)
	}

	if !success {
		return 0, ErrUserNotFound
	}

	// A signed token can outlive deletion. Check after claiming the UUID so
	// a concurrent delete cannot finish between validation and insertion.
	if err := s.verifyIdentity(ctx, input.uuid); err != nil {
		return 0, err
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit registration: %w", err)
	}

	return userID, nil
}
