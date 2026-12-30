package stream

import (
	"encoding/binary"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	// Allow short bursts while bounding the number of retained packets.
	directQueueSize    = 32
	directWriteTimeout = 2 * time.Second
)

type directMessage struct {
	kind int
	data []byte
}

// One writer per viewer keeps frames, status and heartbeats ordered without
// making the capture loop or streamer lock wait for network I/O.
type DirectClient struct {
	conn *websocket.Conn
	out  chan directMessage
	done chan struct{}
	once sync.Once
}

func NewDirectClient(conn *websocket.Conn) *DirectClient {
	c := &DirectClient{
		conn: conn,
		out:  make(chan directMessage, directQueueSize),
		done: make(chan struct{}),
	}
	go c.writeLoop()
	return c
}

// Stop also works while a broadcast still holds an old client snapshot.
// Only close done, since a concurrent sender may still reference out.
func (c *DirectClient) Stop() {
	c.once.Do(func() { close(c.done) })
}

func (c *DirectClient) writeLoop() {
	defer c.conn.Close() // unblock Connect's reader so it unregisters the viewer
	defer c.Stop()
	for {
		select {
		case <-c.done:
			return
		case msg := <-c.out:
			// Stop may already be signaled when both cases are ready.
			select {
			case <-c.done:
				return
			default:
			}
			if err := c.conn.SetWriteDeadline(time.Now().Add(directWriteTimeout)); err != nil {
				return
			}
			if err := c.conn.WriteMessage(msg.kind, msg.data); err != nil {
				return
			}
		}
	}
}

// QueueMessage retains data, which must remain immutable until written.
func (c *DirectClient) QueueMessage(kind int, data []byte) {
	select {
	case <-c.done:
		return
	default:
	}
	select {
	case c.out <- directMessage{kind, data}:
	default:
		// Dropping an arbitrary delta frame breaks the decoder chain. Let
		// this viewer reconnect and request a fresh keyframe instead.
		c.Stop()
	}
}

func (c *DirectClient) QueueVideoStatus(status int) {
	if payload, err := MarshalVideoStatus(status); err == nil {
		c.QueueMessage(websocket.TextMessage, payload)
	}
}

// BroadcastDirectFrame shares one owned packet across all writers. The
// caller may reuse its encoder data as soon as this function returns.
func BroadcastDirectFrame(clients []*DirectClient, key byte, timestamp int64, data []byte) {
	packet := make([]byte, 9+len(data))
	packet[0] = key
	binary.LittleEndian.PutUint64(packet[1:9], uint64(timestamp))
	copy(packet[9:], data)
	for _, client := range clients {
		client.QueueMessage(websocket.BinaryMessage, packet)
	}
}
