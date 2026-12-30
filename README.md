# NanoKVM-Go Nomad

[中文](README.zh.md) · [Download a build](https://github.com/maxhabra/NanoKVM-go-Nomad/releases/latest) · [Installation](#install-a-nomad-build) · [Webcam setup and calibration](docs/remote-webcam.md) · [Changelog](CHANGELOG.md) · [MCP improvements](#mcp-improvements)

## About

Nomad is a fork of Sipeed’s NanoKVM-Go for digital nomads who leave a workstation connected to a **NanoKVM Go+** and use it from a browser while traveling. The workstation sends its screen to you. Nomad also sends your laptop or phone camera in the other direction, so you can join a call on the workstation using the camera you have with you.

This repository contains the source and offline builds for the **Go+ running firmware v1.0.10**. The comparison below uses Sipeed’s 0.2.7 codebase as its starting point. [Official Sipeed project](https://github.com/sipeed/NanoKVM-Go)

## New Features

- **USB webcam sharing.** Present a browser camera to the workstation as a 720p USB webcam. The stream adapts to the available upload bandwidth and reports live delivery statistics.
- **Target keyboard layouts.** Choose from 11 layouts for dashboard Paste and MCP text entry, including Canadian French, Canadian Multilingual Standard and Microsoft Pinyin.
- **[Additional Compatability](#additional-compatability).** Web Paste and MCP can substitute common punctuation and spaces that the selected keyboard layout cannot type. This setting is on by default for all 11 layouts.
- **USB endpoint management.** See how many of the Go+’s seven USB IN endpoints are available. The mouse uses one endpoint by default.
- **[Nomad update notifications](#install-a-nomad-build).** A blue dot on Settings alerts you to new releases. **Check for Updates** shows which source has an update and links to the latest stable Nomad build on GitHub.

## Improvements

- **[Keyboard input](#keyboard-and-mcp).** Canadian Multilingual Standard now types curly quotes, `œ` and more accented letters directly. If a message still contains unsupported characters, Nomad lists all their Unicode values before sending any keys.
- **Menu bar.** Click an icon for its everyday action and hover for secondary controls. Active icons show what is running. Screen brings view-only mode, cropping and EDID selection together.
- **Activate on Connect.** Set up each browser to start audio playback, microphone sharing, webcam sharing or Mouse Jiggler independently when it connects.
- **[Mouse Jiggler](#mouse-jiggler).** The idle interval increased from 30–60 to **60–90 seconds**. The Go+ now uses short nudges even when all viewers disconnect. You can set, pause and resume the timer from the menu bar.
- **MCP mouse control.** [Clicks at the current pointer](docs/mcp-usage.md#click_mouse) and [scrolling](docs/mcp-usage.md#scroll_mouse) use the active USB mouse. With a single absolute mouse, position the pointer once with `move_mouse`. MCP can reuse that point as long as the pointer stays there.
- **Display profiles.** Each of Sipeed’s five display modes now advertises a distinct monitor identity. The selected EDID supplies the name and timing together.
- **USB device names.** Advanced settings let you name the webcam and USB configuration. The composite device, audio, storage and camera have updated defaults.
- **Offline updates.** A single Nomad bundle installs the application and matching webcam-enabled kernel. The dashboard and update screen show the Nomad build.

## MCP improvements

### Build #2 vs. Build #3 on Windows

**Codex finished a travel expense report 73 seconds sooner with 30 fewer MCP calls.** It used Calculator to check the balance, edited the report in Notepad and cancelled Save As. Both runs produced the correct report without user intervention.

Build #3 returned **19 of 20 images with the action** through [`observe`](#mcp-visual-feedback). Only the initial desktop check needed a separate screenshot. Codex chose fixed delays for all 19 observations.

| Windows workflow | Build #2 | Build #3 (MCP v1.4.1) | Change |
| --- | ---: | ---: | ---: |
| Elapsed time | 4 min 22 s | **3 min 09 s** | −27.9% |
| Time in MCP calls, measured by the client | 141.001 s | 97.283 s | −31.0% |
| MCP calls | 54 | **24** | −55.6% |
| Standalone screenshot requests | 26 | **1** | −96.2% |
| Failed calls | 2 | 0 | −2 |
| Total model tokens, including cached input | 1,753,331 | **1,379,759** | −21.3% |
| ↳ Cached input | 1,686,523 | 1,312,747 | −22.2% |
| ↳ Uncached input | 63,725 | 64,334 | +1.0% |
| ↳ Output | 3,083 | 2,678 | −13.1% |

Codex counted tokens across all model requests through the final time check, excluding the benchmark write-up. The reduction came almost entirely from cached input. Billing depends on the provider’s cache pricing.

[Workflow benchmark and timing breakdown](https://github.com/maxhabra/NanoKVM-go-Nomad/issues/22#issuecomment-8190768318) · One run per build on different 4K workstations with the same model and reasoning effort. The supplied text differed by one word, and Build #3 reused existing Find and Replace values.

### Tool discovery

Shorter instructions and tool descriptions kept all 15 permanent tools available. In a [separate local test](docs/mcp-discovery.md#local-model-choices) across 13 prompts, Qwen3-1.7B used **10.6% fewer prompt tokens** on average with instructions and tools together (5,630 → 5,034 from MCP v1.4.0 to v1.4.1). With only the tool list, it chose the expected next action in **11 of 13 cases**, up from 7. [Prompts and tool choices](docs/mcp-discovery.csv)

### Individual tool benchmarks

Times below are medians from a NanoKVM Go+ on a local network with a 4K desktop unless marked as simulated.

- **[Persistent HTTPS](docs/mcp-usage.md#optional-python-stdio-bridge)** cut repeat screenshot time by **46%** at 4K (561 → 303 ms) and **64%** for a 640 × 176 crop (439 → 160 ms).
- **[Visual feedback](#mcp-visual-feedback)** returned a 480 × 70 crop with the action in **one call instead of two**, cutting verification time from 802 to 519 ms.
- **Cropped action results** cut a dialog, typing and click workflow from **7 calls to 4**, taking 27% less time and sending 72% fewer JPEG bytes.
- **[Pixel clicks](docs/mcp-usage.md#click_mouse)** hit **100/100 targets** using coordinates from the returned image. Seven invalid requests sent no mouse input.
- **[Change detection](docs/mcp-usage.md#compare-a-region-before-and-after-input)** caught **18/18 dialog transitions** and reported no false changes in five controls.
- **[Screen waits](docs/mcp-usage.md#wait_for_screen)** returned a finished dialog on the first response in **60/60 simulated trials**, up from 20/60, halving client calls.
- **Streaming JPEG comparison** cut the response time for a still 4K screen from **2,311 to 635 ms**. All 20 optimized waits settled, while all five original waits timed out.
- **Timeout handling** preserved the input result and returned a verified dialog image in **20/20** Ctrl+O trials, including two that timed out.
- **[Text preflight](docs/mcp-usage.md#preflight_text)** previews unsupported characters and punctuation substitutions without sending keys. [Input status](docs/mcp-usage.md#input_status) reports saved settings, active routes and device-wide failures. [Synthetic and Go+ results](docs/mcp-input-diagnostics.md)
- **[Typing recovery](#mcp-typing-recovery)** let clients check, cancel or safely retry a paste. Retries during and after a real disconnect left **exactly 1,024 characters** in Notepad.
- **[Session recovery](docs/mcp-usage.md#optional-python-stdio-bridge)** restored reads after a dropped reply and an expired session. The bridge replayed **zero** clicks, shortcuts or pastes.
- **[Tool guidance](docs/mcp-usage.md#tool-discovery-and-client-refresh)** helped a local model choose a full recovery screenshot in **12/12** required tool choices, up from 0/12.

**Tests and benchmark results**

- **Input and captures** · [Clicks](https://github.com/maxhabra/NanoKVM-go-Nomad/issues/21#issuecomment-7924893626) · [Visual feedback](https://github.com/maxhabra/NanoKVM-go-Nomad/issues/21#issuecomment-7926761237) · [Crop and workflow benchmarks](https://github.com/maxhabra/NanoKVM-go-Nomad/issues/21#issuecomment-7927887337) · [P0 summary](https://github.com/maxhabra/NanoKVM-go-Nomad/issues/21#issuecomment-7928660251) · [Discovery](https://github.com/maxhabra/NanoKVM-go-Nomad/issues/22#issuecomment-8038670515) · [Typing and model trials](docs/mcp-typing-recovery.md)
- **P1.4** · [Disconnect tests](https://github.com/maxhabra/NanoKVM-go-Nomad/issues/23#issuecomment-8039607859) · [Client guidance](https://github.com/maxhabra/NanoKVM-go-Nomad/issues/23#issuecomment-8040119366) · [Input and capture review](https://github.com/maxhabra/NanoKVM-go-Nomad/issues/23#issuecomment-8041401947)
- **Screen waits** · [Original tests](docs/mcp-screen-wait.md) · [4K and HTTPS comparisons](docs/mcp-screen-wait-optimized.md) · [Failure tests and 30-minute soak](docs/mcp-screen-wait-optimized.md#failure-tests-for-23)
- **Trial data (CSV)** · [Synthetic](docs/mcp-screen-wait.csv) · [Hardware](docs/mcp-screen-wait-live.csv) · [Optimized synthetic](docs/mcp-screen-wait-optimized-synthetic.csv) · [Optimized hardware](docs/mcp-screen-wait-optimized-live.csv) · [HTTPS](docs/mcp-screen-wait-transport.csv) · [Controls](docs/mcp-screen-wait-checks.csv)
- **v1.3.2 data (CSV)** · [Dialog trials](docs/mcp-screen-wait-v132-live.csv) · [4K soak](docs/mcp-screen-wait-v132-soak.csv) · [Server memory](docs/mcp-screen-wait-v132-memory.csv)

## Bug Fixes

- **MCP clicks.** Normalized clicks require absolute mode and both `x` and `y`. Zero is valid on either axis. A right-click at a point now presses only the right button.
- **Mouse Jiggler and MCP.** Successful keyboard, mouse, stylus or touch input restarts the idle wait. Screenshots and rejected requests leave it unchanged.
- **Windows device detection.** The five stock EDIDs shared one manufacturer and product ID. Nomad gives each profile its own monitor ID and model name for Windows to read. The webcam also advertises its own USB interface name. Windows can display a separately stored friendly name for that device. [How Windows chooses the display name](https://learn.microsoft.com/en-us/windows-hardware/drivers/install/devpkey-name--device-instance-)
- **Chrome viewer resizing.** Opening, closing or dragging Chrome’s side panel resizes the remote screen to fit the available width. The viewer previously mistook the width change for page zoom.
- **Input with multiple viewers.** Switching the USB pointer layout briefly reconnects USB. Other open dashboards now pick up the new layout and resume sending input.
- **Webcam startup and recovery.** The dashboard reports when the Go+ receives no frames during startup. Bitrate can recover on an improving link even if the source camera has reached its frame-rate limit.
- **USB configuration recovery.** If the host fails to configure the webcam after a switch, the Go+ restores its base USB profile. Failed USB identity changes roll back the saved settings.
- **Menu auto-hide.** Closing Settings with the mouse resumes the five-second hide timer when the pointer is outside the bar. Keyboard focus on the bar keeps it visible.

## Details

### Webcam and microphone

1. Open the dashboard over HTTPS. Under **Settings → Device**, turn off USB display mode, check that two USB IN endpoints are free, then enable **Webcam**. Eject and detach mounted virtual media first. Changing the device setting briefly reconnects USB.
2. Click **Webcam** to share your default camera, or open its menu to choose a source. Grant camera access in the browser. One browser can publish at a time. Use **Microphone** separately if the call also needs your voice.
3. Select the USB camera in the workstation’s calling app. The browser sends JPEG frames over a secure WebSocket. The Go+ presents them as a standard **1280 × 720 MJPEG USB Video Class (UVC) camera at up to 30 fps**.

Calibration starts at **8 Mbps and 25 fps**. After a one-second warmup, the browser samples five two-second windows. While streaming, it adjusts JPEG bitrate and frame rate within **2–10 Mbps** and **15–30 fps** using missed upload opportunities, queue growth and upload delay. The menu shows received bitrate, acknowledged frames per second and upload delay during calibration and streaming. **Ready** shows the calibrated targets while the workstation is idle. [Webcam controller and statistics](docs/remote-webcam.md)

Browsers that support background workers can capture and encode frames in a worker. Safari and other WebKit browsers can use a video element for capture. Stopping sharing or closing the dashboard releases your camera and returns the USB video to black. The Go+ remembers its Webcam device setting across reboots. Turn that setting off to free its two endpoints.

### Menu bar and connection preferences

| Control | Click the icon | Open the menu |
| --- | --- | --- |
| Screen | Toggle view-only Preview. A red eye means remote input is paused. | Select an EDID or change cropping. |
| Volume | Mute or restore the last audible level. | Adjust the playback volume. |
| Webcam | Start or stop sharing your camera. | Choose a source or check stream statistics. |
| Microphone | Start or stop sharing your microphone. | — |
| Mouse Jiggler | Start, pause or resume movement. | Set the timer or check the time left. |
| Terminal | Open the Go+ terminal in a new tab. | — |

Hover to open a menu with a mouse, or tap its arrow on a touchscreen. Under **Settings → Appearance**, **Show icon** controls shortcut visibility on the Go+. **Activate on Connect** saves a separate preference in each browser for Volume, Microphone, Webcam and Mouse Jiggler. A hidden shortcut can still start on connect. If you hide an active camera or microphone, its Appearance row offers **Stop sharing**. Using a shortcut during a session leaves the next connection’s preference intact.

### Mouse Jiggler

Enable **Show icon** for Mouse Jiggler under **Settings → Appearance** to add it to a fresh menu bar. Choose relative or absolute movement under **Settings → Device → Mouse Jiggler**.

**For a 30-minute run**, hover over the Mouse Jiggler icon, click the time beside **remaining**, type `30m` and press **Enter**. Click the icon to start. You can also click outside the field to save or press **Esc** to cancel.

Use `h`, `m` and `s` in that order, or enter a duration as `HH:mm:ss`. A number alone means **hours**, so `30` means 30 hours.

| Type | Duration |
| --- | --- |
| `3h` or `3` | 3 hours |
| `30m` or `00:30:00` | 30 minutes |
| `55s` or `00:00:55` | 55 seconds |
| `1h30m` or `90m` | 1 hour 30 minutes |
| `1h 30m 15s` or `01:30:15` | 1 hour 30 minutes 15 seconds |
| `0` or `00:00:00` | Unlimited (∞) |

- **Pause and resume.** Click the icon to pause. Click it again in the same tab to resume. If you pause a 30-minute timer after 10 minutes, you’ll have `00:20:00` left. Saving a different duration replaces the time left.
- **While off or paused.** A new or reloaded tab defaults to **8 hours** (`08:00:00`). Only the tab that paused the timer remembers the time left until you reload or close it.
- **While running.** New viewers see the live countdown. **Activate on Connect** leaves an active timer alone. The Go+ keeps counting after you close the browser and preserves the deadline across reboots.

While enabled, the Go+ waits **60 seconds** without keyboard or pointer input, then adds a random **0–30 seconds** before a short nudge. The same **60–90 second** interval applies with or without a viewer.

Successful keyboard, mouse, stylus and touch reports from the web viewer or MCP restart the idle wait. Holding a mouse button, pen tip or finger down also prevents nudges. Taking a screenshot, connecting a viewer or reading status leaves the timer alone. The run still ends at its original deadline.

### Screen, cropping and EDID

**Screen → Cropping** changes the part of the incoming picture you see. **Auto** detects black borders, **Manual** lets you draw and save a region or select a resolution, and **Off** restores the full frame. Absolute pointer input follows the visible content.

**Screen → EDID** and **Settings → Screen → EDID** change what the workstation sees as its connected monitor. Choose the resolution and refresh rate in either menu. The profile carries the corresponding manufacturer, product ID and model name.

| Display mode | Monitor reported by the Go+ |
| --- | --- |
| 1920 × 1080 at 60 Hz | Dell U2414H |
| 2560 × 1440 at 60 Hz | Dell S2716DG |
| 3440 × 1440 at 60 Hz | Dell U3415W |
| 3840 × 2160 at 30 Hz | Dell P2415Q |
| 3840 × 2160 at 50 Hz | Acer XV273K |

To use a different monitor identity, upload an EDID `.bin` under **Screen → EDID** and select it. An upgrade preserves the selected profile and retires the old standalone **Monitor Name** override.

### Keyboard and MCP

Under **Keyboard → Keyboards**, select the layout active on the workstation and leave Caps Lock off. The submenu shows the current selection and includes **Show virtual keyboard**. The Go+ saves one target layout for both **Keyboard → Paste** and the MCP tool `type_text`. For example, selecting **French → Canadian Multilingual Standard** makes both send the keystrokes for accented text on that layout.

| Language | Target layouts |
| --- | --- |
| English | US (default), UK |
| French | Canada, France, Canadian Multilingual Standard |
| German and Spanish | Germany, Spain |
| Chinese | Simplified Chinese · Microsoft Pinyin |
| Russian | Standard Windows ЙЦУКЕН |
| Persian | Persian, Persian (Standard, ISIRI 9147) |

Match the **physical keyboard layout on the target**, including on phones and tablets. The keyboard on the computer running the browser can differ. Nomad never switches the target layout.

- **Canadian French** uses AltGr+2 for `@`. It has a straight apostrophe `'` and no native `’`.
- **Canadian Multilingual Standard** uses Shift+2 for `@`. Select it when Right Ctrl selects the extra character group. Right Ctrl+Shift+B produces `’`, so `C'est l’été.` keeps both apostrophes. This layout cannot type an exact em dash or emoji.

#### Additional Compatability

Open **Keyboard → Keyboards** to find **Additional Compatability** directly below the current layout. The Go+ remembers this setting across layout changes and restarts. It applies to **Keyboard → Paste** and MCP `type_text`.

Nomad tries the original character first. With the checkbox selected (the default), it tries these substitutions only when the selected layout can type the replacement.

| Unsupported character | Replacement |
| --- | --- |
| `‘` `’` `‚` | Straight apostrophe `'` |
| `“` `”` `„` | Straight double quote `"` |
| En dash `–` or em dash `—` | Hyphen `-` |
| Ellipsis `…` | Three periods `...` |
| Non-breaking space (U+00A0) or narrow non-breaking space (U+202F) | Ordinary space |

For example, paste `C’est déjà l’été.` with **Canadian French** selected. Nomad types `C'est déjà l'été.` and reports two replacements. **Canadian Multilingual Standard** preserves both curly apostrophes. Web Paste shows the replacement count in a notification. MCP returns it as `replacedCount`.

**Clear the checkbox for passwords, commands or other text that must match exactly.** If the selected layout cannot type a character, Nomad rejects the whole message before typing.

#### Input limits and MCP setup

Both text-entry paths accept up to 1,024 characters per request and validate the entire string before typing. If any characters remain unsupported, Nomad lists their Unicode values and sends no keys. A newline sends Enter and a tab sends Tab. The Pinyin profile requires Microsoft Pinyin in Chinese mode with Full Pinyin and V-mode enabled on the workstation. It can enter mixed Chinese and Latin text using printable characters in the Unicode Basic Multilingual Plane.

Sipeed provides the optional MCP service for screen capture and input. Enable **Settings → AI → MCP Service** and connect your client to `https://<device>/api/mcp` with the generated API key. Nomad’s `type_text` uses the saved layout. Use `press_keys` for physical key combinations. Memory and OCR tools require the separate **Memory Fabric** setting. [MCP setup, tools and examples](docs/mcp-usage.md)

#### MCP typing recovery

With MCP server v1.2.0 or later, generate a fresh `operationId` before sending a long `type_text` call. If the connection drops, reconnect and call `type_text_status` with that ID. Use `cancel_type_text` to stop, then inspect the field. IDs survive reconnects for ten minutes after typing ends and disappear on server restart. [Examples and recovery limits](docs/mcp-usage.md#typing-recovery)

In three simulated retries of a 1,024-character block, protection cut USB keyboard reports from 4,096 to 2,048 each time. On a Go+, retries during and after a real disconnect left exactly 1,024 characters in Notepad. The default stays at 30 ms per report. [Results and shorter delay tests](docs/mcp-typing-recovery.md)

In a [local model test](docs/mcp-typing-recovery.md#client-guidance), a client required to choose a tool selected a full screenshot in 12 of 12 recovery cases after the guidance update, up from 0 of 12. When the model could answer in prose, it requested the screenshot in 6 of 12 cases. Clients should save the ID themselves and check status after a lost reply.

#### MCP visual feedback

Add `"observe": {}` to `click_mouse`, `press_keys` or `type_text` to get a fresh JPEG of the full content area. Omit it to keep the original response. This works with Memory Fabric disabled.

With MCP v1.3.0, `press_keys` can send Ctrl+O once and return the file dialog after the screen changes and stays quiet for 200 ms.

```json
{"keys":["ControlLeft","KeyO"],"observe":{"waitFor":"settled"}}
```

Use `"waitFor":"change"` for the first visible difference. To wait without sending input, call [`wait_for_screen`](docs/mcp-usage.md#wait_for_screen). Check `wait.status` and inspect the returned image even on timeout. Never repeat a shortcut to get another frame. [Synthetic comparison](docs/mcp-screen-wait.md)

To check just one field, set `x`, `y`, `w` and `h` inside `observe` in pixels relative to the top left of the content area. Absolute clicks still use normalized coordinates. For a one-shot observation the defaults are a 150 ms delay after input, JPEG quality 85 and a 2,000 ms timeout that includes the delay.

To click a pixel in a screenshot or observation, use [`click_mouse` in capture mode](docs/mcp-usage.md#click_mouse) with its `captureId`, `pixelX` and `pixelY`. Use the original JPEG pixels in the same MCP session within 120 seconds. Both tools align crops identically. Set `observe.detectChange` to compare the region before and after input. A visible change alone cannot confirm completion.

**Check input and capture separately.** A successful input result confirms that Nomad sent the input. If `structuredContent.observation.ok` is false or the image shows a transition, use `screenshot` to check the screen before repeating the action. [Crop examples, timing options and capture metadata](docs/mcp-usage.md#visual-feedback-after-input)

##### MCP performance at 4K

When you know where to look, request a crop with the action. In a Go+ test, this cut verification from **two calls to one** and took **35% less time** than requesting the same crop separately. The combined call was faster in all 12 rounds.

| How the client checked the result | MCP calls | Median time | Median JPEG size |
| --- | ---: | ---: | ---: |
| Action, then full screenshot | 2 | 912 ms | 567,802 bytes |
| Action, then cropped screenshot | 2 | 802 ms | 3,540 bytes |
| Action with cropped `observe` | 1 | 519 ms | 3,540 bytes |

Compared with a separate full screenshot, the combined call took **43% less time**. The 480 × 70 crop reduced image data by **99.4%**. Larger crops save less.

The test used MCP server v1.1.0, a 3840 × 2160 display, Memory Fabric enabled, JPEG quality 85 and a 150 ms delay. Each method ran 12 times in rotating order. Empty `type_text` requests isolated capture and communication time without sending keystrokes. These measurements exclude model processing.

The [v1.1.0 guidance](docs/mcp-usage.md#tool-discovery-and-client-refresh) helps clients find this existing option. All three action descriptions now mention `observe`, and the server provides five examples. The timings compare workflows on the same version. They do not measure how often an AI chooses each one.

### USB devices and pointer modes

**Settings → Device** shows used and free USB IN endpoints. By default, the keyboard and mouse use one endpoint each, leaving five available. The webcam needs two, virtual audio needs one, and a virtual network interface needs two, so all three fit together. Turning off **Mouse → Mouse mode → Use one USB pointer endpoint** adds a second pointer endpoint.

In single-endpoint mode the Go+ exposes only the selected pointer. Switching layouts affects all viewers. Mouse Jiggler uses the available mouse and is unavailable in stylus-only or touch-only layouts. [USB pointer modes](docs/kvmgo-device-usb-hid.md)

Under **Settings → Device → Advanced**, the composite USB device and audio function default to **Logitech P710e**, storage uses Logitech drive names, and **USB Webcam Name** defaults to **Anker Powerconf C200**. Saved overrides take precedence. The webcam name takes effect the next time Webcam is enabled or the Go+ restarts. **USB Configuration Name** is optional.

### Install a Nomad build

**Settings → Check for Updates** shows the installed firmware, Sipeed base version and Nomad build. Each source has its own **Update available** label and lists compatible firmware when known.

- **Official Sipeed** checks the configured update server and respects **Preview Updates**. If you use a custom server, the row is labeled **Custom Update Server**. Installing an official update may replace Nomad and remove its features. The dashboard asks you to confirm before installation.
- **Nomad** checks the latest stable GitHub release. It compares the base version first, then the build number when the base versions match. The device caches successful checks for five minutes. Checking never downloads an update package.

If a source shows **Unavailable**, you can still check the other result and use **Offline update**. To install Nomad manually, follow these steps.

1. Check the Go+ firmware requirement in the release notes and download the matching offline update. Leave the `.tar.gz` compressed. [Latest Nomad release](https://github.com/maxhabra/NanoKVM-go-Nomad/releases/latest)
2. Open **Settings → Check for Updates → Offline update** and upload the bundle. For an unsigned bundle, temporarily turn off **Update signature verification**.
3. Reboot the Go+, restore signature verification if you disabled it, and confirm the Nomad build on the update screen.

The installer checks the model, firmware and boot layout. When replacing the kernel, it saves a backup of the previous image. [Build and packaging guide](docs/build-packaging.md#nomad-go-offline-bundle) · [Sipeed user guide](https://wiki.sipeed.com/hardware/en/kvm/NanoKVM_Go/user_guide.html) · [License](LICENSE)
