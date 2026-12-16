package app

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// Performance study benchmarks (OWN-070, docs/perf/research/tui.md): the
// whole app model, Update then View, as bubbletea runs them on every
// message. Each reports cpu-ns/op (process CPU time, which a loaded
// machine does not inflate as it does wall time):
//
//	go test -run '^$' -bench 'PerfApp' -benchmem ./internal/tui/app/

func reportCPU(b *testing.B, cpu time.Duration, n int) {
	if n > 0 {
		b.ReportMetric(float64(cpu.Nanoseconds())/float64(n), "cpu-ns/op")
	}
}

// perfLive starts a running turn "live" on m.
func perfLive(b *testing.B, m *Model, link *daemonlink.FakeLink) {
	now := fixedNow
	ev := link.Event("turn.started", map[string]any{"turn_id": "live"})
	ev.Turn = &state.Turn{ID: "live", SessionID: "ses-1", Input: "go", Status: state.TurnRunning, StartedAt: &now, CreatedAt: now}
	m.Update(daemonlink.EventsMsg{SessionID: "ses-1", Events: []state.Event{ev}})
	if t := m.s.ActiveTurn(); t == nil || t.ID != "live" {
		b.Fatal("the live turn did not start")
	}
	m.View()
}

// BenchmarkPerfAppStreamDelta is one streamed delta (EventsMsg, Update,
// View) into a running turn over a transcript of n items.
func BenchmarkPerfAppStreamDelta(b *testing.B) {
	for _, n := range []int{100, 1000, 2000} {
		b.Run(fmt.Sprintf("items=%d", n), func(b *testing.B) {
			m, link := perfModel(b, bigSnapshot(n))
			perfLive(b, m, link)
			msgs := make([]daemonlink.EventsMsg, b.N)
			for j := range msgs {
				d := fmt.Sprintf("token%d ", j)
				if j%40 == 39 {
					d = "\n\n"
				}
				msgs[j] = daemonlink.EventsMsg{SessionID: "ses-1", Events: []state.Event{
					link.Ephemeral("message.delta", map[string]any{"turn_id": "live", "delta": d})}}
			}
			b.ReportAllocs()
			b.ResetTimer()
			c0 := cpuStart()
			for _, d := range msgs {
				m.Update(d)
				m.View()
			}
			reportCPU(b, cpuNow()-c0, b.N)
		})
	}
}

// BenchmarkPerfAppStreamUpdateOnly is the delta's Update without View.
func BenchmarkPerfAppStreamUpdateOnly(b *testing.B) {
	m, link := perfModel(b, bigSnapshot(2000))
	perfLive(b, m, link)
	msgs := make([]daemonlink.EventsMsg, b.N)
	for j := range msgs {
		msgs[j] = daemonlink.EventsMsg{SessionID: "ses-1", Events: []state.Event{
			link.Ephemeral("message.delta", map[string]any{"turn_id": "live", "delta": fmt.Sprintf("token%d ", j)})}}
	}
	b.ReportAllocs()
	b.ResetTimer()
	c0 := cpuStart()
	for _, d := range msgs {
		m.Update(d)
	}
	reportCPU(b, cpuNow()-c0, b.N)
}

// BenchmarkPerfAppView is View alone with nothing changed (a redundant
// frame) at two terminal sizes, idle and with a turn running.
func BenchmarkPerfAppView(b *testing.B) {
	for _, n := range []int{100, 1000, 5000} {
		snap := bigSnapshot(n)
		for _, sz := range [][2]int{{120, 40}, {250, 70}} {
			for _, busy := range []bool{false, true} {
				b.Run(fmt.Sprintf("items=%d/%dx%d/busy=%v", n, sz[0], sz[1], busy), func(b *testing.B) {
					m, link := perfModel(b, snap)
					m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
					if busy {
						perfLive(b, m, link)
					}
					m.View()
					b.ReportAllocs()
					b.ResetTimer()
					c0 := cpuStart()
					for i := 0; i < b.N; i++ {
						m.View()
					}
					reportCPU(b, cpuNow()-c0, b.N)
				})
			}
		}
	}
}

// BenchmarkPerfAppViewDraw is BenchmarkPerfAppView drawing the frame
// each time (the model marked dirty, as after an Update that changed
// it): BenchmarkPerfAppView itself now returns the cached frame
// (PERF-TUI-14).
func BenchmarkPerfAppViewDraw(b *testing.B) {
	for _, n := range []int{100, 1000, 5000} {
		snap := bigSnapshot(n)
		for _, sz := range [][2]int{{120, 40}, {250, 70}} {
			for _, busy := range []bool{false, true} {
				b.Run(fmt.Sprintf("items=%d/%dx%d/busy=%v", n, sz[0], sz[1], busy), func(b *testing.B) {
					m, link := perfModel(b, snap)
					m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
					if busy {
						perfLive(b, m, link)
					}
					m.View()
					b.ReportAllocs()
					b.ResetTimer()
					c0 := cpuStart()
					for i := 0; i < b.N; i++ {
						m.dirty()
						m.View()
					}
					reportCPU(b, cpuNow()-c0, b.N)
				})
			}
		}
	}
}

// BenchmarkPerfAppSpinnerFrame is one animation frame (FrameMsg, Update,
// View) while a turn runs: what the spinner costs per tick.
func BenchmarkPerfAppSpinnerFrame(b *testing.B) {
	for _, n := range []int{100, 2000} {
		b.Run(fmt.Sprintf("items=%d", n), func(b *testing.B) {
			m, link := perfModel(b, bigSnapshot(n))
			var frame func(time.Time) tea.Msg
			m.ticker.Schedule = func(_ time.Duration, fn func(time.Time) tea.Msg) tea.Cmd { frame = fn; return nil }
			perfLive(b, m, link)
			if frame == nil {
				b.Fatal("no frame was armed for the running turn")
			}
			b.ReportAllocs()
			b.ResetTimer()
			c0 := cpuStart()
			for i := 0; i < b.N; i++ {
				m.ticker.Arm(m.now, m.now.Add(time.Second))
				m.Update(frame(m.now).(anim.FrameMsg))
				m.View()
			}
			reportCPU(b, cpuNow()-c0, b.N)
		})
	}
}

// BenchmarkPerfAppKeypress types into the composer (Update, View) with
// a draft of draft characters over a transcript of 2,000 items.
func BenchmarkPerfAppKeypress(b *testing.B) {
	for _, draft := range []int{0, 2000, 10000} {
		b.Run(fmt.Sprintf("draft=%d", draft), func(b *testing.B) {
			m, _ := perfModel(b, bigSnapshot(2000))
			if draft > 0 {
				var s strings.Builder
				for s.Len() < draft {
					s.WriteString("the quick brown fox jumps over the lazy dog ")
					if s.Len()%400 < 45 {
						s.WriteString("\n")
					}
				}
				m.comp.SetValue(s.String()[:draft])
				m.dirty() // changed outside Update
				m.View()
			}
			b.ReportAllocs()
			b.ResetTimer()
			c0 := cpuStart()
			for i := 0; i < b.N; i++ {
				k := tea.KeyPressMsg{Code: 'x', Text: "x"}
				if i%2 == 1 {
					k = tea.KeyPressMsg{Code: tea.KeyBackspace}
				}
				m.Update(k)
				m.View()
			}
			reportCPU(b, cpuNow()-c0, b.N)
		})
	}
}

// BenchmarkPerfAppSlashMenu types a command name with the "/" menu open:
// every key re-ranks every command.
func BenchmarkPerfAppSlashMenu(b *testing.B) {
	m, _ := perfModel(b, bigSnapshot(100))
	m.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
	m.View()
	if !m.comp.MenuOpen() {
		b.Fatal("the / menu did not open")
	}
	b.ReportAllocs()
	b.ResetTimer()
	c0 := cpuStart()
	for i := 0; i < b.N; i++ {
		k := tea.KeyPressMsg{Code: 'c', Text: "c"}
		if i%2 == 1 {
			k = tea.KeyPressMsg{Code: tea.KeyBackspace}
		}
		m.Update(k)
		m.View()
	}
	reportCPU(b, cpuNow()-c0, b.N)
	b.ReportMetric(float64(len(m.comp.MenuItems())), "commands")
}

// hookName is the registered function's name (file:line when it is a
// closure).
func hookName(fn any) string {
	f := runtime.FuncForPC(reflect.ValueOf(fn).Pointer())
	if f == nil {
		return "?"
	}
	file, line := f.FileLine(f.Entry())
	return fmt.Sprintf("%s:%d", filepath.Base(file), line)
}

// BenchmarkPerfAppHooks times each registered update, deadline and frame
// hook alone, with a turn running over 2,000 items and a delta as the
// message: the per-message cost of every feature seam.
func BenchmarkPerfAppHooks(b *testing.B) {
	m, link := perfModel(b, bigSnapshot(2000))
	perfLive(b, m, link)
	delta := daemonlink.EventsMsg{SessionID: "ses-1", Events: []state.Event{
		link.Ephemeral("message.delta", map[string]any{"turn_id": "live", "delta": "tok "})}}
	m.Update(delta)
	m.View()
	run := func(name string, call func()) {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			c0 := cpuStart()
			for i := 0; i < b.N; i++ {
				call()
			}
			reportCPU(b, cpuNow()-c0, b.N)
		})
	}
	for _, h := range updateHooks {
		run("update/"+hookName(h), func() { h(m, delta) })
	}
	for _, h := range deadlineHooks {
		run("deadline/"+hookName(h), func() { h(m) })
	}
	for _, h := range frameHooks {
		run("frame/"+hookName(h), func() { h(m) })
	}
	for _, h := range eventHookList {
		run("event/"+hookName(h), func() { h(m, delta.Events[0]) })
	}
	run("app/arm", func() { m.arm() })
	run("app/afterUpdate", func() { m.afterUpdate() })
	run("app/syncDialogs", func() { m.syncDialogs(state.Change{Stream: true}) })
}

// TestPerfL2KeyEcho runs the real program (bubbletea, renderer, a vt
// emulator) and times each typed key from the key press to the first
// write to the terminal after it. With the daemon's artifacts_read gate
// on, every key also schedules the full-output check 100 ms later.
// Only with SXH_PERF=1:
//
//	SXH_PERF=1 go test -run TestPerfL2KeyEcho -v ./internal/tui/app/
func TestPerfL2KeyEcho(t *testing.T) {
	if os.Getenv("SXH_PERF") != "1" {
		t.Skip("performance study: set SXH_PERF=1")
	}
	var keyMu sync.Mutex
	var keyAt []time.Time // when Update saw each key press
	RegisterUpdateHook(func(_ *Model, msg tea.Msg) tea.Cmd {
		if _, ok := msg.(tea.KeyPressMsg); ok {
			keyMu.Lock()
			keyAt = append(keyAt, time.Now())
			keyMu.Unlock()
		}
		return nil
	})
	for _, gate := range []bool{false, true} {
		t.Run(fmt.Sprintf("artifacts_read=%v", gate), func(t *testing.T) {
			pc := &paintCounter{}
			x := startL2Out(t, 120, 40, func(w io.Writer) io.Writer { pc.w = w; return pc }, func(l *daemonlink.FakeLink) {
				if gate {
					l.Caps = daemonlink.CapabilitiesFrom("0.0.0-fake", nil, []string{"durable_events", "ephemeral_events", "replay", "replay_to_live", "multi_client", "approvals", "tools", "artifacts_read"})
				}
			})
			time.Sleep(time.Second) // let the renderer park, as after a pause
			var ds, toUpdate []time.Duration
			for i := 0; i < 40; i++ {
				pc.mu.Lock()
				n := len(pc.at)
				pc.mu.Unlock()
				keyMu.Lock()
				k := len(keyAt)
				keyMu.Unlock()
				start := time.Now()
				x.key(rune('a'+i%26), 0)
				var d time.Duration
				for time.Since(start) < 2*time.Second {
					pc.mu.Lock()
					if len(pc.at) > n {
						d = pc.at[n].Sub(start)
					}
					pc.mu.Unlock()
					if d > 0 {
						break
					}
					time.Sleep(100 * time.Microsecond)
				}
				ds = append(ds, d)
				keyMu.Lock()
				if len(keyAt) > k {
					toUpdate = append(toUpdate, keyAt[k].Sub(start))
				}
				keyMu.Unlock()
				time.Sleep(time.Duration(60+i%7*20) * time.Millisecond)
			}
			t.Logf("PERF L2 key to first write (artifacts_read=%v): p50 %v p95 %v max %v", gate,
				percentile(ds, .5), percentile(ds, .95), percentile(ds, 1))
			if len(toUpdate) > 0 {
				t.Logf("PERF L2 key to its Update: p50 %v p95 %v max %v", percentile(toUpdate, .5), percentile(toUpdate, .95), percentile(toUpdate, 1))
			}
		})
	}
}
