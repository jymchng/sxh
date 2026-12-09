package app

import (
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Sandbox violations (the daemon's sandbox.violation events), shown as
// Claude Code 2.1.337 shows its SandboxViolationStore:
//
//   - a notice for five seconds when operations were refused: "⧈ Sandbox
//     blocked 2 operations · ctrl+o for details · /sandbox to disable"
//     (the count is of the operations refused since the last notice);
//   - in transcript mode, where the sandbox is not Linux's (Claude Code
//     draws nothing on Linux), the last ten with the total: "⧈ Sandbox
//     blocked 12 total operations", "1:02:03pm curl example.com: deny
//     network-outbound example.com:443 (user denied)", "… showing last
//     10 of 12".

// sandboxNoticeFor is how long the notice stays.
const sandboxNoticeFor = 5 * time.Second

type sandboxViolationRow struct {
	at            time.Time
	command, line string
}

type sandboxViolations struct {
	rows  []sandboxViolationRow // the last ten
	total int
	// noticed is the total the last notice counted up to.
	noticed int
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
		n := v.total - v.noticed
		v.noticed = v.total
		m.toasts.Show(sandboxNotice(m, n), m.now, sandboxNoticeFor)
		return nil
	})
	tmodeTails = append(tmodeTails, sandboxViolationRows)
}

// sandboxNotice is the notice of n refused operations.
func sandboxNotice(m *Model, n int) string {
	noun := "operations"
	if n == 1 {
		noun = "operation"
	}
	key := "ctrl+o"
	if ks := m.keys.KeysFor(keymap.Global, keymap.AppToggleTranscript); len(ks) > 0 {
		key = ks[0]
	}
	return fmt.Sprintf("⧈ Sandbox blocked %d %s · %s for details · /sandbox to disable", n, noun, key)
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
