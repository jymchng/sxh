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
// The card asks about the turn's last call only ("when your turn ends,
// Claude Code shows them the last call you made, if it was blocked", the
// model's denial text): a later call of the turn drops it. A blocked
// call that is not a shell command gets one row and no keys (scope
// "review", capture 19):
//
//   - Blocked by auto mode: <reason> · /permissions to review
//
// A command a subagent was blocked on (subagent.blocked with
// after_turn_card, D349-40, captures 14-18) gets the same card in the
// session that started it, when a turn of that session ends after the
// subagent has finished; the answer names the subagent's session
// (child_session_id) and this session runs the command.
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
	// child is the subagent's session whose call was blocked ("" for a
	// call of this session).
	child string
	// A host the sandbox refused.
	host string
}

type afterCardState struct {
	// pending are the candidates of the running turns, newest last.
	pending []afterCard
	// subPending are the commands subagents were blocked on, newest
	// last; subDone the subagents that have finished.
	subPending []afterCard
	subDone    map[string]bool
	// shown is the card on screen (nil: none).
	shown *afterCard
}

func afterCardOf(m *Model) *afterCardState {
	if m.afterCard == nil {
		m.afterCard = &afterCardState{}
	}
	return m.afterCard
}

// afterCardOn reports a card with keys on screen (they are in the
// stack); the one-row card of a call that is not a shell command has
// none.
func (m *Model) afterCardOn() bool {
	return m.afterCard != nil && m.afterCard.shown != nil && m.afterCard.shown.scope != "review"
}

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
			// The calls the daemon said the card asks about: a shell
			// command (the keys) or another tool's call (one row).
			if p.Card == "" || !m.gate(string(daemonlink.GatePermissionBlockedCard)) {
				return nil
			}
			if p.Card != "review" && (!shell || cmd == "") {
				return nil
			}
			st.pending = append(st.pending, afterCard{turnID: p.TurnID, seq: ev.Sequence, command: cmd, reason: p.Reason,
				scope: p.Card, callID: p.CallID})
		case "subagent.blocked":
			var p struct {
				Child    string `json:"child_session_id"`
				Sequence int64  `json:"sequence"`
				Card     string `json:"after_turn_card"`
				Resource string `json:"resource"`
				Reason   string `json:"reason"`
				Source   string `json:"source"`
			}
			cmd := ""
			if ev.Decode(&p) == nil {
				cmd = strings.TrimSpace(p.Resource)
			}
			if p.Source != "classifier" || p.Child == "" || p.Sequence == 0 || cmd == "" || (p.Card != "always" && p.Card != "session") ||
				!m.gate(string(daemonlink.GatePermissionBlockedCard)) {
				return nil
			}
			st.subPending = append(st.subPending, afterCard{seq: p.Sequence, command: cmd, reason: p.Reason, scope: p.Card, child: p.Child})
		case "subagent.completed":
			var p struct {
				Child string `json:"child_session_id"`
			}
			if ev.Decode(&p) == nil && p.Child != "" {
				if st.subDone == nil {
					st.subDone = map[string]bool{}
				}
				st.subDone[p.Child] = true
			}
		case "tool.started", "tool.execution.started":
			// The card asks about the turn's last call: a call after
			// the blocked one drops it.
			var p struct {
				TurnID string `json:"turn_id"`
				CallID string `json:"call_id"`
			}
			if ev.Decode(&p) != nil || p.CallID == "" {
				return nil
			}
			keep := st.pending[:0]
			for _, c := range st.pending {
				if c.network || c.turnID != p.TurnID || c.callID == "" || c.callID == p.CallID {
					keep = append(keep, c)
				}
			}
			st.pending = keep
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
			if ev.Type != "turn.completed" {
				return nil
			}
			if last == nil {
				// No call of this session to ask about: the newest
				// command a finished subagent was blocked on.
				for i := len(st.subPending) - 1; i >= 0 && last == nil; i-- {
					if c := st.subPending[i]; st.subDone[c.child] {
						last = &c
					}
				}
				if last != nil {
					rest := st.subPending[:0]
					for _, c := range st.subPending {
						if c.child != last.child {
							rest = append(rest, c)
						}
					}
					st.subPending = rest
				}
			}
			if last != nil {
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
	if m.afterCard == nil || m.afterCard.shown == nil {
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
	if r := strings.TrimSpace(term.Sanitize(c.reason, term.Inline)); r != "" {
		// Claude Code's reason is the category in brackets, shown
		// without them.
		if strings.HasPrefix(r, "[") && strings.HasSuffix(r, "]") && strings.Count(r, "[") == 1 && len(r) > 2 {
			r = r[1 : len(r)-1]
		}
		head += ": " + r
	}
	if c.scope == "review" {
		// A call that is not a shell command: one row, no keys.
		return append(out, term.Truncate(m.th.Render(theme.Warning, head+" ")+m.th.Render(theme.Subtle, m.g.Sep+" /permissions to review"), w))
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
		params := map[string]any{"session_id": m.sid(), "sequences": []int64{c.seq}, "scope": scope, "idempotency_key": newIdemKey()}
		if c.child != "" {
			params["child_session_id"] = c.child
		}
		return call(m, "permission.blocked.retry", params,
			func(m *Model, raw json.RawMessage, err error) tea.Cmd {
				if err != nil {
					return m.failed("permission.blocked.retry", err)
				}
				// The folder of the block is gone, or the shell cannot
				// go back to it: nothing ran, and the daemon says why.
				var res struct {
					NotRun string `json:"not_run"`
				}
				if json.Unmarshal(raw, &res) == nil && res.NotRun != "" {
					m.toast(res.NotRun, 8*time.Second)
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
