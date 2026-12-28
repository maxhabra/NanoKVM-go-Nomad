package direct

import (
	"sync"
	"sync/atomic"
	"time"

	"NanoKVM-Server/common"
	"NanoKVM-Server/config"
	"NanoKVM-Server/service/stream"

	"github.com/gorilla/websocket"
	log "github.com/sirupsen/logrus"
)

type Streamer struct {
	mutex          sync.Mutex
	clients        map[*websocket.Conn]*stream.DirectClient
	clientSnapshot atomic.Pointer[[]*stream.DirectClient]
	running        int32
	videoStatus    int
}

func newStreamer() *Streamer {
	s := &Streamer{
		clients: make(map[*websocket.Conn]*stream.DirectClient),
	}
	s.updateClientSnapshotLocked()

	return s
}

func (s *Streamer) addClient(ws *websocket.Conn, resume string) *stream.DirectClient {
	client := stream.NewDirectClient(ws)

	s.mutex.Lock()
	if stream.IsKnownVideoStatus(s.videoStatus) {
		client.QueueVideoStatus(s.videoStatus)
	}
	s.clients[ws] = client
	s.updateClientSnapshotLocked()
	s.mutex.Unlock()

	if stream.JoinVideoMode(common.STREAM_TYPE_H264_DIRECT, resume) {
		common.GetKvmVision().ForceIDR()
	}

	if atomic.CompareAndSwapInt32(&s.running, 0, 1) {
		go s.run()
		log.Debug("h264 stream started")
	}
	return client
}

func (s *Streamer) removeClient(ws *websocket.Conn) {
	s.mutex.Lock()
	delete(s.clients, ws)
	remaining := s.updateClientSnapshotLocked()
	s.mutex.Unlock()

	log.Debugf("h264 websocket disconnected, remaining clients: %d", remaining)
}

func (s *Streamer) updateClientSnapshotLocked() int {
	clients := make([]*stream.DirectClient, 0, len(s.clients))
	for _, client := range s.clients {
		clients = append(clients, client)
	}
	s.clientSnapshot.Store(&clients)

	return len(clients)
}

func (s *Streamer) getClients() []*stream.DirectClient {
	clients := s.clientSnapshot.Load()
	if clients == nil {
		return nil
	}

	return *clients
}

func (s *Streamer) run() {
	defer atomic.StoreInt32(&s.running, 0)

	duration := time.Second / time.Duration(120)
	ticker := time.NewTicker(duration)
	defer ticker.Stop()

	screen := common.GetScreen()
	vision := common.GetKvmVision()
	defer func() {
		if vision.StreamType() == common.STREAM_TYPE_H264_DIRECT {
			vision.CloseVideoStream()
		}
	}()
	startTime := time.Now()
	waitingKeyframe := true

	for range ticker.C {
		clients := s.getClients()
		if len(clients) == 0 {
			log.Debug("h264 stream stopped due to no clients")
			return
		}

		if vision.StreamType() != common.STREAM_TYPE_H264_DIRECT {
			s.updateStatus(-4)
			continue
		}

		data, result := vision.ReadH264(screen.Width, screen.Height, screen.BitRate)
		s.updateStatus(result)
		if result == common.IMG_BUFFER_FULL {
			waitingKeyframe = true
			vision.ForceIDR()
			continue
		}
		if result < 0 || len(data) == 0 {
			continue
		}

		isKeyFrame := byte(0)
		if common.IsH264KeyFrame(result) {
			isKeyFrame = byte(1)
		}
		if waitingKeyframe {
			if isKeyFrame == 0 {
				continue
			}
			waitingKeyframe = false
		}

		timestamp := time.Since(startTime).Microseconds()

		stream.BroadcastDirectFrame(clients, isKeyFrame, timestamp, data)
		stream.GetFrameRateCounter().Update()
	}
}

func (s *Streamer) updateStatus(videoStatus int) {
	newStatus := stream.NormalizeVideoStatus(videoStatus, config.GetHDMICaptureEnabled())

	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s.videoStatus == newStatus {
		return
	}
	s.videoStatus = newStatus
	for _, client := range s.clients {
		client.QueueVideoStatus(newStatus)
	}
}
