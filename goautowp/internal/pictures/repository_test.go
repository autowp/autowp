package pictures

import (
	"bytes"
	"context"
	"database/sql"
	"io"
	"math/rand"
	"net"
	"os"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/autowp/goautowp/internal/compliance"
	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/image/storage"
	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/textstorage"
	"github.com/autowp/goautowp/internal/util"
	"github.com/doug-martin/goqu/v9"
	_ "github.com/doug-martin/goqu/v9/dialect/postgres" // enable postgres dialect
	"github.com/google/uuid"
	_ "github.com/lib/pq" // enable postgres driver
	"github.com/stretchr/testify/require"
	"gopkg.in/gographics/imagick.v3/imagick"
)

func createRandomUser(t *testing.T, db *goqu.Database) int64 {
	t.Helper()

	random := rand.New(rand.NewSource(time.Now().UnixNano())) //nolint:gosec // Fixture data only.

	emailAddr := "test" + strconv.Itoa(random.Int()) + "@example.com"
	name := "ivan"
	insertQuery := db.Insert(schema.UserTable).
		Rows(goqu.Record{
			schema.UserTableLoginColName:          nil,
			schema.UserTableEmailColName:          emailAddr,
			schema.UserTablePasswordColName:       nil,
			schema.UserTableEmailToCheckColName:   nil,
			schema.UserTableHideEmailColName:      true,
			schema.UserTableEmailCheckCodeColName: nil,
			schema.UserTableNameColName:           name,
			schema.UserTableRegDateColName:        goqu.Func("NOW"),
			schema.UserTableLastOnlineColName:     goqu.Func("NOW"),
			schema.UserTableTimezoneColName:       "Europe/Moscow",
			schema.UserTableLastIPColName:         goqu.Func("inet", "127.0.0.1"),
			schema.UserTableLanguageColName:       schema.EnglishLanguageCode,
			schema.UserTableUUIDColName:           uuid.New().String(),
		})

	var id int64

	success, err := insertQuery.Returning(schema.UserTableIDCol).Executor().ScanValContext(t.Context(), &id)
	require.NoError(t, err)
	require.True(t, success)

	return id
}

func repositoryWithCallbacks(
	t *testing.T,
	afterPictureAcceptedAchievements func(ctx context.Context, ownerID sql.NullInt64, moderatorID int64) error,
	afterPictureQueuedForRemoval func(ctx context.Context, moderatorID int64) error,
) (*goqu.Database, *Repository) {
	t.Helper()

	cfg := config.LoadConfig("../..")
	db, err := sql.Open("postgres", cfg.PostgresDSN)
	require.NoError(t, err)
	db.SetMaxOpenConns(2)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	goquDB := goqu.New("postgres", db)

	imageStorage, err := storage.NewStorage(goquDB, cfg.ImageStorage)
	require.NoError(t, err)

	textStorage := textstorage.New(goquDB)
	itemParentLanguageRepository := items.NewItemParentLanguageRepository(goquDB, cfg.ContentLanguages)
	itemsRepo := items.NewRepository(
		goquDB,
		cfg.MostsMinCarsCount,
		itemParentLanguageRepository,
		textStorage,
		imageStorage,
	)

	complianceRepo := compliance.NewRepository(goquDB, textStorage)

	return goquDB, NewRepository(RepositoryDependencies{
		DB:                    goquDB,
		ImageStorage:          imageStorage,
		TextStorageRepository: textStorage,
		ItemsRepository:       itemsRepo,
		ComplianceRepository:  complianceRepo,
		RabbitMQ:              cfg.RabbitMQ,
		DuplicateFinderConfig: cfg.DuplicateFinder,
		AfterPictureAccepted:  func(context.Context) error { return nil },
		AwardAcceptance: func(ctx context.Context, _ *goqu.TxDatabase, owner sql.NullInt64, id int64) (func(), error) {
			return func() { require.NoError(t, afterPictureAcceptedAchievements(ctx, owner, id)) }, nil
		},
		AwardRemoval: func(ctx context.Context, _ *goqu.TxDatabase, id int64) (func(), error) {
			return func() { require.NoError(t, afterPictureQueuedForRemoval(ctx, id)) }, nil
		},
	})
}

func repository(t *testing.T) (*goqu.Database, *Repository) {
	t.Helper()

	return repositoryWithCallbacks(t,
		func(context.Context, sql.NullInt64, int64) error { return nil },
		func(context.Context, int64) error { return nil },
	)
}

func createTestPicture(t *testing.T, db *goqu.Database, ownerID sql.NullInt64) int64 {
	t.Helper()

	repo := new(Repository)

	var pgIP schema.NullInet

	err := pgIP.Scan(net.IPv4(127, 0, 0, 1).String())
	require.NoError(t, err)

	var id int64

	// Status is deliberately Removed, not Inbox: neither Accept nor QueueRemove requires
	// any particular starting status, and Inbox would race against TestInbox's
	// unscoped inbox-count assertion elsewhere in the suite (both hit the same shared
	// Postgres test DB, and `go test ./...` runs packages concurrently).
	const maxAttempts = 5
	for range maxAttempts {
		success, insertErr := db.Insert(schema.PictureTable).Rows(schema.PictureRow{
			Identity:  repo.randomIdentity(),
			Status:    schema.PictureStatusRemoved,
			IP:        pgIP,
			CreatedAt: time.Now(),
			OwnerID:   ownerID,
			Point:     schema.NullPoint{Valid: false},
		}).OnConflict(goqu.DoNothing()).Returning(schema.PictureTableIDCol).Executor().ScanValContext(t.Context(), &id)
		require.NoError(t, insertErr)

		if success {
			return id
		}
	}

	t.Fatal("could not allocate a unique test picture identity")

	return id
}

func containsOwnerID(rows []RatingUser, ownerID int64) bool {
	for _, row := range rows {
		if row.OwnerID == ownerID {
			return true
		}
	}

	return false
}

func containsFanUserID(rows []RatingFan, userID int64) bool {
	for _, row := range rows {
		if row.UserID == userID {
			return true
		}
	}

	return false
}

func markUserDeleted(ctx context.Context, t *testing.T, db *goqu.Database, userID int64) {
	t.Helper()

	_, err := db.Update(schema.UserTable).
		Set(goqu.Record{schema.UserTableDeletedColName: true}).
		Where(schema.UserTableIDCol.Eq(userID)).
		Executor().ExecContext(ctx)
	require.NoError(t, err)
}

func TestTopLikesAndTopOwnerFansExcludeDeletedUsers(t *testing.T) {
	t.Parallel()

	db, repo := repository(t)
	ctx := t.Context()

	owner := createRandomUser(t, db)
	voter := createRandomUser(t, db)
	pictureID := createTestPicture(t, db, sql.NullInt64{Int64: owner, Valid: true})

	_, err := repo.Vote(ctx, pictureID, 1, voter)
	require.NoError(t, err)

	topLikes, err := repo.TopLikes(ctx, 1000)
	require.NoError(t, err)
	require.True(t, containsOwnerID(topLikes, owner))

	secondFan := createRandomUser(t, db)
	disliker := createRandomUser(t, db)
	_, err = repo.Vote(ctx, pictureID, 1, secondFan)
	require.NoError(t, err)
	_, err = repo.Vote(ctx, pictureID, -1, disliker)
	require.NoError(t, err)
	_, err = repo.Vote(ctx, pictureID, 1, owner)
	require.NoError(t, err)

	fans, err := repo.TopOwnerFans(ctx, owner, 1000)
	require.NoError(t, err)
	require.Equal(t, []RatingFan{{UserID: voter, Volume: 1}, {UserID: secondFan, Volume: 1}}, fans)

	markUserDeleted(ctx, t, db, owner)

	topLikes, err = repo.TopLikes(ctx, 1000)
	require.NoError(t, err)
	require.False(t, containsOwnerID(topLikes, owner))

	markUserDeleted(ctx, t, db, voter)

	fans, err = repo.TopOwnerFans(ctx, owner, 1000)
	require.NoError(t, err)
	require.False(t, containsFanUserID(fans, voter))
}

func TestAcceptCallsAchievementsCallback(t *testing.T) {
	t.Parallel()

	type call struct {
		ownerID     sql.NullInt64
		moderatorID int64
	}

	var calls []call

	db, repo := repositoryWithCallbacks(t,
		func(_ context.Context, ownerID sql.NullInt64, moderatorID int64) error {
			calls = append(calls, call{ownerID, moderatorID})

			return nil
		},
		func(context.Context, int64) error { return nil },
	)

	ctx := t.Context()
	ownerID := createRandomUser(t, db)
	moderatorID := createRandomUser(t, db)
	pictureID := createTestPicture(t, db, sql.NullInt64{Int64: ownerID, Valid: true})

	isFirstTime, success, err := repo.Accept(ctx, pictureID, moderatorID, schema.PictureStatusRemoved)
	require.NoError(t, err)
	require.True(t, success)
	require.True(t, isFirstTime)
	require.Len(t, calls, 1)
	require.True(t, calls[0].ownerID.Valid)
	require.Equal(t, ownerID, calls[0].ownerID.Int64)
	require.Equal(t, moderatorID, calls[0].moderatorID)

	// Re-accepting an already-accepted picture must NOT fire the callback again.
	isFirstTime, success, err = repo.Accept(ctx, pictureID, moderatorID, schema.PictureStatusRemoved)
	require.NoError(t, err)
	require.False(t, success)
	require.False(t, isFirstTime)
	require.Len(t, calls, 1)
}

func TestQueueRemoveCallsAchievementsCallback(t *testing.T) {
	t.Parallel()

	var calledWith []int64

	db, repo := repositoryWithCallbacks(t,
		func(context.Context, sql.NullInt64, int64) error { return nil },
		func(_ context.Context, moderatorID int64) error {
			calledWith = append(calledWith, moderatorID)

			return nil
		},
	)

	ctx := t.Context()
	moderatorID := createRandomUser(t, db)
	pictureID := createTestPicture(t, db, sql.NullInt64{})

	success, err := repo.QueueRemove(ctx, pictureID, moderatorID, schema.PictureStatusRemoved)
	require.NoError(t, err)
	require.True(t, success)
	require.Equal(t, []int64{moderatorID}, calledWith)
}

func TestImageExif(t *testing.T) {
	t.Parallel()

	goquDB, repo := repository(t)
	textStorage := textstorage.New(goquDB)
	ctx := t.Context()

	userID := createRandomUser(t, goquDB)

	handle, err := os.OpenFile("../../tests/testdata/images/test_exif.jpeg", os.O_RDONLY, 0)
	require.NoError(t, err)

	defer util.Close(handle)

	pictureID, _, err := repo.AddPictureFromReader(ctx, handle, UploadOptions{
		UserID:     userID,
		RemoteAddr: "127.0.0.1",
	})
	require.NoError(t, err)

	picture, err := repo.Picture(
		ctx,
		&query.PictureListOptions{ID: pictureID},
		&PictureFields{},
		OrderByNone,
	)
	require.NoError(t, err)

	require.EqualValues(t, 2022, picture.TakenYear.Int16)
	require.EqualValues(t, 11, picture.TakenMonth.Byte)
	require.EqualValues(t, 15, picture.TakenDay.Byte)
	require.NotEmpty(t, picture.CopyrightsTextID.Int32)

	text, err := textStorage.Text(ctx, picture.CopyrightsTextID.Int32)
	require.NoError(t, err)
	require.Equal(t, "Corey Escobar ©2021 Courtesy of RM Sotheby's", text)

	require.False(t, picture.Point.Valid)
}

func TestImageExifGPS(t *testing.T) {
	t.Parallel()

	goquDB, repo := repository(t)
	ctx := t.Context()

	userID := createRandomUser(t, goquDB)

	handle, err := os.OpenFile("../../tests/testdata/images/test_exif_gps.jpeg", os.O_RDONLY, 0)
	require.NoError(t, err)

	defer util.Close(handle)

	pictureID, _, err := repo.AddPictureFromReader(ctx, handle, UploadOptions{
		UserID:     userID,
		RemoteAddr: "127.0.0.1",
	})
	require.NoError(t, err)

	picture, err := repo.Picture(
		ctx,
		&query.PictureListOptions{ID: pictureID},
		&PictureFields{},
		OrderByNone,
	)
	require.NoError(t, err)

	require.EqualValues(t, 2008, picture.TakenYear.Int16)
	require.EqualValues(t, 10, picture.TakenMonth.Byte)
	require.EqualValues(t, 22, picture.TakenDay.Byte)
	require.True(t, picture.Point.Valid)
	require.InDelta(t, 43.464455, picture.Point.Point.Y(), 0.001)
	require.InDelta(t, 11.881478333333334, picture.Point.Point.X(), 0.001)
}

func TestImageBlackEdgeCrop(t *testing.T) {
	t.Parallel()

	goquDB, repo := repository(t)
	ctx := t.Context()

	userID := createRandomUser(t, goquDB)

	handle, err := os.OpenFile("../../tests/testdata/images/black-edge.jpeg", os.O_RDONLY, 0)
	require.NoError(t, err)

	defer util.Close(handle)

	pictureID, _, err := repo.AddPictureFromReader(ctx, handle, UploadOptions{
		UserID:     userID,
		RemoteAddr: "127.0.0.1",
	})
	require.NoError(t, err)

	cfg := config.LoadConfig("../..")

	picture, err := repo.Picture(
		ctx,
		&query.PictureListOptions{ID: pictureID},
		&PictureFields{},
		OrderByNone,
	)
	require.NoError(t, err)

	imageStorage, err := storage.NewStorage(goquDB, cfg.ImageStorage)
	require.NoError(t, err)

	image, err := imageStorage.FormattedImage(ctx, int(picture.ImageID.Int64), "picture-thumb-large")
	require.NoError(t, err)

	imageBlob, err := imageStorage.ImageBlob(ctx, int(image.ID()))
	require.NoError(t, err)

	mw := imagick.NewMagickWand()
	defer mw.Destroy()

	imgBytes, err := io.ReadAll(imageBlob)
	require.NoError(t, err)

	err = mw.ReadImageBlob(imgBytes)
	require.NoError(t, err)

	color, err := mw.GetImagePixelColor(0, 2730)
	require.NoError(t, err)

	defer color.Destroy()

	require.InDelta(t, 0, color.GetRed(), 0.01)
	require.InDelta(t, 0, color.GetBlue(), 0.01)
	require.InDelta(t, 0, color.GetGreen(), 0.01)
}

func TestClearExpiredPictureRechecksStatus(t *testing.T) {
	t.Parallel()
	db, repo := repository(t)
	ctx := t.Context()
	id := createTestPicture(t, db, sql.NullInt64{})
	moderator := createRandomUser(t, db)
	expire := func() {
		_, err := db.Update(schema.PictureTable).Set(goqu.Record{
			schema.PictureTableStatusColName: schema.PictureStatusRemoving, schema.PictureTableRemovingDateColName: nil,
		}).Where(schema.PictureTableIDCol.Eq(id)).Executor().ExecContext(ctx)
		require.NoError(t, err)
	}
	expire()

	_, ok, err := repo.Accept(ctx, id, moderator, schema.PictureStatusRemoving)
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, repo.clearExpiredPicture(ctx, id))
	exists, err := db.From(schema.PictureTable).Where(schema.PictureTableIDCol.Eq(id)).CountContext(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, exists)
	expire()
	require.NoError(t, repo.clearExpiredPicture(ctx, id))
	exists, err = db.From(schema.PictureTable).Where(schema.PictureTableIDCol.Eq(id)).CountContext(ctx)
	require.NoError(t, err)
	require.Zero(t, exists)
}

func TestFailedPictureInsertRemovesUpload(t *testing.T) {
	t.Parallel()
	db, repo := repository(t)
	ctx := t.Context()

	pool, ok := db.Db.(*sql.DB)
	require.True(t, ok)
	pool.SetMaxOpenConns(1)

	_, err := db.ExecContext(ctx, `
 CREATE TEMP TABLE image (LIKE public.image INCLUDING ALL);
 CREATE TEMP TABLE image_formatted (LIKE public.image_formatted INCLUDING ALL);
 CREATE TEMP TABLE picture (LIKE public.picture INCLUDING ALL, CHECK(false));`)
	require.NoError(t, err)
	file, err := os.Open("../../tests/testdata/images/test.jpg")
	require.NoError(t, err)

	defer util.Close(file)

	_, _, err = repo.AddPictureFromReader(ctx, file, UploadOptions{RemoteAddr: "127.0.0.1"})
	require.ErrorContains(t, err, "check constraint")
	n, err := db.From(schema.ImageTable).CountContext(ctx)
	require.NoError(t, err)
	require.Zero(t, n)
}

func TestUploadRollsBackLinksAndEXIF(t *testing.T) {
	t.Parallel()
	db, repo := repository(t)
	ctx := t.Context()
	pool, ok := db.Db.(*sql.DB)
	require.True(t, ok)
	pool.SetMaxOpenConns(1)

	_, err := db.ExecContext(ctx, `
 CREATE TEMP TABLE image (LIKE public.image INCLUDING ALL);
 CREATE TEMP TABLE picture (LIKE public.picture INCLUDING ALL);
 CREATE TEMP TABLE picture_item (LIKE public.picture_item INCLUDING ALL);
 CREATE TEMP TABLE textstorage_text (LIKE public.textstorage_text INCLUDING ALL, CHECK(false));`)
	require.NoError(t, err)
	file, err := os.Open("../../tests/testdata/images/test_exif.jpeg")
	require.NoError(t, err)

	defer util.Close(file)

	opts := UploadOptions{RemoteAddr: "127.0.0.1", AuthorID: 2147483647}
	_, _, err = repo.AddPictureFromReader(ctx, file, opts)
	require.ErrorIs(t, err, ErrInvalidUploadAuthor)
	_, err = file.Seek(0, io.SeekStart)
	require.NoError(t, err)

	opts.AuthorID = 0
	_, _, err = repo.AddPictureFromReader(ctx, file, opts)
	require.ErrorContains(t, err, "check constraint")
	n, err := db.From(schema.PictureTable).CountContext(ctx)
	require.NoError(t, err)
	require.Zero(t, n)
	n, err = db.From(schema.ImageTable).CountContext(ctx)
	require.NoError(t, err)
	require.Zero(t, n)
}

func TestCommittedUploadSurvivesUnavailableDerivatives(t *testing.T) {
	t.Parallel()
	db, repo := repository(t)
	ctx := t.Context()
	cfg := config.LoadConfig("../..")
	delete(cfg.ImageStorage.Formats, "picture-thumb-medium")
	images, err := storage.NewStorage(db, cfg.ImageStorage)
	require.NoError(t, err)

	repo.imageStorage = images
	// RabbitMQ rejects declarations under its reserved prefix.
	repo.dfConfig.Queue = "amq." + uuid.NewString()
	file, err := os.Open("../../tests/testdata/images/test.jpg")
	require.NoError(t, err)

	defer util.Close(file)

	userID := createRandomUser(t, db)
	opts := UploadOptions{UserID: userID, RemoteAddr: "127.0.0.1", RequestID: uuid.NewString()}
	id, created, err := repo.AddPictureFromReader(ctx, file, opts)
	require.NoError(t, err)
	require.True(t, created)
	require.Positive(t, id)

	repeatedID, created, err := repo.AddPictureFromReader(ctx, file, opts)
	require.NoError(t, err)
	require.False(t, created)
	require.Equal(t, id, repeatedID)

	var imageID int

	ok, err := db.Select(schema.PictureTableImageIDCol).
		From(schema.PictureTable).
		Where(schema.PictureTableIDCol.Eq(id)).
		ScanValContext(ctx, &imageID)
	require.NoError(t, err)
	require.True(t, ok)

	img, err := images.Image(ctx, imageID)
	require.NoError(t, err)
	require.NotContains(t, img.Filepath(), "autowp_")

	original, err := images.ImageBlob(ctx, imageID)
	require.NoError(t, err)

	defer util.Close(original)

	data, err := io.ReadAll(original)
	require.NoError(t, err)
	expected, err := os.ReadFile("../../tests/testdata/images/test.jpg")
	require.NoError(t, err)
	require.Equal(t, expected, data)
}

func TestUploadRollsBackOnSubscriptionFailure(t *testing.T) {
	t.Parallel()
	db, repo := repository(t)
	ctx := t.Context()
	pool, ok := db.Db.(*sql.DB)
	require.True(t, ok)
	pool.SetMaxOpenConns(1)

	userID := createRandomUser(t, db)
	_, err := db.ExecContext(
		ctx,
		"CREATE TEMP TABLE comment_topic_subscribe (LIKE public.comment_topic_subscribe INCLUDING ALL, CHECK(false))",
	)
	require.NoError(t, err)
	file, err := os.Open("../../tests/testdata/images/test.jpg")
	require.NoError(t, err)

	defer util.Close(file)

	id, _, err := repo.AddPictureFromReader(
		ctx,
		file,
		UploadOptions{UserID: userID, RemoteAddr: "127.0.0.1", Submission: &UserSubmission{Comment: "Rollback"}},
	)
	require.ErrorContains(t, err, "comments.Subscribe")
	require.Zero(t, id)

	count, err := db.From(schema.CommentMessageTable).
		Where(schema.CommentMessageTableAuthorIDCol.Eq(userID)).
		CountContext(ctx)
	require.NoError(t, err)
	require.Zero(t, count)

	var uploads int

	found, err := db.From(schema.UserTable).
		Select(schema.UserTablePicturesAddedCol).
		Where(schema.UserTableIDCol.Eq(userID)).
		ScanValContext(ctx, &uploads)
	require.NoError(t, err)
	require.True(t, found)
	require.Zero(t, uploads)
}

func TestConcurrentPictureVotes(t *testing.T) {
	t.Parallel()
	db, repo := repository(t)
	ctx := t.Context()
	id := createTestPicture(t, db, sql.NullInt64{})
	voters := []int64{createRandomUser(t, db), createRandomUser(t, db)}

	type result struct {
		summary *VoteSummary
		err     error
	}

	results := make(chan result, len(voters))
	for _, user := range voters {
		go func() { summary, err := repo.Vote(ctx, id, 1, user); results <- result{summary, err} }()
	}

	totals := make([]int32, 0, len(voters))

	for range voters {
		r := <-results
		require.NoError(t, r.err)
		totals = append(totals, r.summary.Positive)
	}

	require.ElementsMatch(t, []int32{1, 2}, totals)

	summary, err := repo.Vote(ctx, id, -1, voters[0])
	require.NoError(t, err)
	require.Equal(t, &VoteSummary{Value: -1, Positive: 1, Negative: 1}, summary)
}

func TestConcurrentPictureModeration(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32

	db, repo := repositoryWithCallbacks(t, func(context.Context, sql.NullInt64, int64) error {
		calls.Add(1)

		return nil
	}, func(context.Context, int64) error { return nil })
	ctx := t.Context()
	id := createTestPicture(t, db, sql.NullInt64{})
	moderator := createRandomUser(t, db)

	type result struct {
		first, changed bool
		err            error
	}

	done := make(chan result, 2)

	for range 2 {
		go func() {
			first, changed, err := repo.Accept(ctx, id, moderator, schema.PictureStatusRemoved)
			done <- result{first, changed, err}
		}()
	}

	changes := make([]bool, 0, 2)

	for range 2 {
		r := <-done
		require.NoError(t, r.err)
		require.Equal(t, r.changed, r.first)
		changes = append(changes, r.changed)
	}

	require.ElementsMatch(t, []bool{true, false}, changes)
	require.EqualValues(t, 1, calls.Load())

	_, err := repo.QueueRemove(ctx, id, moderator, schema.PictureStatusRemoved)
	require.ErrorIs(t, err, ErrStatusChanged)
	changed, err := repo.QueueRemove(ctx, id, moderator, schema.PictureStatusAccepted)
	require.NoError(t, err)
	require.True(t, changed)
	changed, err = repo.QueueRemove(ctx, id, moderator, schema.PictureStatusAccepted)
	require.NoError(t, err)
	require.False(t, changed)
}

func TestCancelPictureEditAfterVote(t *testing.T) {
	t.Parallel()
	db, repo := repository(t)
	id := createTestPicture(t, db, sql.NullInt64{})
	moderator := createRandomUser(t, db)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	notified := false
	err := repo.WithEdit(ctx, id, func(edit *Edit) error {
		if _, err := edit.CreateModerVote(ctx, id, moderator, 0, "cancel"); err != nil {
			return err
		}

		edit.AfterCommit(func(context.Context) { notified = true })
		cancel()

		return nil
	})
	require.Error(t, err)
	require.False(t, notified)
	voted, err := repo.HasVote(t.Context(), id, moderator)
	require.NoError(t, err)
	require.False(t, voted)
}

func TestAcceptanceRollsBackOnAwardFailure(t *testing.T) {
	t.Parallel()
	db, repo := repository(t)
	id := createTestPicture(t, db, sql.NullInt64{})
	moderator := createRandomUser(t, db)
	award := repo.awardAcceptance
	repo.awardAcceptance = func(context.Context, *goqu.TxDatabase, sql.NullInt64, int64) (func(), error) {
		return nil, context.Canceled
	}
	_, changed, err := repo.Accept(t.Context(), id, moderator, schema.PictureStatusRemoved)
	require.ErrorIs(t, err, context.Canceled)
	require.False(t, changed)

	repo.awardAcceptance = award
	first, changed, err := repo.Accept(t.Context(), id, moderator, schema.PictureStatusRemoved)
	require.NoError(t, err)
	require.True(t, first && changed)
}

func TestUploadRollsBackOnPictureQueueFailure(t *testing.T) {
	t.Parallel()
	db, repo := repository(t)
	ctx := t.Context()
	pool, ok := db.Db.(*sql.DB)
	require.True(t, ok)
	pool.SetMaxOpenConns(1)

	owner := createRandomUser(t, db)
	_, err := pool.ExecContext(ctx, `
 CREATE TEMP TABLE telegram_picture_delivery (LIKE public.telegram_picture_delivery INCLUDING ALL);
 CREATE FUNCTION pg_temp.reject_enqueue() RETURNS trigger LANGUAGE plpgsql AS
 $$ BEGIN RAISE EXCEPTION 'injected enqueue failure'; END $$;
 CREATE TRIGGER reject_enqueue BEFORE INSERT ON telegram_picture_delivery
 FOR EACH STATEMENT EXECUTE FUNCTION pg_temp.reject_enqueue();`)
	require.NoError(t, err)
	file, err := os.Open("../../tests/testdata/images/test.jpg")
	require.NoError(t, err)

	defer util.Close(file)

	id, _, err := repo.AddPictureFromReader(
		ctx,
		file,
		UploadOptions{UserID: owner, RemoteAddr: "127.0.0.1", Submission: &UserSubmission{}},
	)
	require.ErrorContains(t, err, "injected enqueue failure")
	require.Zero(t, id)

	count, err := db.From(schema.PictureTable).Where(schema.PictureTableOwnerIDCol.Eq(owner)).CountContext(ctx)
	require.NoError(t, err)
	require.Zero(t, count)
}

func TestTruncatedImageHeader(t *testing.T) {
	t.Parallel()

	for _, file := range [][]byte{{0xff, 0xd8, 0xff, 0xe0, 0x0, 0x10}, []byte("\x89PNG\r\n\x1a\n")} {
		_, _, _, err := readPictureInfo(bytes.NewReader(file))
		require.ErrorIs(t, err, ErrInvalidImage)
	}
}

func TestNameDataOrdersContentPerPicture(t *testing.T) {
	t.Parallel()

	db, repo := repository(t)
	userID := createRandomUser(t, db)
	vehicle := schema.ItemRow{ItemTypeID: schema.ItemTableItemTypeIDVehicle}
	firstItem, err := repo.itemsRepository.CreateItem(t.Context(), vehicle, "First", userID)
	require.NoError(t, err)
	secondItem, err := repo.itemsRepository.CreateItem(t.Context(), vehicle, "Second", userID)
	require.NoError(t, err)

	rows := make([]*schema.PictureRow, 0, 2)

	for _, left := range []int{20, 0} {
		id := createTestPicture(t, db, sql.NullInt64{})
		rows = append(rows, &schema.PictureRow{ID: id})

		for itemID, cropLeft := range map[int64]int{firstItem: left, secondItem: 0} {
			_, err := db.Insert(schema.PictureItemTable).Rows(goqu.Record{
				schema.PictureItemTablePictureIDColName: id,
				schema.PictureItemTableTypeColName:      schema.PictureItemTypeContent,
				schema.PictureItemTableItemIDColName:    itemID,
				schema.PictureItemTableCropLeftColName:  cropLeft,
			}).Executor().ExecContext(t.Context())
			require.NoError(t, err)
		}
	}

	opts := NameDataOptions{Language: schema.EnglishLanguageCode}
	batch, err := repo.NameData(t.Context(), rows, opts)
	require.NoError(t, err)

	for i, row := range rows {
		single, err := repo.NameData(t.Context(), []*schema.PictureRow{row}, opts)
		require.NoError(t, err)
		require.Equal(t, single[row.ID], batch[row.ID])
		require.Len(t, batch[row.ID].Items, 2)
		require.Equal(t, []string{"Second", "First"}[i], batch[row.ID].Items[0].Item.Name)
	}
}
