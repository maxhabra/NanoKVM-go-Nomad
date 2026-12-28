package stream

import (
	"encoding/binary"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func directPair(t *testing.T) (*DirectClient, *websocket.Conn) {
	t.Helper()
	upgrader := websocket.Upgrader{}
	serverConnCh := make(chan *websocket.Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("Upgrade() error = %v", err)
			return
		}
		serverConnCh <- conn
	}))
	defer server.Close()

	wsURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("url.Parse() error = %v", err)
	}
	wsURL.Scheme = "ws" + strings.TrimPrefix(wsURL.Scheme, "http")

	readerConn, _, err := websocket.DefaultDialer.Dial(wsURL.String(), nil)
	if err != nil {
		t.Fatalf("Dial() error = %v", err)
	}
	client := NewDirectClient(<-serverConnCh)
	t.Cleanup(func() {
		client.Stop()
		readerConn.Close()
		client.conn.Close()
	})
	return client, readerConn
}

func TestDirectClientSerializesStatusAndFrameWrites(t *testing.T) {
	client, readerConn := directPair(t)
	const writesPerType = 16

	var writers sync.WaitGroup
	for i := 0; i < writesPerType; i++ {
		writers.Add(2)
		go func() {
			defer writers.Done()
			client.QueueVideoStatus(-1)
		}()
		go func(i int) {
			defer writers.Done()
			client.QueueMessage(websocket.BinaryMessage, []byte{byte(i)})
		}(i)
	}

	readerConn.SetReadDeadline(time.Now().Add(5 * time.Second))
	textMessages := 0
	binaryMessages := 0
	for textMessages+binaryMessages < writesPerType*2 {
		messageType, payload, err := readerConn.ReadMessage()
		if err != nil {
			t.Fatalf("ReadMessage() error = %v", err)
		}

		switch messageType {
		case websocket.TextMessage:
			var message VideoStatusMessage
			if err := json.Unmarshal(payload, &message); err != nil {
				t.Fatalf("json.Unmarshal() error = %v", err)
			}
			if message.Event != VideoStatusEvent || message.Data != "-1" {
				t.Fatalf("status message = %#v, want video-status/-1", message)
			}
			textMessages++
		case websocket.BinaryMessage:
			if len(payload) != 1 {
				t.Fatalf("binary payload length = %d, want 1", len(payload))
			}
			binaryMessages++
		default:
			t.Fatalf("message type = %d, want text or binary", messageType)
		}
	}

	writers.Wait()
	if textMessages != writesPerType || binaryMessages != writesPerType {
		t.Fatalf("received text=%d binary=%d, want %d each", textMessages, binaryMessages, writesPerType)
	}
}

func TestDirectStalledViewer(t *testing.T) {
	for _, mode := range []string{"deadline", "queue full"} {
		t.Run(mode, func(t *testing.T) {
			slow, unread := directPair(t)
			fast, reader := directPair(t)
			if err := slow.conn.UnderlyingConn().(*net.TCPConn).SetWriteBuffer(4096); err != nil {
				t.Fatal(err)
			}
			if err := unread.UnderlyingConn().(*net.TCPConn).SetReadBuffer(4096); err != nil {
				t.Fatal(err)
			}
			// The first viewer never drains a frame larger than its socket buffers.
			// Its server-side reader must still exit without a client close.
			disconnected := make(chan error, 1)
			go func() {
				_, _, err := slow.conn.ReadMessage()
				disconnected <- err
			}()
			clients := []*DirectClient{slow, fast}
			data := make([]byte, 1<<20)
			data[0] = 42
			_ = reader.SetReadDeadline(time.Now().Add(directWriteTimeout))
			BroadcastDirectFrame(clients, 1, 1234, data)
			data[0] = 99 // reuse of the source must not corrupt queued frames
			slow.QueueVideoStatus(-1)
			fast.QueueVideoStatus(-1)
			fast.QueueMessage(websocket.TextMessage, []byte("heartbeat"))
			if mode == "queue full" {
				for i := 0; i <= directQueueSize; i++ {
					slow.QueueMessage(websocket.BinaryMessage, []byte{1})
				}
				select {
				case <-slow.done:
				default:
					t.Fatal("saturated viewer still accepting frames")
				}
			}
			BroadcastDirectFrame(clients, 0, 1235, []byte{43})

			kind, frame, err := reader.ReadMessage()
			if err != nil || kind != websocket.BinaryMessage || len(frame) != len(data)+9 ||
				frame[0] != 1 || binary.LittleEndian.Uint64(frame[1:9]) != 1234 || frame[9] != 42 {
				t.Fatalf("first frame missing or corrupt: %v", err)
			}
			var status VideoStatusMessage
			if err := reader.ReadJSON(&status); err != nil || status.Data != "-1" {
				t.Fatalf("status = %+v, error = %v", status, err)
			}
			kind, beat, err := reader.ReadMessage()
			if err != nil || kind != websocket.TextMessage || string(beat) != "heartbeat" {
				t.Fatalf("heartbeat missing: %v", err)
			}
			kind, frame, err = reader.ReadMessage()
			if err != nil || kind != websocket.BinaryMessage || len(frame) != 10 || frame[0] != 0 || frame[9] != 43 {
				t.Fatalf("second frame missing or corrupt: %v", err)
			}
			select {
			case err := <-disconnected:
				if err == nil {
					t.Fatal("expected reader to exit on socket close")
				}
			case <-time.After(directWriteTimeout + time.Second):
				t.Fatal("stalled viewer still connected")
			}
		})
	}
}
