package ai

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"testing"
	"time"

	"NanoKVM-Server/service/inputrouter"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Start the synthetic desktop's clock at key-up, independently of the
// observation delay and the number of samples taken by either client.
type dialogKeyboard struct {
	*remoteRouteOutput
	release time.Time
}

func (k *dialogKeyboard) WriteKeyboardReport(report []byte) error {
	if bytes.Equal(report, keyUpReport) {
		k.release = time.Now()
	}
	return k.write(report)
}

func dialogJPEG(t *testing.T, stage int) []byte {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, 320, 180))
	for i := range img.Pix {
		x, y := i%320, i/320
		img.Pix[i] = byte(48 + (x/8+y/8)%2*16)
		if x >= 32 && x < 288 && y >= 16 && y < 16+stage*36 {
			img.Pix[i] = 240
			if y < 40 || (x > 44 && x < 190 && y%16 < 4) {
				img.Pix[i] = 112
			}
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// Opt in to wall-clock trials. P0 gets perfect knowledge of the final JPEG,
// so it never requests a redundant confirmation once the dialog is ready.
func TestMCPWaitComparison(t *testing.T) {
	if os.Getenv("MCP_WAIT_TRIALS") != "1" {
		t.Skip("set MCP_WAIT_TRIALS=1 to measure the two workflows")
	}
	f := newObservationTest(t, nil)
	keyboard := &dialogKeyboard{remoteRouteOutput: f.output}
	f.remote.router = inputrouter.New(keyboard, nil)
	var frames [5][]byte
	for i := range frames {
		frames[i] = dialogJPEG(t, i)
	}
	var scenario string
	capture := captureSnapshot
	captureSnapshot = func(ctx context.Context, req SnapshotRequest) (SnapshotHeader, []byte, error) {
		h, _, err := capture(ctx, req)
		if req.W == 0 {
			return h, nil, err // size probe
		}
		stage := 0
		if !keyboard.release.IsZero() {
			elapsed := time.Since(keyboard.release).Milliseconds()
			switch scenario {
			case "instant":
				stage = 4
			case "delayed":
				if elapsed >= 360 {
					stage = 4
				}
			case "animated":
				if elapsed >= 120 {
					stage = min(4, 1+int((elapsed-120)/180))
				}
			}
		}
		h.Size, h.CaptureID = len(frames[stage]), fmt.Sprintf("session:%d", len(f.requests))
		return h, frames[stage], err
	}
	const region = `"x":400,"y":300,"w":320,"h":180`
	t.Log("trial,scene,mode,calls,jpegBytes,snapshotRequests,elapsedMs,hidReports")
	for trial := 1; trial <= 20; trial++ {
		for _, scenario = range []string{"instant", "delayed", "animated"} {
			for j := 0; j < 2; j++ {
				mode, option := "P0", `"detectChange":true`
				if (trial+j)%2 == 0 {
					mode, option = "P1.5", `"waitFor":"settled"`
				}
				keyboard.release = time.Time{}
				f.output.writes = nil
				before := len(f.requests)
				start := time.Now()
				res := f.call(t, "press_keys", `{"keys":["ControlLeft","KeyO"],"observe":{`+region+","+option+"}}", false)
				calls, size := 1, 0
				for {
					img := res.Content[0].(*mcp.ImageContent)
					size += len(img.Data)
					if bytes.Equal(img.Data, frames[4]) {
						break
					}
					if mode != "P0" || calls >= 4 {
						t.Fatalf("%s %s did not return final frame: %v", mode, scenario, res.StructuredContent)
					}
					time.Sleep(400 * time.Millisecond) // modeled client turnaround
					res = f.call(t, "screenshot", "{"+region+"}", false)
					calls++
				}
				elapsed := time.Since(start).Milliseconds()
				if mode == "P1.5" {
					wait := res.StructuredContent.(map[string]any)["observation"].(map[string]any)["wait"].(map[string]any)
					if wait["status"] != "met" || wait["changed"] != true {
						t.Fatal(wait)
					}
				}
				if len(f.output.writes) != 2 || !bytes.Equal(f.output.writes[0], []byte{1, 0, 18, 0, 0, 0, 0, 0}) || !bytes.Equal(f.output.writes[1], keyUpReport) {
					t.Fatalf("unexpected shortcut: %v", f.output.writes)
				}
				t.Logf("%d,%s,%s,%d,%d,%d,%d,%d", trial, scenario, mode, calls, size, len(f.requests)-before, elapsed, len(f.output.writes))
			}
		}
	}
}
