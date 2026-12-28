package app

import (
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// Performance budget (ARCH-10, design §1.4.6 and anim §8): paints are
// capped at 30 per second whatever the delta rate, and typing stays fast
// on a long transcript. Benchmarks:
//
//	go test -run '^$' -bench 'StreamDeltas|Keypress' -benchmem ./internal/tui/app/

// bigSnapshot is a completed session of n items in turns of four: a
// prompt, a tool call and its result, and a Markdown answer.
func bigSnapshot(n int) state.Snapshot {
	snap := state.Snapshot{Session: state.SessionInfo{
		ID: "ses-1", Name: "big", WorkspacePath: "/home/dev/src/calc", Status: "ACTIVE",
		CreatedAt: fixedNow.Add(-time.Hour), UpdatedAt: fixedNow,
	}}
	seq := int64(0)
	add := func(turn, typ string, content any) {
		seq++
		it := item(fmt.Sprintf("it-%d", seq), turn, typ, seq, content)
		snap.Items = append(snap.Items, *it)
	}
	for t := 0; len(snap.Items) < n; t++ {
		id := fmt.Sprintf("turn-%d", t)
		start := fixedNow.Add(-time.Hour + time.Duration(t)*time.Second)
		end := start.Add(800 * time.Millisecond)
		snap.Turns = append(snap.Turns, state.Turn{ID: id, SessionID: "ses-1", Input: "step " + id,
			Status: state.TurnCompleted, StartedAt: &start, CompletedAt: &end, CreatedAt: start, UpdatedAt: end})
		add(id, state.ItemUser, map[string]any{"text": fmt.Sprintf("step %d: check calc.py and explain", t)})
		call := fmt.Sprintf("c%d", t)
		add(id, state.ItemToolCall, map[string]any{"call_id": call, "name": "Read", "arguments": map[string]any{"path": "calc.py"}})
		add(id, state.ItemToolResult, map[string]any{"call_id": call, "output": map[string]any{"output": "def add(a, b):\n    return a + b\n\ndef div(a, b):\n    return a / b\n", "is_error": false}})
		add(id, state.ItemAssistant, map[string]any{"text": fmt.Sprintf("Step %d: **calc.py** defines `add` and `div`.\n\n- `div` has no zero check\n- see [the docs](https://example.com/%d)", t, t)})
	}
	snap.Items = snap.Items[:n]
	return snap // event cursor 0: the FakeLink's events (from 1) apply
}

// perfModel builds a model over snap at 120x40, connected, the way
// newFixture does (testing.TB, so benchmarks can use it).
func perfModel(tb testing.TB, snap state.Snapshot) (*Model, *daemonlink.FakeLink) {
	tb.Helper()
	link := daemonlink.NewFake()
	link.Snap = snap
	m := New(Options{
		Link: link, Caps: link.Caps, Role: daemonlink.RoleController, Snapshot: snap,
		Term: term.Caps{Glyphs: term.Unicode, Home: "/home/dev"}, Theme: theme.Default(),
		Motion: anim.MotionFull, Clock: anim.NewFakeClock(fixedNow),
		Header:      transcript.Header{Version: "0.1.0", DaemonVersion: "0.1.0", Cwd: "~/src/calc"},
		HistoryPath: filepath.Join(tb.TempDir(), "history.jsonl"), Workspace: "/home/dev/src/calc",
		Version: "0.1.0", Socket: "/tmp/sxh.sock",
	})
	m.ticker.Schedule = noTick
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m.Update(daemonlink.ConnMsg{SessionID: "ses-1", State: state.ConnConnected})
	m.View()
	return m, link
}

func percentile(ds []time.Duration, p float64) time.Duration {
	s := append([]time.Duration(nil), ds...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	return s[min(int(float64(len(s))*p), len(s)-1)]
}

// ARCH-10: typing echo is not delayed by rendering. Update plus View per
// keypress on a 10k-item transcript stays under 5 ms (median), so the
// echo is painted on the next 33 ms frame.
func TestKeypressLatency10kItems(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a 10k-item transcript")
	}
	m, _ := perfModel(t, bigSnapshot(10_000))
	var ds []time.Duration
	for i := 0; i < 300; i++ {
		k := tea.KeyPressMsg{Code: rune('a' + i%26), Text: string(rune('a' + i%26))}
		if i%50 == 49 {
			k = tea.KeyPressMsg{Code: tea.KeyBackspace}
		}
		start := time.Now()
		m.Update(k)
		m.View()
		ds = append(ds, time.Since(start))
	}
	med, p95 := percentile(ds, 0.5), percentile(ds, 0.95)
	t.Logf("10k items, 120x40: keypress Update+View median %v, p95 %v", med, p95)
	if !strings.Contains(m.comp.Value(), "abc") {
		t.Fatalf("typing did not reach the composer: %q", m.comp.Value())
	}
	if raceEnabled {
		return // the race detector slows everything ~10x
	}
	if med > 5*time.Millisecond {
		t.Fatalf("keypress median %v > 5ms on a 10k-item transcript (p95 %v)", med, p95)
	}
}

// paintCounter records when the program writes to the terminal.
type paintCounter struct {
	w  io.Writer
	mu sync.Mutex
	at []time.Time
}

func (p *paintCounter) Write(b []byte) (int, error) {
	if len(b) > 0 {
		p.mu.Lock()
		p.at = append(p.at, time.Now())
		p.mu.Unlock()
	}
	return p.w.Write(b)
}

// paints counts the frames written in [from, to): writes closer than gap
// belong to one frame.
func (p *paintCounter) paints(from, to time.Time, gap time.Duration) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	var last time.Time
	for _, at := range p.at {
		if at.Before(from) || !at.Before(to) {
			continue
		}
		if last.IsZero() || at.Sub(last) >= gap {
			n++
		}
		last = at
	}
	return n
}

// ARCH-10 (L2): deltas arriving far faster than the frame rate (one every
// 2 ms, unbatched) are painted at most 30 times a second.
func TestL2PaintBudget(t *testing.T) {
	pc := &paintCounter{}
	x := startL2Out(t, 100, 30, func(w io.Writer) io.Writer { pc.w = w; return pc })
	x.startTurn("stream")
	x.waitFor("esc to interrupt")
	start := time.Now()
	n := 0
	for time.Since(start) < 1500*time.Millisecond {
		// One paragraph a delta, so that every delta ends a row and
		// there is something to paint however few deltas a busy
		// machine gets through (the floor below must not depend on the
		// spinner's animation).
		x.link.Emit(x.link.Ephemeral("message.delta", map[string]any{"turn_id": "turn-1", "delta": fmt.Sprintf("w%d\n\n", n)}))
		n++
		time.Sleep(2 * time.Millisecond)
	}
	end := time.Now()
	// The last row shows once it ends (whole-row streaming, REND-05).
	x.link.Emit(x.link.Ephemeral("message.delta", map[string]any{"turn_id": "turn-1", "delta": "\n"}))
	x.waitFor(fmt.Sprintf("w%d", n-1))
	paints := pc.paints(start, end, 15*time.Millisecond)
	secs := end.Sub(start).Seconds()
	rate := float64(paints) / secs
	t.Logf("%d deltas in %.2fs: %d paints, %.1f paints/s (cap %d)", n, secs, paints, rate, PaintFPS)
	if rate > PaintFPS*1.1 {
		t.Fatalf("%.1f paints/s exceeds the %d/s budget", rate, PaintFPS)
	}
	if paints < 3 {
		t.Fatalf("only %d paints while streaming %d deltas", paints, n)
	}
}

// BenchmarkStreamDeltas streams 5k deltas, one update each (the worst
// case: daemonlink normally batches them per 16 ms), into a 2k-item
// transcript and renders after every update as bubbletea does.
func BenchmarkStreamDeltas5kInto2kItems(b *testing.B) {
	snap := bigSnapshot(2_000)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		m, link := perfModel(b, snap)
		now := fixedNow
		ev := link.Event("turn.started", map[string]any{"turn_id": "live"})
		ev.Turn = &state.Turn{ID: "live", SessionID: "ses-1", Input: "go", Status: state.TurnRunning, StartedAt: &now, CreatedAt: now}
		m.Update(daemonlink.EventsMsg{SessionID: "ses-1", Events: []state.Event{ev}})
		if t := m.s.ActiveTurn(); t == nil || t.ID != "live" {
			b.Fatal("the live turn did not start")
		}
		deltas := make([]daemonlink.EventsMsg, 5_000)
		for j := range deltas {
			d := fmt.Sprintf("token%d ", j)
			if j%40 == 39 {
				d = "\n\n"
			}
			deltas[j] = daemonlink.EventsMsg{SessionID: "ses-1", Events: []state.Event{
				link.Ephemeral("message.delta", map[string]any{"turn_id": "live", "delta": d})}}
		}
		b.StartTimer()
		for _, d := range deltas {
			m.Update(d)
			m.View()
		}
		b.StopTimer()
		if st := m.s.Stream("live"); st == nil || !strings.Contains(st.Text, "token4998") {
			b.Fatal("the deltas did not reach the stream")
		}
		b.StartTimer()
	}
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*5_000), "ns/delta")
}

// BenchmarkKeypress10kItems is one keypress (Update and View) on a
// 10k-item transcript.
func BenchmarkKeypress10kItems(b *testing.B) {
	m, _ := perfModel(b, bigSnapshot(10_000))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		k := tea.KeyPressMsg{Code: 'x', Text: "x"}
		if i%2 == 1 {
			k = tea.KeyPressMsg{Code: tea.KeyBackspace}
		}
		m.Update(k)
		m.View()
	}
}
