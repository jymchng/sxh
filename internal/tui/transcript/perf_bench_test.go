package transcript

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// Performance study benchmarks (OWN-070, docs/perf/research/tui.md).
// They drive the transcript model headlessly, the way the app does on
// every bubbletea message (Sync after an event, then View):
//
//	go test -run '^$' -bench 'Perf' -benchmem ./internal/tui/transcript/
//
// Nothing here runs without -bench.

// perfAnswer is a Markdown answer of about 1.3 KB: a heading, prose,
// a list and a fenced Go block (highlighted).
func perfAnswer(t int) string {
	return fmt.Sprintf("## Step %d\n\nThe **calc** module defines `add` and `div`; `div` has no zero check, "+
		"so a zero divisor raises `ZeroDivisionError` in the caller. See [the docs](https://example.com/%d).\n\n"+
		"- `add(a, b)` returns the sum\n- `div(a, b)` divides\n- the tests cover both\n\n"+
		"```go\nfunc div(a, b int) (int, error) {\n\tif b == 0 {\n\t\treturn 0, errDivZero\n\t}\n\treturn a / b, nil\n}\n```\n\n"+
		"That is the whole change.", t, t)
}

// perfOutput is a 60-line tool output.
func perfOutput(t int) string { return perfLines(t, 60) }

// perfLines is an n-line tool output (about 75 bytes a line).
func perfLines(t, n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "turn %d line %d: ok   tests/test_calc.py::test_case_%d PASSED [%3d%%]\n", t, i, i, i)
	}
	return b.String()
}

// perfSession builds a finished session of about n items, in turns of
// six: prompt, Bash call and result (60 lines), Read call and result, and
// a Markdown answer, through the same events daemonlink feeds.
func perfSession(tb testing.TB, n int) *fx { return perfSessionOut(tb, n, 2) }

// perfSessionOut is perfSession with a Read result of readLines lines.
func perfSessionOut(tb testing.TB, n, readLines int) *fx {
	f := newFx(tb)
	for t := 0; f.n < n; t++ {
		id := fmt.Sprintf("T%d", t)
		f.startTurn(id, fmt.Sprintf("step %d: run the tests and explain calc.py", t))
		f.runTool(id, fmt.Sprintf("b%d", t), "Bash", map[string]any{"command": "pytest -q"}, perfOutput(t), false)
		f.runTool(id, fmt.Sprintf("r%d", t), "Read", map[string]any{"file_path": "/home/dev/src/calc/calc.py"}, perfLines(t, readLines), false)
		f.assistant(id, perfAnswer(t))
		f.finish(id, state.TurnCompleted, "")
		f.tick(time.Minute)
	}
	return f
}

// reportCPU reports CPU time per op (see cpuNow).
func reportCPU(b *testing.B, cpu time.Duration, n int) {
	if n > 0 {
		b.ReportMetric(float64(cpu.Nanoseconds())/float64(n), "cpu-ns/op")
	}
}

var perfSizes = []struct {
	name string
	w, h int
}{{"120x40", 120, 40}, {"250x70", 250, 70}}

// BenchmarkPerfTranscriptViewIdle is one View with nothing changed: the
// cost the transcript adds to every frame (a keypress, a spinner tick).
func BenchmarkPerfTranscriptViewIdle(b *testing.B) {
	for _, n := range []int{100, 1000, 5000} {
		f := perfSession(b, n)
		for _, sz := range perfSizes {
			b.Run(fmt.Sprintf("items=%d/%s", n, sz.name), func(b *testing.B) {
				m := New()
				m.Sync(f.s, state.Change{Reset: true})
				o := opts()
				m.View(f.s, sz.w, sz.h, o)
				b.ReportAllocs()
				b.ResetTimer()
				c0 := cpuStart()
				for i := 0; i < b.N; i++ {
					m.View(f.s, sz.w, sz.h, o)
				}
				reportCPU(b, cpuNow()-c0, b.N)
			})
		}
	}
}

// BenchmarkPerfTranscriptNewItem is a durable item arriving (Apply,
// Sync, View): the block list is rebuilt from every item.
func BenchmarkPerfTranscriptNewItem(b *testing.B) {
	for _, n := range []int{100, 1000, 5000} {
		b.Run(fmt.Sprintf("items=%d", n), func(b *testing.B) {
			f := perfSession(b, n)
			m := New()
			f.withModel(m)
			m.Sync(f.s, state.Change{Reset: true})
			o := opts()
			m.View(f.s, 120, 40, o)
			f.startTurn("live", "go on")
			b.ReportAllocs()
			b.ResetTimer()
			c0 := cpuStart()
			for i := 0; i < b.N; i++ {
				f.system("live", fmt.Sprintf("note %d", i))
				m.View(f.s, 120, 40, o)
			}
			reportCPU(b, cpuNow()-c0, b.N)
		})
	}
}

// BenchmarkPerfTranscriptRebuild is the rebuild alone (no View).
func BenchmarkPerfTranscriptRebuild(b *testing.B) {
	for _, n := range []int{100, 1000, 5000} {
		b.Run(fmt.Sprintf("items=%d", n), func(b *testing.B) {
			f := perfSession(b, n)
			m := New()
			m.Sync(f.s, state.Change{Reset: true})
			m.View(f.s, 120, 40, opts())
			b.ReportAllocs()
			b.ResetTimer()
			c0 := cpuStart()
			for i := 0; i < b.N; i++ {
				m.rebuild()
			}
			reportCPU(b, cpuNow()-c0, b.N)
		})
	}
}

// perfDocs are long answers streamed token by token: prose paragraphs
// (split points everywhere), one long fenced code block and one long
// list (no split point inside either).
var perfDocs = map[string]func() string{
	"prose": func() string {
		var b strings.Builder
		for i := 0; i < 80; i++ {
			fmt.Fprintf(&b, "Paragraph %d explains how the **calc** module handles `div` by zero and why the caller must check the divisor before calling it.\n\n", i)
		}
		return b.String()
	},
	"code": func() string {
		var b strings.Builder
		b.WriteString("Here is the file:\n\n```go\n")
		for i := 0; i < 300; i++ {
			fmt.Fprintf(&b, "func f%d(a, b int) int { return a*%d + b // step %d\n}\n", i, i, i)
		}
		b.WriteString("```\n")
		return b.String()
	},
	"list": func() string {
		var b strings.Builder
		for i := 0; i < 300; i++ {
			fmt.Fprintf(&b, "- item %d: `div(a, %d)` returns **a / %d** and raises on zero\n", i, i, i)
		}
		return b.String()
	},
}

// BenchmarkPerfStreamLongAnswer streams a long answer in ~16-byte deltas
// into the live block, rendering after each, as the app does. It reports
// ns/delta and the per-delta cost of the last 10% (growth means the open
// region is re-rendered whole on each delta).
func BenchmarkPerfStreamLongAnswer(b *testing.B) {
	// As the app runs (app.Run): code blocks are highlighted by the
	// background worker, and the open end of a stream not at all.
	SetHighlightNotify(func() {})
	defer SetHighlightNotify(nil)
	for _, name := range []string{"prose", "code", "list"} {
		doc := perfDocs[name]()
		var deltas []string
		for i := 0; i < len(doc); i += 16 {
			deltas = append(deltas, doc[i:min(i+16, len(doc))])
		}
		b.Run(fmt.Sprintf("%s/%dB", name, len(doc)), func(b *testing.B) {
			var lastTenth, cpu time.Duration
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				f := perfSession(b, 100)
				m := New()
				f.withModel(m)
				m.Sync(f.s, state.Change{Reset: true})
				o := opts()
				f.startTurn("live", "explain")
				m.View(f.s, 120, 40, o)
				b.StartTimer()
				c0 := cpuStart()
				for j, d := range deltas {
					var start time.Time
					if j >= len(deltas)*9/10 {
						start = time.Now()
					}
					f.delta("live", d)
					m.View(f.s, 120, 40, o)
					if !start.IsZero() {
						lastTenth += time.Since(start)
					}
				}
				cpu += cpuNow() - c0
			}
			reportCPU(b, cpu, b.N*len(deltas))
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*len(deltas)), "ns/delta")
			b.ReportMetric(float64(lastTenth.Nanoseconds())/float64(b.N*(len(deltas)-len(deltas)*9/10)), "ns/delta-last10%")
		})
	}
}

// BenchmarkPerfScroll pages up through a 5k-item transcript and back
// (PageUp/PageDown then View), rendering blocks not yet cached.
func BenchmarkPerfScroll(b *testing.B) {
	f := perfSession(b, 5000)
	m := New()
	m.Sync(f.s, state.Change{Reset: true})
	o := opts()
	m.View(f.s, 120, 40, o)
	b.ReportAllocs()
	b.ResetTimer()
	c0 := cpuStart()
	for i := 0; i < b.N; i++ {
		if i%200 < 100 {
			m.PageUp()
		} else {
			m.PageDown()
		}
		m.View(f.s, 120, 40, o)
	}
	reportCPU(b, cpuNow()-c0, b.N)
}

// BenchmarkPerfDetailedToggle is ctrl+o (detailed view) on and off over
// a 1k-item transcript: the block list is rebuilt and the visible
// blocks rendered again.
func BenchmarkPerfDetailedToggle(b *testing.B) {
	f := perfSession(b, 1000)
	m := New()
	m.Sync(f.s, state.Change{Reset: true})
	o := opts()
	m.View(f.s, 120, 40, o)
	b.ReportAllocs()
	b.ResetTimer()
	c0 := cpuStart()
	for i := 0; i < b.N; i++ {
		o.Detailed = i%2 == 0
		m.View(f.s, 120, 40, o)
	}
	reportCPU(b, cpuNow()-c0, b.N)
}

// BenchmarkPerfTranscriptViewIdleBigRead is the idle View when each turn
// read a file of 2,000 lines (about 150 KB of result JSON): the cost of
// work done per row on tool results.
func BenchmarkPerfTranscriptViewIdleBigRead(b *testing.B) {
	for _, lines := range []int{2, 200, 2000} {
		f := perfSessionOut(b, 300, lines)
		b.Run(fmt.Sprintf("readLines=%d/120x40", lines), func(b *testing.B) {
			m := New()
			m.Sync(f.s, state.Change{Reset: true})
			o := opts()
			m.View(f.s, 120, 40, o)
			b.ReportAllocs()
			b.ResetTimer()
			c0 := cpuStart()
			for i := 0; i < b.N; i++ {
				m.View(f.s, 120, 40, o)
			}
			reportCPU(b, cpuNow()-c0, b.N)
		})
	}
}

// BenchmarkPerfSearch is transcript-mode search (ctrl+o then /): each
// query keystroke scans every block's rendered lines. cold renders every
// block first (the first search of a session); warm types into a query
// over cached renders.
func BenchmarkPerfSearch(b *testing.B) {
	for _, n := range []int{1000, 5000} {
		f := perfSession(b, n)
		b.Run(fmt.Sprintf("cold/items=%d", n), func(b *testing.B) {
			o := opts()
			b.ReportAllocs()
			var cpu time.Duration
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				m := New()
				m.Sync(f.s, state.Change{Reset: true})
				m.View(f.s, 120, 40, o)
				b.StartTimer()
				c0 := cpuStart()
				m.Search("zero")
				m.View(f.s, 120, 40, o)
				cpu += cpuNow() - c0
			}
			reportCPU(b, cpu, b.N)
		})
		// cold-slices: the whole index, built a slice per message
		// (PERF-TUI-17). slice-cpu-ns is the longest message in process
		// CPU (the collector and the highlighter included);
		// slice-thread-ns the longest in the UI goroutine's own CPU, and
		// slice-thread-p50-ns the median.
		b.Run(fmt.Sprintf("cold-slices/items=%d", n), func(b *testing.B) {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			o := opts()
			b.ReportAllocs()
			var cpu, worst time.Duration
			var thr []time.Duration
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				m := New()
				m.Sync(f.s, state.Change{Reset: true})
				m.View(f.s, 120, 40, o)
				b.StartTimer()
				step := func(fn func()) {
					c0 := cpuStart()
					t0 := threadCPU()
					fn()
					m.View(f.s, 120, 40, o)
					thr = append(thr, threadCPU()-t0)
					d := cpuNow() - c0
					cpu += d
					worst = max(worst, d)
				}
				step(func() { m.Search("zero") })
				for m.SearchPending() {
					step(func() { m.SearchWork() })
				}
			}
			reportCPU(b, cpu, b.N)
			b.ReportMetric(float64(worst.Nanoseconds()), "slice-cpu-ns")
			slices.Sort(thr)
			b.ReportMetric(float64(thr[len(thr)-1].Nanoseconds()), "slice-thread-ns")
			b.ReportMetric(float64(thr[len(thr)/2].Nanoseconds()), "slice-thread-p50-ns")
			b.ReportMetric(float64(len(thr))/float64(b.N), "slices/op")
		})
		b.Run(fmt.Sprintf("warm/items=%d", n), func(b *testing.B) {
			m := New()
			m.Sync(f.s, state.Change{Reset: true})
			o := opts()
			m.Search("zer")
			m.View(f.s, 120, 40, o)
			for m.SearchWork() { // the index complete, as the app has it
			}
			b.ReportAllocs()
			b.ResetTimer()
			c0 := cpuStart()
			for i := 0; i < b.N; i++ {
				q := "zero"
				if i%2 == 1 {
					q = "zer"
				}
				m.Search(q)
				m.View(f.s, 120, 40, o)
			}
			reportCPU(b, cpuNow()-c0, b.N)
		})
	}
}

// BenchmarkPerfToolOutput is one chunk of a running command's live output
// (tool.output, Sync, View): the call item changes, so the block list is
// rebuilt from every item.
func BenchmarkPerfToolOutput(b *testing.B) {
	for _, n := range []int{100, 1000, 5000} {
		b.Run(fmt.Sprintf("items=%d", n), func(b *testing.B) {
			f := perfSession(b, n)
			m := New()
			f.withModel(m)
			m.Sync(f.s, state.Change{Reset: true})
			o := opts()
			f.startTurn("live", "build it")
			f.call("live", "run", "Bash", map[string]any{"command": "make"})
			f.toolStarted("live", "run", "Bash")
			m.View(f.s, 120, 40, o)
			b.ReportAllocs()
			b.ResetTimer()
			c0 := cpuStart()
			for i := 0; i < b.N; i++ {
				f.toolOutput("run", fmt.Sprintf("cc -c file%d.c\n", i))
				m.View(f.s, 120, 40, o)
			}
			reportCPU(b, cpuNow()-c0, b.N)
		})
	}
}
