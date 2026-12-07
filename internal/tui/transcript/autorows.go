package transcript

// AutoRows decides which "Allowed by auto mode" rows show. Claude Code
// 2.1.337 keeps the classifier's approval of a call only until the
// call's result has been drawn once: the row is there while that view
// stays up, and gone after the transcript is drawn again (ctrl+o, a
// resume). A result hidden in a collapsed group has not been drawn, so
// its row still shows when the group is first expanded.
//
// AutoRows mirrors that: a call ran live in this client (Live), its row
// shows from the first time it is drawn until the view changes (SetView).
// It is used from the UI goroutine only.
type AutoRows struct {
	gen      int
	detailed bool
	live     map[string]bool
	shown    map[string]int // call id → generation of its first drawing
}

// NewAutoRows returns an empty tracker.
func NewAutoRows() *AutoRows {
	return &AutoRows{gen: 1, live: map[string]bool{}, shown: map[string]int{}}
}

// Live records a call that ran while this client watched (not one read
// back from the stored conversation).
func (a *AutoRows) Live(callID string) {
	if a != nil && callID != "" {
		a.live[callID] = true
	}
}

// SetView tells the tracker which view draws the transcript; a change
// (entering or leaving the detailed transcript) draws everything again.
func (a *AutoRows) SetView(detailed bool) {
	if a != nil && a.detailed != detailed {
		a.detailed = detailed
		a.gen++
	}
}

// Gen changes whenever the rows that show may have changed.
func (a *AutoRows) Gen() int {
	if a == nil {
		return 0
	}
	return a.gen
}

// show reports whether the call's row shows in the current view, and
// remembers the view that drew it first.
func (a *AutoRows) show(callID string) bool {
	if a == nil || !a.live[callID] {
		return false
	}
	g, ok := a.shown[callID]
	if !ok {
		a.shown[callID] = a.gen
		return true
	}
	return g == a.gen
}
