package ws

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"sync/atomic"
	"time"

	"NanoKVM-Server/service/hid"
	"NanoKVM-Server/service/inputrouter"

	"github.com/gorilla/websocket"
	log "github.com/sirupsen/logrus"
)

const (
	Heartbeat = iota
	KeyboardEvent
	MouseEvent
	InputRouterEvent
	InputCaptureDebugEvent
	ViewerHello
	maxInputWebSocketMessageSize  = 64 * 1024
	inputCaptureDebugPollInterval = 250 * time.Millisecond
)

var nextInputSession atomic.Uint64

func NewClient(ws *websocket.Conn) *Client {
	hid.GetHid().Open()
	return newInputClient(ws, inputrouter.GetRouter())
}

func newInputClient(ws *websocket.Conn, router *inputrouter.Router) *Client {
	return &Client{
		router:       router,
		done:         make(chan struct{}),
		ws:           ws,
		inputSession: inputrouter.SessionID(nextInputSession.Add(1)),
		debugStop:    make(chan struct{}),
	}
}

func (c *Client) Start() {
	defer close(c.done)
	defer c.Close()
	go c.watchConnection()
	if err := c.Read(); errors.Is(err, os.ErrDeadlineExceeded) {
		log.Warn("input websocket timed out, releasing viewer session")
	}
}

func (c *Client) Read() error {
	return c.read(30 * time.Second)
}

func (c *Client) read(pongTimeout time.Duration) error {
	c.ws.SetReadLimit(maxInputWebSocketMessageSize)
	_ = c.ws.SetReadDeadline(time.Time{})

	first := true
	for {
		_, data, err := c.ws.ReadMessage()
		if err != nil {
			return err
		}

		if c.retired.Load() {
			return nil
		}
		if len(data) == 0 {
			log.Debug("ignore empty websocket message")
			continue
		}
		if data[0] == ViewerHello {
			// Optional first message only. Legacy viewers remain independent.
			if !first || len(data) != 21 || !GetManager().claimViewer(c, [16]byte(data[1:17]), binary.BigEndian.Uint32(data[17:])) {
				return nil
			}
			first = false
			continue
		}
		first = false
		switch data[0] {
		case Heartbeat:
			// Legacy clients send [0] and expect no response. [0,1] opts
			// into application acknowledgements and native ping/pong. Native
			// pongs work even when a background tab throttles its JS timers.
			if len(data) != 2 || data[1] != 1 {
				continue
			}
			if !c.probeEnabled.Load() {
				refresh := func(string) error {
					return c.ws.SetReadDeadline(time.Now().Add(pongTimeout))
				}
				c.ws.SetPongHandler(refresh)
				if err := refresh(""); err != nil {
					return err
				}
				c.probeEnabled.Store(true)
			}
			if err := c.Write("heartbeat", ""); err != nil {
				return err
			}
		case KeyboardEvent:
			c.RouteLegacyKeyboard(data[1:])
		case MouseEvent:
			c.RouteLegacyPointer(data[1:])
		case InputRouterEvent:
			if err := c.router.RouteSession(c.inputSession, data[1:]); err != nil {
				log.Debugf("input router rejected frame: %s", err)
			}
		case InputCaptureDebugEvent:
			if !c.captureDebugEnabled.Load() {
				continue
			}
			if err := c.router.RecordBrowserCapture(c.inputSession, data[1:]); err != nil {
				log.Debugf("input router rejected browser capture: %s", err)
			}
		}
	}
}

func (c *Client) syncInputCaptureDebug() {
	enabled := c.router.Traces().StreamSubscribers() > 0
	if enabled == c.captureDebugEnabled.Load() {
		return
	}
	if err := c.Write("input-debug-capture", strconv.FormatBool(enabled)); err != nil {
		return
	}
	c.captureDebugEnabled.Store(enabled)
}

func (c *Client) watchConnection() {
	ping := time.NewTicker(10 * time.Second)
	defer ping.Stop()
	c.syncInputCaptureDebug()
	ticker := time.NewTicker(inputCaptureDebugPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			c.syncInputCaptureDebug()
		case <-ping.C:
			if c.probeEnabled.Load() {
				if err := c.ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(closeMessageWait)); err != nil {
					// Unblock Read so Start releases only this viewer's inputs.
					_ = c.ws.Close()
					return
				}
			}
		case <-c.debugStop:
			return
		}
	}
}

func (c *Client) Write(event string, data string) error {
	message := &Message{
		Type: event,
		Data: data,
	}

	messageByte, err := json.Marshal(message)
	if err != nil {
		log.Errorf("failed to marshal message: %s", err)
		return err
	}

	c.mutex.Lock()
	defer c.mutex.Unlock()

	_ = c.ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return c.ws.WriteMessage(websocket.TextMessage, messageByte)
}

func (c *Client) Close() {
	c.closeOnce.Do(func() {
		if c.debugStop != nil {
			close(c.debugStop)
		}
		_ = c.ws.Close()
		if err := c.router.ReleaseSession(c.inputSession, "websocket disconnected"); err != nil {
			log.Debugf("release input router state: %s", err)
		}

		log.Debug("websocket disconnected")
	})
}

func (c *Client) CloseWithMessage(message []byte) {
	c.mutex.Lock()
	_ = c.ws.SetWriteDeadline(time.Now().Add(closeMessageWait))
	_ = c.ws.WriteMessage(websocket.CloseMessage, message)
	c.mutex.Unlock()

	_ = c.ws.Close()
}

func (c *Client) RouteLegacyKeyboard(report []byte) {
	c.legacySequence++
	err := c.router.RouteLegacyKeyboardSession(
		c.inputSession,
		report,
		c.legacySequence,
		uint32(time.Now().UnixMilli()),
	)
	if err != nil {
		log.Debugf("input router rejected legacy frame: %s", err)
	}
}

func (c *Client) RouteLegacyPointer(report []byte) {
	c.legacySequence++
	err := c.router.RouteLegacyPointerSession(
		c.inputSession,
		report,
		c.legacySequence,
		uint32(time.Now().UnixMilli()),
	)
	if err != nil {
		log.Debugf("input router rejected legacy frame: %s", err)
	}
}
