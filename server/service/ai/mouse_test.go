package ai

import "testing"

func TestAbsoluteCoordinateClampsToHIDRange(t *testing.T) {
	tests := []struct {
		name  string
		value float64
		want  uint16
	}{
		{name: "negative", value: -0.1, want: 0},
		{name: "zero", value: 0, want: 0},
		{name: "middle", value: 0.5, want: 0x4000},
		{name: "one", value: 1, want: 0x7fff},
		{name: "above one", value: 1.1, want: 0x7fff},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := absoluteCoordinate(tt.value); got != tt.want {
				t.Fatalf("absoluteCoordinate(%v) = %#x, want %#x", tt.value, got, tt.want)
			}
		})
	}
}

func TestAbsoluteMouseButtons(t *testing.T) {
	point := absolutePoint(0.5, 1)
	for _, buttons := range []byte{0, 1, 2, 4, 8, 16} {
		got := buildPointerReport(&point, buttons, 0)
		want := []byte{1, buttons, 0, 0x40, 0xff, 0x7f, 0}
		if string(got) != string(want) {
			t.Fatalf("absolute pointer report = %v, want %v", got, want)
		}
	}
}
