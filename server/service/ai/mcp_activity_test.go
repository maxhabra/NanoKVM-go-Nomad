package ai

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPOnlyDeliveredInputResetsIdleTime(t *testing.T) {
	oldCapture := captureSnapshot
	t.Cleanup(func() {
		captureSnapshot = oldCapture
		portalCaptureSize.invalidate()
	})
	captureSnapshot = func(context.Context, SnapshotRequest) (SnapshotHeader, []byte, error) {
		return successfulSnapshotHeader(3), []byte("jpg"), nil
	}
	remote := newTestRemote(&remoteRouteOutput{})
	remote.keyboardLayoutPath = filepath.Join(t.TempDir(), "layout")
	client := testControlClient(t, remote)

	for _, tc := range []struct {
		name    string
		args    map[string]any
		input   bool
		wantErr bool
	}{
		{"input_status", map[string]any{}, false, false},
		{"preflight_text", map[string]any{"text": "a…"}, false, false},
		{"media_session_help", map[string]any{}, false, false},
		{"click_mouse", map[string]any{"button": "left", "x": 0, "y": 0}, false, true},
		{"move_mouse", map[string]any{"mode": "relative", "deltaX": 2}, true, false},
		{"screenshot", map[string]any{}, false, false},
		{"scroll_mouse", map[string]any{"deltaY": 0}, false, false},
		{"click_mouse", map[string]any{"button": "left"}, true, false},
		{"click_mouse", map[string]any{"button": "left", "mode": "absolute", "x": 0.2, "y": 0.4, "coordinateSpace": "source"}, true, false},
		{"scroll_mouse", map[string]any{"deltaY": 1}, true, false},
		{"press_keys", map[string]any{"keys": []string{"KeyA"}, "holdMs": 1}, true, false},
		{"type_text", map[string]any{"text": "a", "delayMs": 1}, true, false},
		{"screenshot", map[string]any{}, false, false},
		{"click_mouse", map[string]any{"button": "left", "mode": "absolute", "x": 0.1}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := remote.router.LastInput()
			result, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: tc.name, Arguments: tc.args})
			if err != nil || result.IsError != tc.wantErr {
				t.Fatalf("unexpected tool result: %v, %v", result, err)
			}
			if after := remote.router.LastInput(); after.After(before) != tc.input {
				t.Fatalf("last input changed from %v to %v, expected input=%t", before, after, tc.input)
			}
		})
	}
}
