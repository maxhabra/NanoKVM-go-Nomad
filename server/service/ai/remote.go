package ai

import (
	"context"
	"fmt"
	"sync"
	"time"

	"NanoKVM-Server/keyboardlayout"
	"NanoKVM-Server/service/hid"
	"NanoKVM-Server/service/inputrouter"
)

const aiSession = hid.InternalInputSessionAI

type Remote struct {
	captures           captureRegistry
	typing             typingRegistry
	keyboardLayoutPath string
	router             *inputrouter.Router
	pointerModeStatus  func() hid.PointerModeStatus
	mouseState         func() (hid.PointerModeStatus, [4]byte, bool)
	hidMu              sync.Mutex
	lastPoint          *[4]byte // last successful MCP absolute target, protected by hidMu
}

func NewRemote() *Remote {
	return &Remote{
		keyboardLayoutPath: hid.KeyboardLayoutFile,
		router:             inputrouter.GetRouter(),
		pointerModeStatus:  hid.GetPointerModeStatus,
		mouseState:         hid.GetHid().MouseState,
	}
}

func (r *Remote) releaseInput() {
	_ = r.router.ReleaseInputSession(aiSession, "AI action complete")
}

func (r *Remote) planText(text string) (keyboardlayout.TextPlan, error) {
	layout, err := keyboardlayout.Load(r.keyboardLayoutPath)
	if err != nil {
		return keyboardlayout.TextPlan{}, fmt.Errorf("load target keyboard layout: %w", err)
	}
	return layout.Plan(text)
}

// A capture or pre-input baseline can go stale behind another HID action.
// Preserve serialization for ordinary input, but never queue a visual target.
func (r *Remote) lockInput(ctx context.Context, fresh bool) error {
	if !fresh {
		r.hidMu.Lock()
	} else if !r.hidMu.TryLock() {
		return fmt.Errorf("input busy. No input was sent. Wait for input to finish and take a fresh screenshot")
	}
	if err := ctx.Err(); err != nil {
		r.hidMu.Unlock()
		return fmt.Errorf("%w. No input was sent", err)
	}
	return nil
}

func (r *Remote) PressKeys(keys []string, hold time.Duration) error {
	return r.pressKeys(context.Background(), keys, hold, false)
}

func (r *Remote) pressKeys(ctx context.Context, keys []string, hold time.Duration, fresh bool) error {
	report, err := buildKeyComboReport(keys)
	if err != nil {
		return err
	}
	if err := r.lockInput(ctx, fresh); err != nil {
		return err
	}
	defer r.hidMu.Unlock()
	defer r.releaseInput()

	if err := r.router.RouteCheckedKeyboard(aiSession, report, ctx.Err); err != nil {
		return err
	}
	time.Sleep(hold)
	return r.router.RouteVirtualKeyboardSession(aiSession, keyUpReport)
}

// The router can block after lockInput succeeds. Check each movement or
// wheel step under its dispatch lock, including split reports.
func (r *Remote) routeMotion(ctx context.Context, report []byte, target *[4]byte, check func() error) error {
	err := r.router.RouteCheckedPointer(aiSession, report, func() error {
		if check != nil {
			if err := check(); err != nil {
				return err
			}
		}
		return ctx.Err()
	})
	// Cancellation before dispatch leaves the previous target valid.
	if err == nil {
		r.lastPoint = target
	} else if err != ctx.Err() {
		r.lastPoint = nil
	}
	return err
}

func (r *Remote) MoveAbsolute(x, y float64) error {
	return r.moveAbsolute(context.Background(), x, y)
}

func (r *Remote) moveAbsolute(ctx context.Context, x, y float64) error {
	point := absolutePoint(x, y)
	if err := r.lockInput(ctx, false); err != nil {
		return err
	}
	defer r.hidMu.Unlock()
	defer r.releaseInput()

	return r.routeMotion(ctx, buildPointerReport(&point, 0, 0), &point, nil)
}

func (r *Remote) MoveRelative(deltaX int, deltaY int) error {
	return r.moveRelative(context.Background(), deltaX, deltaY)
}

func (r *Remote) moveRelative(ctx context.Context, deltaX int, deltaY int) error {
	reports, err := buildRelativeMoveReports(deltaX, deltaY)
	if err != nil || len(reports) == 0 {
		return err
	}
	if err := r.lockInput(ctx, false); err != nil {
		return err
	}
	defer r.hidMu.Unlock()
	defer r.releaseInput()

	for _, report := range reports {
		if err := r.routeMotion(ctx, report, nil, nil); err != nil {
			return err
		}
	}
	return nil
}

// currentPointer selects a mouse with hidMu held. Relative reports need no
// coordinates. An absolute-only mouse must stay at the last MCP target.
func (r *Remote) currentPointer() (*[4]byte, func() error, error) {
	status, _, _ := r.mouseState()
	if status.Switching || status.Degraded {
		return nil, nil, fmt.Errorf("mouse layout is switching or degraded")
	}
	switch status.Mode {
	case hid.PointerModeSingleRelative, hid.PointerModeAbsolute, hid.PointerModeDigitizerStylus, hid.PointerModeTouchScreen:
		return nil, nil, nil
	case hid.PointerModeSingleAbsolute:
		target := r.lastPoint
		if target == nil {
			return nil, nil, fmt.Errorf("absolute pointer position is unknown. Use move_mouse with mode=absolute and both x and y. No input was sent")
		}
		// The router runs this under its dispatch lock for each press or wheel step.
		check := func() error {
			current, point, ready := r.mouseState()
			if current.Mode != status.Mode || current.Switching || current.Degraded || !ready || point != *target {
				return fmt.Errorf("absolute pointer changed. Use move_mouse with mode=absolute and both x and y")
			}
			return nil
		}
		return target, check, nil
	default:
		return nil, nil, fmt.Errorf("pointer mode %q has no available mouse endpoint", status.Mode)
	}
}

func (r *Remote) click(target *[4]byte, button string, count int, delay time.Duration) error {
	return r.clickChecked(context.Background(), target, button, count, delay, nil, false)
}

func (r *Remote) clickChecked(ctx context.Context, target *[4]byte, button string, count int, delay time.Duration, check func() error, fresh bool) error {
	bit, err := mouseButtonBit(button)
	if err != nil {
		return err
	}
	if err := r.lockInput(ctx, fresh || check != nil); err != nil {
		return err
	}
	defer r.hidMu.Unlock()

	if target == nil {
		target, check, err = r.currentPointer()
	}
	r.lastPoint = nil
	if err != nil {
		return err
	}
	defer r.releaseInput()
	// Gate each press under the router lock. Always send its release.
	beforePress := func() error {
		if check != nil {
			if err := check(); err != nil {
				return err
			}
		}
		return ctx.Err()
	}
	down := buildPointerReport(target, bit, 0)
	up := buildPointerReport(target, 0, 0)
	count = clampInt(count, 1, 5)
	for i := 0; i < count; i++ {
		if i > 0 {
			time.Sleep(delay)
		}
		if err := r.router.RouteCheckedPointer(aiSession, down, beforePress); err != nil {
			return err
		}
		time.Sleep(delay)
		if err := r.router.RouteVirtualPointerSession(aiSession, up); err != nil {
			return err
		}
	}
	r.lastPoint = target
	return nil
}

func (r *Remote) Scroll(deltaY int) error {
	return r.scroll(context.Background(), deltaY)
}

func (r *Remote) scroll(ctx context.Context, deltaY int) error {
	if deltaY == 0 {
		return nil
	}
	if reportsForDelta(deltaY) > maxRelativeMouseReports {
		return fmt.Errorf("scroll exceeds %d reports", maxRelativeMouseReports)
	}
	if err := r.lockInput(ctx, false); err != nil {
		return err
	}
	defer r.hidMu.Unlock()

	target, check, err := r.currentPointer()
	if err != nil {
		r.lastPoint = nil
		return err
	}
	defer r.releaseInput()
	for deltaY != 0 {
		wheel := clampInt(deltaY, -127, 127)
		report := buildPointerReport(target, 0, wheel)
		if err := r.routeMotion(ctx, report, target, check); err != nil {
			return err
		}
		deltaY -= wheel
	}
	return nil
}
