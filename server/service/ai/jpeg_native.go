//go:build nomad_jpeg && cgo

package ai

/*
#cgo LDFLAGS: -ljpeg -lm
#include "jpeg_wait.h"
#include <stdlib.h>
#include <stdio.h>
#include <setjmp.h>
#include <jpeglib.h>

// Keep all setjmp state in C. Decoder failures must never exit the server.
struct job {
    struct jpeg_error_mgr err;
    jmp_buf escape;
    struct jpeg_decompress_struct in;
    struct jpeg_compress_struct out;
    unsigned char *encoded;
    unsigned long size;
};
static void failed(j_common_ptr c) {
    struct job *j = (struct job*)c->err;
    longjmp(j->escape, 1);
}

static int process(struct job *j, unsigned char *data, unsigned long len,
    unsigned int x, unsigned int y, unsigned int w, unsigned int h,
    int quality, unsigned char *rgb) {
    struct jpeg_decompress_struct *in = &j->in;
    struct jpeg_compress_struct *out = &j->out;
    in->err = jpeg_std_error(&j->err);
    j->err.error_exit = failed;
    if (setjmp(j->escape)) return 0;
    jpeg_create_decompress(in);
    jpeg_mem_src(in, data, len);
    jpeg_read_header(in, TRUE);
    if (in->image_width<x+w || in->image_height<y+h ||
                (unsigned long long)in->image_width*in->image_height>4096*2160) return 0;
    in->out_color_space = JCS_RGB;
    jpeg_start_decompress(in);
    unsigned int left = x, span = w;
    jpeg_crop_scanline(in, &left, &span);
    if (left>x || left+span<x+w || in->output_width!=span || in->output_components!=3) return 0;
    if (jpeg_skip_scanlines(in, y)!=y) return 0;
    JSAMPARRAY buf = (*in->mem->alloc_sarray)((j_common_ptr)in, JPOOL_IMAGE, 3*span, 1);
    if (!rgb) {
        out->err = &j->err;
        jpeg_create_compress(out);
        jpeg_mem_dest(out, &j->encoded, &j->size);
        out->image_width = w;
        out->image_height = h;
        out->input_components = 3;
        out->in_color_space = JCS_RGB;
        jpeg_set_defaults(out);
        jpeg_set_quality(out, quality, TRUE);
        jpeg_start_compress(out, TRUE);
    }
    for (unsigned int i = 0;i<h;i++) {
        JSAMPROW row = rgb ? rgb+i*3*w : buf[0];
        if (jpeg_read_scanlines(in, &row, 1)!=1) return 0;
        if (!rgb) {
            row+=3*(x-left);
            if (jpeg_write_scanlines(out, &row, 1)!=1) return 0;
        }
    }
    if (!rgb) jpeg_finish_compress(out);
    return j->err.num_warnings==0;
}
static unsigned char *runJPEG(unsigned char *data, unsigned long len, int x, int y, int w, int h, int quality, unsigned char *rgb, unsigned long *size) {
    struct job j = {0};
    int ok = process(&j, data, len, x, y, w, h, quality, rgb);
    jpeg_destroy_decompress(&j.in);
    jpeg_destroy_compress(&j.out);
    if (!ok) {
        free(j.encoded);
        return NULL;
    }
    *size = j.size;
    return rgb ? rgb : j.encoded;
}
*/
import "C"
import (
	"context"
	"fmt"
	"image"
	"sync/atomic"
	"unsafe"
)

const acceleratedJPEG = true

func decodeRGB(ctx context.Context, data []byte, w, h int) ([]byte, error) {
	if err := checkJPEG(data, w, h); err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	buf := make([]byte, w*h*3)
	var n C.ulong
	if C.runJPEG((*C.uchar)(&data[0]), C.ulong(len(data)), 0, 0, C.int(w), C.int(h), 0, (*C.uchar)(&buf[0]), &n) == nil {
		return nil, fmt.Errorf("JPEG decode failed")
	}
	return buf, ctx.Err()
}

func cropJPEG(ctx context.Context, data []byte, r image.Rectangle, quality int) ([]byte, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var n C.ulong
	p := C.runJPEG((*C.uchar)(&data[0]), C.ulong(len(data)), C.int(r.Min.X), C.int(r.Min.Y), C.int(r.Dx()), C.int(r.Dy()), C.int(quality), nil, &n)
	if p == nil {
		return nil, fmt.Errorf("JPEG region decode failed")
	}
	defer C.free(unsafe.Pointer(p))
	if n == 0 || n > snapshotJPEGMaxBytes {
		return nil, fmt.Errorf("invalid JPEG region size")
	}
	return C.GoBytes(unsafe.Pointer(p), C.int(n)), nil
}

func waitDifference(ctx context.Context, a, b []byte, w, h int, region image.Rectangle, equal, anchorValidated bool) (bool, error) {
	return streamDifference(ctx, a, b, w, h, region, equal, anchorValidated, nil)
}

func ratioDifference(ctx context.Context, a, b []byte, w, h int, region image.Rectangle, equal bool) *ScreenChange {
	var hits C.uint32_t
	// Ratios require a full count and validation of both JPEG tails.
	detected, err := streamDifference(ctx, a, b, w, h, region, equal, false, &hits)
	if err != nil {
		return &ScreenChange{Error: err.Error()}
	}
	return &ScreenChange{Detected: detected, ChangedPixelRatio: float64(hits) / float64(region.Dx()*region.Dy())}
}

func streamDifference(ctx context.Context, a, b []byte, w, h int, region image.Rectangle, equal, anchorValidated bool, hits *C.uint32_t) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if len(a) == 0 || len(b) == 0 {
		if hits != nil {
			if len(a) == 0 {
				return false, fmt.Errorf("invalid baseline JPEG")
			}
			return false, fmt.Errorf("invalid observation JPEG")
		}
		return false, fmt.Errorf("empty comparison JPEG")
	}
	if equal {
		b = nil // Validate the first identical pair once.
	}
	// C checks this flag between groups of scanlines. Neither decoder
	// retains any Go memory after the synchronous call.
	var validated C.int
	if anchorValidated {
		validated = 1
	}
	var cancelled uint32
	stop := context.AfterFunc(ctx, func() { atomic.StoreUint32(&cancelled, 1) })
	defer stop()
	result := C.wait_jpeg_diff((*C.uchar)(unsafe.Pointer(unsafe.SliceData(a))), C.size_t(len(a)),
		(*C.uchar)(unsafe.Pointer(unsafe.SliceData(b))), C.size_t(len(b)), C.int(w), C.int(h),
		C.int(region.Min.X), C.int(region.Min.Y), C.int(region.Dx()), C.int(region.Dy()),
		validated, hits, (*C.uint32_t)(unsafe.Pointer(&cancelled)))
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if result < 0 {
		if hits != nil {
			if result == -2 {
				return false, fmt.Errorf("invalid observation JPEG")
			}
			return false, fmt.Errorf("invalid baseline JPEG")
		}
		return false, fmt.Errorf("invalid or unsupported comparison JPEG")
	}
	return result == 1, nil
}
