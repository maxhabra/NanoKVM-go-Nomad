//go:build !nomad_jpeg

package ai

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
)

const acceleratedJPEG = false

func decodeRGB(ctx context.Context, data []byte, w, h int) ([]byte, error) {
	if err := checkJPEG(data, w, h); err != nil {
		return nil, err
	}
	src, err := jpeg.Decode(&cropReader{ctx, bytes.NewReader(data)})
	if err != nil {
		return nil, err
	}
	out := make([]byte, w*h*3)
	for y := 0; y < h; y++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		for x := 0; x < w; x++ {
			r, g, b, _ := src.At(x, y).RGBA()
			i := (y*w + x) * 3
			out[i], out[i+1], out[i+2] = byte(r>>8), byte(g>>8), byte(b>>8)
		}
	}
	return out, nil
}

func cropJPEG(ctx context.Context, data []byte, rect image.Rectangle, quality int) ([]byte, error) {
	frame, err := jpeg.Decode(&cropReader{ctx, bytes.NewReader(data)})
	if err != nil {
		return nil, err
	}
	src, ok := frame.(interface {
		SubImage(image.Rectangle) image.Image
	})
	if !ok {
		return nil, fmt.Errorf("unsupported screenshot format")
	}
	var out bytes.Buffer
	err = jpeg.Encode(&out, src.SubImage(rect), &jpeg.Options{Quality: quality})
	return out.Bytes(), err
}

// The device uses the streaming libjpeg implementation. Keep the portable
// decoder as a reference for platforms without the native build tag.
func waitDifference(ctx context.Context, a, b []byte, w, h int, region image.Rectangle, equal, _ bool) (bool, error) {
	left, err := decodeRGB(ctx, a, w, h)
	if err != nil || equal {
		return false, err
	}
	right, err := decodeRGB(ctx, b, w, h)
	if err != nil {
		return false, err
	}
	diff := compareRGB(ctx, left, right, w, region)
	return diff.Detected, ctx.Err()
}

func ratioDifference(ctx context.Context, a, b []byte, w, h int, region image.Rectangle, equal bool) *ScreenChange {
	left, err := decodeRGB(ctx, a, w, h)
	if err != nil {
		return &ScreenChange{Error: "invalid baseline JPEG"}
	}
	if equal {
		return &ScreenChange{}
	}
	right, err := decodeRGB(ctx, b, w, h)
	if err != nil {
		return &ScreenChange{Error: "invalid observation JPEG"}
	}
	return compareRGB(ctx, left, right, w, region)
}
