package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"reflect"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"NanoKVM-Server/proto"
	"NanoKVM-Server/service/hid"
)

func TestCaptureRegistry(t *testing.T) {
	var r captureRegistry
	now := time.Now()
	m := captureMapping{session: "a", id: "key", width: 99}
	r.remember(m, now)
	r.remember(m, now.Add(time.Second)) // identical coalesced frame must not renew the ID
	if got, err := r.lookup("a", "key", now.Add(119*time.Second)); err != nil || got != m || len(r.entries) != 1 {
		t.Fatalf("duplicate frame: %+v, %v, entries=%d", got, err, len(r.entries))
	}
	if _, err := r.lookup("a", "key", now.Add(120*time.Second)); err == nil {
		t.Fatal("accepted expired id")
	}
	if _, err := r.lookup("b", "key", now); err == nil {
		t.Fatal("accepted another session")
	}
	m.width++
	r.remember(m, now)
	if _, err := r.lookup("a", "key", now); err == nil {
		t.Fatal("accepted ambiguous subimage")
	}
	for i := 0; i < capturesPerSession+1; i++ {
		m.id = fmt.Sprint(i)
		r.remember(m, now)
	}
	if len(r.entries) != 32 {
		t.Fatal(len(r.entries))
	}
	if _, err := r.lookup("a", "0", now); err == nil {
		t.Fatal("accepted evicted id")
	}
	if got, err := r.lookup("a", m.id, now); err != nil || got != m {
		t.Fatalf("newest mapping lost: %+v, %v", got, err)
	}
	for i := range maxCaptureReferences {
		m.session = fmt.Sprint(i)
		r.remember(m, now)
	}
	if _, err := r.lookup("a", m.id, now); err == nil || len(r.entries) != 256 {
		t.Fatal("global capture limit did not evict oldest session")
	}
	r.remember(m, now.Add(120*time.Second))
	if len(r.entries) != 1 || r.entries[0].captureMapping != m {
		t.Fatal("expired entries were not pruned")
	}
}

func preparePixelTest(t *testing.T) {
	t.Helper()
	old, prof := liveDisplaySize, loadInputProfileConfig
	t.Cleanup(func() { liveDisplaySize, loadInputProfileConfig = old, prof })
	liveDisplaySize = func() (int, int, error) { return 1920, 1080, nil }
	loadInputProfileConfig = func() (*proto.InputProfileConfig, bool, error) {
		return &proto.InputProfileConfig{SelectedProfileID: autoInputProfileID}, true, nil
	}
}

func TestMCPCaptureClick(t *testing.T) {
	preparePixelTest(t)
	f := newObservationTest(t, nil)
	f.call(t, "screenshot", "{}", false)
	const base = `"mode":"capture","button":"left","captureId":"session:7"`
	const valid = `{` + base + `,"pixelX":0,"pixelY":0}`
	for _, args := range []string{
		`{"button":"left","captureId":"x","pixelX":0,"pixelY":0}`,
		`{"mode":"capture","button":"left","captureId":"bad","pixelX":0,"pixelY":0}`,
		`{"mode":"absolute","button":"left","x":0,"y":0,"pixelX":0}`,
		`{` + base + `,"pixelX":0}`, `{` + base + `,"pixelX":null,"pixelY":0}`,
		`{` + base + `,"pixelX":0,"pixelY":1080}`, `{` + base + `,"pixelX":1920,"pixelY":0}`,
		`{` + base + `,"pixelX":0,"pixelY":0,"x":0}`, `{` + base + `,"pixelX":0.1,"pixelY":0}`,
		`{` + base + `,"pixelX":0,"pixelY":0,"coordinateSpace":"source"}`,
	} {
		f.call(t, "click_mouse", args, true)
	}
	if len(f.output.writes) != 0 || len(f.requests) != 1 {
		t.Fatal("invalid click reached device")
	}
	f.call(t, "click_mouse", valid, false)
	point := absolutePoint(.5/1920, .5/1080)
	if !reflect.DeepEqual(f.output.writes, [][]byte{buildPointerReport(&point, 1, 0), buildPointerReport(&point, 0, 0)}) {
		t.Fatal(f.output.writes)
	}
	f.output.writes = nil
	liveDisplaySize = func() (int, int, error) { return 1280, 720, nil }
	f.call(t, "click_mouse", valid, true)
	liveDisplaySize = func() (int, int, error) { return 1920, 1080, nil }
	loadInputProfileConfig = func() (*proto.InputProfileConfig, bool, error) { return nil, false, nil }
	f.call(t, "click_mouse", valid, true)
	if len(f.output.writes) != 0 {
		t.Fatal("geometry mismatch sent HID")
	}
}

func TestMCPCaptureClickDoesNotQueueAfterProbe(t *testing.T) {
	preparePixelTest(t)
	f := newObservationTest(t, nil)
	f.call(t, "screenshot", "{}", false)
	// Another input starts as the source check finishes. The VIN can restart
	// at the same resolution while we wait for that input to complete.
	capture := captureSnapshot
	captureSnapshot = func(ctx context.Context, req SnapshotRequest) (SnapshotHeader, []byte, error) {
		h, data, err := capture(ctx, req)
		f.remote.hidMu.Lock()
		unlock := sync.OnceFunc(f.remote.hidMu.Unlock)
		timer := time.AfterFunc(2*time.Second, unlock) // Bound a regression that queues the click.
		t.Cleanup(func() { timer.Stop(); unlock() })
		return h, data, err
	}
	f.call(t, "click_mouse", `{"mode":"capture","button":"left","captureId":"session:7","pixelX":30,"pixelY":60}`, true)
	if len(f.requests) != 2 || len(f.output.writes) != 0 {
		t.Fatalf("probes=%d writes=%v", len(f.requests), f.output.writes)
	}
}

func TestMCPCaptureClickOddPortal(t *testing.T) {
	preparePixelTest(t)
	portal := &proto.PortalConfig{Mode: "auto", AutoArea: &proto.PortalAutoArea{
		SourceWidth: 1920, SourceHeight: 1080,
		ContentRect: proto.PortalContentRect{Left: 101, Top: 51, Width: 1001, Height: 801},
	}}
	f := newObservationTest(t, portal)
	f.call(t, "screenshot", "{}", false)
	f.call(t, "click_mouse", `{"mode":"capture","button":"left","captureId":"session:8","pixelX":999,"pixelY":799}`, false)
	// The JPEG covers (100,50) through (1099,849). Automatic calibration
	// maps the original portal, so its last pixel is not the JPEG's last pixel.
	point := absolutePoint((1099.5-101)/1001, (849.5-51)/801)
	if !reflect.DeepEqual(f.output.writes, [][]byte{buildPointerReport(&point, 1, 0), buildPointerReport(&point, 0, 0)}) {
		t.Fatalf("wrong calibrated point: %v", f.output.writes)
	}
}

func TestMCPIdenticalCrop(t *testing.T) {
	preparePixelTest(t)
	portal := &proto.PortalConfig{Mode: "auto", AutoArea: &proto.PortalAutoArea{SourceWidth: 1920, SourceHeight: 1080, ContentRect: proto.PortalContentRect{Left: 200, Top: 100, Width: 1500, Height: 800}}}
	f := newObservationTest(t, portal)
	for _, args := range []string{`{"x":5}`, `{"w":5}`, `{"h":-1}`, `{"x":null}`, `{"w":8,"h":5,"quality":0}`, `{"x":2147483647,"w":5,"h":5}`} {
		f.call(t, "screenshot", args, true)
		f.call(t, "press_keys", `{"keys":["KeyT"],"observe":`+args+`}`, true)
	}
	if len(f.requests)+len(f.output.writes) != 0 {
		t.Fatal("bad crop sent input")
	}
	const crop = `{"x":11,"y":15,"w":100,"h":7}`
	a := f.call(t, "screenshot", crop, false)
	b := f.call(t, "press_keys", `{"keys":["KeyT"],"observe":`+crop+`}`, false)
	if !reflect.DeepEqual(a.StructuredContent, b.StructuredContent.(map[string]any)["observation"]) {
		t.Fatal("different geometry")
	}
	f.output.writes = nil
	const click = `{"mode":"capture","button":"right","captureId":"session:8","pixelX":101,"pixelY":31}`
	f.call(t, "click_mouse", click, false)
	point := absolutePoint(111.5/1500, 45.5/800)
	if !reflect.DeepEqual(f.output.writes, [][]byte{buildPointerReport(&point, 2, 0), buildPointerReport(&point, 0, 0)}) {
		t.Fatal(f.output.writes)
	}
	portal.AutoArea.ContentRect.Left += 10
	f.call(t, "click_mouse", click, true)
	if len(f.output.writes) != 2 {
		t.Fatal("stale portal accepted")
	}
}

func TestCaptureEndpoints(t *testing.T) {
	preparePixelTest(t)
	f := newObservationTest(t, nil)
	f.call(t, "screenshot", "{}", false)
	// Use the same live mapping for every case. A stale ID or bad geometry
	// would otherwise reject even a supported mouse and hide a broken guard.
	m, err := f.remote.captures.lookup(f.client.ID(), "session:7", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		status  hid.PointerModeStatus
		allowed bool
	}{
		{hid.PointerModeStatus{Mode: hid.PointerModeAbsolute}, true},
		{hid.PointerModeStatus{Mode: hid.PointerModeSingleAbsolute}, true},
		{hid.PointerModeStatus{Mode: hid.PointerModeSingleRelative}, false},
		{hid.PointerModeStatus{Mode: hid.PointerModeSingleTouch}, false},
		{hid.PointerModeStatus{Mode: hid.PointerModeUnknown}, false},
		{hid.PointerModeStatus{Mode: hid.PointerModeAbsolute, Switching: true}, false},
		{hid.PointerModeStatus{Mode: hid.PointerModeAbsolute, Degraded: true}, false},
	} {
		f.remote.mouseState = func() (hid.PointerModeStatus, [4]byte, bool) {
			return tc.status, [4]byte{}, false
		}
		if err := f.remote.checkCapture(t.Context(), m); (err == nil) != tc.allowed {
			t.Errorf("%+v: allowed=%t, got %v", tc.status, tc.allowed, err)
		}
	}
}

func TestMCPDetectChange(t *testing.T) {
	for _, tc := range []struct {
		name, tool, args string
		changed, outside bool
		delay            int
	}{
		{"instant", "click_mouse", `"button":"left"`, true, false, 0},
		{"delayed", "press_keys", `"keys":["KeyT"],"holdMs":1`, true, false, 35},
		{"unchanged", "type_text", `"text":"a","delayMs":1`, false, false, 0},
		{"alignment padding", "press_keys", `"keys":["KeyT"],"holdMs":1`, false, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newObservationTest(t, nil)
			var start time.Time
			waitFrames(t, func(sample int) int {
				switch {
				case sample == 0:
					start = time.Now()
				case tc.outside:
					return 2
				case tc.changed && time.Since(start) >= time.Duration(tc.delay)*time.Millisecond:
					return 1
				}
				return 0
			})
			result := f.call(t, tc.tool, fmt.Sprintf(`{%s,"observe":{"x":1,"y":1,"w":16,"h":16,"detectChange":true,"delayMs":%d}}`, tc.args, tc.delay), false)
			var out ActionResult
			data, _ := json.Marshal(result.StructuredContent)
			if err := json.Unmarshal(data, &out); err != nil {
				t.Fatal(err)
			}
			change := out.Observation.Change
			if !out.Observation.OK || change == nil || change.Error != "" || change.Detected != tc.changed || !reflect.DeepEqual(f.writesAtCapture, []int{0, 0, 2, 2}) {
				t.Fatal(string(data), f.writesAtCapture)
			}
		})
	}
}

func TestImmediateChangeObservationRateLimit(t *testing.T) {
	f := newObservationDevice(t, nil)
	data := waitJPEG(t, image.NewGray(image.Rect(0, 0, 32, 32)))
	capture := captureSnapshot
	captureSnapshot = func(ctx context.Context, req SnapshotRequest) (SnapshotHeader, []byte, error) {
		h, _, err := capture(ctx, req)
		h.Width, h.Height, h.Size = 32, 32, len(data)
		return h, data, err
	}
	for _, timeout := range []int{2000, 5} {
		synctest.Test(t, func(t *testing.T) {
			f.requests, f.output.writes = nil, nil
			limiter := newToolRateLimiter(20 * time.Millisecond)
			start := time.Now()
			_, out, err := typeTextHandler(f.remote, limiter)(t.Context(), nil, TypeTextParams{
				Text: "a", DelayMS: 1, Observe: &ObservationParams{
					ScreenshotParams: ScreenshotParams{TimeoutMS: &timeout},
					DetectChange:     true, DelayMS: new(0),
				},
			})
			obs := out.Observation
			if err != nil || len(f.output.writes) != 2 || obs == nil {
				t.Fatalf("typing: %+v, err=%v, writes=%v", out, err, f.output.writes)
			}
			if timeout == 5 {
				// Two 1 ms report delays precede the 5 ms observation budget.
				if obs.OK || obs.RetCode != -13 || len(f.requests) != 1 || time.Since(start) != 7*time.Millisecond {
					t.Fatalf("expected observation timeout: %+v after %v", obs, time.Since(start))
				}
				return
			}
			if !obs.OK || obs.Change == nil || obs.Change.Error != "" || len(f.requests) != 2 ||
				time.Since(start) != 20*time.Millisecond || limiter.Allow("screenshot") {
				t.Fatalf("paired observation: %+v, captures=%d elapsed=%v", obs, len(f.requests), time.Since(start))
			}
		})
	}
}

func TestBaselineFailure(t *testing.T) {
	f := newObservationTest(t, nil)
	captureSnapshot = func(context.Context, SnapshotRequest) (SnapshotHeader, []byte, error) {
		return SnapshotHeader{RetCode: -13}, nil, nil
	}
	f.call(t, "type_text", `{"text":"a","observe":{"detectChange":true}}`, true)
	if len(f.output.writes) != 0 {
		t.Fatal("input before baseline")
	}
}

func TestCaptureMappingScaledAndClipped(t *testing.T) {
	m := captureMapping{
		width: 310, height: 200, sourceW: 3840, sourceH: 2160,
		content: ScreenshotContentRect{Width: 3840, Height: 2160},
		capture: ScreenshotContentRect{Left: 0, Top: 1700, Width: 620, Height: 400},
		profile: inputTransform{area: contentArea{width: 1, height: 1}, matrix: identityHomography()},
	}
	for _, p := range [][2]int{{0, 0}, {309, 0}, {0, 199}, {309, 199}} {
		got, err := m.point(p[0], p[1])
		want := absolutePoint(float64(2*p[0]+1)/3840, float64(1701+2*p[1])/2160)
		if err != nil || *got != want {
			t.Fatalf("scaled pixel %v: %v %v", p, got, err)
		}
	}
	m.capture.Height = 461
	if _, err := m.point(1, 1); err == nil {
		t.Fatal("accepted crop beyond source")
	}
}

func TestScreenshotAndObserveFarEdge(t *testing.T) {
	f := newObservationTest(t, nil)
	const crop = `{"x":1919,"y":1079,"w":1,"h":1}`
	a := f.call(t, "screenshot", crop, false)
	b := f.call(t, "type_text", `{"text":"a","delayMs":1,"observe":`+crop+`}`, false)
	obs := observationResult(t, b)
	if !reflect.DeepEqual(a.StructuredContent, b.StructuredContent.(map[string]any)["observation"]) ||
		*obs.Capture != (ScreenshotContentRect{Left: 1888, Top: 1048, Width: 32, Height: 32}) {
		t.Fatal(obs)
	}
}

func TestCaptureSourceMismatch(t *testing.T) {
	preparePixelTest(t)
	f := newObservationTest(t, nil)
	f.call(t, "screenshot", `{}`, false)
	capture := captureSnapshot
	captureSnapshot = func(ctx context.Context, in SnapshotRequest) (SnapshotHeader, []byte, error) {
		h, data, err := capture(ctx, in)
		h.SessionID = "new-vin"
		return h, data, err
	}
	f.call(t, "click_mouse", `{"button":"left","mode":"capture","captureId":"session:7","pixelX":50,"pixelY":50}`, true)
	if len(f.output.writes) != 0 {
		t.Fatal("sent input after VIN restart")
	}
}

func TestScreenChangePreservesInputAfterTimeout(t *testing.T) {
	f := newObservationTest(t, nil)
	baseline := dialogJPEG(t, false)
	captureSnapshot = func(context.Context, SnapshotRequest) (SnapshotHeader, []byte, error) {
		if len(f.output.writes) > 0 {
			return snapshotContextFailure(context.DeadlineExceeded)
		}
		return waitSample(baseline, 1)
	}
	result := f.call(t, "type_text", `{"text":"a","delayMs":1,"observe":{"delayMs":0,"detectChange":true}}`, false)
	if observationResult(t, result).OK || len(f.output.writes) != 2 || result.StructuredContent.(map[string]any)["typed"] != float64(1) {
		t.Fatal(result)
	}
}
