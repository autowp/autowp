package users

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/Nerzal/gocloak/v14"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
)

func (s *Repository) identityToken(ctx context.Context) (string, error) {
	token, err := s.keycloak.LoginClient(
		ctx,
		s.keycloakConfig.ClientID,
		s.keycloakConfig.ClientSecret,
		s.keycloakConfig.Realm,
	)
	if err != nil {
		return "", fmt.Errorf("login to Keycloak: %w", err)
	}

	return token.AccessToken, nil
}

func (s *Repository) verifyIdentity(ctx context.Context, guid string) error {
	token, err := s.identityToken(ctx)
	if err != nil {
		return err
	}

	account, err := s.keycloak.GetUserByID(ctx, token, s.keycloakConfig.Realm, guid)
	if api, ok := errors.AsType[*gocloak.APIError](err); ok && api.Code == http.StatusNotFound {
		return ErrUserNotFound
	}

	if err != nil {
		return fmt.Errorf("verify Keycloak identity: %w", err)
	}

	if account.ID == nil || *account.ID != guid || account.Enabled == nil || !*account.Enabled {
		return ErrUserNotFound
	}

	return nil
}

type exportProfile struct {
	Email        sql.NullString `db:"e_mail"`
	EmailToCheck sql.NullString `db:"email_to_check"`
	Login        sql.NullString `db:"login"`
	Name         string         `db:"name"`
	GUID         string         `db:"guid"`
}

func (st exportProfile) account() gocloak.User {
	var (
		keyCloakEmail = &st.Email.String
		emailVerified = true
	)

	if !st.Email.Valid || len(st.Email.String) == 0 {
		keyCloakEmail = &st.EmailToCheck.String
		emailVerified = false
	}

	hasLogin := st.Login.Valid && len(st.Login.String) > 0
	hasKeyCloakEmail := keyCloakEmail != nil && len(*keyCloakEmail) > 0

	username := st.Login.String
	if !hasLogin && hasKeyCloakEmail {
		username = *keyCloakEmail
	}

	falseRef := false
	enabled := true

	return gocloak.User{
		Enabled:       &enabled,
		Totp:          &falseRef,
		EmailVerified: &emailVerified,
		Username:      &username,
		FirstName:     &st.Name,
		Email:         keyCloakEmail,
	}
}

func (s *Repository) ensureUserExportedToKeycloak(ctx context.Context, userID int64) (string, error) {
	const timeout = 45 * time.Second

	if err := ctx.Err(); err != nil {
		return "", fmt.Errorf("before export: %w", err)
	}

	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()

	tx, err := s.db.BeginTx(work, nil)
	if err != nil {
		return "", fmt.Errorf("begin export: %w", err)
	}

	defer func() { _ = tx.Rollback() }()

	var st exportProfile

	found, err := tx.Select(
		schema.UserTableEmailCol, schema.UserTableEmailToCheckCol, schema.UserTableLoginCol, schema.UserTableNameCol,
		goqu.COALESCE(schema.UserTableUUIDCol.Cast("text"), "").As("guid"),
	).From(schema.UserTable).Where(schema.UserTableIDCol.Eq(userID), schema.UserTableDeletedCol.IsFalse()).
		ForUpdate(goqu.Wait).ScanStructContext(ctx, &st)
	if err != nil {
		return "", fmt.Errorf("lock export profile: %w", err)
	}

	if !found || st.GUID != "" {
		return st.GUID, nil
	}

	token, err := s.identityToken(ctx)
	if err != nil {
		return "", err
	}

	if err := ctx.Err(); err != nil {
		return "", fmt.Errorf("before Keycloak creation: %w", err)
	}

	guid, err := s.keycloak.CreateUser(work, token, s.keycloakConfig.Realm, st.account())
	if err != nil {
		return "", fmt.Errorf("create Keycloak account: %w", err)
	}

	affected, err := execRowsAffected(work, tx.Update(schema.UserTable).Set(goqu.Record{
		schema.UserTableUUIDColName: guid,
	}).Where(schema.UserTableIDCol.Eq(userID), schema.UserTableDeletedCol.IsFalse(), schema.UserTableUUIDCol.IsNull()))
	if err != nil || affected != 1 {
		if err == nil {
			err = ErrUserNotFound
		}

		return "", s.undoExport(ctx, guid, err)
	}

	err = tx.Commit()

	s.imports.invalidate(userID, guid)

	if err != nil {
		// A lost commit acknowledgement does not imply rollback.
		return s.reconcileExport(ctx, userID, guid, err)
	}

	return guid, nil
}

func (s *Repository) undoExport(ctx context.Context, guid string, cause error) error {
	if err := s.deleteIdentity(context.WithoutCancel(ctx), guid); err != nil {
		return errors.Join(cause, fmt.Errorf("undo Keycloak export %s: %w", guid, err))
	}

	return fmt.Errorf("rolled back Keycloak export: %w", cause)
}

func (s *Repository) reconcileExport(ctx context.Context, userID int64, guid string, cause error) (string, error) {
	const timeout = 10 * time.Second

	check, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()

	var bound bool

	found, err := s.db.Select(goqu.COALESCE(schema.UserTableUUIDCol.Eq(guid), false)).
		From(schema.UserTable).
		Where(schema.UserTableIDCol.Eq(userID)).ForUpdate(goqu.Wait).ScanValContext(check, &bound)
	if err != nil || !found {
		return "", fmt.Errorf("unknown Keycloak export outcome for %d (%s): %w", userID, guid, errors.Join(cause, err))
	}

	if bound {
		return guid, nil
	}

	return "", s.undoExport(ctx, guid, cause)
}
