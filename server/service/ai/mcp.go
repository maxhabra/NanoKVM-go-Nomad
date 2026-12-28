package ai

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"NanoKVM-Server/service/media"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Version the MCP tool surface independently of firmware and the MCP protocol.
const mcpServerVersion = "v1.4.0"

const mcpInstructions = `Control the remote computer via USB keyboard and mouse. Use screenshot for a live HDMI view when the target or focus is uncertain. Memory Fabric tools, when listed, read stored history and OCR that may be stale.
Reuse a verified view and group predictable input while focus is stable. Skip observation for predictable intermediate actions. For navigation, dialogs or important edits, add observe to press_keys, click_mouse or type_text. Inspect the returned JPEG directly. If it verifies the task, stop. Crop only known regions. Use click_mouse in capture mode for pixels in that image.
For a delayed dialog use observe.waitFor="settled" to wait for change then stability, or "change" for the first difference. For an ongoing transition use wait_for_screen without input. Inspect wait.status and the image even on timeout.
Success confirms dispatch only. If the image is missing or still changing, use screenshot. Never repeat input to get an image.
Use input_status for saved settings, active routes and device-wide failures. For uncertain characters or exact punctuation, use preflight_text before type_text. Stop on unsupported characters or, for exact text, any substitutions. Skip preflight for routine typing.
Before a long or retryable type_text, save a fresh operationId. If the reply is lost, call type_text_status with that ID first. While running, keep focus and wait, or use cancel_type_text to stop. If interrupted, untracked or unknown, inspect the field with screenshot before correcting it. Never replay blindly.`

const (
	defaultTypeDelayMS  = 30
	defaultHoldMS       = 50
	defaultClickDelayMS = 50
	maxTypeTextRunes    = 1024
)

type TypeTextParams struct {
	OperationID string             `json:"operationId,omitempty" jsonschema:"For a long paste generate and save a unique random ID before sending. Omit for unprotected input. Use only with the same text and options. Expires 10 minutes after typing ends or on server restart."`
	Text        string             `json:"text" jsonschema:"Up to 1024 Unicode code points. Newline sends Enter and tab sends Tab."`
	DelayMS     int                `json:"delayMs,omitempty" jsonschema:"Milliseconds between USB keyboard reports. Omitted or nonpositive uses 30, capped at 1000. Use observe.delayMs for capture timing."`
	Observe     *ObservationParams `json:"observe,omitempty"`
}

type ActionResult struct {
	OK          bool              `json:"ok"`
	Observation *ScreenshotResult `json:"observation,omitempty"`
}

type TypeTextResult struct {
	TypingProgress
	Observation *ScreenshotResult `json:"observation,omitempty"`
	Skipped     string            `json:"skipped,omitempty"`
}

// Status and cancellation never return images, even for a paste with observe.
type TypingProgress struct {
	OperationID      string `json:"operationId,omitempty"`
	Status           string `json:"status,omitempty"`
	Total            int    `json:"total,omitempty"`
	Reason           string `json:"reason,omitempty"`
	NextStep         string `json:"nextStep,omitempty"`
	PartialCharacter bool   `json:"partialCharacter,omitempty"`
	CancelRequested  bool   `json:"cancelRequested,omitempty"`
	ReleaseFailed    bool   `json:"releaseFailed,omitempty"`
	ExpiresAt        string `json:"expiresAt,omitempty"`
	Typed            int    `json:"typed"`
	SkippedCount     int    `json:"skippedCount"`
	ReplacedCount    int    `json:"replacedCount,omitempty"`
}

type PressKeysParams struct {
	Keys    []string           `json:"keys" jsonschema:"One simultaneous chord of KeyboardEvent.code names, e.g. [\"ControlLeft\",\"KeyN\"]. Up to six non-modifiers."`
	HoldMS  int                `json:"holdMs,omitempty" jsonschema:"Milliseconds to hold the chord. Omitted or nonpositive uses 50, capped at 1000."`
	Observe *ObservationParams `json:"observe,omitempty"`
}

type MoveMouseParams struct {
	Mode            string  `json:"mode" jsonschema:"absolute uses x and y, relative uses deltaX and deltaY. Choose a mode supported by the USB mouse."`
	X               float64 `json:"x,omitempty" jsonschema:"Absolute only. Fraction of full width from the left, 0..1 (never pixels)."`
	Y               float64 `json:"y,omitempty" jsonschema:"Absolute only. Fraction of full height from the top, 0..1 (never pixels)."`
	DeltaX          int     `json:"deltaX,omitempty" jsonschema:"Relative only. Signed USB motion, positive moves right. Host acceleration may apply."`
	DeltaY          int     `json:"deltaY,omitempty" jsonschema:"Relative only. Signed USB motion, positive moves down. Host acceleration may apply."`
	CoordinateSpace string  `json:"coordinateSpace,omitempty" jsonschema:"Absolute only. Use content (default, full content area) or source (whole captured frame)."`
}

type ClickMouseParams struct {
	CaptureID       string             `json:"captureId,omitempty" jsonschema:"Capture only. Copy captureId from screenshot, wait_for_screen or observation in this MCP session within 120 seconds. Refresh if the target moved."`
	PixelX          *int               `json:"pixelX,omitempty" jsonschema:"Zero-based column in the original returned JPEG, before client resizing."`
	PixelY          *int               `json:"pixelY,omitempty" jsonschema:"Zero-based row in the original returned JPEG, before client resizing."`
	Button          string             `json:"button" jsonschema:"left or right. Pointer clicks also support middle, back and forward"`
	Clicks          int                `json:"clicks,omitempty" jsonschema:"number of clicks (default 1, clamped to 1..5)"`
	Mode            string             `json:"mode,omitempty" jsonschema:"capture requires captureId, pixelX and pixelY. absolute requires both x and y. Omit mode or use relative to click the current pointer without coordinates"`
	X               *float64           `json:"x,omitempty" jsonschema:"required only for absolute mode, normalized horizontal position from 0 to 1 (never pixels)"`
	Y               *float64           `json:"y,omitempty" jsonschema:"required only for absolute mode, normalized vertical position from 0 to 1 (never pixels)"`
	CoordinateSpace string             `json:"coordinateSpace,omitempty" jsonschema:"absolute only. Use content (default, full screenshot content area) or source (whole captured frame)"`
	Observe         *ObservationParams `json:"observe,omitempty"`
}

func clickMouseTool() *mcp.Tool {
	schema := actionSchema(ClickMouseParams{
		Button: "left", Mode: "absolute", X: new(0.6), Y: new(0.4), Observe: &ObservationParams{},
	})
	// Pointers distinguish zero from omission in Go. Keep null invalid on the
	// wire so {"x":null} cannot turn into a click at the current pointer.
	for _, axis := range []string{"x", "y"} {
		field := schema.Properties[axis]
		field.Type, field.Types = "number", nil
		field.Minimum, field.Maximum = new(0.0), new(1.0)
	}
	for _, axis := range []string{"pixelX", "pixelY"} {
		field := schema.Properties[axis]
		field.Type, field.Types = "integer", nil
		field.Minimum, field.Maximum = new(0.0), new(2147483647.0)
	}
	schema.Properties["captureId"].Pattern = `^\S+$`
	schema.Properties["mode"].Pattern = `\S`
	schema.Properties["coordinateSpace"].Pattern = `\S`
	return &mcp.Tool{
		Name: "click_mouse",
		Description: "Click a pixel in a screenshot, wait_for_screen result or observation using mode=capture, captureId and original JPEG pixelX/pixelY, even for crops. " +
			"Or use mode=absolute with both x and y normalized to 0..1 across the full content area. Both require an absolute mouse. " +
			"For the current pointer omit coordinates and captureId. On absolute-only USB, position it first with absolute move_mouse. On iPhone, right-click once first. " +
			"Include observe to verify a UI change. Omit it for predictable intermediate clicks.",
		InputSchema: schema,
	}
}

type ScrollMouseParams struct {
	DeltaY int `json:"deltaY" jsonschema:"Signed wheel steps, e.g. -3. Direction depends on the host. Zero sends no input."`
}

type ScreenshotParams struct {
	Quality   int  `json:"quality,omitempty"`
	TimeoutMS *int `json:"timeoutMs,omitempty"`
	X         int  `json:"x,omitempty" jsonschema:"Crop offset in pixels from the left of the full content area (default 0)."`
	Y         int  `json:"y,omitempty" jsonschema:"Crop offset in pixels from the top of the full content area (default 0)."`
	W         int  `json:"w,omitempty" jsonschema:"Crop width in pixels. Supply positive w and h together or omit all crop fields."`
	H         int  `json:"h,omitempty" jsonschema:"Crop height in pixels. Supply positive w and h together or omit all crop fields."`
}

// ScreenshotContentRect is a rectangle of the captured source frame in source
// pixels. It describes either the full content area or the returned image.
type ScreenshotContentRect struct {
	Left   int `json:"left"`
	Top    int `json:"top"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

type ScreenshotResult struct {
	mapping    *captureMapping
	Wait       *ScreenWaitResult `json:"wait,omitempty"`
	Change     *ScreenChange     `json:"change,omitempty"`
	OK         bool              `json:"ok"`
	RetCode    int               `json:"retCode"`
	Message    string            `json:"message"`
	SessionID  string            `json:"sessionId,omitempty"`
	CaptureID  string            `json:"captureId,omitempty"`
	CapturedAt string            `json:"capturedAt,omitempty"`
	Source     string            `json:"source,omitempty"`
	Width      int               `json:"width"`
	Height     int               `json:"height"`
	Size       int               `json:"size"`
	// SourceWidth/SourceHeight describe the whole captured frame. Width/Height
	// above stay the size of the returned image.
	//
	// Content is the full content area: the space absolute mouse coordinates live
	// in. Capture is the part of the source frame the returned image shows, which
	// is smaller than Content only after a caller crop.
	SourceWidth     int                    `json:"sourceWidth,omitempty"`
	SourceHeight    int                    `json:"sourceHeight,omitempty"`
	CoordinateSpace string                 `json:"coordinateSpace,omitempty"`
	AreaSource      string                 `json:"areaSource,omitempty"`
	AreaUpdatedAt   int64                  `json:"areaUpdatedAt,omitempty"`
	Content         *ScreenshotContentRect `json:"content,omitempty"`
	Capture         *ScreenshotContentRect `json:"capture,omitempty"`
}

type ToolOKResult struct {
	OK bool `json:"ok"`
}

type MediaSessionCreateParams struct {
	SpeakerReceive bool `json:"speakerReceive,omitempty" jsonschema:"receive the controlled host speaker/HDMI audio; NanoKVM server to client; add a recvonly Opus audio transceiver"`
	MicSend        bool `json:"micSend,omitempty" jsonschema:"send audio from the client to the controlled host UAC2 virtual microphone as a 48 kHz stereo Opus WebRTC track"`
	VideoReceive   bool `json:"videoReceive,omitempty" jsonschema:"receive the controlled host video track; uses the combined audio/video signaling endpoint"`
	TTLSeconds     int  `json:"ttlSeconds,omitempty" jsonschema:"authorization lifetime in seconds; default and maximum are 600; expiration blocks new signaling"`
}

type MediaSessionResult struct {
	ProtocolVersion string             `json:"protocolVersion"`
	SessionID       string             `json:"sessionId"`
	Token           string             `json:"token,omitempty"`
	SignalingPath   string             `json:"signalingPath"`
	ExpiresAt       string             `json:"expiresAt"`
	Capabilities    media.Capabilities `json:"capabilities"`
	Signaling       *SignalingEndpoint `json:"signaling,omitempty"`
	Audio           *AudioContract     `json:"audio,omitempty"`
	TokenUsage      *TokenUsage        `json:"tokenUsage,omitempty"`
}

type MediaSessionTokenParams struct {
	Token string `json:"token" jsonschema:"opaque media-session token returned by media_session_create; sensitive; never log it"`
}

var captureSnapshot = CaptureSnapshotContext

func newMCPServer() *mcp.Server {
	return mcp.NewServer(&mcp.Implementation{Name: "nanokvm-remote-control", Version: mcpServerVersion}, &mcp.ServerOptions{
		Instructions: mcpInstructions,
		Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{ListChanged: true}},
	})
}

func NewMCPHandler() http.Handler {
	server := newMCPServer()
	controlNames := registerTools(server, NewRemote(), newToolRateLimiter(20*time.Millisecond))
	handler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server { return server }, nil)
	return newMCPController(server, handler, newMemfabBridge(memfabToolSocketPath), getMemoryFabricEnabled, controlNames)
}

func registerTools(server *mcp.Server, remote *Remote, limiter *toolRateLimiter) map[string]struct{} {
	names := make(map[string]struct{})
	registerInputDiagnostics(names, server, remote, limiter)
	// Keep a copied discovery example harmless. A real request supplies the text.
	typingSchema := actionSchema(TypeTextParams{Text: "", Observe: &ObservationParams{}})
	typingSchema.Properties["operationId"].Pattern = typingIDPattern
	registerControlTool(names, server, &mcp.Tool{
		Name: "type_text",
		Description: "Enter new text once in the focused field. Never retype to verify. Match the configured keyboard layout to the host and keep Caps Lock off. " +
			"Use preflight_text for uncertain characters or exact punctuation. Stop on substitutions if exact text matters. Check replacedCount after typing. Unsupported text fails before input. " +
			"When asked to verify, include observe: {} in this call and inspect the returned image. Omit observe for predictable intermediate text. Save a fresh operationId for long or retryable text. For a lost reply, query type_text_status first. Only identical requests with a retained ID are deduplicated. If untracked, inspect with screenshot. Counts confirm dispatch only.",
		InputSchema: typingSchema,
	}, typeTextHandler(remote, limiter))
	registerControlTool(names, server, &mcp.Tool{
		Name:        "type_text_status",
		Description: "Check progress after a timeout or reconnect without stopping the paste or sending keys. Use the saved operationId. While running, keep focus and poll sparingly. For completed, interrupted or unknown results use screenshot if verification is needed. A partial character may already be visible.",
		InputSchema: typingIDSchema(),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, typingControlHandler(remote, limiter, false))
	registerControlTool(names, server, &mcp.Tool{
		Name:        "cancel_type_text",
		Description: "Only when explicitly asked to stop a paste, request cancellation with its saved operationId. For progress use type_text_status instead. Existing text stays. If still running, check type_text_status until it ends. Inspect with screenshot before correcting. If releaseFailed, verify keyboard state first.",
		InputSchema: typingIDSchema(),
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true},
	}, typingControlHandler(remote, limiter, true))
	registerControlTool(names, server, &mcp.Tool{
		Name: "press_keys",
		Description: "Press and release one key or shortcut. Include observe to inspect a menu, dialog or new application in the same call. For a delayed dialog use observe.waitFor=settled. " +
			"Omit it for predictable intermediate shortcuts. Use type_text for strings.",
		InputSchema: actionSchema(PressKeysParams{Keys: []string{"ControlLeft", "KeyN"}, Observe: &ObservationParams{DelayMS: new(350)}}),
	}, pressKeysHandler(remote, limiter))
	registerControlTool(names, server, &mcp.Tool{
		Name: "move_mouse",
		Description: "Position the pointer for hover or scrolling. Absolute x/y use the full content area by default, even after a crop. " +
			"For a direct click use click_mouse without a separate move.",
	}, moveMouseHandler(remote, limiter))
	registerControlTool(names, server, clickMouseTool(), clickMouseHandler(remote, limiter))
	registerControlTool(names, server, &mcp.Tool{
		Name:        "scroll_mouse",
		Description: "Scroll vertically at the current pointer. On absolute-only USB, position it first with absolute move_mouse and reposition if it moves. Check the viewport with screenshot before targeting new content.",
	}, scrollMouseHandler(remote, limiter))
	registerControlTool(names, server, &mcp.Tool{
		Name: "screenshot",
		Description: "Inspect the live HDMI screen for uncertain focus, interrupted typing, unknown IDs or a failed observation. Never retype to verify. " +
			"Use {} unless you know the crop x/y/w/h in content pixels. For feedback on click_mouse, press_keys or type_text prefer their observe option. " +
			"Use captureId with click_mouse mode=capture in this session within 120 seconds.",
		InputSchema: screenshotSchema(),
	}, remote.screenshotHandler(limiter))
	registerControlTool(names, server, &mcp.Tool{
		Name:        "wait_for_screen",
		Description: "Watch live HDMI without input. Use change for the first difference from now, settled for an already moving region to become quiet. For new input prefer observe.waitFor. Check wait.status and inspect the last JPEG even on timeout. Never repeat input to recover an image.",
		InputSchema: waitForScreenSchema(),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, remote.waitForScreenHandler(limiter))
	registerControlTool(names, server, &mcp.Tool{
		Name:        "media_session_help",
		Description: "Read the WebRTC contract before implementing live media. Includes signaling, track directions, Opus framing, pacing, interruption, recovery and examples. For a still image use screenshot.",
	}, mediaSessionHelpHandler(limiter))
	registerControlTool(names, server, &mcp.Tool{
		Name:        "media_session_create",
		Description: "Authorize a WebRTC client for at least one requested capability. See media_session_help first. Keep the signaling URL and token private. WebRTC carries the media.",
	}, mediaSessionCreateHandler(limiter))
	registerControlTool(names, server, &mcp.Tool{
		Name:        "media_session_status",
		Description: "Check capabilities and expiration with the token from media_session_create. Cannot recover a lost token or confirm media delivery.",
	}, mediaSessionStatusHandler(limiter))
	registerControlTool(names, server, &mcp.Tool{
		Name:        "media_session_close",
		Description: "Revoke the token for future signaling. Also close the client's WebSocket, PeerConnection, senders, receivers and local media queues.",
	}, mediaSessionCloseHandler(limiter))
	return names
}

func registerControlTool[In, Out any](names map[string]struct{}, server *mcp.Server, tool *mcp.Tool, handler mcp.ToolHandlerFor[In, Out]) {
	if _, duplicate := names[tool.Name]; duplicate {
		panic(fmt.Sprintf("duplicate permanent control tool %q", tool.Name))
	}
	names[tool.Name] = struct{}{}
	mcp.AddTool(server, tool, handler)
}

// Enforce the limit here for both text tools. The SDK's maxLength error
// would echo the entire submitted message to the client.
func validateTextLength(text string) error {
	if utf8.RuneCountInString(text) > maxTypeTextRunes {
		return fmt.Errorf("text exceeds maximum length of %d runes", maxTypeTextRunes)
	}
	return nil
}

func typeTextHandler(remote *Remote, limiter *toolRateLimiter) mcp.ToolHandlerFor[TypeTextParams, TypeTextResult] {
	return func(ctx context.Context, req *mcp.CallToolRequest, input TypeTextParams) (*mcp.CallToolResult, TypeTextResult, error) {
		if err := input.Observe.validate(); err != nil {
			return nil, TypeTextResult{}, err
		}
		if err := validateTextLength(input.Text); err != nil {
			return nil, TypeTextResult{}, err
		}
		input.DelayMS = clampDelayMS(input.DelayMS, defaultTypeDelayMS)
		op, previous, err := remote.typing.begin(input, limiter)
		if previous != nil {
			return nil, TypeTextResult{TypingProgress: *previous}, nil
		}
		if err != nil {
			return nil, TypeTextResult{}, err
		}

		plan, err := remote.planText(input.Text)
		if err != nil {
			op.finish("invalid_text", false)
			return nil, TypeTextResult{}, err
		}
		baseline, err := op.captureBaseline(ctx, limiter, input.Observe)
		if op != nil && op.snapshot(false).CancelRequested {
			return nil, TypeTextResult{TypingProgress: op.finish("cancelled", false)}, nil
		}
		if err != nil {
			op.finish("baseline_failed", false)
			return nil, TypeTextResult{}, err
		}
		progress, err := remote.dispatchText(ctx, plan, time.Duration(input.DelayMS)*time.Millisecond, op, baseline != nil)
		out := TypeTextResult{TypingProgress: progress}
		if err != nil || out.Status == "interrupted" {
			return nil, out, err
		}
		result, observation := observeAfterInput(ctx, limiter, input.Observe, baseline)
		remote.registerCapture(req, observation)
		out.Observation = observation
		return result, out, nil
	}
}

func pressKeysHandler(remote *Remote, limiter *toolRateLimiter) mcp.ToolHandlerFor[PressKeysParams, ActionResult] {
	return func(ctx context.Context, req *mcp.CallToolRequest, input PressKeysParams) (*mcp.CallToolResult, ActionResult, error) {
		if err := input.Observe.validate(); err != nil {
			return nil, ActionResult{}, err
		}
		if err := checkRate(limiter, "press_keys"); err != nil {
			return nil, ActionResult{}, err
		}
		if len(input.Keys) == 0 {
			return nil, ActionResult{}, fmt.Errorf("keys must not be empty")
		}

		baseline, err := beforeInput(ctx, limiter, input.Observe)
		if err != nil {
			return nil, ActionResult{}, err
		}
		if err := remote.pressKeys(ctx, input.Keys, time.Duration(clampDelayMS(input.HoldMS, defaultHoldMS))*time.Millisecond, baseline != nil); err != nil {
			return nil, ActionResult{}, err
		}
		result, observation := observeAfterInput(ctx, limiter, input.Observe, baseline)
		remote.registerCapture(req, observation)
		return result, ActionResult{OK: true, Observation: observation}, nil
	}
}

func moveMouseHandler(remote *Remote, limiter *toolRateLimiter) mcp.ToolHandlerFor[MoveMouseParams, ToolOKResult] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, input MoveMouseParams) (*mcp.CallToolResult, ToolOKResult, error) {
		if err := checkRate(limiter, "move_mouse"); err != nil {
			return nil, ToolOKResult{}, err
		}

		switch normalizedMode(input.Mode, "absolute") {
		case "absolute":
			x, y, err := resolveAbsolutePoint(ctx, input.X, input.Y, input.CoordinateSpace)
			if err != nil {
				return nil, ToolOKResult{}, err
			}
			if err := remote.moveAbsolute(ctx, x, y); err != nil {
				return nil, ToolOKResult{}, err
			}
		case "relative":
			if err := remote.moveRelative(ctx, input.DeltaX, input.DeltaY); err != nil {
				return nil, ToolOKResult{}, err
			}
		default:
			return nil, ToolOKResult{}, fmt.Errorf("unknown mouse mode: %s", input.Mode)
		}

		return nil, ToolOKResult{OK: true}, nil
	}
}

func clickMouseHandler(remote *Remote, limiter *toolRateLimiter) mcp.ToolHandlerFor[ClickMouseParams, ActionResult] {
	return func(ctx context.Context, req *mcp.CallToolRequest, input ClickMouseParams) (*mcp.CallToolResult, ActionResult, error) {
		if err := input.Observe.validate(); err != nil {
			return nil, ActionResult{}, err
		}
		if err := checkRate(limiter, "click_mouse"); err != nil {
			return nil, ActionResult{}, err
		}

		button := strings.ToLower(strings.TrimSpace(input.Button))
		var target *[4]byte
		var check func() error
		var ref captureMapping
		mode := normalizedMode(input.Mode, "relative")
		if mode != "capture" && (input.CaptureID != "" || input.PixelX != nil || input.PixelY != nil) {
			return nil, ActionResult{}, fmt.Errorf("capture coordinates require mode=capture. No input was sent")
		}
		switch mode {
		case "capture":
			if input.CaptureID == "" || input.PixelX == nil || input.PixelY == nil || input.X != nil || input.Y != nil || input.CoordinateSpace != "" || (button != "left" && button != "right") {
				return nil, ActionResult{}, fmt.Errorf("capture clicks require only captureId, pixelX, pixelY and left or right button. No input was sent")
			}
			var err error
			ref, err = remote.captures.lookup(caller(req), input.CaptureID, time.Now())
			if err != nil {
				return nil, ActionResult{}, err
			}
			target, err = ref.point(*input.PixelX, *input.PixelY)
			if err != nil {
				return nil, ActionResult{}, err
			}
			check = func() error { return remote.checkCapture(ctx, ref) }
		case "absolute":
			if input.X == nil || input.Y == nil {
				return nil, ActionResult{}, fmt.Errorf("absolute clicks require both x and y in 0..1. No input was sent")
			}
			switch strings.ToLower(strings.TrimSpace(input.CoordinateSpace)) {
			case "", "content", "source":
			default:
				return nil, ActionResult{}, fmt.Errorf("coordinateSpace must be content or source. No input was sent")
			}
			if button != "left" && button != "right" {
				return nil, ActionResult{}, fmt.Errorf("absolute mouse clicks only support left and right buttons")
			}

			x, y, err := resolveAbsolutePoint(ctx, *input.X, *input.Y, input.CoordinateSpace)
			if err != nil {
				return nil, ActionResult{}, err
			}
			target = new(absolutePoint(x, y))
		case "relative":
			if input.X != nil || input.Y != nil || input.CoordinateSpace != "" {
				return nil, ActionResult{}, fmt.Errorf("use mode=absolute with both x and y, or omit x, y and coordinateSpace to click the current pointer. No input was sent")
			}
		default:
			return nil, ActionResult{}, fmt.Errorf("unknown mouse mode: %s", input.Mode)
		}
		baseline, err := beforeInput(ctx, limiter, input.Observe)
		if err != nil {
			return nil, ActionResult{}, err
		}
		if check != nil {
			if err := ref.checkSource(ctx, baseline); err != nil {
				return nil, ActionResult{}, err
			}
		}
		if err := remote.clickChecked(ctx, target, button, input.Clicks, defaultClickDelayMS*time.Millisecond, check, baseline != nil); err != nil {
			return nil, ActionResult{}, err
		}
		result, observation := observeAfterInput(ctx, limiter, input.Observe, baseline)
		remote.registerCapture(req, observation)
		return result, ActionResult{OK: true, Observation: observation}, nil
	}
}

func scrollMouseHandler(remote *Remote, limiter *toolRateLimiter) mcp.ToolHandlerFor[ScrollMouseParams, ToolOKResult] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, input ScrollMouseParams) (*mcp.CallToolResult, ToolOKResult, error) {
		if err := checkRate(limiter, "scroll_mouse"); err != nil {
			return nil, ToolOKResult{}, err
		}

		if err := remote.scroll(ctx, input.DeltaY); err != nil {
			return nil, ToolOKResult{}, err
		}
		return nil, ToolOKResult{OK: true}, nil
	}
}

func (remote *Remote) screenshotHandler(limiter *toolRateLimiter) mcp.ToolHandlerFor[ScreenshotParams, ScreenshotResult] {
	return func(ctx context.Context, req *mcp.CallToolRequest, input ScreenshotParams) (*mcp.CallToolResult, ScreenshotResult, error) {
		if err := checkRate(limiter, "screenshot"); err != nil {
			return nil, ScreenshotResult{}, err
		}

		if err := input.validate(); err != nil {
			return nil, ScreenshotResult{}, err
		}
		timeout := input.timeoutMS()
		input.TimeoutMS = &timeout
		ctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Millisecond)
		defer cancel()
		output, jpeg := takeScreenshot(ctx, input)
		if !output.OK {
			return toolError(output.Message), output, nil
		}
		remote.registerCapture(req, &output)
		return screenshotImage(jpeg), output, nil
	}
}

func screenshotImage(jpeg []byte) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.ImageContent{Data: jpeg, MIMEType: "image/jpeg"}},
	}
}

func takeScreenshot(ctx context.Context, input ScreenshotParams) (ScreenshotResult, []byte) {
	input = input.aligned()
	plan, failure := buildSnapshotPlan(ctx, input)
	if failure != nil {
		return *failure, nil
	}
	header, jpeg, err := plan.execute(ctx)
	if err == nil && header.RetCode == snapshotRetROIOutOfBounds && plan.cropped {
		// Re-probe after a resolution change. Only retry the capture, never input.
		portalCaptureSize.invalidate()
		plan, failure = buildSnapshotPlan(ctx, input)
		if failure != nil {
			return *failure, nil
		}
		header, jpeg, err = plan.execute(ctx)
	}
	if err == nil && header.RetCode == snapshotRetEncoderConfig && plan.cropped {
		header, jpeg, err = plan.cropProbe(ctx)
	}
	if err == nil && header.OK && !plan.cropped {
		portalCaptureSize.set(header.Width, header.Height)
	}

	output := ScreenshotResult{
		OK:              header.OK,
		RetCode:         header.RetCode,
		Message:         header.Message,
		SessionID:       header.SessionID,
		CaptureID:       header.CaptureID,
		CapturedAt:      header.CapturedAt,
		Source:          header.Source,
		Width:           header.Width,
		Height:          header.Height,
		Size:            header.Size,
		CoordinateSpace: "content",
		AreaSource:      plan.area.source,
		AreaUpdatedAt:   plan.area.updatedAt,
		SourceWidth:     plan.sourceWidth,
		SourceHeight:    plan.sourceHeight,
		Content:         plan.contentRect,
		Capture:         plan.captureRect,
	}
	if plan.cropped && header.OK {
		// The encoder can clip the far edge or round an odd size.
		output.Capture.Width, output.Capture.Height = header.Width, header.Height
	}
	if !plan.cropped && header.OK {
		// A full-frame capture reports the real frame size, which is the
		// content area as well as the returned image.
		output.SourceWidth = header.Width
		output.SourceHeight = header.Height
		output.Content = &ScreenshotContentRect{Width: header.Width, Height: header.Height}
		output.Capture = &ScreenshotContentRect{Width: header.Width, Height: header.Height}
	}

	if err != nil {
		output.OK = false
		output.Message = err.Error()
	}
	if !output.OK || len(jpeg) == 0 {
		if output.OK || output.Message == "" {
			output.Message = "screenshot capture failed"
		}
		output.OK = false
		return output, nil
	}
	if err := ctx.Err(); err != nil {
		h, _, _ := snapshotContextFailure(err)
		return ScreenshotResult{RetCode: h.RetCode, Message: h.Message}, nil
	}
	output.setMapping(plan.area)
	return output, jpeg
}

func mediaSessionHelpHandler(limiter *toolRateLimiter) mcp.ToolHandlerFor[struct{}, MediaSessionHelpResult] {
	return func(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, MediaSessionHelpResult, error) {
		if err := checkRate(limiter, "media_session_help"); err != nil {
			return nil, MediaSessionHelpResult{}, err
		}
		return nil, newMediaSessionHelp(), nil
	}
}

func mediaSessionCreateHandler(limiter *toolRateLimiter) mcp.ToolHandlerFor[MediaSessionCreateParams, MediaSessionResult] {
	return func(_ context.Context, _ *mcp.CallToolRequest, input MediaSessionCreateParams) (*mcp.CallToolResult, MediaSessionResult, error) {
		if err := checkRate(limiter, "media_session_create"); err != nil {
			return nil, MediaSessionResult{}, err
		}
		ttl := time.Duration(input.TTLSeconds) * time.Second
		session, err := media.DefaultManager().Create("mcp", media.Capabilities{
			SpeakerReceive: input.SpeakerReceive,
			MicSend:        input.MicSend,
			VideoReceive:   input.VideoReceive,
		}, ttl)
		if err != nil {
			return toolError(err.Error()), MediaSessionResult{}, nil
		}
		signalingPath := "/api/media/audio/webrtc?media_session=" + session.Token
		if session.Capabilities.VideoReceive {
			signalingPath = "/api/media/webrtc?media_session=" + session.Token
		}
		return nil, MediaSessionResult{
			ProtocolVersion: mediaProtocolVersion,
			SessionID:       session.ID,
			Token:           session.Token,
			SignalingPath:   signalingPath,
			ExpiresAt:       session.ExpiresAt.Format(time.RFC3339),
			Capabilities:    session.Capabilities,
			Signaling:       newSignalingEndpoint(signalingPath),
			Audio:           ptrAudioContract(newAudioContract()),
			TokenUsage:      newTokenUsage(),
		}, nil
	}
}

func mediaSessionStatusHandler(limiter *toolRateLimiter) mcp.ToolHandlerFor[MediaSessionTokenParams, MediaSessionResult] {
	return func(_ context.Context, _ *mcp.CallToolRequest, input MediaSessionTokenParams) (*mcp.CallToolResult, MediaSessionResult, error) {
		if err := checkRate(limiter, "media_session_status"); err != nil {
			return nil, MediaSessionResult{}, err
		}
		session, ok := media.DefaultManager().Get(input.Token)
		if !ok {
			return toolError("media session not found or expired"), MediaSessionResult{}, nil
		}
		path := "/api/media/audio/webrtc"
		if session.Capabilities.VideoReceive {
			path = "/api/media/webrtc"
		}
		return nil, MediaSessionResult{ProtocolVersion: mediaProtocolVersion, SessionID: session.ID, SignalingPath: path, ExpiresAt: session.ExpiresAt.Format(time.RFC3339), Capabilities: session.Capabilities, Signaling: newSignalingEndpoint(path), Audio: ptrAudioContract(newAudioContract())}, nil
	}
}

func mediaSessionCloseHandler(limiter *toolRateLimiter) mcp.ToolHandlerFor[MediaSessionTokenParams, ToolOKResult] {
	return func(_ context.Context, _ *mcp.CallToolRequest, input MediaSessionTokenParams) (*mcp.CallToolResult, ToolOKResult, error) {
		if err := checkRate(limiter, "media_session_close"); err != nil {
			return nil, ToolOKResult{}, err
		}
		if !media.DefaultManager().Close(input.Token) {
			return toolError("media session not found or expired"), ToolOKResult{}, nil
		}
		return nil, ToolOKResult{OK: true}, nil
	}
}

func clampDelayMS(value int, fallback int) int {
	if value <= 0 {
		return fallback
	}
	return clampInt(value, 0, 1000)
}

func checkRate(limiter *toolRateLimiter, tool string) error {
	if limiter == nil {
		return nil
	}
	if !limiter.Allow(tool) {
		return fmt.Errorf("rate limit exceeded for %s", tool)
	}
	return nil
}

func toolError(message string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: message}},
		IsError: true,
	}
}

func normalizedMode(mode string, fallback string) string {
	normalized := strings.ToLower(strings.TrimSpace(mode))
	if normalized == "" {
		return fallback
	}
	return normalized
}
