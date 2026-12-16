package app

import (
	"fmt"

	tea "charm.land/bubbletea/v2"
)

// The frame cache (PERF-TUI-14, owner decision O-TUI-1: an app-side
// dirty flag, no change to Bubble Tea). Bubble Tea calls View after
// every message; Update is the only thing that changes the model, so a
// View with no Update since the last one draws the same frame. Every
// Update marks the frame dirty, which is the default: a message is
// assumed to change something unless it is known not to (a stale
// animation frame, which Update drops before it touches the model, not
// even its clock). View returns the cached frame while it is clean.
// View stays a pure function of the model: Render(w, h), which the
// goldens, the linear renderer and the tests call, never reads the
// cache.
type frameCache struct {
	ok   bool
	w, h int
	v    tea.View
	// views counts View calls, renders those that drew the frame (tests,
	// PERF-GUARD).
	views, renders int
}

// verifyFrames makes every View that returns the cached frame also draw
// a fresh one and panic when they differ (PERF-GUARD-08's frame-cache
// check; the app package's tests turn it on).
var verifyFrames bool

// dirty marks the cached frame stale (Update calls it for every message
// that may change the model).
func (m *Model) dirty() { m.frame.ok = false }

// cachedView returns the cached frame when it is clean for the size.
func (m *Model) cachedView() (tea.View, bool) {
	m.frame.views++
	if !m.frame.ok || m.frame.w != m.w || m.frame.h != m.h {
		return tea.View{}, false
	}
	if verifyFrames {
		fresh := m.drawView()
		if d := viewDiff(m.frame.v, fresh); d != "" {
			panic("frame cache: the cached frame is not a fresh View: " + d)
		}
	}
	return m.frame.v, true
}

// keepView stores the frame View drew.
func (m *Model) keepView(v tea.View) {
	m.frame.renders++
	m.frame.ok, m.frame.w, m.frame.h, m.frame.v = true, m.w, m.h, v
}

// viewDiff describes how two views differ ("" when they draw the same).
func viewDiff(a, b tea.View) string {
	switch {
	case a.Content != b.Content:
		return fmt.Sprintf("content\n%s\n--- fresh\n%s", a.Content, b.Content)
	case a.WindowTitle != b.WindowTitle:
		return fmt.Sprintf("title %q, fresh %q", a.WindowTitle, b.WindowTitle)
	case a.MouseMode != b.MouseMode || a.AltScreen != b.AltScreen || a.ReportFocus != b.ReportFocus:
		return "modes"
	case deref(a.Cursor) != deref(b.Cursor):
		return fmt.Sprintf("cursor %v, fresh %v", a.Cursor, b.Cursor)
	case deref(a.ProgressBar) != deref(b.ProgressBar):
		return fmt.Sprintf("progress bar %v, fresh %v", a.ProgressBar, b.ProgressBar)
	}
	return ""
}

// deref prints what p points to ("<nil>" for nil).
func deref[T any](p *T) string {
	if p == nil {
		return "<nil>"
	}
	return fmt.Sprint(*p)
}
