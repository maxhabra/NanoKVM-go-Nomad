# P1.5 · 4K comparison and client recovery

Performance comparisons on 2026-12-25 and final Go+ verification on
2026-12-26 for [#23](https://github.com/maxhabra/NanoKVM-go-Nomad/issues/23).
[Original measurements](mcp-screen-wait.md) · [Client guide](mcp-usage.md#wait_for_screen)

## Changes under test

- `be8c13b` introduced MCP v1.3.0. An action captures its baseline before
  sending input. The action waits for a change and, for `settled`, at least
  200 ms of visual stability. A standalone settle can start quiet.
- `60dd6aa` introduced v1.3.1. Compare a fresh JPEG with the validated
  in-call anchor after verifying the source session, dimensions and crop.
  Equal bytes imply equal pixels. Different bytes still require a pixel
  comparison. Stream two RGB scanlines and two rows of 8 × 8 counters in
  the native build. Stop counting when a sliding 2 × 2 group has 24 changed
  pixels (or all pixels for regions smaller than 24). A change requires
  a difference of at least 32 in any RGB channel. Omit alignment padding.
  P0 `detectChange` continues to report the whole requested pixel ratio.
- `4bd163e` keeps v1.3.1. After a positive match, or during validation
  alone, libjpeg skips unnecessary RGB conversion in chunks of at most
  256 scanlines. Read the final line explicitly to avoid libjpeg's
  skip-to-end shortcut. Finish both streams and reject decoder warnings.
  Validate the action baseline before input. Cancellation remains active.
  The device path supports the encoder's single-scan JPEGs.
- `c2f92de` skips the remaining rows of a previously validated, immutable
  anchor once the result is known. The new sample must still pass all
  checks. An unvalidated anchor still requires full validation.
- `0751adc` supplies the Python adapter. Reuse a pinned HTTPS connection,
  renegotiate and list tools on session expiry, and never replay input.
  Only known reads can be retried once. An ambiguous disconnect during a
  wait loses its baseline and is surfaced to the caller. A server update
  alone cannot change client transport behavior.
- [`76f6b3c`](https://github.com/maxhabra/NanoKVM-go-Nomad/commit/76f6b3c4aec38a2e59abb9128c6a8af49f6b4d78)
  completes v1.3.2. Validate samples before returning a JPEG or capture ID.
  Check cancellation at most 64 skipped rows apart. Handle session expiry
  even if the first HTTP 404 arrives on a reconnected read.

## Synthetic gate

Linux ARM64, Go 1.26.5, libjpeg-turbo 2.1.5. Twelve iterations per case on a
3840 × 2160 grayscale pattern with a large change near the top. Times are
per comparison, without capture, transport or a quiet period. Go allocation
counts exclude libjpeg's C memory. A change near the bottom or a differently
encoded but visually similar frame can require scanning most of the image.

| Case | Original ms | First pass ms | Final ms | Final Go bytes/op |
| --- | ---: | ---: | ---: | ---: |
| First identical pair | 43.08 | 10.76 | 3.603 | 226 |
| Identical to validated anchor | 43.08 | 0.021 | 0.017 | 48 |
| Early change, both frames new | 42.48 | 20.86 | 7.467 | 226 |
| Early change, validated anchor | 42.48 | 20.86 | 4.030 | 228 |

The original path used about 49,933,000 Go bytes per comparison. The
original column reruns the two-decode reference in the final benchmark.
The first pass ran separately (eight iterations, identical work for
both early change cases). The final early-change comparison took 82% less
time with two new frames and 91% less with a validated anchor.

Added a separate 4K YCbCr 4:2:0 test for cases requiring a full scan.
Changing only a JPEG comment correctly reported no change in 16.76 ms
versus 36.97 ms. A 16 × 16 change in the bottom-right corner was detected
in 17.08 ms versus 36.78 ms. Both optimized cases used 228 Go bytes/op.
Separate tests verify exact boundaries at channel differences 31/32 and
23/24 changed pixels across four tiles on portable, native and emulated ARMv7.

[120 raw synthetic trials](mcp-screen-wait-optimized-synthetic.csv) use the
[original protocol](mcp-screen-wait.md#how-to-interpret-the-numbers). Alternate
order, 20 trials per scenario and mode, 400 ms modeled turnaround per extra
screenshot. Each trial verified the final JPEG and exactly one shortcut
press and release.

| Scene | P0 median / p95 ms | Settled median / p95 ms | Calls per trial P0 → settled |
| --- | ---: | ---: | ---: |
| Immediate | 214.5 / 223 | 266 / 280 | 1 → 1 |
| Delayed | 622 / 636 | 694 / 720 | 2 → 1 |
| Animated | 1032.5 / 1047 | 1012.5 / 1041 | 3 → 1 |
| Combined | 622 / 1041 | 694 / 1037 | 2 → 1 on average |

First-response readiness rose from 20/60 to 60/60. Calls fell from 120 to
60 and JPEG bytes from 343,080 to 200,760. Internal snapshot requests rose
from 360 to 920 including probes. Predictable UI can favor a tuned delay.

Both full portable race runs covered 36 packages with tests. Reran
AI and router under the race detector with and without the native path,
native vet, targeted ASan and three consecutive targeted runs after the
decoder revision. Detector parity covered 1,024 deterministic comparisons.
ARMv7 QEMU ran parity, validation, 4K, truncation and color tail tests with
the pinned device library. Also checked geometry, crop padding, deadlines,
failed baselines, corrupt observations, cancellation and action recovery.

After setting up the Linux test stub as in the original protocol, add native
libjpeg-turbo development headers and libraries. From `server/` run

```sh
go test -tags nomad_jpeg -race ./service/ai ./router
go vet -tags nomad_jpeg ./service/ai
go test -tags nomad_jpeg -asan -run '^Test(MCPWait|Wait)' ./service/ai
go test -tags nomad_jpeg -count=3 -run '^Test(MCPWait|Wait)' ./service/ai
go test -tags nomad_jpeg -run '^$' -bench 'BenchmarkWait(Color)?4K' -benchtime=12x -benchmem ./service/ai
MCP_WAIT_TRIALS=1 go test -tags nomad_jpeg -count=1 -v -run '^TestMCPWaitComparison$' ./service/ai
(cd ../support/tools/mcp && MCP_BRIDGE_BENCH=1 python3 -B -m unittest -v test_bridge)
```

### Failure tests for #23

[Wait comparisons](../server/service/ai/mcp_wait_comparison_test.go) ·
[Dialog and input tests](../server/service/ai/mcp_wait_test.go) ·
[Deadline tests](../server/service/ai/mcp_wait_failure_test.go) ·
[4K grayscale](../server/service/ai/jpeg_wait_test.go) ·
[4K color](../server/service/ai/jpeg_wait_color_test.go) ·
[Fault injection](../server/service/ai/testdata/jpeg_wait_soak.c) ·
[Bridge tests](../support/tools/mcp/test_bridge.py)

Run `TestMCPWaitDefaultDeadline`, `TestMCPWaitSlow4KDeadline` and
`TestMCPWaitUnverifiedFrame` with and without `-tags nomad_jpeg`. The
virtual clock places a change at 1999, 2000 and 2001 ms. Only the first
qualifies. The real-time test reserves the last 2 ms for a bottom-right
4K change and checks the earlier JPEG, capture ID, timestamp and size.

For a standalone sanitizer run on Linux with libjpeg-turbo development
files, start in `server/service/ai`. GNU linker wrappers inject cancellation
after real scanline reads and skips, without hooks in the production build.
Each round also tests truncation, an invalid marker, recovery with a valid
change and single-image validation.

```sh
out=$(mktemp -d)
gcc -O1 -g -fsanitize=address,undefined -fno-sanitize-recover=all \
  -fno-omit-frame-pointer -I. jpeg_wait.c testdata/jpeg_wait_soak.c \
  -Wl,--wrap=jpeg_read_scanlines,--wrap=jpeg_skip_scanlines -ljpeg -o "$out/soak"
ASAN_OPTIONS=detect_leaks=1:quarantine_size_mb=32 "$out/soak"
```

Local Linux ARM64 results on 2026-12-26

- The sanitizer harness passed 50,000 rounds at 320 × 180 and 256 at
  3840 × 2160 with no reported memory errors, leaks or undefined behavior.
- Both decoder paths passed three wait-suite runs. The six slow 4K waits
  took 2000–2001 ms. The race detector and vet passed for AI, input routing
  and the HTTP router. The native wait suite also passed under Go ASan.
- All 15 bridge tests passed. The stub dropped the response after a
  simulated click, shortcut or paste and expired the session. Each action
  reached dispatch exactly once. The next screenshot or typing-status
  request recovered. A dropped read followed by HTTP 404 also recovered.
- A separate 60-second test process served the built viewer HTML and
  JavaScript over loopback during 6,498 native 4K waits. It recorded 1,625
  matches, 1,625 rejected truncations, 1,624 cancellations and 1,624
  timeouts. All 589 asset responses matched the files. The PID stayed
  constant and sampled RSS peaked at 48 MiB before settling near 30 MiB.

### Go+ hardware verification · 2026-12-26

MCP v1.3.2, ARMv7, 3840 × 2160, Chrome viewer connected and the one-hour
mouse jiggler active. Replaced only the server executable. Verified the
running binary against the local build before and after the test.

- **Decoder failures.** An isolated process on the Go+ passed the same
  50,000 small and 256 4K fault rounds with the pinned ARM JPEG library.
  The live server continued to handle real frames. Sanitizers ran on Linux
  ARM64. Corrupt samples were never injected into the live viewer.
- **Deadlines.** The ARMv7 test executable used simulated HID and a virtual
  clock for changes at 1999, 2000 and 2001 ms. Only 1999 ms matched. A
  real-time slow 4K comparison with 1.98 ms left returned the previous
  validated frame at 2026 ms. On Windows, three no-change shortcuts with
  those budgets timed out in 2002, 2002 and 2016 ms and preserved dispatch.
- **Dialog trials.** In 20 measured Ctrl+O / Escape cycles, all 20 first
  images matched the Open title and controls. 18 met the default settle
  condition and two timed out. Median server wait was 1600 ms and p95 was
  2005 ms. All 20 closures were verified. No action was replayed.
- **Recovery.** A pinned client using the repository bridge recovered the
  first read after restart in 928 ms, excluding downtime. Discarding the
  first read response and expiring the session reproduced disconnect then
  HTTP 404 for screenshot and typing status. Both recovered. Discarding
  action replies before parsing produced one scratch tab, one 10-character
  entry and one undo. A fresh instance of the older installed client also
  passed a 4K wait. Its pre-restart session required reconnection.
- **30-minute soak.** The background client issued 338 waits, including
  56 deliberate disconnects. All 281 returned JPEGs decoded at 4K with
  matching sizes and capture metadata. One overlapping wait reported
  `comparison busy` and returned no image or capture ID. Background calls
  paused during the rest of the dialog block. All 57 HTTPS viewer checks
  passed. Chrome's four original connections stayed open. Viewer frame
  rate was not measured. The server PID stayed constant with zero restarts.
  Five-minute median RSS ranged from 41.9 to 43.3 MiB. Peak RSS was 49.25 MiB.

The [dialog trials](mcp-screen-wait-v132-live.csv) pair each open with
its Escape. The title and button columns report the mean absolute RGB
difference from the verified reference. The [soak log](mcp-screen-wait-v132-soak.csv)
uses seconds from the first request. A disconnect intentionally drops the
response. A blank viewer column means no HTTP page check was scheduled.
The [memory samples](mcp-screen-wait-v132-memory.csv) use the same time
origin. RSS is resident memory for the server process. Reported wait
time excludes network transfer, which is included in client time.

## Transport and restart tests

Eleven loopback tests passed, including pin changes on reconnect, authentication
and server errors, lost input responses, stream framing, missing tools, protocol
mismatch and error redaction. Over 30 pairs, fresh versus reused TLS took
3.106 / 3.390 versus 0.286 / 0.405 ms (median / nearest-rank p95).

[LAN timings](mcp-screen-wait-transport.csv) used the same adapter and
initialized session on `4bd163e`. Alternate the order within each pair.
Disconnect the TLS socket before each fresh call. Count actual new
connections, 60 for fresh calls and zero for reused calls. These savings
apply to warm calls. Keep them separate from the server comparison below.

| Request | Pairs | Fresh median / p95 ms | Reused median / p95 ms | Median saved |
| --- | ---: | ---: | ---: | ---: |
| Ping | 30 | 292.89 / 415.38 | 17.05 / 30.16 | 275.84 ms |
| 640 × 176 screenshot | 15 | 438.9 / 682.8 | 160.0 / 212.8 | 278.9 ms |
| 3840 × 2160 screenshot | 15 | 561.3 / 900.8 | 302.7 / 337.4 | 258.6 ms |

Kept the same Python client alive across each of three server replacements.
Once HTTPS and service checks passed, the first crop took 953, 733 and 835 ms.
These times exclude downtime. Each trace showed a rejected read, initialize,
initialized notification, discovery of the same 21 tools and one successful
read with a new session. Also expired individual test sessions using DELETE.
A screenshot and a standalone wait recovered. An empty typing request stopped
after the rejection and the handshake. A follow-up screenshot succeeded.
An early harness assertion incorrectly treated the read-only wait as input.
After correcting the assertion we repeated all three expiry checks.

## Live 4K comparison

[Per-trial results](mcp-screen-wait-optimized-live.csv). Go+ ARMv7, stable
3840 × 2160 Windows input, Canadian French layout, web viewer, jiggler
and Memory Fabric enabled. Only the server executable changed. Used the
same pinned Python bridge in all four blocks, including the v1.3.0 control.
The order was chronological. Differences in load and desktop activity are
possible. Screenshot-only numbers are controls, with no changes to the encoder.

For each cycle, take a full screenshot and a 640 × 176 crop, then run
`wait_for_screen` with `waitFor:"settled"` for both. Verify blank Notepad
before each Ctrl+O. Alternate full and cropped action order each cycle.
Press Ctrl+O once using `observe.waitFor:"settled"`. Check the Open and
Cancel controls at (1180, 932) against a previously verified reference
(mean absolute RGB difference ≤2.3). Full frames also require the dialog
title at (50, 40), 620 × 132, difference below 2.5. Dismiss with Escape
and verify closure. This checks the visible controls. It cannot establish
that all background file enumeration has finished.

The default post-input budget is 2,000 ms. Pre-input capture and validation,
dispatch and transmission are extra. JPEG quality stays at 85. Report
median / nearest-rank p95 in ms for every first call, including timeouts.
At fewer than 20 samples p95 is the maximum. `ms` includes the LAN and
MCP response parsing. `elapsed` measures the server wait. `first` checks the
dialog image independently of wait status. `totalms` adds local image
checks and any follow-up after a modeled 400 ms client pause. Setup,
focus checks, reference acquisition and Escape are excluded. Bytes refer
to JPEG payloads before base64. Each action request is counted on the
client. Physical USB reports were instrumented only in simulation.

| Server | Cycles | 4K still met | 4K still ms | 4K Ctrl+O met | 4K Ctrl+O ms | Crop Ctrl+O met | Crop Ctrl+O ms |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| `be8c13b` | 5 | 0/5 | 2311 / 2397 | 0/5 | 2535 / 2675 | 5/5 | 1185 / 1258 |
| `60dd6aa` | 10 | 10/10 | 1224 / 1712 | 3/10 | 2561 / 2861 | 10/10 | 1160 / 1296 |
| `4bd163e` | 15 | 15/15 | 965 / 1454 | 14/15 | 1838 / 2544 | 15/15 | 1155 / 1292 |
| `c2f92de` | 20 | 20/20 | 635 / 1078 | 19/20 | 1905 / 2445 | 20/20 | 1137 / 1329 |

All 100 Ctrl+O responses matched the controls without a follow-up, including
timeouts. The final 4K timeout returned a changed frame after six samples
and 2,009 ms on the server (2,598 ms end to end). The specific cause
was not isolated. All 50 cropped still waits settled. Compared with v1.3.0,
median response time fell 72.5% for full still, 24.9% for full Ctrl+O
and 4.0% for cropped Ctrl+O. The old full waits all timed out, so the
percentages compare time to response, not time to successful settlement.
The last two builds had similar live timing despite the microbenchmark
gain. The small samples do not establish a difference between those builds.
Crop Ctrl+O p95 rose 71 ms versus baseline. Prefer a known region for
both latency and isolation from unrelated activity.

| Final build, 20 each | Client median / p95 ms | Server wait median / p95 ms | Median JPEG bytes |
| --- | ---: | ---: | ---: |
| Screenshot, full | 290 / 344 | — | 345,928 |
| Screenshot, crop | 165 / 194 | — | 2,387 |
| Still, full | 635 / 1078 | 448 / 937 | 346,440 |
| Still, crop | 447 / 508 | 423 / 472 | 2,387 |
| Ctrl+O, full | 1905 / 2445 | 1410 / 1942 | 477,717 |
| Ctrl+O, crop | 1137 / 1329 | 918 / 1085 | 14,358 |

### Reliability checks on the final server

[Additional hardware results](mcp-screen-wait-checks.csv). Empty fields mean
the tool returned no such property. Rejections and expected timeouts are
deliberate controls.

- **More time for full-screen drawing.** In a separate block with
  `timeoutMs:3000`, 12/12 full Ctrl+O calls settled with matching controls.
  Median / p95 was 1970 / 2658 ms end to end and 1514 / 2110 ms on
  the server. The default remains 2000 ms. Use a known crop first. A
  three-second override gives busy full screens more margin without
  delaying an early success.
- **Motion.** All 18 controls passed on a 320 × 180 crop. Three entries
  delayed by 600 ms registered. Three movements outside the crop and
  three static change waits timed out unchanged. Three already-still
  waits settled. Three sustained pointer movements prevented settlement
  for the 800 ms budget and all three subsequent waits settled.
- **Deadlines.** Full still waits with 1, 100 and 200 ms budgets reported
  timeout after 1, 102 and 200 ms respectively. Only the last returned
  an image. Conflicting wait options and a partial region were rejected.
- **Input.** Three test characters appeared once, with a settled status
  crop in 765 ms. A new session reported completed typing and three
  characters. Undo restored the zero count. The focus check caught a
  suggestion popup and stopped before clicking. After dismissal and a
  fresh capture, a capture-relative click returned the settled File menu
  in 1268 ms. Closed the menu and checked the blank editor. A capture ID
  from another session was rejected.
- **Restart and environment.** The actual stdio entry point and a fresh
  instance of the older adapter each initialized, listed 21 tools, took a
  crop and completed a wait. The already-running older adapter still
  returned HTTP 404 for an expired session. Reconnect that client. Automatic
  recovery requires the new adapter. Each server switch checked the
  previous and new hashes, preserved a rollback copy and verified the
  served web page, settings, USB and service state. After testing, the
  running image matched the installed build, automatic restart count was
  zero, RSS was 38,684 KiB and high-water RSS was 46,952 KiB. These are
  process readings, not a per-comparison memory benchmark. No measurement
  of viewer frame rate, long-term reliability or concurrent user load was made.

### Client installation check

The installed Python bridge matched the repository copy. Its packaged
launcher found all 21 tools with Memory Fabric enabled, returned a 4K
screenshot and completed a 4K wait. Discovery and three consecutive crops
used one TLS connection. After a discarded response and expiry of the
test session, the next read recovered through a new handshake and tool
discovery. See the [bridge setup](mcp-usage.md#optional-python-stdio-bridge).
