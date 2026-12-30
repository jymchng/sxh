package transcript

import (
	"encoding/json"
	"slices"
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
	}
	m.finish(0, true)
}

// rebuildKeepingAnchor rebuilds the block list and keeps a scrolled
// view on the rows it showed (PERF-HIST-05): older items put in front
// add blocks above the anchor, which is found again by its key, or,
// when its block took in members from the page (a group whose first
// member is now older: its key changed), by an item of it, keeping the
// distance from the block's last row.
func (m *Model) rebuildKeepingAnchor() {
	if m.follow || !m.built || len(m.blocks) == 0 || m.h <= 0 {
		m.rebuild()
		return
	}
	p := m.anchorPos()
	old := &m.blocks[p.i]
	key, ids := old.key, blockItemIDs(old)
	fromEnd := m.slot(p.i) - p.off
	m.rebuild()
	if _, ok := m.index[key]; ok {
		m.anchorKey = key
		m.anchorIdx = m.index[key]
		return
	}
	for i := range m.blocks {
		for _, id := range blockItemIDs(&m.blocks[i]) {
			if slicesContain(ids, id) {
				m.setAnchor(pos{i, max(m.slot(i)-fromEnd, 0)})
				return
			}
		}
	}
}

// blockItemIDs lists the items a block draws.
func blockItemIDs(b *block) []string {
	switch {
	case b.item != nil:
		return []string{b.item.ID}
	case len(b.members) > 0:
		var ids []string
		for i := range b.members {
			ids = append(ids, blockItemIDs(&b.members[i])...)
		}
		return ids
	case len(b.focus) > 0:
		ids := make([]string, 0, len(b.focus))
		for _, it := range b.focus {
			ids = append(ids, it.ID)
		}
		return ids
	}
	return nil
}

func slicesContain(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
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
	if !ok {
		// The journal started over (a Load, a rewind, older items put
		// in front): what is on screen stays where it is.
		m.rebuildKeepingAnchor()
		return
	}
	if m.lead || len(m.cps) == 0 {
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
	// The turns of the tail are derived again: their first items too.
	prev := "\x00"
	for i := c.item; i < len(items); i++ {
		if tid := items[i].TurnID; tid != prev {
			prev = tid
			if f, ok := m.turnFirst[tid]; ok && f >= c.item {
				delete(m.turnFirst, tid)
			}
		}
	}
	blocks, cps := m.derive(items, c.item, active, nil)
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
	tid, ended := "\x00", false
	for i := from; i < len(m.all); i++ {
		b := &m.all[i]
		m.index[b.key] = i
		if b.kind != blockItem && b.kind != blockGroup {
			continue
		}
		if b.turnID != tid {
			tid, ended = b.turnID, m.turnEnded(b.turnID)
		}
		b.settled = ended
		if !ended {
			m.open = append(m.open, i)
		}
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

// isOpen reports an item or group block whose turn has not ended
// (HintDeadline looks only at them).
// It also sets the block's settled flag (PERF-TUI-13): the opposite,
// for an item or group block.
func (m *Model) isOpen(b *block) bool {
	if b.kind != blockItem && b.kind != blockGroup {
		return false
	}
	b.settled = m.turnEnded(b.turnID)
	return !b.settled
}

// view sets the visible block list: m.all, or the focus view's blocks.
func (m *Model) view() {
	blocks := m.all
	switch {
	case m.focus:
		blocks = m.focusBlocks(m.all)
	case m.detailed:
		blocks = summariesInPlace(m.all)
	}
	moved := m.focus || len(blocks) > 0 && &blocks[0] != &m.all[0]
	m.blocks = blocks
	if moved {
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

// summariesInPlace is all with the summary of each automatic compaction
// that kept messages before the first of them, where Claude Code draws it
// (2.1.358, live, probes dt2, dt3 and rf9 of 2026-12-30); the item is
// stored after them. Only the detailed view draws summaries. Without one
// to move it is all itself.
func summariesInPlace(all []block) []block {
	out := all
	var cuts []groupCut
	for i := range all {
		it := all[i].item
		if all[i].kind != blockItem || it == nil || it.Type != itemCompaction {
			continue
		}
		var c state.CompactionContent
		if json.Unmarshal(it.Content, &c) != nil || !c.Automatic || !c.Kept || c.ThroughSeq <= 0 {
			continue
		}
		// Earlier moves keep what stands from i on where it is.
		at, split, cut := i, 0, 0
		for j := i - 1; j >= 0; j-- {
			first := firstItem(&out[j])
			if first == nil || first.Seq <= 0 {
				continue // a turn's closing row, a local notice
			}
			if first.Seq <= c.ThroughSeq || first.Type == itemCompaction {
				split, cut = j, keptMember(&out[j], c.ThroughSeq)
				break
			}
			at = j
		}
		if at == i && cut == 0 {
			continue
		}
		if &out[0] == &all[0] {
			out = append([]block(nil), all...)
		}
		b := out[i]
		copy(out[at+1:i+1], out[at:i])
		out[at] = b
		if cut > 0 {
			cuts = append(cuts, groupCut{split, cut})
		}
	}
	// A group with calls on both sides of a summary is drawn as two: the
	// summary stands right behind it.
	for k := len(cuts) - 1; k >= 0; k-- {
		at := cuts[k].at
		g, rest := out[at], out[at]
		g.members, rest.members = g.members[:cuts[k].n:cuts[k].n], g.members[cuts[k].n:]
		rest.key = "kept:" + rest.members[0].key
		out[at] = g
		out = slices.Insert(out, at+2, rest)
	}
	return out
}

// groupCut is where a group is cut in two: the block and how many
// members stay before the summary.
type groupCut struct{ at, n int }

// keptMember is the number of a group's members that come before the
// messages a compaction kept (0: none follow them).
func keptMember(b *block, through int64) int {
	for i := range b.members {
		if it := firstItem(&b.members[i]); i > 0 && it != nil && it.Seq > through {
			return i
		}
	}
	return 0
}

// itemCompaction is the item type of a compaction summary.
const itemCompaction = "compaction"

// firstItem is the first item a block draws.
func firstItem(b *block) *state.Item {
	switch {
	case b.item != nil:
		return b.item
	case len(b.members) > 0:
		return firstItem(&b.members[0])
	case len(b.focus) > 0:
		return b.focus[0]
	}
	return nil
}

// derive returns the blocks of items[from:], with the live stream at the
// end, and the segments they start (blk relative to the blocks).
func (m *Model) derive(items []*state.Item, from int, active *state.Turn, lead []block) ([]block, []checkpoint) {
	return m.deriveRange(items, from, len(items), active, lead)
}

// turnInfo is what deriveRange knows of a turn of its range: its last
// item, its newest item revision and whether it has a durable reasoning
// item.
type turnInfo struct {
	last      int
	rev       int64
	n         int // items
	persisted bool
}

// turnInfos indexes the turns of a range; a turn's items are almost
// always consecutive, so the map is read once per run of a turn.
type turnInfos struct {
	idx  map[string]int
	list []turnInfo
	tid  string // the turn of the last lookup
	i    int
}

func (t *turnInfos) reset() {
	if t.idx == nil {
		t.idx = map[string]int{}
	}
	clear(t.idx)
	t.list = t.list[:0]
	t.tid, t.i = "", -1
}

// get returns the turn's record, adding it (new reports that).
func (t *turnInfos) get(tid string) (ti *turnInfo, added bool) {
	if t.i >= 0 && t.tid == tid {
		return &t.list[t.i], false
	}
	i, ok := t.idx[tid]
	if !ok {
		i = len(t.list)
		t.list = append(t.list, turnInfo{last: -1})
		t.idx[tid] = i
	}
	t.tid, t.i = tid, i
	return &t.list[i], !ok
}

// deriveRange returns the blocks of items[from:to] and the segments they
// start, and records the first item of each turn that has none yet.
// With to == len(items) the live stream of the running turn comes at the
// end (active: the running turn); lead blocks come first.
func (m *Model) deriveRange(items []*state.Item, from, to int, active *state.Turn, lead []block) ([]block, []checkpoint) {
	s := m.s
	m.derived += to - from
	end := to == len(items)
	if !end {
		active = nil
	}
	infos := &m.infos
	infos.reset()
	for i := from; i < to; i++ {
		it := items[i]
		ti, added := infos.get(it.TurnID)
		if added && it.TurnID != "" {
			if _, ok := m.turnFirst[it.TurnID]; !ok {
				m.turnFirst[it.TurnID] = i
			}
		}
		if it.TurnID != "" {
			ti.last = i
		}
		ti.rev = max(ti.rev, it.Rev)
		ti.n++
		if it.Type == state.ItemReasoning {
			ti.persisted = true
		}
	}
	// Observed reasoning is placed after the item it followed, unless the
	// daemon persisted reasoning for that turn (the durable record
	// replaces what was streamed). A segment is anchored to an item of
	// its own turn or to the turn ("turn:<id>"), so only the turns of the
	// range (and the running one) place any here.
	var after map[string][]*thought
	addThoughts := func(tid string) {
		list := m.thoughts[tid]
		if len(list) == 0 {
			return
		}
		if i, ok := infos.idx[tid]; ok && infos.list[i].persisted {
			return
		}
		if after == nil {
			after = map[string][]*thought{}
		}
		for _, t := range list {
			after[t.afterID] = append(after[t.afterID], t)
		}
	}
	if len(m.thoughts) > 0 {
		for tid := range infos.idx {
			if tid != "" {
				addThoughts(tid)
			}
		}
		if active != nil {
			if _, ok := infos.idx[active.ID]; !ok {
				addThoughts(active.ID)
			}
		}
	}
	raw := m.raw[:0]
	raw = append(raw, lead...)
	type cut struct{ item, fi int }
	cuts := append(m.cuts[:0], cut{from, 0})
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
	thoughts := func(key string) {
		for _, t := range after[key] {
			raw = append(raw, block{key: t.key, kind: blockThought, thought: t, turnID: t.turnID})
		}
		delete(after, key)
	}
	maxLast := -1
	for i := from; i < to; i++ {
		it := items[i]
		tid := it.TurnID
		if tid != "" {
			flushStream()
		}
		if i > from && maxLast < i && !streamed && tid != items[i-1].TurnID {
			// No turn spans this cut and the running turn has not begun:
			// a segment starts here.
			cuts = append(cuts, cut{i, len(raw)})
		}
		ti, _ := infos.get(tid)
		if tid != "" {
			maxLast = max(maxLast, ti.last)
		}
		if m.ownBlock(it) && !hiddenToolCall(m.s, it, m.detailed) {
			b := block{key: it.ID, kind: blockItem, item: it, turnID: tid}
			if tid != "" {
				b.trev, b.tn = ti.rev, ti.n
			}
			raw = append(raw, b)
		}
		if after != nil {
			if tid != "" && it.Type == state.ItemUser {
				// Thoughts of a turn that had no item when they began
				// follow its prompt.
				thoughts("turn:" + tid)
			}
			for _, t := range after[it.ID] {
				raw = append(raw, block{key: t.key, kind: blockThought, thought: t, turnID: t.turnID})
			}
		}
		if tid == "" || ti.last != i {
			continue
		}
		if t := s.Turn(tid); t != nil && (state.IsTerminalTurn(t.Status) || t.Status == state.TurnInterrupted) {
			raw = append(raw, block{key: "summary:" + t.ID, kind: blockSummary, turnID: t.ID, rev: max(t.Rev, ti.rev), trev: ti.rev, tn: ti.n})
		}
		if after != nil {
			// The turn's prompt is not in the list: at its end.
			thoughts("turn:" + tid)
		}
		if active != nil && active.ID == tid {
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
			if after != nil {
				thoughts("turn:" + active.ID)
			}
			raw = append(raw, block{key: "stream:" + active.ID, kind: blockStream, turnID: active.ID})
		}
	}
	if m.chat {
		// The chat view's filter, with the cuts moved to the blocks kept.
		keep := chatKeep(raw)
		pos := make([]int, len(raw)+1) // blocks kept before raw[i]
		kept := raw[:0]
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
		cps = append(cps, checkpoint{item: cuts[k].item, blk: len(out)})
		out = m.groupInto(out, raw[start:stop])
		k = j
	}
	m.raw, m.cuts = raw[:0], cuts[:0]
	clear(raw) // drop the item pointers the scratch held
	return out, cps
}

// safeCut reports whether a cut before raw[i] leaves blocks of different
// turns on its two sides.
func safeCut(raw []block, i int) bool {
	return i == 0 || i >= len(raw) || raw[i-1].turnID != raw[i].turnID
}
