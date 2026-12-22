package users

import (
	"bytes"
	"database/sql"
	"os"
	"testing"

	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/image/storage"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	"github.com/stretchr/testify/require"
)

func TestConcurrentPhotoReplacement(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool, err := sql.Open("postgres", config.LoadConfig("../..").PostgresDSN)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })

	db := goqu.New("postgres", pool)
	pool.SetMaxOpenConns(3)

	images, err := storage.NewStorage(db, config.LoadConfig("../..").ImageStorage)
	require.NoError(t, err)

	repo := &Repository{db: db, imageStorage: images}

	var userID int64

	ok, err := db.Insert(schema.UserTable).
		Rows(goqu.Record{schema.UserTableNameColName: "photo test", schema.UserTableLastOnlineColName: schema.Now()}).
		Returning(schema.UserTableIDCol).
		Executor().
		ScanValContext(ctx, &userID)
	require.NoError(t, err)
	require.True(t, ok)

	defer func() {
		_, err := db.Delete(schema.LogEventUserTable).
			Where(schema.LogEventUserTable.Col(schema.LogEventUserTableUserIDColName).Eq(userID)).
			Executor().
			ExecContext(ctx)
		require.NoError(t, err)
		_, err = db.Delete(schema.LogEventTable).
			Where(schema.LogEventTableUserIDCol.Eq(userID)).
			Executor().
			ExecContext(ctx)
		require.NoError(t, err)
		_, err = db.Delete(schema.UserTable).Where(schema.UserTableIDCol.Eq(userID)).Executor().ExecContext(ctx)
		require.NoError(t, err)
	}()

	data, err := os.ReadFile("../../tests/testdata/images/test.jpg")
	require.NoError(t, err)

	set := func() error { return repo.SetUserPhoto(ctx, userID, bytes.NewReader(data)) }
	current := func() int {
		var id int

		found, err := db.Select(schema.UserTableImgCol).
			From(schema.UserTable).
			Where(schema.UserTableIDCol.Eq(userID)).
			ScanValContext(ctx, &id)
		require.NoError(t, err)
		require.True(t, found)

		return id
	}

	require.NoError(t, set())

	old := current()
	results := make(chan error, 2)

	for range 2 {
		go func() { results <- set() }()
	}

	first, second := <-results, <-results
	require.NoError(t, first)
	require.NoError(t, second)

	updated := current()
	require.NotEqual(t, old, updated)
	deleted, err := repo.deletePhotoIfCurrent(ctx, userID, userID, old)
	require.NoError(t, err)
	require.False(t, deleted)
	require.Equal(t, updated, current())

	_, err = images.Image(ctx, old)
	require.ErrorIs(t, err, storage.ErrImageNotFound)
	body, err := images.ImageBlob(ctx, updated)
	require.NoError(t, err)
	require.NoError(t, body.Close())

	_, err = repo.DeletePhoto(ctx, userID, -1)
	require.Error(t, err)
	require.Equal(t, updated, current())

	deleted, err = repo.DeletePhoto(ctx, userID, userID)
	require.NoError(t, err)
	require.True(t, deleted)

	_, err = images.Image(ctx, updated)
	require.ErrorIs(t, err, storage.ErrImageNotFound)
}
