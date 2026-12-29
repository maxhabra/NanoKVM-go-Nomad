package keyboardlayout

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestCompatiblePunctuation(t *testing.T) {
	for _, tc := range []struct {
		id, input, expected string
		count               int
	}{
		{"fr-CA", "C'est déjà l'été.", "C'est déjà l'été.", 0},
		{"fr-CA", "C’est déjà l’été.", "C'est déjà l'été.", 2},
		{"fr-CA", "C'est l’été.", "C'est l'été.", 1},
		{"fr-CA", "Elle a dit “Bonjour” — et puis… silence.", "Elle a dit \"Bonjour\" - et puis... silence.", 4},
		{"en-US", "‘’‚“”„–—…\u00a0\u202f", "'''\"\"\"--...  ", 11},
		{"en-US", "x…\r\n\ty", "x...\n\ty", 1},
		{"fr-CA-multilingual", "C'est l’été. “œ” →\u00a0…", "C'est l’été. “œ” →\u00a0...", 1},
		{"fr-CA-multilingual", "Un cœur “déjà”", "Un cœur “déjà”", 0},
		{"zh-CN", "“文”\u202f…", "“文” …", 1},
	} {
		strict := layouts[tc.id]
		want, err := strict.Encode(tc.expected)
		if err != nil {
			t.Fatalf("%s expected text: %v", tc.id, err)
		}
		layout := strict
		layout.CompatiblePunctuation = true
		got, err := layout.Plan(tc.input)
		if err != nil || got.ReplacedCount != tc.count || !reflect.DeepEqual(got.Strokes, want) {
			t.Errorf("%s %q: got %+v, %v, want %v (%d replacements)", tc.id, tc.input, got, err, want, tc.count)
		}
		if tc.count > 0 {
			if strokes, err := strict.Encode(tc.input); err == nil || len(strokes) > 0 {
				t.Errorf("%s strict mode accepted %q", tc.id, tc.input)
			}
		}
	}
}

func TestCompatiblePunctuationRequiresTypableReplacement(t *testing.T) {
	for _, tc := range []struct{ id, text, codes string }{
		{"fr-CA", "Un cœur – deux idées • trois choix.", "U+0153, U+2022"},
		{"fr-CA", "Avant → après 🙂", "U+2192, U+1F642"},
		{"fr-CA", "Avant ’ → après 🙂 →", "U+2192, U+1F642"},
		{"en-US", "A…œ•", "U+0153, U+2022"},
		{"ru-RU", "Я’", "U+2019"}, // no ASCII apostrophe on this layout
	} {
		layout := layouts[tc.id]
		layout.CompatiblePunctuation = true
		got, err := layout.Plan(tc.text)
		if err == nil || !strings.HasSuffix(err.Error(), "cannot type "+tc.codes) || len(got.Strokes) != 0 || got.ReplacedCount != 0 {
			t.Errorf("%s returned %+v, %v", tc.id, got, err)
		}
	}
}

func TestCompatibilityDefaultsAndPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keyboard-layout")
	check := func(id string, enabled bool) {
		t.Helper()
		layout, err := Load(path)
		if err != nil || layout.ID != id || layout.CompatiblePunctuation != enabled {
			t.Fatalf("loaded layout %q, compatibility %t, error %v", layout.ID, layout.CompatiblePunctuation, err)
		}
	}
	check(Default, true)
	// A directory in place of the optional setting is a read error.
	other := filepath.Join(t.TempDir(), "layout")
	if err := os.Mkdir(PunctuationPath(other), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(other); err == nil {
		t.Fatal("ignored unreadable punctuation setting")
	}
	if err := os.WriteFile(path, []byte("fr-CA\n"), 0600); err != nil {
		t.Fatal(err)
	}
	check("fr-CA", true)
	for _, value := range []string{"false", "true", "invalid"} {
		if err := os.WriteFile(PunctuationPath(path), []byte(value+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		check("fr-CA", value == "true")
	}
	if err := os.WriteFile(path, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{path, filepath.Dir(path)} {
		if _, err := Load(invalid); err == nil {
			t.Errorf("accepted invalid layout at %s", invalid)
		}
	}
}

func TestPreviewMatchesWholePlan(t *testing.T) {
	for id, layout := range layouts {
		for _, compatible := range []bool{false, true} {
			layout.CompatiblePunctuation = compatible
			for _, text := range []string{"", "a\r\n\tb", "C’est déjà l’été… 🙂🙂", "A“”–’…’", "’", "…", "é", "áŐč", "文", strings.Repeat("…", 1024)} {
				d := layout.Preview(text)
				plan, err := layout.Plan(text)
				if (err != nil) != (len(d.Unsupported) > 0) {
					t.Fatalf("%s %t %q: %+v, %v", id, compatible, text, d, err)
				}
				if err != nil {
					if !reflect.DeepEqual(plan, TextPlan{}) || !strings.Contains(err.Error(), strings.Join(d.Unsupported, ", ")) {
						t.Fatalf("rejected plan: %s %+v %v", id, plan, err)
					}
					continue
				}
				count := 0
				expanded := text
				for _, s := range d.Substitutions {
					if !compatible || strings.Count(text, s.From) != s.Count {
						t.Fatalf("bad substitution: %s %+v", id, s)
					}
					count += s.Count
					expanded = strings.ReplaceAll(expanded, s.From, s.To)
				}
				strict := layout
				strict.CompatiblePunctuation = false
				strokes, err := strict.Encode(expanded)
				if err != nil || !reflect.DeepEqual(strokes, plan.Strokes) || count != plan.ReplacedCount || len(plan.StrokeEnds) != len([]rune(text)) {
					t.Fatalf("preview mismatch: %s %t %q %+v", id, compatible, text, d)
				}
			}
		}
	}
	layout := layouts["ru-RU"]
	layout.CompatiblePunctuation = true
	if d := layout.Preview("Я’"); len(d.Substitutions) != 0 || !reflect.DeepEqual(d.Unsupported, []string{"U+2019"}) {
		t.Fatalf("untypable substitute: %+v", d)
	}
}
