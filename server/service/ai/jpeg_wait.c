//go:build nomad_jpeg && cgo

#include "jpeg_wait.h"
#include <setjmp.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <jpeglib.h>

struct wait_error {
    struct jpeg_error_mgr base;
    jmp_buf *escape;
    int failed;
};

struct wait_decoder {
    struct jpeg_decompress_struct input;
    struct wait_error error;
    JSAMPROW row;
};

static void fail_wait(j_common_ptr c) {
    struct wait_error *error = (struct wait_error *)c->err;
    error->failed = 1;
    longjmp(*error->escape, 1);
}

static int begin_wait(struct wait_decoder *d, jmp_buf *escape,
                      unsigned char *data, size_t size, int w, int h) {
    struct jpeg_decompress_struct *in = &d->input;
    d->error.escape = escape;
    in->err = jpeg_std_error(&d->error.base);
    in->err->error_exit = fail_wait;
    // Treat truncated entropy data as failure even after a positive match.
    in->err->output_message = fail_wait;
    jpeg_create_decompress(in);
    jpeg_mem_src(in, data, size);
    if (jpeg_read_header(in, TRUE) != JPEG_HEADER_OK ||
        in->image_width != (unsigned)w || in->image_height != (unsigned)h ||
        jpeg_has_multiple_scans(in)) return 0;
    in->out_color_space = JCS_RGB;
    if (!jpeg_start_decompress(in) || in->output_components != 3) return 0;
    d->row = (*in->mem->alloc_sarray)((j_common_ptr)in, JPOOL_IMAGE, 3*w, 1)[0];
    return 1;
}

// Match compareRGB's sliding 2x2 group of 8x8 tiles. The tile origin is
// the requested region, not JPEG alignment padding. Only two rows are live.
static int scan_wait(struct wait_decoder d[2], unsigned char *a, size_t na,
                     unsigned char *b, size_t nb, int w, int h,
                     int x, int y, int rw, int rh, int anchor_validated,
                     uint32_t *hits, uint32_t *cancelled) {
    jmp_buf escape;
    if (setjmp(escape)) return d[1].error.failed ? -2 : -1;
    if (!begin_wait(&d[0], &escape, a, na, w, h)) return -1;
    if (b && !begin_wait(&d[1], &escape, b, nb, w, h)) return -2;

    int cols = (rw + 7) / 8;
    int threshold = rw*rh < 24 ? rw*rh : 24;
    // Let libjpeg own all storage across errors and cancellation.
    unsigned char *tiles = (*d[0].input.mem->alloc_small)((j_common_ptr)&d[0].input, JPOOL_IMAGE, 2*cols);
    memset(tiles, 0, 2*cols);
    int changed = 0;
    for (int row = 0; b && (hits || !changed) && row < y+rh; ++row) {
        if ((row % 16) == 0 && __atomic_load_n(cancelled, __ATOMIC_RELAXED)) return -1;
        for (int j = 0; j < 2; ++j) {
            if (jpeg_read_scanlines(&d[j].input, &d[j].row, 1) != 1) return -(j+1);
        }
        if (row < y) continue;
        int dy = row-y;
        unsigned char *current = tiles + ((dy/8)%2)*cols;
        unsigned char *above = tiles + (1-(dy/8)%2)*cols;
        if (dy%8 == 0) memset(current, 0, cols);
        unsigned char *l = d[0].row + 3*x, *r = d[1].row + 3*x;
        if (memcmp(l, r, 3*rw) != 0) {
            for (int i = 0; i < rw; ++i, l+=3, r+=3) {
                if (abs(l[0]-r[0]) >= 32 || abs(l[1]-r[1]) >= 32 ||
                    abs(l[2]-r[2]) >= 32) current[i/8]++;
            }
        }
        if (dy%8 == 7 || dy+1 == rh) {
            int previous = 0;
            for (int i = 0; i < cols; ++i) {
                // Count each tile once, including the partial last row.
                if (hits) *hits += current[i];
                int count = current[i] + above[i];
                if (count + previous >= threshold) {
                    changed = 1;
                    if (!hits) break;
                }
                previous = count;
            }
        }
    }
    // A validated anchor is immutable within this wait. Once we stop
    // counting, only the new sample still needs its tail checked. The
    // outer scope destroys the partially read decoder too.
    int first = (b && anchor_validated && !hits) ? 1 : 0;
    for (int j = first; j < (b ? 2 : 1); ++j) {
        // We still need to validate the entropy data in every remaining
        // MCU. Skipping to the very end can bypass that work in libjpeg.
        // Leave the last scanline for a real read, even for equality.
        struct jpeg_decompress_struct *in = &d[j].input;
        while (in->output_scanline + 1 < in->output_height) {
            if (__atomic_load_n(cancelled, __ATOMIC_RELAXED)) return -1;
            JDIMENSION n = in->output_height - in->output_scanline - 1;
            // Bound cancellation latency on a slow 4K decoder. Keep the
            // batch aligned to complete 4:2:0 MCU rows.
            if (n > 64) n = 64;
            if (jpeg_skip_scanlines(in, n) != n) return -(j+1);
        }
        if (__atomic_load_n(cancelled, __ATOMIC_RELAXED)) return -1;
        if (in->output_scanline < in->output_height &&
            jpeg_read_scanlines(in, &d[j].row, 1) != 1) return -(j+1);
        if (!jpeg_finish_decompress(in) || d[j].error.base.num_warnings) return -(j+1);
    }
    return changed;
}

int wait_jpeg_diff(unsigned char *a, size_t na, unsigned char *b, size_t nb,
                   int w, int h, int x, int y, int rw, int rh, int anchor_validated,
                   uint32_t *hits, uint32_t *cancelled) {
    if (!a || !na || (b && !nb) || !cancelled ||
        __atomic_load_n(cancelled, __ATOMIC_RELAXED)) return -1;
    if (w <= 0 || h <= 0 || (int64_t)w*h > 4096*2160 || x < 0 || y < 0 ||
        rw <= 0 || rh <= 0 || x > w-rw || y > h-rh) return -1;
    // The decoder state must outlive the frame containing setjmp, and
    // libjpeg must never jump across the Go/C boundary.
    struct wait_decoder d[2] = {0};
    if (hits) *hits = 0;
    int result = scan_wait(d, a, na, b, nb, w, h, x, y, rw, rh, anchor_validated, hits, cancelled);
    for (int i = 0; i < 2; ++i) {
        if (d[i].input.mem) jpeg_destroy_decompress(&d[i].input);
    }
    return result;
}
