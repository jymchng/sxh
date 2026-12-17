package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

// PERF-GUARD-11: the perf workflow's parsers and comparison. These are
// fast, deterministic unit tests (they run no benchmark).

func TestParseBenchMedianAndKinds(t *testing.T) {
	out := `goos: linux
goarch: amd64
pkg: github.com/sxh-io/sxh/internal/tui/app
cpu: Intel(R) Xeon(R) CPU
BenchmarkPerfAppKeypress-8   	      60	    100000 ns/op	     90000 cpu-ns/op	    2048 B/op	      12 allocs/op
BenchmarkPerfAppKeypress-8   	      60	    300000 ns/op	     70000 cpu-ns/op	    2048 B/op	      12 allocs/op
BenchmarkPerfAppKeypress-8   	      60	    200000 ns/op	     80000 cpu-ns/op	    2048 B/op	      12 allocs/op
BenchmarkPerfAppSlashMenu/items=5-8 	 10	  5000 ns/op	  42.00 commands
PASS
pkg: github.com/sxh-io/sxh/internal/server
BenchmarkDeltaFrame/compact-8   	 1000	  812.5 ns/op	  96.00 B/frame	  1 allocs/op
ok  	github.com/sxh-io/sxh/internal/server	1.2s
`
	m := ParseBench(strings.NewReader(out), "bench-app")
	k := m["bench:internal/tui/app.BenchmarkPerfAppKeypress ns/op"]
	if k.Value != 200000 || k.Min != 100000 || k.Max != 300000 || k.N != 3 || k.Kind != KindTime {
		t.Fatalf("ns/op = %+v", k)
	}
	if c := m["bench:internal/tui/app.BenchmarkPerfAppKeypress cpu-ns/op"]; c.Value != 80000 || c.Kind != KindCPU {
		t.Fatalf("cpu-ns/op = %+v", c)
	}
	if a := m["bench:internal/tui/app.BenchmarkPerfAppKeypress allocs/op"]; a.Value != 12 || a.Kind != KindAllocs {
		t.Fatalf("allocs/op = %+v", a)
	}
	if b := m["bench:internal/server.BenchmarkDeltaFrame/compact B/frame"]; b.Value != 96 || b.Kind != KindBytes {
		t.Fatalf("B/frame = %+v (keys %v)", b, keys(m))
	}
	if c := m["bench:internal/tui/app.BenchmarkPerfAppSlashMenu/items=5 commands"]; c.Value != 42 || c.Kind != KindCount {
		t.Fatalf("commands = %+v", c)
	}
	if len(m) != 9 {
		t.Fatalf("got %d metrics: %v", len(m), keys(m))
	}
}

func TestBenchKind(t *testing.T) {
	for unit, want := range map[string]string{
		"ns/op": KindTime, "ns/delta": KindTime, "slice-thread-ns": KindTime, "slice-thread-p50-ns": KindTime,
		"bus-p99-µs": KindTime, "ms/op": KindTime, "cpu-ns/op": KindCPU, "cpu-ns/delta": KindCPU, "slice-cpu-ns": KindCPU,
		"B/op": KindBytes, "B/frame": KindBytes, "allocs/op": KindAllocs, "MB/s": KindCount, "commands": KindCount, "slices/op": KindCount,
	} {
		if got := benchKind(unit); got != want {
			t.Errorf("benchKind(%q) = %s, want %s", unit, got, want)
		}
	}
}

func keys(m map[string]Metric) []string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	return ks
}

// jsonLines turns (test, output) pairs into go test -json output.
func jsonLines(t *testing.T, pkg string, pairs ...[2]string) []byte {
	t.Helper()
	var b bytes.Buffer
	for _, p := range pairs {
		ev := map[string]string{"Action": "output", "Package": pkg, "Test": p[0], "Output": p[1] + "\n"}
		if strings.HasPrefix(p[1], "!") { // an action
			ev = map[string]string{"Action": p[1][1:], "Package": pkg, "Test": p[0]}
		}
		raw, _ := json.Marshal(ev)
		b.Write(append(raw, '\n'))
	}
	return b.Bytes()
}

func TestParseProbeLogLines(t *testing.T) {
	tt := "TestPerfStreamAndType/120x40"
	raw := jsonLines(t, "github.com/sxh-io/sxh/tests/tui",
		[2]string{tt, "=== RUN   " + tt},
		[2]string{tt, "    perf_e2e_test.go:164: PERF resume 120x40, 150 turns: ready in 1.25s, 310ms CPU, VmRSS: 51200 kB, VmHWM: 61440 kB"},
		[2]string{tt, "    perf_e2e_test.go:301: PERF idle typing 120x40: first byte p50 3.2ms p95 8ms; echo p50 20ms p95 41.5ms"},
		[2]string{tt, "    perf_e2e_test.go:318: PERF stream 120x40: 5.2s wall, 1.3s CPU (25% of a core), 12345 bytes (2 KB/s)"},
		[2]string{tt, "    perf_e2e_test.go:229: PERF machine baseline: a 33 ms ticker in the test process was late by p50 1.5ms p95 4ms"},
		[2]string{tt, "    harness.go:12: started daemon in 2.5s"},
		[2]string{tt, "!pass"},
	)
	m, lines := ParseProbeJSON(bytes.NewReader(raw), "probe-tui", regexp.MustCompile("perf"))
	scope := "probe:tests/tui." + tt + " | "
	want := map[string]struct {
		v    float64
		kind string
	}{
		scope + "PERF resume 120x40, 150 turns | ready in [ms]":                           {1250, KindWall},
		scope + "PERF resume 120x40, 150 turns | CPU [ms]":                                {310, KindCPU},
		scope + "PERF resume 120x40, 150 turns | VmRSS [kB]":                              {51200, KindBytes},
		scope + "PERF idle typing 120x40 | first byte p50 [ms]":                           {3.2, KindWall},
		scope + "PERF idle typing 120x40 | first byte p95 [ms]":                           {8, KindWall},
		scope + "PERF idle typing 120x40 | echo p95 [ms]":                                 {41.5, KindWall},
		scope + "PERF stream 120x40 | wall [ms]":                                          {5200, KindWall},
		scope + "PERF stream 120x40 | CPU [ms]":                                           {1300, KindCPU},
		scope + "PERF stream 120x40 | of a core [%]":                                      {25, KindCPU},
		scope + "PERF stream 120x40 | [bytes]":                                            {12345, KindBytes},
		scope + "PERF stream 120x40 | [KB/s]":                                             {2, KindBytes},
		scope + "PERF machine baseline | ticker in the test process was late by p50 [ms]": {1.5, KindWall},
	}
	for k, w := range want {
		got, ok := m[k]
		if !ok {
			t.Errorf("missing %q", k)
			continue
		}
		if got.Value != w.v || got.Kind != w.kind {
			t.Errorf("%q = %v %s, want %v %s", k, got.Value, got.Kind, w.v, w.kind)
		}
	}
	for k := range m {
		if strings.Contains(k, "started daemon") {
			t.Errorf("a harness line was parsed: %q", k)
		}
	}
	if len(lines) != 4 {
		t.Errorf("lines = %q", lines)
	}
	if t.Failed() {
		t.Logf("keys: %q", keys(m))
	}
}

func TestParseProbeContinuationAndLabelParens(t *testing.T) {
	tt := "TestWirePerfSnapshot/1000"
	raw := jsonLines(t, "github.com/sxh-io/sxh/internal/tui/daemonlink",
		[2]string{tt, "    wire_perf_bench_test.go:538: 1000 items (seeded in 3.2s): link.Attach n=5 p50=12ms p95=20ms p99=20ms max=21ms, items 200, last attach wire in 4096 B / 7 frames"},
		[2]string{tt, "        session.get                     2  n=2 p50=1ms p95=2ms p99=2ms max=2ms"},
		[2]string{tt, "--- PASS: " + tt + " (4.00s)"},
	)
	m, _ := ParseProbeJSON(bytes.NewReader(raw), "probe-wire-snapshot", regexp.MustCompile("perf"))
	scope := "probe:internal/tui/daemonlink." + tt + " | 1000 items | "
	for k, v := range map[string]float64{
		scope + "seeded in [ms]":          3200,
		scope + "link.Attach n":           5,
		scope + "link.Attach p50 [ms]":    12,
		scope + "link.Attach max [ms]":    21,
		scope + "items":                   200,
		scope + "last attach wire in [B]": 4096,
		scope + "frames":                  7,
		"probe:internal/tui/daemonlink." + tt + " | 1000 items / session.get | value":    2,
		"probe:internal/tui/daemonlink." + tt + " | 1000 items / session.get | p50 [ms]": 1,
		"probe:internal/tui/daemonlink." + tt + " | 1000 items / session.get | n":        2,
	} {
		key := k
		got, ok := m[key]
		if !ok {
			t.Errorf("missing %q", key)
			continue
		}
		if got.Value != v {
			t.Errorf("%q = %v, want %v", key, got.Value, v)
		}
	}
	if t.Failed() {
		t.Logf("keys: %q", keys(m))
	}
}

func TestProbeFailedAndSkipped(t *testing.T) {
	raw := jsonLines(t, "p", [2]string{"TestA", "!skip"}, [2]string{"TestB", "!skip"})
	if !probeSkipped(raw) {
		t.Fatal("all skipped not seen")
	}
	raw = jsonLines(t, "p", [2]string{"TestA/x", "!fail"}, [2]string{"TestA", "!fail"}, [2]string{"TestB", "!pass"})
	if probeSkipped(raw) {
		t.Fatal("a run probe seen as skipped")
	}
	if f := probeFailed(raw); len(f) != 2 {
		t.Fatalf("failed = %v", f)
	}
}

func TestParseRunbenchAndRPCProbe(t *testing.T) {
	rb := "sxh-version                              wall ms min    41.0 med    55.5 p90    70.2 | cpu ms min    30.1 med    35.0 | rss MiB  20.5  (n=20, load 1.2)\n"
	m := ParseRunbench(strings.NewReader(rb), "sxh-version")
	if v := m["tool:sxh-version.sxh-version cpu med [ms]"]; v.Value != 35 || v.Kind != KindCPU {
		t.Fatalf("cpu med = %+v (%v)", v, keys(m))
	}
	if v := m["tool:sxh-version.sxh-version wall p90 [ms]"]; v.Value != 70.2 || v.Kind != KindWall {
		t.Fatalf("wall p90 = %+v", v)
	}
	rp := "session.create              12.3 ms (new session ses_1)\nsettings.get             min     1.0 med     2.5 max     4.0 ms      8123 B\n"
	m = ParseRPCProbe(strings.NewReader(rp), "rpcprobe-attach")
	if v := m["tool:rpcprobe-attach.settings.get med [ms]"]; v.Value != 2.5 {
		t.Fatalf("med = %+v (%v)", v, keys(m))
	}
	if v := m["tool:rpcprobe-attach.settings.get response [B]"]; v.Value != 8123 || v.Kind != KindBytes {
		t.Fatalf("size = %+v", v)
	}
}

func TestParseDaemonload(t *testing.T) {
	out := `# daemon pid 1 dir /tmp/x
# healthy after 120.5 ms
# session ses_1
turn	pre_ms	tool_gap_p50_ms	tool_gap_max_ms	tail_ms	total_ms	req_kb_last	cpu_ms	cpu_us_per_tok	rss_mb	goroutines
1	30.0	10.0	20.0	5.0	300.0	12	100	250	40.0	30
2	20.0	8.0	15.0	4.0	250.0	13	80	200	41.0	30
3	25.0	9.0	16.0	4.5	260.0	14	90	225	42.0	31
# pre-request ms: p50 25.0 p95 30.0 max 30.0
# statements of the last turn:
total statements 40, total ms 3.5, tx begins 5, prepares 0
    10     1.0ms  SELECT 1
# events: turn.completed=3 message.delta=1200
# idle 2s: cpu 10 ms (0.50%), rss 42.0 MB, goroutines 30
# statements while idle:
total statements 0, total ms 0.0, tx begins 0, prepares 0
`
	m := ParseDaemonload(strings.NewReader(out), "daemonload-tools")
	s := "tool:daemonload-tools | "
	for k, v := range map[string]float64{
		s + "turns | pre_ms median":                          25,
		s + "turns | cpu_ms median":                          90,
		s + "turns | tool_gap_p50_ms median":                 9,
		s + "pre-request ms | p50 [ms]":                      25,
		s + "pre-request ms | p95 [ms]":                      30,
		s + "statements of the last turn | total statements": 40,
		s + "statements of the last turn | tx begins":        5,
		s + "statements of the last turn | total ms [ms]":    3.5,
		s + "statements while idle | total statements":       0,
		s + "events | turn.completed":                        3,
		s + "idle 2s | cpu [ms]":                             10,
		s + "healthy after [ms]":                             120.5,
	} {
		got, ok := m[k]
		if !ok {
			t.Errorf("missing %q", k)
			continue
		}
		if got.Value != v {
			t.Errorf("%q = %v, want %v", k, got.Value, v)
		}
	}
	if c := m[s+"turns | cpu_ms median"]; c.Kind != KindCPU || c.N != 3 || c.Min != 80 {
		t.Errorf("cpu_ms = %+v", c)
	}
	if t.Failed() {
		t.Logf("keys: %q", keys(m))
	}
}

func TestCompareScalesByMachineFactorAndFlags(t *testing.T) {
	res := &Results{Profile: "full", Machine: Machine{Factor: 2000}, Metrics: map[string]Metric{
		"bench:a cpu-ns/op":   {Value: 2_000_000, Unit: "cpu-ns/op", Kind: KindCPU, Source: "bench"}, // same speed once scaled
		"bench:b ns/op":       {Value: 4_000_000, Unit: "ns/op", Kind: KindTime, Source: "bench"},    // +100 % after scaling
		"bench:c allocs/op":   {Value: 100, Unit: "allocs/op", Kind: KindAllocs, Source: "bench"},    // -50 %
		"bench:d allocs/op":   {Value: 3, Unit: "allocs/op", Kind: KindAllocs, Source: "bench"},      // +50 % but under the floor
		"probe:x | items":     {Value: 500, Kind: KindCount, Source: "probe"},                        // workload
		"probe:x | echo [ms]": {Value: 30, Unit: "ms", Kind: KindWall, Source: "probe"},              // +20 %: under 50 %
		"bench:new allocs/op": {Value: 1, Unit: "allocs/op", Kind: KindAllocs, Source: "bench"},
		"bench:e MB/s":        {Value: 5, Unit: "MB/s", Kind: KindCount, Source: "bench"}, // throughput halved
	}}
	hist := []HistoryEntry{
		{Profile: "quick", Factor: 1, Values: map[string]float64{"bench:b ns/op": 1}}, // other profile: ignored
		{Profile: "full", Factor: 1000, Values: map[string]float64{"bench:a cpu-ns/op": 1_000_000, "bench:b ns/op": 1_000_000, "bench:c allocs/op": 200, "bench:d allocs/op": 2, "probe:x | items": 200, "probe:x | echo [ms]": 25, "bench:e MB/s": 10}},
	}
	th := Thresholds{BenchTime: 0.25, BenchExact: 0.10, ProbeTime: 0.5, ProbeExact: 0.25}
	rows := Compare(res, hist, 5, th)
	got := map[string]string{}
	for _, r := range rows {
		got[r.Key] = r.Status
	}
	want := map[string]string{
		"bench:a cpu-ns/op": "same", "bench:b ns/op": "regression", "bench:c allocs/op": "improvement",
		"bench:d allocs/op": "same", "probe:x | items": "changed", "probe:x | echo [ms]": "same", "bench:new allocs/op": "new", "bench:e MB/s": "regression",
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("%s: %s, want %s", k, got[k], w)
		}
	}
	for _, r := range rows {
		if r.Key == "bench:b ns/op" && (r.Baseline != 2_000_000 || r.Change != 1) {
			t.Errorf("b: baseline %v change %v", r.Baseline, r.Change)
		}
	}
}

func TestCompareUsesTheMedianOfTheWindow(t *testing.T) {
	res := &Results{Profile: "full", Machine: Machine{Factor: 1}, Metrics: map[string]Metric{
		"bench:a ns/op": {Value: 1000, Unit: "ns/op", Kind: KindTime, Source: "bench"},
	}}
	var hist []HistoryEntry
	for _, v := range []float64{9999, 1000, 1000, 5000, 1000, 1000} { // the oldest falls out of a window of 5
		hist = append(hist, HistoryEntry{Profile: "full", Factor: 1, Values: map[string]float64{"bench:a ns/op": v}})
	}
	rows := Compare(res, hist, 5, Thresholds{BenchTime: 0.25})
	if rows[0].Baseline != 1000 || rows[0].Runs != 5 || rows[0].Status != "same" {
		t.Fatalf("row = %+v", rows[0])
	}
}

func TestSummaryAndHistory(t *testing.T) {
	res := &Results{Profile: "quick", Commit: "0123456789abcdef", Ref: "main", Started: time.Unix(0, 0).UTC(), Finished: time.Unix(60, 0).UTC(),
		Machine: Machine{Factor: 1000, FactorBench: "calib"},
		Steps:   []StepResult{{Name: "bench-a", Kind: StepBench, OK: true, Metrics: 1}, {Name: "probe-b", Kind: StepProbe, Error: "failed: TestB"}},
		Metrics: map[string]Metric{"bench:a|b ns/op": {Value: 2000, Unit: "ns/op", Kind: KindTime, Source: "bench", N: 1}}}
	hist := []HistoryEntry{{Profile: "quick", Factor: 1000, Values: map[string]float64{"bench:a|b ns/op": 1000}}}
	rows := Compare(res, hist, 5, Thresholds{BenchTime: 0.25})
	var b bytes.Buffer
	WriteSummary(&b, res, hist, rows, 5, Thresholds{BenchTime: 0.25})
	s := b.String()
	for _, want := range []string{"# sxh perf: 0123456789ab (main), profile quick", "**1 regression(s)", "| bench:a\\|b ns/op | time | 1000 ns/op | 2000 ns/op | +100.0% |", "**failed**: failed: TestB", "this runner is 1.00×"} {
		if !strings.Contains(s, want) {
			t.Errorf("summary lacks %q:\n%s", want, s)
		}
	}
	e := entryOf(res)
	if e.Values["bench:a|b ns/op"] != 2000 || e.Factor != 1000 {
		t.Fatalf("entry = %+v", e)
	}
}

func TestSuiteProfiles(t *testing.T) {
	full := selectSteps(suite(profiles["full"]), profiles["full"], nil)
	quick := selectSteps(suite(profiles["quick"]), profiles["quick"], nil)
	if len(quick) >= len(full) || full[0].Name != "calibrate" || quick[0].Name != "calibrate" {
		t.Fatalf("full %d steps, quick %d", len(full), len(quick))
	}
	seen := map[string]bool{}
	for _, st := range full {
		if seen[st.Name] {
			t.Errorf("duplicate step %s", st.Name)
		}
		seen[st.Name] = true
		if st.Kind == StepBench && !strings.Contains(strings.Join(st.Args, " "), "-run ^$") {
			t.Errorf("%s runs tests too", st.Name)
		}
	}
	only := selectSteps(suite(profiles["full"]), profiles["full"], regexp.MustCompile("^probe-tui"))
	if len(only) < 2 || only[0].Name != "calibrate" {
		t.Fatalf("only = %v", only)
	}
}

// TestPerfWorkflowShape: the perf workflow runs only on demand
// (owner 2026-12-17: no nightly schedule; never on push or pull requests, so ci's time is unchanged),
// with read-only permissions, and uploads its results.
func TestPerfWorkflowShape(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", ".github", "workflows", "perf.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var wf struct {
		On          map[string]any    `yaml:"on"`
		Permissions map[string]string `yaml:"permissions"`
		Jobs        map[string]struct {
			Steps []struct {
				Uses string            `yaml:"uses"`
				Run  string            `yaml:"run"`
				With map[string]string `yaml:"with"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(raw, &wf); err != nil {
		t.Fatal(err)
	}
	var triggers []string
	for k := range wf.On {
		triggers = append(triggers, k)
	}
	sort.Strings(triggers)
	if strings.Join(triggers, ",") != "workflow_dispatch" {
		t.Fatalf("triggers = %v, want workflow_dispatch only", triggers)
	}
	for k, v := range wf.Permissions {
		if v != "read" {
			t.Errorf("permission %s: %s, want read", k, v)
		}
	}
	var runs, uploads []string
	for _, j := range wf.Jobs {
		for _, s := range j.Steps {
			runs = append(runs, s.Run)
			if strings.HasPrefix(s.Uses, "actions/upload-artifact") {
				uploads = append(uploads, s.With["name"])
			}
		}
	}
	all := strings.Join(runs, "\n")
	for _, want := range []string{"perfsuite run", "perfsuite report", "fetch-baseline.sh", "GITHUB_STEP_SUMMARY"} {
		if !strings.Contains(all, want) {
			t.Errorf("no step runs %q", want)
		}
	}
	if len(uploads) != 1 || uploads[0] != "perf-results" {
		t.Errorf("uploads = %v, want perf-results (fetch-baseline.sh downloads it)", uploads)
	}
	fb, err := os.ReadFile(filepath.Join("..", "fetch-baseline.sh"))
	if err != nil || !strings.Contains(string(fb), "-n perf-results") || !strings.Contains(string(fb), "--workflow perf.yml") {
		t.Errorf("fetch-baseline.sh does not download perf-results of perf.yml: %v", err)
	}
}
