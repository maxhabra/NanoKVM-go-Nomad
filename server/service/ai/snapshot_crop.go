package ai

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
)

const snapshotRetEncoderConfig = -15

// Limit full frame decoding to one request on the memory-constrained Go+.
var cropSlot = make(chan struct{}, 1)

// The Go+ can reject a valid 4K subregion when setting the hardware crop.
// The size probe already captured the whole frame at the requested quality
// after input. Return only its cropped pixels, with that frame's identity.
func (plan snapshotPlan) cropProbe(ctx context.Context) (SnapshotHeader, []byte, error) {
	failed := SnapshotHeader{RetCode: snapshotRetEncoderConfig}
	if ctx.Err() != nil {
		return snapshotContextFailure(ctx.Err())
	}
	select {
	case cropSlot <- struct{}{}:
		defer func() { <-cropSlot }()
	default:
		return SnapshotHeader{RetCode: -16}, nil, errSnapshotClientBusy
	}

	header := plan.probe
	if err := checkJPEG(plan.probeJPEG, header.Width, header.Height); err != nil {
		return failed, nil, err
	}
	r := plan.captureRect
	if r == nil || r.Left < 0 || r.Top < 0 || r.Left >= header.Width || r.Top >= header.Height {
		return SnapshotHeader{RetCode: snapshotRetROIOutOfBounds}, nil, fmt.Errorf("crop outside captured frame")
	}
	rect := image.Rect(r.Left, r.Top, r.Left+min(r.Width, header.Width-r.Left), r.Top+min(r.Height, header.Height-r.Top))
	out, err := cropJPEG(ctx, plan.probeJPEG, rect, buildSocketSnapshotRequest(plan.request).Quality)
	if err != nil {
		return failed, nil, fmt.Errorf("crop JPEG: %w", err)
	}
	if ctx.Err() != nil {
		return snapshotContextFailure(ctx.Err())
	}
	header.Width, header.Height, header.Size = rect.Dx(), rect.Dy(), len(out)
	return header, out, nil
}

// Stop decoding promptly if the observation budget expires.
type cropReader struct {
	ctx context.Context
	src *bytes.Reader
}

func (r *cropReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.src.Read(b)
}

func checkJPEG(data []byte, w, h int) error {
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width != w || cfg.Height != h || w <= 0 || h <= 0 || int64(w)*int64(h) > 4096*2160 {
		return fmt.Errorf("unexpected snapshot JPEG geometry")
	}
	return nil
}
