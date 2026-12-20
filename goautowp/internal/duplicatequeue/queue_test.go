package duplicatequeue

import (
	"testing"

	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/util"
	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/require"
)

func TestUnroutedPublish(t *testing.T) {
	t.Parallel()

	conn, err := amqp.Dial(config.LoadConfig("../..").RabbitMQ)
	require.NoError(t, err)

	defer util.Close(conn)

	name := uuid.NewString()
	publisher, err := NewPublisher(conn, name)
	require.NoError(t, err)

	defer util.Close(publisher)

	_, err = publisher.ch.QueueDelete(name, false, false, false)
	require.NoError(t, err)
	require.ErrorIs(t, publisher.Publish(t.Context(), []byte("{}")), errUnrouted)
}
