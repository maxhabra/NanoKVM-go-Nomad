package ai

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"regexp"
	"sync"
	"time"
	"unicode/utf8"

	"NanoKVM-Server/keyboardlayout"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	typingIDPattern     = `^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`
	typingRetention     = 10 * time.Minute
	maxTypingOperations = 256
)

var validTypingID = regexp.MustCompile(typingIDPattern)

type TypingIDParams struct {
	OperationID string `json:"operationId" jsonschema:"Reuse the exact ID saved before type_text. For example, after reconnecting send only that operationId, without text or options."`
}

func typingIDSchema() *jsonschema.Schema {
	schema, err := jsonschema.For[TypingIDParams](nil)
	if err != nil {
		panic(err)
	}
	schema.Properties["operationId"].Pattern = typingIDPattern
	// Do not advertise a reusable literal ID. Clients may copy examples verbatim.
	return schema
}

// One registry per authenticated MCP server. IDs deliberately outlive a single
// transport session. Neither input text, key reports nor images are retained.
type typingRegistry struct {
	mu      sync.Mutex
	key     [32]byte
	entries map[string]*typingOperation
	active  *typingOperation
}

type typingOperation struct {
	mu             sync.Mutex
	fingerprint    [32]byte
	result         TypingProgress
	stop           chan struct{}
	cancelBaseline context.CancelFunc
	expires        time.Time
}

// Match effective options, including defaults, without storing the request.
func typingFingerprint(key []byte, input TypeTextParams) [32]byte {
	if o := input.Observe; o != nil {
		options := *o
		options.DelayMS, options.TimeoutMS = new(o.delayMS()), new(o.timeoutMS())
		if options.Quality == 0 {
			options.Quality = 85
		}
		input.Observe = &options
	}
	mac := hmac.New(sha256.New, key)
	_ = json.NewEncoder(mac).Encode(input)
	return [32]byte(mac.Sum(nil))
}

func (r *typingRegistry) prune(now time.Time) {
	for id, op := range r.entries {
		op.mu.Lock()
		if !op.expires.IsZero() && !now.Before(op.expires) {
			delete(r.entries, id)
		}
		op.mu.Unlock()
	}
}

// Reserve before the baseline or any HID write. A retry bypasses the dispatch
// rate limit and HID mutex, so it can return progress even during a long paste.
func (r *typingRegistry) begin(input TypeTextParams, limiter *toolRateLimiter) (*typingOperation, *TypingProgress, error) {
	id := input.OperationID
	if id != "" && !validTypingID.MatchString(id) {
		return nil, nil, errors.New("invalid operationId")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.active != nil && r.active.snapshot(false).Status != "running" {
		r.active = nil
	}
	// An expired ID must not bypass the busy check as a supposed retry.
	if id != "" {
		r.prune(time.Now())
	}
	if r.active != nil && r.entries[id] == nil {
		return nil, nil, errors.New("another typing operation is running. No input was sent")
	}
	if id == "" {
		return nil, nil, checkRate(limiter, "type_text")
	}
	if r.entries == nil {
		r.entries = make(map[string]*typingOperation)
		rand.Read(r.key[:])
	}
	fp := typingFingerprint(r.key[:], input)
	if op := r.entries[id]; op != nil {
		if op.fingerprint != fp {
			return nil, nil, errors.New("operationId already used with different text or options. No additional input was sent")
		}
		status := op.snapshot(false)
		return nil, &status, nil
	}
	if len(r.entries) >= maxTypingOperations {
		return nil, nil, errors.New("typing operation history full. Wait for IDs to expire. No input was sent")
	}
	if err := checkRate(limiter, "type_text"); err != nil {
		return nil, nil, err
	}
	op := &typingOperation{fingerprint: fp, stop: make(chan struct{}), result: TypingProgress{
		OperationID: id, Status: "running", Total: utf8.RuneCountInString(input.Text),
	}}
	r.entries[id] = op
	r.active = op
	return op, nil, nil
}

func (op *typingOperation) snapshot(cancel bool) TypingProgress {
	op.mu.Lock()
	defer op.mu.Unlock()
	if cancel && op.result.Status == "running" && !op.result.CancelRequested {
		op.result.CancelRequested = true
		close(op.stop)
		if op.cancelBaseline != nil {
			op.cancelBaseline()
		}
	}
	return op.result
}

// The optional change-detection baseline may wait up to 30 seconds. Let an
// explicit stop interrupt that wait without coupling HID dispatch to HTTP.
func (op *typingOperation) captureBaseline(ctx context.Context, limiter *toolRateLimiter, o *ObservationParams) (*screenBaseline, error) {
	if op == nil || !o.needsBaseline() {
		return beforeInput(ctx, limiter, o)
	}
	op.mu.Lock()
	if op.result.CancelRequested {
		op.mu.Unlock()
		return nil, context.Canceled
	}
	ctx, cancel := context.WithCancel(ctx)
	op.cancelBaseline = cancel
	op.mu.Unlock()
	defer func() {
		cancel()
		op.mu.Lock()
		op.cancelBaseline = nil
		op.mu.Unlock()
	}()
	return beforeInput(ctx, limiter, o)
}

func (op *typingOperation) finish(reason string, releaseFailed bool) TypingProgress {
	if op == nil {
		return TypingProgress{}
	}
	op.mu.Lock()
	defer op.mu.Unlock()
	op.result.Status = "completed"
	if reason != "" || releaseFailed {
		op.result.Status = "interrupted"
		op.result.NextStep = "Call screenshot with {} to inspect the field and caret. Do not click, type or resume from typed alone."
		if releaseFailed {
			op.result.NextStep = "Verify keyboard state first. " + op.result.NextStep
		}
	}
	op.result.Reason = reason
	op.result.ReleaseFailed = releaseFailed
	op.expires = time.Now().Add(typingRetention)
	op.result.ExpiresAt = op.expires.UTC().Format(time.RFC3339Nano)
	return op.result
}

func typingControlHandler(remote *Remote, limiter *toolRateLimiter, cancel bool) mcp.ToolHandlerFor[TypingIDParams, TypingProgress] {
	return func(_ context.Context, _ *mcp.CallToolRequest, input TypingIDParams) (*mcp.CallToolResult, TypingProgress, error) {
		name := "type_text_status"
		if cancel {
			name = "cancel_type_text"
		}
		if err := checkRate(limiter, name); err != nil {
			return nil, TypingProgress{}, err
		}
		r := &remote.typing
		r.mu.Lock()
		defer r.mu.Unlock()
		r.prune(time.Now())
		op := r.entries[input.OperationID]
		if op == nil {
			return nil, TypingProgress{}, errors.New("Unknown or expired operationId. Call screenshot with {} to check the field. Do not retry the lookup or replay input automatically")
		}
		return nil, op.snapshot(cancel), nil
	}
}

// A lost HTTP response does not cancel typing. A client can explicitly stop it
// through another connection. Always release the router session before publishing
// a terminal state, including on an interrupted key-down or a failed key-up.
func (r *Remote) dispatchText(ctx context.Context, plan keyboardlayout.TextPlan, delay time.Duration, op *typingOperation, fresh bool) (TypingProgress, error) {
	if op == nil {
		if err := r.lockInput(ctx, fresh); err != nil {
			return TypingProgress{}, err
		}
	} else if !r.hidMu.TryLock() {
		return op.finish("input_busy", false), nil
	}
	defer r.hidMu.Unlock()
	reason, err := r.sendText(plan, delay, op)
	releaseErr := r.router.ReleaseInputSession(aiSession, "AI typing finished")
	if op == nil {
		return TypingProgress{Typed: len(plan.StrokeEnds), ReplacedCount: plan.ReplacedCount}, errors.Join(err, releaseErr)
	}
	if reason == "" && releaseErr != nil {
		reason = "release_failed"
	}
	return op.finish(reason, releaseErr != nil), nil
}

func (r *Remote) sendText(plan keyboardlayout.TextPlan, delay time.Duration, op *typingOperation) (string, error) {
	var timer *time.Timer
	if op != nil {
		op.mu.Lock()
		op.result.ReplacedCount = plan.ReplacedCount
		op.mu.Unlock()
	}
	for i, stroke := range plan.Strokes {
		for j, report := range [][]byte{stroke.Report(), keyUpReport} {
			if op != nil {
				select {
				case <-op.stop:
					return "cancelled", nil
				default:
				}
			}
			if err := r.router.RouteVirtualKeyboardSession(aiSession, report); err != nil {
				return "dispatch_failed", err
			}
			if op == nil {
				time.Sleep(delay)
				continue
			}
			op.mu.Lock()
			op.result.PartialCharacter = true
			if j == 1 {
				for op.result.Typed < len(plan.StrokeEnds) && plan.StrokeEnds[op.result.Typed] == i+1 {
					op.result.Typed++
					op.result.PartialCharacter = false
				}
			}
			op.mu.Unlock()
			if timer == nil {
				timer = time.NewTimer(delay)
				defer timer.Stop()
			} else {
				timer.Reset(delay)
			}
			select {
			case <-op.stop:
				if j == 1 && i+1 == len(plan.Strokes) {
					return "", nil
				}
				return "cancelled", nil
			case <-timer.C:
			}
		}
	}
	return "", nil
}
