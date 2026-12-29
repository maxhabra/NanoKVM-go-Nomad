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
const mcpServerVersion = "v1.4.1"

const mcpInstructions = `Use USB keyboard and mouse with live HDMI. If focus or target is uncertain, call screenshot {}. Reuse verified views. Memory Fabric reads stored history and OCR that can be stale.
Group predictable input. For routine typing send text alone. To verify an action include observe: {} in type_text, click_mouse or press_keys. Crop known regions only. Use observe.detectChange for one before/after comparison.
To click an image pixel include "mode":"capture", captureId, pixelX and pixelY. Do not send x/y for pixels.
For a delayed dialog include observe.waitFor="settled" to wait for change then stability. For ongoing motion use wait_for_screen with waitFor="settled" without input. Use "change" only for the first difference. Inspect wait.status and any JPEG even on timeout. Stop if verified. Use screenshot for a missing image. Never replay input for a picture.
Success confirms dispatch only. Diagnose USB routing with input_status. For uncertain or exact text use preflight_text. Stop on unsupported characters or unwanted substitutions.
Save a fresh operationId before long pastes. After a lost reply check type_text_status if tracked. Keep focus while running. Use cancel_type_text only on request. For interrupted, expired, unknown or untracked pastes inspect with screenshot {} before editing.`

const (
	defaultTypeDelayMS  = 30
	defaultHoldMS       = 50
	defaultClickDelayMS = 50
	maxTypeTextRunes    = 1024
)

type TypeTextParams struct {
	OperationID string             `json:"operationId,omitempty" jsonschema:"Optional for long pastes. Omit for routine input. Save a fresh random ID and reuse only for identical requests. Expires 10 min after typing ends or on restart."`
	Text        string             `json:"text" jsonschema:"Up to 1024 Unicode code points. Newline sends Enter and tab sends Tab."`
	DelayMS     int                `json:"delayMs,omitempty" jsonschema:"USB report spacing in ms (default 30, max 1000). For capture use observe.delayMs."`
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
	Keys    []string           `json:"keys" jsonschema:"One KeyboardEvent.code chord, e.g. [\"ControlLeft\",\"KeyN\"]. Up to six non-modifiers."`
	HoldMS  int                `json:"holdMs,omitempty" jsonschema:"Chord duration in ms (default 50, max 1000)."`
	Observe *ObservationParams `json:"observe,omitempty"`
}

type MoveMouseParams struct {
	Mode            string  `json:"mode" jsonschema:"absolute uses x/y, relative uses deltaX/deltaY. Check input_status if unsure."`
	X               float64 `json:"x,omitempty" jsonschema:"Absolute fraction from left, 0..1."`
	Y               float64 `json:"y,omitempty" jsonschema:"Absolute fraction from top, 0..1."`
	DeltaX          int     `json:"deltaX,omitempty" jsonschema:"Relative USB units, positive right. Host may accelerate."`
	DeltaY          int     `json:"deltaY,omitempty" jsonschema:"Relative USB units, positive down. Host may accelerate."`
	CoordinateSpace string  `json:"coordinateSpace,omitempty" jsonschema:"Absolute only. content (default, full area) or source (whole frame)."`
}

type ClickMouseParams struct {
	CaptureID       string             `json:"captureId,omitempty" jsonschema:"Always include \"mode\":\"capture\" and pixelX/pixelY. From screenshot, wait_for_screen or observation in this session, up to 120 s. Refresh if moved."`
	PixelX          *int               `json:"pixelX,omitempty" jsonschema:"Zero-based column in the original JPEG before resizing."`
	PixelY          *int               `json:"pixelY,omitempty" jsonschema:"Zero-based row in the original JPEG before resizing."`
	Button          string             `json:"button" jsonschema:"left or right. Current pointer also accepts middle, back or forward."`
	Clicks          int                `json:"clicks,omitempty" jsonschema:"Click count (default 1, clamped to 1..5)."`
	Mode            string             `json:"mode,omitempty" jsonschema:"Use capture with captureId. Use absolute only for normalized x/y. Default relative clicks the current pointer."`
	X               *float64           `json:"x,omitempty" jsonschema:"Absolute only, fraction from left, 0..1."`
	Y               *float64           `json:"y,omitempty" jsonschema:"Absolute only, fraction from top, 0..1."`
	CoordinateSpace string             `json:"coordinateSpace,omitempty" jsonschema:"Absolute only. content (default, full area) or source (whole frame)."`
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
	schema.Properties["mode"].Examples = []any{"capture", "absolute", "relative"}
	schema.Properties["coordinateSpace"].Pattern = `\S`
	return &mcp.Tool{
		Name: "click_mouse",
		Description: "Click a JPEG pixel directly, even in a crop. With captureId use \"mode\":\"capture\", pixelX and pixelY in the original JPEG. Omit x and y. " +
			"For normalized positions use mode=absolute with both x/y in 0..1 across full content. Both require an absolute mouse. For the current pointer omit coordinates. " +
			"On absolute-only USB position it first with absolute move_mouse. On iPhone right-click once first. Include observe: {} to verify a click.",
		InputSchema: schema,
	}
}

type ScrollMouseParams struct {
	DeltaY int `json:"deltaY" jsonschema:"Signed wheel steps, e.g. -3. Direction depends on the host. Zero sends no input."`
}

type ScreenshotParams struct {
	Quality   int  `json:"quality,omitempty"`
	TimeoutMS *int `json:"timeoutMs,omitempty"`
	X         int  `json:"x,omitempty" jsonschema:"Pixels from full content left (default 0)."`
	Y         int  `json:"y,omitempty" jsonschema:"Pixels from full content top (default 0)."`
	W         int  `json:"w,omitempty" jsonschema:"Crop width in pixels. Supply positive w and h together."`
	H         int  `json:"h,omitempty" jsonschema:"Crop height in pixels. Omit all crop fields for full content."`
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
	SpeakerReceive bool `json:"speakerReceive,omitempty" jsonschema:"Receive host HDMI audio via recvonly Opus."`
	MicSend        bool `json:"micSend,omitempty" jsonschema:"Send 48 kHz stereo Opus to the host UAC2 microphone."`
	VideoReceive   bool `json:"videoReceive,omitempty" jsonschema:"Receive host video via combined audio/video signaling."`
	TTLSeconds     int  `json:"ttlSeconds,omitempty" jsonschema:"Seconds to authorize new signaling (default and max 600)."`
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
	Token string `json:"token" jsonschema:"Private token from media_session_create. Never log it."`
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
		Description: "Type one block in the focused field. When asked to verify, include observe: {} in this call and inspect the JPEG. Omit observe for predictable intermediate text. " +
			"Match host layout and keep Caps Lock off. Use preflight_text for uncertain characters or exact punctuation. Check replacedCount. Unsupported text fails before input. " +
			"Save a fresh operationId for long pastes. After a lost reply use type_text_status if tracked, otherwise screenshot. Never retype to verify.",
		InputSchema: typingSchema,
	}, typeTextHandler(remote, limiter))
	registerControlTool(names, server, &mcp.Tool{
		Name:        "type_text_status",
		Description: "Check a tracked paste after a lost reply or reconnect. While running keep focus and poll sparingly. If interrupted or unknown, inspect with screenshot {}. Never resume from typed alone. Completed confirms dispatch only.",
		InputSchema: typingIDSchema(),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, typingControlHandler(remote, limiter, false))
	registerControlTool(names, server, &mcp.Tool{
		Name:        "cancel_type_text",
		Description: "Only on request, stop a tracked paste. Existing text stays. If running, check type_text_status until it ends. Check keyboard state if releaseFailed. Inspect with screenshot before editing.",
		InputSchema: typingIDSchema(),
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true},
	}, typingControlHandler(remote, limiter, true))
	registerControlTool(names, server, &mcp.Tool{
		Name: "press_keys",
		Description: "Send one shortcut or key. For strings use type_text. Skip images between predictable steps. " +
			"Add observe to verify or observe.waitFor=settled for a delayed dialog. Inspect the JPEG before any retry.",
		InputSchema: actionSchema(PressKeysParams{Keys: []string{"ControlLeft", "KeyO"}, Observe: &ObservationParams{WaitFor: "settled"}}),
	}, pressKeysHandler(remote, limiter))
	registerControlTool(names, server, &mcp.Tool{
		Name:        "move_mouse",
		Description: "Move for hover or scrolling. Absolute fractions span full content even after a crop. To click a visible target use click_mouse directly.",
	}, moveMouseHandler(remote, limiter))
	registerControlTool(names, server, clickMouseTool(), clickMouseHandler(remote, limiter))
	registerControlTool(names, server, &mcp.Tool{
		Name:        "scroll_mouse",
		Description: "Scroll at the pointer. On absolute-only USB position with move_mouse first. Use screenshot before targeting newly revealed content.",
	}, scrollMouseHandler(remote, limiter))
	registerControlTool(names, server, &mcp.Tool{
		Name:        "screenshot",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
		Description: "Inspect live HDMI with {} if focus is uncertain, an observation failed or a paste is interrupted, unknown or expired. Never retype to verify. Crop only known regions. " +
			"Reuse a valid observe JPEG. For pixel clicks pass captureId to click_mouse in capture mode.",
		InputSchema: screenshotSchema(),
	}, remote.screenshotHandler(limiter))
	registerControlTool(names, server, &mcp.Tool{
		Name: "wait_for_screen",
		Description: "Watch live HDMI without input. For an animation to finish use waitFor=\"settled\". For a new difference use \"change\". For new input prefer observe.waitFor. " +
			"Check wait.status and inspect any JPEG even on timeout. Never replay input.",
		InputSchema: waitForScreenSchema(),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, remote.waitForScreenHandler(limiter))
	registerControlTool(names, server, &mcp.Tool{
		Name:        "media_session_help",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
		Description: "Read the WebRTC contract before streaming audio or video. For a still image use screenshot.",
	}, mediaSessionHelpHandler(limiter))
	registerControlTool(names, server, &mcp.Tool{
		Name:        "media_session_create",
		Description: "Authorize at least one WebRTC capability. Read media_session_help first. Keep the signaling URL and token private.",
	}, mediaSessionCreateHandler(limiter))
	registerControlTool(names, server, &mcp.Tool{
		Name:        "media_session_status",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
		Description: "Check authorization and expiry. Cannot recover a token or confirm media delivery.",
	}, mediaSessionStatusHandler(limiter))
	registerControlTool(names, server, &mcp.Tool{
		Name:        "media_session_close",
		Description: "Revoke future signaling. Also close local WebSocket, peer connection, tracks and media queues.",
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
