package ai

import (
	"context"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	screenPollInterval = 100 * time.Millisecond
	screenQuietPeriod  = 200 * time.Millisecond
)

var waitConditions = []any{"change", "settled"}

type WaitForScreenParams struct {
	ScreenshotParams
	WaitFor string `json:"waitFor" jsonschema:"change waits for a difference from the first fresh frame. settled waits for 200 ms without a detected difference, even if already still."`
}

type ScreenWaitResult struct {
	Condition string `json:"condition"`
	Status    string `json:"status" jsonschema:"met, timed_out or error. A returned JPEG alone does not mean the condition was met."`
	Changed   bool   `json:"changed" jsonschema:"At least one change was observed during this wait."`
	Samples   int    `json:"samples" jsonschema:"Validated frames during the wait, excluding any pre-input baseline."`
	ElapsedMS int64  `json:"elapsedMs"`
	Error     string `json:"error,omitempty"`
}

func waitForScreenSchema() *jsonschema.Schema {
	schema, err := jsonschema.For[WaitForScreenParams](nil)
	if err != nil {
		panic(err)
	}
	configureScreenshotSchema(schema)
	schema.Properties["timeoutMs"].Description = "Total wait including initial capture and comparisons (default 2000 ms)."
	schema.Properties["waitFor"].Enum = waitConditions
	schema.Examples = []any{WaitForScreenParams{WaitFor: "settled"}}
	return schema
}

func (remote *Remote) waitForScreenHandler(limiter *toolRateLimiter) mcp.ToolHandlerFor[WaitForScreenParams, ScreenshotResult] {
	return func(ctx context.Context, req *mcp.CallToolRequest, input WaitForScreenParams) (*mcp.CallToolResult, ScreenshotResult, error) {
		if err := input.ScreenshotParams.validate(); err != nil {
			return nil, ScreenshotResult{}, err
		}
		result, output := waitForScreen(ctx, limiter, input.ScreenshotParams, input.WaitFor, nil)
		remote.registerCapture(req, output)
		return result, *output, nil
	}
}

// A standalone settle can start quiet immediately. After input, keep comparing
// against the pre-input frame until something changes, even on a slow host.
// Then anchor the quiet window to the last significant change so gradual
// movement can't disappear into a series of small frame-to-frame differences.
func waitForScreen(ctx context.Context, limiter *toolRateLimiter, input ScreenshotParams, condition string, baseline *screenBaseline) (*mcp.CallToolResult, *ScreenshotResult) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, time.Duration(input.timeoutMS())*time.Millisecond)
	defer cancel()
	afterInput := baseline != nil
	wait := ScreenWaitResult{Condition: condition}
	var last ScreenshotResult
	var jpeg []byte
	var quietSince, next time.Time
	deadline, _ := ctx.Deadline()
	for ctx.Err() == nil {
		if delay := time.Until(next); delay > 0 {
			select {
			case <-ctx.Done():
				continue
			case <-time.After(delay):
			}
		}
		if limiter != nil && limiter.wait(ctx, "screenshot") != nil {
			break
		}
		now := time.Now()
		if !now.Before(deadline) {
			break
		}
		next = now.Add(screenPollInterval)
		input.TimeoutMS = new(max(1, int(deadline.Sub(now).Milliseconds())))
		frame, data := takeScreenshot(ctx, input)
		if !frame.OK {
			if ctx.Err() != nil {
				break
			}
			if frame.RetCode == -13 {
				// A capture can time out before the wait does. Keep the last
				// verified frame, but don't count the gap as a quiet period.
				quietSince = time.Time{}
				continue
			}
			last, jpeg = ScreenshotResult{RetCode: frame.RetCode, Message: frame.Message}, nil
			wait.Status, wait.Error = "error", frame.Message
			break
		}
		now = time.Now()
		if !now.Before(deadline) {
			break
		}
		// Keep the previous verified sample until this one passes. Never
		// publish a partially decoded frame when cancellation wins the race.
		var change ScreenChange
		if baseline != nil {
			change = *baseline.compare(ctx, frame, data, input, true)
		}
		if change.geometryChanged {
			// The old view is no longer a trustworthy fallback.
			last, jpeg = ScreenshotResult{}, nil
		}
		// Neither a first sample nor a geometry mismatch ran the decoder.
		// A valid new view is still useful for inspecting a source change.
		verified := change.Error == ""
		if baseline == nil || change.geometryChanged {
			err := validateWaitFrame(ctx, frame, data)
			verified = err == nil
			if err != nil {
				change.Error = err.Error()
			}
		}
		if ctx.Err() != nil || !time.Now().Before(deadline) {
			break
		}
		if verified {
			last, jpeg = frame, data
			wait.Samples++
		} else {
			last, jpeg = ScreenshotResult{Message: change.Error}, nil
		}
		if change.Error != "" {
			wait.Status, wait.Error = "error", change.Error
			break
		}
		if baseline == nil {
			baseline = &screenBaseline{frame: frame, jpeg: data, validated: true}
			quietSince = now
			continue
		}
		if change.Detected {
			wait.Changed = true
			if condition == "change" {
				wait.Status = "met"
				break
			}
			baseline = &screenBaseline{frame: frame, jpeg: data, validated: true}
			quietSince = now
		} else if condition == "settled" && (!afterInput || wait.Changed) {
			if quietSince.IsZero() {
				quietSince = now
			} else if now.Sub(quietSince) >= screenQuietPeriod {
				wait.Status = "met"
				break
			}
		}
	}
	if wait.Status == "" {
		err := ctx.Err()
		if err == context.Canceled {
			wait.Status, wait.Error = "error", err.Error()
		} else {
			wait.Status, err = "timed_out", context.DeadlineExceeded
		}
		// Never return a pre-input baseline as evidence of dispatch.
		if !last.OK {
			h, _, _ := snapshotContextFailure(err)
			last.RetCode, last.Message = h.RetCode, h.Message
		}
	}
	wait.ElapsedMS = time.Since(start).Milliseconds()
	last.Wait = &wait
	if !last.OK {
		if afterInput {
			last.Message += ". Input was sent. Inspect with screenshot before retrying input."
		}
		return nil, &last
	}
	return screenshotImage(jpeg), &last
}
