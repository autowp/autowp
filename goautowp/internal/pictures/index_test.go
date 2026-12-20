package pictures

import (
	"encoding/json"
	"testing"

	"github.com/autowp/goautowp/internal/image/storage"
	"github.com/autowp/goautowp/internal/util"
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
