package state

// session.rewound hides the conversation items after boundary_seq
// (docs/protocol/history.md): the mirror drops them, so the transcript
// matches what conversation.list returns. A code-only rewind hides
// nothing. The daemon also sends the event when it takes out a user's
// turn cancelled before any output (reason "cancelled_before_output",
// docs/protocol/turns.md "Cancel before output"): the prompt is then
// back in the composer and no longer in the transcript, as in Claude
// Code.

func init() { Register("session.rewound", reduceRewound) }

func reduceRewound(s *Session, e Event) Change {
	var p struct {
		Mode        string `json:"mode"`
		BoundarySeq int64  `json:"boundary_seq"`
	}
	if e.Decode(&p) != nil || p.Mode == "code" {
		return Change{}
	}
	// A page of older items fetched before the rewind may hold items it
	// hides: it is fetched again (older.go).
	s.histGen++
	for id, it := range s.older {
		if it.Seq > p.BoundarySeq {
			delete(s.older, id)
		}
	}
	kept := s.items[:0]
	removed := false
	for _, it := range s.items {
		// Stubs without a sequence yet (Seq 0) are not part of the
		// stored conversation: they stay.
		if it.Seq > p.BoundarySeq {
			removed = true
			delete(s.itemIndex, it.ID)
			if cid, _, _ := it.ToolCall(); it.Type == ItemToolCall && cid != "" {
				delete(s.calls, cid)
			}
			if cid, _, _ := it.ToolResult(); it.Type == ItemToolResult && cid != "" {
				delete(s.results, cid)
			}
			continue
		}
		kept = append(kept, it)
	}
	for i := len(kept); i < len(s.items); i++ {
		s.items[i] = nil
	}
	s.items = kept
	if !removed {
		return Change{}
	}
	s.nextRev()
	s.resetJournal() // items went away: readers start over
	return Change{Session: true, Turns: true}
}
