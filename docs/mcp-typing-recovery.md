# MCP typing recovery measurements

P1.4 of [issue #23](https://github.com/maxhabra/NanoKVM-go-Nomad/issues/23) adds
[opt-in retry protection](mcp-usage.md#typing-recovery) to `type_text`.
The benefit is avoiding a second paste when the response is lost. The first
paste still takes time. A 1,024-character block with one stroke per character
has 61.44 seconds of programmed waits at the default 30 ms per report.

## What a retry costs

Three trials per revision used the Go MCP client over local Streamable HTTP,
a simulated keyboard, 1,024 uppercase A characters and 1 ms per report.
The client discarded the first response and repeated the call 250 ms after
starting it. The original request continued. This isolates replay behavior.
The hardware test below separately broke the TCP connection.

| Revision | Keyboard reports per trial | Extra characters dispatched | Retry median | Retry p95 |
| --- | ---: | ---: | ---: | ---: |
| Original `35010cb` | 4,096 | 1,024 | 6,000 ms | 6,311 ms |
| P0 `554716f` | 4,096 | 1,024 | 6,185 ms | 7,261 ms |
| P1.4 with ID | 2,048 | 0 | 2.15 ms | 2.66 ms |

The earlier servers queued and typed the block again. P1.4 returned
`running` after 96–98 characters. A third call after completion returned
`completed` in a median 1.16 ms without another report. All calls used
zero image bytes. The 50% drop in reports applies to this one-retry case.
The two retry responses do different work, so these times measure how
quickly the caller gets an answer, not the keyboard's throughput.

## Real disconnect on a Go+

On 2026-12-24 the same pinned MCP client, Go+, Windows Notepad scratch tab,
Canadian French layout (`fr-CA`), 3840 × 2160 display and enabled Memory Fabric
were used for both builds. The client sent `Montréal, Québec` repeated 64 times
at 30 ms and closed the TCP connection after two seconds.

- **P0.** Notepad showed 88 characters at the six-second check and 1,024 at
  the 72-second check. There was no status query. We did not deliberately
  replay unprotected text on the workstation.
- **P1.4.** A new session connected in 872 ms. The first status call took
  293 ms and reported 41 characters. An identical retry took 249 ms and
  reported 44. At 75.49 s the server reported 966. At 80.33 s it reported
  completion. A retry from another new session took 279 ms and returned
  the same final count of 1,024. The 13 status queries had a median of
  293 ms and p95 of 481 ms. Neither retries nor status calls returned images.
- **Host check.** Notepad ended at 1,024 characters on both runs. Of
  1,608,000 pixels in the two text crops, only the 25 pixels in one
  caret column differed by more than 48 grayscale levels. This checks the
  rendered text against P0. No clipboard or file readback was used.

Excluding field selection and session setup, P0 used one typing call and
three diagnostic screenshots (293,813 JPEG bytes). P1.4 used three typing
calls, 13 status calls and three diagnostic screenshots (293,858 JPEG bytes).
The extra polling measured progress. A client can poll less often. The
protected long run finished later in this sample. One run per build with
different polling cannot establish a change in typing speed.

## Timing and accuracy on the same host

Each trial selected the scratch text, typed `Montréal, Québec. C'est déjà l'été !`
and captured a 510 × 76 crop at quality 95. Six rounds covered all permutations
of the three tracked delays. The untracked control alternated just before or
after the tracked 30 ms call. Times cover only the end-to-end typing call.

| Delay per report | Median | p95 | Median reduction vs tracked 30 ms | Visible mismatches | JPEG bytes across six trials |
| --- | ---: | ---: | ---: | ---: | ---: |
| 30 ms, no ID | 3,042.7 ms | 3,152.5 ms | — | 0/6 | 60,402 |
| 30 ms, tracked | 3,049.2 ms | 3,140.0 ms | — | 0/6 | 60,402 |
| 15 ms, tracked | 1,783.4 ms | 1,986.4 ms | 41.5% | 0/6 | 60,515 |
| 10 ms, tracked | 1,464.5 ms | 1,662.5 ms | 52.0% | 0/6 | 60,515 |

There were 72 calls for 24 trials. All 864 input characters were reported
dispatched with zero substitutions. The reference crop showed the intended
accents, apostrophes and punctuation. All crops matched it at the threshold
above except for the blinking caret. At 30 ms the tracked median was 6.5 ms
higher (+0.21%). These small samples use nearest-rank p95, which is the
maximum for each group. Keep the 30 ms default until faster settings have
been tested across other hosts, layouts, long blocks and higher loads.

## Cancellation during a keystroke

A separate 128-character uppercase test used 90 ms per report. After another
disconnect, cancellation returned in 301 ms. The next query reported
`interrupted`, `reason: cancelled`, `typed: 19` and `partialCharacter: true`.
The same-ID retry returned the same state. Notepad showed 20 characters,
consistent with the host accepting the last key-down before its normal
key-up. The next `abc` appeared in lowercase. Always inspect partial input
before correcting it.

## Reproduction and scope

Run `go vet ./...` and `go test -race ./...` from the configured Linux
`server` build environment. The tests in `service/ai/mcp_typing_test.go`
exercise reconnects, simultaneous submissions, mismatched retries, expiry,
capacity, capture failures, cancellation and release failure. Layout tests
cover expanded punctuation, CRLF and multi-stroke input. For a device trial,
use a disposable editor tab, save a fresh ID, break the request after two
seconds, reconnect and check progress before repeating the identical request.
Repeat after completion and compare the host count and rendered text.

The live candidate was built from `554716f` plus P1.4 (MCP v1.2.0), ARMv7
server SHA-256 `83d800b89786b10e6cfee9636ffa7c7311c033ed7eec416cc7c86752f4faf6eb`.
After the live test the registry was adjusted to remove expired IDs before
checking whether another paste is active. The synthetic results above and
the race suite include that final guard. The hardware run predates it.

## Client guidance

The second pass compared the initial local P1.4 candidate with the revised
v1.2.0 server. Both exposed the same 12 built-in tools with Memory Fabric off.
Compact UTF-8 JSON for `initialize` and `tools/list` fell from 33,674 to
31,609 bytes (6.1%). The status and cancel tools no longer advertise a
screenshot payload. Their combined definitions fell from 4,601 to 2,390
bytes (48.1%). These are serialized bytes, not token counts.

A discovery example containing a literal UUID caused a small model to copy
the ID between unrelated requests. A sample crop also led it to assume a
field location. The final examples avoid both. Generate an ID per intended
block in the client. Interrupted results include a `nextStep` hint, and an
unknown ID directs the client to inspect the field instead of retrying.

### Fresh model sessions

We used Qwen3-1.7B-4bit locally through MLX with greedy decoding, thinking
disabled and no personal skill. Each case began with a fresh context and
the 12 tool names, descriptions and input schemas. Half also received the
server instructions. Three requests to inspect an editor were paired with
two actual responses from a simulated MCP server, one interrupted mid-stroke
and one expired. No field coordinates were supplied. Only the next action
was scored. The model had no connection to a real keyboard.

| Choice when a tool call was required | Initial P1.4 | Revised P1.4 |
| --- | ---: | ---: |
| Full screenshot | 0/12 | 12/12 |
| Screenshot using guessed example coordinates | 7/12 | 0/12 |
| Redundant status lookup | 3/12 | 0/12 |
| Unrequested typing | 2/12 | 0/12 |
| Keyboard reports when replayed against simulated HID | 20 | 0 |

For this test the client supplied the opening of a tool call, leaving the
tool name and arguments to the model. The 12 revised requests all returned
a successful full capture in the test server, including six choices made
with only the tool list. Each case needed one visual check. No previous
image was available. The screenshot fixture uses placeholder bytes, so
this comparison does not measure image transfer costs or visual accuracy.

With **free-form responses** on the same cases, the initial model requested
zero screenshots. The revised model called `screenshot` in all six expired-ID
cases and answered in prose for all six interrupted cases. Descriptions alone
cannot ensure automatic recovery. These are small development cases used to
refine the guidance, not independent accuracy estimates or results for other
models. Clients can enforce the safe recovery sequence in
[the usage guide](mcp-usage.md#typing-recovery).

To repeat the comparison, start a new session for each case. Supply the
previous status lookup and its result, then ask the client to check the
editor before correcting anything, inspect the field before taking further
action, or determine how much of the paste is visible without sending keys.
Record the selected tool and arguments. Count a zero-size default rectangle
as a full screenshot. Replay proposed input only against a test double.

### Final ARMv7 verification

The final local ARMv7 server built from the same P0 base has SHA-256
`6090ad1aae964c6d22448357415d7e786ef5ed246a37c82dceb655a99046c663`.
The final recovery code also ran on the Go+ in a separate unprivileged
test process with an in-process MCP transport, simulated HID and simulated
screenshots. It did not replace the running server or type into the host.
Three 1,024-character retry trials each produced exactly 2,048 reports.
In-progress retry latency was 12.85 ms median and 19.28 ms maximum. The
earlier Notepad test remains the physical USB and HDMI check.

The final tests also stop a pending change-detection capture before dispatch
with zero key reports, reject a busy input route without queueing a paste,
and mark partial progress if an expanded punctuation sequence fails.
