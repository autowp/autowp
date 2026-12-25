package storage

import (
	"context"
	"database/sql"
	"io"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/image/sampler"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/util"
	"github.com/doug-martin/goqu/v9"
	"github.com/stretchr/testify/require"
)

const (
	TestImageFile  = "./_files/Towers_Schiphol_small.jpg"
	TestImageFile2 = "./_files/mazda3_sedan_us-spec_11.jpg"
)

func TestS3AddImageFromFilepathChangeNameAndDelete(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	cfg := config.LoadConfig("../../..")
	db, err := sql.Open("postgres", cfg.PostgresDSN)
	require.NoError(t, err)
	db.SetMaxOpenConns(2)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	goquDB := goqu.New("postgres", db)

	imageStorage, err := NewStorage(goquDB, cfg.ImageStorage)
	require.NoError(t, err)

	imageID, err := imageStorage.AddImageFromFilepath(ctx, ".", TestImageFile, "brand", GenerateOptions{
		Pattern: "folder/file",
	})
	require.NoError(t, err)
	require.NotEmpty(t, imageID)

	imageInfo, err := imageStorage.Image(ctx, imageID)
	require.NoError(t, err)

	require.Contains(t, imageInfo.Src(), "folder/file")

	var (
		attempts = 0
		body     []byte
	)

	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, imageInfo.Src(), nil)
		require.NoError(t, err)

		resp, err := http.DefaultClient.Do(req) //nolint:bodyclose // Deferred util.Close handles the body.
		require.NoError(t, err)

		defer util.Close(resp.Body)

		body, err = io.ReadAll(resp.Body)
		require.NoError(t, err)

		if resp.StatusCode == http.StatusOK {
			break
		}

		attempts++

		time.Sleep(3 * time.Second)
		require.Lessf(
			t,
			attempts, 10,
			"Failed to download image `%s`. Content: %s", imageInfo.Src(), string(body),
		)
	}

	filesize, err := os.Stat(TestImageFile)
	require.NoError(t, err)
	require.Len(t, body, int(filesize.Size()))

	err = imageStorage.ChangeImageName(ctx, imageID, GenerateOptions{
		Pattern: "new-name/by-pattern",
	})
	require.NoError(t, err)

	err = imageStorage.RemoveImage(ctx, imageID)
	require.NoError(t, err)

	_, err = imageStorage.Image(ctx, imageID)
	require.ErrorIs(t, ErrImageNotFound, err)
}

func TestAddImageFromBlobAndFormat(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	cfg := config.LoadConfig("../../..")
	db, err := sql.Open("postgres", cfg.PostgresDSN)
	require.NoError(t, err)
	db.SetMaxOpenConns(2)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	goquDB := goqu.New("postgres", db)

	mw, err := NewStorage(goquDB, cfg.ImageStorage)
	require.NoError(t, err)

	blob, err := os.ReadFile(TestImageFile)
	require.NoError(t, err)

	imageID, err := mw.AddImageFromBlob(ctx, blob, "test", GenerateOptions{})
	require.NoError(t, err)

	require.NotEmpty(t, imageID)

	formattedImage, err := mw.FormattedImage(ctx, imageID, "test")
	require.NoError(t, err)

	require.Equal(t, int32(160), formattedImage.Width())
	require.Equal(t, int32(120), formattedImage.Height())
	require.Positive(t, formattedImage.FileSize())
	require.NotEmpty(t, formattedImage.Src())
}

func TestS3AddImageWithPreferredName(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	cfg := config.LoadConfig("../../..")
	db, err := sql.Open("postgres", cfg.PostgresDSN)
	require.NoError(t, err)
	db.SetMaxOpenConns(2)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	goquDB := goqu.New("postgres", db)

	mw, err := NewStorage(goquDB, cfg.ImageStorage)
	require.NoError(t, err)

	imageID, err := mw.AddImageFromFilepath(ctx, ".", TestImageFile, "test", GenerateOptions{
		PreferredName: "zeliboba",
	})
	require.NoError(t, err)

	require.NotEmpty(t, imageID)

	image, err := mw.Image(ctx, imageID)
	require.NoError(t, err)
	require.NotEmpty(t, image.src)
	require.NotEmpty(t, image.height)
	require.NotEmpty(t, image.width)

	require.Contains(t, image.Src(), "zeliboba")
}

func TestAddImageAndCrop(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	cfg := config.LoadConfig("../../..")
	db, err := sql.Open("postgres", cfg.PostgresDSN)
	require.NoError(t, err)
	db.SetMaxOpenConns(2)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	goquDB := goqu.New("postgres", db)

	mw, err := NewStorage(goquDB, cfg.ImageStorage)
	require.NoError(t, err)

	imageID, err := mw.AddImageFromFilepath(ctx, ".", TestImageFile2, "brand", GenerateOptions{})
	require.NoError(t, err)
	require.NotEmpty(t, imageID)

	crop := sampler.Crop{Left: 1024, Top: 768, Width: 1020, Height: 500}

	err = mw.SetImageCrop(ctx, imageID, crop)
	require.NoError(t, err)

	c, err := mw.ImageCrop(ctx, imageID)
	require.NoError(t, err)

	require.Equal(t, crop, *c)

	imageInfo, err := mw.Image(ctx, imageID)
	require.NoError(t, err)

	var (
		attempts = 0
		body     []byte
	)

	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, imageInfo.Src(), nil)
		require.NoError(t, err)

		resp, err := http.DefaultClient.Do(req) //nolint:bodyclose // Deferred util.Close handles the body.
		require.NoError(t, err)

		defer util.Close(resp.Body)

		body, err = io.ReadAll(resp.Body)
		require.NoError(t, err)

		if resp.StatusCode == http.StatusOK {
			break
		}

		attempts++

		time.Sleep(3 * time.Second)
		require.Lessf(
			t,
			attempts, 10,
			"Failed to download image `%s`. Content: %s", imageInfo.Src(), string(body),
		)
	}

	filesize, err := os.Stat(TestImageFile2)
	require.NoError(t, err)
	require.Len(t, body, int(filesize.Size()))

	formattedImage, err := mw.FormattedImage(ctx, imageID, "picture-gallery")
	require.NoError(t, err)

	require.Equal(t, int32(1020), formattedImage.Width())
	require.Equal(t, int32(500), formattedImage.Height())
	require.Positive(t, formattedImage.FileSize())
	require.NotEmpty(t, formattedImage.Src())

	require.Contains(t, formattedImage.Src(), "0400030003fc01f4")
}

func TestFlopNormalizeAndMultipleRequest(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	cfg := config.LoadConfig("../../..")
	db, err := sql.Open("postgres", cfg.PostgresDSN)
	require.NoError(t, err)
	db.SetMaxOpenConns(2)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	goquDB := goqu.New("postgres", db)

	mw, err := NewStorage(goquDB, cfg.ImageStorage)
	require.NoError(t, err)

	imageID1, err := mw.AddImageFromFilepath(ctx, ".", TestImageFile, "brand", GenerateOptions{})
	require.NoError(t, err)
	require.NotEmpty(t, imageID1)

	defer func() { require.NoError(t, mw.RemoveImage(ctx, imageID1)) }()

	original, err := mw.Image(ctx, imageID1)
	require.NoError(t, err)
	_, err = mw.FormattedImage(ctx, imageID1, "test")
	require.NoError(t, err)
	err = mw.Flop(ctx, imageID1, nil)
	require.NoError(t, err)

	imageID2, err := mw.AddImageFromFilepath(ctx, ".", TestImageFile2, "brand", GenerateOptions{})
	require.NoError(t, err)
	require.NotEmpty(t, imageID2)

	defer func() { require.NoError(t, mw.RemoveImage(ctx, imageID2)) }()

	count, err := goquDB.From(schema.ImageFormattedTable).
		Where(schema.ImageFormattedTableImageIDCol.Eq(imageID1)).
		CountContext(ctx)
	require.NoError(t, err)
	require.Zero(t, count)

	edited, err := mw.Image(ctx, imageID1)
	require.NoError(t, err)
	require.NotEqual(t, original.Filepath(), edited.Filepath())

	err = mw.Normalize(ctx, imageID2, nil)
	require.NoError(t, err)

	images, err := mw.images(ctx, []int{imageID1, imageID2})
	require.NoError(t, err)

	require.Len(t, images, 2)

	formattedImages, err := mw.FormattedImages(ctx, []int{imageID1, imageID2}, "test")
	require.NoError(t, err)
	require.Len(t, formattedImages, 2)

	// re-request
	formattedImages, err = mw.FormattedImages(ctx, []int{imageID1, imageID2}, "test")
	require.NoError(t, err)
	require.Len(t, formattedImages, 2)
}

func TestRequestFormattedImageAgain(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	cfg := config.LoadConfig("../../..")
	db, err := sql.Open("postgres", cfg.PostgresDSN)
	require.NoError(t, err)
	db.SetMaxOpenConns(2)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	goquDB := goqu.New("postgres", db)

	mw, err := NewStorage(goquDB, cfg.ImageStorage)
	require.NoError(t, err)

	imageID, err := mw.AddImageFromFilepath(ctx, ".", TestImageFile2, "brand", GenerateOptions{})
	require.NoError(t, err)
	require.NotEmpty(t, imageID)

	formatName := "test"

	formattedImage, err := mw.FormattedImage(ctx, imageID, formatName)
	require.NoError(t, err)

	require.Equal(t, int32(160), formattedImage.Width())
	require.Equal(t, int32(120), formattedImage.Height())
	require.Positive(t, formattedImage.FileSize())
	require.NotEmpty(t, formattedImage.Src())

	formattedImage, err = mw.FormattedImage(ctx, imageID, formatName)
	require.NoError(t, err)

	require.Equal(t, int32(160), formattedImage.Width())
	require.Equal(t, int32(120), formattedImage.Height())
	require.Positive(t, formattedImage.FileSize())
	require.NotEmpty(t, formattedImage.Src())
}

func newFormatTest(t *testing.T) (*Storage, int) {
	t.Helper()
	ctx := t.Context()
	cfg := config.LoadConfig("../../..")
	pool, err := sql.Open("postgres", cfg.PostgresDSN)
	require.NoError(t, err)
	pool.SetMaxOpenConns(2)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })

	db := goqu.New("postgres", pool)
	store, err := NewStorage(db, cfg.ImageStorage)
	require.NoError(t, err)
	imageID, err := store.AddImageFromFilepath(ctx, ".", TestImageFile, "brand", GenerateOptions{})

	require.NoError(t, err)
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()

		require.NoError(t, store.RemoveImage(cleanup, imageID))
	})

	return store, imageID
}

func TestFormattedImageStatus(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	store, imageID := newFormatTest(t)

	check := func(t *testing.T, format string, status int, result sql.NullInt32) {
		t.Helper()

		var row schema.ImageFormattedRow

		found, err := store.db.From(schema.ImageFormattedTable).Where(
			schema.ImageFormattedTableImageIDCol.Eq(imageID),
			schema.ImageFormattedTableFormatCol.Eq(format),
		).ScanStructContext(ctx, &row)
		require.NoError(t, err)
		require.True(t, found)
		require.Equal(t, status, row.Status)
		require.Equal(t, result, row.ImageFormattedID)
	}

	logo, err := store.FormattedImage(ctx, imageID, "logo")
	require.NoError(t, err)
	check(t, "logo", StatusDefault, sql.NullInt32{Int32: logo.id, Valid: true})

	store.formats["invalid"] = sampler.NewFormat(
		config.ImageStorageSamplerFormatConfig{Width: 10, Height: 10, FitType: -1},
	)
	_, err = store.FormattedImage(ctx, imageID, "invalid")
	require.ErrorContains(t, err, "ConvertImage")
	check(t, "invalid", StatusFailed, sql.NullInt32{})

	store.formattedImageDirName = "missing"
	_, err = store.FormattedImage(ctx, imageID, "icon")
	require.ErrorIs(t, err, errDirNotFound)
	check(t, "icon", StatusFailed, sql.NullInt32{})
	check(t, "logo", StatusDefault, sql.NullInt32{Int32: logo.id, Valid: true})

	_, err = store.waitForFormattedImage(ctx, imageID, "invalid")
	require.ErrorIs(t, err, errFailedToFormatImage)

	// A legacy failed status with a valid image ID still represents a usable image.
	_, err = store.db.Update(schema.ImageFormattedTable).
		Set(goqu.Record{schema.ImageFormattedTableStatusColName: StatusFailed}).
		Where(schema.ImageFormattedTableImageIDCol.Eq(imageID), schema.ImageFormattedTableFormatCol.Eq("logo")).
		Executor().ExecContext(ctx)
	require.NoError(t, err)
	id, err := store.doFormatImage(ctx, imageID, "logo")
	require.NoError(t, err)
	require.Equal(t, int(logo.id), id)

	_, acquired, err := store.reserveFormat(ctx, imageID, "test")
	require.NoError(t, err)
	require.True(t, acquired)

	waitCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()

	_, err = store.waitForFormattedImage(waitCtx, imageID, "test")
	require.ErrorIs(t, err, context.DeadlineExceeded)
	check(t, "test", StatusProcessing, sql.NullInt32{})
}

/*func TestNormalizeProcessor(t *testing.T) {
	cfg := config.LoadConfig("../../..")

	mw, err := NewStorage(db, cfg.ImageStorage)
	require.NoError(t, err)

	imageId, err := mw.AddImageFromFilepath(TestImageFile2, "brand", GenerateOptions{})
	require.NoError(t, err)

	require.NotEmpty(t, imageId)

	formatName := "with-processor"

	formattedImage, err := mw.FormattedImage(imageId, formatName)
	require.NoError(t, err)

	require.EqualValues(t, 160, formattedImage.Width())
	require.EqualValues(t, 120, formattedImage.Height())
	require.True(t, formattedImage.FileSize() > 0)
	require.NotEmpty(t, formattedImage.Src())
}
*/

// A retry must return the requested format even when other formats already exist.
func TestFormatImageRetrySelectsRequestedFormat(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	cfg := config.LoadConfig("../../..")
	database, err := sql.Open("postgres", cfg.PostgresDSN)
	require.NoError(t, err)
	database.SetMaxOpenConns(2)
	t.Cleanup(func() { require.NoError(t, database.Close()) })

	imageStorage, err := NewStorage(goqu.New("postgres", database), cfg.ImageStorage)
	require.NoError(t, err)

	imageID, err := imageStorage.AddImageFromFilepath(ctx, ".", TestImageFile, "brand", GenerateOptions{})
	require.NoError(t, err)

	logo, err := imageStorage.FormattedImage(ctx, imageID, "logo")
	require.NoError(t, err)
	icon, err := imageStorage.FormattedImage(ctx, imageID, "icon")
	require.NoError(t, err)
	require.NotEqual(t, logo.id, icon.id)

	// doFormatImage exercises the reservation conflict path directly,
	// without relying on the scheduler to make two generators overlap.
	for _, format := range []string{"logo", "icon"} {
		formatted, err := imageStorage.FormattedImage(ctx, imageID, format)
		require.NoError(t, err)
		retriedID, err := imageStorage.doFormatImage(ctx, imageID, format)
		require.NoError(t, err)
		require.Equal(t, int(formatted.id), retriedID, "retry must select format %s", format)
	}

	require.NoError(t, imageStorage.RemoveImage(ctx, imageID))
}

func expireFormat(t *testing.T, store *Storage, imageID int, format string) {
	t.Helper()

	_, err := store.db.Update(schema.ImageFormattedTable).
		Set(goqu.Record{schema.ImageFormattedTableRetryAtColName: retryAfter(-time.Minute)}).
		Where(schema.ImageFormattedTableImageIDCol.Eq(imageID), schema.ImageFormattedTableFormatCol.Eq(format)).
		Executor().ExecContext(t.Context())
	require.NoError(t, err)
}

func TestRetryFailedFormat(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	store, imageID := newFormatTest(t)
	dir := store.formattedImageDirName
	store.formattedImageDirName = "missing"
	_, err := store.FormattedImage(ctx, imageID, "icon")
	require.ErrorIs(t, err, errDirNotFound)

	store.formattedImageDirName = dir

	_, err = store.FormattedImage(ctx, imageID, "icon")
	require.ErrorIs(t, err, errFailedToFormatImage)
	expireFormat(t, store, imageID, "icon")
	icon, err := store.FormattedImage(ctx, imageID, "icon")
	require.NoError(t, err)
	cached, err := store.FormattedImage(ctx, imageID, "icon")
	require.NoError(t, err)
	require.Equal(t, icon.id, cached.id)
}

func TestReclaimExpiredFormat(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	store, imageID := newFormatTest(t)
	old, acquired, err := store.reserveFormat(ctx, imageID, "logo")
	require.NoError(t, err)
	require.True(t, acquired)
	_, acquired, err = store.reserveFormat(ctx, imageID, "logo")
	require.NoError(t, err)
	require.False(t, acquired)
	expireFormat(t, store, imageID, "logo")

	type result struct {
		reservation formatReservation
		acquired    bool
		err         error
	}

	results := make(chan result, 2)

	for range 2 {
		go func() {
			r, ok, err := store.reserveFormat(ctx, imageID, "logo")
			results <- result{reservation: r, acquired: ok, err: err}
		}()
	}

	first, second := <-results, <-results
	require.NoError(t, first.err)
	require.NoError(t, second.err)
	require.NotEqual(t, first.acquired, second.acquired)

	winner := first.reservation
	if second.acquired {
		winner = second.reservation
	}

	derived, err := store.AddImageFromFilepath(ctx, ".", TestImageFile, "brand", GenerateOptions{})
	require.NoError(t, err)
	require.ErrorIs(t, old.complete(ctx, store.db, derived), errFailedToFormatImage)
	require.NoError(t, old.fail(ctx, store.db))
	require.NoError(t, winner.complete(ctx, store.db, derived))
	logo, err := store.FormattedImage(ctx, imageID, "logo")
	require.NoError(t, err)
	require.Equal(t, derived, int(logo.id))
}

func TestRetryLegacyFormat(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	store, imageID := newFormatTest(t)

	for format, status := range map[string]int{"icon": StatusFailed, "logo": StatusProcessing} {
		_, err := store.db.Insert(schema.ImageFormattedTable).Rows(goqu.Record{
			schema.ImageFormattedTableImageIDColName: imageID,
			schema.ImageFormattedTableFormatColName:  format,
			schema.ImageFormattedTableStatusColName:  status,
		}).Executor().ExecContext(ctx)
		require.NoError(t, err)

		image, err := store.FormattedImage(ctx, imageID, format)
		require.NoError(t, err)
		require.Positive(t, image.id)
	}
}

func TestCropRollbackKeepsFormattedImage(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, imageID := newFormatTest(t)

	const format = "picture-gallery"

	before, err := store.FormattedImage(ctx, imageID, format)
	require.NoError(t, err)
	tx, err := store.db.BeginTx(ctx, nil)
	require.NoError(t, err)

	defer func() { _ = tx.Rollback() }()

	crop := sampler.Crop{Left: 1, Top: 1, Width: 10, Height: 10}
	_, changed, err := store.SetImageCropTx(ctx, tx, imageID, crop, &sampler.Crop{})
	require.NoError(t, err)
	require.True(t, changed)
	cleanup, changed, err := store.SetImageCropTx(ctx, tx, imageID, crop, &sampler.Crop{})
	require.NoError(t, err)
	require.False(t, changed)
	require.Nil(t, cleanup)

	_, _, err = store.SetImageCropTx(ctx, tx, imageID, sampler.Crop{}, &sampler.Crop{})
	require.ErrorIs(t, err, sampler.ErrCropChanged)

	count, err := tx.From(schema.ImageFormattedTable).Where(schema.ImageFormattedTableImageIDCol.Eq(imageID),
		schema.ImageFormattedTableFormatCol.Eq(format)).CountContext(ctx)
	require.NoError(t, err)
	require.Zero(t, count)
	require.NoError(t, tx.Rollback())

	after, err := store.FormattedImage(ctx, imageID, format)
	require.NoError(t, err)
	require.Equal(t, before.ID(), after.ID())
	require.NoError(t, store.SetImageCrop(ctx, imageID, crop))
	_, err = store.Image(ctx, int(before.ID()))
	require.ErrorIs(t, err, ErrImageNotFound)
}
