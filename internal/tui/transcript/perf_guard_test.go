package transcript

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// freshMatches is what a search from nothing finds for q in f's session
// at w×h: the reference the incremental index must equal.
func freshMatches(f *fx, q string, w, h int, o Options) []match {
	m := New()
	m.Sync(f.s, state.Change{Reset: true})
	m.View(f.s, w, h, o)
	searchAll(m, q)
	return slices.Clone(m.search.matches)
}

// searchAll is Search run to completion, as the app does with its
// searchWorkMsg; it returns the number of matches.
func searchAll(m *Model, q string) int {
	m.Search(q)
	for m.SearchWork() {
	}
	return len(m.search.matches)
}

// TestSearchIndexedInSlices (PERF-TUI-17): a search over a transcript
// whose blocks were never rendered renders at most searchColdSync of
// them on the spot and the rest searchColdSlice per SearchWork; content
// that changes meanwhile is searched too; once complete, the matches,
// the current match and the scroll position are those of a search over
// a transcript already rendered, which completes at once.
func TestSearchIndexedInSlices(t *testing.T) {
	f := perfSession(t, 1000)
	o := opts()
	cold := New()
	f.withModel(cold)
	cold.Sync(f.s, state.Change{Reset: true})
	cold.View(f.s, 120, 40, o)
	cold.Top()
	cold.View(f.s, 120, 40, o)
	if len(cold.blocks) < 3*searchColdSync {
		t.Fatalf("%d blocks: too few for the test", len(cold.blocks))
	}
	n0 := len(cold.cache)
	cold.Search("zero")
	if !cold.SearchPending() {
		t.Fatal("a search over a cold transcript completed on the spot")
	}
	if n := len(cold.cache) - n0; n > searchColdSync {
		t.Fatalf("the search rendered %d blocks on the spot (budget %d)", n, searchColdSync)
	}
	steps := 0
	for {
		n0 = len(cold.cache)
		more := cold.SearchWork()
		if n := len(cold.cache) - n0; n > searchColdSlice {
			t.Fatalf("one slice rendered %d blocks (budget %d)", n, searchColdSlice)
		}
		cold.View(f.s, 120, 40, o)
		if !more {
			break
		}
		if steps++; steps == 2 {
			// The transcript changes while the search is pending.
			f.startTurn("live", "say zero")
			f.delta("live", "zero here\n\nand zero there")
			f.system("live", "a zero note")
			cold.View(f.s, 120, 40, o)
		}
		if steps > len(cold.blocks) {
			t.Fatal("the search never completes")
		}
	}
	if steps < 2 {
		t.Fatalf("%d slices: the change did not land mid-search", steps)
	}
	warm := New()
	warm.Sync(f.s, state.Change{Reset: true})
	warm.View(f.s, 120, 40, o)
	warm.Top()
	warm.View(f.s, 120, 40, o)
	for i := range warm.blocks {
		warm.lines(i)
	}
	warm.Search("zero")
	if warm.SearchPending() {
		t.Fatal("a search over a rendered transcript is pending")
	}
	if len(cold.search.matches) == 0 || !slices.Equal(cold.search.matches, warm.search.matches) {
		t.Fatalf("matches differ: %d sliced, %d at once", len(cold.search.matches), len(warm.search.matches))
	}
	if cold.search.cur != warm.search.cur || cold.viewTop() != warm.viewTop() {
		t.Fatalf("sliced search at match %d top %+v, at once %d top %+v", cold.search.cur, cold.viewTop(), warm.search.cur, warm.viewTop())
	}
	// The last row is the pill, which counts the messages that came in
	// while the cold view was scrolled up.
	if gv, wv := cold.View(f.s, 120, 40, o)[:39], warm.View(f.s, 120, 40, o)[:39]; !slices.Equal(gv, wv) {
		for y := range gv {
			if gv[y] != wv[y] {
				t.Errorf("row %d sliced %q\n       at once %q", y, gv[y], wv[y])
			}
		}
		t.FailNow()
	}
}

// TestSearchIndexIncremental (PERF-TUI-05): with a query open, stream
// deltas, new items, a growing and a shrinking query and a width change
// leave the same matches a fresh search finds.
func TestSearchIndexIncremental(t *testing.T) {
	f := perfSession(t, 60)
	m := New()
	f.withModel(m)
	m.Sync(f.s, state.Change{Reset: true})
	o := opts()
	w := 120
	m.View(f.s, w, 40, o)
	same := func(step string) {
		t.Helper()
		m.View(f.s, w, 40, o)
		m.refreshSearch()
		for m.SearchWork() {
		}
		got := m.search.matches
		want := freshMatches(f, m.search.query, w, 40, o)
		if len(got) != len(want) {
			t.Fatalf("%s: %d matches, a fresh search finds %d", step, len(got), len(want))
		}
		for k := range want {
			g, x := got[k], want[k]
			g.current, x.current = false, false
			if g != x {
				t.Fatalf("%s: match %d is %+v, a fresh search finds %+v", step, k, g, x)
			}
		}
	}
	for _, q := range []string{"z", "ze", "zer", "zero", "Zero", "zero", "ze", "calc", "calc.py", "CALC"} {
		searchAll(m, q)
		same("query " + q)
	}
	searchAll(m, "zero")
	f.startTurn("live", "say zero")
	same("turn started")
	for i := 0; i < 30; i++ {
		f.delta("live", fmt.Sprintf("zero %d and ZERO again\n\n", i))
		same(fmt.Sprintf("delta %d", i))
	}
	f.system("live", "a zero note")
	same("new item")
	w = 80
	same("width")
	searchAll(m, "zero a")
	same("grown query")
}

// TestFrameDecodesNothing (PERF-GUARD-01, transcript side): an idle View
// and a View after a stream delta decode no tool call or result, and a
// new item decodes at most its own content, whatever the session size.
func TestFrameDecodesNothing(t *testing.T) {
	f := perfSession(t, 2000)
	m := New()
	f.withModel(m)
	m.Sync(f.s, state.Change{Reset: true})
	o := opts()
	m.View(f.s, 250, 70, o)
	f.startTurn("live", "go on")
	m.View(f.s, 250, 70, o)
	d0 := DecodeCount()
	for i := 0; i < 10; i++ {
		o.Now = o.Now.Add(time.Second)
		m.View(f.s, 250, 70, o)
		f.delta("live", "tok ")
		m.View(f.s, 250, 70, o)
	}
	if n := DecodeCount() - d0; n != 0 {
		t.Fatalf("idle frames and stream deltas decoded %d items", n)
	}
	f.call("live", "run", "Bash", map[string]any{"command": "make"})
	f.toolStarted("live", "run", "Bash")
	m.View(f.s, 250, 70, o)
	d0 = DecodeCount()
	for i := 0; i < 5; i++ {
		f.toolOutput("run", fmt.Sprintf("cc -c file%d.c\n", i))
		m.View(f.s, 250, 70, o)
	}
	// Each output chunk changes the call: it is decoded again, alone.
	if n := DecodeCount() - d0; n > 5*2 {
		t.Fatalf("5 output chunks decoded %d items (rebuild decodes the session?)", n)
	}
}

// TestIncrementalCostFlat (PERF-TUI-12, a PERF-GUARD count): over a
// 5,000-item session as over a 100-item one, each event of a running
// turn (its start, a new item, a tool call, live output chunks, the
// result, a change in place of a call of an old turn, the turn's end)
// derives the blocks of the running turn's items only (or of the one old
// turn), never the whole list, and nothing rebuilds it.
func TestIncrementalCostFlat(t *testing.T) {
	type step struct {
		name     string
		run      func(f *fx)
		maxItems int // items derived again, at most
	}
	steps := []step{
		{"turn started", func(f *fx) { f.startTurn("live", "go on") }, 1},
		{"new item", func(f *fx) { f.system("live", "a note") }, 2},
		{"tool call", func(f *fx) {
			f.call("live", "lc", "Bash", map[string]any{"command": "make"})
			f.toolStarted("live", "lc", "Bash")
		}, 6},
		{"output chunk", func(f *fx) { f.toolOutput("lc", "line\n") }, 3},
		{"output chunk", func(f *fx) { f.toolOutput("lc", "line\n") }, 3},
		{"result", func(f *fx) {
			f.result("live", "lc", "ok\n", false)
			f.toolEnded("live", "lc", "Bash", false)
		}, 8},
		{"old call touched", func(f *fx) {
			if c := f.s.ToolCallItem("b1"); c != nil {
				f.s.Touch(c)
				f.sync(state.Change{Items: []string{c.ID}})
			}
		}, 8},
		{"answer", func(f *fx) { f.assistant("live", "done") }, 5},
		{"turn end", func(f *fx) { f.finish("live", state.TurnCompleted, "") }, 5},
	}
	derived := map[int][]int{}
	for _, n := range []int{100, 5000} {
		f := perfSession(t, n)
		m := New()
		f.withModel(m)
		m.Sync(f.s, state.Change{Reset: true})
		m.View(f.s, 120, 40, opts())
		r0 := m.rebuilds
		for _, st := range steps {
			d0 := m.derived
			st.run(f)
			m.View(f.s, 120, 40, opts())
			d := m.derived - d0
			derived[n] = append(derived[n], d)
			if d > st.maxItems {
				t.Errorf("items=%d %s: derived %d items, at most %d", n, st.name, d, st.maxItems)
			}
		}
		if m.rebuilds != r0 {
			t.Errorf("items=%d: %d full rebuilds", n, m.rebuilds-r0)
		}
		checkEquiv(t, m, nil, "the steps")
	}
	t.Logf("items derived per step: %v", derived[5000])
	if !slices.Equal(derived[100], derived[5000]) {
		t.Errorf("items derived per step differ with the session's length: %v at 100 items, %v at 5,000", derived[100], derived[5000])
	}
}

// TestSessionFactsIncremental (PERF-TUI-13, PERF-GUARD-01): over a
// 2,000-item session, idle Views, stream deltas, new items of every kind
// the facts read ("!" commands, prompts, local commands) and turn ends
// never read every item again, and the facts stay those read from every
// item: the latest "!" item and, per ended turn, whether a user record
// came after it.
func TestSessionFactsIncremental(t *testing.T) {
	f := perfSession(t, 2000)
	m := New()
	f.withModel(m)
	m.Sync(f.s, state.Change{Reset: true})
	o := opts()
	m.View(f.s, 120, 40, o)
	r0 := factsRecomputes
	check := func(step string) {
		t.Helper()
		m.View(f.s, 120, 40, o)
		if got, want := m.facts().shell, latestItemOf(f.s, state.ItemUserShell); got != want {
			t.Fatalf("%s: latest ! item %q, from every item %q", step, got, want)
		}
		for _, tn := range f.s.Turns() {
			if tn.CompletedAt == nil {
				continue
			}
			if got, want := m.userRecordAfter(tn), UserRecordAfter(f.s, tn); got != want {
				t.Fatalf("%s: turn %s: user record after %v, from every item %v", step, tn.ID, got, want)
			}
		}
	}
	check("start")
	for k := 0; k < 3; k++ {
		o.Now = o.Now.Add(time.Second)
		check("idle")
	}
	f.startTurn("live", "go on")
	check("turn started")
	f.delta("live", "some text")
	check("delta")
	f.item("live", state.ItemUserShell, map[string]any{"command": "ls", "output": "a\nb"})
	check("! command")
	f.tick(time.Second)
	f.item("live", "local_command", map[string]any{"name": "model", "text": "/model"})
	check("local command")
	f.tick(time.Second)
	f.item("live", "local_command", map[string]any{"name": "cost", "display": "Total cost: $0"})
	check("display-only local command")
	f.finish("live", state.TurnCompleted, "")
	check("turn ended")
	f.tick(time.Second)
	f.startTurn("next", "and again")
	check("next prompt")
	if n := factsRecomputes - r0; n != 0 {
		t.Fatalf("%d reads of every item after the first View", n)
	}
}
