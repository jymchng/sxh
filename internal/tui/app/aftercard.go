package app

import (
	"encoding/json"
	"slices"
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
	"github.com/sxh-io/sxh/internal/tui/transcript"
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
// Ctrl+X D (Claude Code 2.1.353, permissionPrompt:denyBlocked, D353-03)
// denies what is asked about and goes on to the next question. The
// command card closes and nothing is sent. INFERRED, NOT CAPTURED: the
// words of the third key on the command card (auto mode does not run
// signed out); the site question's `ctrl+x d deny` is captured.
//
// 2.1.353 (D353-90) shows Claude's description of the command on the
// card and shows the card only when auto mode gave a reason. INFERRED,
// NOT CAPTURED: where the description stands (the row above the
// command, dim).
//
// The sites the sandbox blocked are asked about one at a time, the
// newest first, in two rows under the call (netRows in the transcript
// package, captured live: captures/cc-2.1.353/sandbox-site-prompt):
//
//	⎿  Blocked example.org, example.net
//	╭ Allow example.com in the sandbox?
//	╰ ctrl+x y always · ctrl+x o this session · ctrl+x d deny · <docs link>
//
// Ctrl+X O and Ctrl+X Y allow the site (sandbox.network.allow), leave
// `⎿  ✔ Allowed example.net for this session` or `⎿  ✔ Always allowed
// example.org in this project` under the call, and Claude is told in a
// turn of its own; the next site is asked about when that turn has
// ended. Ctrl+X D leaves the site in the `Blocked` row and asks about
// the next at once. The question is hidden while a turn runs and comes
// back after it, also after a message that was queued during the turn
// (D353-68). A message sent while a question is open closes that
// question (its site stays blocked); the other sites are then asked
// about after that message's turn, above the prompt input and not under
// the call, and an answer there shows as a notice (`allowed example.org
// for this session`, `always allowed example.org in this project`).
// afterCard is one card's subject.
type afterCard struct {
	turnID string
	// A command auto mode blocked: its permission.blocked sequence.
	seq             int64
	command, reason string
	// scope is the card's lasting answer: "always" or "session".
	scope  string
	callID string
	// child is the subagent's session whose call was blocked ("" for a
	// call of this session).
	child string
}

// Site states of a blocked call.
const (
	netPending = iota // not asked about yet, or the question is open
	netDenied         // ctrl+x d
	netClosed         // a message closed its question
	netAllowed        // allowed, here or above the prompt
)

type netSite struct {
	host string
	st   int
}

// netCallState is one call the sandbox blocked sites of.
type netCallState struct {
	callID, turnID string
	sites          []*netSite
	// allowed are the sites allowed on the question under the call.
	allowed []transcript.NetAllowed
	// done: the call's turn has ended. stale: a message was sent after
	// that, so the question is drawn above the prompt input.
	done, stale bool
}

// floats reports that the call's question is drawn above the prompt
// input: a later message moved the conversation on, or the call is not
// known (an event without a call id).
func (c *netCallState) floats() bool { return c.stale || c.callID == "" }

// netAsk is the open question about a site.
type netAsk struct {
	c    *netCallState
	site *netSite
}

type afterCardState struct {
	// net are the calls the sandbox blocked sites of, oldest first, and
	// netAsk the open question (nil: none).
	net    []*netCallState
	netAsk *netAsk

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
	return m.afterCard != nil && (m.afterCard.netAsk != nil || (m.afterCard.shown != nil && m.afterCard.shown.scope != "review"))
}

// noReason reports a block auto mode gave no reason for: Claude Code
// 2.1.353 shows no card then (D353-90).
func noReason(reason string) bool {
	r := strings.TrimSpace(reason)
	return r == "" || strings.EqualFold(strings.TrimSuffix(r, "."), "No reason provided")
}

// netSync gives the transcript the state of a call's sites.
func (m *Model) netSync(c *netCallState) {
	if c.callID == "" {
		return
	}
	st := transcript.NetState{Allowed: c.allowed}
	if a := m.afterCard.netAsk; a != nil && a.c == c && !c.floats() {
		st.Asking = a.site.host
		st.KeyAlways = m.afterCardKey(keymap.AfterCardAllowAlways, "ctrl+x y")
		st.KeyOnce = m.afterCardKey(keymap.AfterCardAllowOnce, "ctrl+x o")
		st.KeyDeny = m.afterCardKey(keymap.AfterCardDeny, "ctrl+x d")
	}
	m.autoRows.SetNet(c.callID, st)
}

// netHide takes the open question off the screen (the site stays to be
// asked about, unless st says otherwise).
func (m *Model) netHide(st int) {
	a := m.afterCard.netAsk
	if a == nil {
		return
	}
	a.site.st = st
	m.afterCard.netAsk = nil
	m.netSync(a.c)
}

// netAskNext opens the question about the newest site not asked about
// yet, if there is one and no question is open.
func (m *Model) netAskNext() {
	st := m.afterCard
	if st.netAsk != nil {
		return
	}
	for i := len(st.net) - 1; i >= 0; i-- {
		c := st.net[i]
		if !c.done {
			continue
		}
		for j := len(c.sites) - 1; j >= 0; j-- {
			if c.sites[j].st == netPending {
				st.netAsk = &netAsk{c: c, site: c.sites[j]}
				m.netSync(c)
				return
			}
		}
	}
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
			if noReason(p.Reason) {
				return nil // 2.1.353: the card comes up only with a reason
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
				noReason(p.Reason) || !m.gate(string(daemonlink.GatePermissionBlockedCard)) {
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
				if c.turnID != p.TurnID || c.callID == "" || c.callID == p.CallID {
					keep = append(keep, c)
				}
			}
			st.pending = keep
		case "sandbox.network_blocked":
			var p struct {
				Host   string `json:"host"`
				TurnID string `json:"turn_id"`
				CallID string `json:"call_id"`
			}
			if ev.Decode(&p) != nil || p.Host == "" {
				return nil
			}
			var c *netCallState
			for _, o := range st.net {
				if o.turnID == p.TurnID && o.callID == p.CallID && !o.done {
					c = o
				}
			}
			if c == nil {
				c = &netCallState{callID: p.CallID, turnID: p.TurnID}
				st.net = append(st.net, c)
			}
			for _, site := range c.sites {
				if site.host == p.Host {
					return nil // one question per site and call
				}
			}
			c.sites = append(c.sites, &netSite{host: p.Host})
		case "turn.started":
			// A new turn takes the card away; Claude asks again if it
			// still needs the call. The question about a site is only
			// hidden: it comes back when the turn has ended.
			st.shown = nil
			m.netHide(netPending)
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
			for _, c := range st.net {
				if p.TurnID == "" || c.turnID == p.TurnID {
					c.done = true
				}
			}
			if ev.Type != "turn.completed" {
				return nil
			}
			m.netAskNext()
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
		// It closes the open question about a site too (the site stays
		// blocked); the sites of turns that have ended are from then on
		// asked about above the prompt input.
		if st := m.afterCard; st != nil {
			st.shown = nil
			m.netHide(netClosed)
			for _, c := range st.net {
				if c.done && !c.stale {
					c.stale = true
					m.netSync(c)
				}
			}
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

// blockedCardKeys is the command card's key row (Claude Code 2.1.351):
// the lasting answer first.
func (m *Model) blockedCardKeys(scope string) string {
	lasting := "to always allow and retry"
	if scope == "session" {
		lasting = "to allow for this session and retry"
	}
	return m.afterCardKey(keymap.AfterCardAllowAlways, "ctrl+x y") + " " + lasting + " · " +
		m.afterCardKey(keymap.AfterCardAllowOnce, "ctrl+x o") + " to allow once · " +
		m.afterCardKey(keymap.AfterCardDeny, "ctrl+x d") + " to deny"
}

// description is Claude's description of a blocked command: the
// `description` of the Bash call ("" when the call is not known or has
// none).
func (m *Model) blockedDescription(callID string) string {
	if callID == "" || m.s == nil {
		return ""
	}
	for _, it := range m.s.Items() {
		if it.Type != state.ItemToolCall {
			continue
		}
		if cid, _, args := it.ToolCall(); cid == callID {
			var a struct {
				Description string `json:"description"`
			}
			_ = json.Unmarshal(args, &a)
			return strings.TrimSpace(term.Sanitize(a.Description, term.Inline))
		}
	}
	return ""
}

// afterCardRows draws the card: a blank row, the question in bold, what
// was blocked, and the keys, dim.
func (m *Model) afterCardRows(w int) []string {
	if m.afterCard == nil {
		return nil
	}
	var float []string
	if a := m.afterCard.netAsk; a != nil && a.c.floats() {
		// The question about a site of an earlier turn: above the
		// prompt input, not indented, a blank row on each side.
		rc := transcript.RenderCtx{W: w, O: transcript.Options{Theme: m.th, Glyphs: m.g, Hyperlinks: m.o.Term.Hyperlinks}}
		float = append([]string{""}, transcript.NetPromptLines(term.Sanitize(a.site.host, term.Inline),
			m.afterCardKey(keymap.AfterCardAllowAlways, "ctrl+x y"), m.afterCardKey(keymap.AfterCardAllowOnce, "ctrl+x o"),
			m.afterCardKey(keymap.AfterCardDeny, "ctrl+x d"), rc)...)
		float = append(float, "")
	}
	if m.afterCard.shown == nil {
		return float
	}
	c := m.afterCard.shown
	tw := max(w-2, 10)
	line := func(s string) string { return "  " + term.Truncate(s, tw) }
	out := append(float, "")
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
	if d := m.blockedDescription(c.callID); d != "" {
		out = append(out, line(m.th.Render(theme.Subtle, d)))
	}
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
	if !m.afterCardOn() || (a != keymap.AfterCardAllowOnce && a != keymap.AfterCardAllowAlways && a != keymap.AfterCardDeny) {
		return nil, false
	}
	st := m.afterCard
	always := a == keymap.AfterCardAllowAlways
	if st.shown == nil || st.shown.scope == "review" {
		return m.netAnswer(a), true
	}
	c := *st.shown
	st.shown = nil
	if a == keymap.AfterCardDeny {
		// Denied: the card closes, nothing is retried, and the next
		// question (a site the sandbox blocked) is already open.
		m.blockedAnswered(c.callID)
		return nil, true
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

// netAnswer answers the open question about a site.
func (m *Model) netAnswer(a keymap.Action) tea.Cmd {
	st := m.afterCard
	ask := st.netAsk
	if ask == nil {
		return nil
	}
	if a == keymap.AfterCardDeny {
		// The site stays blocked; the next one is asked about at once.
		m.netHide(netDenied)
		m.netAskNext()
		return nil
	}
	always, host, float := a == keymap.AfterCardAllowAlways, ask.site.host, ask.c.floats()
	if !float {
		ask.c.allowed = append(ask.c.allowed, transcript.NetAllowed{Host: host, Always: always})
	}
	m.netHide(netAllowed)
	scope := "session"
	if always {
		scope = "local"
	}
	return call(m, "sandbox.network.allow", map[string]any{"session_id": m.sid(), "host": host, "scope": scope, "retry": true},
		func(m *Model, raw json.RawMessage, err error) tea.Cmd {
			if err != nil {
				// Not allowed after all: the row goes and the site is
				// asked about again.
				ask.site.st = netPending
				ask.c.allowed = slices.DeleteFunc(ask.c.allowed, func(n transcript.NetAllowed) bool { return n.Host == host })
				m.netSync(ask.c)
				if !m.busy() {
					m.netAskNext()
				}
				return m.failed("sandbox.network.allow", err)
			}
			if float {
				// Claude Code's notice for an answer given above the
				// prompt input.
				text := "allowed " + host + " for this session"
				if always {
					text = "always allowed " + host + " in this project"
				}
				m.toast(text, 4*time.Second)
			}
			var res struct {
				TurnID string `json:"turn_id"`
			}
			if json.Unmarshal(raw, &res) != nil || res.TurnID == "" {
				// No turn tells Claude (an older daemon): the next site
				// is asked about now, not at that turn's end.
				if !m.busy() {
					m.netAskNext()
				}
			}
			return nil
		})
}

// blockedAnswered drops "· /permissions to review" from the transcript
// row of a call answered on the card (Claude Code 2.1.351).
func (m *Model) blockedAnswered(callID string) {
	m.autoRows.Answered(callID)
}
