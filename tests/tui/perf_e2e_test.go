package tui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// Performance study (OWN-070, docs/perf/research/tui.md): the real sxh
// binary in a pty against a scripted daemon. It measures what the user
// feels: keystroke-to-echo latency, bytes written to the terminal per
// second while an answer streams, and the CPU an idle sxh uses. It only
// runs with SXH_PERF=1 (never in CI's suite):
//
//	SXH_PERF=1 go test ./tests/tui/ -run TestPerf -v -timeout 20m
//
// SXH_PERF_TURNS sets the length of the session behind the TUI (default
// 150 turns of five items: prompt, Bash call and its 300-line result, a
// Markdown answer, the turn summary).

func perfEnabled(t *testing.T) {
	if os.Getenv("SXH_PERF") != "1" {
		t.Skip("performance study: set SXH_PERF=1")
	}
}

// perfAnswerChunks is a Markdown answer (prose, a list, a Go block) cut
// in n-byte chunks.
func perfAnswerChunks(paras, n int) []string {
	var b strings.Builder
	for i := 0; i < paras; i++ {
		fmt.Fprintf(&b, "Paragraph %d: the **calc** module defines `add` and `div`; `div` has no zero check, so a zero divisor raises in the caller.\n\n", i)
		if i%5 == 4 {
			fmt.Fprintf(&b, "- item %d one\n- item %d two\n\n```go\nfunc div%d(a, b int) int {\n\treturn a / b\n}\n```\n\n", i, i, i)
		}
	}
	doc := b.String()
	var out []string
	for len(doc) > 0 {
		k := min(n, len(doc))
		out = append(out, doc[:k])
		doc = doc[k:]
	}
	return out
}

// perfScript writes the study's fake-provider script.
func perfScript(t *testing.T) string {
	t.Helper()
	script := map[string]any{"rules": []any{
		map[string]any{
			"name": "perf-turn", "match": "^perf turn",
			"steps": []any{
				map[string]any{"tool_calls": []any{map[string]any{"name": "Bash", "args": map[string]any{"command": "seq 1 300"}}}},
				map[string]any{"text": perfAnswerChunks(6, 4096)},
			},
			"then": "repeat_last",
		},
		map[string]any{
			// About 25 KB streamed in 12-byte deltas, one every 4 ms
			// (250 deltas a second, a fast model).
			"name": "perf-stream", "match": "^perf stream",
			"steps": []any{map[string]any{"text": perfAnswerChunks(150, 12), "chunk_delay_ms": 4}},
			"then":  "repeat_last",
		},
	}}
	raw, err := json.Marshal(script)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "perf.json")
	if err := os.WriteFile(p, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// procCPU is the user+system CPU time of a process (Linux /proc).
func procCPU(pid int) (time.Duration, bool) {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, false
	}
	s := string(raw)
	f := strings.Fields(s[strings.LastIndexByte(s, ')')+2:])
	if len(f) < 13 {
		return 0, false
	}
	ut, _ := strconv.ParseInt(f[11], 10, 64)
	st, _ := strconv.ParseInt(f[12], 10, 64)
	return time.Duration(ut+st) * time.Second / 100, true // USER_HZ = 100
}

// tuiPID finds the sxh process attached to the daemon's socket.
func tuiPID(t *testing.T, bin, socket string) int {
	t.Helper()
	ents, _ := os.ReadDir("/proc")
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		cmd, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
		if err != nil {
			continue
		}
		args := strings.Split(string(cmd), "\x00")
		if len(args) > 0 && (args[0] == bin || os.Getenv("SXH_PERF_STRACE") != "" && strings.HasSuffix(args[0], "strace")) && strings.Contains(string(cmd), socket) {
			return pid
		}
	}
	return 0
}

type perfRun struct {
	t    *testing.T
	f    *fixture
	term *harness.Term
	pid  int
}

// perfOpen fills a session with turns, then opens sxh on it at sz.
func perfOpen(t *testing.T, sz size, turns int) *perfRun {
	t.Helper()
	perfEnabled(t)
	f := newFixture(t, harness.DaemonOptions{Provider: harness.FakeScript(perfScript(t)), Rules: []harness.Rule{harness.Allow("Bash")}})
	s := newSDKSession(t, f.d)
	start := time.Now()
	for i := 0; i < turns; i++ {
		s.turnStatus(s.submit(fmt.Sprintf("perf turn %d", i)))
	}
	t.Logf("session of %d turns built in %v", turns, time.Since(start).Round(time.Millisecond))
	// As f.open, with full motion (the default outside the scenarios)
	// and room for a long run. SXH_PERF_STRACE=<file> runs sxh under
	// strace (read/write/epoll with timestamps) to see where a key's
	// time goes.
	writeTUIConfig(t, f.home)
	bin := harness.TUIBinary(t)
	cmd := harness.Command{Path: bin, Args: tuiArgs(f.d, resumeArgs(s.id)...),
		Env: append(tuiEnv(f.d, f.home), "SXH_TUI_MOTION=full"), Dir: f.workspace}
	if out := os.Getenv("SXH_PERF_STRACE"); out != "" {
		cmd.Args = append([]string{"-f", "-tt", "-e", "trace=read,write", "-o", out, bin}, cmd.Args...)
		cmd.Path = "/usr/bin/strace"
	}
	opened := time.Now()
	term := harness.Open(t, harness.Options{Command: cmd, Cols: sz.cols, Rows: sz.rows, HardTimeout: 20 * time.Minute})
	waitReady(term)
	ready := time.Since(opened)
	pid := tuiPID(t, bin, f.d.Socket)
	if pid == 0 {
		t.Fatal("sxh process not found")
	}
	// PERF-HIST-05: the resume of the session, to the first ready
	// screen, and what the process holds then.
	cpu, _ := procCPU(pid)
	t.Logf("PERF resume %dx%d, %d turns: ready in %v, %v CPU, %s", sz.cols, sz.rows, turns,
		ready.Round(time.Millisecond), cpu, procRSS(pid))
	return &perfRun{t: t, f: f, term: term, pid: pid}
}

// procRSS is the resident and peak resident memory of a process.
func procRSS(pid int) string {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		return "rss unknown"
	}
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "VmRSS:") || strings.HasPrefix(l, "VmHWM:") {
			out = append(out, strings.Join(strings.Fields(l), " "))
		}
	}
	return strings.Join(out, ", ")
}

func perfTurns() int {
	if n, err := strconv.Atoi(os.Getenv("SXH_PERF_TURNS")); err == nil && n > 0 {
		return n
	}
	return 150
}

func pct(ds []time.Duration, p float64) time.Duration {
	s := append([]time.Duration(nil), ds...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	return s[min(int(float64(len(s))*p), len(s)-1)]
}

// keyLatency types n characters, one at a time, and times each from the
// write to the first output byte and to the screen showing the draft.
func (r *perfRun) keyLatency(n int) (firstByte, onScreen []time.Duration) {
	// The machine's own scheduling delay: a 33 ms ticker in this
	// process, late by this much, delays sxh's frames the same way.
	stop := make(chan struct{})
	lateness := make(chan []time.Duration)
	go func() {
		tk := time.NewTicker(33 * time.Millisecond)
		defer tk.Stop()
		prev := time.Now()
		var late []time.Duration
		for {
			select {
			case <-stop:
				lateness <- late
				return
			case <-tk.C:
				t := time.Now()
				late = append(late, t.Sub(prev)-33*time.Millisecond)
				prev = t
			}
		}
	}()
	defer func() {
		close(stop)
		if l := <-lateness; len(l) > 0 {
			r.t.Logf("PERF machine baseline: a 33 ms ticker in the test process was late by p50 %v p95 %v", pct(l, .5), pct(l, .95))
		}
	}()
	typed := ""
	for i := 0; i < n; i++ {
		before := len(r.term.Terminal().Output())
		c := string(rune('a' + i%26))
		typed += c
		want := typed[max(len(typed)-8, 0):]
		start := time.Now()
		if err := r.term.Terminal().Type(c); err != nil {
			r.t.Fatal(err)
		}
		var fb time.Duration
		for time.Since(start) < 5*time.Second {
			if fb == 0 && len(r.term.Terminal().Output()) > before {
				fb = time.Since(start)
			}
			if fb != 0 && strings.Contains(r.term.Terminal().Screen().String(), want) {
				break
			}
			time.Sleep(200 * time.Microsecond)
		}
		firstByte = append(firstByte, fb)
		onScreen = append(onScreen, time.Since(start))
		time.Sleep(30 * time.Millisecond)
	}
	for range typed {
		_ = r.term.Terminal().Send(harness.KeyBackspace)
	}
	return firstByte, onScreen
}

// TestPerfIdleCPU: a quiet sxh over a long session, 60 s (SXH_PERF_IDLE
// seconds), nothing typed: CPU used and bytes written.
func TestPerfIdleCPU(t *testing.T) {
	for _, sz := range []size{{cols: 120, rows: 40}, {cols: 250, rows: 70}} {
		t.Run(fmt.Sprintf("%dx%d", sz.cols, sz.rows), func(t *testing.T) {
			r := perfOpen(t, sz, perfTurns())
			r.term.Terminal().WaitStable(time.Second, 10*time.Second)
			secs := 60
			if n, err := strconv.Atoi(os.Getenv("SXH_PERF_IDLE")); err == nil && n > 0 {
				secs = n
			}
			c0, _ := procCPU(r.pid)
			b0 := len(r.term.Terminal().Output())
			time.Sleep(time.Duration(secs) * time.Second)
			c1, _ := procCPU(r.pid)
			b1 := len(r.term.Terminal().Output())
			t.Logf("PERF idle %dx%d: %v CPU in %ds (%.2f%%), %d bytes written", sz.cols, sz.rows, c1-c0, secs,
				100*(c1-c0).Seconds()/float64(secs), b1-b0)
		})
	}
}

// TestPerfStreamAndType: a fast stream (250 deltas/s, ~25 KB) into a
// long session: CPU, bytes per second, and keystroke echo while it
// streams and when idle.
func TestPerfStreamAndType(t *testing.T) {
	for _, sz := range []size{{cols: 120, rows: 40}, {cols: 250, rows: 70}} {
		t.Run(fmt.Sprintf("%dx%d", sz.cols, sz.rows), func(t *testing.T) {
			r := perfOpen(t, sz, perfTurns())
			r.term.Terminal().WaitStable(time.Second, 10*time.Second)

			fb, on := r.keyLatency(40)
			t.Logf("PERF idle typing %dx%d: first byte p50 %v p95 %v; echo p50 %v p95 %v", sz.cols, sz.rows,
				pct(fb, .5), pct(fb, .95), pct(on, .5), pct(on, .95))
			r.term.Terminal().WaitStable(300*time.Millisecond, 5*time.Second)

			c0, _ := procCPU(r.pid)
			b0 := len(r.term.Terminal().Output())
			start := time.Now()
			_ = r.term.Terminal().Type("perf stream now")
			_ = r.term.Terminal().Send(harness.KeyEnter)
			time.Sleep(500 * time.Millisecond)
			sfb, sos := r.keyLatency(30)
			if _, err := r.term.Terminal().WaitFor("Paragraph 149", 3*time.Minute); err != nil {
				t.Fatalf("the stream did not finish: %v", err)
			}
			el := time.Since(start)
			c1, _ := procCPU(r.pid)
			b1 := len(r.term.Terminal().Output())
			t.Logf("PERF stream %dx%d: %v wall, %v CPU (%.0f%% of a core), %d bytes (%.0f KB/s)", sz.cols, sz.rows,
				el.Round(time.Millisecond), c1-c0, 100*(c1-c0).Seconds()/el.Seconds(), b1-b0, float64(b1-b0)/1024/el.Seconds())
			t.Logf("PERF typing while streaming %dx%d: first byte p50 %v p95 %v; echo p50 %v p95 %v", sz.cols, sz.rows,
				pct(sfb, .5), pct(sfb, .95), pct(sos, .5), pct(sos, .95))
		})
	}
}

// TestPerfKeyEcho: keystroke echo on an idle sxh over a long session.
func TestPerfKeyEcho(t *testing.T) {
	for _, sz := range []size{{cols: 120, rows: 40}, {cols: 250, rows: 70}} {
		t.Run(fmt.Sprintf("%dx%d", sz.cols, sz.rows), func(t *testing.T) {
			r := perfOpen(t, sz, perfTurns())
			r.term.Terminal().WaitStable(time.Second, 10*time.Second)
			fb, on := r.keyLatency(60)
			t.Logf("PERF idle typing %dx%d: first byte p50 %v p95 %v; echo p50 %v p95 %v", sz.cols, sz.rows,
				pct(fb, .5), pct(fb, .95), pct(on, .5), pct(on, .95))
		})
	}
}
