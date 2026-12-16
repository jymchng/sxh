package transcript

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// PERF-HIST-05, PERF-TUI-19, PERF-GUARD-08: a session attached with a
// tail and paged in (older items put in front, state.Session.Prepend)
// keeps every derived cache equal to a full rebuild after each page (the
// block list, its index and open blocks, the renderings at three widths,
// the session facts, the search index), and once every page is in, the
// transcript is the one a full attach draws, at three widths.

// pagedLoad loads snap into a new session with only its newest tail
// durable items, then returns the pages before them, newest first, of
// size page (each as conversation.list {before_seq} answers it).
func pagedLoad(snap state.Snapshot, tail, page int) (*state.Session, []state.Page) {
	var durable, local []state.Item
	for _, it := range snap.Items {
		if it.Seq > 0 {
			durable = append(durable, it)
		} else {
			local = append(local, it)
		}
	}
	s := state.New()
	cut := max(len(durable)-tail, 0)
	head := snap
	head.Items = append(append([]state.Item(nil), durable[cut:]...), local...)
	if cut > 0 {
		head.HasMore, head.FirstSeq = true, durable[cut].Seq
	}
	s.Load(head)
	var pages []state.Page
	for end := cut; end > 0; end -= page {
		from := max(end-page, 0)
		p := state.Page{Items: append([]state.Item(nil), durable[from:end]...), Turns: snap.Turns, Approvals: snap.Approvals}
		if from > 0 {
			p.HasMore, p.FirstSeq = true, durable[from].Seq
		}
		pages = append(pages, p)
	}
	return s, pages
}

// tailSnapshot is snap with its newest tail durable items (the attach's
// snapshot).
func tailSnapshot(snap state.Snapshot, tail int) state.Snapshot {
	var durable, local []state.Item
	for _, it := range snap.Items {
		if it.Seq > 0 {
			durable = append(durable, it)
		} else {
			local = append(local, it)
		}
	}
	cut := max(len(durable)-tail, 0)
	head := snap
	head.Items = append(append([]state.Item(nil), durable[cut:]...), local...)
	if cut > 0 {
		head.HasMore, head.FirstSeq = true, durable[cut].Seq
	}
	return head
}

// viewAt renders s at w×h, from the top, all of it (scrolled a screen
// at a time), as plain rows.
func viewAll(m *Model, s *state.Session, w int, o Options) string {
	h := 4000
	rows := m.View(s, w, h, o)
	var b strings.Builder
	for _, r := range rows {
		b.WriteString(strings.TrimRight(r, " "))
		b.WriteByte('\n')
	}
	return strings.TrimRight(b.String(), "\n")
}

func TestPrependMatchesFullLoadScenarios(t *testing.T) {
	paged := 0
	defer func() {
		if paged < len(scenarios)/2 {
			t.Errorf("only %d scenario runs had older pages: the test checks too little", paged)
		}
	}()
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			f := newFx(t)
			o := opts()
			sc.build(f, &o)
			full := f.s.Export()
			for _, tail := range []int{1, 3, 7} {
				ref := state.New()
				ref.Load(full)
				want := map[int]string{}
				for _, w := range equivWidths {
					want[w] = viewAll(New(), ref, w, o)
				}
				s, pages := pagedLoad(full, tail, 2)
				if len(pages) > 0 {
					paged++
				}
				m := New()
				e := newEquiv()
				m.Sync(s, state.Change{Reset: true})
				m.View(s, 120, 40, o)
				checkEquiv(t, m, e, fmt.Sprintf("the tail of %d", tail))
				for k, p := range pages {
					ch, ok := s.Prepend(p, s.HistoryGen())
					if !ok {
						t.Fatalf("page %d not applied", k)
					}
					m.Sync(s, ch)
					m.View(s, 120, 40, o)
					checkEquiv(t, m, e, fmt.Sprintf("page %d (tail %d)", k, tail))
					checkFacts(t, m, s)
				}
				if s.HasOlder() {
					t.Fatal("pages left older items out")
				}
				for _, w := range equivWidths {
					if got := viewAll(m, s, w, o); got != want[w] {
						t.Fatalf("tail %d, width %d: the paged transcript differs from a full load:\n%s\n--- full load ---\n%s", tail, w, got, want[w])
					}
				}
			}
		})
	}
}

// checkFacts compares the session facts kept from the journal with
// those read from every item (as TestSessionFactsIncremental).
func checkFacts(t *testing.T, m *Model, s *state.Session) {
	t.Helper()
	if got, want := m.facts().shell, latestItemOf(s, state.ItemUserShell); got != want {
		t.Fatalf("latest ! item %q, from every item %q", got, want)
	}
	for _, tn := range s.Turns() {
		if tn.CompletedAt == nil {
			continue
		}
		if got, want := m.userRecordAfter(tn), UserRecordAfter(s, tn); got != want {
			t.Fatalf("turn %s: user record after %v, from every item %v", tn.ID, got, want)
		}
	}
}

// TestPrependKeepsTheScreen: a page put in front of the loaded items,
// while the view is scrolled to the top of them, does not move what is
// on screen (PRD-05: no jump), and the search over the paged session
// finds what a search over a full load finds.
func TestPrependKeepsTheScreen(t *testing.T) {
	f := perfSession(t, 300)
	o := opts()
	full := f.s.Export()
	for _, w := range equivWidths {
		s, pages := pagedLoad(full, 60, 50)
		m := New()
		m.Sync(s, state.Change{Reset: true})
		m.View(s, w, 30, o)
		m.Top()
		m.ScrollBy(5)
		before := m.View(s, w, 30, o)
		if !m.NearTop() {
			t.Fatal("the view at the top of the loaded items is not near the top")
		}
		for k, p := range pages {
			ch, _ := s.Prepend(p, s.HistoryGen())
			m.Sync(s, ch)
			after := m.View(s, w, 30, o)
			if strings.Join(after[:29], "\n") != strings.Join(before[:29], "\n") {
				t.Fatalf("width %d, page %d moved the screen:\n%s\n--- before ---\n%s", w, k, strings.Join(after, "\n"), strings.Join(before, "\n"))
			}
			if m.NearTop() {
				t.Fatalf("page %d: still near the top after a page above", k)
			}
		}
		ref := state.New()
		ref.Load(full)
		rm := New()
		rm.Sync(ref, state.Change{Reset: true})
		rm.View(ref, w, 30, o)
		for _, q := range []string{"zero", "file", "x"} {
			for _, mm := range []*Model{m, rm} {
				mm.Search(q)
				for mm.SearchPending() {
					mm.SearchWork()
				}
			}
			_, got := m.Matches()
			_, want := rm.Matches()
			if got != want {
				t.Fatalf("width %d: %q finds %d matches in the paged session, %d in a full load", w, q, got, want)
			}
		}
	}
}

// TestPrependAfterRewindIsDropped: a page fetched before a rewind (or a
// Load) is not applied: its items may be hidden now.
func TestPrependAfterRewindIsDropped(t *testing.T) {
	f := perfSession(t, 40)
	full := f.s.Export()
	s, pages := pagedLoad(full, 10, 10)
	gen := s.HistoryGen()
	last := s.Items()[len(s.Items())-1]
	s.Apply(state.Event{Envelope: evEnvelope(s.Cursor()+1, "session.rewound", fmt.Sprintf(`{"mode":"both","boundary_seq":%d}`, last.Seq-1))})
	if _, ok := s.Prepend(pages[0], gen); ok {
		t.Fatal("a page fetched before the rewind was applied")
	}
	if _, ok := s.Prepend(pages[0], s.HistoryGen()); !ok {
		t.Fatal("a page fetched after the rewind was not applied")
	}
}

// TestOlderItemFromAnEventWaitsForItsPage: an event about an item older
// than the loaded ones (a background agent's progress on an old call)
// does not draw it out of place; its version replaces the page's.
func TestOlderItemFromAnEventWaitsForItsPage(t *testing.T) {
	f := perfSession(t, 40)
	full := f.s.Export()
	s, pages := pagedLoad(full, 10, 100)
	old := pages[0].Items[3]
	n := len(s.Items())
	upd := old
	upd.Content = []byte(`{"text":"updated by an event"}`)
	s.Apply(state.Event{Envelope: evEnvelope(s.Cursor()+1, "message.updated", fmt.Sprintf(`{"item_id":%q}`, old.ID)), Item: &upd})
	if len(s.Items()) != n || s.Item(old.ID) != nil {
		t.Fatal("an older item from an event was put among the loaded items")
	}
	if _, ok := s.Prepend(pages[0], s.HistoryGen()); !ok {
		t.Fatal("page not applied")
	}
	if got := s.Item(old.ID); got == nil || string(got.Content) != string(upd.Content) {
		t.Fatalf("the page's version replaced the event's: %v", got)
	}
}

func evEnvelope(seq int64, typ, payload string) events.Envelope {
	return events.Envelope{Type: typ, Sequence: seq, SessionID: "S1", Payload: []byte(payload)}
}

// BenchmarkHistFirstFrame (PERF-HIST-05): Load, Sync and the first View
// of a resumed session, whole (before P2-HIST) and as the 200-item tail
// the attach now loads.
func BenchmarkHistFirstFrame(b *testing.B) {
	for _, n := range []int{1000, 5000} {
		snap := perfSession(b, n).s.Export()
		for _, mode := range []struct {
			name string
			tail int
		}{{"whole", n + 10}, {"tail", 200}} {
			b.Run(fmt.Sprintf("items=%d/%s", n, mode.name), func(b *testing.B) {
				o := opts()
				head := tailSnapshot(snap, mode.tail)
				b.ReportAllocs()
				b.ResetTimer()
				c0 := cpuStart()
				for i := 0; i < b.N; i++ {
					s := state.New()
					s.Load(head)
					m := New()
					m.Sync(s, state.Change{Reset: true})
					m.View(s, 120, 40, o)
				}
				reportCPU(b, cpuNow()-c0, b.N)
			})
		}
	}
}

// BenchmarkHistPrepend is one 200-item page put in front of a scrolled
// transcript: Prepend, Sync and the View that keeps the screen.
func BenchmarkHistPrepend(b *testing.B) {
	snap := perfSession(b, 5000).s.Export()
	o := opts()
	b.ReportAllocs()
	var cpu time.Duration
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		s, pages := pagedLoad(snap, 200, 200)
		m := New()
		m.Sync(s, state.Change{Reset: true})
		m.View(s, 120, 40, o)
		m.Top()
		m.View(s, 120, 40, o)
		b.StartTimer()
		c0 := cpuStart()
		ch, _ := s.Prepend(pages[0], s.HistoryGen())
		m.Sync(s, ch)
		m.View(s, 120, 40, o)
		cpu += cpuNow() - c0
	}
	reportCPU(b, cpu, b.N)
}
