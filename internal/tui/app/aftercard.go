package app

import (
	"encoding/json"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The after-turn card (Claude Code 2.1.347, D347-02, and 2.1.349,
// D349-43): when a turn ends without a command auto mode blocked, or
// after a sandboxed command could not reach a host nobody allowed, a
// card above the prompt offers to allow it; the prompt stays usable.
//
// The command card is Claude Code 2.1.351's, captured signed in
// (docs/cc-parity/captures/cc-2.1.351/signedin):
//
//   - Blocked by auto mode: <reason>                          (warning)
//     <command>                    (wrapped under a dim "│ " gutter)
//     ctrl+x y to always allow and retry · ctrl+x o to allow once (dim)
//
// The daemon says at the block whether the card asks
// (permission.blocked after_turn_card: "always" for a single command,
// "session" for a compound one, whose first key reads "allow for this
// session and retry", D348-56). Ctrl+X O retries once; Ctrl+X Y saves
// Bash(<command>) in the project's local settings first ("always") or
// allows it for the session; the daemon writes the notice row and starts
// the retry (permission.blocked.retry with scope).
//
// INFERRED, NOT CAPTURED: the network card (the sandbox does not start
// on the probe machine); its words are 2.1.351's string table's.
// afterCard is one card's subject.
type afterCard struct {
	network bool
	turnID  string
	// A command auto mode blocked: its permission.blocked sequence.
	seq             int64
	command, reason string
	// scope is the card's lasting answer: "always" or "session".
	scope  string
	callID string
	// A host the sandbox refused.
	host string
}

type afterCardState struct {
	// pending are the candidates of the running turns, newest last.
	pending []afterCard
	// shown is the card on screen (nil: none).
	shown *afterCard
}

func afterCardOf(m *Model) *afterCardState {
	if m.afterCard == nil {
		m.afterCard = &afterCardState{}
	}
	return m.afterCard
}

// afterCardOn reports a card on screen (its keys are in the stack).
func (m *Model) afterCardOn() bool { return m.afterCard != nil && m.afterCard.shown != nil }

func init() {
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		st := afterCardOf(m)
		switch ev.Type {
		case "permission.blocked":
			var p struct {
				TurnID     string   `json:"turn_id"`
				CallID     string   `json:"call_id"`
				Card       string   `json:"after_turn_card"`
				Resource   string   `json:"resource"`
				Summary    string   `json:"summary"`
				Reason     string   `json:"reason"`
				Source     string   `json:"source"`
				Effects    []string `json:"effects"`
				Classifier struct {
					Unavailable bool `json:"unavailable"`
				} `json:"classifier"`
			}
			if ev.Decode(&p) != nil || p.Source != "classifier" || p.Classifier.Unavailable {
				return nil
			}
			shell := false
			for _, e := range p.Effects {
				shell = shell || e == "shell"
			}
			cmd := strings.TrimSpace(p.Resource)
			// "For a command in the terminal" (the changelog): shell
			// calls the daemon said the card asks about.
			if !shell || cmd == "" || p.Card == "" || !m.gate(string(daemonlink.GatePermissionBlockedCard)) {
				return nil
			}
			st.pending = append(st.pending, afterCard{turnID: p.TurnID, seq: ev.Sequence, command: cmd, reason: p.Reason,
				scope: p.Card, callID: p.CallID})
		case "sandbox.network_blocked":
			var p struct {
				Host   string `json:"host"`
				TurnID string `json:"turn_id"`
			}
			if ev.Decode(&p) != nil || p.Host == "" {
				return nil
			}
			for _, c := range st.pending {
				if c.network && c.host == p.Host && c.turnID == p.TurnID {
					return nil // one card per host and turn
				}
			}
			st.pending = append(st.pending, afterCard{network: true, turnID: p.TurnID, host: p.Host})
		case "turn.started":
			// A new turn takes the card away; Claude asks again if it
			// still needs the call.
			st.shown = nil
		case "turn.completed", "turn.interrupted", "turn.cancelled":
			var p struct {
				TurnID string `json:"turn_id"`
			}
			_ = ev.Decode(&p)
			// "shown when Claude stops without it": the newest candidate
			// of the turn that ended.
			var keep []afterCard
			var last *afterCard
			for i := range st.pending {
				c := st.pending[i]
				if p.TurnID == "" || c.turnID == p.TurnID {
					last = &c
					continue
				}
				keep = append(keep, c)
			}
			st.pending = keep
			if last != nil && ev.Type == "turn.completed" {
				st.shown = last
			}
		}
		return nil
	})
	RegisterLiveRows(func(m *Model, w int) []string { return m.afterCardRows(w) })
	RegisterKeyHook(afterCardKey)
	RegisterSubmitHook(func(m *Model, _ composer.Submission) (tea.Cmd, bool) {
		// A message of the person's own answers the card: it goes away.
		if m.afterCard != nil {
			m.afterCard.shown = nil
		}
		return nil, false
	})
}

// afterCardKey is a card key's label, from the keymap.
func (m *Model) afterCardKey(a keymap.Action, def string) string {
	if ks := m.keys.KeysFor(keymap.AfterCard, a); len(ks) > 0 {
		return keymap.FormatKeys(ks[0])
	}
	return def
}

// afterCardKeys are the network card's key labels.
func (m *Model) afterCardKeys(once string) string {
	return m.afterCardKey(keymap.AfterCardAllowOnce, "ctrl+x o") + " " + once + " · " +
		m.afterCardKey(keymap.AfterCardAllowAlways, "ctrl+x y") + " always allow in this project"
}

// blockedCardKeys is the command card's key row (Claude Code 2.1.351):
// the lasting answer first.
func (m *Model) blockedCardKeys(scope string) string {
	lasting := "to always allow and retry"
	if scope == "session" {
		lasting = "to allow for this session and retry"
	}
	return m.afterCardKey(keymap.AfterCardAllowAlways, "ctrl+x y") + " " + lasting + " · " +
		m.afterCardKey(keymap.AfterCardAllowOnce, "ctrl+x o") + " to allow once"
}

// afterCardRows draws the card: a blank row, the question in bold, what
// was blocked, and the keys, dim.
func (m *Model) afterCardRows(w int) []string {
	if !m.afterCardOn() {
		return nil
	}
	c := m.afterCard.shown
	tw := max(w-2, 10)
	bold := m.th.Spec(theme.Text)
	bold.Bold = true
	line := func(s string) string { return "  " + term.Truncate(s, tw) }
	out := []string{""}
	if c.network {
		out = append(out,
			line(bold.Render("Allow network request")),
			line("Host: "+term.Sanitize(c.host, term.Inline)),
			line("Do you want to allow this connection?"),
			line(m.th.Render(theme.Subtle, m.afterCardKeys("allow for this session"))))
		return out
	}
	head := "• Blocked by auto mode"
	if r := strings.Trim(strings.TrimSpace(term.Sanitize(c.reason, term.Inline)), "[]"); r != "" {
		head += ": " + r
	}
	out = append(out, term.Truncate(m.th.Render(theme.Warning, head), w))
	cmd := term.Sanitize(c.command, term.Inline)
	if term.Width(cmd) <= tw {
		out = append(out, "  "+cmd)
	} else {
		// Claude Code wraps a long command at the width, keeping its
		// spaces, each row under a dim bar.
		bar := m.th.Spec(theme.Text)
		bar.Faint = true
		for _, r := range strings.Split(ansi.Hardwrap(cmd, max(w-4, 1), true), "\n") {
			out = append(out, "  "+bar.Render("│ ")+r)
		}
	}
	return append(out, line(m.th.Render(theme.Subtle, m.blockedCardKeys(c.scope))))
}

func afterCardKey(m *Model, _ tea.KeyPressMsg, a keymap.Action) (tea.Cmd, bool) {
	if !m.afterCardOn() || (a != keymap.AfterCardAllowOnce && a != keymap.AfterCardAllowAlways) {
		return nil, false
	}
	c := *m.afterCard.shown
	m.afterCard.shown = nil
	always := a == keymap.AfterCardAllowAlways
	if c.network {
		scope := "session"
		if always {
			scope = "local"
		}
		return call(m, "sandbox.network.allow", map[string]any{"session_id": m.sid(), "host": c.host, "scope": scope, "retry": true},
			func(m *Model, _ json.RawMessage, err error) tea.Cmd {
				if err != nil {
					return m.failed("sandbox.network.allow", err)
				}
				if always {
					m.toast("Saved a rule for this project.", 4*time.Second)
				} else {
					m.toast("Allowed for this session.", 4*time.Second)
				}
				return nil
			}), true
	}
	// The command card: the daemon writes the notice row ("Told sxh it
	// may retry …", "Allowed for this session.", "Saved a rule for this
	// project.") and starts the retry.
	scope := "once"
	if always {
		scope = c.scope
	}
	m.blockedAnswered(c.callID)
	retry := func(m *Model) tea.Cmd {
		return call(m, "permission.blocked.retry", map[string]any{
			"session_id": m.sid(), "sequences": []int64{c.seq}, "scope": scope, "idempotency_key": newIdemKey()},
			func(m *Model, _ json.RawMessage, err error) tea.Cmd {
				if err != nil {
					return m.failed("permission.blocked.retry", err)
				}
				return nil
			})
	}
	if scope != "always" {
		return retry(m), true
	}
	// Always: an allow rule for the exact command in the project's local
	// settings (auto mode honours an exact command rule), then the retry.
	return call(m, "settings.update", map[string]any{
		"session_id": m.sid(), "scope": "local", "key": "permissions.allow", "op": "add", "value": []string{"Bash(" + c.command + ")"},
	}, func(m *Model, _ json.RawMessage, err error) tea.Cmd {
		if err != nil {
			return m.failed("settings.update", err)
		}
		return retry(m)
	}), true
}

// blockedAnswered drops "· /permissions to review" from the transcript
// row of a call answered on the card (Claude Code 2.1.351).
func (m *Model) blockedAnswered(callID string) {
	m.autoRows.Answered(callID)
}
