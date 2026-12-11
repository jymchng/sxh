package hub

import (
	"strings"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// PickModel is one row of the agents view's /model picker: Claude Code
// 2.1.341's `opus · Opus 5.5 · Best for everyday, complex tasks ·
// $4/$20 per Mtok` (Name is what /model takes, Detail the rest).
type PickModel struct {
	Name, Detail string
}

// picker is Claude Code 2.1.341's chooser for what new sessions from
// the agents view start with (`/model`, `/effort`, `/fast` without an
// argument): a rounded box in place of the input and footer, its title
// bold, `for new sessions from this window · not saved` dim, the rows
// with the cursor's in the suggestion colour, `default · Reset to
// configured default` last, and `↑/↓ to navigate · enter to select · esc
// to close` (live, hub-header.txt).
type picker struct {
	command, title string
	rows           []pickRow
	cur            int
}

type pickRow struct{ value, detail string }

// openPicker opens the picker of command with its cursor on the current
// value.
func (h *Hub) openPicker(command string) {
	p := &picker{command: command}
	cur := ""
	switch command {
	case "model":
		p.title = "Model"
		for _, m := range h.o.Models {
			p.rows = append(p.rows, pickRow{value: m.Name, detail: m.Detail})
		}
		cur = nonEmpty(h.def.Model, h.o.Model)
	case "effort":
		p.title = "Effort"
		for _, l := range []string{"low", "medium", "high", "xhigh", "max"} {
			p.rows = append(p.rows, pickRow{value: l})
		}
		cur = h.newSessionEffort()
	case "fast":
		p.title = "Fast mode"
		p.rows = []pickRow{{value: "on"}, {value: "off"}}
		cur = "off"
		if nonEmpty(h.def.Fast, h.o.Fast) == "on" {
			cur = "on"
		}
	}
	p.rows = append(p.rows, pickRow{value: "default", detail: "Reset to configured default"})
	p.cur = -1
	for i, r := range p.rows {
		if r.value == cur {
			p.cur = i
		}
	}
	if p.cur < 0 && command == "model" && h.o.ModelName != nil {
		// The current model by name: an id matches its alias row.
		if want, ok := h.o.ModelName(cur); ok {
			for i, r := range p.rows {
				if n, ok := h.o.ModelName(r.value); ok && n == want {
					p.cur = i
					break
				}
			}
		}
	}
	p.cur = max(p.cur, 0)
	h.pick = p
}

// pickerKey handles a key while the picker is open.
func (h *Hub) pickerKey(k string) {
	p := h.pick
	switch k {
	case "up", "k", "ctrl+p":
		p.cur = (p.cur + len(p.rows) - 1) % len(p.rows)
	case "down", "j", "ctrl+n", "tab":
		p.cur = (p.cur + 1) % len(p.rows)
	case "enter":
		h.pick = nil
		h.hubCommand(p.command, p.rows[p.cur].value, "")
	case "esc", "ctrl+c":
		h.pick = nil
	}
}

// pickerView draws the picker box, w columns wide.
func (h *Hub) pickerView(env dialogs.Env, w int) []string {
	th, g := env.Theme, env.Glyphs
	p := h.pick
	inner := max(w-4, 1)
	row := func(s string) string {
		pad := inner - term.Width(s)
		if pad < 0 {
			s, pad = term.Truncate(s, inner), 0
		}
		return g.BoxV + " " + s + strings.Repeat(" ", pad) + " " + g.BoxV
	}
	out := []string{g.RoundTL + strings.Repeat(g.BoxH, max(w-2, 0)) + g.RoundTR}
	out = append(out, row(theme.Spec{Bold: true}.Render(p.title)))
	out = append(out, row(th.Render(theme.Subtle, "for new sessions from this window"+" "+g.Sep+" "+"not saved")))
	for i, r := range p.rows {
		detail := ""
		if r.detail != "" {
			detail = " " + g.Sep + " " + r.detail
		}
		avail := inner - 2 - term.Width(r.value)
		if avail < term.Width(detail) {
			detail = term.TruncateWith(detail, max(avail, 0), g.Ellipsis)
		}
		mark, label := "  ", r.value
		if i == p.cur {
			mark = th.Render(theme.Suggestion, g.Prompt) + " "
			label = th.Render(theme.Suggestion, r.value)
		}
		out = append(out, row(mark+label+th.Render(theme.Subtle, detail)))
	}
	out = append(out, row(""))
	out = append(out, row(th.Render(theme.Subtle, "↑/↓ to navigate"+" "+g.Sep+" "+"enter to select"+" "+g.Sep+" "+"esc to close")))
	out = append(out, g.RoundBL+strings.Repeat(g.BoxH, max(w-2, 0))+g.RoundBR)
	return out
}
