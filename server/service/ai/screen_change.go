package ai

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"time"
)

type ScreenChange struct {
	Detected          bool    `json:"detected"`
	ChangedPixelRatio float64 `json:"changedPixelRatio"`
	Error             string  `json:"error,omitempty"`
	geometryChanged   bool
}

type screenBaseline struct {
	frame     ScreenshotResult
	jpeg      []byte
	validated bool // Both geometry and complete JPEG decode checked in this call.
}

func (o *ObservationParams) needsBaseline() bool {
	return o != nil && (o.DetectChange || o.WaitFor != "")
}

// Retain only the compressed baseline for this call. Neither capture runs
// under the HID dispatch lock. Long typing time doesn't consume either budget.
func beforeInput(ctx context.Context, limiter *toolRateLimiter, o *ObservationParams) (*screenBaseline, error) {
	if !o.needsBaseline() {
		return nil, nil
	}
	if err := checkRate(limiter, "screenshot"); err != nil {
		return nil, fmt.Errorf("baseline: %w. No input was sent", err)
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(o.timeoutMS())*time.Millisecond)
	defer cancel()
	input := o.ScreenshotParams
	input.TimeoutMS = new(o.timeoutMS())
	frame, data := takeScreenshot(ctx, input)
	if !frame.OK || ctx.Err() != nil {
		return nil, fmt.Errorf("cannot capture baseline: %s. No input was sent", frame.Message)
	}
	if o.WaitFor != "" {
		if err := validateWaitFrame(ctx, frame, data); err != nil {
			return nil, fmt.Errorf("invalid baseline: %w. No input was sent", err)
		}
	}
	return &screenBaseline{frame: frame, jpeg: data, validated: o.WaitFor != ""}, nil
}

// The first sample may be the only frame available on timeout. Validate it
// within the original budget, including the entropy stream after the header.
func validateWaitFrame(ctx context.Context, frame ScreenshotResult, data []byte) error {
	select {
	case cropSlot <- struct{}{}:
		defer func() { <-cropSlot }()
	default:
		return fmt.Errorf("comparison busy")
	}
	rect := image.Rect(0, 0, frame.Width, frame.Height)
	_, err := waitDifference(ctx, data, data, frame.Width, frame.Height, rect, true, false)
	if err != nil {
		return err
	}
	// A timer callback may not have run yet when the decoder returns.
	if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
		return context.DeadlineExceeded
	}
	return ctx.Err()
}

func (b *screenBaseline) compare(ctx context.Context, after ScreenshotResult, data []byte, requested ScreenshotParams, waitOnly bool) *ScreenChange {
	a := b.frame
	if a.Capture == nil || after.Capture == nil || a.Content == nil || after.Content == nil ||
		a.SessionID != after.SessionID || a.SourceWidth != after.SourceWidth || a.SourceHeight != after.SourceHeight ||
		a.Width != after.Width || a.Height != after.Height || *a.Capture != *after.Capture || *a.Content != *after.Content {
		return &ScreenChange{Error: "geometry or capture session changed", geometryChanged: true}
	}
	// Exclude pixels added for minimum size or alignment.
	region := image.Rect(0, 0, a.Width, a.Height)
	if requested.W > 0 {
		x, y := requested.X+a.Content.Left-a.Capture.Left, requested.Y+a.Content.Top-a.Capture.Top
		region = region.Intersect(image.Rect(x, y, x+requested.W, y+requested.H))
	}
	if region.Empty() {
		return &ScreenChange{Error: "empty comparison region"}
	}
	if err := ctx.Err(); err != nil {
		return &ScreenChange{Error: err.Error()}
	}
	// A different encoding can still represent the same pixels. Only skip
	// work for an exact match to a successfully decoded, call-local anchor.
	equal := bytes.Equal(b.jpeg, data)
	if equal && b.validated {
		return &ScreenChange{}
	}
	select {
	case cropSlot <- struct{}{}:
		defer func() { <-cropSlot }()
	default:
		return &ScreenChange{Error: "comparison busy"}
	}
	if waitOnly {
		detected, err := waitDifference(ctx, b.jpeg, data, a.Width, a.Height, region, equal, b.validated)
		if err != nil {
			return &ScreenChange{Error: err.Error()}
		}
		b.validated = true
		return &ScreenChange{Detected: detected}
	}
	// detectChange promises a ratio over the entire requested rectangle.
	left, err := decodeRGB(ctx, b.jpeg, a.Width, a.Height)
	if err != nil {
		return &ScreenChange{Error: "invalid baseline JPEG"}
	}
	if equal {
		return &ScreenChange{}
	}
	right, err := decodeRGB(ctx, data, a.Width, a.Height)
	if err != nil {
		return &ScreenChange{Error: "invalid observation JPEG"}
	}
	return compareRGB(ctx, left, right, a.Width, region)
}

// Count high-contrast changes in 8x8 tiles. A sliding 2x2 group avoids
// splitting small controls at tile boundaries and ignores sparse JPEG noise.
func compareRGB(ctx context.Context, a, b []byte, width int, region image.Rectangle) *ScreenChange {
	cols := (region.Dx() + 7) / 8
	cells := make([]uint8, cols*((region.Dy()+7)/8))
	hits := 0
	for y := region.Min.Y; y < region.Max.Y; y++ {
		if ctx.Err() != nil {
			return &ScreenChange{Error: ctx.Err().Error()}
		}
		row := ((y - region.Min.Y) / 8) * cols
		for x := region.Min.X; x < region.Max.X; x++ {
			i := (y*width + x) * 3
			if colorDiff(a[i], b[i]) || colorDiff(a[i+1], b[i+1]) || colorDiff(a[i+2], b[i+2]) {
				hits++
				cells[row+(x-region.Min.X)/8]++
			}
		}
	}
	result := &ScreenChange{ChangedPixelRatio: float64(hits) / float64(region.Dx()*region.Dy())}
	for i, v := range cells {
		n := int(v)
		if i%cols > 0 {
			n += int(cells[i-1])
		}
		if i >= cols {
			n += int(cells[i-cols])
			if i%cols > 0 {
				n += int(cells[i-cols-1])
			}
		}
		if n >= min(24, region.Dx()*region.Dy()) {
			result.Detected = true
			break
		}
	}
	return result
}

func colorDiff(a, b byte) bool { return int(a)-int(b) >= 32 || int(b)-int(a) >= 32 }
