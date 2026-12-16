package state

// The journal (PERF-TUI-11) records each change to the conversation:
// an item added (where it went) or changed in place, a turn touched or
// ended. Readers that derive state from the items (the transcript's
// block list) keep a position and read the entries since it, so they
// update only what changed, whatever path changed the mirror (an event,
// a local notice, a full-output fetch, a feature's reducer). A change
// that cannot be told as entries (a Load, a rewind that takes items out,
// an item moving in the order) starts the journal over: a reader whose
// position is before it rebuilds from the items.

// JournalEntry is one change to the conversation.
type JournalEntry struct {
	// Item is the item added or changed; nil for a turn entry.
	Item *Item
	// Turn is the item's turn, or the turn that changed.
	Turn string
	// PrevTurn is the turn an updated item belonged to before (it may
	// have moved to another turn); "" otherwise.
	PrevTurn string
	// Pos is the index an added item was inserted at; -1 for a change in
	// place.
	Pos int
	// Ended: the turn reached a terminal (or interrupted) status.
	Ended bool
}

// Added reports an entry of an item added to the list.
func (e JournalEntry) Added() bool { return e.Item != nil && e.Pos >= 0 }

// journalMax bounds the journal: past it the oldest half is dropped (a
// reader that far behind rebuilds).
const journalMax = 4096

// JournalPos is the position after the newest entry.
func (s *Session) JournalPos() int64 { return s.jbase + int64(len(s.journal)) }

// Journal returns the entries since position pos and the position to
// read from next. ok is false when they are not known any more (the
// journal started over, or outgrew its bound since pos): the reader
// rebuilds from the items and reads on from next.
func (s *Session) Journal(pos int64) (entries []JournalEntry, next int64, ok bool) {
	next = s.JournalPos()
	if pos < s.jbase || pos > next {
		return nil, next, false
	}
	return s.journal[pos-s.jbase:], next, true
}

func (s *Session) logItem(it *Item, prevTurn string, pos int) {
	if prevTurn == it.TurnID {
		prevTurn = ""
	}
	s.log(JournalEntry{Item: it, Turn: it.TurnID, PrevTurn: prevTurn, Pos: pos})
}

func (s *Session) logTurn(id string, ended bool) {
	s.turnGen++
	s.log(JournalEntry{Turn: id, Pos: -1, Ended: ended})
}

func (s *Session) log(e JournalEntry) {
	if len(s.journal) >= journalMax {
		half := len(s.journal) / 2
		s.journal = append([]JournalEntry(nil), s.journal[half:]...)
		s.jbase += int64(half)
	}
	s.journal = append(s.journal, e)
}

// resetJournal starts the journal over: every reader's position is now
// before it (the skipped position makes even an up-to-date reader
// rebuild).
func (s *Session) resetJournal() {
	s.jbase += int64(len(s.journal)) + 1
	s.journal = nil
	s.turnGen++
}

// ItemChange names an item changed in place and its new revision.
type ItemChange struct {
	ID  string
	Rev int64
}

// typed fills a change's typed events from the journal entries since
// position from: items appended, items changed in place (each once, at
// its newest revision), turns ended, or Restructured when the journal
// started over.
func (s *Session) typed(ch Change, from int64) Change {
	entries, _, ok := s.Journal(from)
	if !ok {
		ch.Restructured = true
		return ch
	}
	for _, e := range entries {
		switch {
		case e.Item == nil:
			if e.Ended {
				ch.TurnsEnded = appendOnce(ch.TurnsEnded, e.Turn)
			}
		case e.Added():
			ch.Appended = append(ch.Appended, e.Item.ID)
		default:
			ch.Changed = changedOnce(ch.Changed, ItemChange{ID: e.Item.ID, Rev: e.Item.Rev})
		}
	}
	return ch
}

func appendOnce(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

func changedOnce(list []ItemChange, c ItemChange) []ItemChange {
	for i := range list {
		if list[i].ID == c.ID {
			list[i].Rev = max(list[i].Rev, c.Rev)
			return list
		}
	}
	return append(list, c)
}
