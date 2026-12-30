package ai

import (
	"context"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"NanoKVM-Server/common"
	"NanoKVM-Server/service/hid"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const captureLifetime = 120 * time.Second
const capturesPerSession = 32
const maxCaptureReferences = 256

// SessionID in the snapshot header identifies the VIN process, not the MCP
// caller. Bind returned images to both. Never store the JPEG or input text.
type captureMapping struct {
	session, id, vin                string
	width, height, sourceW, sourceH int
	content, capture                ScreenshotContentRect
	profile                         inputTransform
}

type captureReference struct {
	captureMapping
	expires   time.Time
	ambiguous bool
}

type captureRegistry struct {
	mu      sync.Mutex
	entries []captureReference
}

func (r *captureRegistry) remember(m captureMapping, now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	// A single bounded list also limits memory across short-lived sessions.
	duplicate := false
	count := 0
	first := -1
	live := r.entries[:0]
	for _, e := range r.entries {
		if !now.Before(e.expires) {
			continue
		}
		if e.session == m.session {
			if first < 0 {
				first = len(live)
			}
			count++
			if e.id == m.id {
				// VIN can coalesce simultaneous full-frame probes. Two different
				// software subimages of the same frame must never alias silently.
				e.ambiguous = e.ambiguous || m != e.captureMapping
				duplicate = true
			}
		}
		live = append(live, e)
	}
	r.entries = live
	if duplicate {
		return
	}
	if count >= capturesPerSession {
		r.entries = append(live[:first], live[first+1:]...)
	} else if len(live) >= maxCaptureReferences {
		r.entries = live[1:]
	}
	r.entries = append(r.entries, captureReference{captureMapping: m, expires: now.Add(captureLifetime)})
}

func (r *captureRegistry) lookup(session, id string, now time.Time) (captureMapping, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.entries {
		if session != "" && e.session == session && e.id == id && !e.ambiguous && now.Before(e.expires) {
			return e.captureMapping, nil
		}
	}
	return captureMapping{}, fmt.Errorf("unknown, ambiguous or expired capture. Request a fresh screenshot. No input was sent")
}

func caller(req *mcp.CallToolRequest) string {
	if req == nil || req.Session == nil {
		return ""
	}
	return req.Session.ID()
}

type inputTransform struct {
	profile string
	matrix  [homographySize]float64
	area    contentArea
}

func readTransform(area contentArea) (inputTransform, error) {
	area.updatedAt = 0 // Reports with unchanged geometry are equivalent.
	t := inputTransform{matrix: identityHomography(), area: area}
	config, _, err := loadInputProfileConfig()
	if err != nil {
		return t, err
	}
	if config != nil {
		t.profile = config.SelectedProfileID
		if matrix, ok := resolveProfileHomography(config, area); ok {
			t.matrix = matrix
		}
	}
	return t, nil
}

func (r *Remote) registerCapture(req *mcp.CallToolRequest, s *ScreenshotResult) {
	if s == nil || !s.OK || s.mapping == nil || caller(req) == "" {
		return
	}
	m := *s.mapping
	m.session = caller(req)
	r.captures.remember(m, time.Now())
}

func (s *ScreenshotResult) setMapping(area contentArea) {
	t, err := readTransform(area)
	if err != nil || s.Capture == nil || s.Content == nil {
		return
	}
	s.mapping = &captureMapping{id: s.CaptureID, vin: s.SessionID, width: s.Width, height: s.Height,
		sourceW: s.SourceWidth, sourceH: s.SourceHeight, content: *s.Content, capture: *s.Capture, profile: t}
}

// Read the receiver directly. common.Screen.Check caches dimensions for 5s,
// which is too long for a click after a resolution change.
var liveDisplaySize = func() (int, int, error) {
	read := func(path string) (int, error) {
		b, err := os.ReadFile(path)
		if err != nil {
			return 0, err
		}
		return strconv.Atoi(strings.TrimSpace(string(b)))
	}
	w, err := read(common.WidthPath)
	if err != nil {
		return 0, 0, err
	}
	h, err := read(common.HeightPath)
	return w, h, err
}

func (m captureMapping) point(px, py int) (*[4]byte, error) {
	axis := func(p, n, offset, span, origin, extent, source int) (float64, error) {
		if p < 0 || p >= n || origin < 0 || extent <= 0 || origin > source-extent || offset < origin || span <= 0 || offset > origin+extent-span {
			return 0, fmt.Errorf("pixel or capture outside image bounds. No input was sent")
		}
		// The encoder aligns the portal to whole, even pixels. Locate the
		// JPEG pixel in that actual source rectangle before calibration.
		return (float64(offset) + (float64(p)+0.5)*float64(span)/float64(n)) / float64(source), nil
	}
	x, err := axis(px, m.width, m.capture.Left, m.capture.Width, m.content.Left, m.content.Width, m.sourceW)
	if err != nil {
		return nil, err
	}
	y, err := axis(py, m.height, m.capture.Top, m.capture.Height, m.content.Top, m.content.Height, m.sourceH)
	if err != nil {
		return nil, err
	}
	x, y = applyHomography(m.profile.matrix, normalizedPoint{x: x, y: y})
	if math.IsNaN(x) || math.IsNaN(y) {
		return nil, fmt.Errorf("invalid capture calibration. No input was sent")
	}
	return new(absolutePoint(x, y)), nil
}

// Run at the dispatch boundary, after any baseline capture and HID queueing.
func (r *Remote) checkCapture(ctx context.Context, m captureMapping) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if current, err := r.captures.lookup(m.session, m.id, time.Now()); err != nil || current != m {
		return fmt.Errorf("stale capture. Request a fresh screenshot. Click stopped before this press")
	}
	status, _, _ := r.mouseState()
	if status.Switching || status.Degraded || (status.Mode != hid.PointerModeAbsolute && status.Mode != hid.PointerModeSingleAbsolute) {
		return fmt.Errorf("capture clicks require an available absolute mouse. Click stopped before this press")
	}
	w, h, err := liveDisplaySize()
	if err != nil || w != m.sourceW || h != m.sourceH {
		return fmt.Errorf("display resolution changed or unavailable. Click stopped before this press")
	}
	cfg, _, err := loadPortalConfig()
	if err != nil {
		return fmt.Errorf("cannot verify portal geometry. Click stopped before this press")
	}
	t, err := readTransform(resolveContentArea(cfg, w, h))
	if err != nil || t != m.profile {
		return fmt.Errorf("portal or calibration changed. Request a fresh screenshot. Click stopped before this press")
	}
	return nil
}

// Verify the VIN generation as well as the input receiver. A requested change
// baseline is already a fresh frame and can serve both purposes.
func (m captureMapping) checkSource(ctx context.Context, b *screenBaseline) error {
	if b != nil {
		if b.frame.SessionID == m.vin && b.frame.SourceWidth == m.sourceW && b.frame.SourceHeight == m.sourceH {
			return nil
		}
	} else {
		h, _, err := portalCaptureSize.probe(ctx, 30, defaultSnapshotTimeout)
		if err == nil && h.OK && h.SessionID == m.vin && h.Width == m.sourceW && h.Height == m.sourceH {
			return nil
		}
	}
	return fmt.Errorf("capture source changed or unavailable. Request a fresh screenshot. No input was sent")
}
