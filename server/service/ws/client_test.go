package ws

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestInputHeartbeat(t *testing.T) {
	// Use a real WebSocket pair without opening any physical HID devices.
	done := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upgrader := websocket.Upgrader{}
		socket, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			done <- err
			return
		}
		defer socket.Close()
		client := &Client{ws: socket}
		done <- client.read(500 * time.Millisecond)
	}))
	defer server.Close()
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	_ = ws.SetReadDeadline(time.Now().Add(3 * time.Second))
	// A legacy heartbeat must not cause an extra message or start a deadline.
	for _, probe := range [][]byte{{Heartbeat}, {Heartbeat, 1}} {
		if err := ws.WriteMessage(websocket.BinaryMessage, probe); err != nil {
			t.Fatal(err)
		}
	}
	var reply Message
	if err := ws.ReadJSON(&reply); err != nil || reply.Type != "heartbeat" || reply.Data != "" {
		t.Fatalf("heartbeat response = %+v, error = %v", reply, err)
	}
	// Native pongs keep the session alive past the original deadline even
	// without a single application heartbeat from background JavaScript.
	for i := 0; i < 7; i++ {
		time.Sleep(100 * time.Millisecond)
		if err := ws.WriteControl(websocket.PongMessage, nil, time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	if err := ws.WriteMessage(websocket.BinaryMessage, []byte{Heartbeat, 1}); err != nil {
		t.Fatal(err)
	}
	if err := ws.ReadJSON(&reply); err != nil || reply.Type != "heartbeat" {
		t.Fatalf("healthy viewer disconnected: %v", err)
	}
	// Without native pongs the read loop must finish, reaching the existing
	// per-session release path in Start even if the TCP connection stays open.
	select {
	case err := <-done:
		if timeout, ok := err.(net.Error); !ok || !timeout.Timeout() {
			t.Fatalf("expected read timeout, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("silent client remained connected")
	}
	if _, _, err := ws.ReadMessage(); err == nil {
		t.Fatal("unexpected second heartbeat reply")
	}
}
