package messaging

import (
	"context"
	"testing"
	"time"

	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	"github.com/stretchr/testify/require"
)

func TestSummaryAndSelfDeletion(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, pool := newDialogBatchRepository(t)
	_, err := pool.ExecContext(ctx, `
		TRUNCATE pg_temp.personal_message;
		INSERT INTO personal_message (id,from_user_id,to_user_id,readen,deleted_by_from,deleted_by_to) VALUES
		(1,7,7,false,false,false),
		(2,7,8,false,false,false),
		(3,8,7,true,false,false),
		(4,NULL,7,true,false,false),
		(5,NULL,7,false,false,false),
		(6,8,7,false,false,true),
		(7,7,8,false,true,false);`)
	require.NoError(t, err)

	logger := &dialogQueryLogger{}
	repo.db.Logger(logger)
	summary, err := repo.GetSummary(ctx, 7)
	require.NoError(t, err)
	require.Len(t, logger.queries, 1)
	require.Equal(t, Summary{InboxCount: 2, InboxNewCount: 1, SentCount: 2, SystemCount: 2, SystemNewCount: 1}, summary)

	logger.queries = nil

	require.NoError(t, repo.DeleteMessage(ctx, 7, 1))
	require.Len(t, logger.queries, 1)

	summary, err = repo.GetSummary(ctx, 7)
	require.NoError(t, err)
	require.Equal(t, Summary{InboxCount: 1, SentCount: 1, SystemCount: 2, SystemNewCount: 1}, summary)
	require.NoError(t, repo.DeleteMessage(ctx, 7, 2))
	require.NoError(t, repo.DeleteMessage(ctx, 7, 3))
	other, err := repo.GetSummary(ctx, 8)
	require.NoError(t, err)
	require.Equal(t, Summary{InboxCount: 2, InboxNewCount: 2, SentCount: 2}, other)
}

func TestReadAfterPreparation(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, pool := newDialogBatchRepository(t)

	var events int

	repo.listChangedCallback = func(notify context.Context, ids []int64) error {
		events++

		require.Equal(t, []int64{7}, ids)

		_, bounded := notify.Deadline()
		require.True(t, bounded)

		return context.DeadlineExceeded
	}
	// Inbox retrieval works but the subsequent dialog-count query requires deleted_by_from.
	_, err := pool.ExecContext(ctx, "ALTER TABLE pg_temp.personal_message RENAME COLUMN deleted_by_from TO broken")
	require.NoError(t, err)
	_, _, err = repo.GetInbox(ctx, 7, 1, false)
	require.Error(t, err)
	require.Zero(t, events)

	count, err := repo.db.From(schema.PersonalMessageTable).
		Where(schema.PersonalMessageTableReadenCol.IsTrue()).
		CountContext(ctx)
	require.NoError(t, err)
	require.Zero(t, count)

	_, err = pool.ExecContext(ctx, "ALTER TABLE pg_temp.personal_message RENAME COLUMN broken TO deleted_by_from")
	require.NoError(t, err)

	for range 2 {
		_, _, err = repo.GetInbox(ctx, 7, 1, false)
		require.NoError(t, err)
	}

	require.Equal(t, 1, events)
}

func TestEqualTimestampPages(t *testing.T) {
	t.Parallel()
	repo, pool := newDialogBatchRepository(t)
	ctx := t.Context()
	_, err := pool.ExecContext(ctx, `
		TRUNCATE pg_temp.personal_message;
		INSERT INTO personal_message (id,from_user_id,to_user_id,created_at,deleted_by_from,deleted_by_to)
		SELECT n,8,7,now(),false,false FROM generate_series(1,21) n;`)
	require.NoError(t, err)
	first, _, err := repo.GetInbox(ctx, 7, 1, false)
	require.NoError(t, err)
	second, _, err := repo.GetInbox(ctx, 7, 2, false)
	require.NoError(t, err)
	require.Len(t, first, MessagesPerPage)
	require.Len(t, second, 1)

	for index, msg := range append(first, second...) {
		require.EqualValues(t, 21-index, msg.ID)
	}
}

func TestSendWaitsForRecipientChange(t *testing.T) {
	t.Parallel()

	for _, change := range []string{"block", "delete"} {
		t.Run(change, func(t *testing.T) {
			t.Parallel()
			repo := createRepository(t)
			sender, recipient := createRandomUser(t, repo), createRandomUser(t, repo)

			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()

			tx, err := repo.db.BeginTx(ctx, nil)
			require.NoError(t, err)

			defer func() { _ = tx.Rollback() }()

			var locked int64

			found, err := tx.From(schema.UserTable).
				Select(schema.UserTableIDCol).
				Where(schema.UserTableIDCol.Eq(recipient)).
				ForNoKeyUpdate(goqu.Wait).
				ScanValContext(ctx, &locked)
			require.NoError(t, err)
			require.True(t, found)

			result := make(chan error, 1)
			go func() { result <- repo.CreateMessage(ctx, sender, recipient, "pending") }()
			// pg_locks reports live waiters even inside the transaction holding the lock.
			blockers := goqu.Func("pg_blocking_pids", schema.PGLocksTablePIDCol)
			waiters := tx.From(schema.PGLocksTable).Where(
				schema.PGLocksTableGrantedCol.IsFalse(),
				goqu.Func("pg_backend_pid").Eq(goqu.Func("ANY", blockers)),
			)

			require.Eventually(t, func() bool {
				count, err := waiters.CountContext(ctx)

				return err == nil && count > 0
			}, 5*time.Second, 10*time.Millisecond)

			expected := ErrSenderBlocked

			if change == "block" {
				_, err = tx.Insert(schema.UserUserPreferencesTable).Rows(goqu.Record{
					schema.UserUserPreferencesTableUserIDColName:    recipient,
					schema.UserUserPreferencesTableToUserIDColName:  sender,
					schema.UserUserPreferencesTableBlacklistColName: true,
				}).Executor().ExecContext(ctx)
			} else {
				expected = ErrParticipantNotFound
				_, err = tx.Update(schema.UserTable).Set(goqu.Record{schema.UserTableDeletedColName: true}).
					Where(schema.UserTableIDCol.Eq(recipient)).Executor().ExecContext(ctx)
			}

			require.NoError(t, err)
			require.NoError(t, tx.Commit())
			require.ErrorIs(t, <-result, expected)

			if change == "delete" {
				require.ErrorIs(t, repo.CreateMessage(ctx, recipient, sender, "deleted sender"), ErrParticipantNotFound)
				require.ErrorIs(
					t,
					repo.Send(ctx, sender, recipient, "admin", SendOptions{Admin: true}),
					ErrParticipantNotFound,
				)
				require.ErrorIs(t, repo.CreateMessage(ctx, 0, recipient, "system"), ErrParticipantNotFound)
			}

			count, err := repo.GetDialogCount(ctx, sender, recipient)
			require.NoError(t, err)
			require.Zero(t, count)
		})
	}
}
