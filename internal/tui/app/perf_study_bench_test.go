package app

import (
	"fmt"
	"strings"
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
			c0 := cpuNow()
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
	c0 := cpuNow()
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
					c0 := cpuNow()
					for i := 0; i < b.N; i++ {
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
			perfLive(b, m, link)
			var frame func(time.Time) tea.Msg
			m.ticker.Schedule = func(_ time.Duration, fn func(time.Time) tea.Msg) tea.Cmd { frame = fn; return nil }
			b.ReportAllocs()
			b.ResetTimer()
			c0 := cpuNow()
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
				m.View()
			}
			b.ReportAllocs()
			b.ResetTimer()
			c0 := cpuNow()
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
	c0 := cpuNow()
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
