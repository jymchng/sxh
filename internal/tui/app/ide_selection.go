package app

import (
	"path/filepath"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"golang.org/x/text/unicode/norm"

	"github.com/sxh-io/sxh/internal/ide"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// The connected editor's selection (knowledge 01:104; Claude Code 2.1.337
// code, 2.1.346 live, captures/cc-2.1.346/ide-selection):
//
//   - the daemon's ide.selection_changed events carry the editor's
//     selection; the composer shows it as a pill before the draft, in
//     the ide colour: "[⧉ 2 lines selected] ", "[⧉ 1 line selected] ",
//     or, with no text selected, "[⧉ In a.txt] ";
//   - Backspace at the draft's start removes the pill: that selection is
//     not offered again (Claude Code's dismissIdeSelection; the next
//     selection is);
//   - a prompt sends the selection it shows (turn.submit ide_selection)
//     and consumes it: the next prompt has none until the editor sends
//     another;
//   - ide.at_mentioned (the editor sent a file or lines to the session)
//     inserts "@a.txt#L3-5 ", "@a.txt#L3 " or "@a.txt " at the caret,
//     after a space unless the caret follows whitespace;
//   - the pill goes when the editor's MCP server is no longer connected.

// GateIDESelection: the daemon passes the editor selection on.
const GateIDESelection daemonlink.Gate = "ide_selection"

// idePillMax is the pill label's width (Claude Code truncates it in the
// middle at 32 columns).
const idePillMax = 32

type ideSelState struct {
	sid string
	sel *daemonlink.IDESelection
	// dismissed is the selection the user removed (selKey).
	dismissed string
}

func ideSelOf(m *Model) *ideSelState { return feature[ideSelState](m, "ide.selection") }

func selKey(s *daemonlink.IDESelection) string {
	if s == nil {
		return ""
	}
	return s.FilePath + "\x00" + strconv.Itoa(s.LineStart) + "\x00" + strconv.Itoa(s.LineCount) + "\x00" + s.Text
}

func init() {
	daemonlink.RegisterGate(GateIDESelection, nil, "ide_selection")
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		switch ev.Type {
		case "ide.selection_changed":
			var p daemonlink.IDESelection
			if ev.Decode(&p) != nil {
				return nil
			}
			st := ideSelOf(m)
			st.sid = m.s.ID()
			if p.FilePath == "" && p.Text == "" {
				st.sel = nil
			} else {
				st.sel = &p
			}
			m.ideSyncPill()
		case "mcp.status_changed":
			// Claude Code offers the selection only while the editor is
			// connected.
			var p struct{ Server, Status string }
			if ev.Decode(&p) == nil && p.Server == ide.ServerName && p.Status != "connected" {
				ideSelOf(m).sel = nil
				m.ideSyncPill()
			}
		case "ide.at_mentioned":
			var p struct {
				FilePath  string `json:"file_path"`
				LineStart int    `json:"line_start"`
				LineEnd   int    `json:"line_end"`
			}
			if ev.Decode(&p) != nil || p.FilePath == "" {
				return nil
			}
			m.ideInsertMention(p.FilePath, p.LineStart, p.LineEnd)
		}
		return nil
	})
	RegisterSubmitOptionsHook(func(m *Model, _ string, o *daemonlink.SubmitOptions) {
		sel := m.ideShown()
		if sel == nil || !m.gate(string(GateIDESelection)) {
			return
		}
		cp := *sel
		cp.IDEName = m.ideName()
		o.IDESelection = &cp
		ideSelOf(m).sel = nil // consumed
		m.ideSyncPill()
	})
	RegisterFrameHook(func(m *Model) tea.Cmd { m.ideSyncPill(); return nil })
}

// ideShown is the selection the composer offers (nil: none).
func (m *Model) ideShown() *daemonlink.IDESelection {
	st := ideSelOf(m)
	if st.sel == nil || st.sid != m.s.ID() || selKey(st.sel) == st.dismissed || m.comp == nil {
		return nil
	}
	if st.sel.Text == "" && st.sel.FilePath == "" {
		return nil
	}
	return st.sel
}

// ideDismiss forgets the shown selection (Backspace on the pill).
func (m *Model) ideDismiss() {
	st := ideSelOf(m)
	st.dismissed = selKey(st.sel)
	m.ideSyncPill()
}

// ideSyncPill shows the offered selection in the composer.
func (m *Model) ideSyncPill() {
	if m.comp == nil {
		return
	}
	m.comp.SetLeadingPill(idePill(m.ideShown()))
}

// idePill is Claude Code's pill text for a selection.
func idePill(sel *daemonlink.IDESelection) string {
	if sel == nil {
		return ""
	}
	var label string
	switch {
	case sel.Text != "" && sel.LineCount > 0:
		unit := "lines"
		if sel.LineCount == 1 {
			unit = "line"
		}
		label = "⧉ " + strconv.Itoa(sel.LineCount) + " " + unit + " selected"
	case sel.FilePath != "":
		label = "⧉ In " + filepath.Base(sel.FilePath)
	default:
		return ""
	}
	label = strings.ReplaceAll(label, "]", ")")
	label = strings.Join(strings.Fields(strings.ReplaceAll(label, "\n", " ")), " ")
	label = norm.NFC.String(label)
	return "[" + truncateMiddle(label, idePillMax) + "] "
}

// truncateMiddle cuts s to w columns with "…" in the middle.
func truncateMiddle(s string, w int) string {
	if term.Width(s) <= w || w < 3 {
		return s
	}
	r := []rune(s)
	keep := w - 1
	head, tail := (keep+1)/2, keep/2
	for head > 0 && term.Width(string(r[:head]))+term.Width(string(r[len(r)-tail:]))+1 > w {
		head--
	}
	return string(r[:head]) + "…" + string(r[len(r)-tail:])
}

// ideName is the connected editor's name ("IDE" when unknown).
func (m *Model) ideName() string {
	if st := ideStateOf(m); st.current != nil && st.current.Name != "" {
		return st.current.Name
	}
	url := ide.ServerURL(m.s.Info().Config["mcp_config"])
	if url != "" {
		for _, e := range ide.Detect(ideDirs(), m.ideCwd()) {
			if e.URL == url && e.Name != "" {
				return e.Name
			}
		}
	}
	return "IDE"
}

// ideInsertMention inserts an at_mentioned file at the caret.
func (m *Model) ideInsertMention(path string, from, to int) {
	if m.comp == nil {
		return
	}
	if rel, err := filepath.Rel(m.ideCwd(), path); err == nil && !strings.HasPrefix(rel, "..") {
		path = rel
	}
	text := "@" + path
	switch {
	case from > 0 && to > 0 && to != from:
		text += "#L" + strconv.Itoa(from) + "-" + strconv.Itoa(to)
	case from > 0:
		text += "#L" + strconv.Itoa(from)
	}
	text += " "
	if v, cur := []rune(m.comp.Value()), m.comp.Cursor(); cur > 0 && cur <= len(v) && !strings.ContainsRune(" \t\n", v[cur-1]) {
		text = " " + text
	}
	m.comp.InsertText(text)
}
