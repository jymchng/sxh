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
