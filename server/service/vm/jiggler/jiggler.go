package jiggler

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sync"
	"time"

	"NanoKVM-Server/service/hid"
	"NanoKVM-Server/service/inputrouter"

	log "github.com/sirupsen/logrus"
)

const maxRuntimeSeconds = math.MaxInt32 * 3600 // Preserve the full legacy range of whole hours.
const idleInterval = 60 * time.Second
const nudgeDuration = 100 * time.Millisecond
const nudgeSlack = 25 * time.Millisecond // Go+ timer callbacks can wake about 10 ms late.
const configFile = "/etc/kvm/mouse-jiggler"

var GetJiggler = sync.OnceValue(func() *Jiggler {
	return load(configFile, inputrouter.GetRouter(), func() time.Duration {
		return time.Duration(rand.IntN(31)) * time.Second
	})
})

type settings struct {
	Mode       string `json:"mode"`
	MaxSeconds int64  `json:"maxSeconds"`
	StartedAt  int64  `json:"startedAt"` // Unix milliseconds; zero when off.
}

func (s settings) valid() bool {
	return (s.Mode == "relative" || s.Mode == "absolute") &&
		s.MaxSeconds >= 0 && s.MaxSeconds <= maxRuntimeSeconds &&
		s.StartedAt >= 0 && s.StartedAt <= math.MaxInt64-s.MaxSeconds*1000
}

func (s settings) deadline() time.Time {
	if s.StartedAt == 0 || s.MaxSeconds == 0 {
		return time.Time{}
	}
	return time.UnixMilli(s.StartedAt + s.MaxSeconds*1000)
}

var ErrNoMouseEndpoint = errors.New("Mouse Jiggler requires a USB mouse endpoint. Select a mouse layout or turn off single-endpoint mode.")

type Status struct {
	BlockedByPointerMode bool   `json:"blockedByPointerMode"`
	Enabled              bool   `json:"enabled"`
	Mode                 string `json:"mode"`
	MaxHours             int32  `json:"maxHours"`
	MaxSeconds           int64  `json:"maxSeconds"`
	RemainingMs          int64  `json:"remainingMs"`
	ElapsedMs            int64  `json:"elapsedMs"`
	PausedMs             *int64 `json:"pausedMs,omitempty"` // Only returned to the caller that stopped a run.
}

type Jiggler struct {
	mu           sync.Mutex
	path         string
	config       settings
	timer        *time.Timer
	idleSince    time.Time
	moveAt       time.Time
	returnReport []byte
	router       *inputrouter.Router
	jitter       func() time.Duration
}

func load(path string, router *inputrouter.Router, jitter func() time.Duration) *Jiggler {
	j := &Jiggler{
		path:   path,
		config: settings{Mode: "relative", MaxSeconds: 8 * 3600},
		router: router,
		jitter: jitter,
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Warnf("read mouse jiggler: %v", err)
		}
		return j
	}
	cfg := j.config
	switch string(bytes.TrimSpace(data)) {
	case "", "relative", "absolute":
		// Old firmware saved only the active mode, with no start timestamp.
		if string(bytes.TrimSpace(data)) == "absolute" {
			cfg.Mode = "absolute"
		}
		cfg.StartedAt = time.Now().UnixMilli()
		if err := j.save(cfg); err != nil {
			log.Warnf("migrate mouse jiggler: %v", err)
			return j
		}
	default:
		// Read whole-hour configurations without restarting an existing countdown.
		saved := struct {
			*settings
			MaxHours *int32 `json:"maxHours"`
		}{settings: &cfg}
		if err := json.Unmarshal(data, &saved); err != nil {
			log.Warnf("read mouse jiggler settings: %v", err)
			return j
		}
		if saved.MaxHours != nil {
			cfg.MaxSeconds = int64(*saved.MaxHours) * 3600
		}
		if !cfg.valid() {
			log.Warn("invalid mouse jiggler settings")
			return j
		}
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.config = cfg
	j.idleSince = time.Now()
	j.scheduleLocked()
	return j
}

func (j *Jiggler) save(cfg settings) error {
	data, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(j.path), ".mouse-jiggler-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), j.path)
}

func (j *Jiggler) expireLocked(now time.Time) {
	if end := j.config.deadline(); !end.IsZero() && !now.Before(end) {
		j.config.StartedAt = 0
		j.resetIdleLocked(now)
		if err := j.save(j.config); err != nil {
			log.Warnf("expire mouse jiggler: %v", err)
		}
	}
}

func (j *Jiggler) statusLocked() Status {
	now := time.Now().UnixMilli()
	elapsed, remaining := int64(0), int64(0)
	if j.config.StartedAt != 0 {
		elapsed = max(0, now-j.config.StartedAt)
	}
	if end := j.config.deadline(); !end.IsZero() {
		remaining = max(0, end.UnixMilli()-now)
	}
	return Status{
		BlockedByPointerMode: mouseReportMode(j.config.Mode, hid.GetPointerModeStatus().Mode) == "",
		Enabled:              j.config.StartedAt != 0,
		Mode:                 j.config.Mode,
		MaxHours:             int32((j.config.MaxSeconds + 3599) / 3600), // Legacy clients reserve zero for unlimited.
		MaxSeconds:           j.config.MaxSeconds,
		RemainingMs:          remaining,
		ElapsedMs:            elapsed,
	}
}

func (j *Jiggler) Status() Status {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.expireLocked(time.Now())
	return j.statusLocked()
}

// Start applies a tab's duration only when idle. A second viewer (including
// Activate on Connect) must never replace the deadline of an existing run.
func (j *Jiggler) Start(ms int64) (Status, error) {
	if ms < 0 || ms > maxRuntimeSeconds*1000 {
		return Status{}, errors.New("invalid mouse jiggler duration")
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	now := time.Now()
	j.expireLocked(now)
	cfg := j.config
	if cfg.StartedAt != 0 {
		return j.statusLocked(), nil
	}
	// Keep the existing whole-second settings format. Offset the start by
	// the fractional second so repeated pauses cannot add extra time.
	cfg.MaxSeconds = (ms + 999) / 1000
	cfg.StartedAt = now.UnixMilli() - (cfg.MaxSeconds*1000 - ms)
	return j.applyLocked(cfg, now, true)
}

func (j *Jiggler) Configure(enabled *bool, mode string, seconds *int64) (Status, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	now := time.Now()
	j.expireLocked(now)
	cfg := j.config
	if seconds != nil && *seconds != cfg.MaxSeconds {
		cfg.MaxSeconds = *seconds
		if cfg.StartedAt != 0 {
			cfg.StartedAt = now.UnixMilli()
		}
	}
	if mode != "" {
		cfg.Mode = mode
	}
	if !cfg.valid() {
		return Status{}, errors.New("invalid mouse jiggler settings")
	}
	var pausedMs *int64
	if enabled != nil {
		if !*enabled {
			if j.config.StartedAt != 0 {
				var left int64 // Zero means unlimited.
				if end := j.config.deadline(); !end.IsZero() {
					left = end.UnixMilli() - now.UnixMilli()
				}
				pausedMs = &left
			}
			cfg.StartedAt = 0
		} else if cfg.StartedAt == 0 {
			cfg.StartedAt = now.UnixMilli()
		}
	}
	state, err := j.applyLocked(cfg, now, enabled != nil && *enabled)
	if err == nil {
		state.PausedMs = pausedMs
	}
	return state, err
}

func (j *Jiggler) applyLocked(cfg settings, now time.Time, enabling bool) (Status, error) {
	if enabling && mouseReportMode(cfg.Mode, hid.GetPointerModeStatus().Mode) == "" {
		return Status{}, ErrNoMouseEndpoint
	}
	if cfg != j.config {
		if err := j.save(cfg); err != nil {
			return Status{}, err
		}
		if (j.config.StartedAt == 0) != (cfg.StartedAt == 0) {
			j.resetIdleLocked(now)
		} else if cfg.Mode != j.config.Mode && j.returnReport != nil {
			j.returnReport = nil
			j.moveAt = time.Time{}
		}
		j.config = cfg
		j.scheduleLocked()
	}
	return j.statusLocked(), nil
}

func (j *Jiggler) resetIdleLocked(since time.Time) {
	j.idleSince = since
	j.moveAt = time.Time{}
	j.returnReport = nil
}

// Input can only postpone the next nudge. Check it on wakeup so a stream
// of keyboard or pointer reports never needs to reschedule the timer.
func (j *Jiggler) advanceLocked(now time.Time) {
	if last := j.router.LastInput(); last.After(j.idleSince) {
		j.resetIdleLocked(last)
	}
	if j.returnReport != nil {
		if err := j.router.RouteIdlePointer(j.returnReport, j.idleSince); err != nil {
			log.Debugf("mouse jiggler return: %v", err)
		}
		j.returnReport = nil
		j.moveAt = time.Time{}
		return
	}

	idleAt := j.idleSince.Add(idleInterval)
	if now.Before(idleAt) {
		return
	}
	if j.moveAt.IsZero() {
		j.moveAt = idleAt.Add(j.jitter())
	}
	if now.Before(j.moveAt) {
		return
	}

	since := j.idleSince
	j.resetIdleLocked(now)
	// Leave room for a late return callback. Expiry always wins.
	returnAt := time.Now().Add(nudgeDuration)
	if end := j.config.deadline(); !end.IsZero() && end.Sub(returnAt) < nudgeSlack {
		return
	}
	out, back := nudgeReports(j.config.Mode, hid.GetPointerModeStatus().Mode)
	if out == nil {
		return
	}
	if err := j.router.RouteIdlePointer(out, since); err != nil {
		log.Debugf("mouse jiggler nudge: %v", err)
		return
	}
	j.returnReport = back
	j.moveAt = returnAt
}

func (j *Jiggler) scheduleLocked() {
	if j.timer != nil {
		j.timer.Stop()
		j.timer = nil
	}
	j.expireLocked(time.Now())
	if j.config.StartedAt == 0 {
		return
	}
	next := j.moveAt
	if next.IsZero() {
		next = j.idleSince.Add(idleInterval)
	}
	if end := j.config.deadline(); !end.IsZero() && end.Before(next) {
		next = end
	}
	var timer *time.Timer
	timer = time.AfterFunc(time.Until(next), func() {
		j.mu.Lock()
		defer j.mu.Unlock()
		if j.timer != timer {
			return // Stopped or reconfigured since this callback was queued.
		}
		now := time.Now()
		j.expireLocked(now)
		if j.config.StartedAt != 0 {
			j.advanceLocked(now)
		}
		j.scheduleLocked()
	})
	j.timer = timer
}
