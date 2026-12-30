package ws

import (
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const closeMessageWait = 2 * time.Second

var (
	globalManager *Manager
	managerOnce   sync.Once
)

func GetManager() *Manager {
	managerOnce.Do(func() {
		globalManager = &Manager{
			clients: make(map[*websocket.Conn]*Client),
			mutex:   sync.RWMutex{},
		}
	})
	return globalManager
}

func (m *Manager) AddClient(ws *websocket.Conn, client *Client) {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	m.clients[ws] = client
}

// claimViewer runs before reading the first heartbeat or HID report. A chain
// of fast retries waits for its immediate predecessor, never under the lock.
func (m *Manager) claimViewer(c *Client, id [16]byte, generation uint32) bool {
	if id == [16]byte{} || generation == 0 {
		return false
	}
	m.mutex.Lock()
	var previous *Client
	for _, other := range m.clients {
		if other.viewerID == id && (previous == nil || other.generation > previous.generation) {
			previous = other
		}
	}
	if previous != nil && previous.generation >= generation {
		m.mutex.Unlock()
		return false
	}
	c.viewerID, c.generation = id, generation
	m.mutex.Unlock()

	if previous != nil {
		// Let Start finish any in-flight dispatch and release its session.
		// Calling Client.Close here could release before the final write.
		previous.retired.Store(true)
		_ = previous.ws.Close()
		<-previous.done
	}
	return !c.retired.Load()
}

func (m *Manager) RemoveClient(ws *websocket.Conn) {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	delete(m.clients, ws)
}

func (m *Manager) GetClients() []*Client {
	m.mutex.RLock()
	defer m.mutex.RUnlock()

	clients := make([]*Client, 0, len(m.clients))
	for _, c := range m.clients {
		clients = append(clients, c)
	}

	return clients
}

func (m *Manager) CloseAll(code int, text string) {
	clients := m.GetClients()
	message := websocket.FormatCloseMessage(code, text)
	for _, client := range clients {
		client.CloseWithMessage(message)
	}
}
