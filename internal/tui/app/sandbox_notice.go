package app

import (
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Sandbox violations (the daemon's sandbox.violation events) in
// transcript mode, where the sandbox is not Linux's (Claude Code draws
// nothing on Linux): the last ten with the total, as Claude Code shows
// them: "⧈ Sandbox blocked 12 total operations", "1:02:03pm curl
// example.com: deny network-outbound example.com:443 (user denied)", "…
// showing last 10 of 12". Nothing shows above the input (2.1.354 dropped
// that line): a blocked site shows under its command, and the notice that
// a background command ended gives their number.

type sandboxViolationRow struct {
	at            time.Time
	command, line string
}

type sandboxViolations struct {
	rows  []sandboxViolationRow // the last ten
	total int
}

func sandboxViolationsOf(m *Model) *sandboxViolations {
	return feature[sandboxViolations](m, "sandbox.violations")
}

func init() {
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		if ev.Type != "sandbox.violation" {
			return nil
		}
		var p struct {
			Line    string    `json:"line"`
			Command string    `json:"command"`
			At      time.Time `json:"at"`
			Total   int       `json:"total"`
		}
		if ev.Decode(&p) != nil || p.Line == "" {
			return nil
		}
		v := sandboxViolationsOf(m)
		v.rows = append(v.rows, sandboxViolationRow{at: p.At, command: p.Command, line: p.Line})
		if len(v.rows) > 10 {
			v.rows = v.rows[len(v.rows)-10:]
		}
		if p.Total <= v.total {
			p.Total = v.total + 1
		}
		v.total = p.Total
		return nil
	})
	tmodeTails = append(tmodeTails, sandboxViolationRows)
}

// sandboxClock is Claude Code's time of a violation: "1:02:03pm".
func sandboxClock(t time.Time) string {
	t = t.Local()
	h := t.Hour() % 12
	if h == 0 {
		h = 12
	}
	half := "am"
	if t.Hour() >= 12 {
		half = "pm"
	}
	return fmt.Sprintf("%d:%02d:%02d%s", h, t.Minute(), t.Second(), half)
}

// sandboxViolationRows are transcript mode's rows about the violations.
func sandboxViolationRows(m *Model, w int) []string {
	v := sandboxViolationsOf(m)
	c := sandboxCache(m)
	if v.total == 0 || !c.known || !c.st.Enabled || c.st.Platform == "linux" {
		return nil
	}
	noun := "operations"
	if v.total == 1 {
		noun = "operation"
	}
	out := []string{"", m.th.Render(theme.Suggestion, term.Truncate(fmt.Sprintf("⧈ Sandbox blocked %d total %s", v.total, noun), w))}
	dim := theme.Spec{Faint: true}
	for _, r := range v.rows {
		text := sandboxClock(r.at)
		if r.command != "" {
			text += " " + term.Sanitize(r.command, term.Inline) + ":"
		}
		text += " " + term.Sanitize(r.line, term.Inline)
		out = append(out, dim.Render(term.Truncate(text, w)))
	}
	return append(out, dim.Render(term.Truncate(fmt.Sprintf("… showing last %d of %d", len(v.rows), v.total), w)))
}
