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
