package ai

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"math/rand/v2"
	"testing"
	"time"
)

func waitJPEG(t testing.TB, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// Shared baseline and changed frame for decoder, timeout and SDK tests.
func dialogJPEG(t *testing.T, open bool) []byte {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, 320, 180))
	for i := range img.Pix {
		x, y := i%320, i/320
		img.Pix[i] = byte(48 + (x/8+y/8)%2*16)
		if open && x >= 32 && x < 288 && y >= 16 && y < 160 {
			img.Pix[i] = 240
		}
	}
	return waitJPEG(t, img)
}

func testFrame(w, h int) ScreenshotResult {
	rect := &ScreenshotContentRect{Width: w, Height: h}
	return ScreenshotResult{OK: true, SessionID: "vin", Width: w, Height: h, SourceWidth: w, SourceHeight: h, Content: rect, Capture: rect}
}

// Compare the optimized boolean result against the complete RGB count,
// including partial tiles, nonzero crop offsets and tiny rectangles.
func TestWaitDetectorParity(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 11))
	for i := 0; i < 256; i++ {
		w, h := 32+rng.IntN(100), 32+rng.IntN(100)
		src := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
		for j := range src.Y {
			src.Y[j] = 100
		}
		for j := range src.Cb {
			src.Cb[j], src.Cr[j] = 128, 128
		}
		a := waitJPEG(t, src)
		x, y := rng.IntN(w), rng.IntN(h)
		for v := y; v < min(y+1+i%16, h); v++ {
			for u := x; u < min(x+1+i%13, w); u++ {
				if i%3 == 0 {
					src.Cr[src.COffset(u, v)] = 225
				} else {
					src.Y[src.YOffset(u, v)] = byte(110 + i%130)
				}
			}
		}
		b := waitJPEG(t, src)
		frame := testFrame(w, h)
		base := screenBaseline{frame: frame, jpeg: a}
		left, err := decodeRGB(t.Context(), a, w, h)
		if err != nil {
			t.Fatal(err)
		}
		right, err := decodeRGB(t.Context(), b, w, h)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range []ScreenshotParams{{}, {X: x, Y: y, W: 1, H: 1}, {X: rng.IntN(12), Y: rng.IntN(12), W: w / 2, H: h / 2}, {X: 3, Y: 7, W: w, H: h}} {
			region := image.Rect(0, 0, w, h)
			if r.W > 0 {
				region = region.Intersect(image.Rect(r.X, r.Y, r.X+r.W, r.Y+r.H))
			}
			ref := compareRGB(t.Context(), left, right, w, region)
			ratio := base.compare(t.Context(), frame, b, r, false)
			got := base.compare(t.Context(), frame, b, r, true)
			if ref.Error != "" || *ratio != *ref || got.Error != "" || ref.Detected != got.Detected {
				t.Fatalf("case %d region %+v: reference=%+v ratio=%+v wait=%+v", i, r, ref, ratio, got)
			}
		}
	}
}

func TestWaitJPEGValidation(t *testing.T) {
	good, changed := dialogJPEG(t, false), dialogJPEG(t, true)
	frame := testFrame(320, 180)
	base := screenBaseline{frame: frame, jpeg: good}
	test := func(a *screenBaseline, b []byte) *ScreenChange {
		return a.compare(t.Context(), frame, b, ScreenshotParams{}, true)
	}
	if d := test(&base, good); d.Error != "" || d.Detected || !base.validated {
		t.Fatal(d)
	}
	if d := test(&base, changed); d.Error != "" || !d.Detected {
		t.Fatal(d)
	}
	// Even after a large early change, the decoder must reject a bad tail.
	for _, bad := range [][]byte{nil, changed[:50], changed[:len(changed)-60], good[:len(good)-60]} {
		invalid := screenBaseline{frame: frame, jpeg: bad}
		if test(&base, bad).Error == "" || test(&invalid, bad).Error == "" || invalid.validated {
			t.Fatal("corrupt JPEG accepted")
		}
	}
	frame.SessionID = "new"
	if test(&base, good).Error == "" {
		t.Fatal("equal bytes bypassed geometry check")
	}
	frame.SessionID = "vin"
	frame.Capture = &ScreenshotContentRect{Left: 3, Width: 320, Height: 180}
	if test(&base, good).Error == "" {
		t.Fatal("equal bytes bypassed crop check")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if base.compare(ctx, base.frame, good, ScreenshotParams{}, true).Error == "" {
		t.Fatal("cancelled match")
	}
}

func TestTruncatedBaselineBlocksDispatch(t *testing.T) {
	good := dialogJPEG(t, false)
	bad := good[:len(good)-60]
	if err := checkJPEG(bad, 320, 180); err != nil {
		t.Fatal("fixture must have a valid header")
	}
	for _, observe := range []string{`{"waitFor":"settled"}`, `{"detectChange":true}`} {
		t.Run(observe, func(t *testing.T) {
			f := newObservationTest(t, nil)
			captures := 0
			captureSnapshot = func(context.Context, SnapshotRequest) (SnapshotHeader, []byte, error) {
				captures++
				if captures == 1 {
					return waitSample(bad, 1) // Declared length matches the corrupt payload.
				}
				return waitSample(good, 2)
			}
			f.call(t, "press_keys", `{"keys":["KeyO"],"observe":`+observe+`}`, true)
			if len(f.output.writes) != 0 || captures != 1 {
				t.Fatalf("corrupt baseline: writes=%v captures=%d", f.output.writes, captures)
			}
		})
	}
}

func wait4K(t testing.TB) ([]byte, []byte) {
	src := image.NewGray(image.Rect(0, 0, 3840, 2160))
	for i := range src.Pix {
		src.Pix[i] = byte(42 + ((i/3840/25+i%3840/40)%2)*100)
	}
	a := waitJPEG(t, src)
	for y := 90; y < 1200; y++ {
		for x := 70; x < 1750; x++ {
			src.Pix[y*3840+x] = 228
		}
	}
	return a, waitJPEG(t, src)
}

func TestWait4K(t *testing.T) {
	a, b := wait4K(t)
	frame := testFrame(3840, 2160)
	t.Run("truncated tail", func(t *testing.T) { checkTruncated4K(t, frame, a, b) })
	base := screenBaseline{frame: frame, jpeg: a}
	if d := base.compare(t.Context(), frame, b, ScreenshotParams{}, true); d.Error != "" || !d.Detected {
		t.Fatal(d)
	}
	if d := base.compare(t.Context(), frame, b, ScreenshotParams{X: 3000, Y: 1900, W: 200, H: 100}, true); d.Error != "" || d.Detected {
		t.Fatal(d)
	}
	if d := base.compare(t.Context(), frame, a, ScreenshotParams{}, true); d.Error != "" || d.Detected {
		t.Fatal(d)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
	defer cancel()
	if d := base.compare(ctx, frame, b, ScreenshotParams{}, true); d.Error == "" || ctx.Err() == nil {
		t.Fatal("deadline ignored")
	}
}

func BenchmarkWait4K(b *testing.B) {
	a, changed := wait4K(b)
	benchmark4K(b, a, bytes.Clone(a), changed, "equal", "change")
}

func benchmark4K(b *testing.B, a, same, changed []byte, equalName, changeName string) {
	frame := testFrame(3840, 2160)
	for _, tc := range []struct {
		name                      string
		data                      []byte
		wait, detected, validated bool
	}{
		{"ratio_" + equalName, same, false, false, true},
		{"wait_" + equalName, same, true, false, true},
		{"ratio_" + changeName, changed, false, true, true},
		{"wait_" + changeName, changed, true, true, true},
		{"first_" + equalName, same, true, false, false},
		{"first_" + changeName, changed, true, true, false},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				base := screenBaseline{frame: frame, jpeg: a, validated: tc.validated}
				d := base.compare(b.Context(), frame, tc.data, ScreenshotParams{}, tc.wait)
				if d.Error != "" || d.Detected != tc.detected {
					b.Fatal(d)
				}
			}
		})
	}
}

func checkTruncated4K(t *testing.T, frame ScreenshotResult, a, changed []byte) {
	t.Helper()
	for _, cut := range []int{1, 1024, len(changed) / 2, len(changed) * 3 / 4} {
		bad := changed[:len(changed)-cut]
		for _, left := range [][]byte{a, bad} {
			base := screenBaseline{frame: frame, jpeg: left}
			d := base.compare(t.Context(), frame, bad, ScreenshotParams{}, true)
			if d.Error == "" || base.validated {
				t.Fatalf("accepted incomplete frame missing %d bytes", cut)
			}
		}
	}
}

// Exercise the RGB upsampler's context rows across skip boundaries.
func TestWaitColorTail(t *testing.T) {
	for _, h := range []int{255, 256, 257, 511, 512, 513, 1080} {
		src := image.NewYCbCr(image.Rect(0, 0, 321, h), image.YCbCrSubsampleRatio420)
		a := waitJPEG(t, src)
		for i := range src.Y {
			src.Y[i] = byte(i)
		}
		b := waitJPEG(t, src)
		frame := testFrame(321, h)
		for _, left := range [][]byte{a, b} {
			for _, cut := range []int{0, 60, len(b) / 2} {
				base := screenBaseline{frame: frame, jpeg: left}
				if cut != 0 && bytes.Equal(left, b) {
					base.jpeg = b[:len(b)-cut]
				}
				d := base.compare(t.Context(), frame, b[:len(b)-cut], ScreenshotParams{}, true)
				if cut == 0 {
					if d.Error != "" || d.Detected == bytes.Equal(left, b) || !base.validated {
						t.Fatalf("height %d: %+v", h, d)
					}
				} else if d.Error == "" || base.validated {
					t.Fatalf("height %d: accepted truncated data", h)
				}
			}
		}
	}
}

// Exercise both decoder slots, including failures after an early change
// and partial initialization of the second decoder. Every failure must
// leave the slot available for the next valid comparison.
func TestWaitEveryTruncation(t *testing.T) {
	if !acceleratedJPEG {
		t.Skip("native decoder cleanup")
	}
	a, b := dialogJPEG(t, false), dialogJPEG(t, true)
	frame := testFrame(320, 180)
	base := screenBaseline{frame: frame, jpeg: a, validated: true}
	for n := 1; n < len(b); n++ {
		bad := screenBaseline{frame: frame, jpeg: b[:n]}
		for _, pair := range []struct {
			left  *screenBaseline
			right []byte
		}{{&base, bad.jpeg}, {&bad, a}, {&bad, bad.jpeg}} {
			d := pair.left.compare(t.Context(), frame, pair.right, ScreenshotParams{}, true)
			if d.Detected || d.Error == "" || bad.validated {
				t.Fatalf("accepted %d of %d bytes", n, len(b))
			}
		}
		if d := base.compare(t.Context(), frame, b, ScreenshotParams{}, true); !d.Detected || d.Error != "" {
			t.Fatalf("failed recovery after %d bytes: %+v", n, d)
		}
	}
}

func TestRatio4K(t *testing.T) {
	if !acceleratedJPEG {
		t.Skip("native streaming ratio")
	}
	a, same, late := waitColor4K(t)
	frame := testFrame(3840, 2160)
	base := screenBaseline{frame: frame, jpeg: a, validated: true}
	for _, tc := range []struct {
		data []byte
		hits int
	}{{same, 0}, {late, 16 * 16}} {
		d := base.compare(t.Context(), frame, tc.data, ScreenshotParams{}, false)
		if d.Error != "" || d.Detected != (tc.hits > 0) || d.ChangedPixelRatio != float64(tc.hits)/(3840*2160) {
			t.Fatal(d)
		}
	}

	// An early match must not stop the count in later columns or rows.
	a, b := wait4K(t)
	base.jpeg = a
	d := base.compare(t.Context(), frame, b, ScreenshotParams{}, false)
	if d.Error != "" || !d.Detected || d.ChangedPixelRatio != float64(1680*1110)/(3840*2160) {
		t.Fatal(d)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
	defer cancel()
	if d := base.compare(ctx, frame, b, ScreenshotParams{}, false); *d != (ScreenChange{Error: context.DeadlineExceeded.Error()}) {
		t.Fatalf("deadline: %+v", d)
	}
}

func TestRatioTails(t *testing.T) {
	a, b := dialogJPEG(t, false), dialogJPEG(t, true)
	frame := testFrame(320, 180)
	// Both entropy streams must be complete even below a small ROI.
	crop := ScreenshotParams{X: 3, Y: 5, W: 19, H: 11}
	for _, tc := range []struct {
		left, right []byte
		want        string
	}{
		{a[:len(a)-60], b, "invalid baseline JPEG"},
		{a, b[:len(b)-60], "invalid observation JPEG"},
		{a[:50], a[:50], "invalid baseline JPEG"},
		{a, nil, "invalid observation JPEG"},
	} {
		base := screenBaseline{frame: frame, jpeg: tc.left}
		if d := base.compare(t.Context(), frame, tc.right, crop, false); *d != (ScreenChange{Error: tc.want}) {
			t.Fatalf("want %q, got %+v", tc.want, d)
		}
	}
}
