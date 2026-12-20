package storage

import (
	"context"
	"database/sql"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func uploadTestStorage(t *testing.T, status int, onPut func()) (*Storage, string, *atomic.Int32) {
	t.Helper()

	var uploads atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			uploads.Add(1)

			if onPut != nil {
				onPut()
			}
		}

		writer.WriteHeader(status)
	}))
	t.Cleanup(server.Close)

	cfg := config.LoadConfig("../../..")
	cfg.ImageStorage.S3.Endpoint = server.URL
	pool, err := sql.Open("postgres", cfg.PostgresDSN)
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })

	db := goqu.New("postgres", pool)
	store, err := NewStorage(db, cfg.ImageStorage)
	require.NoError(t, err)

	dir := uuid.NewString()
	store.dirs[dir] = &Dir{bucket: "test", namingStrategy: NamingStrategyPattern{}}
	_, err = db.Insert(schema.ImageDirTable).Rows(goqu.Record{
		schema.ImageDirTableDirColName: dir, schema.ImageDirTableCountColName: 0,
	}).Executor().ExecContext(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		_, err := db.Delete(schema.ImageTable).Where(schema.ImageTableDirCol.Eq(dir)).Executor().ExecContext(ctx)
		require.NoError(t, err)
		_, err = db.Delete(schema.ImageDirTable).Where(schema.ImageDirTableDirCol.Eq(dir)).Executor().ExecContext(ctx)
		require.NoError(t, err)
	})

	return store, dir, &uploads
}

func checkUploadCount(t *testing.T, store *Storage, dir string, expected int) {
	t.Helper()

	images, err := store.db.From(schema.ImageTable).Where(schema.ImageTableDirCol.Eq(dir)).CountContext(t.Context())
	require.NoError(t, err)
	require.EqualValues(t, expected, images)

	var count int

	found, err := store.db.Select(schema.ImageDirTableCountCol).From(schema.ImageDirTable).
		Where(schema.ImageDirTableDirCol.Eq(dir)).ScanValContext(t.Context(), &count)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, expected, count)
}

func TestUploadFailureRollsBack(t *testing.T) {
	t.Parallel()

	store, dir, uploads := uploadTestStorage(t, http.StatusForbidden, nil)
	_, err := store.AddImageFromFilepath(t.Context(), ".", TestImageFile, dir, GenerateOptions{})
	require.ErrorContains(t, err, "PutObject")
	require.EqualValues(t, 1, uploads.Load())
	checkUploadCount(t, store, dir, 0)

	blob, err := os.ReadFile(TestImageFile)
	require.NoError(t, err)
	_, err = store.AddImageFromBlob(t.Context(), blob, dir, GenerateOptions{})
	require.ErrorContains(t, err, "PutObject")
	require.EqualValues(t, 2, uploads.Load())
	checkUploadCount(t, store, dir, 0)
}

func TestUploadFilenameCollision(t *testing.T) {
	t.Parallel()

	store, dir, uploads := uploadTestStorage(t, http.StatusOK, nil)

	opts := GenerateOptions{Pattern: "same"}
	for range 2 {
		_, err := store.AddImageFromFilepath(t.Context(), ".", TestImageFile, dir, opts)
		require.NoError(t, err)
	}

	require.EqualValues(t, 2, uploads.Load())
	checkUploadCount(t, store, dir, 2)
}

func TestCanceledUpload(t *testing.T) {
	t.Parallel()

	store, dir, uploads := uploadTestStorage(t, http.StatusOK, nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := store.AddImageFromFilepath(ctx, ".", TestImageFile, dir, GenerateOptions{})
	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, uploads.Load())
	checkUploadCount(t, store, dir, 0)
}

func TestCancelDuringUpload(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	store, dir, uploads := uploadTestStorage(t, http.StatusOK, cancel)
	id, err := store.AddImageFromFilepath(ctx, ".", TestImageFile, dir, GenerateOptions{})
	require.NoError(t, err)
	require.ErrorIs(t, ctx.Err(), context.Canceled)
	require.EqualValues(t, 1, uploads.Load())
	checkUploadCount(t, store, dir, 1)

	info, err := os.Stat(TestImageFile)
	require.NoError(t, err)

	var size int64

	found, err := store.db.Select(schema.ImageTableFilesizeCol).From(schema.ImageTable).
		Where(schema.ImageTableIDCol.Eq(id)).ScanValContext(t.Context(), &size)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, info.Size(), size)
}

func TestFailedRenameKeepsOriginal(t *testing.T) {
	t.Parallel()

	store, dir, requests := uploadTestStorage(t, http.StatusForbidden, nil)
	ctx := t.Context()

	var id int

	found, err := store.db.Insert(schema.ImageTable).Rows(goqu.Record{
		schema.ImageTableDirColName:      dir,
		schema.ImageTableFilepathColName: "original.jpg",
		schema.ImageTableWidthColName:    100,
		schema.ImageTableHeightColName:   50,
		schema.ImageTableFilesizeColName: 123,
	}).Returning(schema.ImageTableIDCol).Executor().ScanValContext(ctx, &id)
	require.NoError(t, err)
	require.True(t, found)

	err = store.ChangeImageName(ctx, id, GenerateOptions{Pattern: "new"})
	require.ErrorContains(t, err, "CopyObject")
	require.EqualValues(t, 1, requests.Load())

	img, err := store.Image(ctx, id)
	require.NoError(t, err)
	require.Equal(t, "original.jpg", img.Filepath())
	require.NoError(t, store.ChangeImageName(ctx, id, GenerateOptions{Pattern: "original"}))
	require.EqualValues(t, 1, requests.Load())
}

func TestConcurrentRename(t *testing.T) {
	t.Parallel()
	store, id := newFormatTest(t)
	ctx := t.Context()
	results := make(chan error, 2)

	for range 2 {
		go func() {
			results <- store.ChangeImageName(ctx, id, GenerateOptions{Pattern: uuid.NewString()})
		}()
	}

	first, second := <-results, <-results
	require.NoError(t, first)
	require.NoError(t, second)

	body, err := store.ImageBlob(ctx, id)

	require.NoError(t, err)
	defer func() { require.NoError(t, body.Close()) }()

	actual, err := io.ReadAll(body)
	require.NoError(t, err)
	expected, err := os.ReadFile(TestImageFile)
	require.NoError(t, err)
	require.Equal(t, expected, actual)
}
