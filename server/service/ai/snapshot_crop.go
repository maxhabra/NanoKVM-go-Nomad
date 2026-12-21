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
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(plan.probeJPEG))
	if err != nil || cfg.Width != header.Width || cfg.Height != header.Height ||
		int64(cfg.Width)*int64(cfg.Height) > 4096*2160 {
		return failed, nil, fmt.Errorf("unexpected full-frame JPEG for crop")
	}
	r := plan.captureRect
	if r == nil || r.Left < 0 || r.Top < 0 || r.Left >= cfg.Width || r.Top >= cfg.Height {
		return SnapshotHeader{RetCode: snapshotRetROIOutOfBounds}, nil, fmt.Errorf("crop outside captured frame")
	}
	rect := image.Rect(r.Left, r.Top, r.Left+min(r.Width, cfg.Width-r.Left), r.Top+min(r.Height, cfg.Height-r.Top))
	frame, err := jpeg.Decode(&cropReader{ctx, bytes.NewReader(plan.probeJPEG)})
	if err != nil {
		return failed, nil, fmt.Errorf("decode screenshot crop: %w", err)
	}
	src, ok := frame.(interface {
		SubImage(image.Rectangle) image.Image
	})
	if !ok {
		return failed, nil, fmt.Errorf("unsupported screenshot format")
	}
	var out bytes.Buffer
	quality := buildSocketSnapshotRequest(plan.request).Quality
	if err := jpeg.Encode(&out, src.SubImage(rect), &jpeg.Options{Quality: quality}); err != nil {
		return failed, nil, fmt.Errorf("encode screenshot crop: %w", err)
	}
	if ctx.Err() != nil {
		return snapshotContextFailure(ctx.Err())
	}
	header.Width, header.Height, header.Size = rect.Dx(), rect.Dy(), out.Len()
	return header, out.Bytes(), nil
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
