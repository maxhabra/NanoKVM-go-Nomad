// Package keyboardlayout translates text to USB keyboard strokes for a target layout.
package keyboardlayout

import (
	"fmt"
	"os"
	"strings"
	"unicode"
)

const Default = "en-US"
const microsoftPinyin = "zh-CN"

type Stroke struct {
	Modifiers byte
	Code      byte
}

func (s Stroke) Report() []byte {
	return []byte{s.Modifiers, 0, s.Code, 0, 0, 0, 0, 0}
}

type keyRun struct {
	modifiers  byte
	firstCode  byte
	characters string
}

type accentKey struct {
	stroke  Stroke
	bases   string
	outputs string
}

type profile struct {
	direct  []keyRun
	accents []accentKey
}

type Layout struct {
	ID                    string
	CompatiblePunctuation bool
	keys                  map[rune][]Stroke
}

var layouts = make(map[string]Layout)
var usLabels = make(map[Stroke]string)

func init() {
	// Merge native layers once to keep generated CLDR data reproducible.
	for id, layer := range nativeLayers {
		base := profiles[id]
		base.direct = append(base.direct, layer.direct...)
		base.accents = append(base.accents, layer.accents...)
		profiles[id] = base
	}
	for id, profile := range profiles {
		keys := map[rune][]Stroke{'\n': {{0, 40}}, '\t': {{0, 43}}}
		for _, run := range profile.direct {
			for offset, char := range []rune(run.characters) {
				keys[char] = []Stroke{{run.modifiers, run.firstCode + byte(offset)}}
			}
		}
		for _, accent := range profile.accents {
			outputs := []rune(accent.outputs)
			for i, base := range []rune(accent.bases) {
				if keys[outputs[i]] == nil && len(keys[base]) == 1 {
					keys[outputs[i]] = []Stroke{accent.stroke, keys[base][0]}
				}
			}
		}
		layouts[id] = Layout{ID: id, keys: keys}
	}
	// Full Pinyin in Chinese mode accepts vuc + a Unicode code point + Space.
	layouts[microsoftPinyin] = Layout{ID: microsoftPinyin, keys: layouts[Default].keys}
	// The HID activity display labels physical key positions using the US legends.
	for char, strokes := range layouts[Default].keys {
		usLabels[strokes[0]] = string(char)
	}
}

func USLabel(s Stroke) string { return usLabels[s] }

func Lookup(id string) (Layout, bool) {
	layout, ok := layouts[id]
	return layout, ok
}

// Keep the plain layout ID readable by older builds and layout-only clients.
func PunctuationPath(layoutPath string) string {
	return layoutPath + ".compatible-punctuation"
}

func Load(path string) (Layout, error) {
	id := Default
	data, err := os.ReadFile(path)
	if err == nil {
		id = strings.TrimSpace(string(data))
	} else if !os.IsNotExist(err) {
		return Layout{}, err
	}
	layout, ok := Lookup(id)
	if !ok {
		return Layout{}, fmt.Errorf("unknown saved keyboard layout")
	}
	// New and upgraded devices use the fallback unless explicitly disabled.
	layout.CompatiblePunctuation = true
	data, err = os.ReadFile(PunctuationPath(path))
	if err == nil {
		layout.CompatiblePunctuation = strings.TrimSpace(string(data)) == "true"
	} else if !os.IsNotExist(err) {
		return Layout{}, err
	}
	return layout, nil
}

// Only use these substitutions when the active layout lacks the original.
var compatiblePunctuation = map[rune]string{
	'‘': "'", '’': "'", '‚': "'",
	'“': "\"", '”': "\"", '„': "\"",
	'–': "-", '—': "-", '…': "...",
	'\u00a0': " ", '\u202f': " ",
}

type TextPlan struct {
	Strokes []Stroke
	// StrokeEnds[i] is the number of completed strokes needed for the
	// first i+1 input runes. Both halves of CRLF finish on the same Enter.
	StrokeEnds    []int
	ReplacedCount int // Number of input characters replaced, even when one expands to three.
}

func (l Layout) Encode(text string) ([]Stroke, error) {
	plan, err := l.Plan(text)
	return plan.Strokes, err
}

type Substitution struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Count int    `json:"count"`
}

type Diagnostics struct {
	Substitutions []Substitution `json:"substitutions"`
	Unsupported   []string       `json:"unsupported"`
}

// Preview uses the same full-message scan as Plan, without exposing any strokes.
func (l Layout) Preview(text string) Diagnostics {
	_, diagnostics := l.plan(text, true)
	return diagnostics
}

// Plan validates the entire string before the caller sends any keyboard reports.
func (l Layout) Plan(text string) (TextPlan, error) {
	plan, d := l.plan(text, false)
	if len(d.Unsupported) == 0 {
		return plan, nil
	}
	codes := strings.Join(d.Unsupported, ", ")
	if l.ID == microsoftPinyin {
		return TextPlan{}, fmt.Errorf("Microsoft Pinyin V-mode cannot type %s with this profile", codes)
	}
	return TextPlan{}, fmt.Errorf("keyboard layout %s cannot type %s", l.ID, codes)
}

func (l Layout) plan(text string, preview bool) (TextPlan, Diagnostics) {
	var plan TextPlan
	d := Diagnostics{Substitutions: []Substitution{}, Unsupported: []string{}}
	seen := make(map[rune]bool)
	for i, char := range text {
		if char == '\r' && i+1 < len(text) && text[i+1] == '\n' {
			continue
		}
		if !l.appendNative(&plan, char) {
			if !l.CompatiblePunctuation || !l.appendReplacement(&plan, char) {
				if !seen[char] {
					seen[char] = true
					d.Unsupported = append(d.Unsupported, fmt.Sprintf("%U", char))
				}
				continue
			}
			plan.ReplacedCount++
			if preview {
				d.addSubstitution(char)
			}
		}
		if char == '\n' && i > 0 && text[i-1] == '\r' {
			plan.StrokeEnds = append(plan.StrokeEnds, len(plan.Strokes))
		}
		plan.StrokeEnds = append(plan.StrokeEnds, len(plan.Strokes))
	}
	if len(d.Unsupported) != 0 {
		return TextPlan{}, d
	}
	return plan, d
}

// Only the small, fixed punctuation table can contribute entries.
func (d *Diagnostics) addSubstitution(char rune) {
	for i := range d.Substitutions {
		if d.Substitutions[i].From == string(char) {
			d.Substitutions[i].Count++
			return
		}
	}
	d.Substitutions = append(d.Substitutions, Substitution{From: string(char), To: compatiblePunctuation[char], Count: 1})
}

func (l Layout) appendReplacement(plan *TextPlan, char rune) bool {
	replacement, ok := compatiblePunctuation[char]
	if !ok {
		return false
	}
	for _, substitute := range replacement {
		if !l.appendNative(plan, substitute) {
			return false
		}
	}
	return true
}

func (l Layout) appendNative(plan *TextPlan, char rune) bool {
	if l.ID == microsoftPinyin && char != '\n' && char != '\t' {
		// Literal US key presses can start an IME composition or turn into
		// full-width punctuation. Use V-mode for replacements as well.
		if char > 0xffff || !unicode.IsPrint(char) {
			return false
		}
		for _, key := range fmt.Sprintf("vuc%04x ", char) {
			plan.Strokes = append(plan.Strokes, l.keys[key][0])
		}
		return true
	}
	keys := l.keys[char]
	plan.Strokes = append(plan.Strokes, keys...)
	return len(keys) != 0
}
