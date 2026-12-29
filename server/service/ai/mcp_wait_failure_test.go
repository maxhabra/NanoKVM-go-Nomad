package ai

import (
	"bytes"
	"context"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func waitSample(data []byte, id int) (SnapshotHeader, []byte, error) {
	h := successfulSnapshotHeader(len(data))
	h.Width, h.Height = 320, 180
	h.CaptureID = fmt.Sprintf("session:%d", id)
	h.CapturedAt = fmt.Sprintf("2026-07-14T11:00:%02dZ", id)
	return h, data, nil
}

func TestMCPWaitUnverifiedFrame(t *testing.T) {
	for _, kind := range []string{"standalone", "changed", "session", "busy"} {
		t.Run(kind, func(t *testing.T) {
			preparePixelTest(t)
			f := newObservationTest(t, nil)
			good := dialogJPEG(t, false)
			sample := dialogJPEG(t, kind == "changed" || kind == "busy")
			// Busy must reject an otherwise valid JPEG.
			if kind != "busy" {
				sample = sample[:len(sample)-60]
			}
			captureSnapshot = func(context.Context, SnapshotRequest) (SnapshotHeader, []byte, error) {
				if kind != "standalone" && len(f.output.writes) == 0 {
					return waitSample(good, 1)
				}
				h, data, err := waitSample(sample, 2)
				switch kind {
				case "session":
					h.SessionID = "other"
				case "busy":
					select {
					case cropSlot <- struct{}{}:
						t.Cleanup(func() { <-cropSlot })
					default:
						t.Error("unexpected repeat capture while decoder busy")
					}
				}
				return h, data, err
			}
			var frame ScreenshotResult
			if kind == "standalone" {
				frame = waitResult(t, f.call(t, "wait_for_screen", `{"waitFor":"change","timeoutMs":60}`, false), "error")
			} else {
				result := f.call(t, "press_keys", `{"keys":["KeyO"],"holdMs":1,"observe":{"waitFor":"change"}}`, false)
				frame = waitResult(t, result, "error")
				if result.StructuredContent.(map[string]any)["ok"] != true || len(f.output.writes) != 2 || !strings.Contains(frame.Message, "Input was sent") {
					t.Fatal("lost dispatch outcome", frame)
				}
			}
			if kind == "busy" && !strings.Contains(frame.Wait.Error, "busy") {
				t.Fatal(frame.Wait)
			}
			if frame.OK || frame.CaptureID != "" || frame.Wait.Samples != 0 || frame.Wait.Error == "" {
				t.Fatal("unverified image returned", frame)
			}
			f.call(t, "click_mouse", `{"mode":"capture","button":"left","captureId":"session:2","pixelX":1,"pixelY":1}`, true)
		})
	}
}

func TestMCPWaitDefaultDeadline(t *testing.T) {
	for _, ms := range []int{1999, 2000, 2001} {
		t.Run(fmt.Sprint(ms), func(t *testing.T) {
			f := newObservationDevice(t, nil)
			a, b := dialogJPEG(t, false), dialogJPEG(t, true)
			synctest.Test(t, func(t *testing.T) {
				n := 0
				captureSnapshot = func(context.Context, SnapshotRequest) (SnapshotHeader, []byte, error) {
					if len(f.output.writes) == 0 {
						return waitSample(a, 0)
					}
					n++
					if n == 20 {
						time.Sleep(time.Duration(ms-1900) * time.Millisecond)
						return waitSample(b, n)
					}
					return waitSample(a, n)
				}
				result, action, err := pressKeysHandler(f.remote, nil)(t.Context(), nil, PressKeysParams{
					Keys: []string{"ControlLeft", "KeyO"}, Observe: &ObservationParams{WaitFor: "change"},
				})
				if err != nil || !action.OK || len(f.output.writes) != 2 || result == nil {
					t.Fatal("unexpected input or missing image", err, action)
				}
				frame := action.Observation
				status, samples, want := "timed_out", 19, a
				if ms < 2000 {
					status, samples, want = "met", 20, b
				}
				h, _, _ := waitSample(want, samples)
				if !frame.OK || frame.Wait.Status != status || frame.Wait.Changed != (ms < 2000) ||
					frame.Wait.Samples != samples || frame.Wait.ElapsedMS != int64(ms) ||
					frame.CaptureID != h.CaptureID || frame.CapturedAt != h.CapturedAt || frame.Size != len(want) ||
					len(result.Content) != 1 || !bytes.Equal(result.Content[0].(*mcp.ImageContent).Data, want) {
					t.Fatal(frame.Wait, frame.CaptureID)
				}
			})
		})
	}
}

// Exercise the real decoder with only the last two milliseconds of the
// default wait left. The change requires scanning to the bottom of the image.
func TestMCPWaitSlow4KDeadline(t *testing.T) {
	newObservationDevice(t, nil)
	a, _, late := waitColor4K(t)
	// Prepare the immutable anchor outside the timed part. With the race
	// detector the portable decoder alone can take over two seconds.
	anchor := testFrame(3840, 2160)
	anchor.SessionID = "session"
	if err := validateWaitFrame(t.Context(), anchor, a); err != nil {
		t.Fatal(err)
	}
	base := &screenBaseline{frame: anchor, jpeg: a, validated: true}
	n := 0
	var remaining time.Duration
	captureSnapshot = func(ctx context.Context, _ SnapshotRequest) (SnapshotHeader, []byte, error) {
		data := a
		n++
		if n == 2 {
			deadline, _ := ctx.Deadline()
			// A single sleep can overshoot by several ms in a VM.
			time.Sleep(time.Until(deadline) - 20*time.Millisecond)
			for time.Until(deadline) > 2*time.Millisecond {
				runtime.Gosched()
			}
			remaining = time.Until(deadline)
			data = late
		}
		h, _, _ := waitSample(data, n)
		h.Width, h.Height = 3840, 2160
		return h, data, nil
	}
	result, frame := observeAfterInput(t.Context(), nil, &ObservationParams{WaitFor: "change"}, base)
	if result == nil || n != 2 {
		t.Fatal("unexpected capture count or missing image", n, frame)
	}
	if remaining <= 0 {
		t.Fatalf("test capture missed the comparison window by %s", -remaining)
	}
	first, _, _ := waitSample(a, 1)
	if !frame.OK || frame.Wait.Status != "timed_out" || frame.Wait.Changed || frame.Wait.Samples != 1 ||
		frame.CaptureID != first.CaptureID || frame.CapturedAt != first.CapturedAt || frame.Size != len(a) ||
		frame.Width != 3840 || frame.Height != 2160 || len(result.Content) != 1 ||
		!bytes.Equal(result.Content[0].(*mcp.ImageContent).Data, a) {
		t.Fatal("expected last validated 4K sample", frame, frame.Wait)
	}
	t.Logf("remaining at capture %s, total wait %d ms", remaining, frame.Wait.ElapsedMS)
}

func TestMCPWaitBusyInput(t *testing.T) {
	for tool, args := range map[string]string{
		"press_keys":  `"keys":["KeyO"]`,
		"click_mouse": `"button":"left"`,
		"type_text":   `"text":"a"`,
	} {
		t.Run(tool, func(t *testing.T) {
			f := newObservationTest(t, nil)
			data := dialogJPEG(t, false)
			captureSnapshot = func(context.Context, SnapshotRequest) (SnapshotHeader, []byte, error) {
				return waitSample(data, 1)
			}
			f.remote.hidMu.Lock()
			defer f.remote.hidMu.Unlock()
			f.call(t, tool, "{"+args+`,"observe":{"waitFor":"change"}}`, true)
			if len(f.output.writes) != 0 {
				t.Fatal("stale action dispatched")
			}
		})
	}
}
