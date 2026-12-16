package state

import "sort"

// Older history (PERF-HIST-05, PERF-TUI-19). An attach loads the newest
// items (a tail, session.snapshot {tail_items}); the items before
// OlderBefore are not loaded yet. Pages of them (conversation.list
// {before_seq}) are put in front with Prepend when the transcript, a
// search or a whole-history command needs them. Once every page is in,
// the mirror is exactly what a full attach loads.
//
// A page is fetched in the background while events keep arriving, so a
// page answer may be older than the mirror:
//   - an item the mirror already holds (an event updated it) keeps the
//     mirror's version;
//   - an item older than the loaded range that an event brings (a
//     background agent's progress on an old call) is kept aside, not
//     shown out of place, and replaces the page's version when its page
//     comes in;
//   - turns and approvals the mirror holds keep their version;
//   - a Load or a rewind moves the history generation (HistoryGen): a
//     page fetched before it is dropped (Prepend reports false) and the
//     caller asks again.

// Page is a page of older items with the turns and approvals they need
// (conversation.list {before_seq}).
type Page struct {
	Items     []Item
	Turns     []Turn
	Approvals []Approval
	// HasMore: items older than FirstSeq exist.
	HasMore  bool
	FirstSeq int64
}

// HasOlder reports whether items before the loaded ones are not loaded
// yet.
func (s *Session) HasOlder() bool { return s.olderFrom > 0 }

// OlderBefore is the sequence before which items are not loaded (0 when
// everything is): the before_seq of the next page.
func (s *Session) OlderBefore() int64 { return s.olderFrom }

// HistoryGen moves at every Load and rewind: a page fetched under an
// older generation is not applied.
func (s *Session) HistoryGen() int64 { return s.histGen }

// setOlder records the loaded range of a snapshot or page.
func (s *Session) setOlder(hasMore bool, firstSeq int64) {
	if hasMore && firstSeq > 0 {
		s.olderFrom = firstSeq
		return
	}
	s.olderFrom = 0
	clear(s.older)
}

// stashOlder keeps an item an event brought that belongs before the
// loaded range (reports false when it does not).
func (s *Session) stashOlder(it *Item) bool {
	if s.olderFrom == 0 || it.Seq <= 0 || it.Seq >= s.olderFrom {
		return false
	}
	if s.older == nil {
		s.older = map[string]*Item{}
	}
	cp := *it
	cp.dec = nil
	s.older[it.ID] = &cp
	return true
}

// Prepend puts a page of older items in front of the loaded ones. It
// reports false, changing nothing, when the page was fetched under
// another history generation or for another range (the caller asks
// again). The journal starts over: readers rebuild what they derive
// (the transcript keeps its scroll anchor).
func (s *Session) Prepend(p Page, gen int64) (Change, bool) {
	if gen != s.histGen || s.olderFrom == 0 {
		return Change{}, false
	}
	for i := range p.Turns {
		if s.turns[p.Turns[i].ID] == nil {
			t := p.Turns[i]
			s.putTurn(&t)
		}
	}
	add := make([]*Item, 0, len(p.Items))
	for i := range p.Items {
		src := &p.Items[i]
		if src.Seq <= 0 || src.Seq >= s.olderFrom {
			continue
		}
		if _, ok := s.itemIndex[src.ID]; ok {
			continue
		}
		it := *src
		if live := s.older[src.ID]; live != nil {
			it = *live
			delete(s.older, src.ID)
		}
		it.Rev = s.nextRev()
		it.decodeEager()
		cp := &it
		s.itemIndex[cp.ID] = cp
		add = append(add, cp)
	}
	sort.SliceStable(add, func(i, j int) bool { return add[i].Seq < add[j].Seq })
	if len(add) > 0 {
		items := make([]*Item, 0, len(add)+len(s.items))
		items = append(items, add...)
		s.items = append(items, s.items...)
		for _, it := range add {
			s.linkItem(it)
		}
	}
	// Approvals come newest first (permission.list's order, as a full
	// Load keeps them): an older page's go after the loaded ones.
	for i := range p.Approvals {
		if _, ok := s.approvals[p.Approvals[i].ID]; !ok {
			a := p.Approvals[i]
			s.putApproval(&a)
		}
	}
	for _, fn := range prependHooks {
		fn(s, p)
	}
	s.setOlder(p.HasMore, p.FirstSeq)
	s.nextRev()
	s.resetJournal() // items came in front: readers start over
	return Change{Turns: true, Approvals: true, Restructured: true, Prepended: true}, true
}

// Export is the mirror as a snapshot: the session, its items, turns
// and approvals as the daemon sent them (a Load of it gives the same
// mirror, extension data aside), and what is not loaded.
func (s *Session) Export() Snapshot {
	snap := Snapshot{Session: s.info, Cursor: s.cursor, HasMore: s.olderFrom > 0, FirstSeq: s.olderFrom}
	snap.Items = make([]Item, 0, len(s.items))
	for _, it := range s.items {
		snap.Items = append(snap.Items, Item{ID: it.ID, SessionID: it.SessionID, TurnID: it.TurnID, Type: it.Type,
			Content: it.Content, Seq: it.Seq, CreatedAt: it.CreatedAt, Missing: it.Missing, Display: it.Display})
	}
	snap.Turns = make([]Turn, 0, len(s.turnOrder))
	for _, t := range s.turnOrder {
		snap.Turns = append(snap.Turns, *t)
	}
	snap.Approvals = make([]Approval, 0, len(s.apprOrder))
	for _, id := range s.apprOrder {
		snap.Approvals = append(snap.Approvals, *s.approvals[id])
	}
	for _, w := range s.workers {
		snap.Workers = append(snap.Workers, *w)
	}
	return snap
}

// PrependHook runs after a page of older items is put in front, so an
// extension that seeds its data from a snapshot's items (a LoadHook)
// takes the older ones too; what it holds is newer and wins.
type PrependHook func(s *Session, p Page)

var prependHooks []PrependHook

// RegisterPrependHook adds a hook run after every Prepend. Call from
// init().
func RegisterPrependHook(fn PrependHook) {
	regMu.Lock()
	defer regMu.Unlock()
	prependHooks = append(prependHooks, fn)
}
