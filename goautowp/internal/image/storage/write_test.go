package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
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

func TestDelayedDeleteSkipsReusedPath(t *testing.T) {
	t.Parallel()
	store, _ := newFormatTest(t)
	ctx := t.Context()
	opts := GenerateOptions{Pattern: uuid.NewString()}
	add := func() int {
		id, err := store.AddImageFromFilepath(ctx, ".", TestImageFile, "brand", opts)
		require.NoError(t, err)

		return id
	}
	old, err := store.deleteImageRow(ctx, add())
	require.NoError(t, err)

	id := add()
	defer func() { require.NoError(t, store.RemoveImage(ctx, id)) }()

	img, err := store.Image(ctx, id)
	require.NoError(t, err)
	require.Equal(t, old.Filepath, img.Filepath())

	client, err := store.s3Client(ctx)
	require.NoError(t, err)
	require.NoError(t, store.removeOldPath(ctx, client, store.dir(old.Dir).Bucket(), old))
	body, err := store.ImageBlob(ctx, id)
	require.NoError(t, err)
	require.NoError(t, body.Close())
}

func TestAuditInventory(t *testing.T) {
	t.Parallel()
	store, dir, _ := uploadTestStorage(t, http.StatusOK, nil)

	ctx := t.Context()
	for _, key := range []string{"a", "c", "z"} {
		_, err := store.db.Insert(schema.ImageTable).Rows(goqu.Record{
			schema.ImageTableDirColName: dir, schema.ImageTableFilepathColName: key,
			schema.ImageTableFilesizeColName: 10, schema.ImageTableHeightColName: 1, schema.ImageTableWidthColName: 1,
		}).Executor().ExecContext(ctx)
		require.NoError(t, err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet || request.URL.Query().Get("list-type") != "2" {
			http.Error(writer, "unexpected request", http.StatusBadRequest)

			return
		}

		page := `<IsTruncated>true</IsTruncated><NextContinuationToken>next</NextContinuationToken>
 <Contents><Key>b</Key><Size>1</Size></Contents>`
		if request.URL.Query().Get("continuation-token") == "next" {
			page = `<IsTruncated>false</IsTruncated><Contents><Key>c</Key><Size>9</Size></Contents>
 <Contents><Key>lost-and-found/x</Key><Size>1</Size></Contents>`
		}

		_, _ = io.WriteString(writer, "<ListBucketResult>"+page+"</ListBucketResult>")
	}))
	defer server.Close()

	store.config.S3.Endpoint = server.URL

	var out bytes.Buffer
	require.NoError(t, store.Audit(ctx, dir, &out))

	var report inventory
	require.NoError(t, json.Unmarshal(out.Bytes(), &report))
	require.Equal(
		t,
		inventory{Records: 3, Objects: 3, Missing: 2, SizeMismatch: 1, Unreferenced: 3, Untracked: 1, Quarantined: 1},
		report,
	)
}

func TestLostReservationDoesNotUpload(t *testing.T) {
	t.Parallel()
	store, dir, puts := uploadTestStorage(t, http.StatusOK, nil)
	ctx := t.Context()
	_, err := store.db.ExecContext(ctx, "CREATE TEMP TABLE image_formatted (LIKE public.image_formatted INCLUDING ALL)")
	require.NoError(t, err)

	var sourceID int

	found, err := store.db.Insert(schema.ImageTable).Rows(goqu.Record{
		schema.ImageTableDirColName: dir, schema.ImageTableFilepathColName: "current.jpg",
		schema.ImageTableWidthColName: 100, schema.ImageTableHeightColName: 50, schema.ImageTableFilesizeColName: 123,
	}).Returning(schema.ImageTableIDCol).Executor().ScanValContext(ctx, &sourceID)
	require.NoError(t, err)
	require.True(t, found)

	reservation, acquired, err := store.reserveFormat(ctx, sourceID, "icon")
	require.NoError(t, err)
	require.True(t, acquired)

	reservation.sourcePath = "previous.jpg"
	_, err = store.AddImageFromFilepath(ctx, ".", TestImageFile, dir, GenerateOptions{Attach: reservation.attach})
	require.ErrorIs(t, err, errFailedToFormatImage)

	reservation.sourcePath = "current.jpg"

	require.NoError(t, store.Flush(ctx, FlushOptions{Image: sourceID}))
	_, err = store.AddImageFromFilepath(ctx, ".", TestImageFile, dir, GenerateOptions{Attach: reservation.attach})
	require.ErrorIs(t, err, errFailedToFormatImage)
	require.Zero(t, puts.Load())

	_, err = store.db.Delete(schema.ImageTable).Where(schema.ImageTableIDCol.Eq(sourceID)).Executor().ExecContext(ctx)
	require.NoError(t, err)
	checkUploadCount(t, store, dir, 0)
}

func TestLogoReplacementRollsBack(t *testing.T) {
	t.Parallel()
	store, dir, puts := uploadTestStorage(t, http.StatusForbidden, nil)
	ctx := t.Context()
	_, err := store.db.ExecContext(ctx, `
 CREATE TEMP TABLE item (id integer primary key, logo_id integer);
 INSERT INTO item VALUES (1, 42);`)
	require.NoError(t, err)

	replacement := Replacement{
		Table:    schema.ItemTable,
		Column:   schema.ItemTableLogoIDColName,
		Owner:    schema.ItemTableIDCol.Eq(1),
		NotFound: sql.ErrNoRows,
	}
	upload := func() error {
		_, err := store.AddImageFromFilepath(ctx, ".", TestImageFile, dir, GenerateOptions{Attach: replacement.Attach})

		return err
	}
	require.ErrorContains(t, upload(), "PutObject")

	var current int

	ok, err := store.db.Select(schema.ItemTable.Col(schema.ItemTableLogoIDColName)).
		From(schema.ItemTable).
		ScanValContext(ctx, &current)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, 42, current)

	replacement.Owner = schema.ItemTableIDCol.Eq(2)

	require.ErrorIs(t, upload(), sql.ErrNoRows)
	require.EqualValues(t, 1, puts.Load())
	checkUploadCount(t, store, dir, 0)
}

func TestDatabaseFailureAfterPutRemovesObject(t *testing.T) {
	t.Parallel()
	store, dir, _ := uploadTestStorage(t, http.StatusOK, nil)
	ctx := t.Context()

	var puts, deletes atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		switch req.Method {
		case http.MethodPut:
			puts.Add(1)
		case http.MethodDelete:
			deletes.Add(1)
		default:
			http.Error(writer, "unexpected method", http.StatusBadRequest)
		}
	}))
	defer server.Close()

	store.config.S3.Endpoint = server.URL
	_, err := store.db.ExecContext(
		ctx,
		"CREATE TEMP TABLE image_dir (LIKE public.image_dir INCLUDING ALL, CHECK(count=0))",
	)

	require.NoError(t, err)
	defer func() {
		_, err := store.db.ExecContext(ctx, "DROP TABLE pg_temp.image_dir")
		require.NoError(t, err)
	}()

	_, err = store.AddImageFromFilepath(ctx, ".", TestImageFile, dir, GenerateOptions{})
	require.ErrorContains(t, err, "increment image directory count")
	require.EqualValues(t, 1, puts.Load())
	require.EqualValues(t, 1, deletes.Load())
}

func TestFailedEditCommitKeepsOriginal(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, dir, _ := uploadTestStorage(t, http.StatusOK, nil)
	data, err := os.ReadFile(TestImageFile)
	require.NoError(t, err)

	var put, deleted atomic.Value

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.Method {
		case http.MethodGet:
			_, _ = writer.Write(data)
		case http.MethodPut:
			put.Store(request.URL.Path)
		case http.MethodDelete:
			deleted.Store(request.URL.Path)
		default:
			http.Error(writer, "unexpected method", http.StatusBadRequest)
		}
	}))
	defer server.Close()

	store.config.S3.Endpoint = server.URL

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

	_, err = store.db.ExecContext(ctx, `
 CREATE TEMP TABLE allowed_edit (id int primary key);
 CREATE TEMP TABLE pending_edit (id int references allowed_edit(id) DEFERRABLE INITIALLY DEFERRED);`)
	require.NoError(t, err)
	err = store.Flop(ctx, id, func(ctx context.Context, tx *goqu.TxDatabase) error {
		_, insertErr := tx.ExecContext(ctx, "INSERT INTO pending_edit VALUES (1)")
		require.NoError(t, insertErr)

		return nil
	})
	require.ErrorContains(t, err, "commit image edit")
	require.NotNil(t, put.Load())
	require.NotContains(t, put.Load(), "original.jpg")
	require.Equal(t, put.Load(), deleted.Load())

	img, err := store.Image(ctx, id)
	require.NoError(t, err)
	require.Equal(t, "original.jpg", img.Filepath())
	require.EqualValues(t, 123, img.FileSize())
}
