package pictures

import (
	"database/sql"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/autowp/goautowp/internal/image/storage"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/util"
	"github.com/doug-martin/goqu/v9"
	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/require"
)

func TestIndexURLAfterRename(t *testing.T) {
	t.Parallel()
	_, repo := repository(t)
	ctx := t.Context()
	queue := uuid.NewString()
	repo.dfConfig.Queue = queue
	conn, err := amqp.Dial(repo.rabbitMQ)
	require.NoError(t, err)

	defer util.Close(conn)

	ch, err := conn.Channel()
	require.NoError(t, err)

	defer util.Close(ch)
	defer func() {
		_, err := ch.QueueDelete(queue, false, false, false)
		require.NoError(t, err)
	}()

	id, err := repo.imageStorage.AddImageFromFilepath(ctx, "../../tests/testdata/images", "test.jpg", "picture",
		storage.GenerateOptions{Pattern: "temporary_" + queue})

	require.NoError(t, err)
	defer func() { require.NoError(t, repo.imageStorage.RemoveImage(ctx, id)) }()

	original, err := repo.imageStorage.Image(ctx, id)
	require.NoError(t, err)
	require.NoError(t, repo.imageStorage.ChangeImageName(ctx, id, storage.GenerateOptions{Pattern: "final_" + queue}))
	current, err := repo.imageStorage.Image(ctx, id)
	require.NoError(t, err)
	require.NotEqual(t, original.Src(), current.Src())
	require.NoError(t, repo.queueIndexImage(ctx, 42, id))

	msg, ok, err := ch.Get(queue, true)
	require.NoError(t, err)
	require.True(t, ok)

	var job DuplicateFinderInputMessage
	require.NoError(t, json.Unmarshal(msg.Body, &job))
	require.EqualValues(t, 42, job.PictureID)
	require.Equal(t, current.Src(), job.URL)
}

func TestEditInvalidatesIndexAndQueuesCurrentImage(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db, repo := repository(t)
	queue := uuid.NewString()
	repo.dfConfig.Queue = queue
	conn, err := amqp.Dial(repo.rabbitMQ)
	require.NoError(t, err)

	defer util.Close(conn)

	ch, err := conn.Channel()
	require.NoError(t, err)

	defer util.Close(ch)
	defer func() {
		_, err := ch.QueueDelete(queue, false, false, false)
		require.NoError(t, err)
	}()

	id := createTestPicture(t, db, sql.NullInt64{})
	imageID, err := repo.imageStorage.AddImageFromFilepath(
		ctx,
		"../../tests/testdata/images",
		"test.jpg",
		"picture",
		storage.GenerateOptions{Pattern: queue},
	)
	require.NoError(t, err)
	_, err = db.Update(schema.PictureTable).
		Set(goqu.Record{schema.PictureTableImageIDColName: imageID}).
		Where(schema.PictureTableIDCol.Eq(id)).
		Executor().
		ExecContext(ctx)
	require.NoError(t, err)
	_, err = db.Insert(schema.DfHashTable).
		Rows(goqu.Record{schema.DfHashTablePictureIDColName: id, schema.DfHashTableHashColName: strings.Repeat("0", 256)}).
		Executor().
		ExecContext(ctx)
	require.NoError(t, err)
	userID := createRandomUser(t, db)
	require.NoError(t, repo.Flop(ctx, id, userID))
	n, err := db.From(schema.DfHashTable).Where(schema.DfHashTablePictureIDCol.Eq(id)).CountContext(ctx)
	require.NoError(t, err)
	require.Zero(t, n)

	body, err := repo.imageStorage.ImageBlob(ctx, imageID)
	require.NoError(t, err)

	defer util.Close(body)

	size, err := io.Copy(io.Discard, body)
	require.NoError(t, err)
	current, err := repo.imageStorage.Image(ctx, imageID)
	require.NoError(t, err)
	require.EqualValues(t, size, current.FileSize())

	var pictureSize int64

	ok, err := db.Select(schema.PictureTable.Col(schema.PictureTableFilesizeColName)).
		From(schema.PictureTable).
		Where(schema.PictureTableIDCol.Eq(id)).
		ScanValContext(ctx, &pictureSize)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, size, pictureSize)

	msg, ok, err := ch.Get(queue, true)
	require.NoError(t, err)
	require.True(t, ok)

	var job DuplicateFinderInputMessage
	require.NoError(t, json.Unmarshal(msg.Body, &job))
	require.Equal(t, id, job.PictureID)
	require.Equal(t, current.Src(), job.URL)

	repo.dfConfig.Queue = "amq." + queue
	require.NoError(t, repo.Normalize(ctx, id, userID))
	edited, err := repo.imageStorage.Image(ctx, imageID)
	require.NoError(t, err)
	require.NotEqual(t, current.Src(), edited.Src())

	count, err := db.From(schema.LogEventPictureTable).
		Where(schema.LogEventPictureTablePictureIDCol.Eq(id)).
		CountContext(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 2, count)

	_, err = db.Delete(schema.PictureTable).Where(schema.PictureTableIDCol.Eq(id)).Executor().ExecContext(ctx)
	require.NoError(t, err)
	require.NoError(t, repo.imageStorage.RemoveImage(ctx, imageID))
}
