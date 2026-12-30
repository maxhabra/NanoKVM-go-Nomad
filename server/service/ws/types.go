package ws

import (
	"sync"
	"sync/atomic"

	"github.com/gorilla/websocket"

	"NanoKVM-Server/service/inputrouter"
)

type Manager struct {
	clients map[*websocket.Conn]*Client
	mutex   sync.RWMutex
}

type Client struct {
	ws                  *websocket.Conn
	inputSession        inputrouter.SessionID
	router              *inputrouter.Router
	viewerID            [16]byte // protected by Manager.mutex
	generation          uint32   // protected by Manager.mutex
	retired             atomic.Bool
	done                chan struct{}
	legacySequence      uint32
	captureDebugEnabled atomic.Bool
	debugStop           chan struct{}
	probeEnabled        atomic.Bool
	mutex               sync.Mutex
	closeOnce           sync.Once
}

type Message struct {
	Type string `json:"type"`
	Data string `json:"data"`
}
