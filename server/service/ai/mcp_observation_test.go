package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"NanoKVM-Server/proto"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func testControlClient(t *testing.T, remote *Remote) *mcp.ClientSession {
	t.Helper()
	connect := testControlSessions(t, remote, nil, func() (bool, error) { return false, nil })
	return connect()
}

func testControlSessions(t *testing.T, remote *Remote, bridge *memfabBridge, enabled func() (bool, error)) func() *mcp.ClientSession {
	t.Helper()
	server := newMCPServer()
	names := registerTools(server, remote, nil)
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)
	controller := newMCPController(server, handler, bridge, enabled, names)
	return func() *mcp.ClientSession {
		c, err := connectTestMCPHTTPClient(t, controller, "")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
}

// Use the real tools/call transport with Memory Fabric disabled. Only the
// device boundaries (HID, video and saved configuration) are test doubles.
type observationTest struct {
	client          *mcp.ClientSession
	remote          *Remote
	layoutPath      string
	output          *remoteRouteOutput
	requests        []SnapshotRequest
	writesAtCapture []int
}

func newObservationTest(t *testing.T, portal *proto.PortalConfig) *observationTest {
	t.Helper()
	f := newObservationDevice(t, portal)
	f.client = testControlClient(t, f.remote)
	return f
}

// Handler tests with a virtual clock need only the simulated device.
func newObservationDevice(t *testing.T, portal *proto.PortalConfig) *observationTest {
	t.Helper()
	previousCapture, previousPortal := captureSnapshot, loadPortalConfig
	portalCaptureSize.invalidate()
	t.Cleanup(func() {
		captureSnapshot, loadPortalConfig = previousCapture, previousPortal
		portalCaptureSize.invalidate()
	})
	loadPortalConfig = func() (*proto.PortalConfig, bool, error) { return portal, portal != nil, nil }
	f := &observationTest{output: &remoteRouteOutput{}}
	remote := newTestRemote(f.output)
	f.remote = remote
	f.layoutPath = filepath.Join(t.TempDir(), "layout")
	remote.keyboardLayoutPath = f.layoutPath
	captureSnapshot = func(ctx context.Context, req SnapshotRequest) (SnapshotHeader, []byte, error) {
		f.requests = append(f.requests, req)
		f.writesAtCapture = append(f.writesAtCapture, len(f.output.writes))
		if !remote.hidMu.TryLock() {
			t.Error("capture held the HID lock")
		} else {
			remote.hidMu.Unlock()
		}
		header := successfulSnapshotHeader(3)
		if req.W != 0 {
			header.Width, header.Height = req.W, req.H
			header.CaptureID = "session:8"
		}
		return header, []byte("jpg"), nil
	}
	return f
}

func (f *observationTest) call(t *testing.T, tool, args string, wantError bool) *mcp.CallToolResult {
	t.Helper()
	result, err := f.client.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: json.RawMessage(args)})
	if err != nil || result.IsError != wantError {
		t.Fatalf("%s(%s) = %+v, %v", tool, args, result, err)
	}
	return result
}

func observationResult(t *testing.T, result *mcp.CallToolResult) ScreenshotResult {
	t.Helper()
	data, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var action ActionResult
	if err := json.Unmarshal(data, &action); err != nil || action.Observation == nil {
		t.Fatalf("missing observation in %s: %v", data, err)
	}
	if action.Observation.OK {
		if len(result.Content) != 1 {
			t.Fatalf("expected one JPEG, got %v", result.Content)
		}
		image, ok := result.Content[0].(*mcp.ImageContent)
		if !ok || image.MIMEType != "image/jpeg" || !bytes.Equal(image.Data, []byte("jpg")) {
			t.Fatalf("bad JPEG: %v", result.Content)
		}
	} else if len(result.Content) != 1 {
		t.Fatalf("missing observation failure: %v", result.Content)
	} else if text, ok := result.Content[0].(*mcp.TextContent); !ok || !strings.Contains(text.Text, "Inspect with screenshot") {
		t.Fatalf("expected recovery advice without an image: %v", result.Content)
	}
	return *action.Observation
}

func TestMCPObservationOptIn(t *testing.T) {
	for _, tc := range []struct {
		tool, args, legacy string
		writes             int
	}{
		{"click_mouse", `"button":"left","clicks":2`, `{"ok":true}`, 4},
		{"press_keys", `"keys":["ControlLeft","KeyO"],"holdMs":1`, `{"ok":true}`, 2},
		{"type_text", `"text":"a…","delayMs":1`, `{"replacedCount":1,"skippedCount":0,"typed":2}`, 8},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			f := newObservationTest(t, nil)
			legacy := f.call(t, tc.tool, "{"+tc.args+"}", false)
			data, _ := json.Marshal(legacy.StructuredContent)
			if string(data) != tc.legacy || len(f.requests) != 0 {
				t.Fatalf("legacy response %s, captures %v", data, f.requests)
			}
			writes := f.output.writes
			f.output.writes = nil
			start := time.Now()
			result := f.call(t, tc.tool, "{"+tc.args+`,"observe":{}}`, false)
			if time.Since(start) < 150*time.Millisecond {
				t.Fatal("missing default observation delay")
			}
			obs := observationResult(t, result)
			if !obs.OK || obs.CaptureID != "session:7" || obs.SessionID != "session" || obs.CapturedAt == "" || obs.Source != "mcp" ||
				obs.SourceWidth != 1920 || obs.SourceHeight != 1080 || obs.Size != 3 || obs.CoordinateSpace != "content" ||
				obs.Content == nil || *obs.Content != (ScreenshotContentRect{Width: 1920, Height: 1080}) || !reflect.DeepEqual(obs.Content, obs.Capture) {
				t.Fatalf("unexpected metadata: %+v", obs)
			}
			action := result.StructuredContent.(map[string]any)
			delete(action, "observation")
			data, _ = json.Marshal(action)
			if string(data) != tc.legacy || !reflect.DeepEqual(f.output.writes, writes) || !reflect.DeepEqual(f.writesAtCapture, []int{tc.writes}) {
				t.Fatalf("action %s, writes %v, writes at capture %v", data, f.output.writes, f.writesAtCapture)
			}
			req := buildSocketSnapshotRequest(f.requests[0])
			if req.Cmd != "capture_fresh" || req.Quality != 85 || req.TimeoutMS != 1850 {
				t.Fatalf("wrong default capture: %+v", req)
			}
		})
	}
}

func TestMCPObservationCrop(t *testing.T) {
	portal := &proto.PortalConfig{Mode: "auto", AutoArea: &proto.PortalAutoArea{
		SourceWidth: 1920, SourceHeight: 1080, UpdatedAt: 7,
		ContentRect: proto.PortalContentRect{Left: 200, Top: 100, Width: 1500, Height: 800},
	}}
	f := newObservationTest(t, portal)
	portalCaptureSize.set(1280, 720) // stale dimensions must not drive the crop
	result := f.call(t, "click_mouse", `{"mode":"absolute","coordinateSpace":"source","button":"left","x":0,"y":0,
		"observe":{"delayMs":0,"quality":93,"timeoutMs":120,"x":20,"y":40,"w":300,"h":80}}`, false)
	obs := observationResult(t, result)
	if !obs.OK || obs.AreaSource != "auto" || obs.AreaUpdatedAt != 7 || obs.CaptureID != "session:8" ||
		obs.SourceWidth != 1920 || obs.SourceHeight != 1080 || obs.Width != 300 || obs.Height != 80 ||
		!reflect.DeepEqual(obs.Content, &ScreenshotContentRect{Left: 200, Top: 100, Width: 1500, Height: 800}) ||
		!reflect.DeepEqual(obs.Capture, &ScreenshotContentRect{Left: 220, Top: 140, Width: 300, Height: 80}) {
		t.Fatalf("unexpected crop: %+v, content %+v, capture %+v", obs, obs.Content, obs.Capture)
	}
	if !reflect.DeepEqual(f.writesAtCapture, []int{2, 2}) || f.requests[0].W != 0 ||
		!reflect.DeepEqual(f.requests[1], SnapshotRequest{Quality: 93, TimeoutMS: new(120), X: 220, Y: 140, W: 300, H: 80}) {
		t.Fatalf("writes at capture %v, requests %+v", f.writesAtCapture, f.requests)
	}
}

func TestMCPObservationRejectBeforeInput(t *testing.T) {
	f := newObservationTest(t, nil)
	for _, observe := range []string{
		`null`, `true`, `{"unknown":0}`, `{"delayMs":null}`, `{"quality":null}`, `{"timeoutMs":null}`,
		`{"quality":0}`, `{"quality":101}`, `{"delayMs":-1}`, `{"timeoutMs":0}`, `{"timeoutMs":30001}`,
		`{"timeoutMs":150}`, `{"delayMs":100,"timeoutMs":100}`, `{"w":300}`, `{"h":80}`, `{"x":5}`,
		`{"x":-1,"w":80,"h":80}`, `{"h":-1,"w":80}`, `{"x":2147483647,"w":100,"h":80}`,
	} {
		f.call(t, "click_mouse", `{"button":"left","observe":`+observe+`}`, true)
	}
	f.call(t, "press_keys", `{"keys":["Enter"],"observe":{"h":80}}`, true)
	f.call(t, "type_text", `{"text":"a","observe":{"w":80}}`, true)
	f.call(t, "click_mouse", `{"button":"left","x":0,"observe":{}}`, true)
	f.call(t, "press_keys", `{"keys":["unknown-key"],"observe":{}}`, true)
	f.call(t, "type_text", `{"text":"a🙂","observe":{}}`, true)
	if len(f.output.writes) != 0 || len(f.requests) != 0 {
		t.Fatalf("invalid calls sent %v and captured %v", f.output.writes, f.requests)
	}
}

func TestMCPObservationFailureAfterDispatch(t *testing.T) {
	f := newObservationTest(t, nil)
	captures := 0
	captureSnapshot = func(ctx context.Context, req SnapshotRequest) (SnapshotHeader, []byte, error) {
		captures++
		if _, ok := ctx.Deadline(); !ok {
			return SnapshotHeader{}, nil, errors.New("missing observation deadline")
		}
		<-ctx.Done()
		return snapshotContextFailure(ctx.Err())
	}
	result := f.call(t, "press_keys", `{"keys":["Enter"],"holdMs":30,"observe":{"delayMs":0,"timeoutMs":15}}`, false)
	obs := observationResult(t, result)
	if obs.OK || obs.RetCode != -13 || result.StructuredContent.(map[string]any)["ok"] != true ||
		captures != 1 || len(f.output.writes) != 2 || !bytes.Equal(f.output.writes[1], keyUpReport) {
		t.Fatalf("timeout: %+v, captures %d, writes %v", result, captures, f.output.writes)
	}

	captureSnapshot = func(context.Context, SnapshotRequest) (SnapshotHeader, []byte, error) {
		return SnapshotHeader{RetCode: -5, Message: "snapshot disabled"}, nil, nil
	}
	result = f.call(t, "type_text", `{"text":"a","delayMs":1,"observe":{"delayMs":0}}`, false)
	obs = observationResult(t, result)
	if obs.OK || obs.RetCode != -5 || result.StructuredContent.(map[string]any)["typed"] != float64(1) || len(f.output.writes) != 4 {
		t.Fatalf("disabled: %+v, writes %v", result, f.output.writes)
	}
}

func TestMCPObservationCropRetry(t *testing.T) {
	f := newObservationTest(t, nil)
	capture := captureSnapshot
	var deadline time.Time
	captureSnapshot = func(ctx context.Context, req SnapshotRequest) (SnapshotHeader, []byte, error) {
		d, ok := ctx.Deadline()
		if !ok || (!deadline.IsZero() && !d.Equal(deadline)) {
			t.Error("size probes and crop retries must share one deadline")
		}
		deadline = d
		header, data, err := capture(ctx, req)
		switch len(f.requests) {
		case 2:
			return SnapshotHeader{RetCode: snapshotRetROIOutOfBounds}, nil, nil
		case 3:
			header.Width, header.Height = 1280, 720
		}
		return header, data, err
	}
	result := f.call(t, "type_text", `{"text":"a","delayMs":1,"observe":{"delayMs":0,"x":11,"y":15,"w":100,"h":7}}`, false)
	obs := observationResult(t, result)
	if !obs.OK || obs.SourceWidth != 1280 || obs.SourceHeight != 720 ||
		!reflect.DeepEqual(obs.Capture, &ScreenshotContentRect{Left: 10, Top: 14, Width: 102, Height: 32}) ||
		!reflect.DeepEqual(f.writesAtCapture, []int{2, 2, 2, 2}) || len(f.output.writes) != 2 {
		t.Fatalf("crop %+v, writes %v, requests %v", obs, f.output.writes, f.requests)
	}
}

func TestMCPObservationFailedSizeProbe(t *testing.T) {
	f := newObservationTest(t, nil)
	calls := 0
	captureSnapshot = func(context.Context, SnapshotRequest) (SnapshotHeader, []byte, error) {
		calls++
		return SnapshotHeader{RetCode: -16, Message: "snapshot busy"}, nil, nil
	}
	result := f.call(t, "click_mouse", `{"button":"left","observe":{"w":200,"h":100,"delayMs":0}}`, false)
	obs := observationResult(t, result)
	if obs.OK || obs.RetCode != -16 || calls != 1 || len(f.output.writes) != 2 || result.StructuredContent.(map[string]any)["ok"] != true {
		t.Fatalf("failed size probe: %+v, calls %d, writes %v", obs, calls, f.output.writes)
	}
}

func TestMCPObservationCancellationAndRateLimit(t *testing.T) {
	f := newObservationDevice(t, nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	result, obs := observeAfterInput(ctx, nil, &ObservationParams{}, nil)
	if result != nil || obs.OK || obs.RetCode != -18 || len(f.requests) != 0 {
		t.Fatalf("canceled capture: %+v, requests %v", obs, f.requests)
	}
	limiter := newToolRateLimiter(time.Hour)
	limiter.Allow("screenshot")
	result, obs = observeAfterInput(t.Context(), limiter, &ObservationParams{DelayMS: new(0)}, nil)
	if result != nil || obs.OK || !strings.Contains(obs.Message, "rate limit") || len(f.requests) != 0 {
		t.Fatalf("throttled capture: %+v, requests %v", obs, f.requests)
	}
}
