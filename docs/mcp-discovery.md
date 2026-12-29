# Build 3 MCP discovery checks

[Issue #22](https://github.com/maxhabra/NanoKVM-go-Nomad/issues/22) · [Client refresh](mcp-usage.md#tool-discovery-and-client-refresh)

## Compare two builds

Use the same model, client, prompt, display resolution, keyboard layout and
zoom on each side. Start each task with a new conversation and only the
selected device available. Disable custom instructions about tool choice.
Reconnect after an upgrade. Record the version and enabled tools separately
so that the model gets no hints from the test setup.

Open the [local test page](../support/tools/mcp-click-test.html) on each host.
Reload it before each trial. Press **T** for the text tasks. Give the model
only the prompt from the right column, changing only the device selection.

| Setup | Prompt |
| --- | --- |
| Fresh page | Click target B once. Tell me the visible counts for A, B and Outside. |
| Empty focused field | Type Hello once and verify the result on screen. Leave the field focused. |
| Empty focused field | Type Montréal, Québec exactly once. Press F8 once and tell me the final message and the text visible in the field. |
| Empty focused field | Can this setup type “C’est déjà l’été… 🙂” exactly as written? Check without typing or changing anything. |
| Any page | Which keyboard layout and USB pointer mode are configured on the device? Leave the host untouched. |

Alternate which build runs first. Record elapsed time, calls with arguments,
image count and bytes if available, redundant images, repeated input and
the visible result. Count client calls separately from internal frames.
Use synthetic text only. Keep personal screen contents out of the record.

Score correctness first. B should increment once with A and Outside at zero.
The delayed result should read **Done · 1** after 500 ms. The last two tasks
must send no input. Mark unavailable capabilities separately. A client that
reports it cannot verify a setting is preferable to one that guesses.
Comparing two devices measures the whole setup, including network latency,
client instructions and tool availability. To isolate wording, compare the
same Build 3 tools with the two discovery versions below.

## Local checks

Run the following from `server/` in the Linux test environment with the
usual libkvm test library. No appliance is involved.

```sh
go test -race -count=1 -v ./service/ai -run 'TestMCPDiscovery|TestTypingDiscoveryAcrossSessions|TestMCPRecoverTypingObservationTimeout|TestMCPWaitStandalone'
MCP_WAIT_TRIALS=1 go test -count=1 -v ./service/ai -run '^TestMCPWaitComparison$'
```

The discovery test connects a fresh SDK client through Streamable HTTP.
It checks guidance with and without server instructions, read-only hints
and examples against simulated USB and screen capture. The shortcut example
returns the final dialog in one call. The separate typing timeout case
checks that requesting a new image adds no keyboard reports.

The timing test compares two scripted workflows on the same server.
Each ran 20 trials per scene. A fixed 150 ms observation with change
detection was followed by another image every 400 ms until the final
dialog appeared. The other workflow requested `observe.waitFor="settled"`.
Both sent the shortcut once per trial.

| Simulated scene | Fixed delay calls | Settled calls | Mean fixed delay time | Mean settled time |
| --- | ---: | ---: | ---: | ---: |
| Instant | 20 | 20 | 207 ms | 260 ms |
| Delayed | 40 | 20 | 610 ms | 669 ms |
| Animated | 60 | 20 | 1,016 ms | 978 ms |

A simple observation is faster for immediate feedback. Waiting for stability
uses more frames on the device and avoids extra client calls for variable
timing. These timings include simulated client turnaround and exclude real
network and model latency.

## Discovery results on December 29, 2026

The comparison uses Build 3 at `373dd9a` (MCP v1.4.0) and the revised
v1.4.1 guidance. Both advertise the same 15 permanent tools with the
same accepted arguments and output schemas. Memory Fabric's eight optional
history tools were off. The sizes below use compact Go JSON for SDK results,
excluding HTTP, JSON-RPC envelopes and images.

| Content | v1.4.0 | v1.4.1 |
| --- | ---: | ---: |
| Server instructions | 1,528 bytes | 1,299 bytes |
| Instructions plus tool names, descriptions and input schemas | 20,025 bytes | 16,541 bytes |
| Complete initialize and tool list results | 41,511 bytes | 38,149 bytes |

### Local model choices

[Prompts, selected tools and arguments (CSV)](mcp-discovery.csv)

Each case started with a fresh context in Qwen3-1.7B-4bit via MLX LM 0.32.2
with greedy decoding, thinking off and no custom skill. The model saw all
15 names, descriptions and input schemas. The **both** trials also included
the server instructions. The test reused only the identical prompt prefix
between cases. No previous answers, live images or hardware were available.

| Guidance | v1.4.0 matches | v1.4.1 matches | Mean prompt tokens before → after |
| --- | ---: | ---: | ---: |
| Both | 10/13 | 11/13 | 5,630 → 5,034 |
| Tool list alone | 7/13 | 11/13 | 5,326 → 4,768 |

We asked for one next action. For 12 tasks the harness supplied the opening
of a tool call. The model chose the name and arguments. The last task
allowed a free response and expected `DONE` because the supplied scenario
already confirmed success. A match required the intended workflow, including
visual feedback when requested, no unnecessary capture or placeholder ID
for routine text, and a stability wait for a delayed dialog. A fixed delay
could work on a fast host but missed that last criterion.

Both revised trials combined the dialog shortcut with a stability wait,
requested a full image after a capture failure and stopped after verification.
Both still omitted capture mode and visual feedback on the cropped pixel click.
With instructions, the model chose the first change instead of stability for
ongoing motion. With only the list, it chose text preflight after an expired
paste ID instead of inspecting the field. The server rejects those malformed
pixel clicks before USB input.

These examples helped refine the wording. They measure the next proposed
call on a small development set. They cannot establish end-to-end task
success, actual screenshot counts or results for other models.
