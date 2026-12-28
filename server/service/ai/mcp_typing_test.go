package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"NanoKVM-Server/service/hid"
	"NanoKVM-Server/service/inputrouter"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Block one write to make a reconnect at a specific stroke deterministic.
type typingOutput struct {
	remoteRouteOutput
	blockAt  int
	blocked  chan struct{}
	resume   chan struct{}
	failAt   int
	attempts int
}

func (w *typingOutput) WriteKeyboardReport(report []byte) error {
	w.attempts++
	if w.attempts == w.blockAt {
		close(w.blocked)
		<-w.resume
	}
	if w.failAt != 0 && w.attempts >= w.failAt {
		return errors.New("private device error")
	}
	return w.write(report)
}

func typingSession(t *testing.T, output *typingOutput) (*Remote, func() *mcp.ClientSession) {
	t.Helper()
	return typingControllerSession(t, output, nil, func() (bool, error) { return false, nil })
}

func typingControllerSession(t *testing.T, output *typingOutput, bridge *memfabBridge, enabled func() (bool, error)) (*Remote, func() *mcp.ClientSession) {
	t.Helper()
	remote := &Remote{router: inputrouter.New(output, nil), keyboardLayoutPath: filepath.Join(t.TempDir(), "layout")}
	remote.pointerModeStatus = hid.GetPointerModeStatus
	remote.mouseState = func() (hid.PointerModeStatus, [4]byte, bool) {
		return hid.PointerModeStatus{Mode: hid.PointerModeAbsolute}, [4]byte{}, false
	}
	server := newMCPServer()
	names := registerTools(server, remote, nil)
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)
	controller := newMCPController(server, handler, bridge, enabled, names)
	return remote, func() *mcp.ClientSession {
		c, err := connectTestMCPHTTPClient(t, controller, "")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
}

func typingCall(t *testing.T, c *mcp.ClientSession, tool, args string, wantError bool) TypeTextResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	res, err := c.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: json.RawMessage(args)})
	if err != nil || res.IsError != wantError {
		t.Fatalf("%s result: %+v, %v", tool, res, err)
	}
	data, _ := json.Marshal(res)
	if bytes.Contains(data, []byte("private device error")) || bytes.Contains(data, []byte("secret-sample")) {
		t.Fatalf("private data in %s output", tool)
	}
	if wantError {
		return TypeTextResult{}
	}
	data, _ = json.Marshal(res.StructuredContent)
	var result TypeTextResult
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestTypingReconnect(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		t.Run(fmt.Sprint("cancel=", cancel), func(t *testing.T) {
			out := &typingOutput{blockAt: 3, blocked: make(chan struct{}), resume: make(chan struct{})}
			_, connect := typingSession(t, out)
			first, second := connect(), connect()
			const body = `{"operationId":"op-1","text":"secret-sample","delayMs":1}`
			const id = `{"operationId":"op-1"}`
			ctx, drop := context.WithCancel(t.Context())
			defer drop()
			done := make(chan struct{})
			go func() {
				defer close(done)
				_, _ = first.CallTool(ctx, &mcp.CallToolParams{Name: "type_text", Arguments: json.RawMessage(body)})
			}()
			unblock := sync.OnceFunc(func() { close(out.resume) })
			defer unblock()
			select {
			case <-out.blocked:
			case <-time.After(2 * time.Second):
				t.Fatal("dispatch did not start")
			}
			drop()
			// The writer holds both input locks. Reads must still finish and
			// leave the running paste and its partly dispatched stroke alone.
			readDiagnostic[InputStatusResult](t, second, "input_status", "{}")
			readDiagnostic[PreflightTextResult](t, second, "preflight_text", `{"text":"secret-sample…🙂"}`)
			if out.attempts != 3 {
				t.Fatal("diagnostic sent a report")
			}
			for _, tc := range [][2]string{{"type_text_status", id}, {"type_text", body}} {
				s := typingCall(t, second, tc[0], tc[1], false)
				if s.Typed != 1 || s.Status != "running" || s.Total != 13 || s.OperationID != "op-1" {
					t.Fatalf("bad progress %+v", s)
				}
			}
			for _, args := range []string{
				`{"text":"secret-sample"}`, strings.Replace(body, "secret-sample", "different", 1), strings.Replace(body, "Ms\":1", "Ms\":2", 1),
				strings.TrimSuffix(body, "}") + `,"observe":{}}`, strings.Replace(body, "op-1", "other", 1),
			} {
				typingCall(t, second, "type_text", args, true)
			}
			if cancel {
				for i := 0; i < 2; i++ {
					if !typingCall(t, second, "cancel_type_text", id, false).CancelRequested {
						t.Fatal("cancellation not accepted")
					}
				}
			}
			unblock()
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("client did not disconnect")
			}
			last := connect()
			s := typingCall(t, last, "type_text_status", id, false)
			for deadline := time.Now().Add(2 * time.Second); s.Status == "running" && time.Now().Before(deadline); {
				time.Sleep(5 * time.Millisecond)
				s = typingCall(t, last, "type_text_status", id, false)
			}
			if s.Status == "running" || s.ExpiresAt == "" {
				t.Fatalf("no terminal state: %+v", s)
			}
			if cancel {
				if s.Status != "interrupted" || s.Reason != "cancelled" || !strings.Contains(s.NextStep, "screenshot") || !s.PartialCharacter || s.Typed != 1 || len(out.writes) != 4 {
					t.Fatalf("cancelled: %+v writes=%d", s, len(out.writes))
				}
			} else if s.Status != "completed" || s.Typed != 13 || s.PartialCharacter || len(out.writes) != 26 {
				t.Fatalf("completed: %+v writes=%d", s, len(out.writes))
			}
			writes := len(out.writes)
			if !bytes.Equal(out.writes[writes-1], keyUpReport) {
				t.Fatal("key left down")
			}
			if typingCall(t, last, "type_text", body, false) != s || typingCall(t, last, "cancel_type_text", id, false) != s || len(out.writes) != writes {
				t.Fatal("terminal replay changed state")
			}
			typingCall(t, last, "press_keys", `{"keys":["ShiftLeft"],"holdMs":1}`, false)
			if len(out.writes) != writes+2 || !bytes.Equal(out.writes[writes+1], keyUpReport) {
				t.Fatal("next key failed")
			}
		})
	}
}

func TestTypingDeduplicationAndObservation(t *testing.T) {
	f := newObservationTest(t, nil)
	const body = `{"operationId":"crop123","text":"a…","observe":{}}`
	original := typingCall(t, f.client, "type_text", body, false)
	if original.Observation == nil || !original.Observation.OK || original.Typed != 2 || original.ReplacedCount != 1 || original.Status != "completed" {
		t.Fatalf("%+v", original)
	}
	retry := typingCall(t, f.client, "type_text", `{"operationId":"crop123","text":"a…","delayMs":30,"observe":{"delayMs":150,"timeoutMs":2000,"quality":85}}`, false)
	original.Observation = nil
	if original != retry {
		t.Fatalf("retry %+v", retry)
	}
	for _, o := range []string{`{"quality":99}`, `{"detectChange":true}`, `{"w":100,"h":50}`, `{"delayMs":0}`, `{"timeoutMs":3000}`} {
		typingCall(t, f.client, "type_text", strings.Replace(body, "{}", o, 1), true)
	}
	if len(f.output.writes) != 8 || len(f.requests) != 1 {
		t.Fatal("repeated input or observation")
	}
}

func TestTypingOperationBounds(t *testing.T) {
	out := &typingOutput{}
	r, connect := typingSession(t, out)
	c := connect()
	for _, id := range []string{`null`, `""`, `"a b"`, `"bad/id"`, `"` + strings.Repeat("x", 65) + `"`} {
		typingCall(t, c, "type_text", `{"operationId":`+id+`,"text":"hello"}`, true)
	}
	const id = `{"operationId":"unknown"}`
	typingCall(t, c, "type_text_status", id, true)
	typingCall(t, c, "cancel_type_text", id, true)
	typingCall(t, c, "type_text", `{"operationId":"bad","text":"a🙂"}`, true)
	typingCall(t, c, "type_text", `{"operationId":"bad","text":"a🙂"}`, false)
	for i := 1; i < maxTypingOperations; i++ {
		op, _, err := r.typing.begin(TypeTextParams{OperationID: fmt.Sprint(i)}, nil)
		if err != nil {
			t.Fatal(err)
		}
		op.finish("", false)
	}
	typingCall(t, c, "type_text", `{"operationId":"overflow","text":"x"}`, true)
	s := typingCall(t, c, "type_text_status", `{"operationId":"bad"}`, false)
	if s.Status != "interrupted" || s.Reason != "invalid_text" {
		t.Fatalf("record evicted %+v", s)
	}
	r.typing.prune(time.Now().Add(typingRetention))
	typingCall(t, c, "type_text_status", `{"operationId":"bad"}`, true)
	if len(out.writes) != 0 || len(r.typing.entries) != 0 {
		t.Fatal("unexpected writes or retained IDs")
	}
}

func TestTypingReleaseFailure(t *testing.T) {
	out := &typingOutput{failAt: 2}
	_, connect := typingSession(t, out)
	c := connect()
	const body = `{"operationId":"op","text":"secret-sample","delayMs":1}`
	s := typingCall(t, c, "type_text", body, false)
	if s.Status != "interrupted" || !s.ReleaseFailed || !strings.Contains(s.NextStep, "keyboard state") || s.Typed != 0 || !s.PartialCharacter || out.attempts != 3 {
		t.Fatalf("missing release warning, %+v attempts=%d", s, out.attempts)
	}
	if typingCall(t, c, "type_text", body, false) != s || out.attempts != 3 {
		t.Fatal("retried failed operation")
	}
}

func TestTypingConcurrentReservation(t *testing.T) {
	var registry typingRegistry
	var group sync.WaitGroup
	var owners int
	var mu sync.Mutex
	start := make(chan struct{})
	for range 32 {
		group.Go(func() {
			<-start
			op, previous, err := registry.begin(TypeTextParams{OperationID: "same", Text: "a"}, nil)
			if err != nil {
				t.Error(err)
			} else if op != nil {
				mu.Lock()
				owners++
				mu.Unlock()
			} else if previous == nil || previous.Status != "running" {
				t.Errorf("missing retry state: %+v", previous)
			}
		})
	}
	close(start)
	group.Wait()
	if owners != 1 {
		t.Fatalf("dispatch reservations = %d", owners)
	}
}

func TestTypingExpiredIDDuringAnotherOperation(t *testing.T) {
	var registry typingRegistry
	args := TypeTextParams{OperationID: "previous", Text: "a"}
	old, _, err := registry.begin(args, nil)
	if err != nil {
		t.Fatal(err)
	}
	old.finish("", false)
	active, _, err := registry.begin(TypeTextParams{OperationID: "current", Text: "b"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	old.expires = time.Now().Add(-time.Second)
	if _, _, err := registry.begin(args, nil); err == nil || registry.active != active {
		t.Fatal("expired ID displaced the active operation")
	}
}

func TestTypingCaptureFailure(t *testing.T) {
	f := newObservationTest(t, nil)
	captures := 0
	captureSnapshot = func(context.Context, SnapshotRequest) (SnapshotHeader, []byte, error) {
		captures++
		return SnapshotHeader{RetCode: -5, Message: "snapshot disabled"}, nil, nil
	}
	const before = `{"operationId":"before","text":"a","observe":{"detectChange":true}}`
	typingCall(t, f.client, "type_text", before, true)
	s := typingCall(t, f.client, "type_text", before, false)
	if s.Status != "interrupted" || s.Reason != "baseline_failed" || s.Typed != 0 || len(f.output.writes) != 0 || captures != 1 {
		t.Fatalf("baseline failure: %+v", s)
	}
	const after = `{"operationId":"after","text":"a","delayMs":1,"observe":{"delayMs":0}}`
	s = typingCall(t, f.client, "type_text", after, false)
	if s.Status != "completed" || s.Observation == nil || s.Observation.OK || s.Typed != 1 {
		t.Fatalf("failed observation lost dispatch state: %+v", s)
	}
	s.Observation = nil
	if typingCall(t, f.client, "type_text", after, false) != s || captures != 2 || len(f.output.writes) != 2 {
		t.Fatal("retry after a failed observation repeated input or capture")
	}
}

func TestTypingCancelDuringBaseline(t *testing.T) {
	out := &typingOutput{}
	_, connect := typingSession(t, out)
	sender, control := connect(), connect()
	started := make(chan struct{})
	previous := captureSnapshot
	t.Cleanup(func() { captureSnapshot = previous })
	captureSnapshot = func(ctx context.Context, _ SnapshotRequest) (SnapshotHeader, []byte, error) {
		close(started)
		<-ctx.Done()
		return snapshotContextFailure(ctx.Err())
	}
	const args = `{"operationId":"slow","text":"secret-sample","observe":{"detectChange":true,"timeoutMs":10000}}`
	const id = `{"operationId":"slow"}`
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		result, err := sender.CallTool(ctx, &mcp.CallToolParams{Name: "type_text", Arguments: json.RawMessage(args)})
		if err == nil && result.IsError {
			err = errors.New("cancellation returned a tool error")
		}
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("baseline did not start")
	}
	if s := typingCall(t, control, "type_text", args, false); s.Status != "running" || s.Typed != 0 {
		t.Fatalf("retry while capturing: %+v", s)
	}
	typingCall(t, control, "cancel_type_text", id, false)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("stop waited for the baseline timeout")
	}
	s := typingCall(t, control, "type_text_status", id, false)
	if s.Status != "interrupted" || s.Reason != "cancelled" || !s.CancelRequested || s.Typed != 0 ||
		typingCall(t, control, "type_text", args, false) != s || len(out.writes) != 0 {
		t.Fatalf("cancel before dispatch: %+v writes=%d", s, len(out.writes))
	}
}

func TestTypingBusyDoesNotQueue(t *testing.T) {
	out := &typingOutput{}
	r, connect := typingSession(t, out)
	c := connect()
	const args = `{"operationId":"busy","text":"a"}`
	r.hidMu.Lock()
	unlock := sync.OnceFunc(r.hidMu.Unlock)
	defer unlock()
	s := typingCall(t, c, "type_text", args, false)
	unlock()
	if s.Status != "interrupted" || s.Reason != "input_busy" || s.Typed != 0 ||
		typingCall(t, c, "type_text", args, false) != s || len(out.writes) != 0 {
		t.Fatalf("busy operation replayed: %+v", s)
	}
}

func TestTypingMultiStrokeProgress(t *testing.T) {
	// The first period is released but the ellipsis is not complete.
	out := &typingOutput{failAt: 3}
	_, connect := typingSession(t, out)
	c := connect()
	s := typingCall(t, c, "type_text", `{"operationId":"ellipsis","text":"…","delayMs":1}`, false)
	if s.Status != "interrupted" || s.Reason != "dispatch_failed" || s.Typed != 0 ||
		s.Total != 1 || !s.PartialCharacter || s.ReleaseFailed || len(out.writes) != 2 {
		t.Fatalf("failed multi-stroke substitution: %+v", s)
	}
}

// A client reconnecting to stop a paste must not need the lock held by
// another session's tools/list, even while a key-down is in progress.
func TestTypingCancelDuringMemoryDiscovery(t *testing.T) {
	out := &typingOutput{blockAt: 3, blocked: make(chan struct{}), resume: make(chan struct{})}
	resume := sync.OnceFunc(func() { close(out.resume) })
	defer resume()
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	var lookups atomic.Int32
	bridge := newTestMemfabBridge(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if lookups.Add(1) == 1 {
			close(entered)
		}
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(memfabToolsResponse{Version: 1, Tools: testMemfabDescriptors()})
	}))
	_, connect := typingControllerSession(t, out, bridge, func() (bool, error) { return true, nil })
	writer, browser := connect(), connect()
	done := make(chan error, 1)
	go func() {
		_, err := writer.CallTool(t.Context(), &mcp.CallToolParams{Name: "type_text",
			Arguments: json.RawMessage(`{"operationId":"busy-list","text":"abcd","delayMs":1}`)})
		done <- err
	}()
	select {
	case <-out.blocked:
	case <-time.After(2 * time.Second):
		t.Fatal("paste did not start")
	}
	listed := make(chan error, 1)
	go func() {
		_, err := browser.ListTools(t.Context(), nil)
		listed <- err
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("missing descriptor lookup")
	}
	second := connect()
	const id = `{"operationId":"busy-list"}`
	if s := typingCall(t, second, "type_text_status", id, false); s.Status != "running" || s.Typed != 1 {
		t.Fatal(s)
	}
	if s := typingCall(t, second, "cancel_type_text", id, false); !s.CancelRequested {
		t.Fatal(s)
	}
	resume()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	s := typingCall(t, second, "type_text_status", id, false)
	if s.Reason != "cancelled" || s.ReleaseFailed || len(out.writes) != 4 || !bytes.Equal(out.writes[3], keyUpReport) {
		t.Fatalf("status=%+v writes=%d", s, len(out.writes))
	}
	select {
	case <-listed:
		t.Fatal("discovery finished before cancellation")
	default:
	}
	unblock()
	if err := <-listed; err != nil || lookups.Load() != 1 {
		t.Fatalf("list error=%v lookups=%d", err, lookups.Load())
	}
}
