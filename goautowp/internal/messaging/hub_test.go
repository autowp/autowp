package messaging

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testWaitTimeout   = time.Second
	testNoMsgDeadline = 200 * time.Millisecond
)

func TestHubBroadcastFiltersByUserID(t *testing.T) {
	t.Parallel()

	hub := NewHub()

	upgrader := websocket.Upgrader{}

	server := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		userID := int64(1)
		if strings.HasSuffix(req.URL.Path, "/2") {
			userID = 2
		}

		conn, err := upgrader.Upgrade(resp, req, nil)
		if !assert.NoError(t, err) {
			return
		}

		client := hub.Register(userID, conn, "")

		go client.WritePump()

		client.ReadPump()
	}))
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")

	connA, respA, err := websocket.DefaultDialer.Dial(wsURL+"/1", nil)
	require.NoError(t, err)

	defer func() { require.NoError(t, connA.Close()) }()
	defer func() { require.NoError(t, respA.Body.Close()) }()

	connB, respB, err := websocket.DefaultDialer.Dial(wsURL+"/2", nil)
	require.NoError(t, err)

	defer func() { require.NoError(t, connB.Close()) }()
	defer func() { require.NoError(t, respB.Body.Close()) }()

	for _, conn := range []*websocket.Conn{connA, connB} {
		require.NoError(t, conn.SetReadDeadline(time.Now().Add(testWaitTimeout)))
		_, msg, err := conn.ReadMessage()
		require.NoError(t, err)
		require.Equal(t, messagesChangedFrame, msg)
	}

	hub.broadcast(wsEvent{UserIDs: []int64{1}})

	require.NoError(t, connA.SetReadDeadline(time.Now().Add(testWaitTimeout)))

	_, msg, err := connA.ReadMessage()
	require.NoError(t, err)
	require.Equal(t, messagesChangedFrame, msg)

	require.NoError(t, connB.SetReadDeadline(time.Now().Add(testNoMsgDeadline)))
	_, _, err = connB.ReadMessage()
	require.Error(t, err, "user 2 was not targeted by the broadcast and should receive nothing")
}

func TestBroadcastRefreshesOnlyCountsForOriginTab(t *testing.T) {
	t.Parallel()

	hub := NewHub()
	sender := &Client{clientID: "same", send: make(chan []byte, 1)}
	other := &Client{clientID: "other", send: make(chan []byte, 1)}
	recipient := &Client{clientID: "same", send: make(chan []byte, 1)}
	hub.clients[1] = map[*Client]struct{}{sender: {}, other: {}}
	hub.clients[2] = map[*Client]struct{}{recipient: {}}
	hub.broadcast(wsEvent{UserIDs: []int64{1, 2}, Origin: &origin{UserID: 1, ClientID: "same"}})
	require.Len(t, sender.send, 1)
	require.JSONEq(t, `{"type":"messages","scope":"counts"}`, string(<-sender.send))
	require.Len(t, other.send, 1)
	require.Len(t, recipient.send, 1)
}
