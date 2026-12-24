package keyboardlayout

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestEnglishAndFrenchLayouts(t *testing.T) {
	want := map[string]bool{"en-US": true, "en-GB": true, "fr-CA": true, "fr-FR": true, "fr-CA-multilingual": true}
	got := make(map[string]bool)
	for id := range layouts {
		if strings.HasPrefix(id, "en-") || strings.HasPrefix(id, "fr-") {
			got[id] = true
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("English and French layouts: got %v, want %v", got, want)
	}
}

func TestCanadianPunctuation(t *testing.T) {
	tests := []struct {
		id   string
		want []Stroke
	}{
		{"en-US", []Stroke{{2, 32}, {2, 49}, {0, 56}, {0, 49}, {2, 31}}},
		{"fr-CA", []Stroke{{0, 53}, {2, 53}, {2, 32}, {64, 53}, {64, 31}}},
		{"fr-CA-multilingual", []Stroke{{2, 32}, {64, 53}, {0, 53}, {2, 53}, {2, 31}}},
	}
	for _, test := range tests {
		got, err := layouts[test.id].Encode("#|/\\@")
		if err != nil || !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s: %v, %v", test.id, got, err)
		}
	}
}

func TestDeadKeysAndAccents(t *testing.T) {
	got, err := layouts["fr-CA"].Encode("^éà")
	want := []Stroke{{0, 47}, {0, 44}, {0, 56}, {0, 52}, {0, 4}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestCommandCharacters(t *testing.T) {
	for id, layout := range layouts {
		// The Latin and Pinyin profiles support all printable ASCII.
		_, hasLatin := layout.keys['a']
		for char := rune(32); hasLatin && char <= 126; char++ {
			if _, err := layout.Encode(string(char)); err != nil {
				t.Errorf("%s: %v", id, err)
			}
		}
		strokes, err := layout.Encode("before🙂after")
		if err == nil || len(strokes) != 0 {
			t.Errorf("%s accepted unsupported text", id)
		}
		got, err := layout.Encode("\r\n\t")
		if err != nil || !reflect.DeepEqual(got, []Stroke{{0, 40}, {0, 43}}) {
			t.Errorf("%s: %v, %v", id, got, err)
		}
	}
}

func TestLoadLayout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keyboard-layout")
	layout, err := Load(path)
	if err != nil || layout.ID != Default {
		t.Fatalf("default: %v, %v", layout.ID, err)
	}
	if err := os.WriteFile(path, []byte("fr-CA\n"), 0600); err != nil {
		t.Fatal(err)
	}
	layout, err = Load(path)
	if err != nil || layout.ID != "fr-CA" {
		t.Fatalf("saved: %v, %v", layout.ID, err)
	}
	if err := os.WriteFile(path, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("accepted invalid layout")
	}
}

func TestNonLatinProfiles(t *testing.T) {
	for _, tc := range []struct {
		id, text string
		want     []Stroke
	}{
		{"ru-RU", "Яё", []Stroke{{2, 29}, {0, 53}}},
		{"fa-IR", "سلام", []Stroke{{0, 22}, {0, 10}, {0, 11}, {0, 15}}},
		{"fa-IR-standard", "می‌", []Stroke{{0, 15}, {0, 7}, {2, 5}}},
	} {
		got, err := layouts[tc.id].Encode(tc.text)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %v, %v", tc.id, got, err)
		}
		if got, err := layouts[tc.id].Encode(tc.text + "a"); err == nil || len(got) != 0 {
			t.Errorf("%s accepted untypable Latin text", tc.id)
		}
	}
	got, err := layouts[microsoftPinyin].Encode("玉中#")
	want, _ := layouts[Default].Encode("vuc7389 vuc4e2d vuc0023 ")
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Pinyin Unicode sequence: %v, %v", got, err)
	}
}

func TestNativeCanadianLayers(t *testing.T) {
	for _, tc := range []struct {
		id, text string
		want     []Stroke
	}{
		{"fr-CA-multilingual", "'’‘“”œŒ→", []Stroke{
			{2, 54}, {18, 5}, {18, 25}, {16, 25}, {16, 5}, {16, 8}, {18, 8}, {16, 12},
		}},
		// Direct é/ç and ordinary space must win over alternative group strokes.
		{"fr-CA-multilingual", "éç €", []Stroke{{0, 56}, {0, 48}, {0, 44}, {64, 8}}},
		{"fr-CA-multilingual", "áŐč", []Stroke{
			{16, 51}, {0, 4}, {18, 51}, {2, 18}, {18, 52}, {0, 6},
		}},
	} {
		got, err := layouts[tc.id].Encode(tc.text)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s %q: got %v, %v, want %v", tc.id, tc.text, got, err, tc.want)
		}
	}
}

func TestNativePasteExactCharacters(t *testing.T) {
	for _, text := range []string{"C'est déjà l'été.", "C’est déjà l’été.", "C'est l’été.", "Un cœur"} {
		if _, err := layouts["fr-CA-multilingual"].Encode(text); err != nil {
			t.Errorf("%q: %v", text, err)
		}
	}
	// A horizontal bar (U+2015) must never stand in for an em dash (U+2014).
	for _, tc := range []struct{ id, text string }{
		{"fr-CA", "C'est l’été."}, {"en-US", "a’b"},
		{"fr-CA-multilingual", "a―—b"}, {"fr-CA-multilingual", "Avant → après 🙂"},
	} {
		if got, err := layouts[tc.id].Encode(tc.text); err == nil || len(got) != 0 {
			t.Errorf("%s %q: expected rejection without strokes, got %v, %v", tc.id, tc.text, got, err)
		}
	}
}

// A shifted run or an overlapping dead key can silently produce the wrong
// character even if every Encode call succeeds.
func TestNativeKeyTables(t *testing.T) {
	for id := range nativeLayers {
		p := profiles[id]
		direct := map[Stroke]rune{}
		for _, run := range p.direct {
			for offset, char := range []rune(run.characters) {
				key := Stroke{run.modifiers, run.firstCode + byte(offset)}
				if prev, ok := direct[key]; ok {
					t.Errorf("%s: %v maps to both %U and %U", id, key, prev, char)
				}
				direct[key] = char
				got := layouts[id].keys[char]
				if len(got) != 1 || got[0] != key {
					t.Errorf("%s: %U lost direct stroke %v", id, char, key)
				}
			}
		}
		for _, accent := range p.accents {
			if char, ok := direct[accent.stroke]; ok {
				t.Errorf("%s: %v is both a dead key and %U", id, accent.stroke, char)
			}
			bases, outputs := []rune(accent.bases), []rune(accent.outputs)
			if len(bases) != len(outputs) {
				t.Fatalf("%s: unpaired accents on %v", id, accent.stroke)
			}
			for i, base := range bases {
				if len(layouts[id].keys[base]) != 1 || len(layouts[id].keys[outputs[i]]) == 0 {
					t.Errorf("%s: unreachable combination %v + %U", id, accent.stroke, base)
				}
			}
		}
	}
}

func TestStrokeEnds(t *testing.T) {
	for _, tc := range []struct {
		id, text string
		ends     []int
	}{
		{"en-US", "A…\r\nB", []int{1, 4, 5, 5, 6}},
		{"fr-CA", "é", []int{1}},
		{"zh-CN", "汉X\t", []int{8, 16, 17}},
	} {
		layout, _ := Lookup(tc.id)
		layout.CompatiblePunctuation = true
		plan, err := layout.Plan(tc.text)
		if err != nil || !reflect.DeepEqual(plan.StrokeEnds, tc.ends) {
			t.Fatalf("%s ends %v: %v", tc.id, plan.StrokeEnds, err)
		}
	}
}
