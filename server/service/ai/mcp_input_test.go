package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"NanoKVM-Server/keyboardlayout"
	"NanoKVM-Server/service/hid"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func readDiagnostic[T any](t *testing.T, c *mcp.ClientSession, name, args string) T {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	res, err := c.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: json.RawMessage(args)})
	if err != nil || res.IsError {
		t.Fatalf("%s: %+v %v", name, res, err)
	}
	for _, part := range res.Content {
		if _, ok := part.(*mcp.ImageContent); ok {
			t.Fatalf("%s unexpectedly returned an image", name)
		}
	}
	data, err := json.Marshal(res)
	if err != nil || bytes.Contains(data, []byte("secret-sample")) || bytes.Contains(data, []byte("private device error")) {
		t.Fatalf("%s leaked private data or failed serialization", name)
	}
	data, err = json.Marshal(res.StructuredContent)
	var got T
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err != nil || decoder.Decode(&got) != nil {
		t.Fatalf("%s: unexpected fields %s", name, data)
	}
	return got
}

func saveInputSetting(t *testing.T, path, value string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(value), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestMCPPreflightAndDispatch(t *testing.T) {
	f := newObservationTest(t, nil)
	for _, id := range []string{"en-US", "fr-CA", "fr-CA-multilingual"} {
		saveInputSetting(t, f.layoutPath, id)
		for _, compatible := range []bool{false, true} {
			saveInputSetting(t, keyboardlayout.PunctuationPath(f.layoutPath), fmt.Sprint(compatible))
			for _, text := range []string{"x\r\n\tA", "é", "áŐč", "’", "…", "C’est déjà l’été…", "C’est déjà l’été… 🙂🙂", "🙂’🙂…"} {
				f.output.writes = nil
				args := fmt.Sprintf(`{"text":%q}`, text)
				d := readDiagnostic[PreflightTextResult](t, f.client, "preflight_text", args)
				if d.Layout != id || d.CompatiblePunctuation != compatible || d.HIDReportsSent != 0 || len(f.output.writes) != 0 || d.Unsupported == nil || d.Substitutions == nil {
					t.Fatalf("bad preview for %s %t %q: %+v", id, compatible, text, d)
				}
				if id == "fr-CA" && compatible && text == "C’est déjà l’été… 🙂🙂" {
					want := []keyboardlayout.Substitution{{From: "’", To: "'", Count: 2}, {From: "…", To: "...", Count: 1}}
					if d.CanType || !reflect.DeepEqual(d.Substitutions, want) || !reflect.DeepEqual(d.Unsupported, []string{"U+1F642"}) {
						t.Fatalf("mixed: %+v", d)
					}
				}
				if text == "🙂’🙂…" && !compatible && id != "fr-CA-multilingual" && !reflect.DeepEqual(d.Unsupported, []string{"U+1F642", "U+2019", "U+2026"}) {
					t.Fatalf("strict: %+v", d)
				}
				if text == "’" && id == "fr-CA-multilingual" && (!d.CanType || len(d.Substitutions) != 0) {
					t.Fatalf("native: %+v", d)
				}
				count := 0
				expected := text
				for _, s := range d.Substitutions {
					expected = strings.ReplaceAll(expected, s.From, s.To)
					count += s.Count
				}
				strict, _ := keyboardlayout.Lookup(id)
				strokes, err := strict.Encode(expected)
				if d.CanType != (err == nil) || d.CanType != (len(d.Unsupported) == 0) {
					t.Fatalf("inconsistent eligibility: %+v", d)
				}
				actual := typingCall(t, f.client, "type_text", fmt.Sprintf(`{"text":%q,"delayMs":1}`, text), !d.CanType)
				if !d.CanType {
					if len(f.output.writes) != 0 {
						t.Fatal("rejected input wrote HID")
					}
					continue
				}
				var want [][]byte
				for _, s := range strokes {
					want = append(want, s.Report(), make([]byte, 8))
				}
				if actual.Typed != utf8.RuneCountInString(text) || actual.ReplacedCount != count || !reflect.DeepEqual(f.output.writes, want) {
					t.Fatalf("dispatch mismatch %s %t %q: %+v %+v", id, compatible, text, d, actual)
				}
			}
		}
	}
	if len(f.requests) != 0 {
		t.Fatal("unexpected snapshot")
	}
}

func TestMCPInputLimit(t *testing.T) {
	f := newObservationTest(t, nil)
	saveInputSetting(t, f.layoutPath, "fr-CA")
	preview := readDiagnostic[PreflightTextResult](t, f.client, "preflight_text", fmt.Sprintf(`{"text":%q}`, strings.Repeat("…", 1024)))
	want := []keyboardlayout.Substitution{{From: "…", To: "...", Count: 1024}}
	if !preview.CanType || !reflect.DeepEqual(preview.Substitutions, want) || len(f.output.writes) != 0 {
		t.Fatalf("maximum expansion: %+v", preview)
	}
	// Exercise the full report sequence without spending two seconds sleeping.
	synctest.Test(t, func(t *testing.T) {
		in := TypeTextParams{Text: strings.Repeat("é", 1024), DelayMS: 1}
		_, got, err := typeTextHandler(f.remote, nil)(t.Context(), nil, in)
		if err != nil || got.Typed != 1024 || got.ReplacedCount != 0 || len(f.output.writes) != 2048 {
			t.Fatalf("maximum paste: %+v, %v, %d reports", got, err, len(f.output.writes))
		}
		for i, report := range f.output.writes {
			var want [8]byte
			if i%2 == 0 {
				want[2] = 56 // Canadian French é
			}
			if !bytes.Equal(report, want[:]) {
				t.Fatalf("report %d: %v", i, report)
			}
		}
	})
}

func TestMCPInputReadOnlyAndRevalidation(t *testing.T) {
	f := newObservationTest(t, nil)
	c := f.client
	s := readDiagnostic[InputStatusResult](t, c, "input_status", "{}")
	if s.Layout != "en-US" || !s.CompatiblePunctuation || s.PointerMode != hid.PointerModeAbsolute || len(s.ActiveRoutes) != 3 {
		t.Fatalf("defaults: %+v", s)
	}
	f.call(t, "input_status", `{"text":"extra"}`, true)
	f.call(t, "preflight_text", `{"text":"a","operationId":"id"}`, true)
	f.call(t, "preflight_text", `{"text":"a","observe":{}}`, true)
	f.call(t, "preflight_text", `{}`, true)
	for _, tool := range []string{"type_text", "preflight_text"} {
		result := f.call(t, tool, fmt.Sprintf(`{"text":%q}`, "secret-sample"+strings.Repeat("🙂", 1012)), true)
		data, _ := json.Marshal(result)
		if bytes.Contains(data, []byte("secret-sample")) {
			t.Errorf("%s echoed overlength input", tool)
		}
	}
	limit := strings.Repeat("é", 1024)
	saveInputSetting(t, f.layoutPath, "fr-CA")
	if d := readDiagnostic[PreflightTextResult](t, c, "preflight_text", fmt.Sprintf(`{"text":%q}`, limit)); !d.CanType {
		t.Fatal(d)
	}
	saveInputSetting(t, f.layoutPath, "en-US")
	f.call(t, "type_text", fmt.Sprintf(`{"text":%q,"observe":{"detectChange":true}}`, limit), true)
	const preview = `{"text":"secret-sample…"}`
	if d := readDiagnostic[PreflightTextResult](t, c, "preflight_text", preview); !d.CanType || len(d.Substitutions) != 1 {
		t.Fatal(d)
	}
	saveInputSetting(t, keyboardlayout.PunctuationPath(f.layoutPath), "false")
	f.call(t, "type_text", preview, true)
	if len(f.output.writes) != 0 || len(f.requests) != 0 || len(f.remote.typing.entries) != 0 || f.remote.typing.active != nil || f.remote.router.Status().Received != 0 {
		t.Fatal("read or rejected call changed state")
	}
	const tracked = `{"text":"a","operationId":"saved","delayMs":1}`
	first := typingCall(t, c, "type_text", tracked, false)
	saveInputSetting(t, f.layoutPath, "secret-sample")
	for _, tool := range []string{"input_status", "preflight_text", "type_text"} {
		args := preview
		if tool == "input_status" {
			args = "{}"
		}
		res := f.call(t, tool, args, true)
		data, _ := json.Marshal(res)
		if bytes.Contains(data, []byte("secret-sample")) {
			t.Fatal("configuration error leaked text")
		}
	}
	if retry := typingCall(t, c, "type_text", tracked, false); retry != first || len(f.output.writes) != 2 {
		t.Fatal("retry revalidated or replayed")
	}
}

func TestMCPInputStatusDuringHIDReset(t *testing.T) {
	r := NewRemote()
	r.keyboardLayoutPath = t.TempDir() + "/layout"
	c := testControlClient(t, r)

	// Keep the real reset locks held until the MCP call returns.
	h := hid.GetHid()
	h.Lock()
	defer h.Unlock()
	want := hid.GetPointerModeStatus()
	s := readDiagnostic[InputStatusResult](t, c, "input_status", "{}")
	if s.PointerMode != want.Mode || s.Switching != want.Switching || s.Degraded != want.Degraded {
		t.Fatalf("status during reset: %+v, want %+v", s, want)
	}
}

func TestMCPInputStatusRedaction(t *testing.T) {
	out := &typingOutput{failAt: 1}
	r, connect := typingSession(t, out)
	r.pointerModeStatus = func() hid.PointerModeStatus {
		return hid.PointerModeStatus{Mode: hid.PointerModeSingleAbsolute, Degraded: true, Error: "secret-sample"}
	}
	c := connect()
	if p := typingCall(t, c, "type_text", `{"operationId":"dispatch","text":"secret-sample"}`, false); p.Reason != "dispatch_failed" {
		t.Fatal(p)
	}
	if r.router.RouteLegacyKeyboardSession(99, []byte{9}, 1, 0) == nil {
		t.Fatal("expected decode rejection")
	}
	s := readDiagnostic[InputStatusResult](t, c, "input_status", "{}")
	counts := s.DeviceWideCounters
	if !s.Degraded || !reflect.DeepEqual(s.ActiveRoutes, []string{"hidg0/keyboard"}) || counts.Rejected != 2 || counts.DecodeRejected != 1 || counts.DispatchFailed != 1 || s.LastDispatchError != "keyboard-state: dispatch failed" || out.attempts != 1 {
		t.Fatalf("status: %+v attempts=%d", s, out.attempts)
	}
}

func TestMCPOnlyDeliveredInputResetsIdleTime(t *testing.T) {
	f := newObservationTest(t, nil)
	for _, tc := range []struct {
		name    string
		args    string
		input   bool
		wantErr bool
	}{
		{"input_status", `{}`, false, false},
		{"preflight_text", `{"text": "a…"}`, false, false},
		{"media_session_help", `{}`, false, false},
		{"click_mouse", `{"button": "left", "x": 0, "y": 0}`, false, true},
		{"move_mouse", `{"mode": "relative", "deltaX": 2}`, true, false},
		{"screenshot", `{}`, false, false},
		{"scroll_mouse", `{"deltaY": 0}`, false, false},
		{"click_mouse", `{"button": "left"}`, true, false},
		{"click_mouse", `{"button": "left", "mode": "absolute", "x": 0.2, "y": 0.4, "coordinateSpace": "source"}`, true, false},
		{"scroll_mouse", `{"deltaY": 1}`, true, false},
		{"press_keys", `{"keys": ["KeyA"], "holdMs": 1}`, true, false},
		{"type_text", `{"text": "a", "delayMs": 1}`, true, false},
		{"screenshot", `{}`, false, false},
		{"click_mouse", `{"button": "left", "mode": "absolute", "x": 0.1}`, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := f.remote.router.LastInput()
			writes := len(f.output.writes)
			f.call(t, tc.name, tc.args, tc.wantErr)
			after := f.remote.router.LastInput()
			if (len(f.output.writes) > writes) != tc.input || after.After(before) != tc.input {
				t.Fatalf("%s: %d reports, last input %v -> %v, expected input=%t", tc.args, len(f.output.writes)-writes, before, after, tc.input)
			}
		})
	}
}
