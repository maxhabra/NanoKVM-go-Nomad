package ai

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestObservedCropEncoderRejection(t *testing.T) {
	f := newObservationTest(t, nil)
	// Only the lower right corner is white. A full frame or an incorrectly
	// translated crop would include black pixels.
	src := image.NewGray(image.Rect(0, 0, 240, 160))
	for y := 112; y < 160; y++ {
		for x := 176; x < 240; x++ {
			src.SetGray(x, y, color.Gray{Y: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, src, nil); err != nil {
		t.Fatal(err)
	}
	calls := 0
	captureSnapshot = func(ctx context.Context, req SnapshotRequest) (SnapshotHeader, []byte, error) {
		calls++
		if req.Quality != 91 {
			t.Errorf("capture quality %d", req.Quality)
		}
		if req.W == 0 {
			header := successfulSnapshotHeader(buf.Len())
			header.Width, header.Height = 240, 160
			return header, buf.Bytes(), nil
		}
		return SnapshotHeader{RetCode: -15, Message: "IVPS config failed"}, nil, nil
	}
	result := f.call(t, "type_text", `{"text":"x","delayMs":1,"observe":{"delayMs":0,"x":176,"y":112,"w":64,"h":48,"quality":91}}`, false)
	if len(f.output.writes) != 2 || calls != 2 || len(result.Content) != 1 {
		t.Fatalf("writes %v, calls %d, result %+v", f.output.writes, calls, result)
	}
	im, ok := result.Content[0].(*mcp.ImageContent)
	if !ok {
		t.Fatalf("expected JPEG: %+v", result)
	}
	got, err := jpeg.Decode(bytes.NewReader(im.Data))
	if err != nil || got.Bounds() != image.Rect(0, 0, 64, 48) {
		t.Fatalf("unexpected crop size or decode error: %v", err)
	}
	for _, p := range []image.Point{{0, 0}, {63, 47}} {
		if c, _, _, _ := got.At(p.X, p.Y).RGBA(); c < 60000 {
			t.Errorf("wrong crop at %v", p)
		}
	}
	obs := result.StructuredContent.(map[string]any)["observation"].(map[string]any)
	rect := obs["capture"].(map[string]any)
	if obs["captureId"] != "session:7" || obs["size"] != float64(len(im.Data)) || rect["left"] != float64(176) || rect["top"] != float64(112) || obs["sourceWidth"] != float64(240) {
		t.Errorf("incorrect crop metadata: %v", obs)
	}
}

func TestCropProbeRejectsInvalidJPEG(t *testing.T) {
	plan := snapshotPlan{probe: successfulSnapshotHeader(3), probeJPEG: []byte("bad")}
	header, data, err := plan.cropProbe(t.Context())
	if err == nil || header.OK || len(data) != 0 {
		t.Fatalf("unexpected result: %+v, %v", header, err)
	}
}
