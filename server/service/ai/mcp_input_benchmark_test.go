package ai

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"NanoKVM-Server/keyboardlayout"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Opt in to a fixed-size latency distribution. This file also runs against
// earlier revisions with the same client and a simulated HID output.
func TestMCPInputComparison(t *testing.T) {
	if os.Getenv("MCP_INPUT_TRIALS") != "1" {
		t.Skip("set MCP_INPUT_TRIALS=1 to measure typing and preview")
	}
	out := &remoteRouteOutput{}
	remote := newTestRemote(out)
	remote.keyboardLayoutPath = filepath.Join(t.TempDir(), "layout")
	if err := os.WriteFile(remote.keyboardLayoutPath, []byte("fr-CA"), 0600); err != nil {
		t.Fatal(err)
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "comparison", Version: "1"}, nil)
	registerTools(server, remote, nil)
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)
	c, err := connectTestMCPHTTPClient(t, handler, "")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	tools, err := c.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	available := map[string]bool{}
	for _, tool := range tools.Tools {
		available[tool.Name] = true
	}
	const native = "Montréal, Québec"
	const mixed = "C’est déjà l’été… 🙂"
	limit := strings.Repeat("é", 1024)
	strict, _ := keyboardlayout.Lookup("fr-CA")
	for _, tc := range []struct {
		name, tool, text, expected string
		trials                     int
	}{
		{"native", "type_text", native, native, 50},
		{"reject", "type_text", mixed, "", 100},
		{"status", "input_status", "", "", 500},
		{"preview", "preflight_text", native, "", 500},
		{"preview-mixed", "preflight_text", mixed, "", 500},
		{"preview-limit", "preflight_text", limit, "", 500},
		{"preview-expand", "preflight_text", strings.Repeat("…", 1024), "", 500},
		{"preview-substitute", "preflight_text", "C’est déjà l’été…", "", 500},
		{"type-substitute", "type_text", "C’est déjà l’été…", "C'est déjà l'été...", 50},
		{"type-limit", "type_text", limit, limit, 1},
	} {
		if !available[tc.tool] || (tc.name == "type-substitute" && os.Getenv("MCP_ORIGINAL") == "1") {
			continue
		}
		args := map[string]any{}
		if tc.text != "" {
			args["text"] = tc.text
		}
		if tc.tool == "type_text" {
			args["delayMs"] = 1
		}
		strokes, err := strict.Encode(tc.expected)
		if err != nil {
			t.Fatal(err)
		}
		var samples []time.Duration
		reports := 0
		for i := -1; i < tc.trials; i++ {
			out.writes = nil
			start := time.Now()
			result, err := c.CallTool(t.Context(), &mcp.CallToolParams{Name: tc.tool, Arguments: args})
			elapsed := time.Since(start)
			if err != nil || result.IsError != (tc.name == "reject") {
				t.Fatalf("%s: %+v %v", tc.name, result, err)
			}
			for _, part := range result.Content {
				if _, ok := part.(*mcp.ImageContent); ok {
					t.Fatal("unexpected image")
				}
			}
			if tc.tool == "preflight_text" {
				var d struct {
					CanType       bool
					Substitutions []struct{ Count int }
				}
				data, _ := json.Marshal(result.StructuredContent)
				if json.Unmarshal(data, &d) != nil || d.CanType != (tc.text != mixed) {
					t.Fatalf("%s: %s", tc.name, data)
				}
				count := 0
				for _, s := range d.Substitutions {
					count += s.Count
				}
				if count != strings.Count(tc.text, "…")+strings.Count(tc.text, "’") {
					t.Fatal("substitution mismatch")
				}
			}
			// Older routed writers may append a neutral session release.
			writes := out.writes
			if os.Getenv("MCP_ORIGINAL") == "1" && len(strokes) > 0 && len(writes) == 2*len(strokes)+1 && bytes.Equal(writes[len(writes)-1], keyUpReport) {
				writes = writes[:len(writes)-1]
			}
			if len(writes) != 2*len(strokes) {
				t.Fatalf("%s: unexpected report count %d", tc.name, len(writes))
			}
			for j, s := range strokes {
				if !bytes.Equal(writes[2*j], s.Report()) || !bytes.Equal(writes[2*j+1], keyUpReport) {
					t.Fatalf("%s: mismatch at stroke %d", tc.name, j)
				}
			}
			if i >= 0 {
				samples = append(samples, elapsed)
				reports += len(out.writes)
			}
		}
		slices.Sort(samples)
		t.Logf("%s n=%d median=%s p95=%s reports=%d", tc.name, tc.trials, samples[(tc.trials-1)/2], samples[(tc.trials*95-1)/100], reports)
	}
}
