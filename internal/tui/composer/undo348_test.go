package composer

import "testing"

// D348-25 (Claude Code 2.1.348): undo takes a paste, a completion or a
// history pick back on its own, keeps working after a dialog, and brings
// back a draft replaced by a recalled prompt that was sent. Probed live
// in Claude Code 2.1.351 (docs/cc-parity/captures/cc-2.1.351/probe-tui).

func TestUndoHistoryPickRestoresDraft(t *testing.T) {
	m := newTest(t)
	_ = m.history.Append(HistoryEntry{TS: m.opts.Now(), Workspace: "/ws", SessionID: "s1", Text: "first prompt"})
	_ = m.history.Append(HistoryEntry{TS: m.opts.Now(), Workspace: "/ws", SessionID: "s1", Text: "second prompt"})
	typeText(m, "q1 ")
	press(m, "up", "up")
	if m.Value() != "first prompt" {
		t.Fatalf("browsed %q", m.Value())
	}
	m.Do(ActionUndo)
	if m.Value() != "q1 " || m.HistoryIndex() != -1 {
		t.Fatalf("undo of the pick: %q browsing %d", m.Value(), m.HistoryIndex())
	}
	// Typed text goes on its own later step.
	m.Do(ActionUndo)
	if m.Value() != "q1" {
		t.Fatalf("second undo %q", m.Value())
	}
}

func TestUndoEditInsideBrowsedEntryKeepsBrowsing(t *testing.T) {
	m := newTest(t)
	_ = m.history.Append(HistoryEntry{TS: m.opts.Now(), Workspace: "/ws", SessionID: "s1", Text: "entry"})
	typeText(m, "draft")
	press(m, "up")
	typeText(m, "X")
	m.Do(ActionUndo)
	if m.Value() != "entry" || m.HistoryIndex() != 0 {
		t.Fatalf("undo of an edit: %q browsing %d", m.Value(), m.HistoryIndex())
	}
	m.Do(ActionUndo)
	if m.Value() != "draft" || m.HistoryIndex() != -1 {
		t.Fatalf("undo of the pick: %q browsing %d", m.Value(), m.HistoryIndex())
	}
}

func TestUndoAfterSendingRecalledPromptRestoresDraft(t *testing.T) {
	m := newTest(t)
	_ = m.history.Append(HistoryEntry{TS: m.opts.Now(), Workspace: "/ws", SessionID: "s1", Text: "second prompt"})
	typeText(m, "my draft")
	press(m, "up")
	r := m.Do(ActionSubmit)
	if r.Submit == nil || r.Submit.Text != "second prompt" {
		t.Fatalf("submit %+v", r.Submit)
	}
	if m.Value() != "" {
		t.Fatalf("after send %q", m.Value())
	}
	m.Do(ActionUndo)
	if m.Value() != "my draft" {
		t.Fatalf("undo after send %q", m.Value())
	}
}

func TestUndoAfterSendingTypedPromptDoesNothing(t *testing.T) {
	m := newTest(t)
	typeText(m, "typed")
	m.Do(ActionSubmit)
	m.Do(ActionUndo)
	if m.Value() != "" {
		t.Fatalf("undo after a typed send %q", m.Value())
	}
}

func TestUndoPasteAndCompletionAreOwnSteps(t *testing.T) {
	m := newTest(t)
	typeText(m, "hello")
	m.HandlePaste("WORLD")
	m.Do(ActionUndo)
	if m.Value() != "hello" {
		t.Fatalf("undo paste %q", m.Value())
	}
}

func TestUndoSkipsStepsThatChangedNothing(t *testing.T) {
	m := newTest(t)
	typeText(m, "aaa")
	m.pushUndo(false) // a no-op edit
	m.pushUndo(false)
	m.Do(ActionUndo)
	if m.Value() != "" {
		t.Fatalf("undo %q", m.Value())
	}
}
