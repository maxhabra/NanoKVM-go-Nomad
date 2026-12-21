package jiggler

import (
	"bytes"
	"testing"

	"NanoKVM-Server/service/hid"
)

func TestNudgeReportsUseAvailableMouse(t *testing.T) {
	for _, tc := range []struct {
		layout hid.PointerMode
		mode   string
		out    []byte
		back   []byte
	}{
		{hid.PointerModeSingleRelative, "absolute", []byte{0, 10, 10, 0}, []byte{0, 246, 246, 0}},
		{hid.PointerModeSingleAbsolute, "relative", []byte{1, 0, 0, 63, 0, 63, 0}, []byte{1, 0, 255, 63, 255, 63, 0}},
		{hid.PointerModeSingleStylus, "absolute", nil, nil},
		{hid.PointerModeSingleTouch, "relative", nil, nil},
	} {
		out, back := nudgeReports(tc.mode, tc.layout)
		if !bytes.Equal(out, tc.out) || !bytes.Equal(back, tc.back) {
			t.Fatalf("%s: got %v then %v", tc.layout, out, back)
		}
	}
}

func TestMouseReportModeUsesAnAvailableMouse(t *testing.T) {
	for _, tc := range []struct {
		layout hid.PointerMode
		want   string
	}{
		{hid.PointerModeSingleTouch, ""}, {hid.PointerModeSingleStylus, ""},
		{hid.PointerModeSingleAbsolute, "absolute"}, {hid.PointerModeSingleRelative, "relative"},
		{hid.PointerModeTouchScreen, "relative"}, {hid.PointerModeDigitizerStylus, "relative"},
		{hid.PointerModeAbsolute, "absolute"},
	} {
		if got := mouseReportMode("absolute", tc.layout); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.layout, got, tc.want)
		}
	}
}
