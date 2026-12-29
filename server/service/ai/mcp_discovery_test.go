package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Exercise what a new client receives, including clients that surface only
// individual tool definitions. Replay advertised examples against fake HID.
func TestMCPDiscovery(t *testing.T) {
	f := newObservationTest(t, nil)
	init := f.client.InitializeResult()
	if init.ServerInfo.Name != "nanokvm-remote-control" || init.ServerInfo.Version != mcpServerVersion {
		t.Fatalf("server info: %+v", init.ServerInfo)
	}
	for _, term := range []string{
		"USB", "HDMI", "screenshot", "observe", "Memory Fabric", "dispatch",
		"preflight_text", "input_status", "substitutions", "captureId", "detectChange", "wait.status",
	} {
		if !strings.Contains(init.Instructions, term) {
			t.Errorf("initialize lacks %q", term)
		}
	}

	list, err := f.client.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"cancel_type_text", "click_mouse", "input_status", "media_session_close",
		"media_session_create", "media_session_help", "media_session_status", "move_mouse",
		"preflight_text", "press_keys", "screenshot", "scroll_mouse", "type_text",
		"type_text_status", "wait_for_screen",
	}
	var names []string
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, want) {
		t.Fatalf("control tools = %v, want %v", names, want)
	}
	// Clients that omit initialize.instructions still need the next tool
	// and the distinction between a read and a host action.
	readOnly := map[string]bool{
		"input_status": true, "preflight_text": true, "type_text_status": true,
		"screenshot": true, "wait_for_screen": true,
		"media_session_help": true, "media_session_status": true,
	}
	links := map[string][]string{
		"click_mouse":          {"\"mode\":\"capture\"", "captureId", "pixelX", "pixelY", "mode=absolute"},
		"move_mouse":           {"click_mouse"},
		"scroll_mouse":         {"screenshot"},
		"press_keys":           {"type_text", "observe.waitFor"},
		"screenshot":           {"click_mouse", "captureId"},
		"wait_for_screen":      {"observe.waitFor", "wait.status"},
		"input_status":         {"type_text_status"},
		"preflight_text":       {"canType", "substitutions"},
		"media_session_help":   {"screenshot"},
		"media_session_create": {"media_session_help"},
	}
	// Measure the fields commonly forwarded to the model, excluding client
	// wrappers and output schemas. Token counts vary by client and tokenizer.
	inputBytes := len(init.Instructions)
	for _, tool := range list.Tools {
		if tool.Description == "" {
			t.Errorf("%s has no description", tool.Name)
		}
		if got := tool.Annotations != nil && tool.Annotations.ReadOnlyHint; got != readOnly[tool.Name] {
			t.Errorf("%s readOnlyHint = %t", tool.Name, got)
		}
		for _, term := range links[tool.Name] {
			if !strings.Contains(tool.Description, term) {
				t.Errorf("%s lacks %q", tool.Name, term)
			}
		}
		data, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		inputBytes += len(tool.Name) + len(tool.Description) + len(data)
		var schema struct {
			Examples   []json.RawMessage
			Properties map[string]struct{ Description string }
		}
		if err := json.Unmarshal(data, &schema); err != nil {
			t.Fatal(err)
		}
		for name, field := range schema.Properties {
			if field.Description == "" {
				t.Errorf("%s.%s lacks guidance", tool.Name, name)
			}
		}
		switch tool.Name {
		case "preflight_text", "input_status":
			if len(schema.Examples) != 1 || !strings.Contains(tool.Description, "type_text") {
				t.Fatalf("missing read-only guidance or example: %+v", tool)
			}
			before := len(f.output.writes)
			f.call(t, tool.Name, string(schema.Examples[0]), false)
			if before != len(f.output.writes) {
				t.Fatal("read example sent input")
			}
			continue
		case "click_mouse", "press_keys", "type_text", "screenshot":
		default:
			continue
		}
		if !strings.Contains(tool.Description, "observe") || len(schema.Examples) == 0 {
			t.Errorf("%s lacks observe guidance or examples", tool.Name)
		}
		if tool.Name != "screenshot" && !strings.Contains(schema.Properties["observe"].Description, "screenshot") {
			t.Errorf("%s lacks observation recovery advice", tool.Name)
		}
		for _, example := range schema.Examples {
			if tool.Name == "press_keys" {
				t.Run("delayed dialog", func(t *testing.T) {
					testDialogExample(t, example)
				})
				continue
			}
			if tool.Name == "screenshot" && string(example) != "{}" {
				t.Fatal("recovery example assumes a known crop")
			}
			result := f.call(t, tool.Name, string(example), false)
			if tool.Name != "screenshot" && !observationResult(t, result).OK {
				t.Errorf("%s example returned no observation", tool.Name)
			}
		}
	}
	t.Logf("%s, %d tools, %d instruction bytes, %d total input bytes", init.ServerInfo.Version, len(list.Tools), len(init.Instructions), inputBytes)
}

// Run the advertised shortcut as-is. The first post-input frame is still
// the old window. One call should deliver the finished dialog without a retry.
func testDialogExample(t *testing.T, example json.RawMessage) {
	f := newObservationTest(t, nil)
	before, after := dialogJPEG(t, false), dialogJPEG(t, true)
	sample := 0
	captureSnapshot = func(context.Context, SnapshotRequest) (SnapshotHeader, []byte, error) {
		sample++
		if sample <= 2 {
			return waitSample(before, sample)
		}
		return waitSample(after, sample)
	}
	result := f.call(t, "press_keys", string(example), false)
	frame := waitResult(t, result, "met")
	if !frame.OK || !bytes.Equal(result.Content[0].(*mcp.ImageContent).Data, after) ||
		!frame.Wait.Changed || frame.Wait.Condition != "settled" || len(f.output.writes) != 2 {
		t.Fatalf("wait=%+v reports=%d", frame.Wait, len(f.output.writes))
	}
}

func TestMCPRecoverTypingObservationTimeout(t *testing.T) {
	f := newObservationTest(t, nil)
	if err := os.WriteFile(f.layoutPath, []byte("fr-CA"), 0600); err != nil {
		t.Fatal(err)
	}
	capture := captureSnapshot
	captureSnapshot = func(ctx context.Context, _ SnapshotRequest) (SnapshotHeader, []byte, error) {
		<-ctx.Done()
		return snapshotContextFailure(ctx.Err())
	}
	const sample = "Montréal, Québec"
	result := f.call(t, "type_text", `{"text":"`+sample+`","delayMs":1,"observe":{"delayMs":0,"timeoutMs":10}}`, false)
	obs := observationResult(t, result)
	fields := result.StructuredContent.(map[string]any)
	if obs.OK || obs.RetCode != -13 || fields["typed"] != float64(utf8.RuneCountInString(sample)) || fields["replacedCount"] != nil {
		t.Fatalf("unexpected typing outcome: %v", fields)
	}
	// Every character in this sample, including é, is a single stroke on fr-CA.
	writes := 2 * utf8.RuneCountInString(sample)
	if len(f.output.writes) != writes {
		t.Fatalf("expected one press and release per character, got %d reports", len(f.output.writes))
	}
	captureSnapshot = capture
	f.call(t, "screenshot", `{}`, false)
	if len(f.output.writes) != writes || len(f.requests) != 1 {
		t.Fatalf("recovery changed HID reports (%d to %d) or capture count (%d)", writes, len(f.output.writes), len(f.requests))
	}
}

// A tools/list-only client saves its own ID. No schema should provide a
// fixed one that could be copied across requests or users.
func TestTypingDiscoveryAcrossSessions(t *testing.T) {
	f := newObservationTest(t, nil)
	for _, term := range []string{"operationId", "type_text_status", "cancel_type_text", "interrupted", "screenshot"} {
		if !strings.Contains(f.client.InitializeResult().Instructions, term) {
			t.Errorf("initialize lacks %s", term)
		}
	}
	list, err := f.client.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	var input TypeTextParams
	for _, tool := range list.Tools {
		switch tool.Name {
		case "type_text":
			if !strings.Contains(tool.Description, "preflight_text") || !strings.Contains(tool.Description, "type_text_status") || !strings.Contains(tool.Description, "observe") {
				t.Fatal("missing retry or verification guidance")
			}
		case "type_text_status", "cancel_type_text":
			output, err := json.Marshal(tool.OutputSchema)
			if err != nil || strings.Contains(string(output), "observation") || !strings.Contains(tool.Description, "screenshot") {
				t.Fatalf("bad recovery contract for %s", tool.Name)
			}
			if tool.Annotations == nil || (tool.Name == "type_text_status" && !tool.Annotations.ReadOnlyHint) ||
				(tool.Name == "cancel_type_text" && (!tool.Annotations.IdempotentHint || tool.Annotations.ReadOnlyHint)) {
				t.Fatalf("incorrect tool hints for %s", tool.Name)
			}
		default:
			continue
		}
		b, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		var schema struct {
			Examples   []json.RawMessage
			Properties map[string]struct{ Pattern string }
		}
		if json.Unmarshal(b, &schema) != nil || schema.Properties["operationId"].Pattern != typingIDPattern {
			t.Fatalf("missing ID constraint for %s", tool.Name)
		}
		for _, example := range schema.Examples {
			if strings.Contains(string(example), "operationId") {
				t.Fatalf("copyable ID in %s", tool.Name)
			}
		}
		if tool.Name == "type_text" && (len(schema.Examples) == 0 || json.Unmarshal(schema.Examples[0], &input) != nil) {
			t.Fatal("missing example")
		}
		seen++
	}
	if seen != 3 {
		t.Fatal("missing typing tools")
	}
	if input.Text != "" {
		t.Fatal("the typing example should send no keys when copied verbatim")
	}
	input.Text = "Hello"
	input.OperationID = "test-1234"
	body, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	s := typingCall(t, f.client, "type_text", string(body), false)
	if s.OperationID == "" || s.Status != "completed" || s.Observation == nil || !s.Observation.OK {
		t.Fatalf("example failed: %+v", s)
	}
	s.Observation = nil
	fresh := testControlClient(t, f.remote)
	const id = `{"operationId":"test-1234"}`
	for _, name := range []string{"type_text_status", "cancel_type_text", "type_text"} {
		args := id
		if name == "type_text" {
			args = string(body)
		}
		if got := typingCall(t, fresh, name, args, false); got != s {
			t.Fatalf("%s changed progress: %+v", name, got)
		}
	}
	if len(f.requests) != 1 || len(f.output.writes) != 2*s.Typed {
		t.Fatal("recovery repeated input or captured a second frame")
	}
}
