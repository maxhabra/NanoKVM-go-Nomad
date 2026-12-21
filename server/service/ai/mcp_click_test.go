package ai

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"NanoKVM-Server/proto"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func testControlClient(t *testing.T, remote *Remote) *mcp.ClientSession {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	names := registerTools(server, remote, nil)
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)
	controller := newMCPController(server, handler, nil, func() (bool, error) { return false, nil }, names)
	client, err := connectTestMCPHTTPClient(t, controller, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	return client
}

// Exercise tools/call through the SDK so schema validation and JSON decoding
// cannot silently turn a present zero (or null) into an omitted coordinate.
func TestMCPClickMouse(t *testing.T) {
	oldPortal, oldProfile := loadPortalConfig, loadInputProfileConfig
	loadPortalConfig = func() (*proto.PortalConfig, bool, error) { return nil, false, nil }
	loadInputProfileConfig = func() (*proto.InputProfileConfig, bool, error) { return nil, false, nil }
	t.Cleanup(func() { loadPortalConfig, loadInputProfileConfig = oldPortal, oldProfile })

	output := &remoteRouteOutput{}
	client := testControlClient(t, newTestRemote(output))

	for _, tc := range []struct {
		name string
		args string
		want [][]byte // nil means a tool error and no HID reports
	}{
		{"ambiguous", `{"button":"left","x":0.6,"y":0.4}`, nil},
		{"implicit with zero x", `{"button":"left","x":0}`, nil},
		{"implicit with zero y", `{"button":"left","y":0}`, nil},
		{"relative with origin", `{"button":"left","mode":"relative","x":0,"y":0}`, nil},
		{"relative with y", `{"button":"left","mode":"relative","y":0.5}`, nil},
		{"implicit with space", `{"button":"left","coordinateSpace":"content"}`, nil},
		{"relative with space", `{"button":"left","mode":"relative","coordinateSpace":"source"}`, nil},
		{"absolute without point", `{"button":"left","mode":"absolute"}`, nil},
		{"absolute without y", `{"button":"left","mode":"absolute","x":0}`, nil},
		{"unknown space", `{"button":"left","mode":"absolute","x":0.2,"y":0.4,"coordinateSpace":"pixels"}`, nil},
		{"negative x", `{"button":"left","mode":"absolute","x":-0.01,"y":0}`, nil},
		{"pixel y", `{"button":"left","mode":"absolute","x":0,"y":480}`, nil},
		{"unsupported button", `{"button":"middle","mode":"absolute","x":0,"y":0}`, nil},
		{"unknown mode", `{"button":"left","mode":"auto"}`, nil},
		{"blank button", `{"button":" "}`, nil},
		{"relative with zero", `{"button":"left","mode":"relative","x":0}`, nil},
		{"missing axis", `{"button":"left","mode":"absolute","y":0}`, nil},
		{"null x", `{"button":"left","x":null}`, nil},
		{"null y", `{"button":"left","mode":"relative","y":null}`, nil},
		{"wrong type", `{"button":"left","mode":"absolute","x":"0","y":0}`, nil},
		{"blank mode", `{"button":"left","mode":" "}`, nil},
		{"blank space", `{"button":"left","coordinateSpace":""}`, nil},
		{"unknown fields", `{"button":"left","pixelX":100,"pixelY":200}`, nil},
		{"missing button", `{"mode":"absolute","x":0,"y":0}`, nil},
		{"pointer", `{"button":"left"}`, [][]byte{{1, 0, 0, 0}, {0, 0, 0, 0}}},
		{"relative double", `{"button":"middle","mode":"relative","clicks":2}`, [][]byte{
			{4, 0, 0, 0}, {0, 0, 0, 0}, {4, 0, 0, 0}, {0, 0, 0, 0},
		}},
		{"absolute", `{"button":"left","mode":"absolute","x":0.6,"y":0.4}`, [][]byte{
			{1, 1, 0xcc, 0x4c, 0x33, 0x33, 0}, {1, 0, 0xcc, 0x4c, 0x33, 0x33, 0},
		}},
		{"origin", `{"button":"left","mode":"absolute","x":0,"y":0,"coordinateSpace":"content"}`, [][]byte{
			{1, 1, 0, 0, 0, 0, 0}, {1, 0, 0, 0, 0, 0, 0},
		}},
		{"source edge", `{"button":"right","mode":" Absolute ","x":1,"y":0,"coordinateSpace":"SOURCE"}`, [][]byte{
			{1, 2, 0xff, 0x7f, 0, 0, 0}, {1, 0, 0xff, 0x7f, 0, 0, 0},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			output.writes = nil
			result, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: "click_mouse", Arguments: json.RawMessage(tc.args)})
			if err != nil {
				t.Fatal(err)
			}
			if result.IsError != (tc.want == nil) || !reflect.DeepEqual(output.writes, tc.want) {
				t.Fatalf("isError=%v content=%v writes=%v, want writes=%v", result.IsError, result.Content, output.writes, tc.want)
			}
			if !result.IsError {
				data, err := json.Marshal(result.StructuredContent)
				if err != nil || string(data) != `{"ok":true}` {
					t.Fatalf("unexpected click result: %s (%v)", data, err)
				}
			} else if tc.name == "ambiguous" {
				if len(result.Content) != 1 {
					t.Fatalf("expected a single tool error, got %v", result.Content)
				}
				message, ok := result.Content[0].(*mcp.TextContent)
				if !ok || !strings.Contains(message.Text, "absolute") || !strings.Contains(message.Text, "No input was sent") {
					t.Fatalf("missing recovery guidance: %v", message)
				}
			}
		})
	}
}
