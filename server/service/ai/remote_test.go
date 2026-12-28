package ai

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"NanoKVM-Server/keyboardlayout"
	"NanoKVM-Server/service/hid"
	"NanoKVM-Server/service/inputrouter"
)

type remoteRouteOutput struct {
	writes [][]byte
}

func (output *remoteRouteOutput) write(report []byte) error {
	output.writes = append(output.writes, bytes.Clone(report))
	return nil
}

func (o *remoteRouteOutput) WriteKeyboardReport(b []byte) error      { return o.write(b) }
func (o *remoteRouteOutput) WriteRelativeMouseReport(b []byte) error { return o.write(b) }
func (o *remoteRouteOutput) WriteAbsoluteMouseReport(b []byte) error { return o.write(b) }
func (o *remoteRouteOutput) WriteTouchScreenReport(b []byte) error   { return o.write(b) }

func newTestRemote(output *remoteRouteOutput) *Remote {
	return &Remote{
		router:            inputrouter.New(output, nil),
		pointerModeStatus: func() hid.PointerModeStatus { return hid.PointerModeStatus{Mode: hid.PointerModeAbsolute} },
		mouseState: func() (hid.PointerModeStatus, [4]byte, bool) {
			return hid.PointerModeStatus{Mode: hid.PointerModeAbsolute}, [4]byte{}, false
		},
	}
}

func TestClickFollowsActiveMouseEndpoint(t *testing.T) {
	output := &remoteRouteOutput{}
	remote := newTestRemote(output)
	status := hid.PointerModeStatus{Mode: hid.PointerModeSingleAbsolute}
	point := [4]byte{0, 0, 0xff, 0x7f}
	ready := true
	remote.mouseState = func() (hid.PointerModeStatus, [4]byte, bool) { return status, point, ready }
	reject := func() {
		t.Helper()
		output.writes = nil
		if err := remote.click(nil, "left", 1, 0); err == nil || len(output.writes) != 0 {
			t.Fatalf("unsafe click: status=%+v writes=%v err=%v", status, output.writes, err)
		}
	}

	reject() // A position from another producer alone is not an MCP target.
	if err := remote.MoveAbsolute(0, 1); err != nil {
		t.Fatal(err)
	}
	output.writes = nil
	if err := remote.click(nil, "right", 2, 0); err != nil {
		t.Fatal(err)
	}
	down := []byte{1, 2, 0, 0, 0xff, 0x7f, 0}
	up := []byte{1, 0, 0, 0, 0xff, 0x7f, 0}
	if !reflect.DeepEqual(output.writes, [][]byte{down, up, down, up}) {
		t.Fatalf("absolute double click: %v", output.writes)
	}
	point[0]++ // Web input or Mouse Jiggler moved the pointer.
	reject()
	point[0]--
	reject() // A new explicit action is needed after a mismatch.
	if err := remote.click(&point, "left", 1, 0); err != nil {
		t.Fatal(err)
	}
	output.writes = nil
	click := clickMouseHandler(remote, nil)
	_, result, err := click(t.Context(), nil, ClickMouseParams{Mode: "relative", Button: "left"})
	if err != nil || !result.OK || !reflect.DeepEqual(output.writes, [][]byte{{1, 1, 0, 0, 0xff, 0x7f, 0}, up}) {
		t.Fatalf("click after explicit target: %+v writes=%v err=%v", result, output.writes, err)
	}
	ready = false
	reject()

	for _, mode := range []hid.PointerMode{hid.PointerModeSingleRelative, hid.PointerModeAbsolute, hid.PointerModeDigitizerStylus, hid.PointerModeTouchScreen} {
		status.Mode = mode
		output.writes = nil
		if err := remote.click(nil, "middle", 1, 0); err != nil || !reflect.DeepEqual(output.writes, [][]byte{{4, 0, 0, 0}, {0, 0, 0, 0}}) {
			t.Fatalf("mode=%s writes=%v err=%v", mode, output.writes, err)
		}
	}
	for _, status = range []hid.PointerModeStatus{
		{Mode: hid.PointerModeSingleTouch}, {Mode: hid.PointerModeSingleStylus}, {Mode: hid.PointerModeUnknown},
		{Mode: hid.PointerModeAbsolute, Switching: true}, {Mode: hid.PointerModeSingleRelative, Degraded: true},
	} {
		reject()
	}
}

func TestClickRechecksTargetAtDispatch(t *testing.T) {
	output := &remoteRouteOutput{}
	remote := newTestRemote(output)
	if err := remote.MoveAbsolute(0, 0); err != nil {
		t.Fatal(err)
	}
	output.writes = nil
	// The pointer was at the expected location during endpoint selection,
	// then moved before the router acquired its dispatch lock.
	sample := byte(0)
	remote.mouseState = func() (hid.PointerModeStatus, [4]byte, bool) {
		point := [4]byte{sample}
		sample++
		return hid.PointerModeStatus{Mode: hid.PointerModeSingleAbsolute}, point, true
	}
	if err := remote.click(nil, "left", 1, 0); err == nil || len(output.writes) != 0 || remote.lastPoint != nil {
		t.Fatalf("stale click: err=%v writes=%v", err, output.writes)
	}
}

func TestScrollFollowsActiveMouseEndpoint(t *testing.T) {
	output := &remoteRouteOutput{}
	remote := newTestRemote(output)
	status := hid.PointerModeStatus{Mode: hid.PointerModeSingleAbsolute}
	point := absolutePoint(0.5, 1)
	ready := true
	remote.mouseState = func() (hid.PointerModeStatus, [4]byte, bool) { return status, point, ready }
	scroll := scrollMouseHandler(remote, nil)
	check := func(delta int, ok bool, want ...[]byte) {
		t.Helper()
		output.writes = nil
		_, result, err := scroll(t.Context(), nil, ScrollMouseParams{DeltaY: delta})
		if (err == nil) != ok || result.OK != ok || !reflect.DeepEqual(output.writes, want) {
			t.Fatalf("mode=%s delta=%d: result=%+v err=%v writes=%v, want %v", status.Mode, delta, result, err, output.writes, want)
		}
	}
	check(0, true)
	check(-1, false) // No MCP position yet.
	if err := remote.MoveAbsolute(0.5, 1); err != nil {
		t.Fatal(err)
	}
	check(127*maxRelativeMouseReports+1, false)
	check(-128, true, []byte{1, 0, 0, 0x40, 0xff, 0x7f, 0x81}, []byte{1, 0, 0, 0x40, 0xff, 0x7f, 0xff})
	check(1, true, []byte{1, 0, 0, 0x40, 0xff, 0x7f, 1})
	if err := remote.click(nil, "left", 1, 0); err != nil {
		t.Fatalf("click after scroll: %v", err)
	}
	ready = false // Held button or USB reset.
	check(1, false)
	ready = true
	check(1, false) // A failed guard invalidates the target.
	for _, mode := range []hid.PointerMode{hid.PointerModeSingleRelative, hid.PointerModeAbsolute} {
		status.Mode = mode
		check(128, true, []byte{0, 0, 0, 127}, []byte{0, 0, 0, 1}, []byte{0, 0, 0, 0})
	}
	status.Mode = hid.PointerModeSingleTouch
	check(1, false)
}

func TestScrollStopsWhenPointerMovesBetweenReports(t *testing.T) {
	output := &remoteRouteOutput{}
	remote := newTestRemote(output)
	if err := remote.MoveAbsolute(0, 0); err != nil {
		t.Fatal(err)
	}
	output.writes = nil
	remote.mouseState = func() (hid.PointerModeStatus, [4]byte, bool) {
		// Another producer moves the pointer after the first wheel report.
		point := [4]byte{byte(len(output.writes))}
		return hid.PointerModeStatus{Mode: hid.PointerModeSingleAbsolute}, point, true
	}
	err := remote.Scroll(128)
	if err == nil || remote.lastPoint != nil || !reflect.DeepEqual(output.writes, [][]byte{{1, 0, 0, 0, 0, 0, 127}}) {
		t.Fatalf("stale scroll: err=%v writes=%v", err, output.writes)
	}
}

func TestCanceledMouseBehindPaste(t *testing.T) {
	for _, action := range []string{"absolute", "relative", "scroll"} {
		t.Run(action, func(t *testing.T) {
			out := &remoteRouteOutput{}
			r := newTestRemote(out)
			point := absolutePoint(0.25, 0.5)
			r.lastPoint = &point
			r.mouseState = func() (hid.PointerModeStatus, [4]byte, bool) {
				return hid.PointerModeStatus{Mode: hid.PointerModeSingleAbsolute}, point, true
			}

			// Keep the paste lock held until the request is canceled.
			r.hidMu.Lock()
			ctx, cancel := context.WithCancel(t.Context())
			started := make(chan struct{})
			done := make(chan error, 1)
			go func() {
				close(started)
				if action == "scroll" {
					_, _, err := scrollMouseHandler(r, nil)(ctx, nil, ScrollMouseParams{DeltaY: 1})
					done <- err
					return
				}
				_, _, err := moveMouseHandler(r, nil)(ctx, nil, MoveMouseParams{
					Mode: action, CoordinateSpace: "source", X: 1, Y: 1, DeltaX: 10,
				})
				done <- err
			}()
			<-started
			cancel()
			r.hidMu.Unlock()
			if err := <-done; !errors.Is(err, context.Canceled) || len(out.writes) != 0 || r.lastPoint != &point {
				t.Fatalf("err=%v writes=%v target=%v", err, out.writes, r.lastPoint)
			}
		})
	}
}

func TestScrollCancellationAtDispatch(t *testing.T) {
	for _, steps := range []int{0, 1} {
		out := &remoteRouteOutput{}
		r := newTestRemote(out)
		point := absolutePoint(0.25, 0.5)
		r.lastPoint = &point
		ctx, cancel := context.WithCancel(t.Context())
		// First sample selects the endpoint, subsequent samples run under
		// the router lock just before each wheel report.
		samples := 0
		r.mouseState = func() (hid.PointerModeStatus, [4]byte, bool) {
			samples++
			if samples == steps+2 {
				cancel()
			}
			return hid.PointerModeStatus{Mode: hid.PointerModeSingleAbsolute}, point, true
		}
		_, _, err := scrollMouseHandler(r, nil)(ctx, nil, ScrollMouseParams{DeltaY: 128})
		cancel()
		if !errors.Is(err, context.Canceled) || len(out.writes) != steps || r.lastPoint != &point {
			t.Fatalf("after %d steps: err=%v writes=%v target=%v", steps, err, out.writes, r.lastPoint)
		}
	}
}

func TestRemoteRoutesRelativeMotionAndRelease(t *testing.T) {
	output := &remoteRouteOutput{}
	remote := newTestRemote(output)
	if err := remote.MoveRelative(12, -7); err != nil {
		t.Fatalf("MoveRelative: %v", err)
	}
	if len(output.writes) < 2 {
		t.Fatalf("routed writes = %d, want motion and release", len(output.writes))
	}
	if !bytes.Equal(output.writes[0], []byte{0, 12, 0xf9, 0}) {
		t.Fatalf("routed motion report = %v", output.writes[0])
	}
	if !bytes.Equal(output.writes[len(output.writes)-1], []byte{0, 0, 0, 0}) {
		t.Fatalf("routed release report = %v", output.writes[len(output.writes)-1])
	}
	records := remote.router.Traces().Snapshot(2)
	if len(records) != 2 || records[0].Source != "virtual-pointer" || records[1].Stage != "release" {
		t.Fatalf("remote route traces = %+v", records)
	}
}

func TestMCPTypeTextUsesSavedLayoutWithoutPartialCommands(t *testing.T) {
	output := &remoteRouteOutput{}
	remote := newTestRemote(output)
	remote.keyboardLayoutPath = filepath.Join(t.TempDir(), "keyboard-layout")
	typeText := typeTextHandler(remote, newToolRateLimiter(0))
	if err := os.WriteFile(remote.keyboardLayoutPath, []byte("fr-CA"), 0600); err != nil {
		t.Fatal(err)
	}
	_, result, err := typeText(context.Background(), nil, TypeTextParams{Text: "#|é", DelayMS: 1})
	if err != nil || result.Typed != 3 || result.SkippedCount != 0 {
		t.Fatalf("type_text result: %+v, %v", result, err)
	}
	want := [][]byte{{0, 0, 53, 0, 0, 0, 0, 0}, keyUpReport, {2, 0, 53, 0, 0, 0, 0, 0}, keyUpReport, {0, 0, 56, 0, 0, 0, 0, 0}, keyUpReport}
	if !reflect.DeepEqual(output.writes, want) {
		t.Fatalf("MCP reports: %v", output.writes)
	}
	output.writes = nil
	_, _, err = typeText(context.Background(), nil, TypeTextParams{Text: "#🙂", DelayMS: 1})
	if err == nil || !strings.Contains(err.Error(), "U+1F642") || len(output.writes) != 0 {
		t.Fatalf("unsupported command: writes=%v, error=%v", output.writes, err)
	}
	if err := os.WriteFile(remote.keyboardLayoutPath, []byte("fr-CA-multilingual"), 0600); err != nil {
		t.Fatal(err)
	}
	_, result, err = typeText(context.Background(), nil, TypeTextParams{Text: "’a", DelayMS: 1})
	want = [][]byte{{18, 0, 5, 0, 0, 0, 0, 0}, keyUpReport, {0, 0, 4, 0, 0, 0, 0, 0}, keyUpReport}
	if err != nil || result.Typed != 2 || result.ReplacedCount != 0 || !reflect.DeepEqual(output.writes, want) {
		t.Fatalf("multilingual: writes=%v, result=%v, error=%v", output.writes, result, err)
	}
}

func TestMCPCompatiblePunctuation(t *testing.T) {
	output := &remoteRouteOutput{}
	remote := newTestRemote(output)
	remote.keyboardLayoutPath = filepath.Join(t.TempDir(), "keyboard-layout")
	typeText := typeTextHandler(remote, newToolRateLimiter(0))
	input := TypeTextParams{Text: "’…", DelayMS: 1}
	_, result, err := typeText(context.Background(), nil, input)
	if err != nil || result.Typed != 2 || result.ReplacedCount != 2 || result.SkippedCount != 0 || len(output.writes) != 8 {
		t.Fatalf("expected apostrophe and three dots: %v %v %v", output.writes, result, err)
	}
	output.writes = nil
	if err := os.WriteFile(keyboardlayout.PunctuationPath(remote.keyboardLayoutPath), []byte("false\n"), 0600); err != nil {
		t.Fatal(err)
	}
	_, _, err = typeText(context.Background(), nil, input)
	if err == nil || !strings.Contains(err.Error(), "U+2019, U+2026") || len(output.writes) != 0 {
		t.Fatalf("strict mode: writes=%v error=%v", output.writes, err)
	}
}
