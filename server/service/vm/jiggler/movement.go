package jiggler

import "NanoKVM-Server/service/hid"

func mouseReportMode(mode string, layout hid.PointerMode) string {
	// Follow the only available mouse without overwriting the saved preference.
	switch layout {
	case hid.PointerModeSingleRelative:
		return "relative"
	case hid.PointerModeSingleAbsolute:
		return "absolute"
	case hid.PointerModeSingleStylus, hid.PointerModeSingleTouch:
		// Sending a contact would interact with the foreground application.
		return ""
	case hid.PointerModeDigitizerStylus, hid.PointerModeTouchScreen:
		return "relative"
	}
	return mode
}

// Each nudge sends two mouse reports with no buttons or wheel activity.
func nudgeReports(mode string, layout hid.PointerMode) (out, back []byte) {
	switch mouseReportMode(mode, layout) {
	case "relative":
		return []byte{0, 10, 10, 0}, []byte{0, 246, 246, 0} // (+10, +10), then (-10, -10)
	case "absolute":
		return []byte{hid.AbsoluteReportIDMouse, 0, 0, 0x3f, 0, 0x3f, 0},
			[]byte{hid.AbsoluteReportIDMouse, 0, 0xff, 0x3f, 0xff, 0x3f, 0}
	default:
		return nil, nil
	}
}
