# NanoKVM-Go MCP Usage

NanoKVM-Go exposes one optional MCP service for control/media tools and Memory Fabric's
read-only memory/OCR tools.

The service is disabled by default. Enable it only on trusted networks and
treat the MCP API key as a credential for the union of all enabled tools.

> **Migration from the old memfab endpoint:** unauthenticated
> `http://<device>:8742/mcp` has been retired. Change the client URL to
> `https://<device>/api/mcp`, add `Authorization: Bearer <existing MCP API key>`, and
> enable both **MCP Service** and **Memory Fabric**. Do not reopen port 8742 as a
> fallback. Existing `/api/mcp` control clients keep their URL and key, but the same key
> now also authorizes memory/OCR reads whenever Memory Fabric is enabled.

## Requirements

- A NanoKVM-Go device running a build that includes the AI MCP service.
- Network access from the MCP client to the device HTTPS endpoint.
- An MCP client that supports Streamable HTTP transport.
- The MCP service enabled in `Settings > AI`.
- The current MCP API key copied from `Settings > AI`.
- For memory/OCR tools, Memory Fabric also enabled in `Settings > AI`.

## Enable the Service

1. Open the NanoKVM-Go web UI.
2. Go to `Settings > AI`.
3. Enable `MCP Service`.
4. Copy the generated API key.
5. If memory/OCR tools are needed, separately enable `Memory Fabric`.

The endpoint shown by the UI has this form:

```text
https://<device-ip-or-host>/api/mcp
```

Example:

```text
https://192.168.1.100/api/mcp
```

The device may redirect plain HTTP to HTTPS with `307 Temporary Redirect`.
Use the HTTPS URL directly.

## Authentication

MCP requests use a dedicated API key. Do not use the normal web login token.
That single key authorizes control/media tools and, when Memory Fabric is enabled,
read-only memory/OCR tools. Review existing key holders before enabling Memory Fabric.

Every MCP request must include:

```http
Authorization: Bearer <mcp_api_key>
```

The `Bearer ` prefix is required.

Expected authentication responses:

| Case | Response |
| --- | --- |
| MCP service disabled | `403 {"error":"MCP service is disabled"}` |
| Missing, malformed, or wrong key | `401 {"error":"invalid MCP API key"}` |
| Valid key, raw `GET` without session | MCP protocol error such as `GET requires an Mcp-Session-Id header` |

The raw `GET` protocol error means authentication passed, but the request is
not a complete MCP session request.

## TLS Notes

Many devices use a self-signed HTTPS certificate. For `curl`, use `-k` to skip certificate verification:

```bash
curl -k -i https://<device-ip>/api/mcp
```

## MCP Client Configuration

Use Streamable HTTP transport:

```text
URL: https://<device-ip-or-host>/api/mcp
Authorization: Bearer <mcp_api_key>
```

If the client lets you configure custom headers, add:

```json
{
  "Authorization": "Bearer <mcp_api_key>"
}
```

Nomad supports Streamable HTTP only. Clients that require stdio need a bridge.

### Optional Python stdio bridge

[`bridge.py`](../support/tools/mcp/bridge.py) adapts a stdio client
to the device's HTTPS endpoint. Run one process per client. Set
`NANOKVM_MCP_URL` to the HTTPS URL above and `NANOKVM_MCP_DIR` to a private
directory outside Git. Supply the bearer token in `mcp-token`, the exact
trusted leaf certificate in `device.pem` and the issuing CA in
`local-ca/ca.pem`. Verify the certificates independently before provisioning.
Keep the directory accessible only to the client account. Launch with
`python3 support/tools/mcp/bridge.py` from the repository root.

For a tracked `type_text` call, a client that supports concurrent requests
can send `type_text_status` or `cancel_type_text` on the same pipe while
typing is in progress. Use the saved `operationId`. The bridge opens a
separate pinned session for these controls on demand. A fresh control session
skips tool discovery so a slow Memory Fabric service cannot delay the first
status or cancellation request. Match replies by JSON-RPC ID. Other calls
stay in order. The bridge accepts up to 32 pending ordinary calls including
the paste and rejects overflow without sending it.

The socket inactivity timeout is 90 seconds. For a typing response the bridge
allows up to 16 reports per code point for Microsoft Pinyin. Each report
gets the requested delay plus one 10 ms Go+ timer tick. A client may
impose its own shorter deadline.

The adapter reuses a connection and verifies the CA, hostname and leaf
certificate on every new connection. It expects NanoKVM's finite POST
responses. After a disconnect it can retry a known read once. If the
original request or that retry gets a session HTTP 404, the adapter
renegotiates once and refreshes the tool list before resubmitting an
eligible read. A 404 rejects the request before execution. An interrupted
`wait_for_screen` loses its initial frame, so only a direct 404 permits
restarting it. A second session expiry stops recovery.

**The adapter never retries input.** Inspect the screen and check
`type_text_status` for pending typing. Get a fresh capture before clicking.
If negotiation changes or recovery fails, reconnect the client. Updating
the device alone does not change a separately installed bridge.

## Tool discovery and client refresh

Nomad sends operating guidance with `initialize`. Each tool also carries its
own description and parameter hints in `tools/list`, so clients can discover
the workflow without a custom skill. The MCP server version tracks these tools
independently of the device firmware and negotiated MCP protocol.

After upgrading, disconnect and reconnect the MCP client. Restart any bridge
that caches tool definitions, refresh the tool list and start a new chat if
the old descriptions persist. Check the [handshake](#curl-smoke-test) for
`serverInfo.name` of `nanokvm-remote-control`, version `v1.4.1` for this revision,
and `instructions`. Look for `observe` in the descriptions and input schemas of
all three input actions below. Look for `wait_for_screen` and `observe.waitFor`.
Check for `input_status`, `preflight_text`, `operationId`, `type_text_status` and
`cancel_type_text`. After reconnecting, check any pending paste first. Use a
new capture for visual checks because capture IDs belong to the old session.

The [Build 3 discovery checks](mcp-discovery.md) cover the 15 permanent tools
and include matching tasks for comparing two builds. Clients can identify
read-only tools such as `screenshot` and `wait_for_screen` via `annotations.readOnlyHint`.

| Task | First choice |
| --- | --- |
| Identify the current window, target or focus | Call `screenshot` with `{}` unless you already have a verified view. |
| Enter text in a known field | Send a block with `type_text`. Omit captures during predictable intermediate input. |
| Check exact punctuation or unfamiliar characters | Call [`preflight_text`](#preflight_text) with the whole message. For exact text, stop on any substitution. |
| Diagnose unexpected input | Use [`input_status`](#input_status) for the saved layout, active routes and device-wide failures. |
| Recover a long paste | Save a fresh `operationId` before calling `type_text`. On reconnect, query `type_text_status` first. |
| Stop a running paste | Call `cancel_type_text` with the saved ID only when a stop is intended. Check for a terminal state before editing. |
| Check the result of a click, shortcut or edit | Include `observe` on `click_mouse`, `press_keys` or `type_text`. Inspect that JPEG directly. Crop a known region. |
| Open a dialog with variable timing | Include `"observe":{"waitFor":"settled"}` in the action. Inspect the result even on timeout. |
| Wait without sending input | Use [`wait_for_screen`](#wait_for_screen) for a future change or to let an ongoing transition settle. |
| Click a control visible in a crop | Pass its original JPEG pixels and `captureId` to `click_mouse` in capture mode. |
| A wait timed out but returned an image | Check `wait.status` and inspect the JPEG. If it verifies the task, stop. If still moving, use `wait_for_screen`. |
| Input succeeded but no image arrived | Use `screenshot` once. Never repeat the input to get a picture. |
| Find past activity or text | When Memory Fabric is available, use `recent_activity` or `search_captures`. |

## Switches and Tool Availability

| MCP Service | Memory Fabric | Remote result |
| --- | --- | --- |
| Off | Off | `/api/mcp` returns `403`; no remote tools |
| Off | On | `/api/mcp` returns `403`; local memory processing may continue |
| On | Off | Authenticated control/media tools only |
| On | On and ready | Authenticated control/media plus memory/OCR tools |
| On | On but unavailable | Control/media tools remain available; memory/OCR tools are omitted or fail closed |

Memory Fabric adds eight read-only tools to the same authenticated endpoint.
These tools read stored records. Even `current_context` can be stale.

| Memory/OCR tool | Purpose |
| --- | --- |
| `list_memories` | List memory files |
| `read_memory` | Read a selected memory file |
| `search` | Search stored memories |
| `recent_activity` | Return recent memory activity |
| `read_recent_capture` | Read the latest matching stored OCR observation |
| `search_captures` | Search OCR-backed captures |
| `current_context` | Summarize recent OCR observations and timeline history |
| `get_schema` | Return the memory schema |

For example, call `search_captures` with
`{"query":"build failed","limit":3}`. Use `since`, `until` or `appName` to narrow
the search. Pass a result's `captured_at` to `read_recent_capture` as `at`.
That tool accepts `app_name` and `title` and can include OCR blocks. Use a
live screenshot to check focus or get a clickable capture ID.

Use `tools/list` as the authoritative schema source for the connected version. Successful
memory/OCR calls keep their existing JSON text content and structured-result contract.

## Control and Media Tools

**Mouse Jiggler** waits 60 seconds after the last successful keyboard or mouse
report, then adds a random 0–30 seconds before a short nudge. Input from the web
viewer and MCP counts. For MCP this includes `type_text`, `press_keys`,
`move_mouse`, `click_mouse` and `scroll_mouse` when they send input.
Screenshots, tool discovery, rejected actions and dropped reports leave the
timer alone. The configured run deadline stays fixed.

The Go+ tracks its own USB writes. It cannot read the host's idle counter or
see input from a keyboard or mouse connected directly to the host. A screenshot
can coincide with a nudge. Use an absolute click when targeting a known point.

### Visual feedback after input

Add `"observe": {}` to `click_mouse`, `press_keys` or `type_text` to get a fresh
JPEG of the full content area with the action result. Omit `observe` to keep
the original response. This works with Memory Fabric disabled.

Reuse a verified view while focus stays predictable. Request a new image after
navigation, a focus change or an edit you need to check. For example, click a
known point and inspect the new screen in one `click_mouse` call.

```json
{"button":"left","mode":"absolute","x":0.6,"y":0.4,"observe":{}}
```

If the default 150 ms catches a dialog mid-animation, let
[`press_keys` wait for it to settle](#wait_for_screen). For a predictable
menu animation, try a fixed delay of 300–500 ms.

```json
{"keys":["ControlLeft","KeyO"],"observe":{"delayMs":350,"timeoutMs":2000}}
```

For a known field, inspect just that part of the screen after `type_text`.
Adjust the rectangle to the actual field. The outer `delayMs` controls typing
speed. The inner one applies once after the final key release.

```json
{
  "text": "Montréal, Québec",
  "delayMs": 30,
  "observe": {"x":850,"y":420,"w":700,"h":100,"quality":90,"delayMs":100}
}
```

| Integer in `observe` | Default | Meaning |
| --- | ---: | --- |
| `delayMs` | 150 | One-shot observations only. Wait after input, in milliseconds. Use `0` for immediate capture. |
| `timeoutMs` | 2000 | Total observation time, 1–30000 ms. Must exceed the delay. Includes the delay, size probe and any capture retry. |
| `quality` | 85 | JPEG quality, 1–100. Try 75 for navigation or 90 for small text. |
| `x`, `y` | 0 | Nonnegative pixel offsets from the content area's top left. Use capture mode to click inside the returned JPEG. |
| `w`, `h` | 0 | Supply both positive dimensions for a crop. Leave all four coordinates at zero for the full view. |

Invalid options fail before input. The observation clock starts when input
finishes. Allow enough time on the client for typing **plus** observation.
Capture uses `capture_fresh` and shares the `screenshot` rate limit. A crop
can require a full-frame size probe. The encoder needs even boundaries and
at least 32 pixels per dimension. Use the returned rectangle for the image
that was actually captured.

Both tools expand odd boundaries outwards and shift small crops inward at
the right or bottom edge. They use the same defaults, validation, clipping
and JPEG path. Use the returned `capture` rectangle. For example, a request
at (101, 1881) measuring 479 × 68 on a 4K desktop returns (100, 1880)
measuring 480 × 70. If the hardware rejects a crop, the server uses the
fresh size probe. The ARM build decodes just the needed JPEG region and
skips a second capture for regions extending beyond 1920 × 1080.

#### Compare a region before and after input

Add `"detectChange":true` inside `observe` on any of the three actions.
For example, watch a field while typing.

```json
{"text":"Montréal","observe":{"x":101,"y":1881,"w":479,"h":68,"detectChange":true}}
```

The server takes a fresh baseline before sending input. A failed baseline
prevents dispatch. Each side has its own `timeoutMs` budget, and input
time is separate. If the baseline just used the screenshot slot, the
second capture waits for the next slot within its budget, even with
`delayMs: 0`. The result includes `observation.change.detected` and
`changedPixelRatio` (0–1). Check `change.error` first. If present, the
comparison is unavailable even if the JPEG was returned successfully.

Only pixels in the requested region count. The detector looks for a cluster
of changed pixels to limit JPEG noise. A moving pointer or animation can
trigger it. Small or low-contrast edits can be missed. Two samples cannot
detect a change that reverted between them or prove that a dialog has
finished drawing. Inspect the returned image before acting again.

**Read the two outcomes separately.** The usual `ok` or typing counts confirm
dispatch. Check `structuredContent.observation.ok` for the image. On success,
`content` contains the JPEG and `observation` includes the [screenshot metadata](#screenshot),
including `captureId`, `capturedAt`, source dimensions, `content` and `capture`.
The target may still be drawing the next screen. If the frame is too early,
call `screenshot` again.

If capture fails after dispatch, the action remains successful. For example,
the relevant fields of a shortcut result might look like this.

```json
{
  "ok": true,
  "observation": {
    "ok": false,
    "retCode": -13,
    "message": "snapshot timeout. Input was sent. Inspect with screenshot before retrying input."
  }
}
```

**Do not repeat the action to recover a missing image.** Inspect with
`screenshot` first. If the entire connection timed out, dispatch is uncertain.
Typing may still be in progress. Wait for it to finish and check what is already
in the field before sending missing text. If the server explicitly reports
that no input was sent, correct the arguments or baseline capture problem first.

### `wait_for_screen`

MCP v1.3.0 adds two ways to watch a region. Use **one action with a wait**
when sending input. For example, call `press_keys` once to open a file dialog.

```json
{"keys":["ControlLeft","KeyO"],"observe":{"waitFor":"settled","timeoutMs":3000}}
```

Use the **read-only tool** `wait_for_screen` if input has already been sent
or the screen is changing on its own. For example, watch a known status area.

```json
{"waitFor":"change","x":400,"y":300,"w":320,"h":180,"timeoutMs":5000}
```

| `waitFor` | In `observe` on `press_keys`, `click_mouse` or `type_text` | Standalone `wait_for_screen` |
| --- | --- | --- |
| `change` | First difference from a fresh **pre-input** frame, including a dialog already visible at key release | First difference from the initial frame of this call |
| `settled` | Require a change first, then 200 ms without another detected change | Require 200 ms of stability. An already still screen qualifies. |

The standalone tool requires `waitFor`. Both forms accept the same optional
`x`, `y`, `w`, `h`, `quality` and `timeoutMs` as [`screenshot`](#screenshot).
Omit coordinates for the whole content area. Prefer a known crop to avoid
unrelated motion. Only the requested pixels count, even when the encoder
pads the JPEG. A full-frame size probe can still be necessary.

In an action, omit `observe.delayMs` and `detectChange` when using `waitFor`.
The typing delay on `type_text` is independent. A failed baseline prevents
input. The baseline and post-input wait each have a separate `timeoutMs`
budget (1–30000 ms, default 2000 ms). Allow time for both plus dispatch
on the client. A standalone wait includes its initial frame in one budget.

Sampling starts as soon as the screenshot rate limit allows. Subsequent
samples start at least 100 ms apart. Capture, comparison and rate-limit
delays count toward the deadline. Each detected change restarts the quiet
period. The detector can miss brief or low-contrast changes. A pause in an
animation can look settled. Verify that the expected dialog is actually there.

Read `structuredContent.wait` for the standalone tool or
`structuredContent.observation.wait` for an action. For example, a delayed
dialog might return these wait fields.

```json
{"condition":"settled","status":"met","changed":true,"samples":7,"elapsedMs":615}
```

- `met` means the visual condition was observed before the deadline.
  `changed` records whether any completed comparison found a change.
  `samples` counts validated frames and excludes the pre-input frame.
- `timed_out` returns the last fully validated frame from the wait if available.
  A comparison finishing at or after the deadline cannot replace that frame.
  A timeout with `ok:true` on the image still means the condition was unmet.
- `error` includes a reason in `wait.error`, for example a source change.
  If the image's `ok` is false, use `screenshot` to inspect the current UI.

Only the returned JPEG gets a clickable `captureId` and the usual screenshot
metadata. No pre-input image is returned as a result. Input success or typing
progress is separate. **Never repeat a shortcut, click or paste to recover a
frame.** Use a standalone wait for continued motion or take a fresh screenshot.
[Initial measurements](mcp-screen-wait.md) ·
[4K performance and recovery tests](mcp-screen-wait-optimized.md)

### `preflight_text`

Use this optional read when character support is uncertain or punctuation
must be exact. For routine input, call `type_text` directly. Both accept up
to 1,024 Unicode code points. Preflight accepts only `text`.

```json
{"text":"C’est déjà l’été… 🙂"}
```

With Canadian French and compatible punctuation enabled, the result is

```json
{
  "layout": "fr-CA",
  "compatiblePunctuation": true,
  "canType": false,
  "substitutions": [
    {"from": "’", "to": "'", "count": 2},
    {"from": "…", "to": "...", "count": 1}
  ],
  "unsupported": ["U+1F642"],
  "hidReportsSent": 0
}
```

- **If `canType` is false**, the entire message would be rejected. Each
  unsupported code point appears once in order of first occurrence. A
  successful preview call can still report an untypable message.
- **If `canType` is true**, check `substitutions` before proceeding. The
  planner prefers native characters. Each replacement counts once per
  input character, even when one ellipsis becomes three periods.
- **For exact text**, stop on any proposed change. Match the host layout
  and disable **Additional Compatability** for strict typing. A preview
  reserves nothing. A new paste reads the settings again. An identical
  retry with a retained operation ID returns the existing paste's status.

Neither read sends reports, releases keys, captures the screen or creates
an operation ID. A settings read error stops the call. Check the saved
layout in the dashboard before trying again. The updated [Python bridge](#optional-python-stdio-bridge)
can repeat these two reads during session recovery.

### `input_status`

Call with `{}`. For example, a device with a single absolute mouse might return

```json
{
  "layout": "fr-CA",
  "compatiblePunctuation": false,
  "pointerMode": "single-absolute",
  "switching": false,
  "degraded": false,
  "activeRoutes": ["hidg0/keyboard", "hidg2/absolute-pointer"],
  "quiescing": false,
  "deviceWideCounters": {
    "rejected": 2,
    "decodeRejected": 1,
    "dispatchFailed": 1,
    "backpressureDropped": 1
  },
  "lastDispatchError": "keyboard-state: write timeout"
}
```

Routes show what the current USB profile permits. A switching, degraded or
unknown pointer mode hides pointer routes. A quiescing router suspends all
routes. Wait for a stable profile before sending new input.

Counters cover all router users since server start, including browser and
MCP input. **Do not add them.** Rejections include malformed reports and
dispatch failures, including failed releases. A motion report dropped under
backpressure can increment the drop counter without a rejection. Text rejected
by the planner never reaches the router. Compare snapshots to identify new
failures. `lastDispatchError` is empty until a dispatch fails. It retains a
sanitized failure category through later decode errors and successes.

USB dispatch cannot establish host layout, Caps Lock, focus or displayed
characters. Use `type_text_status` for a tracked paste and inspect the field
with `screenshot` before correcting uncertain input.
[Local tests and Go+ checklist](mcp-input-diagnostics.md)

### `type_text`

Types text using the target keyboard layout saved on the NanoKVM. Select
**Keyboard → Keyboards → language → layout** to match the target's active physical keyboard
layout. English (US) is the default. Web Paste uses the same setting. Keep Caps Lock off.
A newline sends Enter and a tab sends Tab.

Canadian French and Canadian Multilingual Standard use different keystrokes.
For `C'est l’été.`, the latter uses Right Ctrl+Shift+B for `’`. Select it only
when Right Ctrl selects that character group on the target.
The client OS has no effect on which layout Nomad uses.

**Additional Compatability** below the current keyboard is enabled by default for
both Web Paste and MCP. If the layout lacks the original, Nomad can substitute
straight quotes, ASCII hyphens, three periods or ordinary spaces for typographic
quotes, en/em dashes, ellipses or non-breaking spaces. Clear the checkbox for exact
text. If any character still cannot be typed, the error lists all unsupported
Unicode values and no keys are sent.

Russian uses the standard Windows ЙЦУКЕН keyboard. Persian and Persian (Standard,
ISIRI 9147) are separate Windows layouts. These profiles reject characters unavailable
on that layout, including Latin letters.

For Mandarin, select **Chinese → Simplified Chinese · Microsoft Pinyin**. On the
target, activate Microsoft Pinyin in Chinese mode with Full Pinyin and V-mode
enabled. The KVM enters each printable Basic Multilingual Plane character by its
Unicode code point, including Latin letters and punctuation in mixed text.
This takes eight key strokes per character. Supplementary characters are rejected
before typing. [Microsoft Pinyin V-mode](https://support.microsoft.com/en-us/windows/hardware/input-devices/microsoft-simplified-chinese-ime)

Arguments:

```json
{
  "text": "hello",
  "delayMs": 30
}
```

Fields:

| Field | Type | Required | Notes |
| --- | --- | --- | --- |
| `operationId` | string | no | Fresh opaque ID for [retry protection](#typing-recovery). Start with an ASCII letter or digit, followed by up to 63 ASCII letters, digits or `._:-`. |
| `text` | string | yes | Up to 1,024 Unicode code points. An unsupported character returns an error before any keys are sent. |
| `delayMs` | integer | no | Milliseconds between HID reports. Omitted or nonpositive values select `30`. Maximum `1000`. |
| `observe` | object | no | [Inspect the screen after typing](#visual-feedback-after-input). |

Result:

```json
{
  "typed": 5,
  "skippedCount": 0
}
```

`typed` counts input code points. If substitutions occurred, `replacedCount`
reports the number of input characters changed. A single ellipsis expanded to
three periods counts as one replacement.

#### Typing recovery

For each intended block, generate and save a new random ID before sending
`type_text`. Never put secrets or the text itself in an ID. Without an ID the
original synchronous response above applies and there is no recovery record.
For automated clients, generate the ID in the client before the first request
and retain it with the pending action. Replace the sample UUID below. The
discovery example deliberately sends an empty string and supplies no reusable ID.
Web Paste uses the same layout encoder and has no MCP operation ID.

```json
{"operationId":"48f7ffa8-0e56-4c7a-8afb-a4227f6926ec","text":"Montréal, Québec"}
```

The first call waits for dispatch and any requested observation. Disconnecting
does not stop a paste already in progress. Reconnect to the same device and
call **`type_text_status`** with just the ID. **`cancel_type_text`** accepts the same
arguments when you explicitly want to stop.

```json
{"operationId":"48f7ffa8-0e56-4c7a-8afb-a4227f6926ec"}
```

Both tools return the current dispatch state without a JPEG. Status is
read-only. Repeating a stop request is idempotent. For example, a status query
partway through the block might return

```json
{"operationId":"48f7ffa8-0e56-4c7a-8afb-a4227f6926ec","status":"running","typed":7,"total":16,"skippedCount":0}
```

| State | Client action |
| --- | --- |
| `running` | Keep focus in the field. Poll occasionally. To stop, call `cancel_type_text` once and check again until terminal. |
| `completed` | All planned reports were dispatched. Verify important edits on screen. A failed or missing observation can be replaced with `screenshot`. |
| `interrupted` | Read `reason` and `nextStep`, then inspect the field. Correct only what is missing or wrong, using a fresh ID for new input. |
| Unknown or expired ID | The server cannot tell whether keys were sent. Inspect the screen and check for ongoing input before deciding what to do. Never automatically resubmit. |

- `typed` counts input code points after their final key-up. `total` is the
  original length (omitted for zero). A multi-stroke character counts once,
  and CRLF advances by two on one Enter. `replacedCount` describes the plan.
  A host can accept a key on key-down, so `partialCharacter: true` warns
  that the next character may already be visible. Never slice a retry at
  `typed` without checking the field.
- `cancelRequested: true` acknowledges a stop request. A stop can cancel a pending
  change-detection baseline before the first key. The server also checks
  between reports and attempts to release held keys. A final stroke may
  already have completed. Cancellation leaves existing text in place.
  If `releaseFailed: true`, verify the keyboard state before further input.
- Interruption reasons include `invalid_text`, `baseline_failed` and `input_busy`
  before dispatch, or `cancelled`, `dispatch_failed` and `release_failed`.
  The first call can return a tool error for invalid text or a failed baseline.
  Argument validation errors can occur before an ID is reserved.
- While the ID exists, repeating the same text, effective delay and observation
  options returns status only. It sends no keys and captures no image. A changed
  request is rejected. A different paste cannot start while a tracked one runs.
  Terminal status can be available before the first call finishes its observation.
- IDs are shared across authenticated connections to the same server process.
  The in-memory registry keeps a keyed request fingerprint and progress metadata.
  It stores no input text, key sequence or screenshot. Running IDs stay valid.
  Terminal records expire at `expiresAt` (UTC, ten minutes after dispatch ends).
  At 256 records the server refuses new IDs until space is available.
  Restarting the server clears all records. An expired or forgotten ID used with
  `type_text` can start a new paste.

If the client lost the entire response, ask for status first. If it received
`completed` with a failed observation, skip the status call and use
`screenshot` directly. Send `{}` unless you have verified crop coordinates.
A clear image returned with the action already satisfies a visual check.

See [disconnect, cancellation and timing measurements](mcp-typing-recovery.md).

### `press_keys`

Presses one keyboard shortcut on the remote host.

Arguments:

```json
{
  "keys": ["ControlLeft", "AltLeft", "Delete"],
  "holdMs": 50
}
```

Fields:

| Field | Type | Required | Notes |
| --- | --- | --- | --- |
| `keys` | string array | yes | KeyboardEvent.code-style key names. |
| `holdMs` | integer | no | Hold time in milliseconds. Omitted or nonpositive values select `50`. Maximum `1000`. |
| `observe` | object | no | [Inspect the screen after key release](#visual-feedback-after-input). |

Result:

```json
{
  "ok": true
}
```

Use destructive shortcuts only in a safe test environment.

### `move_mouse`

Moves the remote mouse pointer.

Absolute movement:

```json
{
  "mode": "absolute",
  "x": 0.5,
  "y": 0.5
}
```

Relative movement:

```json
{
  "mode": "relative",
  "deltaX": 40,
  "deltaY": 20
}
```

Fields:

| Field | Type | Required | Notes |
| --- | --- | --- | --- |
| `mode` | string | yes | `absolute` or `relative`. |
| `x` | number | for absolute | Normalized horizontal position inside the screenshot content area, `0.0..1.0`. |
| `y` | number | for absolute | Normalized vertical position inside the screenshot content area, `0.0..1.0`. |
| `deltaX` | integer | for relative | Relative horizontal movement. |
| `deltaY` | integer | for relative | Relative vertical movement. |

Result:

```json
{
  "ok": true
}
```

### `click_mouse`

To click **a pixel in a returned JPEG**, copy `captureId` from a successful
`screenshot`, `wait_for_screen` or action's `observation`. Use the original JPEG dimensions
before any client resizing. For example, pixel (375, 323) in a 620 × 400
crop starting at (0, 1700) corresponds to source pixel (375, 2023).

```json
{"button":"left","mode":"capture","captureId":"example:42","pixelX":375,"pixelY":323,"observe":{"delayMs":350,"detectChange":true}}
```

Replace the example ID with a live one. The same MCP session can use the
most recent 32 images for up to 120 seconds (256 total across clients).
The registry holds metadata only. Expiration, reconnection, an unavailable
absolute mouse, conflicting geometry, or a changed video session, resolution,
portal area or calibration requires a new screenshot. If another input is
busy at dispatch, the server rejects the capture click without sending it.
Wait for that input to finish and take a fresh screenshot before targeting
the next click. A window may move even
when geometry is valid. Never combine pixel and normalized coordinates.

To click **at the current pointer**, omit all coordinates and capture fields. You can
omit `mode` or set it to `"relative"`.

```json
{"button":"left"}
```

With a relative mouse, a current-pointer click sends zero movement.
On an absolute-only layout, position the pointer first with an absolute
`move_mouse` or `click_mouse`. The server reuses that exact
position only while it matches the last buttons-up mouse report. This check
runs before each press, including both presses of a double-click. If the
pointer moved, inspect the screen before giving the target again.

To click **at a point**, explicitly set `"mode":"absolute"` and supply both
coordinates. The example clicks 60% across and 40% down the full content area.

```json
{"button":"left","mode":"absolute","x":0.6,"y":0.4}
```

With the mode omitted, `{"button":"left","x":0.6,"y":0.4}` returns a tool error
before any HID input. If a request times out or a multi-click stops partway
through, inspect the screen before retrying.

If the target is an iPhone, right-click once before the first click.

| Field | Type | Required | Notes |
| --- | --- | --- | --- |
| `button` | string | yes | `left` or `right`. Current-pointer clicks also support `middle`, `back` and `forward`. |
| `clicks` | integer | no | Number of clicks. Defaults to `1`. Clamped to `1..5`. |
| `mode` | string | for a point | `capture` for a JPEG pixel, `absolute` for a normalized point, `relative` (default) for the current pointer. |
| `captureId` | string | capture only | ID of the returned image in this session. |
| `pixelX`, `pixelY` | integers | capture only | Both required. Zero-based. Each must be less than the corresponding JPEG dimension. |
| `x` | number | absolute only | Normalized horizontal position, `0.0..1.0` inclusive. |
| `y` | number | absolute only | Normalized vertical position, `0.0..1.0` inclusive. |
| `coordinateSpace` | string | optional for absolute only | `content` (default) or `source`. See [coordinate mapping](#coordinate-space-and-portal-cropping) for crops. |
| `observe` | object | no | [Inspect the screen after the last click](#visual-feedback-after-input). |

Zero is a valid coordinate. The server rejects blank button names, missing axes,
`null`, coordinates outside the normalized range and unknown coordinate spaces.
Success confirms dispatch. The target application may still ignore the click.

```json
{
  "ok": true
}
```

#### Verify clicks on a test screen

Open [the standalone click test](../support/tools/mcp-click-test.html) on
the controlled computer in a full-screen browser. It works offline with
Memory Fabric disabled. Confirm the viewport fills the captured content area
and the pointer can reach both targets. The labels give normalized viewport
positions. The event log uses browser CSS pixels.

1. Press **R** to reset, then **A**. Use `move_mouse` with
   `{"mode":"absolute","x":0.2,"y":0.4}` and `click_mouse` with
   `{"button":"left"}`. Check that A gets one click.
2. Leave the pointer on A. Press **N** (expect no clicks). Send
   `{"button":"left","x":0.6,"y":0.4}` to `click_mouse`. Expect
   `isError: true` and unchanged down, up and click counters.
3. Press **B** and repeat with `"mode":"absolute"` added. Check for one
   down, one up and one click on B. Totals should be A = 1, B = 1,
   unexpected = 0.
4. Repeat the absolute click with the right button. Check for a single
   right-button down, up and auxiliary click with no left-button event.
   Press **S** to save the event log as JSON.

For device-side evidence, start the [input router trace](input-router.md#debugging)
before testing and check the AI session between the two valid clicks.
There should be no pointer reports for the rejected call. Check for missing
sequence numbers and dropped records before drawing conclusions from silence.

#### Verify visual feedback on the same test screen

1. Reset with **R**, select **B**, then use the [observed click example](#visual-feedback-after-input).
   Check the returned image for one click on B.
2. Call `press_keys` with `{"keys":["KeyT"],"observe":{}}`. The blank text
   field should have focus. Type sample text with `type_text` and request a crop
   around the field. Check the visible characters against the requested text.
3. Call `press_keys` with `{"keys":["Enter"],"observe":{"delayMs":700}}`.
   The counter changes from **Pending · 1** to **Done · 1** after 500 ms.
4. To exercise a short timeout, send Enter once more with
   `"observe":{"delayMs":0,"timeoutMs":1}`. If capture times out, check
   `observation.ok` and use `screenshot` after 500 ms. Expect **Done · 2**.
   Press **Esc** to clear the field and return to the event log.

For a capture-click test, take an odd-origin crop around B. Use its
`captureId` and the center of B in the JPEG. Request a new observation of
the click counter with `detectChange` enabled. Expect one down, one up and
one increment. Repeat with the first out-of-bounds pixel and expect no
increment. In the text test, press **F8** to change only the delayed status
after 500 ms. Compare its region at 100 ms and 700 ms on separate trials.
Use **F9** to toggle motion outside the watched region.

### `scroll_mouse`

Scrolls vertically at the current pointer. If a relative mouse is available,
the wheel report sends zero motion. On an absolute-only layout, first call
`move_mouse` over the area you want to scroll, for example
`{"mode":"absolute","x":0.6,"y":0.4}`. An absolute `click_mouse` also sets the
position. You can scroll repeatedly while that position remains current.

The server checks the last buttons-up position before each absolute wheel
report. If the position is unknown or has changed, inspect the screen and
position the pointer again. A large scroll can stop partway through, so check
how far the page moved before retrying.

Arguments:

```json
{
  "deltaY": -3
}
```

Fields:

| Field | Type | Required | Notes |
| --- | --- | --- | --- |
| `deltaY` | integer | yes | Signed wheel steps. Direction depends on the target OS and UI. Zero sends no input. Each report carries up to 127 steps, with a limit of 1,024 reports per call. |

Result:

```json
{
  "ok": true
}
```

### `screenshot`

Captures a JPEG screenshot from the remote display.

Arguments:

```json
{
  "quality": 75,
  "timeoutMs": 5000,
  "x": 0,
  "y": 0,
  "w": 0,
  "h": 0
}
```

Fields:

| Field | Type | Required | Notes |
| --- | --- | --- | --- |
| `quality` | integer | no | JPEG quality, 1–100. Default 85. |
| `timeoutMs` | integer | no | Total capture timeout, 1–30000 ms. Default 2000 ms. |
| `x` | integer | no | Crop origin X inside the content area. Needs `w` and `h`. |
| `y` | integer | no | Crop origin Y inside the content area. Needs `w` and `h`. |
| `w` | integer | no | Crop width in content pixels. Supply positive `w` and `h` together. |
| `h` | integer | no | Crop height in content pixels. Omit all four crop fields for a full view. |

Result metadata:

```json
{
  "ok": true,
  "retCode": 0,
  "message": "",
  "width": 1596,
  "height": 924,
  "size": 178096,
  "sourceWidth": 3840,
  "sourceHeight": 2160,
  "coordinateSpace": "content",
  "areaSource": "auto",
  "areaUpdatedAt": 1757588298605,
  "content": { "left": 1073, "top": 638, "width": 1596, "height": 924 },
  "capture": { "left": 1073, "top": 638, "width": 1596, "height": 924 }
}
```

The MCP content includes an image item:

```json
{
  "type": "image",
  "mimeType": "image/jpeg",
  "data": "<base64 jpeg>"
}
```

### Coordinate space and portal cropping

`screenshot`, `move_mouse`, and absolute `click_mouse` share one coordinate space: the
**content area** of the remote frame. Portal cropping ("black border removal", configured in the
web UI) is applied on the server, so the returned JPEG is already de-letterboxed and normalized
absolute coordinates are relative to the full content area, never to a cropped image. `x`/`y` are
fractions of the image (`0.0..1.0`), never pixels; a value outside that range is rejected instead
of being clamped to a corner.

- Portal mode `off`, or no learned/detected area: the content area is the whole frame and behavior
  is unchanged.
- Portal mode `manual`: the content area is the selected region or resolution preset.
- Portal mode `auto`: the content area is the last stable area detected by the web UI, stored on
  the device (`/etc/kvm/portal.json`), so MCP keeps cropping while no browser is open.
- A region recorded for a different frame aspect is ignored instead of being rescaled.

`screenshot` metadata reports the applied region:
`sourceWidth`/`sourceHeight` describe the whole captured frame, `width`/`height` the returned
image, `content` the full content area inside the source frame, and `capture` the part of the
source frame the returned image actually shows. The two are equal until a caller passes `x`/`y`/`w`/`h`
to `screenshot`. `coordinateSpace` is always `content`; `areaSource` is `auto`, `manual`, or `none`;
`areaUpdatedAt` is the browser report timestamp in milliseconds (absent for manual regions).

Absolute coordinates follow the device input profile exactly like the browser does: the content
point is expressed in the captured frame and the selected profile calibration is applied on top.
With the built-in `automatic-crop-calibration` profile (the device default) the detected content
rectangle is mapped onto the complete HID range, so `x`/`y` is the normalized position inside the
content area. Custom profiles apply their four-point calibration unchanged.

Prefer `mode=capture` to click a JPEG pixel directly. To use normalized absolute mode instead, map
it back to the content area, where image coordinates are normalized `0.0..1.0` inside the captured
image:

```text
contentX = (capture.left - content.left + x * capture.width) / content.width
contentY = (capture.top - content.top + y * capture.height) / content.height
```

Both tools use an even crop origin and sides of at least 32 pixels. See [crop alignment and change detection](#visual-feedback-after-input).

Callers that must keep the raw whole-frame meaning of `x`/`y` can pass
`"coordinateSpace": "source"` to `move_mouse` or absolute `click_mouse`.

Relative mouse movement never uses the content area.

### Media sessions

MCP controls real-time media; it does not carry Opus packets. Create a
short-lived session, then establish WebRTC media tracks using the returned
token and signaling path.

New agents should call the token-free `media_session_help` tool first. It
returns the versioned integration contract: capability request, WebSocket
offer/answer/ICE envelope, speaker and microphone track directions, lifecycle,
and security constraints. This lets an agent build a WebRTC client without
depending on repository source or a debugging utility.

`media_session_create` accepts `speakerReceive`, `micSend`, and optional
`videoReceive`. It returns an opaque token, expiry, and an audio-only signaling
path such as `/api/media/audio/webrtc?media_session=<token>` (or the legacy
video signaling endpoint when video is requested). The agent establishes WebRTC and
uses its audio media track for speaker receive and microphone send.

Use `media_session_status` to inspect a token and `media_session_close` to
revoke it. Tokens are scoped to their requested capabilities and expire within
ten minutes. Do not use the MCP API key as a WebRTC credential.

For transcription or conversation, the agent receives speaker audio through
its WebRTC media session and handles segmentation, ASR, response generation,
and TTS `micSend` playback. Configure any ASR service in the agent runtime.

The audio-only signaling endpoint is a WebSocket. Send each line below as a
separate JSON message.

```jsonl
{"event":"offer","data":"<JSON-encoded RTCSessionDescription>"}
{"event":"candidate","data":"<JSON-encoded RTCIceCandidateInit>"}
```

The server replies with `answer` and `candidate` messages in the same envelope.
`speakerReceive` adds one server-to-client Opus track; `micSend` permits one
client-to-server Opus microphone track delivered to the UAC2 gadget.

## Curl Smoke Test

The commands below validate the endpoint without issuing keyboard or mouse
actions. Replace the host and key first.

```bash
HOST='https://<device-ip-or-host>'
KEY='<mcp_api_key>'
OUT='/tmp/NanoKVM-Go-mcp-test'
mkdir -p "$OUT"

curl -k -sS -D "$OUT/init.headers" -o "$OUT/init.sse" -X POST \
  -H "Authorization: Bearer $KEY" \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  --data '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"curl-smoke","version":"0.1"}}}' \
  "$HOST/api/mcp"

SESSION_ID="$(awk 'tolower($1)=="mcp-session-id:" {gsub("\r","",$2); print $2}' "$OUT/init.headers" | tail -n1)"
echo "SESSION_ID=$SESSION_ID"
sed -n '1,40p' "$OUT/init.sse"
```

Expected:

- HTTP status `200`.
- Response header `mcp-session-id`.
- SSE body with [server information and operating instructions](#tool-discovery-and-client-refresh).

Send the initialized notification:

```bash
curl -k -i -X POST \
  -H "Authorization: Bearer $KEY" \
  -H "Mcp-Session-Id: $SESSION_ID" \
  -H 'Mcp-Protocol-Version: 2025-03-26' \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  --data '{"jsonrpc":"2.0","method":"notifications/initialized","params":{}}' \
  "$HOST/api/mcp"
```

Expected: HTTP status `202`.

List tools:

```bash
curl -k -sS -D "$OUT/tools-list.headers" -o "$OUT/tools-list.sse" -X POST \
  -H "Authorization: Bearer $KEY" \
  -H "Mcp-Session-Id: $SESSION_ID" \
  -H 'Mcp-Protocol-Version: 2025-03-26' \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  --data '{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}' \
  "$HOST/api/mcp"

grep -Eo '"name":"[^"]+"' "$OUT/tools-list.sse"
```

Expected built-in tools, plus the eight [memory tools](#switches-and-tool-availability) when available.

```text
cancel_type_text
click_mouse
input_status
media_session_close
media_session_create
media_session_help
media_session_status
move_mouse
preflight_text
press_keys
screenshot
scroll_mouse
type_text
type_text_status
wait_for_screen
```

Capture a screenshot:

```bash
curl -k -sS -D "$OUT/screenshot.headers" -o "$OUT/screenshot.sse" -X POST \
  -H "Authorization: Bearer $KEY" \
  -H "Mcp-Session-Id: $SESSION_ID" \
  -H 'Mcp-Protocol-Version: 2025-03-26' \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  --data '{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"screenshot","arguments":{"quality":75,"timeoutMs":5000}}}' \
  "$HOST/api/mcp"

grep -Eo '"mimeType":"image/jpeg"|"ok":true|"width":[0-9]+|"height":[0-9]+|"size":[0-9]+' "$OUT/screenshot.sse"
```

Expected:

- HTTP status `200`.
- `mimeType` is `image/jpeg`.
- Metadata includes `ok:true`, `width`, `height`, and `size`.

If you plan to run the [control examples](#control-tool-examples), keep the
session open until you finish. Then close the session.

```bash
curl -k -i -X DELETE \
  -H "Authorization: Bearer $KEY" \
  -H "Mcp-Session-Id: $SESSION_ID" \
  -H 'Accept: application/json, text/event-stream' \
  "$HOST/api/mcp"
```

Expected: HTTP status `204`.

## Control Tool Examples

These commands send real input to the remote host. Use them only when the
remote machine is in a safe test state.

Type text:

```bash
curl -k -i -X POST \
  -H "Authorization: Bearer $KEY" \
  -H "Mcp-Session-Id: $SESSION_ID" \
  -H 'Mcp-Protocol-Version: 2025-03-26' \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  --data '{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"type_text","arguments":{"text":"NanoKVM-Go MCP test 123","delayMs":30}}}' \
  "$HOST/api/mcp"
```

Move mouse to the center:

```bash
curl -k -i -X POST \
  -H "Authorization: Bearer $KEY" \
  -H "Mcp-Session-Id: $SESSION_ID" \
  -H 'Mcp-Protocol-Version: 2025-03-26' \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  --data '{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"move_mouse","arguments":{"mode":"absolute","x":0.5,"y":0.5}}}' \
  "$HOST/api/mcp"
```

Left click at the current pointer:

```bash
curl -k -i -X POST \
  -H "Authorization: Bearer $KEY" \
  -H "Mcp-Session-Id: $SESSION_ID" \
  -H 'Mcp-Protocol-Version: 2025-03-26' \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  --data '{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"click_mouse","arguments":{"button":"left","clicks":1}}}' \
  "$HOST/api/mcp"
```

Scroll:

```bash
curl -k -i -X POST \
  -H "Authorization: Bearer $KEY" \
  -H "Mcp-Session-Id: $SESSION_ID" \
  -H 'Mcp-Protocol-Version: 2025-03-26' \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  --data '{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"scroll_mouse","arguments":{"deltaY":-3}}}' \
  "$HOST/api/mcp"
```

Safe key press example:

```bash
curl -k -i -X POST \
  -H "Authorization: Bearer $KEY" \
  -H "Mcp-Session-Id: $SESSION_ID" \
  -H 'Mcp-Protocol-Version: 2025-03-26' \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  --data '{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"press_keys","arguments":{"keys":["ShiftLeft"],"holdMs":50}}}' \
  "$HOST/api/mcp"
```

Use a short delay between rapid tool calls. The server has a small per-tool
rate limit to protect the HID and screenshot paths.

## Compare tool selection after an upgrade

Use a scratch desktop with a keyboard layout that supports accents on both
sides. For each build, use the same client, model, starting screen and Memory
Fabric setting. Start a fresh session without personal skills or tool hints.

> Open a blank editor, type “Montréal, Québec” and verify the text.

Record each tool, its arguments and the number of calls. Count a separate
screenshot as redundant only if the client already had a clear, current view.
Check the final text for accents and duplicates. Repeat with a test harness
that times out the capture after typing. Expect a fresh screenshot before
any further input. Keep the prompt unchanged for both runs.

## Troubleshooting

| Symptom | Meaning | Fix |
| --- | --- | --- |
| `307 Temporary Redirect` | HTTP was redirected to HTTPS. | Use `https://<device>/api/mcp`. |
| `curl: (60) SSL certificate problem` | The device certificate is self-signed. | Use `curl -k` for tests or trust the certificate. |
| `401 invalid MCP API key` | Missing key, wrong key, or missing `Bearer ` prefix. | Use `Authorization: Bearer <mcp_api_key>`. |
| `403 MCP service is disabled` | The AI MCP switch is off. | Enable `Settings > AI > MCP Service`. |
| A memory/OCR tool is absent | Memory Fabric is off, starting, unavailable, or its local contract failed validation. | Enable both switches and check the local Memory Fabric service; do not expose port 8742. |
| `GET requires an Mcp-Session-Id header` | Raw GET is not a complete MCP request. | Run `initialize` first or use a real MCP client. |
| `session not found` | The session id is missing, expired, wrong, or from another server restart. | Re-run `initialize` and use the new `mcp-session-id`. |
| Tool returns a rate limit error | Calls are too close together. | Wait briefly and retry. |

## Security Notes

- Anyone with the MCP API key can use control/media tools and, when Memory Fabric is
  enabled, read memory and OCR-derived screen context.
- Keep the service disabled when not in use.
- Regenerate the key if it may have been exposed. Existing clients must be
  updated after regeneration.
- Restrict network access to the device. Do not expose `/api/mcp` directly to
  untrusted networks.
