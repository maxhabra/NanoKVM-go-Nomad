package ai

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"unicode/utf8"
)

// Exercise what a new client receives, including clients that surface only
// individual tool definitions. Replay advertised examples against fake HID.
func TestMCPDiscovery(t *testing.T) {
	f := newObservationTest(t, nil)
	init := f.client.InitializeResult()
	if init.ServerInfo.Name != "nanokvm-remote-control" || init.ServerInfo.Version != mcpServerVersion {
		t.Fatalf("server info: %+v", init.ServerInfo)
	}
	for _, term := range []string{"USB", "HDMI", "screenshot", "observe", "Memory Fabric", "dispatch"} {
		if !strings.Contains(init.Instructions, term) {
			t.Errorf("initialize lacks %q", term)
		}
	}

	list, err := f.client.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range list.Tools {
		if tool.Description == "" {
			t.Errorf("%s has no description", tool.Name)
		}
		data, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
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
			result := f.call(t, tool.Name, string(example), false)
			if tool.Name != "screenshot" && !observationResult(t, result).OK {
				t.Errorf("%s example returned no observation", tool.Name)
			}
		}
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
