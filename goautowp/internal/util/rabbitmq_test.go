package util

import (
	"context"
	"io"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestRabbitMQShutdownDuringHandshake(t *testing.T) {
	t.Parallel()

	listener, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err)

	defer Close(listener)

	require.NoError(t, listener.SetDeadline(time.Now().Add(5*time.Second)))

	quit := make(chan bool)

	ctx, cancel := WithQuit(t.Context(), quit)
	defer cancel()

	result := make(chan error, 1)

	go func() {
		conn, err := ConnectRabbitMQ(ctx, "amqp://"+listener.Addr().String())
		if conn != nil {
			Close(conn)
		}

		result <- err
	}()

	peer, err := listener.Accept()
	require.NoError(t, err)

	defer Close(peer)

	require.NoError(t, peer.SetReadDeadline(time.Now().Add(5*time.Second)))

	var header [8]byte

	_, err = io.ReadFull(peer, header[:])
	require.NoError(t, err)

	close(quit)

	select {
	case err := <-result:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(2 * time.Second):
		t.Fatal("RabbitMQ handshake blocked shutdown")
	}
}
