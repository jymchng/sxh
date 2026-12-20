package state

// turn.queued_put_back (docs/protocol/turns.md "Put back on interrupt"):
// a prompt the cancelled turn had taken mid-turn went back to the
// queue. Its user_message item left the conversation; the mirror drops
// it, so the transcript matches what conversation.list returns. The new
// queued turn arrives with its own turn.queued.

func init() { Register("turn.queued_put_back", reducePutBack) }

func reducePutBack(s *Session, e Event) Change {
	var p struct {
		ItemID string `json:"item_id"`
	}
	if e.Decode(&p) != nil || p.ItemID == "" {
		return Change{}
	}
	delete(s.older, p.ItemID)
	if _, ok := s.itemIndex[p.ItemID]; !ok {
		return Change{}
	}
	kept := s.items[:0]
	for _, it := range s.items {
		if it.ID == p.ItemID {
			delete(s.itemIndex, it.ID)
			continue
		}
		kept = append(kept, it)
	}
	for i := len(kept); i < len(s.items); i++ {
		s.items[i] = nil
	}
	s.items = kept
	s.histGen++
	s.nextRev()
	s.resetJournal() // an item went away: readers start over
	return Change{Session: true, Turns: true}
}
