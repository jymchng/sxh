package hub

import (
	"strings"

	"github.com/sxh-io/sxh/internal/tui/term"
)

// The agents view's own notifications (HUB-17), as Claude Code 2.1.337
// (bundle `yR`, run on every job list while the view is open). Each
// listed session has a band: blocked (it needs input), active or
// completed. When a session seen before changes band:
//
//   - to blocked: "<label> needs your input: <needs>" (the need cut to
//     120 characters with …), or "<label> needs your input" without one;
//     type agent_needs_input. Not for a session that only waits for its
//     first prompt (`send a prompt to start`), and not twice for the
//     same request.
//   - to completed: "<label> finished", or "<label> failed" after a
//     failure; type agent_completed. Not for a run the user stopped, and
//     not for a session that went from waiting for its first prompt to
//     a good end.
//
// Nothing is raised the first time a session is seen. Shell jobs raise
// none (Claude Code's `!` jobs fire no hook and no notification).

// Notification is one notification of the agents view: Message goes to
// the terminal (preferredNotifChannel) and to the Notification hooks
// with Type as notification_type.
type Notification struct {
	SessionID string
	Type      string // agent_needs_input | agent_completed
	Message   string
}

// The notification types.
const (
	NotifyNeedsInput = "agent_needs_input"
	NotifyCompleted  = "agent_completed"
)

const (
	bandBlocked   = "blocked"
	bandActive    = "active"
	bandCompleted = "completed"
	// bandIdleSeed stands for a session first seen while it waited for
	// its first prompt (Claude Code's "idle-seed").
	bandIdleSeed = "idle-seed"
	// needsMax is where Claude Code cuts the need (its SR = 120).
	needsMax = 120
)

type bandNoteState struct {
	bands map[string]string // session -> its band at the last overview
	asked map[string]string // session -> the request last notified
	out   []Notification
}

// TakeNotifications returns the notifications raised since the last call.
func (h *Hub) TakeNotifications() []Notification {
	out := h.bandNotes.out
	h.bandNotes.out = nil
	return out
}

func bandOf(g Group) string {
	switch g {
	case GroupNeedsYou:
		return bandBlocked
	case GroupRunning:
		return bandActive
	}
	return bandCompleted
}

// needsOf is what a blocked session waits for: the daemon's activity
// line of a waiting session (`approve Bash: ls`, the question), "" when
// it says nothing specific (a stalled turn, an older daemon).
func needsOf(e *Entry) string {
	if e.Stalled && !e.NeedsInput && e.Status != StatusNeedsInput && e.ChildrenNeedingInput == 0 {
		return ""
	}
	if e.WaitDetail != "" {
		return e.WaitDetail
	}
	return strings.Join(strings.Fields(term.Sanitize(e.Activity, term.Inline)), " ")
}

// cutNeeds is Claude Code's `xg`: at most n characters, the last one …
func cutNeeds(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func (h *Hub) noteBands() {
	st := &h.bandNotes
	next := make(map[string]string, len(h.entries))
	asked := map[string]string{}
	for id, e := range h.entries {
		if e.Status == StatusStarting || e.ShellJob || (e.Shell != nil && e.TurnID == "") {
			continue
		}
		band := bandOf(h.groupOf(e))
		prev, seen := st.bands[id]
		seed := band == bandBlocked && e.fresh
		if seed {
			if !seen {
				prev = bandIdleSeed
			}
			next[id] = prev
		} else {
			next[id] = band
		}
		ask := ""
		if band == bandBlocked {
			ask = e.TurnID + "\x00" + needsOf(e)
			if a, ok := st.asked[id]; ok {
				asked[id] = a
			}
		}
		if !seen || prev == band || seed {
			continue
		}
		label := strings.TrimSpace(term.Sanitize(h.sessionLabel(e), term.Inline))
		switch band {
		case bandBlocked:
			if a, ok := st.asked[id]; ok && a == ask {
				break
			}
			asked[id] = ask
			msg := label + " needs your input"
			if needs := needsOf(e); needs != "" {
				msg += ": " + cutNeeds(needs, needsMax)
			}
			st.out = append(st.out, Notification{SessionID: id, Type: NotifyNeedsInput, Message: msg})
		case bandCompleted:
			failed := e.Status == StatusFailed
			if stopped(e) || e.Status == StatusInterrupted || (prev == bandIdleSeed && !failed) {
				break
			}
			word := "finished"
			if failed {
				word = "failed"
			}
			st.out = append(st.out, Notification{SessionID: id, Type: NotifyCompleted, Message: label + " " + word})
		}
	}
	st.bands, st.asked = next, asked
}

// unavailableCommand is the hint for a slash command typed in the
// dispatch input that the agents view does not run. For a command of
// the conversation it is Claude Code 2.1.337's:
// `/<name> isn't available in agent view. Open a session and run it
// there`, and for /config while defaultToAgentsView is on, `Run /config
// in a session. /config defaultToAgentsView=false stops opening here`.
func (h *Hub) unavailableCommand(name string) string {
	if h.o.SessionCommand != nil && h.o.SessionCommand(name) {
		if name == "config" && h.o.DefaultToAgents {
			return "Run /config in a session. /config defaultToAgentsView=false stops opening here"
		}
		return "/" + name + " isn't available in agent view. Open a session and run it there"
	}
	return "/" + name + " is not a hub command · /model /effort /mode /isolate /new /resume"
}
