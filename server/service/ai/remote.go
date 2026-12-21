package ai

import (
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
	keyboardLayoutPath string
	router             *inputrouter.Router
	mouseState         func() (hid.PointerModeStatus, [4]byte, bool)
	hidMu              sync.Mutex
	lastPoint          *[4]byte // last successful MCP absolute target, protected by hidMu
}

func NewRemote() *Remote {
	return &Remote{
		keyboardLayoutPath: hid.KeyboardLayoutFile,
		router:             inputrouter.GetRouter(),
		mouseState:         hid.GetHid().MouseState,
	}
}

func (r *Remote) releaseInput() {
	_ = r.router.ReleaseInputSession(aiSession, "AI action complete")
}

func (r *Remote) TypeText(text string, delay time.Duration) (int, error) {
	layout, err := keyboardlayout.Load(r.keyboardLayoutPath)
	if err != nil {
		return 0, fmt.Errorf("load target keyboard layout: %w", err)
	}
	plan, err := layout.Plan(text)
	if err != nil {
		return 0, err
	}

	r.hidMu.Lock()
	defer r.hidMu.Unlock()
	defer r.releaseInput()
	for _, stroke := range plan.Strokes {
		for _, report := range [][]byte{stroke.Report(), keyUpReport} {
			if err := r.router.RouteVirtualKeyboardSession(aiSession, report); err != nil {
				return 0, err
			}
			time.Sleep(delay)
		}
	}
	return plan.ReplacedCount, nil
}

func (r *Remote) PressKeys(keys []string, hold time.Duration) error {
	report, err := buildKeyComboReport(keys)
	if err != nil {
		return err
	}
	r.hidMu.Lock()
	defer r.hidMu.Unlock()
	defer r.releaseInput()

	if err := r.router.RouteVirtualKeyboardSession(aiSession, report); err != nil {
		return err
	}
	time.Sleep(hold)
	return r.router.RouteVirtualKeyboardSession(aiSession, keyUpReport)
}

func (r *Remote) MoveAbsolute(x, y float64) error {
	point := absolutePoint(x, y)
	r.hidMu.Lock()
	defer r.hidMu.Unlock()
	defer r.releaseInput()

	r.lastPoint = nil
	if err := r.router.RouteVirtualPointerSession(aiSession, buildPointerReport(&point, 0, 0)); err != nil {
		return err
	}
	r.lastPoint = &point
	return nil
}

func (r *Remote) MoveRelative(deltaX int, deltaY int) error {
	reports, err := buildRelativeMoveReports(deltaX, deltaY)
	if err != nil || len(reports) == 0 {
		return err
	}
	r.hidMu.Lock()
	defer r.hidMu.Unlock()
	defer r.releaseInput()

	r.lastPoint = nil
	for _, report := range reports {
		if err := r.router.RouteVirtualPointerSession(aiSession, report); err != nil {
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
	return r.clickChecked(target, button, count, delay, nil)
}

func (r *Remote) clickChecked(target *[4]byte, button string, count int, delay time.Duration, check func() error) error {
	bit, err := mouseButtonBit(button)
	if err != nil {
		return err
	}
	r.hidMu.Lock()
	defer r.hidMu.Unlock()

	if target == nil {
		target, check, err = r.currentPointer()
	}
	r.lastPoint = nil
	if err != nil {
		return err
	}
	defer r.releaseInput()
	down := buildPointerReport(target, bit, 0)
	up := buildPointerReport(target, 0, 0)
	count = clampInt(count, 1, 5)
	for i := 0; i < count; i++ {
		if i > 0 {
			time.Sleep(delay)
		}
		if err := r.router.RouteCheckedPointer(aiSession, down, check); err != nil {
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
	if deltaY == 0 {
		return nil
	}
	if reportsForDelta(deltaY) > maxRelativeMouseReports {
		return fmt.Errorf("scroll exceeds %d reports", maxRelativeMouseReports)
	}
	r.hidMu.Lock()
	defer r.hidMu.Unlock()

	target, check, err := r.currentPointer()
	r.lastPoint = nil
	if err != nil {
		return err
	}
	defer r.releaseInput()
	for deltaY != 0 {
		wheel := clampInt(deltaY, -127, 127)
		report := buildPointerReport(target, 0, wheel)
		if err := r.router.RouteCheckedPointer(aiSession, report, check); err != nil {
			return err
		}
		deltaY -= wheel
	}
	r.lastPoint = target
	return nil
}
