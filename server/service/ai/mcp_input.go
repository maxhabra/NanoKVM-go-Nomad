package ai

import (
	"context"
	"errors"

	"NanoKVM-Server/keyboardlayout"
	"NanoKVM-Server/service/hid"
	"NanoKVM-Server/service/inputrouter"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type PreflightTextParams struct {
	Text string `json:"text" jsonschema:"The complete proposed text, up to 1024 Unicode code points. Newline maps to Enter and tab to Tab."`
}

type KeyboardSettings struct {
	Layout                string `json:"layout"`
	CompatiblePunctuation bool   `json:"compatiblePunctuation"`
}

type PreflightTextResult struct {
	KeyboardSettings
	CanType bool `json:"canType" jsonschema:"True if the saved layout can encode the entire text with the listed substitutions. Does not check host state."`
	keyboardlayout.Diagnostics
	HIDReportsSent int `json:"hidReportsSent"`
}

type InputStatusResult struct {
	KeyboardSettings
	PointerMode hid.PointerMode `json:"pointerMode"`
	Switching   bool            `json:"switching"`
	Degraded    bool            `json:"degraded"`
	inputrouter.InputDiagnostics
}

func registerInputDiagnostics(names map[string]struct{}, server *mcp.Server, remote *Remote, limiter *toolRateLimiter) {
	schema, err := jsonschema.For[PreflightTextParams](nil)
	if err != nil {
		panic(err)
	}
	schema.Examples = []any{PreflightTextParams{Text: "C’est déjà l’été… 🙂"}}
	registerControlTool(names, server, &mcp.Tool{
		Name:        "preflight_text",
		Description: "Preview type_text without sending keys when character support or exact punctuation matters. Stop if canType is false. For exact text, also stop on any proposed substitutions. New typing calls recheck settings. Skip for routine input.",
		InputSchema: schema,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(_ context.Context, _ *mcp.CallToolRequest, input PreflightTextParams) (*mcp.CallToolResult, PreflightTextResult, error) {
		if err := validateTextLength(input.Text); err != nil {
			return nil, PreflightTextResult{}, err
		}
		layout, settings, err := remote.readKeyboardSettings(limiter, "preflight_text")
		if err != nil {
			return nil, PreflightTextResult{}, err
		}
		d := layout.Preview(input.Text)
		return nil, PreflightTextResult{KeyboardSettings: settings, Diagnostics: d, CanType: len(d.Unsupported) == 0}, nil
	})
	empty, err := jsonschema.For[struct{}](nil)
	if err != nil {
		panic(err)
	}
	empty.Examples = []any{struct{}{}}
	registerControlTool(names, server, &mcp.Tool{
		Name:        "input_status",
		Description: "Read saved keyboard settings, active USB routes and device-wide router counters (including browser input). Counts overlap. Last dispatch error is historical. Cannot verify host layout, Caps Lock, focus or displayed text. Use type_text_status for one paste.",
		InputSchema: empty,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, InputStatusResult, error) {
		_, settings, err := remote.readKeyboardSettings(limiter, "input_status")
		if err != nil {
			return nil, InputStatusResult{}, err
		}
		// MouseState also reads coordinates under the lock held during USB reset.
		status := remote.pointerModeStatus()
		return nil, InputStatusResult{
			KeyboardSettings: settings, PointerMode: status.Mode, Switching: status.Switching, Degraded: status.Degraded,
			InputDiagnostics: remote.router.InputDiagnostics(status),
		}, nil
	})
}

func (r *Remote) readKeyboardSettings(limiter *toolRateLimiter, tool string) (keyboardlayout.Layout, KeyboardSettings, error) {
	if err := checkRate(limiter, tool); err != nil {
		return keyboardlayout.Layout{}, KeyboardSettings{}, err
	}
	layout, err := keyboardlayout.Load(r.keyboardLayoutPath)
	if err != nil {
		return keyboardlayout.Layout{}, KeyboardSettings{}, errors.New("cannot load saved keyboard layout or punctuation setting")
	}
	return layout, KeyboardSettings{Layout: layout.ID, CompatiblePunctuation: layout.CompatiblePunctuation}, nil
}
