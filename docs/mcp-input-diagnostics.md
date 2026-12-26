# P1.6 input diagnostics and text preflight

[Issue #23](https://github.com/maxhabra/NanoKVM-go-Nomad/issues/23) · [Usage](mcp-usage.md#preflight_text) · [Comparison test](../server/service/ai/mcp_input_benchmark_test.go)

MCP v1.4.0 was tested on 2026-12-26 using the P1.6 changes applied to
`nomad/build-3` base `a7dcfa4` (MCP v1.3.2).
The tested Go source manifest has SHA-256
`710896e1924097c95a78e9d4c1da50157bd1c0a3e4653d64ef21cd43ebce7bc8`.
The Go+ test below used this source with the native JPEG build tag.

Go vet passed and all 36 packages with tests passed under the race detector.
The focused planner, router, MCP and reconnect checks passed ten consecutive
runs under the Go race detector. The focused checks and discovery also passed
on emulated Linux ARMv7 with the native JPEG build tag. All 15 Python bridge
tests passed, including preservation of Unicode arguments on read recovery.

## Synthetic results

Go 1.26.5 on Linux ARM64 in Lima. The same Go SDK client called a Streamable
HTTP handler in process with a simulated HID writer and a saved `fr-CA`
layout. No network, Memory Fabric, video, screen resolution or host editor
was involved. The per-tool rate limiter was disabled to measure processing.
Each sample used one tool call and zero image bytes. The table excludes one
warm-up per row and uses nearest-rank median and p95.

| Read on P1.6 | Calls | Median (ms) | p95 (ms) | HID reports |
| --- | ---: | ---: | ---: | ---: |
| Input status | 500 | 0.137 | 0.550 | 0 |
| Preview `Montréal, Québec` | 500 | 0.082 | 0.338 | 0 |
| Preview `C’est déjà l’été…` | 500 | 0.111 | 0.427 | 0 |
| Preview `C’est déjà l’été… 🙂` | 500 | 0.113 | 0.411 | 0 |
| Preview 1,024 copies of `é` | 500 | 0.159 | 0.486 | 0 |
| Preview 1,024 ellipses expanding to 3,072 periods | 500 | 0.251 | 0.679 | 0 |

Preflight is optional. Routine typing costs one call. Preview followed by
typing costs two. Stopping at a rejected preview costs one read.

| Typing case | Revision | Calls | Median (ms) | p95 (ms) | HID reports per call |
| --- | --- | ---: | ---: | ---: | ---: |
| Native | Original `35010cb` | 50 | 66.54 | 79.01 | 33 |
| Native | Build 3 `a7dcfa4` | 50 | 63.25 | 80.44 | 32 |
| Native | P1.6 | 50 | 64.84 | 77.87 | 32 |
| Compatible | Build 3 `a7dcfa4` | 50 | 84.58 | 98.85 | 40 |
| Compatible | P1.6 | 50 | 79.69 | 93.74 | 40 |
| Rejected | Original `35010cb` | 100 | 0.171 | 0.862 | 0 |
| Rejected | Build 3 `a7dcfa4` | 100 | 0.156 | 0.704 | 0 |
| Rejected | P1.6 | 100 | 0.164 | 0.609 | 0 |

The three cases use the three short messages above, in order. Typing used
1 ms per report to bound the test. The production default remains 30 ms.
The original lacks compatible punctuation and sends one extra neutral release
on success. On P1.6 the native median rose 1.60 ms versus Build 3 and p95
fell 2.57 ms. These sequential runs include timer scheduling and do not
establish a throughput change. A separate 1,024-character dispatch of `é`
produced 2,049, 2,048 and 2,048 reports respectively.

Every measured key-down and key-up matched the strict encoding of the
expected text, including `C'est déjà l'été...` after three substitutions.
There were zero duplicate keystrokes and zero report mismatches. The three
intentional changes are visible in the preview. These measurements check
simulated dispatch. The separate hardware run below checks rendered text.

## Reliability and reproduction

- The MCP parity matrix covers 48 cases across English US, Canadian French
  and Canadian Multilingual Standard in both punctuation modes. It checks
  native accents, dead keys, CRLF, tabs, expansions and mixed rejections.
  Planner tests also iterate every registered layout.
- The two reads completed while a keyboard write was blocked. They preserved
  progress during disconnect, cancellation and same-ID retries. A changed
  setting took effect on a new paste. Overlength errors omitted the submitted
  text. Fresh clients exercised both initialization and tool-list examples.
- Router tests injected a failed keyboard dispatch, malformed input and a
  dropped motion report, then ran concurrent browser and virtual keyboard
  input. The failure stayed attributable to the keyboard until a later
  release failed. The bridge tests covered read recovery and action non-replay.

From the repository root in the configured Linux build environment, keep the
EDID fixtures under `debhelper` alongside `server`. Use the same local libkvm
test stub as the [screen wait tests](mcp-screen-wait.md).

```sh
find server -name '*.go' -type f | LC_ALL=C sort | xargs sha256sum | sha256sum
(cd server && go vet ./... && go test -race ./...)
(cd server && go test -race -count=10 -run 'Test(MCPPreflightAndDispatch|MCPInput|TypingReconnect|InputDiagnostics|PreviewMatchesWholePlan)' ./keyboardlayout ./service/inputrouter ./service/ai)
(cd server && MCP_INPUT_TRIALS=1 go test -count=1 -v -run '^TestMCPInputComparison$' ./service/ai)
(cd support/tools/mcp && MCP_BRIDGE_BENCH=1 python3 -B -m unittest -q test_bridge)
```

For historical comparisons, copy only the comparison test into each isolated
revision. On `35010cb`, set `MCP_ORIGINAL=1` and supply the missing test
constructor in a separate `_test.go` file in package `ai`. It calls
`hid.SetInputRouterSink(inputrouter.New(output, nil))` with the
`*remoteRouteOutput` argument and returns `NewRemote()`. Run that test
alone so the process exits with its fake sink.

## Go+ results on 2026-12-26

The same pinned HTTPS MCP client, 3840 × 2160 Windows Notepad field, Canadian
French layout, 30 ms report delay and enabled Memory Fabric were used for
both builds. The Chrome viewer was open and Mouse Jiggler was enabled.
Only the Go server was replaced. The original `35010cb` comparison above
was synthetic. The direct hardware comparison starts with the installed
Build 3 MCP v1.3.2.

| ARMv7 server | SHA-256 of running executable |
| --- | --- |
| v1.3.2 | `dcda8c2e7bfdb4846df1f7e74b8b9034551b3e2f15d9a4da83446938718d3d34` |
| v1.4.0 | `1d0985afa97f8cc729e0049158e835a1b97a7b07a568a489702527e8ce0149c3` |

A fresh connection discovered both read-only tools in the initialization
guidance and tool list. The device reported a single absolute pointer, keyboard
on hidg0 and absolute mouse on hidg2. During the following 150 reads the
Notepad field stayed unchanged. All 120 previews reported zero HID writes.
Times cover each complete HTTPS tool call on a reused connection. Hardware
tables use the median and nearest-rank p95. No diagnostic returned an image.

| Live read | Calls | Median (ms) | p95 (ms) |
| --- | ---: | ---: | ---: |
| `input_status` | 30 | 25.91 | 59.13 |
| Preview `C'est déjà l'été...` | 30 | 20.46 | 39.35 |
| Preview `C’est déjà l’été…` | 30 | 26.68 | 55.30 |
| Preview `C’est déjà l’été… 🙂` | 30 | 23.62 | 48.21 |
| Preview 1,024 copies of `é` | 30 | 31.10 | 63.70 |

Each build alternated six native and six compatible pastes into the same
scratch field using a new operation ID each time. Each paste was followed
by a separate 550 × 72 JPEG at quality 95. On each build, 12 typing calls and 12
verification calls returned a total of 92,748 image bytes.
Selection, session setup and extra diagnostic checks are excluded.

| Live typing | v1.3.2 median / p95 (ms) | v1.4.0 median / p95 (ms) |
| --- | ---: | ---: |
| Native | 1,422.72 / 1,450.43 | 1,422.18 / 1,462.18 |
| Three substitutions | 1,427.53 / 1,484.80 | 1,417.32 / 1,464.82 |

In these small groups p95 is the slowest sample. All 24 crops matched the
visually checked 19-character reference, including accents and straight
punctuation. Zero pixels differed by more than 48 grayscale levels. No
duplicates or unexpected visible character differences were observed.
This checks the rendered field without reading the Windows clipboard.

Six paced mixed-message rejections per build left the field untouched.
A preliminary v1.3.2 burst hit the 20 ms per-tool rate limit on its second
call. The comparison used 50 ms spacing. On P1.6, both tools rejected 1,025
code points without echoing the input. After a compatible preview, disabling
fallback made a new paste reject U+2019 and U+2026 before input. Strict
previews included U+1F642 when present and proposed no changes. A strict
native paste matched the reference. The original setting was restored.

### Disconnect, cancellation and recovery

- **Completed paste.** A client sent 64 copies of `Montréal, Québec` and
  closed its TCP connection after two seconds. A new session saw 35 completed
  characters. Both diagnostic reads succeeded during dispatch. An identical
  retry returned `running` at 36. The eleventh status check observed completion
  at 72.20 s. The retry after completion returned the same terminal state.
  Notepad reported exactly 1,024 characters. After dismissing a suggestion
  popup, all 1,024 rendered cells matched the expected pattern. Each cell
  was compared with the nearest glyph from the visually checked first block
  using a 12 × 17 pixel sample and a grayscale difference threshold of 48.
  This checks repetition and placement, without inspecting the backing file.
- **Cancelled paste.** During a 128-character uppercase test, the sender
  disconnected after 1.2 s. Both diagnostics still worked. A same-ID retry
  showed progress. Cancellation reported 27 completed characters and
  `partialCharacter: true`. Notepad showed 28, consistent with the last key
  already being down. A retry returned the same interrupted state. A new
  lowercase `abc` rendered correctly. Always inspect partial input.
- **Read recovery.** The updated repository bridge recovered both reads after
  deliberately ending its own test sessions. Each HTTP 404 led to a fresh
  session and tool discovery. Both reads also recovered through a fresh
  installation of the same bridge. Older bridges need the updated read
  allowlist for automatic recovery. Input actions remain excluded.
- **Final state.** The scratch field was cleared. The live counters showed
  no decode rejection, dispatch failure or backpressure drop. The original
  keyboard layout, jiggler start time and web entry point were unchanged.

## Go+ acceptance checklist

1. Record the exact revision, client, target editor, resolution, Memory
   Fabric setting and host layout. Keep Caps Lock off and use a disposable
   field. Refresh discovery and check both read-only tools.
2. Match the device and host layouts. Check native, compatible and strict
   cases and compare the editor content character by character. Verify
   reads and blocked messages leave the field and selection unchanged.
3. Change the setting between preview and typing. Check a new operation
   revalidates. Repeat the [disconnect, retry and cancellation checks](mcp-typing-recovery.md)
   with saved IDs. Inspect partial input before making any correction.
4. Record calls, image bytes, median and p95, duplicates, intentional
   substitutions and unexpected character differences separately. Keep the
   client, field, layout, delay and display settings fixed across comparisons.
