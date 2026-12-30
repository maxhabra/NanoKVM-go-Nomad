package ws

import (
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"NanoKVM-Server/service/inputrouter"

	"github.com/gorilla/websocket"
)

type recordingHID struct {
	sync.Mutex
	keys, buttons []byte
}

func (h *recordingHID) WriteKeyboardReport(report []byte) error {
	h.Lock()
	defer h.Unlock()
	h.keys = append(h.keys, report[2])
	return nil
}

func (h *recordingHID) WriteRelativeMouseReport(report []byte) error {
	h.Lock()
	defer h.Unlock()
	h.buttons = append(h.buttons, report[0])
	return nil
}

func (*recordingHID) WriteAbsoluteMouseReport([]byte) error { panic("unexpected absolute input") }
func (*recordingHID) WriteTouchScreenReport([]byte) error   { panic("unexpected touch input") }

func TestViewerHandoff(t *testing.T) {
	hid := &recordingHID{}
	router := inputrouter.New(hid, nil)
	manager := GetManager()
	accepted := make(chan *Client, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upgrader := websocket.Upgrader{}
		socket, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		client := newInputClient(socket, router)
		manager.AddClient(socket, client)
		defer manager.RemoveClient(socket)
		accepted <- client
		client.Start()
	}))
	defer server.Close()

	send := func(ws *websocket.Conn, frame []byte) {
		t.Helper()
		if err := ws.WriteMessage(websocket.BinaryMessage, frame); err != nil {
			t.Fatal(err)
		}
	}
	dial := func() (*websocket.Conn, *Client) {
		t.Helper()
		ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ws.Close() })
		select {
		case c := <-accepted:
			return ws, c
		case <-time.After(2 * time.Second):
			t.Fatal("input session did not start")
			return nil, nil
		}
	}
	connect := func(id byte, generation uint32) (*websocket.Conn, *Client) {
		t.Helper()
		ws, client := dial()
		hello := make([]byte, 21)
		hello[0], hello[1] = ViewerHello, id
		binary.BigEndian.PutUint32(hello[17:], generation)
		send(ws, hello)
		return ws, client
	}
	ack := func(ws *websocket.Conn) {
		t.Helper()
		send(ws, []byte{Heartbeat, 1})
		_ = ws.SetReadDeadline(time.Now().Add(2 * time.Second))
		var msg Message
		if err := ws.ReadJSON(&msg); err != nil || msg.Type != "heartbeat" {
			t.Fatalf("heartbeat: %+v, %v", msg, err)
		}
	}
	input := func(ws *websocket.Conn, key, button byte) {
		t.Helper()
		send(ws, []byte{InputRouterEvent, 1, 1, 1, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, key, 0, 0, 0, 0, 0})
		send(ws, []byte{InputRouterEvent, 1, 2, 2, 0, 2, 0, 0, 0, 0, 0, 0, 0, button, 0, 0, 0, 0, 0, 0})
		ack(ws)
	}
	waitClosed := func(client *Client) {
		t.Helper()
		select {
		case <-client.done:
		case <-time.After(2 * time.Second):
			t.Fatal("session still running")
		}
	}
	check := func(keys, buttons []byte) {
		t.Helper()
		hid.Lock()
		defer hid.Unlock()
		if !slices.Equal(hid.keys, keys) || !slices.Equal(hid.buttons, buttons) {
			t.Fatalf("keyboard %v, relative buttons %v, want %v and %v", hid.keys, hid.buttons, keys, buttons)
		}
		hid.keys, hid.buttons = nil, nil
	}

	// Legacy viewers send no hello. Their reports still need a release
	// on forced disconnect, including the reason sent to the browser.
	legacy, session := dial()
	send(legacy, []byte{KeyboardEvent, 0, 0, 7, 0, 0, 0, 0, 0})
	send(legacy, []byte{MouseEvent, 1, 0, 0, 0})
	ack(legacy)
	manager.CloseAll(4001, "signed out")
	if _, _, err := legacy.ReadMessage(); !websocket.IsCloseError(err, 4001) || !strings.Contains(err.Error(), "signed out") {
		t.Fatalf("legacy close: %v", err)
	}
	waitClosed(session)
	check([]byte{7, 0}, []byte{1, 0})

	// A goes silent while holding input. B must release it before its first ack.
	a, old := connect(1, 1)
	input(a, 4, 1)
	b, replacement := connect(1, 2)
	ack(b)
	check([]byte{4, 0}, []byte{1, 0})
	waitClosed(old)
	input(b, 5, 2)
	input(b, 0, 0)
	b.Close()
	waitClosed(replacement)
	check([]byte{5, 0, 0}, []byte{2, 0, 0})

	// A real second tab remains eligible for restoration across a handoff.
	c, independent := connect(2, 1)
	input(c, 6, 4)
	a, old = connect(1, 3)
	input(a, 4, 1)
	b, replacement = connect(1, 4)
	ack(b)
	check([]byte{6, 4, 6}, []byte{4, 1, 4})
	waitClosed(old)
	input(b, 5, 2)
	_, stale := connect(1, 3)
	waitClosed(stale)
	ack(b)
	b.Close()
	waitClosed(replacement)
	check([]byte{5, 6}, []byte{2, 4})
	c.Close()
	waitClosed(independent)
	check([]byte{0}, []byte{0})
}
