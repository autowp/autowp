package comments

import (
	"context"
	"database/sql"
	"math/rand"
	"net"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/Nerzal/gocloak/v14"
	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/hosts"
	"github.com/autowp/goautowp/internal/i18nbundle"
	"github.com/autowp/goautowp/internal/image/storage"
	"github.com/autowp/goautowp/internal/messaging"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/users"
	"github.com/doug-martin/goqu/v9"
	_ "github.com/doug-martin/goqu/v9/dialect/postgres" // enable postgres dialect
	"github.com/google/uuid"
	_ "github.com/lib/pq" // enable postgres driver
	"github.com/stretchr/testify/require"
)

func createRandomUser(ctx context.Context, t *testing.T, db *goqu.Database) int64 {
	t.Helper()

	random := rand.New(rand.NewSource(time.Now().UnixNano())) //nolint:gosec // Fixture data only.

	emailAddr := "test" + strconv.Itoa(random.Int()) + "@example.com"
	name := "ivan"

	var id int64

	success, err := db.Insert(schema.UserTable).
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
			schema.UserTableLastIPColName:         goqu.Func("INET", "127.0.0.1"),
			schema.UserTableLanguageColName:       schema.EnglishLanguageCode,
			schema.UserTableVotesLeftColName:      1,
			schema.UserTableUUIDColName:           uuid.New().String(),
		}).
		Returning(schema.UserTableIDCol).
		Executor().ScanValContext(ctx, &id)
	require.NoError(t, err)
	require.True(t, success)

	return id
}

// createTestPicture inserts a dedicated picture row so tests posting
// "pictures"-type comments against it aren't racing CleanBrokenMessages
// (which deletes any pictures-type comment whose item_id has no matching
// picture row) against other t.Parallel() tests sharing a hardcoded item_id.
func createTestPicture(t *testing.T, db *goqu.Database) int64 {
	t.Helper()

	identity := "t" + uuid.NewString()[:8]

	var pgIP schema.NullInet

	err := pgIP.Scan(net.IPv4(127, 0, 0, 1).String())
	require.NoError(t, err)

	var id int64

	success, err := db.Insert(schema.PictureTable).Rows(schema.PictureRow{
		Identity:  identity,
		Status:    schema.PictureStatusAccepted,
		IP:        pgIP,
		CreatedAt: time.Now(),
		Point:     schema.NullPoint{Valid: false},
	}).Returning(schema.PictureTableIDCol).Executor().ScanValContext(t.Context(), &id)
	require.NoError(t, err)
	require.True(t, success)

	return id
}

func createRepositoryWithCallback(
	t *testing.T, afterCommentAdded AwardComment,
) (*Repository, *goqu.Database) {
	t.Helper()

	cfg := config.LoadConfig("../..")

	db, err := sql.Open("postgres", cfg.PostgresDSN)
	require.NoError(t, err)
	db.SetMaxOpenConns(2)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	goquDB := goqu.New("postgres", db)

	client := gocloak.NewClient(cfg.Keycloak.URL)

	imageStorage, err := storage.NewStorage(goquDB, cfg.ImageStorage)
	require.NoError(t, err)

	usersRepository := users.NewRepository(
		goquDB,
		cfg.Languages,
		client,
		cfg.Keycloak,
		cfg.MessageInterval,
		imageStorage,
	)

	hostsManager := hosts.NewManager(cfg.Languages)

	i, err := i18nbundle.New()
	require.NoError(t, err)

	messagingRepository := messaging.NewRepository(
		goquDB,
		func(_ context.Context, _ []int64) error {
			return nil
		},
		i,
	)

	repo := NewRepository(goquDB, usersRepository, messagingRepository, hostsManager, afterCommentAdded)

	return repo, goquDB
}

func createRepository(t *testing.T) (*Repository, *goqu.Database) {
	t.Helper()

	return createRepositoryWithCallback(t, nil)
}

func TestAdd(t *testing.T) {
	t.Parallel()

	repo, db := createRepository(t)
	ctx := t.Context()
	userID := createRandomUser(ctx, t, db)

	var (
		commentType = schema.CommentMessageTypeIDPictures
		itemID      = createTestPicture(t, db)
	)

	_, err := repo.Add(ctx, AddOptions{
		TypeID:     commentType,
		ItemID:     itemID,
		UserID:     userID,
		Message:    "Test message",
		RemoteAddr: "127.0.0.1",
	})
	require.NoError(t, err)
}

func TestAddCallsAfterCommentAdded(t *testing.T) {
	t.Parallel()

	var calledWith []int64

	repo, db := createRepositoryWithCallback(
		t,
		func(_ context.Context, _ *goqu.TxDatabase, authorID int64) (func(), error) {
			return func() { calledWith = append(calledWith, authorID) }, nil
		},
	)
	ctx := t.Context()
	userID := createRandomUser(ctx, t, db)

	var (
		commentType = schema.CommentMessageTypeIDPictures
		itemID      = createTestPicture(t, db)
	)

	_, err := repo.Add(ctx, AddOptions{
		TypeID:     commentType,
		ItemID:     itemID,
		UserID:     userID,
		Message:    "Test message",
		RemoteAddr: "127.0.0.1",
	})
	require.NoError(t, err)
	require.Equal(t, []int64{userID}, calledWith)

	_, err = repo.Add(ctx, AddOptions{
		TypeID:     commentType,
		ItemID:     itemID,
		UserID:     userID,
		Message:    "Second message",
		RemoteAddr: "127.0.0.1",
	})
	require.NoError(t, err)
	require.Equal(t, []int64{userID, userID}, calledWith)
}

func containsAuthorID(rows []RatingUser, authorID int64) bool {
	for _, row := range rows {
		if row.AuthorID == authorID {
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

func TestAssertItemRejectsRemovedPicture(t *testing.T) {
	t.Parallel()

	repo, db := createRepository(t)
	ctx := t.Context()

	pictureID := createTestPicture(t, db)

	err := repo.AssertItem(ctx, schema.CommentMessageTypeIDPictures, pictureID)
	require.NoError(t, err)

	_, err = db.Update(schema.PictureTable).
		Set(goqu.Record{schema.PictureTableStatusColName: schema.PictureStatusRemoved}).
		Where(schema.PictureTableIDCol.Eq(pictureID)).
		Executor().ExecContext(ctx)
	require.NoError(t, err)

	err = repo.AssertItem(ctx, schema.CommentMessageTypeIDPictures, pictureID)
	require.ErrorIs(t, err, ErrPictureRemoved)
}

func TestAssertItemRejectsClosedForumsTopic(t *testing.T) {
	t.Parallel()

	repo, db := createRepository(t)
	ctx := t.Context()

	author := createRandomUser(ctx, t, db)

	var topicID int64

	success, err := db.Insert(schema.ForumsTopicsTable).
		Rows(goqu.Record{
			schema.ForumsTopicsTableNameColName:     "Test topic",
			schema.ForumsTopicsTableAuthorIDColName: author,
		}).
		Returning(schema.ForumsTopicsTableIDCol).
		Executor().ScanValContext(ctx, &topicID)
	require.NoError(t, err)
	require.True(t, success)

	err = repo.AssertItem(ctx, schema.CommentMessageTypeIDForums, topicID)
	require.NoError(t, err)

	_, err = db.Update(schema.ForumsTopicsTable).
		Set(goqu.Record{schema.ForumsTopicsTableStatusColName: schema.ForumsTopicStatusClosed}).
		Where(schema.ForumsTopicsTableIDCol.Eq(topicID)).
		Executor().ExecContext(ctx)
	require.NoError(t, err)

	err = repo.AssertItem(ctx, schema.CommentMessageTypeIDForums, topicID)
	require.ErrorIs(t, err, ErrForumsTopicClosed)
}

func TestTopAuthorsAndAuthorsFansExcludeDeletedUsers(t *testing.T) {
	t.Parallel()

	repo, db := createRepository(t)
	ctx := t.Context()

	author := createRandomUser(ctx, t, db)
	voter := createRandomUser(ctx, t, db)

	commentType := schema.CommentMessageTypeIDPictures
	itemID := createTestPicture(t, db)

	commentID, err := repo.Add(ctx, AddOptions{
		TypeID:     commentType,
		ItemID:     itemID,
		UserID:     author,
		Message:    "Test message",
		RemoteAddr: "127.0.0.1",
	})
	require.NoError(t, err)

	_, err = repo.VoteComment(ctx, voter, commentID, 1)
	require.NoError(t, err)

	topAuthors, err := repo.TopAuthors(ctx, 1000)
	require.NoError(t, err)
	require.True(t, containsAuthorID(topAuthors, author))

	secondFan := createRandomUser(ctx, t, db)
	disliker := createRandomUser(ctx, t, db)
	_, err = repo.VoteComment(ctx, secondFan, commentID, 1)
	require.NoError(t, err)
	_, err = repo.VoteComment(ctx, disliker, commentID, -1)
	require.NoError(t, err)

	fans, err := repo.AuthorsFans(ctx, author, 1000)
	require.NoError(t, err)
	require.Equal(t, []RatingFan{{UserID: voter, Volume: 1}, {UserID: secondFan, Volume: 1}}, fans)

	markUserDeleted(ctx, t, db, author)

	topAuthors, err = repo.TopAuthors(ctx, 1000)
	require.NoError(t, err)
	require.False(t, containsAuthorID(topAuthors, author))

	markUserDeleted(ctx, t, db, voter)

	fans, err = repo.AuthorsFans(ctx, author, 1000)
	require.NoError(t, err)
	require.False(t, containsFanUserID(fans, voter))
}

func temporaryCommentsDB(t *testing.T) *sql.DB {
	t.Helper()

	cfg := config.LoadConfig("../..")
	// A reconnect must never fall back to cleaning permanent tables.
	dsn, err := url.Parse(cfg.PostgresDSN)
	require.NoError(t, err)

	query := dsn.Query()
	query.Set("search_path", "pg_temp")
	dsn.RawQuery = query.Encode()

	pool, err := sql.Open("postgres", dsn.String())
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })

	return pool
}

func TestCleanBrokenMessages(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	pool := temporaryCommentsDB(t)
	db := goqu.New("postgres", pool)
	repo := &Repository{db: db}

	// Parent IDs overlap across types and deliberately differ from message IDs.
	_, err := pool.ExecContext(ctx, `
		CREATE TEMP TABLE article (id integer PRIMARY KEY);
		CREATE TEMP TABLE voting (id integer PRIMARY KEY);
		CREATE TEMP TABLE picture (id integer PRIMARY KEY);
		CREATE TEMP TABLE item (id integer PRIMARY KEY);
		CREATE TEMP TABLE forums_topics (id integer PRIMARY KEY);
		CREATE TEMP TABLE comment_message (id integer PRIMARY KEY, type_id integer, item_id integer);
		CREATE TEMP TABLE comment_topic (type_id integer, item_id integer, PRIMARY KEY (type_id, item_id));
		INSERT INTO article VALUES (11);
		INSERT INTO voting VALUES (22);
		INSERT INTO picture VALUES (11);
		INSERT INTO item VALUES (11);
		INSERT INTO forums_topics VALUES (11);
		INSERT INTO comment_message (id, type_id, item_id) VALUES
			(101, 4, 11), (102, 3, 11), (103, 3, 22), (104, 4, 22), (105, 3, 11),
			(106, 1, 11), (107, 1, 22), (108, 2, 11), (109, 2, 22), (110, 5, 11), (111, 5, 22);
		INSERT INTO comment_topic SELECT DISTINCT type_id, item_id FROM comment_message;
		CREATE TEMP TABLE protected_topic (type_id integer, item_id integer,
			FOREIGN KEY (type_id, item_id) REFERENCES comment_topic(type_id, item_id));
		INSERT INTO protected_topic VALUES (3, 11);`)
	require.NoError(t, err)

	// A failed topic deletion must roll back message deletions as well.
	_, err = repo.CleanBrokenMessages(ctx)
	require.Error(t, err)
	_, err = pool.ExecContext(ctx, "DROP TABLE pg_temp.protected_topic")
	require.NoError(t, err)

	affected, err := repo.CleanBrokenMessages(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 6, affected)

	var ids []int64

	err = db.Select("id").
		From(schema.CommentMessageTable).
		Order(schema.CommentMessageTableIDCol.Asc()).
		ScanValsContext(ctx, &ids)
	require.NoError(t, err)
	require.Equal(t, []int64{101, 103, 106, 108, 110}, ids)

	var topics []string

	err = db.Select(goqu.L("type_id || ':' || item_id")).From(schema.CommentTopicTable).ScanValsContext(ctx, &topics)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"1:11", "2:11", "3:22", "4:11", "5:11"}, topics)

	affected, err = repo.CleanBrokenMessages(ctx)
	require.NoError(t, err)
	require.Zero(t, affected)
}

func TestCleanTopics(t *testing.T) {
	t.Parallel()

	repo, _ := createRepository(t)

	_, err := repo.CleanTopics(t.Context())
	require.NoError(t, err)
}

func TestItemMessageRoute(t *testing.T) {
	t.Parallel()

	route, err := itemMessageRoute(1, schema.ItemTableItemTypeIDTwins)
	require.NoError(t, err)
	require.Equal(t, []string{"/twins", "group", "1"}, route)

	route, err = itemMessageRoute(1, schema.ItemTableItemTypeIDMuseum)
	require.NoError(t, err)
	require.Equal(t, []string{"/museums", "1"}, route)

	for _, itemType := range []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDVehicle, 0} {
		route, err = itemMessageRoute(1, itemType)
		require.ErrorIs(t, err, errFailedToBuildURL)
		require.Nil(t, route)
	}
}

func TestCommentRollbackOnFailedAchievement(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, db := createRepositoryWithCallback(t, func(context.Context, *goqu.TxDatabase, int64) (func(), error) {
		return nil, context.DeadlineExceeded
	})
	uid := createRandomUser(ctx, t, db)
	id, err := repo.Add(ctx, AddOptions{
		TypeID: schema.CommentMessageTypeIDPictures, ItemID: createTestPicture(t, db),
		UserID: uid, Message: "Rollback", RemoteAddr: "127.0.0.1", RecordActivity: true,
	})
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Zero(t, id)

	count, err := db.From(schema.CommentMessageTable).
		Where(schema.CommentMessageTableAuthorIDCol.Eq(uid)).
		CountContext(ctx)
	require.NoError(t, err)
	require.Zero(t, count)
}

func TestAddDuringPictureRemoval(t *testing.T) {
	t.Parallel()
	repo, db := createRepository(t)
	ctx := t.Context()
	opts := AddOptions{
		TypeID: schema.CommentMessageTypeIDPictures, ItemID: createTestPicture(t, db),
		UserID: createRandomUser(ctx, t, db), Message: "Too late", RemoteAddr: "127.0.0.1",
	}
	require.NoError(t, repo.AssertItem(ctx, opts.TypeID, opts.ItemID))
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)

	defer func() { _ = tx.Rollback() }()

	_, err = tx.Update(schema.PictureTable).
		Set(goqu.Record{schema.PictureTableStatusColName: schema.PictureStatusRemoved}).
		Where(schema.PictureTableIDCol.Eq(opts.ItemID)).
		Executor().
		ExecContext(ctx)
	require.NoError(t, err)

	done := make(chan error, 1)

	go func() {
		_, addErr := repo.Add(ctx, opts)
		done <- addErr
	}()

	waitForCommentLock(t, tx)
	require.NoError(t, tx.Commit())
	require.ErrorIs(t, <-done, ErrPictureRemoved)

	_, err = db.Delete(schema.PictureTable).Where(schema.PictureTableIDCol.Eq(opts.ItemID)).Executor().ExecContext(ctx)
	require.NoError(t, err)
	_, err = repo.Add(ctx, opts)
	require.ErrorIs(t, err, sql.ErrNoRows)
	count, err := db.From(schema.CommentMessageTable).Where(schema.CommentMessageTableTypeIDCol.Eq(opts.TypeID),
		schema.CommentMessageTableItemIDCol.Eq(opts.ItemID)).CountContext(ctx)
	require.NoError(t, err)
	require.Zero(t, count)
}

func TestCommentOrderAcrossPages(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := temporaryCommentsDB(t)
	_, err := pool.ExecContext(ctx, `CREATE TEMP TABLE comment_message (id integer, datetime timestamp, vote integer);
 INSERT INTO comment_message VALUES (2,NOW(),0),(3,NOW(),0),(1,NOW(),0)`)
	require.NoError(t, err)

	repo := &Repository{db: goqu.New("postgres", pool)}

	for _, order := range []OrderBy{OrderByDateAsc, OrderByDateDesc, OrderByVoteAsc, OrderByVoteDesc} {
		ids := make([]int64, 0, 3)

		for _, page := range []int32{1, 2} {
			ds, err := repo.Paginator(Request{OrderBy: order, PerPage: 2, Page: page}).GetCurrentItems(ctx)
			require.NoError(t, err)

			var rows []int64

			err = ds.Select(schema.CommentMessageTableIDCol).ScanValsContext(ctx, &rows)
			require.NoError(t, err)

			ids = append(ids, rows...)
		}

		expected := []int64{3, 2, 1}
		if order == OrderByDateAsc {
			expected = []int64{1, 2, 3}
		}

		require.Equal(t, expected, ids)
	}
}

func TestPictureCommentFilterCountsEachMessageOnce(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pool := temporaryCommentsDB(t)
	_, err := pool.ExecContext(ctx, `
 CREATE TEMP TABLE comment_message(id integer,type_id integer,item_id integer,datetime timestamptz);
 CREATE TEMP TABLE picture_item(picture_id integer,item_id integer);
 CREATE TEMP TABLE item_parent_cache(item_id integer,parent_id integer);
 INSERT INTO comment_message VALUES(1,1,55,now()),(2,1,56,now()),(3,5,55,now());
 INSERT INTO picture_item VALUES(55,10),(55,20),(56,30);
 INSERT INTO item_parent_cache VALUES(10,100),(20,100),(30,200);`)
	require.NoError(t, err)

	repo := &Repository{db: goqu.New("postgres", pool)}
	paginator := repo.Paginator(Request{PicturesOfItemID: 100, PerPage: 1})
	pages, err := paginator.GetPages(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, pages.TotalItemCount)
}

func TestMessageRoutesSkipMissingTargets(t *testing.T) {
	t.Parallel()
	repo, _ := createRepository(t)
	routes, err := repo.MessageRoutes(t.Context(), []*schema.CommentMessageRow{
		{ID: 1, TypeID: schema.CommentMessageTypeIDArticles, ItemID: -1},
		{ID: 2, TypeID: schema.CommentMessageTypeIDForums, ItemID: 1},
		{ID: 3, TypeID: schema.CommentMessageTypeIDItems, ItemID: -1},
		{ID: 4, TypeID: schema.CommentMessageTypeIDPictures, ItemID: -1},
	})
	require.NoError(t, err)
	require.Len(t, routes, 1)
	require.NotEmpty(t, routes[2])

	_, err = repo.MessageRowRoute(t.Context(), schema.CommentMessageTypeIDArticles, -1, 1)
	require.ErrorIs(t, err, errFailedToBuildURL)
}

func TestAssertItemRejectsDisabledArticle(t *testing.T) {
	t.Parallel()
	pool := temporaryCommentsDB(t)
	_, err := pool.ExecContext(t.Context(), `
 CREATE TEMP TABLE article(id integer PRIMARY KEY, enabled boolean);
 INSERT INTO article VALUES (1,false),(2,true)`)
	require.NoError(t, err)

	repo := &Repository{db: goqu.New("postgres", pool)}
	require.ErrorIs(t, repo.AssertItem(t.Context(), schema.CommentMessageTypeIDArticles, 1), sql.ErrNoRows)
	require.NoError(t, repo.AssertItem(t.Context(), schema.CommentMessageTypeIDArticles, 2))
}
