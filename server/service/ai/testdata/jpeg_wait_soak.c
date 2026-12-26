// Standalone Linux sanitizer test. See docs/mcp-screen-wait-optimized.md.
// Linker wrappers cancel at deterministic points inside the real decoder.
#include <assert.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <jpeglib.h>
#include "jpeg_wait.h"

static uint32_t cancelled;
static int cancel_read, cancel_skip;

JDIMENSION __real_jpeg_read_scanlines(j_decompress_ptr, JSAMPARRAY, JDIMENSION);
JDIMENSION __wrap_jpeg_read_scanlines(j_decompress_ptr in, JSAMPARRAY rows, JDIMENSION n) {
    JDIMENSION got = __real_jpeg_read_scanlines(in, rows, n);
    if (cancel_read && --cancel_read == 0) cancelled = 1;
    return got;
}

JDIMENSION __real_jpeg_skip_scanlines(j_decompress_ptr, JDIMENSION);
JDIMENSION __wrap_jpeg_skip_scanlines(j_decompress_ptr in, JDIMENSION n) {
    JDIMENSION got = __real_jpeg_skip_scanlines(in, n);
    if (cancel_skip && --cancel_skip == 0) cancelled = 1;
    return got;
}

struct sample {
    unsigned char *data;
    unsigned long size;
};

static struct sample encode(int w, int h, int changed) {
    struct jpeg_compress_struct out = {0};
    struct jpeg_error_mgr err;
    struct sample s = {0};
    out.err = jpeg_std_error(&err);
    jpeg_create_compress(&out);
    jpeg_mem_dest(&out, &s.data, &s.size);
    out.image_width = w;
    out.image_height = h;
    out.input_components = 3;
    out.in_color_space = JCS_RGB;
    jpeg_set_defaults(&out);
    jpeg_start_compress(&out, TRUE);
    JSAMPROW row = malloc(3*w);
    assert(row);
    while (out.next_scanline < out.image_height) {
        for (int x = 0; x < 3*w; x++) row[x] = (x/96 + out.next_scanline/16)*31;
        if (changed && out.next_scanline < 32) memset(row, 240, 96);
        jpeg_write_scanlines(&out, &row, 1);
    }
    free(row);
    jpeg_finish_compress(&out);
    jpeg_destroy_compress(&out);
    return s;
}

static void soak(int w, int h, int rounds) {
    struct sample a = encode(w, h, 0), b = encode(w, h, 1);
    for (int i = 0; i < rounds; i++) {
        int validated = i % 2;
        size_t cut = 1 + (i * 7919UL) % (b.size - 1);
        assert(wait_jpeg_diff(a.data, a.size, b.data, cut, w,h,0,0,w,h,validated,&cancelled) == -1);

        // Break the SOI or replace the EOI with an illegal second SOI.
        size_t pos = i % 4 < 2 ? 1 : b.size - 1;
        b.data[pos] ^= 1;
        assert(wait_jpeg_diff(a.data, a.size, b.data, b.size, w,h,0,0,w,h,validated,&cancelled) == -1);
        b.data[pos] ^= 1;

        // Cancel during comparison or while validating the tail after a match.
        cancel_read = i % 4 < 2 ? 5 : 0;
        cancel_skip = cancel_read ? 0 : 2;
        assert(wait_jpeg_diff(a.data, a.size, b.data, b.size, w,h,0,0,w,h,validated,&cancelled) == -1);
        assert(cancelled);
        cancelled = 0;
        assert(wait_jpeg_diff(a.data, a.size, b.data, b.size, w,h,0,0,w,h,validated,&cancelled) == 1);
        assert(wait_jpeg_diff(a.data, a.size, NULL, 0, w,h,0,0,w,h,0,&cancelled) == 0);
    }
    free(b.data);
    free(a.data);
    printf("%dx%d: %d rounds passed\n", w, h, rounds);
}

int main(void) {
    soak(320, 180, 50000);
    soak(3840, 2160, 256);
}
