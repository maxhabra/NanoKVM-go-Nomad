package ai

import (
	"bytes"
	"image"
	"testing"
)

// Compare full color frames where byte equality fails and the detector
// must scan almost every row. A JPEG comment changes no decoded pixels.
func waitColor4K(b testing.TB) (a, same, late []byte) {
	src := image.NewYCbCr(image.Rect(0, 0, 3840, 2160), image.YCbCrSubsampleRatio420)
	for i := range src.Y {
		src.Y[i] = byte(64 + 96*((i/3840/48+i%3840/64)%2))
	}
	for i := range src.Cb {
		src.Cb[i], src.Cr[i] = 96, 144
	}
	a = waitJPEG(b, src)
	same = bytes.Join([][]byte{a[:2], {0xff, 0xfe, 0, 3, 'x'}, a[2:]}, nil)
	for y := 2144; y < 2160; y++ {
		for x := 3824; x < 3840; x++ {
			src.Y[src.YOffset(x, y)] = 240
		}
	}
	return a, same, waitJPEG(b, src)
}

func BenchmarkWaitColor4K(b *testing.B) {
	a, same, late := waitColor4K(b)
	frame := testFrame(3840, 2160)
	for _, tc := range []struct {
		name    string
		data    []byte
		wait    bool
		changed bool
	}{
		{"original_same_pixels", same, false, false},
		{"wait_same_pixels", same, true, false},
		{"original_bottom_right", late, false, true},
		{"wait_bottom_right", late, true, true},
	} {
		b.Run(tc.name, func(b *testing.B) {
			base := screenBaseline{frame: frame, jpeg: a, validated: true}
			b.ReportAllocs()
			for b.Loop() {
				d := base.compare(b.Context(), frame, tc.data, ScreenshotParams{}, tc.wait)
				if d.Error != "" || d.Detected != tc.changed {
					b.Fatal(d)
				}
			}
		})
	}
}

// A 6 x 4 patch straddles both boundaries of the first four 8 x 8
// cells. Removing one pixel drops the count below the threshold.
func TestWaitThresholds(t *testing.T) {
	frame := testFrame(32, 32)
	for _, tc := range []struct {
		level, pixels int
		want          bool
	}{
		{31, 32 * 32, false},
		{32, 32 * 32, true},
		{255, 23, false},
		{255, 24, true},
	} {
		src := image.NewGray(image.Rect(0, 0, 32, 32))
		base := screenBaseline{frame: frame, jpeg: waitJPEG(t, src)}
		for i := 0; i < tc.pixels; i++ {
			pos := i
			if tc.pixels <= 24 {
				pos = src.PixOffset(5+i%6, 6+i/6)
			}
			src.Pix[pos] = byte(tc.level)
		}
		data := waitJPEG(t, src)
		for _, wait := range []bool{false, true} {
			d := base.compare(t.Context(), frame, data, ScreenshotParams{}, wait)
			if d.Error != "" || d.Detected != tc.want {
				t.Fatalf("level %d pixels %d wait %v: %+v", tc.level, tc.pixels, wait, d)
			}
		}
	}
}
