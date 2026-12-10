package state

import (
	"sort"
	"time"
)

// PausedBetween is how long, between from and to, the session waited on
// the user: a permission prompt or a question was open. Claude Code
// 2.1.339 pauses a turn's clock while a blocking dialog is open
// (_setPaused, totalPausedMs), so "✻ Baked for 2s" leaves the wait out.
// Overlapping waits count once; an open wait runs to to.
func (s *Session) PausedBetween(from, to time.Time) time.Duration {
	if s == nil || !to.After(from) {
		return 0
	}
	type span struct{ a, b time.Time }
	var spans []span
	add := func(a time.Time, b time.Time, open bool) {
		if a.IsZero() {
			return
		}
		if open || b.IsZero() || b.After(to) {
			b = to
		}
		if a.Before(from) {
			a = from
		}
		if b.After(a) {
			spans = append(spans, span{a, b})
		}
	}
	for _, id := range s.apprOrder {
		a := s.approvals[id]
		if a == nil {
			continue
		}
		var end time.Time
		if a.ResolvedAt != nil {
			end = *a.ResolvedAt
		} else if !a.Pending() {
			end = a.UpdatedAt
		}
		add(a.CreatedAt, end, a.Pending())
	}
	set := interactions(s)
	for _, id := range set.order {
		if in := set.byID[id]; in != nil {
			add(in.CreatedAt, in.ResolvedAt, in.Pending())
		}
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].a.Before(spans[j].a) })
	var total time.Duration
	var cur span
	for i, sp := range spans {
		switch {
		case i == 0:
			cur = sp
		case !sp.a.After(cur.b):
			if sp.b.After(cur.b) {
				cur.b = sp.b
			}
		default:
			total += cur.b.Sub(cur.a)
			cur = sp
		}
	}
	if len(spans) > 0 {
		total += cur.b.Sub(cur.a)
	}
	return total
}
