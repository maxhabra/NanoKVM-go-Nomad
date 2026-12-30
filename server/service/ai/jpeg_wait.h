#pragma once
#include <stddef.h>
#include <stdint.h>

// Pass NULL for the second image to validate one copy of two equal JPEGs.
// Non-NULL hits requests a full pixel count and validation of both tails.
// Return 0/1 for unchanged/changed, -1 for bad input or cancellation,
// or -2 for a failure decoding the second JPEG.
int wait_jpeg_diff(unsigned char *a, size_t na, unsigned char *b, size_t nb,
                   int w, int h, int x, int y, int rw, int rh, int anchor_validated,
                   uint32_t *hits, uint32_t *cancelled);
