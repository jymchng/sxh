package transcript

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// PERF-GUARD-08: the block list a model keeps up to date event by event
// (PERF-TUI-12, the incremental block list) equals the list a full
// rebuild makes from the same session, and so do its renderings at three
// widths (each through its own render cache, kept across events, so a
// cache key that misses a change shows here too). The check runs after
// every event of every fixture that syncs a model (fx.sync), every golden
// scenario and the randomized sequences below. At one width each cached
// render is also compared with a fresh render of its block, which finds
// a cache key that misses a change (both models would keep it alike).

// equivWidths are the widths the renderings are compared at.
var equivWidths = []int{40, 120, 250}

// equivFreshWidth is the width where each cached render is also compared
// with a fresh render of the block.
const equivFreshWidth = 120

// equivCaches is the reference of the checks: a model that rebuilds its
// whole block list before each comparison (the pre-PERF-TUI-12 model),
// and per width the render caches of both models, kept across events
// so that cached renders are compared as the app draws them (a block
// the incremental list keeps but should have replaced shows as a stale
// render; a cache key that misses a change shows in both alike, and is
// found by the comparison with a fresh render).
type equivCaches struct {
	ref    *Model
	mine   map[int]map[string]*cacheEntry
	theirs map[int]map[string]*cacheEntry
}

func newEquiv() *equivCaches {
	return &equivCaches{mine: map[int]map[string]*cacheEntry{}, theirs: map[int]map[string]*cacheEntry{}}
}

// reset drops the cached renders (the model dropped its own: a Load).
func (e *equivCaches) reset() {
	if e != nil {
		clear(e.mine)
		clear(e.theirs)
	}
}

// blockSig is a comparable description of a block: everything the
// renderer and the cache key read from it.
func blockSig(b *block) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "%d|%s|%s|%d|%d|%d|%v|settled=%v", b.kind, b.key, b.turnID, b.rev, b.trev, b.tn, b.spawn, b.settled)
	if b.item != nil {
		fmt.Fprintf(&sb, "|item=%s@%p", b.item.ID, b.item)
	}
	if b.thought != nil {
		fmt.Fprintf(&sb, "|thought=%s@%p", b.thought.key, b.thought)
	}
	for i := range b.members {
		sb.WriteString("|m[" + blockSig(&b.members[i]) + "]")
	}
	for _, it := range b.focus {
		fmt.Fprintf(&sb, "|f=%s@%p", it.ID, it)
	}
	return sb.String()
}

// fullRebuild makes ref (a new model when nil) rebuild m's block list
// from scratch: same session, flags, options and observed reasoning.
func fullRebuild(m, ref *Model) *Model {
	if ref == nil {
		ref = New()
	}
	ref.s, ref.header, ref.focus, ref.chat, ref.detailed = m.s, m.header, m.focus, m.chat, m.detailed
	ref.o, ref.w, ref.h = m.o, m.w, m.h
	ref.cache = map[string]*cacheEntry{}
	ref.thoughts = m.thoughts
	ref.expanded = m.expanded
	ref.flashes = m.flashes
	ref.rebuild()
	return ref
}

// equivDiff reports how m's block list (and its index, open blocks and
// renderings) differs from a full rebuild; "" when they are the same.
func equivDiff(m *Model, e *equivCaches) string {
	if !m.built || m.s == nil {
		return ""
	}
	var n *Model
	if e != nil {
		e.ref = fullRebuild(m, e.ref)
		n = e.ref
	} else {
		n = fullRebuild(m, nil)
	}
	if len(m.blocks) != len(n.blocks) {
		return fmt.Sprintf("%d blocks, a full rebuild has %d:\n%s", len(m.blocks), len(n.blocks), sigDiff(m.blocks, n.blocks))
	}
	for i := range m.blocks {
		if a, b := blockSig(&m.blocks[i]), blockSig(&n.blocks[i]); a != b {
			return fmt.Sprintf("block %d is\n  %s\na full rebuild has\n  %s", i, a, b)
		}
	}
	if len(m.index) != len(n.index) {
		return fmt.Sprintf("index has %d keys, a full rebuild %d", len(m.index), len(n.index))
	}
	for k, i := range n.index {
		if j, ok := m.index[k]; !ok || i != j {
			return fmt.Sprintf("index[%q] = %d (%v), a full rebuild %d", k, j, ok, i)
		}
	}
	if fmt.Sprint(m.open) != fmt.Sprint(n.open) {
		return fmt.Sprintf("open blocks %v, a full rebuild %v", m.open, n.open)
	}
	if e == nil {
		return ""
	}
	saveW, saveCache := m.w, m.cache
	defer func() { m.w, m.cache = saveW, saveCache }()
	// The reference's own pruning must not touch the caches compared.
	defer func() { n.cache = map[string]*cacheEntry{} }()
	for _, w := range equivWidths {
		if e.mine[w] == nil {
			e.mine[w], e.theirs[w] = map[string]*cacheEntry{}, map[string]*cacheEntry{}
		}
		m.w, m.cache = w, e.mine[w]
		n.w, n.cache = w, e.theirs[w]
		for i := range m.blocks {
			if m.blocks[i].kind == blockStream {
				continue // the live stream is rendered incrementally (stream.go)
			}
			mk, nk := m.key(&m.blocks[i]), n.key(&n.blocks[i])
			got := m.renderCached(&m.blocks[i], mk)
			want := n.renderCached(&n.blocks[i], nk)
			if strings.Join(got, "\n") != strings.Join(want, "\n") {
				return fmt.Sprintf("block %d (%s) at width %d renders\n%s\na full rebuild renders\n%s\nkeys %+v\n%+v\nuncached %q",
					i, m.blocks[i].key, w, strings.Join(got, "\n"), strings.Join(want, "\n"), mk, nk, m.rendered(&m.blocks[i]))
			}
			if w == equivFreshWidth {
				// A cache key that misses a change: the cached render is
				// not what a fresh render (a resume, a redraw) draws.
				if fresh := m.rendered(&m.blocks[i]); strings.Join(got, "\n") != strings.Join(fresh, "\n") {
					return fmt.Sprintf("block %d (%s) at width %d renders from its cache\n%s\na fresh render draws\n%s\nkey %+v",
						i, m.blocks[i].key, w, strings.Join(got, "\n"), strings.Join(fresh, "\n"), mk)
				}
			}
		}
	}
	return ""
}

func sigDiff(a, b []block) string {
	var sb strings.Builder
	for i := 0; i < max(len(a), len(b)); i++ {
		var x, y string
		if i < len(a) {
			x = blockSig(&a[i])
		}
		if i < len(b) {
			y = blockSig(&b[i])
		}
		mark := " "
		if x != y {
			mark = "!"
		}
		fmt.Fprintf(&sb, "%s %3d %s\n  %s %s\n", mark, i, x, strings.Repeat(" ", 3), y)
	}
	return sb.String()
}

// checkEquiv fails the test when m's block list is not a full rebuild's.
func checkEquiv(t testing.TB, m *Model, e *equivCaches, what string) {
	t.Helper()
	if d := equivDiff(m, e); d != "" {
		t.Fatalf("after %s: the incremental block list differs from a full rebuild, or a render from a fresh one: %s", what, d)
	}
}

// TestIncrementalMatchesRebuildScenarios runs every golden scenario with
// the check after each event, then the final View at the golden sizes.
func TestIncrementalMatchesRebuildScenarios(t *testing.T) {
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			m := New()
			f := newFx(t).withModel(m)
			f.equiv = newEquiv()
			o := opts()
			sc.build(f, &o)
			for _, sz := range goldenSizes {
				m.View(f.s, sz[0], sz[1], o)
				checkEquiv(t, m, f.equiv, fmt.Sprintf("View %dx%d", sz[0], sz[1]))
			}
		})
	}
}

// TestIncrementalMatchesRebuildRandom drives random event sequences
// (prompts, answers, reasoning, deltas and thinking, tool calls with
// live output and results, approvals, background agents, local notices,
// turn ends of every kind, rewinds, reloads, width and view changes) and
// checks the block list after each one.
func TestIncrementalMatchesRebuildRandom(t *testing.T) {
	seeds := 60
	for seed := 1; seed <= seeds; seed++ {
		t.Run(fmt.Sprintf("seed=%d", seed), func(t *testing.T) {
			randomSession(t, int64(seed), 220)
		})
	}
}

func randomSession(t *testing.T, seed int64, steps int) {
	r := rand.New(rand.NewSource(seed))
	m := New()
	f := newFx(t).withModel(m)
	f.equiv = newEquiv()
	o := opts()
	o.Header = testHeader
	m.View(f.s, 120, 40, o)
	turn := 0
	active := ""
	calls := 0
	var open []string // calls of the active turn without a result
	var done []string // calls with a result (any turn)
	var turns []string
	local := 0
	widths := []int{40, 80, 120, 250}
	for step := 0; step < steps; step++ {
		f.tick(time.Duration(r.Intn(5000)) * time.Millisecond)
		what := ""
		switch k := r.Intn(30); {
		case active == "" && k < 12:
			turn++
			active = fmt.Sprintf("T%d", turn)
			turns = append(turns, active)
			open = nil
			f.startTurn(active, fmt.Sprintf("prompt %d", turn))
			what = "turn.started " + active
		case active != "" && k < 3:
			f.delta(active, fmt.Sprintf("word %d ", step))
			what = "delta"
		case active != "" && k < 5:
			f.thinking(active, fmt.Sprintf("hmm %d ", step))
			what = "thinking"
		case active != "" && k < 7:
			f.assistant(active, fmt.Sprintf("Answer %d with `code` and **bold**.", step))
			what = "assistant"
		case active != "" && k < 8:
			f.reasoning(active, fmt.Sprintf("Reasoning %d.", step))
			what = "reasoning"
		case active != "" && k < 13:
			calls++
			id := fmt.Sprintf("c%d", calls)
			name := []string{"Read", "Grep", "Bash", "Glob", "Edit", "Agent", "Bash"}[r.Intn(7)]
			args := map[string]any{"path": fmt.Sprintf("f%d.go", calls), "command": fmt.Sprintf("echo %d", calls), "pattern": "x",
				"description": "look around", "prompt": "look", "old_string": "a", "new_string": "b"}
			f.call(active, id, name, args)
			if r.Intn(3) > 0 {
				f.toolStarted(active, id, name)
			}
			open = append(open, id)
			what = "call " + name
		case active != "" && k < 16 && len(open) > 0:
			id := open[r.Intn(len(open))]
			f.toolOutput(id, fmt.Sprintf("line %d\n", step))
			what = "tool.output " + id
		case active != "" && k < 19 && len(open) > 0:
			i := r.Intn(len(open))
			id := open[i]
			open = append(open[:i], open[i+1:]...)
			failed := r.Intn(4) == 0
			f.result(active, id, fmt.Sprintf("out %d\n", step), failed)
			f.toolEnded(active, id, "Bash", failed)
			done = append(done, id)
			what = "result " + id
		case active != "" && k < 20 && len(open) > 0:
			id := open[r.Intn(len(open))]
			ap := fmt.Sprintf("a%d", step)
			f.permission("permission.requested", ap, active, "Bash", id, "")
			if r.Intn(2) == 0 {
				f.permission("permission.denied", ap, active, "Bash", id, "no")
			}
			what = "permission " + id
		case active != "" && k < 22:
			status := []string{state.TurnCompleted, state.TurnCompleted, state.TurnFailed, state.TurnCancelled, state.TurnInterrupted}[r.Intn(5)]
			f.finish(active, status, "")
			what = "turn end " + status
			active = ""
		case k < 23:
			// A local notice (no sequence), at the end of the list.
			local++
			it := &state.Item{ID: fmt.Sprintf("local-%d", local), Type: state.ItemSystem, TurnID: active,
				Content: mustJSON(t, map[string]any{"text": fmt.Sprintf("notice %d", local)}), CreatedAt: f.at}
			f.sync(f.s.PutLocalItem(it))
			what = "local notice"
		case k < 24 && len(done) > 0:
			// Live output or a touch on a call of any turn (a background
			// agent's progress touches its call long after its turn).
			id := done[r.Intn(len(done))]
			if call := f.s.ToolCallItem(id); call != nil {
				f.s.Touch(call)
				f.sync(state.Change{Items: []string{call.ID}})
			}
			what = "touch " + id
		case k < 25 && len(turns) > 1 && r.Intn(4) == 0:
			// Rewind to a random earlier point.
			items := f.s.Items()
			if len(items) > 2 {
				b := items[r.Intn(len(items)-1)].Seq
				f.durable("session.rewound", map[string]any{"mode": "conversation", "boundary_seq": b})
				what = fmt.Sprintf("rewind to %d", b)
			}
		case k < 26 && r.Intn(4) == 0:
			// A reload of the same session (reattach, compaction).
			snap := state.Snapshot{Session: f.s.Info(), Cursor: f.s.Cursor()}
			for _, it := range f.s.Items() {
				snap.Items = append(snap.Items, *it)
			}
			for _, tr := range f.s.Turns() {
				snap.Turns = append(snap.Turns, *tr)
			}
			f.sync(f.s.Load(snap))
			if a := f.s.ActiveTurn(); a != nil {
				active = a.ID
			} else {
				active = ""
			}
			what = "reload"
		case k < 28:
			w := widths[r.Intn(len(widths))]
			o.Detailed = r.Intn(5) == 0
			o.Chat = r.Intn(7) == 0
			o.Focus = r.Intn(7) == 0
			m.View(f.s, w, 30, o)
			what = fmt.Sprintf("View %d detailed=%v chat=%v focus=%v", w, o.Detailed, o.Chat, o.Focus)
		default:
			m.View(f.s, 120, 40, o)
			what = "View"
		}
		if what == "" {
			continue
		}
		checkEquiv(t, m, f.equiv, fmt.Sprintf("step %d (%s)", step, what))
	}
}
