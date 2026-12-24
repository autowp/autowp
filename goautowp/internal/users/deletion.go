package users

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/Nerzal/gocloak/v14"
	"github.com/autowp/goautowp/internal/audit"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
)

func (s *Repository) DeleteUser(ctx context.Context, userID int64) (bool, error) {
	return s.DeleteUserBy(ctx, userID, 0)
}

func (s *Repository) DeleteUserBy(ctx context.Context, userID, actor int64) (bool, error) {
	return s.deleteUser(ctx, userID, actor, false)
}

func (s *Repository) deleteUser(ctx context.Context, userID, actor int64, unusedOnly bool) (bool, error) {
	if userID == 0 {
		return false, nil
	}

	if err := ctx.Err(); err != nil {
		return false, fmt.Errorf("before deletion: %w", err)
	}
	// PostgreSQL cannot undo a Keycloak deletion. Keep a bounded commit window
	// independent of client cancellation once the external call has started.
	const timeout = 60 * time.Second

	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()

	tx, err := s.db.BeginTx(work, nil)
	if err != nil {
		return false, fmt.Errorf("begin user deletion: %w", err)
	}

	defer func() { _ = tx.Rollback() }()

	user, err := lockDeletionCandidate(ctx, tx, userID, unusedOnly)
	if errors.Is(err, ErrUserNotFound) {
		return false, nil
	}

	if err != nil {
		return false, err
	}

	if err := anonymizeUser(ctx, tx, userID, actor); err != nil {
		return false, err
	}

	if err := ctx.Err(); err != nil {
		return false, fmt.Errorf("before identity deletion: %w", err)
	}

	guid := ""
	if user.UUID.Valid {
		guid = user.UUID.UUID.String()
		if err := s.deleteIdentity(work, guid); err != nil {
			return false, err
		}
	}

	err = tx.Commit()

	s.imports.invalidate(userID, guid)

	if err != nil {
		return false, fmt.Errorf("commit user deletion: %w", err)
	}

	if user.Img != nil {
		if err := s.imageStorage.RemoveDetached(work, *user.Img); err != nil {
			logging.Errorf("remove detached avatar %d of deleted user %d: %s", *user.Img, userID, err)
		}
	}

	return true, nil
}

func (s *Repository) deleteIdentity(ctx context.Context, guid string) error {
	const timeout = 20 * time.Second

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	token, err := s.identityToken(ctx)
	if err != nil {
		return err
	}

	err = s.keycloak.DeleteUser(ctx, token, s.keycloakConfig.Realm, guid)
	// A previous attempt may have completed remotely before the local commit failed.
	if api, ok := errors.AsType[*gocloak.APIError](err); ok && api.Code == http.StatusNotFound {
		return nil
	}

	return errutil.Wrap(err, "delete Keycloak identity")
}

func anonymizeUser(ctx context.Context, tx *goqu.TxDatabase, userID, actor int64) error {
	_, err := tx.Update(schema.UserTable).Set(goqu.Record{
		schema.UserTableDeletedColName:         true,
		schema.UserTableUUIDColName:            nil,
		schema.UserTableImgColName:             nil,
		schema.UserTableEmailColName:           nil,
		schema.UserTableEmailToCheckColName:    nil,
		schema.UserTableEmailCheckCodeColName:  nil,
		schema.UserTablePasswordColName:        nil,
		schema.UserTableLoginColName:           nil,
		schema.UserTableIdentityColName:        nil,
		schema.UserTableLastIPColName:          nil,
		schema.UserTableNameColName:            "",
		schema.UserTableTimezoneColName:        "UTC",
		schema.UserTableURLColName:             "",
		schema.UserTableTermsAcceptedAtColName: nil,
		schema.UserTableContactsPublicColName:  false,
	}).Where(schema.UserTableIDCol.Eq(userID)).Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("users.DeleteUser: anonymize user: %w", err)
	}

	if err := removeUserLinks(ctx, tx, userID); err != nil {
		return err
	}

	if err := anonymizeContributions(ctx, tx, userID); err != nil {
		return err
	}

	if actor == 0 {
		return nil
	}

	return errutil.Wrap(
		audit.AddTx(
			ctx,
			tx,
			audit.Event{
				UserID:  actor,
				Message: fmt.Sprintf("Удаление пользователя №%d", userID),
				Users:   []int64{userID},
			},
		),
		"audit user deletion",
	)
}

func removeUserLinks(ctx context.Context, tx *goqu.TxDatabase, userID int64) error {
	chats := tx.Select(schema.TelegramChatTableChatIDCol).
		From(schema.TelegramChatTable).
		Where(schema.TelegramChatTableUserIDCol.Eq(userID))

	deletes := []*goqu.DeleteDataset{
		tx.Delete(schema.MessageSubmissionTable).
			Where(goqu.Or(schema.MessageSubmissionSenderCol.Eq(userID), schema.MessageSubmissionRecipientCol.Eq(userID))),
		tx.Delete(schema.UserAchievementTable).Where(schema.UserAchievementTableUserIDCol.Eq(userID)),
		tx.Delete(schema.UserAchievementProgressTable).Where(schema.UserAchievementProgressTableUserIDCol.Eq(userID)),
		tx.Delete(schema.UserContactTable).Where(schema.UserContactTableUserIDCol.Eq(userID)),
		tx.Delete(schema.ContactTable).
			Where(goqu.Or(schema.ContactTableUserIDCol.Eq(userID), schema.ContactTableContactUserIDCol.Eq(userID))),
		tx.Delete(schema.TelegramBrandTable).Where(schema.TelegramBrandTableChatIDCol.In(chats)),
		tx.Delete(schema.TelegramChatTable).Where(schema.TelegramChatTableUserIDCol.Eq(userID)),
		tx.Delete(schema.UserAccountTable).Where(schema.UserAccountTableUserIDCol.Eq(userID)),
		tx.Delete(schema.UserItemSubscribeTable).Where(schema.UserItemSubscribeTableUserIDCol.Eq(userID)),
	}
	for _, query := range deletes {
		if _, err := query.Executor().ExecContext(ctx); err != nil {
			return fmt.Errorf("remove user links: %w", err)
		}
	}

	return nil
}

func anonymizeContributions(ctx context.Context, tx *goqu.TxDatabase, userID int64) error {
	// De-identify messages this user sent: the recipient keeps the conversation, but a NULL
	// from_user_id reads as a system message (see messaging.Repository) rather than naming the
	// gone account.
	_, err := tx.Update(schema.PersonalMessageTable).Set(goqu.Record{
		schema.PersonalMessageTableFromUserIDColName: nil,
	}).Where(schema.PersonalMessageTableFromUserIDCol.Eq(userID)).Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("users.DeleteUser: anonymize personal messages: %w", err)
	}

	// Drop the poster's IP from everything this user contributed. The content stays; only the
	// address recorded for moderation goes. AnonymizeOldContentIPs clears these on a 6-month
	// timer anyway (see SchedulerDaily); this just does it immediately for a deleted account.
	_, err = tx.Update(schema.CommentMessageTable).
		Set(goqu.Record{schema.CommentMessageTableIPColName: nil}).
		Where(schema.CommentMessageTableAuthorIDCol.Eq(userID)).
		Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("users.DeleteUser: anonymize comments: %w", err)
	}

	_, err = tx.Update(schema.PictureTable).
		Set(goqu.Record{schema.PictureTableIPColName: nil}).
		Where(schema.PictureTableOwnerIDCol.Eq(userID)).
		Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("users.DeleteUser: clear picture owner: %w", err)
	}

	_, err = tx.Update(schema.ForumsTopicsTable).
		Set(goqu.Record{schema.ForumsTopicsTableAuthorIPColName: nil}).
		Where(schema.ForumsTopicsTableAuthorIDCol.Eq(userID)).
		Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("users.DeleteUser: clear forum author: %w", err)
	}

	return nil
}

func lockDeletionCandidate(
	ctx context.Context,
	tx *goqu.TxDatabase,
	userID int64,
	unusedOnly bool,
) (schema.UsersRow, error) {
	user, err := lockActiveUser(ctx, tx, userID)
	if err != nil || !unusedOnly {
		return user, err
	}
	// A new statement sees activity committed while waiting for the user lock.
	var candidate int64

	eligible, err := unusedUsers(tx.From(schema.UserTable).Select(schema.UserTableIDCol)).
		Where(schema.UserTableIDCol.Eq(userID)).ScanValContext(ctx, &candidate)
	if err != nil {
		return user, fmt.Errorf("recheck inactive user: %w", err)
	}

	if !eligible {
		return user, ErrUserNotFound
	}

	return user, nil
}
