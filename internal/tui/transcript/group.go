package transcript

import (
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Activity groups (REND-09, captures tui/08 and tui/11): consecutive
// reads, listings, searches and reasoning of one turn fold into a single
// line. While something in the group runs:
//
//	● Thinking for 7s, reading 2 files… (ctrl+o to expand)
//	  ⎿  README.md
//
// and when everything finished, dim and without a bullet:
//
//	  Thought for 25s, read 2 files (ctrl+o to expand)
//
// The detailed view (ctrl+o) and a click expand a group into its members.
// Failed calls, calls waiting for approval and interrupted calls are never
// grouped: an error must stay visible.

// groupKind classifies a member for the group label.
type groupKind uint8

const (
	gkNone groupKind = iota
	gkThought
	gkRead
	gkList
	gkSearch
)

// groupTools maps tool names to their group kind (read-only tools whose
// output the user rarely needs to see).
var groupTools = map[string]groupKind{
	"read_file":      gkRead,
	"list_directory": gkList,
	"search_files":   gkSearch,
	"search_text":    gkSearch,
}

// thought is a reasoning segment observed on the live stream. The daemon
// does not persist reasoning, so these exist only for turns this client
// watched (their duration uses the receive times of the deltas).
type thought struct {
	key      string // block key "thought:<turn>:<n>"
	turnID   string
	afterID  string // the item it follows ("" = start of the turn)
	start    time.Time
	end      time.Time // zero while thinking
	textFrom int       // offset of this segment in Stream.Thinking
	text     string
	rev      int64
}

func (t *thought) active() bool { return t.end.IsZero() }

func (t *thought) duration(now time.Time) time.Duration {
	end := t.end
	if end.IsZero() {
		end = now
	}
	return max(end.Sub(t.start), 0)
}

// observeThinking records the active turn's reasoning segments from its
// stream (called from Sync). It reports whether a segment started.
func (m *Model) observeThinking(s *state.Session) bool {
	t := s.ActiveTurn()
	if t == nil {
		m.closeThoughts("")
		return false
	}
	m.closeThoughts(t.ID)
	st := s.Stream(t.ID)
	list := m.thoughts[t.ID]
	var last *thought
	if n := len(list); n > 0 {
		last = list[n-1]
	}
	live := st != nil && !st.ThinkingStart.IsZero() && st.Thinking != ""
	if last != nil && last.active() && (!live || !last.start.Equal(st.ThinkingStart)) {
		// The segment ended without us seeing its end (the stream was
		// reset or a new segment began): close it at the last activity.
		last.end = m.o.Now
		if st != nil && st.LastActivity.After(last.start) {
			last.end = st.LastActivity
		}
		if st != nil && !st.ThinkingEnd.IsZero() && st.ThinkingEnd.After(last.start) && last.start.Equal(st.ThinkingStart) {
			last.end = st.ThinkingEnd
		}
		last.rev++
	}
	if !live {
		return false
	}
	cur := last
	started := false
	if cur == nil || !cur.start.Equal(st.ThinkingStart) {
		from := 0
		if last != nil {
			from = last.textFrom + len(last.text)
		}
		if from > len(st.Thinking) {
			from = 0
		}
		cur = &thought{
			key: "thought:" + t.ID + ":" + itoa(len(list)), turnID: t.ID,
			afterID: lastItemID(s), start: st.ThinkingStart, textFrom: from,
		}
		m.thoughts[t.ID] = append(list, cur)
		started = true
	}
	txt := st.Thinking[min(cur.textFrom, len(st.Thinking)):]
	if txt != cur.text || !cur.end.Equal(st.ThinkingEnd) {
		cur.text, cur.end = txt, st.ThinkingEnd
		cur.rev++
	}
	return started
}

// closeThoughts ends the open segments of turns other than keep (a turn
// ended without a non-thinking event).
func (m *Model) closeThoughts(keep string) {
	for tid, list := range m.thoughts {
		if tid == keep {
			continue
		}
		for _, th := range list {
			if th.end.IsZero() {
				th.end = th.start.Add(th.duration(m.o.Now))
				if m.s != nil {
					if t := m.s.Turn(tid); t != nil && t.CompletedAt != nil && t.CompletedAt.After(th.start) {
						th.end = *t.CompletedAt
					}
				}
				th.rev++
			}
		}
	}
}

func lastItemID(s *state.Session) string {
	items := s.Items()
	if len(items) == 0 {
		return ""
	}
	return items[len(items)-1].ID
}

// memberKind classifies a block for grouping (gkNone = not groupable).
func (m *Model) memberKind(b *block) groupKind {
	switch b.kind {
	case blockThought:
		return gkThought
	case blockItem:
		it := b.item
		if it.Missing {
			return gkNone
		}
		switch it.Type {
		case state.ItemReasoning:
			return gkThought
		case state.ItemToolCall:
			cid, name, _ := it.ToolCall()
			k, ok := groupTools[name]
			if !ok || cid == "" {
				return gkNone
			}
			switch inspectTool(m.s, it).phase {
			case phaseOK, phaseRunning, phasePending:
				return k
			}
		}
	}
	return gkNone
}

// groupBlocks folds runs of groupable blocks of one turn into group
// blocks. Runs of a single reasoning item stay as they are (the plain
// reasoning row says the same thing).
func (m *Model) groupBlocks(in []block) []block {
	out := in[:0:0]
	for i := 0; i < len(in); {
		k := m.memberKind(&in[i])
		if k == gkNone {
			out = append(out, in[i])
			i++
			continue
		}
		j := i + 1
		for j < len(in) && in[j].turnID == in[i].turnID && m.memberKind(&in[j]) != gkNone {
			j++
		}
		if j == i+1 && in[i].kind == blockItem && in[i].item.Type == state.ItemReasoning {
			out = append(out, in[i]) // a lone reasoning row already says it
			i++
			continue
		}
		g := block{key: "group:" + in[i].key, kind: blockGroup, turnID: in[i].turnID}
		for _, b := range in[i:j] {
			g.members = append(g.members, b)
		}
		out = append(out, g)
		i = j
	}
	return out
}

// groupState summarises a group for its label.
type groupState struct {
	running  bool          // a member runs or waits to start
	thinking bool          // a thought segment is still open
	thought  time.Duration // total reasoning time
	counts   [5]int        // members per kind
	latest   string        // argument of the newest tool member
	startAt  time.Time     // for the blink phase
}

func (m *Model) inspectGroup(b *block, now time.Time) groupState {
	var g groupState
	for i := range b.members {
		mb := &b.members[i]
		switch mb.kind {
		case blockThought:
			g.counts[gkThought]++
			g.thought += mb.thought.duration(now)
			if mb.thought.active() {
				g.running, g.thinking = true, true
				g.startAt = mb.thought.start
			}
		case blockItem:
			it := mb.item
			if it.Type == state.ItemReasoning {
				g.counts[gkThought]++
				if d, ok := reasoningTime(m.s, it); ok {
					g.thought += d
				}
				continue
			}
			v := inspectTool(m.s, it)
			k := groupTools[v.name]
			g.counts[k]++
			_, arg := toolTitle(v.name, v.args)
			if a := strings.TrimSpace(term.Sanitize(arg, term.Inline)); a != "" {
				g.latest = a
			}
			if v.phase == phaseRunning || v.phase == phasePending {
				g.running = true
				g.startAt = v.started()
			}
		}
	}
	return g
}

// label builds "Thought for 25s, read 2 files" (done) or "Thinking for
// 7s, reading 2 files" (running).
func (g groupState) label() string {
	var parts []string
	if n := g.counts[gkThought]; n > 0 {
		switch {
		case g.thinking:
			parts = append(parts, "thinking for "+anim.FormatElapsed(g.thought.Truncate(time.Second)))
		case g.thought >= time.Second:
			parts = append(parts, "thought for "+anim.FormatElapsed(g.thought.Truncate(time.Second)))
		default:
			parts = append(parts, "thought")
		}
	}
	verb := func(present, past string) string {
		if g.running {
			return present
		}
		return past
	}
	if n := g.counts[gkRead]; n > 0 {
		parts = append(parts, verb("reading ", "read ")+plural(n, "file"))
	}
	if n := g.counts[gkList]; n > 0 {
		w := "directory"
		if n != 1 {
			w = "directories"
		}
		parts = append(parts, verb("listing ", "listed ")+itoa(n)+" "+w)
	}
	if n := g.counts[gkSearch]; n > 0 {
		w := "search"
		if n != 1 {
			w = "searches"
		}
		parts = append(parts, verb("running ", "ran ")+itoa(n)+" "+w)
	}
	s := strings.Join(parts, ", ")
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// renderGroup renders a group collapsed, or its members when expanded.
func (m *Model) renderGroup(b *block, c RenderCtx) []string {
	if c.O.Detailed {
		var out []string
		for i := range b.members {
			ls := m.renderMember(&b.members[i], c)
			if len(ls) == 0 {
				continue
			}
			if len(out) > 0 {
				out = append(out, "")
			}
			out = append(out, ls...)
		}
		return out
	}
	th, g := c.O.Theme, c.O.Glyphs
	gs := m.inspectGroup(b, c.O.Now)
	label := gs.label()
	if label == "" {
		return nil
	}
	sub := th.Spec(theme.Subtle)
	hint := " (ctrl+o to expand)"
	if !gs.running {
		return fitLines(wrapSpans([]span{plainSpan("  "), {text: label + hint, sp: sub}}, c.W, c.W-2), c.W)
	}
	bullet := g.Bullet
	if !anim.BlinkOn(c.O.Now.Sub(gs.startAt), c.O.Motion) {
		bullet = strings.Repeat(" ", term.Width(g.Bullet))
	}
	bw := term.Width(g.Bullet) + 1
	head := wrapSpans([]span{{text: label + g.Ellipsis, sp: th.Spec(theme.TextStrong)}, {text: hint, sp: sub}}, c.W-bw, c.W-bw)
	for i, l := range head {
		if i == 0 {
			head[i] = l.prefixed(span{text: bullet, sp: sub}, plainSpan(" "))
		} else {
			head[i] = l.prefixed(plainSpan(strings.Repeat(" ", bw)))
		}
	}
	out := fitLines(head, c.W)
	if gs.latest != "" {
		row := truncSpans(sline{{text: gs.latest, sp: sub}}, c.W-ResultIndent, g.Ellipsis)
		out = append(out, fitLines(resultBlock([]sline{row}, c), c.W)...)
	}
	return out
}

// renderMember renders one member of an expanded group.
func (m *Model) renderMember(b *block, c RenderCtx) []string {
	switch b.kind {
	case blockThought:
		return renderThought(b.thought, c)
	case blockItem:
		return renderItem(b.item, c)
	}
	return nil
}

// renderThought renders an observed reasoning segment: collapsed
// "  Thought for 7s (ctrl+o to expand)" (or a live "● Thinking for 7s…"),
// detailed "∴ Thinking…" / "∴ Thought for 7s" and the text in dim italics.
func renderThought(t *thought, c RenderCtx) []string {
	th, g := c.O.Theme, c.O.Glyphs
	sub := th.Spec(theme.Subtle)
	d := anim.FormatElapsed(t.duration(c.O.Now).Truncate(time.Second))
	if !c.O.Detailed {
		if t.active() {
			bullet := g.Bullet
			if !anim.BlinkOn(c.O.Now.Sub(t.start), c.O.Motion) {
				bullet = strings.Repeat(" ", term.Width(g.Bullet))
			}
			return fitLines([]sline{{span{text: bullet, sp: sub}, plainSpan(" "),
				{text: "Thinking for " + d + g.Ellipsis, sp: th.Spec(theme.TextStrong)},
				{text: " (ctrl+o to expand)", sp: sub}}}, c.W)
		}
		return fitLines(wrapSpans([]span{plainSpan("  "), {text: "Thought for " + d + " (ctrl+o to expand)", sp: sub}}, c.W, c.W-2), c.W)
	}
	head := g.Reasoning + " Thinking" + g.Ellipsis
	if !t.active() {
		head = g.Reasoning + " Thought for " + d
	}
	out := []sline{{span{text: head, sp: sub}}}
	txt := strings.TrimSpace(term.Sanitize(t.text, term.Prose))
	if txt != "" {
		dim := sub.Merge(theme.Spec{Italic: true})
		for _, l := range wrapSpans([]span{{text: txt, sp: dim}}, c.W-2, c.W-2) {
			if len(l) > 0 {
				l = l.prefixed(plainSpan("  "))
			}
			out = append(out, l)
		}
	}
	return fitLines(out, c.W)
}

// reasoningTime is a persisted reasoning item's duration: from its content
// when the daemon reports one, else from server timestamps (the previous
// item of the turn, or the turn start, to the item's creation).
func reasoningTime(s *state.Session, it *state.Item) (time.Duration, bool) {
	if d, ok := reasoningDuration(it); ok {
		return d, true
	}
	if s == nil || it.CreatedAt.IsZero() {
		return 0, false
	}
	var from time.Time
	if t := s.Turn(it.TurnID); t != nil && t.StartedAt != nil {
		from = *t.StartedAt
	}
	for _, o := range s.Items() {
		if o.ID == it.ID {
			break
		}
		if o.TurnID == it.TurnID && o.CreatedAt.After(from) {
			from = o.CreatedAt
		}
	}
	if from.IsZero() || !it.CreatedAt.After(from) {
		return 0, false
	}
	return it.CreatedAt.Sub(from), true
}

// groupAnimating reports whether a group or thought block changes with
// time, and since when: a live "thinking for Ns" counter ticks unless
// motion is off; a running group's bullet blinks only with full motion.
func (m *Model) groupAnimating(b *block, o Options) (bool, time.Time) {
	if o.Motion == anim.MotionOff {
		return false, time.Time{}
	}
	switch b.kind {
	case blockThought:
		return b.thought.active(), b.thought.start
	case blockGroup:
		gs := m.inspectGroup(b, o.Now)
		return gs.thinking || (gs.running && o.Motion == anim.MotionFull), gs.startAt
	}
	return false, time.Time{}
}
