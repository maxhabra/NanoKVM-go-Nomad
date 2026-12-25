# P1.5 screen waits · local synthetic results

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
MCP_WAIT_TRIALS=1 go test -count=1 -v -run '^TestMCPWaitComparison$' ./service/ai
```

The opt-in test logs one CSV row per trial. Strip the Go test file and line
prefix to compare it with the recorded data.
