package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A 16x16 request inside a 32x32 encoder crop. Bit 0 changes the requested
// region, bit 1 only the padding, and bit 2 another part of the region.
func waitFrames(t *testing.T, stage func(int) int) func() []byte {
	t.Helper()
	capture := captureSnapshot
	samples := 0
	var last []byte
	captureSnapshot = func(ctx context.Context, req SnapshotRequest) (SnapshotHeader, []byte, error) {
		header, data, err := capture(ctx, req)
		if req.W == 0 {
			return header, data, err
		}
		img := image.NewGray(image.Rect(0, 0, 32, 32))
		value := stage(samples)
		samples++
		for i := range img.Pix {
			x, y := i%32, i/32
			if value&1 != 0 && x < 8 && y < 8 || value&2 != 0 && x >= 24 || value&4 != 0 && x >= 8 && x < 16 && y < 16 {
				img.Pix[i] = 255
			}
		}
		last = waitJPEG(t, img)
		header.Size, header.CaptureID = len(last), fmt.Sprintf("session:%d", samples)
		return header, last, nil
	}
	return func() []byte { return last }
}

func waitResult(t *testing.T, result *mcp.CallToolResult, status string) ScreenshotResult {
	t.Helper()
	fields := result.StructuredContent.(map[string]any)
	if obs, ok := fields["observation"]; ok {
		fields = obs.(map[string]any)
	}
	data, _ := json.Marshal(fields)
	var frame ScreenshotResult
	if json.Unmarshal(data, &frame) != nil || frame.Wait == nil || frame.Wait.Status != status {
		t.Fatalf("expected %s, got %s", status, data)
	}
	if frame.OK {
		if len(result.Content) != 1 || frame.CapturedAt == "" || frame.CaptureID == "" || frame.Capture == nil || frame.Content == nil {
			t.Fatal("missing returned frame or metadata", frame)
		}
		img, ok := result.Content[0].(*mcp.ImageContent)
		if !ok || img.MIMEType != "image/jpeg" || len(img.Data) != frame.Size || checkJPEG(img.Data, frame.Width, frame.Height) != nil {
			t.Fatal("wrong JPEG")
		}
	}
	return frame
}

func TestMCPWaitDialog(t *testing.T) {
	for _, tc := range []struct {
		name, condition, status string
		stages                  []int
		wantMS                  int64
		changed                 bool
	}{
		{"immediate", "change", "met", []int{0, 1}, 0, true},
		{"instant settled", "settled", "met", []int{0, 1, 1, 1}, 200, true},
		{"delayed", "settled", "met", []int{0, 0, 0, 0, 1, 1, 1}, 500, true},
		{"animation", "settled", "met", []int{0, 1, 5, 4, 4, 4}, 400, true},
		{"continuous motion", "settled", "timed_out", []int{0, 1, 5, 4, 5, 1, 4}, 550, true},
		{"unchanged", "settled", "timed_out", []int{0, 0, 0, 0, 0, 0, 0}, 550, false},
		{"outside", "change", "timed_out", []int{0, 2, 0, 2, 0, 2, 0}, 550, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newObservationDevice(t, nil)
			last := waitFrames(t, func(i int) int { return tc.stages[i] })
			synctest.Test(t, func(t *testing.T) {
				limiter := newToolRateLimiter(20 * time.Millisecond)
				result, action, err := pressKeysHandler(f.remote, limiter)(t.Context(), nil, PressKeysParams{
					Keys:    []string{"ControlLeft", "KeyO"},
					Observe: &ObservationParams{WaitFor: tc.condition, ScreenshotParams: ScreenshotParams{W: 16, H: 16, TimeoutMS: new(550)}},
				})
				obs := action.Observation
				if err != nil || !action.OK || obs == nil || !obs.OK || obs.Wait == nil || result == nil || len(result.Content) != 1 {
					t.Fatalf("action=%+v observation=%+v err=%v", action, obs, err)
				}
				wait := obs.Wait
				if wait.Status != tc.status || wait.Condition != tc.condition || wait.ElapsedMS != tc.wantMS || wait.Changed != tc.changed || wait.Samples != len(tc.stages)-1 || obs.CaptureID != fmt.Sprintf("session:%d", len(tc.stages)) {
					t.Fatalf("wait=%+v id=%s", wait, obs.CaptureID)
				}
				img, ok := result.Content[0].(*mcp.ImageContent)
				if !ok || !bytes.Equal(img.Data, last()) {
					t.Fatal("wait did not return the last verified JPEG")
				}
				if len(f.output.writes) != 2 || !bytes.Equal(f.output.writes[0], []byte{1, 0, 18, 0, 0, 0, 0, 0}) || !bytes.Equal(f.output.writes[1], keyUpReport) || f.writesAtCapture[1] != 0 || f.writesAtCapture[2] != 2 {
					t.Fatalf("unexpected input: %v at captures %v", f.output.writes, f.writesAtCapture)
				}
			})
		})
	}
}

func TestMCPWaitStandalone(t *testing.T) {
	preparePixelTest(t)
	f := newObservationTest(t, nil)
	list, err := f.client.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.client.InitializeResult().Instructions, "wait_for_screen") {
		t.Fatal("missing wait guidance")
	}
	var example string
	for _, tool := range list.Tools {
		if tool.Name == "wait_for_screen" {
			data, _ := json.Marshal(tool.InputSchema)
			var schema struct{ Examples []json.RawMessage }
			if json.Unmarshal(data, &schema) != nil || len(schema.Examples) != 1 || tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
				t.Fatal("missing example or read-only hint")
			}
			example = string(schema.Examples[0])
		}
	}
	waitFrames(t, func(i int) int { return min(i, 1) })
	frame := waitResult(t, f.call(t, "wait_for_screen", `{"waitFor":"change","x":100,"y":40,"w":16,"h":16}`, false), "met")
	if !frame.Wait.Changed || frame.Wait.Samples != 2 || frame.Capture.Left != 100 || frame.Capture.Top != 40 || frame.CaptureID != "session:2" || len(f.output.writes) != 0 {
		t.Fatal(frame)
	}
	// The internal baseline must never be registered for clicking.
	f.call(t, "click_mouse", `{"mode":"capture","button":"left","captureId":"session:1","pixelX":0,"pixelY":0}`, true)
	f.call(t, "click_mouse", `{"mode":"capture","button":"left","captureId":"session:2","pixelX":0,"pixelY":0}`, false)
	if len(f.output.writes) != 2 {
		t.Fatal(f.output.writes)
	}
	if example == "" {
		t.Fatal("missing wait_for_screen")
	}
	call := captureSnapshot
	captureSnapshot = func(ctx context.Context, req SnapshotRequest) (SnapshotHeader, []byte, error) {
		return call(ctx, SnapshotRequest{W: 32, H: 32})
	}
	still := waitResult(t, f.call(t, "wait_for_screen", example, false), "met")
	if still.Wait.Changed || still.Wait.ElapsedMS < 200 || len(f.output.writes) != 2 {
		t.Fatal(still.Wait)
	}
}

func TestMCPWaitActions(t *testing.T) {
	for _, tc := range []struct{ tool, args string }{
		{"press_keys", `"keys":["ControlLeft","KeyO"]`},
		{"click_mouse", `"button":"left"`},
		{"type_text", `"operationId":"test-wait","text":"a","delayMs":1`},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			f := newObservationTest(t, nil)
			waitFrames(t, func(i int) int { return min(1, i) })
			args := `{` + tc.args + `,"observe":{"waitFor":"change","w":16,"h":16}}`
			frame := waitResult(t, f.call(t, tc.tool, args, false), "met")
			if !frame.Wait.Changed || frame.Wait.Samples != 1 || frame.CaptureID != "session:2" {
				t.Fatal(frame.Wait)
			}
			if tc.tool == "type_text" {
				f.call(t, tc.tool, args, false)
				f.call(t, tc.tool, strings.Replace(args, "change", "settled", 1), true)
			}
			if len(f.output.writes) != 2 || len(f.requests) != 4 {
				t.Fatal("unexpected replay or capture")
			}
		})
	}
}

func TestMCPWaitInvalid(t *testing.T) {
	f := newObservationTest(t, nil)
	for _, args := range []string{`{}`, `{"waitFor":"unknown"}`, `{"waitFor":"change","x":5}`, `{"waitFor":"change","timeoutMs":30001}`, `{"waitFor":"change","quality":0}`} {
		f.call(t, "wait_for_screen", args, true)
	}
	for _, args := range []string{`{"waitFor":null}`, `{"waitFor":""}`, `{"waitFor":"still"}`, `{"waitFor":"change","delayMs":0}`, `{"waitFor":"settled","detectChange":true}`} {
		f.call(t, "press_keys", `{"keys":["KeyO"],"observe":`+args+`}`, true)
	}
	if len(f.requests) != 0 || len(f.output.writes) != 0 {
		t.Fatal("invalid request reached device")
	}
	f.call(t, "press_keys", `{"keys":["KeyO"],"observe":{"waitFor":"change"}}`, true) // invalid baseline JPEG
	if len(f.requests) != 1 || len(f.output.writes) != 0 {
		t.Fatal("input despite bad baseline")
	}
}

func TestMCPWaitFailure(t *testing.T) {
	for _, kind := range []string{"timeout", "capture", "session"} {
		t.Run(kind, func(t *testing.T) {
			f := newObservationTest(t, nil)
			waitFrames(t, func(i int) int { return 0 })
			call := captureSnapshot
			captureSnapshot = func(ctx context.Context, req SnapshotRequest) (SnapshotHeader, []byte, error) {
				h, data, err := call(ctx, req)
				if req.W > 0 && len(f.output.writes) > 0 {
					switch kind {
					case "timeout":
						<-ctx.Done()
						return snapshotContextFailure(ctx.Err())
					case "session":
						h.SessionID = "restarted"
					case "capture":
						return SnapshotHeader{Message: "no signal", RetCode: -1}, nil, nil
					}
				}
				return h, data, err
			}
			res := f.call(t, "press_keys", `{"keys":["KeyO"],"observe":{"waitFor":"change","w":16,"h":16,"timeoutMs":120}}`, false)
			status := "error"
			if kind == "timeout" {
				status = "timed_out"
			}
			frame := waitResult(t, res, status)
			if res.StructuredContent.(map[string]any)["ok"] != true || len(f.output.writes) != 2 || frame.OK != (kind == "session") || (!frame.OK && (frame.CaptureID != "" || !strings.Contains(frame.Message, "Input was sent"))) {
				t.Fatal(frame)
			}
		})
	}
}

func TestMCPWaitBudget(t *testing.T) {
	f := newObservationDevice(t, nil)
	waitFrames(t, func(i int) int { return 0 })
	synctest.Test(t, func(t *testing.T) {
		// No fresh slot is available before the deadline. The first frame
		// can still be inspected on timeout without sending any input.
		limiter := newToolRateLimiter(time.Second)
		params := WaitForScreenParams{WaitFor: "change", ScreenshotParams: ScreenshotParams{W: 16, H: 16, TimeoutMS: new(150)}}
		_, out, err := f.remote.waitForScreenHandler(limiter)(t.Context(), nil, params)
		if err != nil || !out.OK || out.Wait.Status != "timed_out" || out.Wait.Samples != 1 || out.Wait.ElapsedMS != 150 || out.CaptureID != "session:1" {
			t.Fatalf("timeout: %+v, err=%v", out.Wait, err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(50*time.Millisecond, cancel)
		_, out, err = f.remote.waitForScreenHandler(limiter)(ctx, nil, params)
		if err != nil || out.OK || out.Wait.Status != "error" || out.Wait.ElapsedMS != 50 || out.Wait.Samples != 0 || len(f.output.writes) != 0 || len(f.requests) != 2 {
			t.Fatalf("cancellation: %+v, err=%v", out.Wait, err)
		}
	})
}

func TestMCPWaitProbeTimeout(t *testing.T) {
	for _, tc := range []struct {
		condition string
		elapsed   int64
		samples   int
	}{
		{"change", 1100, 2},
		{"settled", 1300, 4},
	} {
		t.Run(tc.condition, func(t *testing.T) {
			newObservationDevice(t, nil)
			waitFrames(t, func(i int) int {
				if tc.condition == "change" && i > 0 {
					return 1
				}
				return 0
			})
			capture := captureSnapshot
			synctest.Test(t, func(t *testing.T) {
				probes := 0
				captureSnapshot = func(ctx context.Context, req SnapshotRequest) (SnapshotHeader, []byte, error) {
					if req.W == 0 {
						probes++
						deadline, _ := ctx.Deadline()
						if got, want := snapshotTimeoutMS(req), int(time.Until(deadline).Milliseconds()); got != want {
							t.Errorf("probe timeout = %d ms, remaining = %d ms", got, want)
						}
						if probes == 2 {
							time.Sleep(time.Second)
							return SnapshotHeader{RetCode: -13}, nil, nil
						}
					}
					return capture(ctx, req)
				}
				input := ScreenshotParams{W: 16, H: 16, TimeoutMS: new(5000)}
				_, out := waitForScreen(t.Context(), nil, input, tc.condition, nil)
				if !out.OK || out.Wait.Status != "met" || out.Wait.Samples != tc.samples || out.Wait.ElapsedMS != tc.elapsed {
					t.Fatalf("wait after missed probe: %+v", out.Wait)
				}
			})
		})
	}
}
