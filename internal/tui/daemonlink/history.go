package daemonlink

import (
	"context"
	"errors"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// History paging (PERF-HIST-04, -05, -08). A link that implements
// HistoryLink attaches with a tail of the history and pages older items
// in; any other Link (a test double, a wrapper) gets the full attach
// through Attach, which is also what an older daemon gets.

// HistoryLink is the optional part of a Link that loads history in
// pages.
type HistoryLink interface {
	// AttachTail is Attach with only the newest tail items (tail < 0:
	// all); the snapshot's HasMore/FirstSeq name what is not loaded.
	AttachTail(ctx context.Context, sessionID string, role Role, tail int) (state.Snapshot, error)
	// AttachOnly attaches without a snapshot.
	AttachOnly(ctx context.Context, sessionID string, role Role) error
	// OlderItems pages the limit items before beforeSeq.
	OlderItems(ctx context.Context, sessionID string, beforeSeq int64, limit int) (state.Page, error)
}

// ErrNoPaging is OlderItems' answer for a link that cannot page.
var ErrNoPaging = errors.New("the link does not page history")

// unwrapper is a Link wrapping another (a recording decorator).
type unwrapper interface{ Unwrap() Link }

func historyOf(l Link) (HistoryLink, bool) {
	for l != nil {
		if h, ok := l.(HistoryLink); ok {
			return h, true
		}
		u, ok := l.(unwrapper)
		if !ok {
			return nil, false
		}
		l = u.Unwrap()
	}
	return nil, false
}

// AttachTail attaches l with the newest tail items of the history when
// it can page, else with all of them.
func AttachTail(ctx context.Context, l Link, sessionID string, role Role, tail int) (state.Snapshot, error) {
	if h, ok := historyOf(l); ok {
		return h.AttachTail(ctx, sessionID, role, tail)
	}
	return l.Attach(ctx, sessionID, role)
}

// AttachOnly attaches l without loading the history when it can (a
// configuration step of a launch: PERF-HIST-04).
func AttachOnly(ctx context.Context, l Link, sessionID string, role Role) error {
	if h, ok := historyOf(l); ok {
		return h.AttachOnly(ctx, sessionID, role)
	}
	_, err := l.Attach(ctx, sessionID, role)
	return err
}

// OlderItems pages the limit items before beforeSeq.
func OlderItems(ctx context.Context, l Link, sessionID string, beforeSeq int64, limit int) (state.Page, error) {
	if h, ok := historyOf(l); ok {
		return h.OlderItems(ctx, sessionID, beforeSeq, limit)
	}
	return state.Page{}, ErrNoPaging
}
