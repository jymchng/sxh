package transcript

import (
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The viewport is virtualised: the transcript is a list of blocks (the
// header, items, turn summaries, the live stream), each rendered on demand
// at the current width and cached until its revision changes. Only blocks
// that intersect the viewport (and those walked over while scrolling) are
// rendered. The scroll position is an anchor, a block key plus a line
// offset, so it survives resizes and blocks being added below.

type blockKind uint8

const (
	blockHeader blockKind = iota
	blockItem
	blockSummary
	blockStream
	blockThought // an observed reasoning segment (group.go)
	blockGroup   // consecutive reads/searches/reasoning (group.go)
	blockFocus   // the focus view's one-line tool summary (focus.go)
)

type block struct {
	key    string
	kind   blockKind
	item   *state.Item
	turnID string
	rev    int64 // summary: newest revision of the turn and its items
	// trev and tn are the newest revision and the number of the items
	// of the block's turn (in its range), so a row that reads the other
	// items of its turn (turnShowedInterrupt, lastStepOfTurn) is drawn
	// again when one is added, changed or removed: a new or touched item
	// raises trev (revisions only grow), a removed one lowers tn.
	trev int64
	tn   int
	// settled: an item or group block of a turn that ended, where
	// nothing can animate any more (no blink, elapsed time or background
	// hint; PERF-TUI-13). Set with the block list (finish, view), which
	// a turn's end derives again.
	settled bool
	thought *thought
	members []block // group members
	spawn   bool    // a group of Agent calls (the spawn block)
	focus   []*state.Item
}

// headerGap is the number of blank rows after the welcome header; other
// blocks are separated by one.
const headerGap = 2

type cacheKey struct {
	rev, rev2 int64
	w         int
	gen       uint64
	detailed  bool
	showAll   bool
	links     bool
	noSyntax  bool
	glyphs    string
	clock     anim.TimeFormat
	stamps    bool
	prose     int
	plain     bool
	motion    anim.Motion
	blinkOff  bool  // animating block in the off phase of its blink
	flash     bool  // finished tool in its completion flash
	sec       int64 // animating block's elapsed seconds
	hint      bool  // a running command's background hint is due
	header    Header
	hideDur   bool
	bgHint    string
	extra     string // summary block: background work the row names
	auto      int    // AutoRows generation
	chat      bool   // chat view layout
	day       int    // chat view: the day its time labels count from
	hl        uint64 // highlighted hunks that came in (hl.go)
	// trev, tn: the items of a stopped turn (block.trev, block.tn), for
	// the rows that read them.
	trev int64
	tn   int
	// sideways, wideGen, thumbs: Options.Sideways, the sideways scrolling
	// done and the thumbnails' generation.
	sideways bool
	wideGen  int
	thumbs   int
	res      int64 // tool call: its result's revision (0: none)
}

type cacheEntry struct {
	k     cacheKey
	lines []string
	wide  map[int]wideRow // the rows of wide tables and code blocks, by line
}

// pos is a line position: block index and line offset in its slot (the
// blank rows before the block, then its lines).
type pos struct{ i, off int }

func (a pos) before(b pos) bool { return a.i < b.i || (a.i == b.i && a.off < b.off) }

// Model is the transcript: block list, per-block render cache, viewport
// (anchor, follow) and the new-message counter for the scroll pill. It is
// used from the UI goroutine only (not safe for concurrent use).
type Model struct {
	blocks []block
	index  map[string]int
	cache  map[string]*cacheEntry
	// wideOffs: how far the wide tables and code blocks of each block are
	// scrolled sideways; wideGen counts the changes.
	wideOffs map[string][]int
	wideGen  int

	// The incremental block list (blocks.go, PERF-TUI-12): all is the
	// list before the focus view (blocks is all, or the focus view's
	// blocks), cps the segments it is derived in, turnFirst the first
	// item of each turn, jpos the session journal position read,
	// activeID the running turn at the last update; lead: observed
	// reasoning before every item (always rebuilt).
	all       []block
	cps       []checkpoint
	turnFirst map[string]int
	jpos      int64
	activeID  string
	lead      bool
	dirty     []int
	// scratch of deriveRange
	infos turnInfos
	raw   []block
	cuts  []struct{ item, fi int }

	follow bool
	// noGrowth: autoScrollEnabled false (Claude Code's followGrowth
	// off): new content does not scroll the view; it stays where it is
	// and the pill counts what arrived.
	noGrowth  bool
	anchorKey string
	anchorIdx int
	anchorOff int
	newMsgs   int

	s      *state.Session
	built  bool
	header Header
	focus  bool // focus view (rebuild shows only the current turn)
	chat   bool // chat view (rebuild shows the conversation only, chat.go)
	// detailed is the view the blocks were built for (calls of
	// ToolRenderer.BriefHidden tools only show in the detailed one).
	detailed bool
	w, h     int
	o        Options
	visible  []string // keys of the blocks drawn by the last View

	thoughts map[string][]*thought // observed reasoning segments by turn
	expanded map[string]bool       // blocks expanded by a click
	flashes  map[string]time.Time  // tool calls in their completion flash, by call id
	rows     []rowRef              // what each row of the last View shows
	search   searchState
	sel      selection
	kc       kcursor // keyboard cursor (KeyCursor*)

	renders int // block render calls (tests)
	// rebuilds counts full rebuilds and derived the items derived into
	// blocks (cost guards, PERF-TUI-12).
	rebuilds, derived int

	stream *streamCache // incremental render of the live stream (stream.go)

	memo viewMemo // per-View memo of block lines and gaps (PERF-TUI-03)
	// sfacts: session facts the cache keys read, kept from the journal
	// (facts.go, PERF-TUI-13).
	sfacts sessionFacts
	// open are the indexes of the item and group blocks whose turn had
	// not ended at the last rebuild (HintDeadline looks only at them).
	open []int
}

// turnEnded reports a known turn that ended (terminal or interrupted).
func (m *Model) turnEnded(id string) bool {
	if m.s == nil || id == "" {
		return false
	}
	t := m.s.Turn(id)
	return t != nil && (state.IsTerminalTurn(t.Status) || t.Status == state.TurnInterrupted)
}

// viewMemo remembers, for the duration of one View (or one search
// refresh), each block's lines and gap: a View asks for them two or
// three times per visible row (slotLine → gapBefore → lines → key), and
// a group block's key inspects every member. Nothing a key depends on
// changes inside one View, so each is computed once per block. Entries
// are valid when their stamp equals gen; gen moves at every begin, so
// nothing needs clearing.
type viewMemo struct {
	depth   int
	gen     uint32
	lineGen []uint32
	lines   [][]string
	gapGen  []uint32
	gaps    []int
}

// beginMemo starts a memo scope (scopes nest; the outermost one owns
// it). The returned func ends it.
func (m *Model) beginMemo() func() {
	if m.memo.depth == 0 {
		m.memo.gen++
		if m.memo.gen == 0 { // wrapped: stale stamps could match
			clear(m.memo.lineGen)
			clear(m.memo.gapGen)
			m.memo.gen = 1
		}
	}
	m.memo.depth++
	return func() { m.memo.depth-- }
}

// memoSize makes room for n blocks.
func (v *viewMemo) size(n int) {
	if len(v.lineGen) < n {
		v.lineGen = append(v.lineGen, make([]uint32, n-len(v.lineGen))...)
		v.lines = append(v.lines, make([][]string, n-len(v.lines))...)
		v.gapGen = append(v.gapGen, make([]uint32, n-len(v.gapGen))...)
		v.gaps = append(v.gaps, make([]int, n-len(v.gaps))...)
	}
}

// New returns an empty transcript that follows the bottom.
func New() *Model {
	return &Model{
		follow:    true,
		index:     map[string]int{},
		cache:     map[string]*cacheEntry{},
		turnFirst: map[string]int{},
		thoughts:  map[string][]*thought{},
		expanded:  map[string]bool{},
		flashes:   map[string]time.Time{},
		o:         Options{}.withDefaults(),
	}
}

// Sync rebuilds the block list after an Apply or Load. When the view is
// not following, new durable items are counted for the pill. A Reset
// (Load) drops every cached render.
func (m *Model) Sync(s *state.Session, ch state.Change) {
	if ch.Reset || ch.Prepended || s != m.s {
		// A page of older items may change what a loaded block reads
		// as the session's first (firstUserItem, firstBashEditDiff):
		// the renders are drawn again (only those on screen, lazily).
		clear(m.cache)
	}
	if m.noGrowth && m.follow && m.built && m.h > 0 && !ch.Reset && s == m.s &&
		(ch.NewItems > 0 || ch.Stream || len(ch.Items) > 0) {
		// Keep the view where it is: anchor at its current top.
		m.setAnchor(m.bottomTop())
		m.follow = false
	}
	if !m.follow && !ch.Reset && ch.NewItems > 0 {
		m.newMsgs += ch.NewItems
	}
	changed := s != m.s
	if changed {
		clear(m.thoughts)
	}
	m.s = s
	newThought := m.observeThinking(s)
	structural := ch.Reset || len(ch.Items) > 0 || ch.NewItems > 0 || ch.Turns || ch.Session || newThought
	switch {
	case changed || !m.built || ch.Reset:
		m.rebuild()
	case structural || s.JournalPos() != m.jpos:
		// Only what the journal names (PERF-TUI-11, -12).
		m.update(newThought)
	}
	if changed || structural {
		m.search.dirty = true
	} else if ch.Stream {
		// Only the live block moved (PERF-TUI-05).
		m.search.streamDirty = true
	}
}

// hiddenToolCall reports a call of a tool that draws nothing
// (ToolRenderer.Hidden, BriefHidden outside the detailed view); its
// result renders under it, so not either.
func hiddenToolCall(s *state.Session, it *state.Item, detailed bool) bool {
	if it.Type != state.ItemToolCall || it.Missing {
		return false
	}
	_, name, _ := toolCall(it)
	r, ok := toolRenderer(name)
	if !ok {
		return false
	}
	if r.BriefHidden && !detailed && r.BriefShow != nil && s != nil && r.BriefShow(s, it) {
		return false
	}
	if r.Hidden && s != nil && noSuchTool(inspectTool(s, it)) {
		// The session does not offer the tool: Claude Code draws the
		// error of such a call whatever the tool (2.1.358, live:
		// EndConversation without its flag, two "⎿  Error: No such tool
		// available: EndConversation. …" rows).
		return false
	}
	if r.Hidden && s != nil && invalidParams(inspectTool(s, it)) {
		// Nor is a call whose input the tool refused silent: Claude
		// Code draws "⎿  Invalid tool parameters" (2.1.358, live, parity
		// run oddcli2/chapters-tui: MarkChapter without its title).
		return false
	}
	return r.Hidden || r.BriefHidden && !detailed
}

// ownBlock reports whether an item gets its own block: everything except
// a tool result whose call is known (it renders under the call).
func (m *Model) ownBlock(it *state.Item) bool {
	if it.Type != state.ItemToolResult || it.Missing {
		return true
	}
	cid := m.callID(it)
	return cid == "" || m.s.ToolCallItem(cid) == nil
}

// callID returns the call id of a tool call or result (a field of its
// decoded record).
func (m *Model) callID(it *state.Item) string {
	switch it.Type {
	case state.ItemToolCall:
		return it.CallInfo().CallID
	case state.ItemToolResult:
		return it.ResultInfo().CallID
	}
	return ""
}

// View renders exactly h lines of at most w cells. Following, the content
// is bottom-aligned (top-aligned with blank rows below when shorter than
// h). Scrolled up, the last row carries the pill.
func (m *Model) View(s *state.Session, w, h int, o Options) []string {
	o = o.withDefaults()
	if h <= 0 {
		return []string{}
	}
	w = max(w, 1)
	if s != m.s {
		clear(m.cache)
	}
	chat := o.Chat && !o.Detailed
	if s != m.s || !m.built || o.Header != m.header || o.Focus != m.focus || chat != m.chat || o.Detailed != m.detailed {
		if s != m.s {
			clear(m.thoughts)
		}
		m.s, m.header, m.focus, m.chat, m.detailed = s, o.Header, o.Focus, chat, o.Detailed
		m.rebuild()
	}
	if w != m.w || o.Detailed != m.o.Detailed || o.ShowAll != m.o.ShowAll {
		m.search.dirty = true
	}
	m.w, m.h, m.o = w, h, o
	defer m.beginMemo()()
	m.visible = m.visible[:0]
	var refs []rowRef
	if !m.follow {
		refs = m.refsFrom(m.anchorPos())
	}
	bottom := m.follow || len(refs) < h
	if bottom {
		// Following, or the anchor is within the last h lines: show the
		// bottom so the viewport stays full (the anchor itself is kept).
		m.visible = m.visible[:0]
		refs = m.bottomRefs()
	}
	for len(refs) < h {
		refs = append(refs, rowRef{i: -1})
	}
	m.rows = refs
	rows := make([]string, h)
	for r, ref := range refs {
		if ref.i >= 0 {
			rows[r] = m.slotLine(ref.i, ref.off)
		}
	}
	if bottom && h >= 2 && len(refs) > 1 && refs[0].i >= 0 && refs[1].i != refs[0].i {
		// Claude Code 2.1.341 (live, captures cc-2.1.341/small): a
		// message cut by the top edge down to its last line, the blank
		// row above it gone, leaves that row empty.
		// The auto mode notice ends the header block but is a message of
		// its own there.
		i, off := refs[0].i, refs[0].off
		own := m.gapBefore(i) > 0 || m.blocks[i].kind == blockHeader && m.header.AutoModeNotice
		if own && off >= m.gapBefore(i) && off == m.slot(i)-1 && off > 0 {
			rows[0] = ""
		}
	}
	// Every row is a cached block line, which render fitted to w when it
	// drew it (renderStream fits its own), or a blank gap: measuring each
	// row again on every frame cost a third of a View (PERF-TUI-03).
	m.overlay(rows)
	if !m.follow {
		m.stickyHeader(rows)
		if !m.o.NoJumpPill || m.newMsgs > 0 {
			rows[h-1] = m.pill(rows[h-1])
			m.rows[h-1].pill = true
		}
	}
	return rows
}

// ---- blocks and slots ----

// lines returns a block's rendered lines (cached).
func (m *Model) lines(i int) []string {
	memo := m.memo.depth > 0
	if memo {
		m.memo.size(len(m.blocks))
		if m.memo.lineGen[i] == m.memo.gen {
			return m.memo.lines[i]
		}
	}
	b := &m.blocks[i]
	k := m.key(b)
	ls := m.renderCached(b, k)
	if memo {
		m.memo.lineGen[i], m.memo.lines[i] = m.memo.gen, ls
	}
	return ls
}

// renderCached returns a block's cached lines for key k, rendering them
// on a miss.
func (m *Model) renderCached(b *block, k cacheKey) []string {
	if e := m.cache[b.key]; e != nil && e.k == k {
		return e.lines
	}
	ls, sites := m.render(b)
	m.cache[b.key] = &cacheEntry{k: k, wide: sites.takeWide(ls), lines: ls}
	return ls
}

func (m *Model) render(b *block) ([]string, *wideSites) {
	m.renders++
	c := RenderCtx{S: m.s, W: m.w, O: m.o}
	c.O.Detailed = c.O.Detailed || m.expanded[b.key]
	if m.o.Sideways {
		c.wide = &wideSites{offs: m.wideOffs[b.key], mark: b.kind != blockStream}
	}
	c.flash = b.kind == blockItem && m.flashing(b.item)
	var ls []string
	switch b.kind {
	case blockHeader:
		ls = renderHeader(m.header, c)
	case blockItem:
		ls = renderItem(b.item, c)
	case blockSummary:
		if t := m.s.Turn(b.turnID); t != nil {
			ls = append(renderSummary(t, m.s, c), summaryExtraRows(t, m.s, c)...)
			// Goal evaluation rows come first, a blank row apart (BG-31).
			if lead := leadsFor(t, c); len(lead) > 0 {
				if len(ls) > 0 {
					lead = append(lead, "")
				}
				ls = append(lead, ls...)
			}
		}
	case blockStream:
		// fitLines built every row (one line, at most m.w cells) and the
		// closed part is cached: re-measuring it on every delta would
		// make streaming quadratic again (TestRenderersRespectWidth).
		return m.renderStream(m.s.Stream(b.turnID), c), nil
	case blockThought:
		ls = renderThought(b.thought, c)
	case blockGroup:
		ls = m.renderGroup(b, c)
	case blockFocus:
		ls = m.renderFocus(b, c)
	}
	// Custom renderers might return embedded newlines or long lines.
	var out []string
	for _, l := range ls {
		out = append(out, strings.Split(l, "\n")...)
	}
	return fitStrings(out, m.w), c.wide
}

// key is a block's cache key under the current width and options.
func (m *Model) key(b *block) cacheKey {
	o := m.o
	k := cacheKey{
		w: m.w, gen: o.Theme.Gen(), detailed: o.Detailed || m.expanded[b.key], glyphs: o.Glyphs.Name,
		clock: o.Clock, stamps: o.Timestamps, prose: o.MaxProseWidth, plain: o.PlainVerbs, motion: o.Motion,
		showAll: o.ShowAll, links: o.Hyperlinks, noSyntax: o.NoSyntax,
		hideDur: o.HideTurnDuration, bgHint: o.BackgroundHint, auto: o.Auto.Gen(),
		chat: m.chat, sideways: o.Sideways, thumbs: o.Thumbs.Gen(),
	}
	if len(m.wideOffs[b.key]) > 0 {
		k.wideGen = m.wideGen
	}
	if m.chat {
		k.day = o.Now.YearDay() + 400*o.Now.Year()
	}
	switch b.kind {
	case blockHeader:
		k.header = m.header
		k.hl = modsGen.Load()
	case blockItem:
		k.rev = b.item.Rev
		k.hl = hlGen.Load()
		if b.item.Type == state.ItemUserShell {
			// Only the latest "!" output shows whole (app/shell.go): an
			// older one is drawn again once a newer one arrives.
			k.extra = m.facts().shell
		}
		if t := m.s.Turn(b.item.TurnID); t != nil {
			k.rev2 = t.Rev
			k.trev, k.tn = stoppedTurnKey(b, t)
		}
		if b.item.Type == state.ItemToolCall {
			// The row draws its result: a result that comes touches the
			// call, but one that goes (a rewind) does not.
			if res := m.s.ToolResult(m.callID(b.item)); res != nil {
				k.res = res.Rev
			}
			// A SendUserMessage call shows once its result arrives.
			if cid, n, _ := toolCall(b.item); n == BriefTool {
				if res := m.s.ToolResult(cid); res != nil {
					k.extra = "sent:" + itoa(int(res.Rev))
				}
			}
		}
		k.flash = m.flashing(b.item)
		if b.settled {
			break // nothing of an ended turn animates
		}
		if blinks, ticks, start := m.animation(b.item); blinks || ticks {
			e := o.Now.Sub(start)
			if blinks {
				k.blinkOff = !anim.BlinkOn(e, o.Motion)
			}
			if ticks {
				k.sec = int64(e / time.Second)
			}
		}
	case blockSummary:
		k.rev = b.rev
		// The row of a stopped turn shows when no call of the turn
		// showed the interruption (turnShowedInterrupt): an item removed
		// changes that too.
		k.tn = b.tn
		if t := m.s.Turn(b.turnID); t != nil {
			k.rev2 = t.Rev
			// The row names the background work still running and
			// yields to "Waiting for N background agents" (REND-13).
			if isLastTurn(m.s, t) {
				still := ""
				if !m.userRecordAfter(t) {
					still = stillRunning(m.s, t)
				}
				k.extra = still + "/" + itoa(m.s.Agents().RunningBackground())
				if goalContinues(m.s, t) {
					k.extra += "/goal" // the summary row is hidden (BG-31)
				}
			}
		}
	case blockStream:
		k.rev = -1
		if st := m.s.Stream(b.turnID); st != nil {
			k.rev = st.Rev
		}
	case blockThought, blockGroup, blockFocus:
		k.rev = m.blockRev(b)
		if t := m.s.Turn(b.turnID); t != nil {
			k.rev2 = t.Rev
			k.trev, k.tn = stoppedTurnKey(b, t)
		}
		k.flash = m.groupFlashing(b)
		if b.settled {
			break // nothing of an ended turn animates
		}
		if at := m.hintAt(b, o); !at.IsZero() && !o.Now.Before(at) {
			k.hint = true
		}
		if live, start := m.groupAnimating(b, o); live {
			e := o.Now.Sub(start)
			k.blinkOff = !anim.BlinkOn(e, o.Motion)
			k.sec = int64(e / time.Second)
		}
	}
	return k
}

// stoppedTurnKey is the part of a block's cache key that follows the
// other items of its turn, for a cancelled or interrupted turn: there a
// tool row reads them (a denial stops the turn only when the model did
// not go on after the call, lastStepOfTurn; the turn's own Interrupted
// row shows only when no call showed it, turnShowedInterrupt). Other
// turns' rows do not, and are not drawn again for every new item.
func stoppedTurnKey(b *block, t *state.Turn) (int64, int) {
	if !turnStopped(t) {
		return 0, 0
	}
	return b.trev, b.tn
}

// blockRev sums the revisions a composite block depends on (revisions
// only grow, so any change changes the sum).
func (m *Model) blockRev(b *block) int64 {
	switch b.kind {
	case blockThought:
		return b.thought.rev
	case blockFocus:
		var r int64
		for _, it := range b.focus {
			r += it.Rev
		}
		return r
	}
	var r int64
	for i := range b.members {
		mb := &b.members[i]
		switch mb.kind {
		case blockThought:
			r += mb.thought.rev
		case blockItem:
			r += mb.item.Rev
			if cid := m.callID(mb.item); cid != "" {
				if res := m.s.ToolResult(cid); res != nil {
					r += res.Rev
				}
			}
		}
	}
	return r
}

// animation reports whether a tool call item blinks (full motion only) or
// shows a live elapsed time, and when it started.
func (m *Model) animation(it *state.Item) (blinks, ticks bool, start time.Time) {
	if it.Type != state.ItemToolCall || it.Missing {
		return false, false, time.Time{}
	}
	cid := m.callID(it)
	if cid != "" && m.s.ToolResult(cid) != nil {
		return false, false, time.Time{}
	}
	v := inspectTool(m.s, it)
	return v.blinks() && m.o.Motion == anim.MotionFull, v.ticks(), v.started()
}

// Flash starts the completion flash of a tool call that just ended
// (REND-18, an sxh addition), at the local time at. The app calls it for
// live end events only, so nothing flashes while history replays.
func (m *Model) Flash(callID string, at time.Time) {
	if callID == "" {
		return
	}
	for id, t := range m.flashes { // drop the flashes that are over
		if at.Sub(t) >= anim.FlashDuration {
			delete(m.flashes, id)
		}
	}
	m.flashes[callID] = at
}

// flashing reports whether a tool call's bullet is in its completion
// flash: it runs for every visible block on every frame, so it is a map
// lookup.
func (m *Model) flashing(it *state.Item) bool {
	if it.Type != state.ItemToolCall || it.Missing || len(m.flashes) == 0 {
		return false
	}
	at, ok := m.flashes[m.callID(it)]
	return ok && anim.Flashing(m.o.Now.Sub(at), m.o.Motion)
}

// groupFlashing reports whether a member of a group is in its completion
// flash (the group's bullet flashes for it).
func (m *Model) groupFlashing(b *block) bool {
	if b.kind != blockGroup || len(m.flashes) == 0 {
		return false
	}
	for i := range b.members {
		if mb := &b.members[i]; mb.kind == blockItem && m.flashing(mb.item) {
			return true
		}
	}
	return false
}

// gapBefore is the number of blank rows before block i: none for the
// first non-empty block, two after the header, else one. A hook-ran
// row, an API error's summary and an attached "⎿" row (LevelAttached)
// hang under the block before them.
func (m *Model) gapBefore(i int) int {
	if m.memo.depth > 0 {
		m.memo.size(len(m.blocks))
		if m.memo.gapGen[i] == m.memo.gen {
			return m.memo.gaps[i]
		}
		g := m.gapBeforeOf(i)
		m.memo.gapGen[i], m.memo.gaps[i] = m.memo.gen, g
		return g
	}
	return m.gapBeforeOf(i)
}

func (m *Model) gapBeforeOf(i int) int {
	if len(m.lines(i)) == 0 {
		return 0
	}
	if m.apiErrorSummary(i) || (m.blocks[i].kind == blockItem && (hookRanRow(m.blocks[i].item) || attachedRow(m.blocks[i].item) || commandOutputRow(m.blocks[i].item) || bareCall(m.blocks[i].item, m.lines(i)))) {
		return 0
	}
	if b := &m.blocks[i]; b.kind == blockGroup && len(b.members) == 1 && b.members[0].kind == blockItem && bareCall(b.members[0].item, m.lines(i)) {
		// A search or read the session has no tool for, alone in its
		// group (the detailed view): its error hangs under the prompt
		// too (Claude Code 2.1.358, live: Grep, ctrl+o).
		return 0
	}
	for j := i - 1; j >= 0; j-- {
		if len(m.lines(j)) > 0 {
			if m.blocks[j].kind == blockHeader {
				if m.header.AutoModeNotice {
					return 1 // Claude Code: one blank row after its notice
				}
				return headerGap
			}
			return 1
		}
	}
	return 0
}

// apiErrorSummary reports the summary block of a turn an API error
// ended: Claude Code 2.1.339 hangs the error under the prompt
// ("❯ …" / "  ⎿  Credit balance too low · …"), without a blank row.
func (m *Model) apiErrorSummary(i int) bool {
	b := &m.blocks[i]
	if b.kind != blockSummary || m.s == nil {
		return false
	}
	t := m.s.Turn(b.turnID)
	return t != nil && t.Status == state.TurnFailed && strings.TrimSpace(t.ErrorMessage) != "" && !conversationEnded(t)
}

// slot is the height of block i including the blank rows before it.
func (m *Model) slot(i int) int {
	n := len(m.lines(i))
	if n == 0 {
		return 0
	}
	return m.gapBefore(i) + n
}

func (m *Model) slotLine(i, off int) string {
	g := m.gapBefore(i)
	if off < g {
		return ""
	}
	return m.lines(i)[off-g]
}

// ---- viewport ----

// rowRef says what a viewport row shows: slot line off of block i (i < 0
// for a blank filler row). pill and sticky mark the overlays.
type rowRef struct {
	i, off       int
	pill, sticky bool
}

// bottomRefs collects the last h lines (fewer when the content is short).
func (m *Model) bottomRefs() []rowRef {
	var rev []rowRef
	for i := len(m.blocks) - 1; i >= 0 && len(rev) < m.h; i-- {
		n := m.slot(i)
		if n == 0 {
			continue
		}
		m.visible = append(m.visible, m.blocks[i].key)
		for off := n - 1; off >= 0 && len(rev) < m.h; off-- {
			rev = append(rev, rowRef{i: i, off: off})
		}
	}
	for a, b := 0, len(rev)-1; a < b; a, b = a+1, b-1 {
		rev[a], rev[b] = rev[b], rev[a]
	}
	return rev
}

// refsFrom collects up to h lines starting at p.
func (m *Model) refsFrom(p pos) []rowRef {
	var rows []rowRef
	for i := p.i; i < len(m.blocks) && len(rows) < m.h; i++ {
		n := m.slot(i)
		off := 0
		if i == p.i {
			off = p.off
		}
		if off >= n {
			continue
		}
		m.visible = append(m.visible, m.blocks[i].key)
		for ; off < n && len(rows) < m.h; off++ {
			rows = append(rows, rowRef{i: i, off: off})
		}
	}
	return rows
}

// bottomTop is the top line of the bottom-aligned view ({0,0} when the
// content fits).
func (m *Model) bottomTop() pos {
	need := m.h
	for i := len(m.blocks) - 1; i >= 0; i-- {
		n := m.slot(i)
		if n >= need {
			return pos{i, n - need}
		}
		need -= n
	}
	return pos{}
}

// anchorPos resolves the anchor; a vanished block falls back to the block
// now at its index, a shrunk block to its last line.
func (m *Model) anchorPos() pos {
	if len(m.blocks) == 0 {
		return pos{}
	}
	i, ok := m.index[m.anchorKey]
	off := m.anchorOff
	if !ok {
		i = min(max(m.anchorIdx, 0), len(m.blocks)-1)
		off = 0
	}
	if n := m.slot(i); off >= n {
		off = max(n-1, 0)
	}
	return pos{i, off}
}

// top is the first visible line when scrolled up: the anchor, clamped so
// the viewport stays full when the anchor is near the end.
func (m *Model) top() pos {
	p := m.anchorPos()
	if bt := m.bottomTop(); bt.before(p) {
		return bt
	}
	return p
}

func (m *Model) setAnchor(p pos) {
	m.anchorIdx, m.anchorOff, m.anchorKey = p.i, p.off, ""
	if p.i >= 0 && p.i < len(m.blocks) {
		m.anchorKey = m.blocks[p.i].key
	}
}

// move moves p by n lines (n < 0 up); past the end gives {len, 0}.
func (m *Model) move(p pos, n int) pos {
	i, off := p.i, p.off+n
	if n >= 0 {
		for i < len(m.blocks) {
			s := m.slot(i)
			if off < s {
				return pos{i, off}
			}
			off -= s
			i++
		}
		return pos{len(m.blocks), 0}
	}
	for off < 0 {
		i--
		if i < 0 {
			return pos{}
		}
		off += m.slot(i)
	}
	return pos{i, off}
}

// ScrollBy scrolls n lines (n > 0 down). Reaching the bottom re-enables
// follow; any upward scroll disables it (a transcript that fits the
// viewport has nothing to scroll and keeps following).
func (m *Model) ScrollBy(n int) {
	if n == 0 || m.s == nil || m.h <= 0 {
		return
	}
	bt := m.bottomTop()
	var p pos
	switch {
	case m.follow && n > 0:
		return
	case m.follow:
		if bt == (pos{}) {
			return
		}
		p = bt
	default:
		p = m.top()
	}
	np := m.move(p, n)
	if n > 0 && !np.before(bt) {
		m.Bottom()
		return
	}
	m.follow = false
	m.setAnchor(np)
}

// PageUp scrolls up half of the last viewport height.
func (m *Model) PageUp() { m.ScrollBy(-max(m.h/2, 1)) }

// PageDown scrolls down half of the last viewport height.
func (m *Model) PageDown() { m.ScrollBy(max(m.h/2, 1)) }

// Top scrolls to the first line.
func (m *Model) Top() {
	if m.s != nil && m.h > 0 && m.bottomTop() == (pos{}) {
		return // everything fits
	}
	m.follow = false
	m.setAnchor(pos{})
}

// Bottom re-enables follow and clears the new-message count.
func (m *Model) Bottom() {
	m.follow = true
	m.newMsgs = 0
}

// SetAutoScroll is autoScrollEnabled: off, new content leaves the view
// where it is.
func (m *Model) SetAutoScroll(on bool) { m.noGrowth = !on }

// AtTop reports whether the first line is in view (nothing to scroll
// up to).
func (m *Model) AtTop() bool {
	if m.s == nil || m.h <= 0 {
		return true
	}
	if m.follow {
		return m.bottomTop() == (pos{})
	}
	return m.top() == (pos{})
}

// Following reports whether the view sticks to the bottom.
func (m *Model) Following() bool { return m.follow }

// NewMessages is the number of durable items that arrived while scrolled up.
func (m *Model) NewMessages() int { return m.newMsgs }

// Animating reports whether a block drawn by the last View animates: a
// pending or running tool bullet blinking (full motion), or a running
// tool's elapsed time.
func (m *Model) Animating(s *state.Session, o Options) bool {
	if s == nil || s != m.s {
		return false
	}
	saved := m.o
	m.o = o.withDefaults()
	defer func() { m.o = saved }()
	for _, k := range m.visible {
		i, ok := m.index[k]
		if !ok {
			continue
		}
		b := &m.blocks[i]
		switch b.kind {
		case blockItem:
			if blinks, ticks, _ := m.animation(b.item); blinks || ticks || m.flashing(b.item) {
				return true
			}
		case blockThought, blockGroup:
			if live, _ := m.groupAnimating(b, o); live || m.groupFlashing(b) {
				return true
			}
		}
	}
	return false
}

// HintDeadline is the next moment a running command's background hint
// (BackgroundHintAfter) appears, zero when none is due. The hint is
// information rather than animation, so it appears with motion off too,
// where nothing else repaints a running group.
//
// It looks at every block, not only those of the last View: the app
// arms its frames in Update, before the View that follows, so a command
// that started in the last batch before a quiet wait is not on the drawn
// screen yet, and nothing else would ask for its frame. A frame for a
// command scrolled out of view costs one repaint.
func (m *Model) HintDeadline(s *state.Session, o Options) time.Time {
	if s == nil || s != m.s || o.BackgroundHint == "" {
		return time.Time{}
	}
	// Only the blocks of turns that had not ended at the last rebuild:
	// a call of an ended turn never runs (inspectTool), and a turn that
	// ends rebuilds the list. This keeps the per-message cost to the
	// running turn, not the session (PERF-GUARD-01).
	var next time.Time
	for _, i := range m.open {
		if at := m.hintAt(&m.blocks[i], o); at.After(o.Now) && (next.IsZero() || at.Before(next)) {
			next = at
		}
	}
	return next
}

// hintAt is when the background hint of the block's latest running
// command shows (zero with no running command).
func (m *Model) hintAt(b *block, o Options) time.Time {
	if o.BackgroundHint == "" {
		return time.Time{}
	}
	var at time.Time
	visit := func(it *state.Item) {
		if it == nil || it.Type != state.ItemToolCall || it.Missing {
			return
		}
		// Cheap first: only a started, unfinished call can tick.
		if ts := m.s.Tool(m.callID(it)); ts == nil || ts.StartedAt.IsZero() || !ts.EndedAt.IsZero() {
			return
		}
		if v := inspectTool(m.s, it); v.name == "Bash" && v.ticks() {
			if t := v.ts.StartedAt.Add(BackgroundHintAfter); t.After(at) {
				at = t
			}
		}
	}
	switch b.kind {
	case blockItem:
		visit(b.item)
	case blockGroup:
		for i := range b.members {
			if b.members[i].kind == blockItem {
				visit(b.members[i].item)
			}
		}
	}
	return at
}

// pill draws the scroll pill over the last row: the new-message count
// centred, or "Jump to bottom" at the right edge.
func (m *Model) pill(base string) string {
	g, th, w := m.o.Glyphs, m.o.Theme, m.w
	var txt string
	center := m.newMsgs > 0
	if center {
		txt = " " + plural(m.newMsgs, "new message") + " (ctrl+End) " + g.Down + " "
	} else {
		txt = " Jump to bottom (ctrl+End) " + g.Down
	}
	if term.Width(txt) > w {
		txt = strings.TrimSpace(txt)
	}
	txt = term.Truncate(txt, w)
	ow := term.Width(txt)
	col := w - ow
	if center {
		col = (w - ow) / 2
	}
	left := ansi.Truncate(base, col, "")
	if lw := term.Width(left); lw < col {
		left += strings.Repeat(" ", col-lw)
	}
	right := ""
	if term.Width(base) > col+ow {
		right = ansi.TruncateLeft(base, col+ow, "")
	}
	return left + th.Render(theme.Suggestion, txt) + right
}

// latestItemOf is the id of the session's latest item of the type.
func latestItemOf(s *state.Session, typ string) string {
	if s == nil {
		return ""
	}
	items := s.Items()
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Type == typ {
			return items[i].ID
		}
	}
	return ""
}
