# P1.5 screen waits · local synthetic results

See the [v1.3.1 retest](mcp-screen-wait-optimized.md) for the optimized path.

On 2026-12-25, [issue #23](https://github.com/maxhabra/NanoKVM-go-Nomad/issues/23)
was tested on `nomad/build-3` at `0439852` plus the local MCP v1.3.0 changes.
The tested Git tree for `server/` is `1007286f2f73954c46fd7cc527a263457742d166`.
[Usage and recovery](mcp-usage.md#wait_for_screen) · [Raw trials](mcp-screen-wait.csv)

## What changed for the client

With `observe.waitFor="settled"`, **60 of 60** Ctrl+O calls returned the
finished dialog on the first response, up from **20 of 60** with the default
P0 observation delay. The P0 client reached the same final image after
follow-up screenshots. Both workflows sent exactly one Ctrl+O press and
one release per trial. Neither sent text, so character mismatches do not apply.

| Across 60 trials per workflow | P0 with follow-ups | P1.5 settled | Difference |
| --- | ---: | ---: | ---: |
| MCP calls | 120 | 60 | 50% fewer |
| Follow-up screenshots | 60 | 0 | 60 avoided |
| JPEG bytes returned | 343,080 | 200,760 | 41.5% fewer |
| Median time to final image | 605.5 ms | 662 ms | 56.5 ms slower |
| p95 time to final image | 1,010 ms | 970 ms | 40 ms faster |
| Internal snapshot requests | 360 | 920 | 2.56× as many |
| Duplicate shortcuts | 0 | 0 | Unchanged |

| Scenario, 20 trials each | Calls per trial, P0 → P1.5 | JPEG bytes per trial, P0 → P1.5 | Median ms, P0 → P1.5 | p95 ms, P0 → P1.5 |
| --- | ---: | ---: | ---: | ---: |
| Immediate | 1 → 1 | 3,346 → 3,346 | 205.5 → 255.5 | 207 → 258 |
| Delayed | 2 → 1 | 5,084 → 3,346 | 605.5 → 662 | 608 → 670 |
| Animated | 3 → 1 | 8,724 → 3,346 | 1,008.5 → 966 | 1,011 → 974 |

The 200 ms quiet period costs time when the first image is already right.
Keep a single observation for predictable screens. Choose `change` when the
first visible response is enough. Use `settled` when the UI may still be
drawing. A visual pause alone cannot identify a dialog or verify success.

## How to interpret the numbers

- Both workflows used the same local Go 1.26.5 Linux ARM64 VM, MCP SDK
  Streamable HTTP client and candidate server. P0 uses the existing
  `observe.detectChange` path with its 150 ms default. P1.5 uses
  `observe.waitFor="settled"`. The comparison isolates these options.
- The synthetic keyboard starts the scene clock at release after the default
  50 ms hold. The immediate dialog appears at release, the delayed one at
  360 ms. Animation adds four sections at 120, 300, 480 and 660 ms.
  Each trial checks the actual HID bytes and final JPEG. Trial order
  alternates between P0 first and P1.5 first.
- The P0 client recognizes the exact final JPEG and requests another
  `screenshot` only if needed. **Each follow-up has a simulated 400 ms
  client turnaround**. Faster clients can favor P0 and slower clients can
  favor waiting on the server. MCP times are wall-clock measurements from
  action request through receipt of the final image, including this delay.
  The median averages the middle two samples. p95 uses nearest rank.
- Both paths request a 320 × 180 crop at (400, 300) on a simulated
  1920 × 1080 source. Each sample uses a mocked size probe and a crop
  request with a pre-encoded quality-85 grayscale JPEG. The SDK, comparison,
  wait timers and report generation run locally. JPEG bytes exclude base64,
  HTTP and metadata. The HTTP fixture disables the production rate limiter.
  Separate tests exercise the limiter and deadline together.
- These are synthetic results. Hardware capture and encoding time, Go+ CPU
  load, actual network delays and model decisions remain unmeasured.
  In particular, extra internal requests could cost more on the device.

## Controls and reproduction

The deterministic tests cover immediate and delayed changes, animation
restarting the quiet period, continuous movement, unchanged pixels and motion
only in crop padding. The last three time out at 550 ms with exactly two
keyboard reports. Tests also cover standalone stability, same-session
clicks using the returned frame, cancellation, a failed baseline, a source
restart, capture failure after input, and typing retries with a saved ID.

The full Go race run passed for 36 packages with tests. After tightening the
deadline checks, the wait tests passed three times, the AI and router race
tests passed again, and `go vet ./...` and the ARMv7 server build passed.
The table uses the final repeat of the timing run.

Run from `server/` in a clean Linux test checkout with Go and a C++ compiler.
Use a temporary library directory to keep the test stub out of the device build.

```sh
stub=$(mktemp -d)
c++ -shared -fPIC -DKVMIMPL_ALLOW_INIT -Iinclude dl_lib/kvmimpl.cpp -o "$stub/libkvm.so"
export CGO_LDFLAGS="-L$stub" LD_LIBRARY_PATH="$stub"
go test -count=3 -run '^TestMCPWait' ./service/ai
go test -race -count=1 ./...
go vet ./...
```

The [original timing harness](https://github.com/maxhabra/NanoKVM-go-Nomad/blob/ffd3528c9fb140f6daf2d1b3c5aad2807bf513bc/server/service/ai/mcp_wait_comparison_test.go)
produced the historical CSV. The regular suite uses a virtual clock to check
the final frame, shortcut reports and elapsed time for each dialog sequence.

## Go+ live results · 2026-12-25

The Go+ ran `be8c13b` (MCP v1.3.0) with Memory Fabric enabled, a 3840 × 2160
Windows desktop and a Canadian French keyboard layout. The client used an
authenticated Streamable HTTP connection over the LAN. Only the server
executable changed. The running executable matched the ARMv7 build before
and after testing. [Live measurements](mcp-screen-wait-live.csv)

### Ctrl+O in Windows Notepad

Each trial started from a verified blank Notepad tab. One Ctrl+O opened the
dialog. We compared its 640 × 176 lower-right region at (1180, 932) to a
verified image of the Open and Cancel controls. An average absolute RGB
difference below 2.3 levels per channel counted as a match. A matching
crop establishes that these controls were visible. Other parts of the
dialog could still be loading.

| Observation | Ready on first call | First call median / p95 | Calls to ready | Median to ready | Total JPEG bytes |
| --- | ---: | ---: | ---: | ---: | ---: |
| P0 `detectChange`, default 150 ms | 0/10 | 542 / 589 ms | 20 | 1,161 ms | 167,450 |
| P1.5 `change` | 3/10 | 710 / 867 ms | 17 | 1,260 ms | 207,449 |
| P1.5 `settled` | 10/10 | 1,208 / 1,296 ms | 10 | 1,217 ms | 143,580 |
| P0 `detectChange`, tuned 500 ms | 10/10 | 907 / 979 ms | 10 | 914 ms | 143,580 |

The first three modes rotated across the same ten trials per mode. The 500 ms
check ran separately after observing the dialog timing. All used the same
server, quality 85 and two-second observation budget. Each incomplete first
response triggered a 400 ms client pause and one fresh crop. This pause
models client turnaround. Measured first-call time includes network transfer
and MCP response parsing. Time to ready also includes local image checks and
any follow-up. Focus checks, closing the dialog and verifying its dismissal
are excluded. Nearest-rank p95 here is the slowest of ten trials.

Compared with 150 ms, `settled` halved calls and saved 14.3% of JPEG bytes.
Median time to ready increased by 55 ms. A tuned fixed delay was fastest
for this repeatable task. The advantage of `settled` is that the client
doesn't have to know that delay in advance. All ten `change` waits detected
a difference, including seven intermediate images.

### Full-screen limit

**The two-second default was insufficient for full 4K settlement.**
All four Ctrl+O trials returned a fresh frame with visible dialog controls
and `changed:true`, but `status:"timed_out"` after two samples. The first
trial was inspected visually. The next three used the crop check above.
Each trial issued the shortcut once. No retry or duplicate dialog was
observed. The hardware run did not instrument individual USB reports.

With `timeoutMs:6000`, all three full-screen trials met the condition in
three samples. End-to-end times were 3.66, 4.31 and 4.94 seconds. Both
sets of full-screen trials transferred about 478 KB per image, compared
with 14.4 KB for the settled crop. Prefer a known crop. For an unknown
dialog location, allow a larger wait and a client deadline that also covers
the baseline, dispatch and response transfer.

### Other checks

- All 12 standalone controls passed on a 320 × 180 region. Three delayed
  pointer entries were detected. Three outside movements and three static
  scenes timed out with no change as expected. Three already-still scenes
  settled in a median 473 ms. The pointer moved 600 ms after starting
  each motion trial.
- A capture-relative File menu click returned the settled menu in 1.07 s.
  Three test characters appeared exactly once. Typing with a wait took
  784 ms. Undo restored the original zero-character count and the menu
  was dismissed.
- A fresh MCP session listed 21 tools including the read-only wait.
  Existing session IDs expired on server restart. Refresh the connection
  and rediscover tools if a client receives HTTP 404.
