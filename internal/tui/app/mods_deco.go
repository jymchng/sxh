package app

// Mods (area 5): the runs plugins paint over the prompt draft
// ($.prompt.paint, and $.prompt.fill's decorations), drawn as Claude Code
// 2.1.341 draws them (captures 69-73): each style key resolved as a mod's
// Text resolves it, a later entry (and a later painting plugin) winning
// per key; a virtualText drawn before its start in its own entry's keys;
// all of them gone at the draft's next change. Offsets and the caret
// travel in UTF-16 code units, as PromptBox counts them.

import (
	"unicode/utf16"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/rivo/uniseg"

	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/mods"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// promptDeco are the plugins' runs over the draft text they were made
// for, in paint order.
type promptDeco struct {
	text string
	runs []pluginRuns
}

type pluginRuns struct {
	plugin string
	decs   []modDec
}

// modDec is one PromptDecoration in rune offsets of the draft.
type modDec struct {
	start, end int
	virtual    string
	props      map[string]any
}

// decoStyleKeys are the style keys a decoration takes (PromptDecoration:
// bold and TextProps' color, backgroundColor, dimColor, italic,
// underline, strikethrough).
var decoStyleKeys = []string{"color", "backgroundColor", "dimColor", "bold", "italic", "underline", "strikethrough"}

func init() {
	RegisterSetupHook(func(m *Model) tea.Cmd {
		m.comp.AddMarker(func(buf []rune) []composer.Mark { return m.modsDecoMarks(buf) })
		return nil
	})
	// The draft's next change takes every run off.
	RegisterUpdateHook(func(m *Model, _ tea.Msg) tea.Cmd {
		if u := modsOf(m); u.deco != nil && m.comp.Value() != u.deco.text {
			u.deco = nil
		}
		return nil
	})
}

// runeAt maps a UTF-16 offset into s to a rune index, clamped into s; an
// offset inside a surrogate pair moves back to its rune.
func runeAt(s string, off int) int {
	if off <= 0 {
		return 0
	}
	u, i := 0, 0
	for _, r := range s {
		w := utf16.RuneLen(r)
		if u+w > off {
			return i
		}
		u += w
		i++
	}
	return i
}

// utf16At maps a rune index of s to its UTF-16 offset.
func utf16At(s string, idx int) int {
	u, i := 0, 0
	for _, r := range s {
		if i >= idx {
			break
		}
		u += utf16.RuneLen(r)
		i++
	}
	return u
}

// graphemeStart moves rune index i of s back to its grapheme's start.
func graphemeStart(s string, i int) int {
	pos, state := 0, -1
	for s != "" {
		var c string
		c, s, _, state = uniseg.FirstGraphemeClusterInString(s, state)
		n := utf8.RuneCountInString(c)
		if i < pos+n {
			return pos
		}
		pos += n
	}
	return pos
}

// parseDecos reads a PromptDecoration list laid over text, which stands
// at rune base of the draft: clamped into text, boundaries moved back to
// their grapheme's start, an empty range with no virtualText dropped.
func parseDecos(v any, text string, base int) []modDec {
	list, _ := v.([]any)
	var out []modDec
	for _, e := range list {
		o, _ := e.(map[string]any)
		if o == nil {
			continue
		}
		num := func(k string) int { f, _ := o[k].(float64); return int(f) }
		s := graphemeStart(text, runeAt(text, num("start")))
		en := graphemeStart(text, runeAt(text, num("end")))
		vt, _ := o["virtualText"].(string)
		if en <= s && vt == "" {
			continue
		}
		props := map[string]any{}
		for _, k := range decoStyleKeys {
			if x, ok := o[k]; ok {
				props[k] = x
			}
		}
		out = append(out, modDec{start: base + s, end: base + max(en, s), virtual: vt, props: props})
	}
	return out
}

// setDecos stands plugin's runs over the draft text (replacing the ones
// it painted before; none clears them), after the other plugins'.
func (u *modsUI) setDecos(text, plugin string, decs []modDec) {
	if u.deco == nil || u.deco.text != text {
		u.deco = &promptDeco{text: text}
	}
	runs := u.deco.runs[:0:0]
	for _, r := range u.deco.runs {
		if r.plugin != plugin {
			runs = append(runs, r)
		}
	}
	if len(decs) > 0 {
		runs = append(runs, pluginRuns{plugin, decs})
	}
	u.deco.runs = runs
	if len(runs) == 0 {
		u.deco = nil
	}
}

// decoSpec is a merged set of style keys as a mod's Text draws them:
// dimColor in the theme's subtle grey (246 on the dark theme), color over
// it.
func decoSpec(th *theme.Theme, p map[string]any) theme.Spec {
	var sp theme.Spec
	b := func(k string) bool { v, _ := p[k].(bool); return v }
	s := func(k string) string { v, _ := p[k].(string); return v }
	if b("dimColor") && th != nil {
		sp.FG = th.Spec(theme.Subtle).FG
	}
	if c, ok := mods.Color(th, s("color"), false); ok {
		sp.FG = c
	}
	if c, ok := mods.Color(th, s("backgroundColor"), true); ok {
		sp.BG = c
	}
	sp.Bold, sp.Italic, sp.Underline, sp.Strikeout = b("bold"), b("italic"), b("underline"), b("strikethrough")
	return sp
}

// modsDecoMarks are the composer marks of the runs standing over buf.
func (m *Model) modsDecoMarks(buf []rune) []composer.Mark {
	u := modsOf(m)
	if u.deco == nil || len(buf) == 0 || string(buf) != u.deco.text {
		return nil
	}
	var all []modDec
	for _, r := range u.deco.runs {
		all = append(all, r.decs...)
	}
	// Cut the draft at every boundary and merge the keys over each piece,
	// a later entry winning per key.
	cuts := map[int]bool{}
	for _, d := range all {
		cuts[min(d.start, len(buf))], cuts[min(d.end, len(buf))] = true, true
	}
	var out []composer.Mark
	for a := 0; a < len(buf); {
		b := a + 1
		for b < len(buf) && !cuts[b] {
			b++
		}
		merged := map[string]any{}
		for _, d := range all {
			if d.start <= a && a < d.end {
				for k, v := range d.props {
					merged[k] = v
				}
			}
		}
		if sp := decoSpec(m.th, merged); !sp.IsZero() {
			out = append(out, composer.Mark{Start: a, End: b, Spec: &sp})
		}
		a = b
	}
	for _, d := range all {
		if d.virtual != "" {
			sp := decoSpec(m.th, d.props)
			out = append(out, composer.Mark{Start: min(d.start, len(buf)), Virtual: d.virtual, Spec: &sp})
		}
	}
	return out
}
