package direct

import (
	"time"

	"NanoKVM-Server/service/authsession"
	"NanoKVM-Server/utils"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	log "github.com/sirupsen/logrus"
)

var (
	streamer = newStreamer()
	upgrader = websocket.Upgrader{CheckOrigin: utils.CheckWebSocketOrigin}
)

func Connect(c *gin.Context) {
	ws, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		log.Errorf("failed to upgrade to websocket: %s", err)
		return
	}
	defer func() {
		_ = ws.Close()
		log.Debugf("h265 websocket disconnected: %s", ws.RemoteAddr())
	}()
	log.Debugf("h265 websocket connected: %s", ws.RemoteAddr())
	unregister := authsession.Register(func(code int, text string) {
		_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, text), time.Now().Add(2*time.Second))
		_ = ws.Close()
	})
	defer unregister()

	_ = ws.SetReadDeadline(time.Time{})

	client := streamer.addClient(ws, c.Query("resume"))
	if client == nil {
		return
	}
	defer streamer.removeClient(ws)

	for {
		kind, data, err := ws.ReadMessage()
		if err != nil {
			log.Debugf("failed to read message (client disconnected): %s", err)
			return
		}
		if kind == websocket.TextMessage && string(data) == "heartbeat" {
			if err := client.WriteMessage(websocket.TextMessage, data); err != nil {
				return
			}
		}
	}
}
