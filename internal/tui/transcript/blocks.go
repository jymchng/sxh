package transcript

import (
	"sort"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// The incremental block list (PERF-TUI-12). The block list is derived
// from the session's items in segments: a segment starts at an item
// where no turn spans the cut (every turn before it has all its items
// before it) and the running turn has not begun, and the blocks of the
// items before the cut do not depend on those after it. Grouping never
// joins blocks of two turns, so the groups of a segment are its own.
// After a change the model reads the session's journal (state.Journal)
// and derives again only the segments it touched: normally the last one,
// which holds the running turn (a new item, a tool output chunk, the
// turn's end); a change in place in an older turn (a background agent's
// progress on its call) derives that turn's segment alone and puts its
// blocks in place when their number is the same. The blocks of finished
// turns are not touched. Everything is rebuilt only on a Load (Reset), a
// rewind or a reorder (the journal starts over), another session, or a
// change of the view (header, focus, chat, detailed); the width changes
// only the layout, not the list. TestIncrementalMatchesRebuild*
// (PERF-GUARD-08) checks the list against a full rebuild after every
// event.

// checkpoint is the start of a segment: its first item and its first
// block in m.all.
type checkpoint struct {
	item int
	blk  int
}

// rebuild recomputes the whole block list from the session.
func (m *Model) rebuild() {
	m.rebuilds++
	m.built = true
	m.all = m.all[:0]
	m.cps = m.cps[:0]
	clear(m.turnFirst)
	m.lead = false
	m.activeID = ""
	if !m.header.IsZero() {
		m.all = append(m.all, block{key: "header", kind: blockHeader})
	}
	if s := m.s; s != nil {
		m.jpos = s.JournalPos()
		items := s.Items()
		active := s.ActiveTurn()
		if active != nil {
			m.activeID = active.ID
		}
		// Observed reasoning that follows no item comes first (it does not
		// happen: a segment is placed after its turn's latest item or
		// prompt); a model holding one rebuilds on every change.
		var lead []block
		for _, list := range m.thoughts {
			for _, t := range list {
				if t.afterID == "" && !m.persisted(items, t.turnID) {
					lead = append(lead, block{key: t.key, kind: blockThought, thought: t, turnID: t.turnID})
				}
			}
		}
		m.lead = len(lead) > 0
		blocks, cps := m.derive(items, 0, active, lead)
		base := len(m.all)
		m.all = append(m.all, blocks...)
		for _, c := range cps {
			m.cps = append(m.cps, checkpoint{item: c.item, blk: base + c.blk})
		}
		for i, it := range items {
			if _, ok := m.turnFirst[it.TurnID]; !ok && it.TurnID != "" {
				m.turnFirst[it.TurnID] = i
			}
		}
	}
	m.finish(0, true)
}

// persisted reports a turn with a durable reasoning item (it replaces the
// observed reasoning).
func (m *Model) persisted(items []*state.Item, turnID string) bool {
	for _, it := range items {
		if it.TurnID == turnID && it.Type == state.ItemReasoning {
			return true
		}
	}
	return false
}

// update brings the block list up to date with the changes in the
// session's journal since the last build. It rebuilds everything when
// it cannot tell what changed.
func (m *Model) update(newThought bool) {
	s := m.s
	entries, next, ok := s.Journal(m.jpos)
	if !ok || m.lead || len(m.cps) == 0 {
		m.rebuild()
		return
	}
	items := s.Items()
	active := s.ActiveTurn()
	aid := ""
	if active != nil {
		aid = active.ID
	}
	last := len(m.cps) - 1
	tail := len(m.cps) // first segment derived again to the end
	if aid != m.activeID || newThought {
		// The running turn is in the last segment (no segment starts
		// after its first item), and so are the live stream at the end
		// and the observed reasoning that follows its latest item.
		tail = last
		for _, id := range [...]string{aid, m.activeID} {
			if f, ok := m.turnFirst[id]; ok && id != "" {
				tail = min(tail, m.segOf(f))
			}
		}
	}
	// Pass 1: where the tail starts. An item added moves every item
	// after it, and its turn may have items in an earlier segment.
	insertAt := -1
	for _, e := range entries {
		if e.PrevTurn != "" {
			m.rebuild() // an item moved to another turn
			return
		}
		if !e.Added() {
			continue
		}
		if insertAt < 0 || e.Pos < insertAt {
			insertAt = e.Pos
		}
		if f, ok := m.turnFirst[e.Turn]; ok && e.Turn != "" {
			tail = min(tail, m.segOf(f))
		}
	}
	if insertAt >= 0 {
		tail = min(tail, m.segOf(insertAt))
	}
	// Pass 2: the segments before the tail that changed in place.
	dirty := m.dirty[:0]
	mark := func(i int) {
		if k := m.segOf(i); k < tail {
			dirty = append(dirty, k)
		}
	}
	markItem := func(it *state.Item) {
		if f, ok := m.turnFirst[it.TurnID]; ok && it.TurnID != "" {
			mark(f)
		} else if it.TurnID == "" {
			if i := indexOf(items, it, insertAt); i >= 0 {
				mark(i)
			}
		}
	}
	for _, e := range entries {
		switch {
		case e.Item == nil:
			if f, ok := m.turnFirst[e.Turn]; ok && e.Turn != "" {
				mark(f)
			}
		case e.Added():
			// A result that came before its call draws under it now.
			if e.Item.Type == state.ItemToolCall {
				if res := s.ToolResult(e.Item.CallInfo().CallID); res != nil && res != e.Item {
					markItem(res)
				}
			}
		default:
			markItem(e.Item)
		}
	}
	m.dirty = dirty
	m.jpos = next
	// A segment before the tail is derived again in place; one whose
	// blocks changed in number joins the tail.
	sort.Ints(dirty)
	for j, k := range dirty {
		if j > 0 && dirty[j-1] == k || k >= tail {
			continue
		}
		if k == last || !m.splice(items, k) {
			tail = min(tail, k)
			break
		}
	}
	if tail < len(m.cps) {
		if !m.deriveTail(items, tail, active) {
			m.rebuild()
			return
		}
	}
	m.activeID = aid
}

// indexOf finds an item without a turn (a local notice), searching from
// the end; before is where items were inserted in this update (-1:
// none), above which old and new indexes differ (the caller derives that
// part again anyway).
func indexOf(items []*state.Item, it *state.Item, before int) int {
	for i := len(items) - 1; i >= 0; i-- {
		if items[i] == it {
			if before >= 0 && i >= before {
				return before
			}
			return i
		}
	}
	return -1
}

// segOf returns the segment that holds item i (the last one for items
// past the end).
func (m *Model) segOf(i int) int {
	k := sort.Search(len(m.cps), func(k int) bool { return m.cps[k].item > i })
	return max(k-1, 0)
}

// segEnd is the block where segment k's blocks end.
func (m *Model) segEnd(k int) int {
	if k+1 < len(m.cps) {
		return m.cps[k+1].blk
	}
	return len(m.all)
}

// splice derives segment k (not the last) again and puts its blocks in
// place. It reports false, changing nothing, when the number of blocks
// changed or a group could join a neighbour.
func (m *Model) splice(items []*state.Item, k int) bool {
	c, nc := m.cps[k], m.cps[k+1]
	blocks, _ := m.deriveRange(items, c.item, nc.item, nil, nil)
	if len(blocks) != nc.blk-c.blk || !m.cutSafe(c.blk, blocks) || !m.cutSafeAfter(nc.blk, blocks) {
		return false
	}
	for i := c.blk; i < nc.blk; i++ {
		delete(m.index, m.all[i].key)
	}
	copy(m.all[c.blk:nc.blk], blocks)
	m.finishRange(c.blk, nc.blk)
	return true
}

// deriveTail derives the segments from k to the end again. It reports
// false when a group could join the block before the cut.
func (m *Model) deriveTail(items []*state.Item, k int, active *state.Turn) bool {
	c := m.cps[k]
	blocks, cps := m.derive(items[:len(items):len(items)], c.item, active, nil)
	if !m.cutSafe(c.blk, blocks) {
		return false
	}
	for i := c.blk; i < len(m.all); i++ {
		delete(m.index, m.all[i].key)
	}
	m.all = append(m.all[:c.blk], blocks...)
	m.cps = m.cps[:k]
	for _, x := range cps {
		m.cps = append(m.cps, checkpoint{item: x.item, blk: c.blk + x.blk})
	}
	for i := c.item; i < len(items); i++ {
		if tid := items[i].TurnID; tid != "" {
			if f, ok := m.turnFirst[tid]; ok && f >= c.item {
				delete(m.turnFirst, tid)
			}
		}
	}
	for i := c.item; i < len(items); i++ {
		if tid := items[i].TurnID; tid != "" {
			if _, ok := m.turnFirst[tid]; !ok {
				m.turnFirst[tid] = i
			}
		}
	}
	m.finish(c.blk, false)
	return true
}

// cutSafe reports whether blocks can follow m.all[:at]: grouping never
// joins blocks of two turns, so the blocks on both sides of a cut must be
// of different turns (the header joins nothing).
func (m *Model) cutSafe(at int, blocks []block) bool {
	if at == 0 || len(blocks) == 0 || m.all[at-1].kind == blockHeader {
		return true
	}
	return m.all[at-1].turnID != blocks[0].turnID
}

// cutSafeAfter reports whether m.all[at:] can follow blocks.
func (m *Model) cutSafeAfter(at int, blocks []block) bool {
	if at >= len(m.all) || len(blocks) == 0 {
		return true
	}
	return m.all[at].turnID != blocks[len(blocks)-1].turnID
}

// finish sets the visible list, the key index and the open blocks for
// m.all[from:] (everything when all).
func (m *Model) finish(from int, all bool) {
	if all {
		clear(m.index)
		m.open = m.open[:0]
		from = 0
	} else {
		n := sort.SearchInts(m.open, from)
		m.open = m.open[:n]
	}
	for i := from; i < len(m.all); i++ {
		m.noteBlock(i)
	}
	m.view()
}

// finishRange is finish for m.all[from:to] put in place.
func (m *Model) finishRange(from, to int) {
	lo, hi := sort.SearchInts(m.open, from), sort.SearchInts(m.open, to)
	var mid []int
	for i := from; i < to; i++ {
		m.index[m.all[i].key] = i
		if m.isOpen(&m.all[i]) {
			mid = append(mid, i)
		}
	}
	if len(mid) != hi-lo || !equalInts(mid, m.open[lo:hi]) {
		m.open = append(m.open[:lo:lo], append(mid, m.open[hi:]...)...)
	}
	m.view()
}

func equalInts(a, b []int) bool {
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (m *Model) noteBlock(i int) {
	m.index[m.all[i].key] = i
	if m.isOpen(&m.all[i]) {
		m.open = append(m.open, i)
	}
}

// isOpen reports an item or group block whose turn has not ended
// (HintDeadline looks only at them).
func (m *Model) isOpen(b *block) bool {
	return (b.kind == blockItem || b.kind == blockGroup) && !m.turnEnded(b.turnID)
}

// view sets the visible block list: m.all, or the focus view's blocks.
func (m *Model) view() {
	if !m.focus {
		m.blocks = m.all
	} else {
		m.blocks = m.focusBlocks(m.all)
		clear(m.index)
		m.open = m.open[:0]
		for i := range m.blocks {
			b := &m.blocks[i]
			m.index[b.key] = i
			if m.isOpen(b) {
				m.open = append(m.open, i)
			}
		}
	}
	// Drop renders of blocks that are gone.
	if len(m.cache) > 2*len(m.blocks)+16 {
		for k := range m.cache {
			if _, ok := m.index[k]; !ok {
				delete(m.cache, k)
			}
		}
	}
}

// derive returns the blocks of items[from:], with the live stream at the
// end, and the segments they start (blk relative to the blocks).
func (m *Model) derive(items []*state.Item, from int, active *state.Turn, lead []block) ([]block, []checkpoint) {
	return m.deriveRange(items, from, len(items), active, lead)
}

// deriveRange returns the blocks of items[from:to] and the segments they
// start. With to == len(items) the live stream of the running turn comes
// at the end (active: the running turn); lead blocks come first.
func (m *Model) deriveRange(items []*state.Item, from, to int, active *state.Turn, lead []block) ([]block, []checkpoint) {
	s := m.s
	m.derived += to - from
	end := to == len(items)
	if !end {
		active = nil
	}
	last := make(map[string]int, 8)
	persisted := map[string]bool{}
	for i := from; i < to; i++ {
		it := items[i]
		if it.TurnID != "" {
			last[it.TurnID] = i
		}
		if it.Type == state.ItemReasoning {
			persisted[it.TurnID] = true
		}
	}
	// Observed reasoning is placed after the item it followed, unless the
	// daemon persisted reasoning for that turn (the durable record
	// replaces what was streamed). A segment is anchored to an item of
	// its own turn or to the turn ("turn:<id>"), so only the turns of the
	// range (and the running one) place any here.
	after := map[string][]*thought{}
	addThoughts := func(tid string) {
		if persisted[tid] {
			return
		}
		for _, t := range m.thoughts[tid] {
			after[t.afterID] = append(after[t.afterID], t)
		}
	}
	for tid := range last {
		addThoughts(tid)
	}
	if active != nil {
		if _, ok := last[active.ID]; !ok {
			addThoughts(active.ID)
		}
	}
	raw := append([]block(nil), lead...)
	type cut struct{ item, fi int }
	cuts := []cut{{from, 0}}
	turnRev := make(map[string]int64, 8)
	streamed := false
	// The running turn's live output comes under the records that
	// landed while it ran (the notice of /permissions closed mid-turn,
	// as Claude Code 2.1.341 draws its streaming text under the rows
	// added meanwhile), so it waits for the next item of a turn.
	pendingStream := false
	flushStream := func() {
		if pendingStream {
			raw = append(raw, block{key: "stream:" + active.ID, kind: blockStream, turnID: active.ID})
			pendingStream = false
		}
	}
	maxLast := -1
	for i := from; i < to; i++ {
		it := items[i]
		if it.TurnID != "" {
			flushStream()
		}
		if i > from && maxLast < i && !streamed && it.TurnID != items[i-1].TurnID {
			// No turn spans this cut and the running turn has not begun:
			// a segment starts here.
			cuts = append(cuts, cut{i, len(raw)})
		}
		if it.TurnID != "" {
			maxLast = max(maxLast, last[it.TurnID])
		}
		if it.Rev > turnRev[it.TurnID] {
			turnRev[it.TurnID] = it.Rev
		}
		if m.ownBlock(it) && !hiddenToolCall(m.s, it, m.detailed) {
			raw = append(raw, block{key: it.ID, kind: blockItem, item: it, turnID: it.TurnID})
		}
		if it.TurnID != "" && it.Type == state.ItemUser {
			// Thoughts of a turn that had no item when they began
			// follow its prompt.
			for _, t := range after["turn:"+it.TurnID] {
				raw = append(raw, block{key: t.key, kind: blockThought, thought: t, turnID: t.turnID})
			}
			delete(after, "turn:"+it.TurnID)
		}
		for _, t := range after[it.ID] {
			raw = append(raw, block{key: t.key, kind: blockThought, thought: t, turnID: t.turnID})
		}
		if it.TurnID == "" || last[it.TurnID] != i {
			continue
		}
		if t := s.Turn(it.TurnID); t != nil && (state.IsTerminalTurn(t.Status) || t.Status == state.TurnInterrupted) {
			raw = append(raw, block{key: "summary:" + t.ID, kind: blockSummary, turnID: t.ID, rev: max(t.Rev, turnRev[t.ID])})
		}
		for _, t := range after["turn:"+it.TurnID] {
			// The turn's prompt is not in the list: at its end.
			raw = append(raw, block{key: t.key, kind: blockThought, thought: t, turnID: t.turnID})
		}
		delete(after, "turn:"+it.TurnID)
		if active != nil && active.ID == it.TurnID {
			pendingStream, streamed = true, true
		}
	}
	if end && to > from && !streamed && maxLast < to {
		// The end: what follows (the live stream of a turn with no item
		// yet, new items) starts a segment.
		cuts = append(cuts, cut{to, len(raw)})
	}
	if end {
		flushStream()
		if active != nil && !streamed {
			for _, t := range after["turn:"+active.ID] {
				raw = append(raw, block{key: t.key, kind: blockThought, thought: t, turnID: t.turnID})
			}
			raw = append(raw, block{key: "stream:" + active.ID, kind: blockStream, turnID: active.ID})
		}
	}
	if m.chat {
		// The chat view's filter, with the cuts moved to the blocks kept.
		keep := chatKeep(raw)
		pos := make([]int, len(raw)+1) // blocks kept before raw[i]
		kept := raw[:0:0]
		for i := range raw {
			pos[i] = len(kept)
			if keep[i] {
				kept = append(kept, raw[i])
			}
		}
		pos[len(raw)] = len(kept)
		for k := range cuts {
			cuts[k].fi = pos[cuts[k].fi]
		}
		raw = kept
	}
	// Group each segment alone: a group never joins two turns, so this is
	// the grouping of the whole when the blocks on both sides of every cut
	// are of different turns; a cut where they are not is no segment.
	out := make([]block, 0, len(raw))
	cps := make([]checkpoint, 0, len(cuts))
	for k := 0; k < len(cuts); {
		start := cuts[k].fi
		j := k + 1
		for j < len(cuts) && !safeCut(raw, cuts[j].fi) {
			j++
		}
		stop := len(raw)
		if j < len(cuts) {
			stop = cuts[j].fi
		}
		blk := len(out)
		cps = append(cps, checkpoint{item: cuts[k].item, blk: blk})
		out = append(out, m.groupBlocks(raw[start:stop])...)
		k = j
	}
	return out, cps
}

// safeCut reports whether a cut before raw[i] leaves blocks of different
// turns on its two sides.
func safeCut(raw []block, i int) bool {
	return i == 0 || i >= len(raw) || raw[i-1].turnID != raw[i].turnID
}
