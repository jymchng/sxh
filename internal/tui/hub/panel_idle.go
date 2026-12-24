package hub

import (
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// Idle teammates in the agent panel, as Claude Code 2.1.337 lists them
// (docs/cc-parity/knowledge/14-tui.md, "idle teammates"): more than
// IdleFoldAfter of them fold into one `◯ N idle agents` row, and each
// leaves the panel IdleHideAfter after the session's agents went quiet.

const (
	// IdleFoldAfter is how many idle teammates stay listed while the
	// panel is not expanded; the ones after them fold into one row.
	IdleFoldAfter = 3
	// IdleHideAfter is how long an idle teammate's row stays once no
	// other agent of the session runs.
	IdleHideAfter = 30 * time.Second
	// FoldRowID is the child id of the fold row: it is not an agent.
	FoldRowID = "\x00idle-fold"
	// Hints of the fold row and of an expanded panel.
	HintFold     = "enter to expand"
	HintCollapse = "esc to collapse"
)

// TeamIdle reports a teammate between turns that is still on the team:
// x stops it (it is not a finished row to clear).
func TeamIdle(a *state.Subagent) bool { return a != nil && teamIdle(a) }

// awaitingPlan reports a teammate whose submitted plan waits for the
// lead's answer: its row neither folds nor leaves, and its status
// reads `awaiting approval`.
//
// The daemon does not tell the terminal yet: state.Subagent gains
// AwaitingPlan with OWN-118's daemon part, and this function then
// returns it.
func awaitingPlan(a *state.Subagent) bool { return false }

// ownWork reports background work an idle teammate still runs.
func ownWork(a *state.Subagent) bool {
	return a.Shells > 0 || len(a.ShellProcs) > 0 || !a.WaitingSince.IsZero()
}

// foldable reports a row that may fold: an idle teammate that is not
// the viewed one, does not wait for a plan approval and has no queued
// message.
func foldable(a *state.Subagent, viewing string) bool {
	return teamIdle(a) && a.ChildID != viewing && !awaitingPlan(a) && a.Queued == 0
}

// IsFold reports the fold row.
func IsFold(a *state.Subagent) bool { return a != nil && a.ChildID == FoldRowID }

// FoldCount is how many teammates the fold row a stands for.
func FoldCount(a *state.Subagent) int {
	if !IsFold(a) {
		return 0
	}
	return a.Run
}

// foldLabel is the fold row's text: `3 idle agents`, `1 idle agent`.
func foldLabel(n int) string { return plural(n, "idle agent") }

// Foldable counts the rows that may fold; the panel folds, and an
// expanded panel offers `esc to collapse`, while there are more than
// IdleFoldAfter.
func Foldable(rows []*state.Subagent, viewing string) int {
	n := 0
	for _, a := range rows {
		if !IsFold(a) && foldable(a, viewing) {
			n++
		}
	}
	return n
}

// FoldIdle folds the panel's rows: with more than IdleFoldAfter
// foldable rows and the panel not expanded, the first IdleFoldAfter
// stay and the others become one fold row where the first of them was.
// The other rows keep their place.
func FoldIdle(rows []*state.Subagent, viewing string, expanded bool) []*state.Subagent {
	if expanded || Foldable(rows, viewing) <= IdleFoldAfter {
		return rows
	}
	out := make([]*state.Subagent, 0, len(rows))
	var fold *state.Subagent
	kept := 0
	for _, a := range rows {
		if !foldable(a, viewing) {
			out = append(out, a)
			continue
		}
		if kept < IdleFoldAfter {
			kept++
			out = append(out, a)
			continue
		}
		if fold == nil {
			fold = &state.Subagent{ChildID: FoldRowID, Status: state.AgentIdle}
			out = append(out, fold)
		}
		fold.Run++
		fold.Name = foldLabel(fold.Run)
	}
	return out
}

// Folded reports that FoldIdle folds the child id out of rows.
func Folded(rows []*state.Subagent, viewing, id string) bool {
	if Foldable(rows, viewing) <= IdleFoldAfter {
		return false
	}
	kept := 0
	for _, a := range rows {
		if !foldable(a, viewing) {
			continue
		}
		kept++
		if a.ChildID == id {
			return kept > IdleFoldAfter
		}
	}
	return false
}

// idleHideAt is when the idle teammate a leaves the panel of s:
// IdleHideAfter after it went idle, and after the last other agent of
// the session stopped. ok is false while it stays: another agent runs
// (the time starts again when it stops), a plan of its waits, it has
// queued messages or background work of its own, or it is not an idle
// teammate. The main conversation's own turn does not count.
func idleHideAt(s *state.Session, a *state.Subagent) (at time.Time, ok bool) {
	if !teamIdle(a) || a.EndedAt.IsZero() || awaitingPlan(a) || a.Queued > 0 || ownWork(a) {
		return time.Time{}, false
	}
	quiet := a.EndedAt
	for _, o := range s.Agents().All() {
		if o.ChildID == a.ChildID {
			continue
		}
		if o.Live() || o.Descendants > 0 {
			return time.Time{}, false
		}
		if o.EndedAt.After(quiet) {
			quiet = o.EndedAt
		}
	}
	return quiet.Add(IdleHideAfter), true
}

// IdleHidden remembers the idle teammates whose rows left the panel. A
// row that left stays away when other agents start again: it comes
// back with the teammate's own next turn.
type IdleHidden struct {
	// at is, per child id, the end of the turn after which its row
	// left; seen are the teammates met so far.
	at   map[string]time.Time
	seen map[string]bool
}

// Update marks the rows that leave at now. viewing is the viewed child
// ("" = main): its row stays. A teammate first met when it has been
// idle for IdleHideAfter already (a client that attaches later) is not
// listed.
func (h *IdleHidden) Update(s *state.Session, viewing string, now time.Time) {
	if now.IsZero() {
		return
	}
	for _, a := range s.Agents().All() {
		if !a.Teammate {
			continue
		}
		first := !h.seen[a.ChildID]
		if first {
			if h.seen == nil {
				h.seen = map[string]bool{}
			}
			h.seen[a.ChildID] = true
		}
		if t, ok := h.at[a.ChildID]; ok {
			if teamIdle(a) && t.Equal(a.EndedAt) {
				continue
			}
			delete(h.at, a.ChildID) // its next turn, or it left the team
		}
		if a.ChildID == viewing {
			continue
		}
		at, ok := idleHideAt(s, a)
		if !ok && first && teamIdle(a) && !a.EndedAt.IsZero() && !awaitingPlan(a) && a.Queued == 0 && !ownWork(a) {
			// Met idle: what ran since it went idle is not known.
			at, ok = a.EndedAt.Add(IdleHideAfter), true
		}
		if ok && !now.Before(at) {
			if h.at == nil {
				h.at = map[string]time.Time{}
			}
			h.at[a.ChildID] = a.EndedAt
		}
	}
}

// Hidden reports that a's row left the panel.
func (h *IdleHidden) Hidden(a *state.Subagent) bool {
	t, ok := h.at[a.ChildID]
	return ok && teamIdle(a) && t.Equal(a.EndedAt)
}

// Next is the next time an idle teammate's row leaves the panel of s at
// now (zero when none does), for the repaint deadline.
func (h *IdleHidden) Next(s *state.Session, viewing string, now time.Time) time.Time {
	var next time.Time
	for _, a := range s.Agents().All() {
		if a.ChildID == viewing || h.Hidden(a) {
			continue
		}
		if at, ok := idleHideAt(s, a); ok && now.Before(at) && (next.IsZero() || at.Before(next)) {
			next = at
		}
	}
	return next
}
