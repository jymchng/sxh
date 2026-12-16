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
	m.Search(q)
	return slices.Clone(m.search.matches)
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
		m.Search(q)
		same("query " + q)
	}
	m.Search("zero")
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
	m.Search("zero a")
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
