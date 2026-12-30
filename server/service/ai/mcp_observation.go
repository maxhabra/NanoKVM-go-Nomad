package ai

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	defaultObservationDelayMS   = 150
	defaultObservationTimeoutMS = 2000
)

type ObservationParams struct {
	ScreenshotParams
	WaitFor      string `json:"waitFor,omitempty" jsonschema:"change waits for a difference from before input. settled also needs 200 ms quiet. Omit delayMs and detectChange. Check observation.wait.status and any JPEG even on timeout."`
	DetectChange bool   `json:"detectChange,omitempty" jsonschema:"Compare once before/after input. Check change.error before change.detected. For delayed changes use waitFor instead."`
	DelayMS      *int   `json:"delayMs,omitempty" jsonschema:"Capture delay after release (default 150 ms, 0 immediate). Try 300–500 ms for menus."`
}

// The SDK validates this schema before calling any input handler. Pointers
// distinguish omitted fields from explicit zero, but null is never a request.
func actionSchema[T any](example T) *jsonschema.Schema {
	schema, err := jsonschema.For[T](nil)
	if err != nil {
		panic(err)
	}
	schema.Examples = []any{example}
	observe := schema.Properties["observe"]
	observe.Type, observe.Types = "object", nil
	observe.Description = "Dispatch alone cannot verify the UI. Use {} or x/y/w/h for a known region. Reuse the JPEG. If observation.ok is false, use screenshot without repeating input."
	configureScreenshotSchema(observe)
	observe.Properties["waitFor"].Enum = waitConditions
	delay := observe.Properties["delayMs"]
	delay.Type, delay.Types = "integer", nil
	delay.Minimum, delay.Maximum = new(0.0), new(float64(snapshotTimeoutMaxMS-1))
	observe.Properties["timeoutMs"].Description = "Total after input including capture (default 2000 ms). Must exceed observe.delayMs. waitFor or detectChange gets a separate equal baseline budget. Baseline failure prevents input."
	return schema
}

func screenshotSchema() *jsonschema.Schema {
	schema, err := jsonschema.For[ScreenshotParams](nil)
	if err != nil {
		panic(err)
	}
	configureScreenshotSchema(schema)
	// Sample coordinates can be mistaken for the current field on recovery.
	schema.Examples = []any{ScreenshotParams{}}
	return schema
}

func configureScreenshotSchema(observe *jsonschema.Schema) {
	integer := func(name string, min, max float64) {
		field := observe.Properties[name]
		field.Type, field.Types = "integer", nil
		field.Minimum, field.Maximum = &min, &max
	}
	integer("quality", 1, 100)
	integer("timeoutMs", 1, snapshotTimeoutMaxMS)

	for _, field := range []string{"x", "y", "w", "h"} {
		integer(field, 0, math.MaxInt32)
	}
	observe.Properties["quality"].Description = "JPEG quality (default 85, navigation 75, fine text 90)."
	observe.Properties["timeoutMs"].Description = "Capture budget including probes and retries (default 2000 ms)."
}

func (o *ObservationParams) delayMS() int {
	if o.WaitFor != "" {
		return 0
	}
	if o.DelayMS == nil {
		return defaultObservationDelayMS
	}
	return *o.DelayMS
}

func (o ScreenshotParams) timeoutMS() int {
	if o.TimeoutMS == nil {
		return defaultObservationTimeoutMS
	}
	return *o.TimeoutMS
}

// Check relationships between fields before dispatching even the first report.
func (o *ObservationParams) validate() error {
	if o == nil {
		return nil
	}
	if o.WaitFor != "" && (o.DelayMS != nil || o.DetectChange) {
		return fmt.Errorf("observe.waitFor replaces delayMs and detectChange. No input was sent")
	}
	if o.delayMS() >= o.timeoutMS() {
		return fmt.Errorf("observe.timeoutMs must exceed observe.delayMs. No input was sent")
	}
	if err := o.ScreenshotParams.validate(); err != nil {
		return fmt.Errorf("observe: %w. No input was sent", err)
	}
	return nil
}

func (o ScreenshotParams) validate() error {
	if o.W == 0 && o.H == 0 && o.X == 0 && o.Y == 0 {
		return nil
	}
	if o.W == 0 || o.H == 0 {
		return fmt.Errorf("crops require both w and h")
	}
	// Leave room for the encoder's minimum size and even boundary on ARMv7.
	if o.X > math.MaxInt32-max(o.W, minimumCropPixels)-1 || o.Y > math.MaxInt32-max(o.H, minimumCropPixels)-1 {
		return fmt.Errorf("crop exceeds the snapshot coordinate range")
	}
	return nil
}

// Expand to even encoder boundaries so an odd origin does not lose the
// rightmost or bottom pixel. The result reports the applied rectangle.
func (o ScreenshotParams) aligned() ScreenshotParams {
	input := o
	if input.W > 0 {
		input.X, input.Y = o.X&^1, o.Y&^1
		input.W = max(minimumCropPixels, ((o.X+o.W+1)&^1)-input.X)
		input.H = max(minimumCropPixels, ((o.Y+o.H+1)&^1)-input.Y)
	}
	return input
}

// Called only once the input session and HID lock have been released. Never
// return an MCP tool error for a failed observation of a completed action.
func observeAfterInput(ctx context.Context, limiter *toolRateLimiter, o *ObservationParams, baseline *screenBaseline) (*mcp.CallToolResult, *ScreenshotResult) {
	if o == nil {
		return nil, nil
	}
	if o.WaitFor != "" {
		return waitForScreen(ctx, limiter, o.ScreenshotParams, o.WaitFor, baseline)
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(o.timeoutMS())*time.Millisecond)
	defer cancel()
	if delay := o.delayMS(); delay > 0 {
		select {
		case <-ctx.Done():
		case <-time.After(time.Duration(delay) * time.Millisecond):
		}
	}

	var output ScreenshotResult
	var jpeg []byte
	if ctx.Err() == nil {
		// The baseline may have just taken the screenshot slot. Wait for
		// the paired frame within this observation's original time budget.
		var err error
		if baseline != nil && limiter != nil {
			err = limiter.wait(ctx, "screenshot")
		} else {
			err = checkRate(limiter, "screenshot")
		}
		if err != nil {
			output.Message = err.Error()
		} else {
			input := o.ScreenshotParams
			input.TimeoutMS = new(o.timeoutMS() - o.delayMS())
			output, jpeg = takeScreenshot(ctx, input)
			if baseline != nil && output.OK {
				output.Change = baseline.compare(ctx, output, jpeg, o.ScreenshotParams, false)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		header, _, _ := snapshotContextFailure(err)
		output = ScreenshotResult{RetCode: header.RetCode, Message: header.Message}
	}
	if !output.OK {
		output.Message += ". Input was sent. Inspect with screenshot before retrying input."
		return nil, &output
	}
	return screenshotImage(jpeg), &output
}
