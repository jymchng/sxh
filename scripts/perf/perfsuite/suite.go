package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// Step kinds: how a step's output is parsed.
const (
	StepBench      = "bench"      // go test -bench (text)
	StepProbe      = "probe"      // go test -json -v with SXH_PERF=1
	StepRunbench   = "runbench"   // scripts/perf/runbench.py
	StepRPCProbe   = "rpcprobe"   // scripts/perf/rpcprobe.py
	StepDaemonload = "daemonload" // scripts/perf/daemonload
)

// Step is one command of the suite.
type Step struct {
	Name    string
	Kind    string
	Args    []string // the command; {bin}, {home}, {ws}, {sock}, {ovl} and {port} are filled in
	Env     []string
	Timeout time.Duration
	Quick   bool // part of the quick profile
	Daemon  bool // needs the warm daemon of the scratch HOME
}

// Profile scales the suite: the full one runs every step, the quick one
// checks the workflow and the parsers in a few minutes.
type Profile struct {
	Name      string
	Count     int    // -count of the benchmarks
	BenchTime string // "" keeps each step's own -benchtime
	ProbeEnv  []string
	Runs      int // runbench measured runs
	Turns     int // daemonload measured turns
	Idle      string
}

var profiles = map[string]Profile{
	"full":  {Name: "full", Count: 5, Runs: 20, Turns: 20, Idle: "20s"},
	"quick": {Name: "quick", Count: 1, BenchTime: "1x", Runs: 3, Turns: 3, Idle: "2s", ProbeEnv: []string{"SXH_PERF_TURNS=10", "SXH_PERF_IDLE=3", "SXH_PERF_CHUNKS=400", "SXH_PERF_ITEMS=500"}},
}

const calibrate = "^BenchmarkWireCalibrate$"

// suite lists every benchmark and probe the perf workflow runs. The
// benchmarks are the study benchmarks (PERF-GUARD-10, docs/perf/results
// "Reproduce" sections); the probes are the SXH_PERF=1 scenarios.
func suite(p Profile) []Step {
	bench := func(name, pkg, pattern, benchtime string, quick bool, extra ...string) Step {
		bt := benchtime
		if p.BenchTime != "" {
			bt = p.BenchTime
		}
		args := []string{"go", "test", "-run", "^$", "-bench", pattern, "-benchmem", "-count", fmt.Sprint(p.Count), "-timeout", "60m"}
		if bt != "" {
			args = append(args, "-benchtime", bt)
		}
		args = append(args, extra...)
		return Step{Name: name, Kind: StepBench, Args: append(args, pkg), Timeout: 70 * time.Minute, Quick: quick}
	}
	probe := func(name, pkg, run string, env []string, quick bool) Step {
		env = append(append([]string{"SXH_PERF=1"}, env...), p.ProbeEnv...)
		return Step{Name: name, Kind: StepProbe, Args: []string{"go", "test", "-json", "-v", "-count", "1", "-timeout", "40m", "-run", run, pkg},
			Env: env, Timeout: 45 * time.Minute, Quick: quick}
	}
	calib := bench("calibrate", "./internal/tui/daemonlink", calibrate, "200ms", true)
	if p.BenchTime != "" { // even the quick profile needs a steady factor
		calib = Step{Name: calib.Name, Kind: StepBench, Args: []string{"go", "test", "-run", "^$", "-bench", calibrate, "-count", "3", "-benchtime", "100ms", "./internal/tui/daemonlink"}, Timeout: 10 * time.Minute, Quick: true}
	}
	runbench := func(name string, args ...string) Step {
		return Step{Name: name, Kind: StepRunbench, Args: append([]string{"python3", "scripts/perf/runbench.py", "-n", fmt.Sprint(p.Runs), "-w", "2", "--name", name, "--"}, args...),
			Timeout: 20 * time.Minute, Quick: true, Daemon: true}
	}
	env := []string{"env", "-i", "HOME={home}", "PATH={bin}:/usr/bin:/bin", "TERM=xterm-256color"}
	dl := func(name string, quick bool, args ...string) Step {
		return Step{Name: name, Kind: StepDaemonload, Args: append([]string{"{ovl}/daemonload", "-daemon", "{ovl}/sxh-daemon-count", "-pprof", "127.0.0.1:{port}", "-every", "1"}, args...),
			Timeout: 30 * time.Minute, Quick: quick}
	}
	turns := fmt.Sprint(p.Turns)
	return []Step{
		calib,

		// Study benchmarks.
		bench("bench-transcript", "./internal/tui/transcript", "Perf|Hist", "30x", true),
		bench("bench-app", "./internal/tui/app", "PerfApp|StreamDeltas|Keypress10k", "60x", true),
		bench("bench-wire", "./internal/tui/daemonlink", "Wire", "200ms", true, "-skip", calibrate), // the factor comes from the calibrate step only
		bench("bench-server", "./internal/server", ".", "", true),
		bench("bench-client", "./pkg/client", ".", "", true),
		bench("bench-sqlite", "./internal/storage/sqlite", ".", "", true),
		bench("bench-agent", "./internal/runtime/agent", ".", "", true),
		bench("bench-history", "./internal/history", ".", "", true),
		bench("bench-boot", "./internal/application/bootbench", "BenchmarkDaemon", "10x", true),
		bench("bench-dispatcher", "./internal/events/dispatcher", ".", "", true),
		bench("bench-actor", "./internal/actor/runtime", ".", "", true),
		bench("bench-mods", "./internal/mods/host", ".", "", true),

		// SXH_PERF=1 probes: in-process wire and history.
		probe("probe-wire-flood", "./internal/tui/daemonlink", "^TestWirePerfStream$", nil, true),
		probe("probe-wire-paced", "./internal/tui/daemonlink", "^TestWirePerfStream$", []string{"SXH_PERF_CHUNKS=1500", "SXH_PERF_DELAY_MS=2", "SXH_PERF_RECORD=0"}, false),
		probe("probe-wire-snapshot", "./internal/tui/daemonlink", "^TestWirePerfSnapshot$", nil, false),
		probe("probe-wire-handlers", "./internal/tui/daemonlink", "^TestWirePerfHandlers$", nil, true),
		probe("probe-wire-hol", "./internal/tui/daemonlink", "^TestWirePerfHeadOfLine$", nil, true),
		probe("probe-hist-attach", "./internal/tui/daemonlink", "^TestHistPerfAttach$", nil, false),
		probe("probe-app-keyecho", "./internal/tui/app", "^TestPerfL2KeyEcho$", nil, true),

		// SXH_PERF=1 probes: the real sxh binary in a pty (the default
		// 150 turns, 750 items, and 1,000 items as in phase 0-2).
		probe("probe-tui-stream", "./tests/tui", "^TestPerfStreamAndType$", nil, true),
		probe("probe-tui-stream-1000", "./tests/tui", "^TestPerfStreamAndType$/^120x40$", []string{"SXH_PERF_TURNS=200"}, false),
		probe("probe-tui-keyecho", "./tests/tui", "^TestPerfKeyEcho$", nil, false),
		probe("probe-tui-idle", "./tests/tui", "^TestPerfIdleCPU$", []string{"SXH_PERF_IDLE=30"}, true),

		// Start-up and headless (research/startup.md §6.2, §6.5).
		runbench("sxh-version", append(env, "{bin}/sxh", "--version")...),
		runbench("sxh-p-hello", append(env, "sh", "-c", "cd {ws} && sxh -p hello </dev/null")...),
		{Name: "rpcprobe-attach", Kind: StepRPCProbe, Args: []string{"python3", "scripts/perf/rpcprobe.py", "--socket", "{sock}", "--workspace", "{ws}", "-n", fmt.Sprint(max(p.Runs/2, 3))},
			Timeout: 10 * time.Minute, Quick: true, Daemon: true},

		// Daemon load (research/daemon.md): tool-call gap, CPU per turn
		// and per token, SQL statements per turn and while idle.
		dl("daemonload-tools", true, "-turns", turns, "-tools", "5", "-tokens", "400", "-outbytes", "4000", "-idle", p.Idle),
		dl("daemonload-tokens", false, "-turns", turns, "-tools", "0", "-tokens", "5000"),
		dl("daemonload-long", false, "-seedturns", "25", "-seedtools", "20", "-turns", turns, "-tools", "5", "-ctxprobe", "10", "-nocompact"),
	}
}

// StepResult is what one step did.
type StepResult struct {
	Name     string   `json:"name"`
	Kind     string   `json:"kind"`
	Command  string   `json:"command"`
	OK       bool     `json:"ok"`
	Error    string   `json:"error,omitempty"`
	WallSec  float64  `json:"wall_s"`
	CPUSec   float64  `json:"cpu_s"` // user+sys of the step's processes
	LoadFrom float64  `json:"load1_before"`
	LoadTo   float64  `json:"load1_after"`
	Log      string   `json:"log"`
	Metrics  int      `json:"metrics"`
	Lines    []string `json:"probe_lines,omitempty"`
}

// Machine describes the runner.
type Machine struct {
	CPU          string  `json:"cpu"`
	CPUs         int     `json:"cpus"`
	GOOS         string  `json:"goos"`
	GOARCH       string  `json:"goarch"`
	Go           string  `json:"go"`
	Factor       float64 `json:"factor_ns"` // BenchmarkWireCalibrate ns/op (median)
	FactorBench  string  `json:"factor_bench"`
	LoadStart    float64 `json:"load1_start"`
	LoadEnd      float64 `json:"load1_end"`
	PtyBaselineM float64 `json:"pty_ticker_late_p50_ms,omitempty"`
}

// Results is results.json.
type Results struct {
	Schema   int               `json:"schema"`
	Profile  string            `json:"profile"`
	Commit   string            `json:"commit"`
	Ref      string            `json:"ref"`
	RunID    string            `json:"run_id,omitempty"`
	RunURL   string            `json:"run_url,omitempty"`
	Started  time.Time         `json:"started"`
	Finished time.Time         `json:"finished"`
	Machine  Machine           `json:"machine"`
	Steps    []StepResult      `json:"steps"`
	Metrics  map[string]Metric `json:"metrics"`
}

func load1() float64 {
	b, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return 0
	}
	var l float64
	_, _ = fmt.Sscan(string(b), &l)
	return l
}

func cpuModel() string {
	b, err := os.ReadFile("/proc/cpuinfo")
	if err != nil {
		return runtime.GOARCH
	}
	for _, l := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(l, ":"); ok && strings.TrimSpace(k) == "model name" {
			return strings.TrimSpace(v)
		}
	}
	return runtime.GOARCH
}

func gitOut(args ...string) string {
	out, err := exec.Command("git", append([]string{"-c", "safe.directory=*"}, args...)...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// scratch is the HOME, workspace and binaries the tool steps use.
type scratch struct {
	dir, bin, home, ws, sock, ovl string
	daemon                        *exec.Cmd
}

func freePort() string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "0"
	}
	defer l.Close()
	return fmt.Sprint(l.Addr().(*net.TCPAddr).Port)
}

func (s *scratch) expand(a string) string {
	r := strings.NewReplacer("{bin}", s.bin, "{home}", s.home, "{ws}", s.ws, "{sock}", s.sock, "{ovl}", s.ovl)
	a = r.Replace(a)
	if strings.Contains(a, "{port}") {
		a = strings.ReplaceAll(a, "{port}", freePort())
	}
	return a
}

// newScratch builds sxh, sxh-daemon and the overlay builds (pprof and
// counting SQL driver, scripts/perf/build-daemon.sh) and writes the
// scratch HOME of research/startup.md §6.1. The directory name is short:
// Unix socket paths are limited to 108 bytes.
func newScratch(logs string) (*scratch, []StepResult, error) {
	dir, err := os.MkdirTemp("", "sxp")
	if err != nil {
		return nil, nil, err
	}
	s := &scratch{dir: dir, bin: filepath.Join(dir, "bin"), home: filepath.Join(dir, "h"), sock: filepath.Join(dir, "s.sock"), ovl: filepath.Join(dir, "ovl")}
	s.ws = filepath.Join(s.home, "ws")
	for _, d := range []string{s.bin, filepath.Join(s.home, ".sxh"), s.ws} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, nil, err
		}
	}
	settings := fmt.Sprintf(`{"daemon": {"dataDir": %q, "socket": {"path": %q},
 "http": {"enabled": false}, "workspace": {"requireTrust": false}, "agents": {"autoName": false}},
 "model": "fk/fake-1", "providers": {"fk": {"type": "fake", "model": "fake-1"}},
 "permissions": {"defaultMode": "default"}, "skipAutoPermissionPrompt": true,
 "promptSuggestionEnabled": false, "awaySummaryEnabled": false}
`, filepath.Join(s.home, ".sxh", "data"), s.sock)
	if err := os.WriteFile(filepath.Join(s.home, ".sxh", "settings.json"), []byte(settings), 0o600); err != nil {
		return nil, nil, err
	}
	if err := os.WriteFile(filepath.Join(s.home, ".sxh.json"), []byte(`{"hasCompletedOnboarding": true, "hasSeenAutoDefaultNudge": true, "theme": "dark"}`), 0o600); err != nil {
		return nil, nil, err
	}
	var res []StepResult
	for _, b := range []struct{ name, pkg string }{{"sxh", "./cmd/sxh"}, {"sxh-daemon", "./cmd/sxh-daemon"}} {
		r := runCmd(Step{Name: "build-" + b.name, Kind: "build", Args: []string{"go", "build", "-o", filepath.Join(s.bin, b.name), b.pkg}, Timeout: 20 * time.Minute}, s, logs, nil)
		res = append(res, r)
		if !r.OK {
			return s, res, fmt.Errorf("build %s: %s", b.name, r.Error)
		}
	}
	r := runCmd(Step{Name: "build-overlay", Kind: "build", Args: []string{"sh", "scripts/perf/build-daemon.sh", s.ovl}, Timeout: 30 * time.Minute}, s, logs, nil)
	res = append(res, r)
	return s, res, nil
}

// binarySizes records the size of the release binaries (bytes, exact).
func (s *scratch) binarySizes(m map[string]Metric) {
	for _, b := range []string{"sxh", "sxh-daemon"} {
		if fi, err := os.Stat(filepath.Join(s.bin, b)); err == nil {
			m["tool:build."+b+" binary [B]"] = Metric{Value: float64(fi.Size()), Min: float64(fi.Size()), Max: float64(fi.Size()), N: 1, Unit: "B", Kind: KindBytes, Source: "tool", Step: "build-" + b}
		}
	}
}

// startDaemon starts the warm daemon of the scratch HOME and waits for
// its socket.
func (s *scratch) startDaemon(logs string) error {
	if s.daemon != nil {
		return nil
	}
	f, err := os.Create(filepath.Join(logs, "daemon.log"))
	if err != nil {
		return err
	}
	cmd := exec.Command(filepath.Join(s.bin, "sxh-daemon"))
	cmd.Env = []string{"HOME=" + s.home, "PATH=" + s.bin + ":/usr/bin:/bin", "TERM=xterm-256color"}
	cmd.Dir = s.ws
	cmd.Stdout, cmd.Stderr = f, f
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	s.daemon = cmd
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		if c, err := net.Dial("unix", s.sock); err == nil {
			c.Close()
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("the warm daemon did not open %s in 60 s", s.sock)
}

func (s *scratch) close() {
	if s.daemon != nil && s.daemon.Process != nil {
		_ = syscall.Kill(-s.daemon.Process.Pid, syscall.SIGTERM)
		done := make(chan struct{})
		go func() { _ = s.daemon.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			_ = syscall.Kill(-s.daemon.Process.Pid, syscall.SIGKILL)
			<-done
		}
		s.daemon = nil
	}
	_ = os.RemoveAll(s.dir)
}

// runCmd runs one step, its output to logs/<name>.log (and to out when
// not nil), in its own process group so a timeout kills every child.
func runCmd(st Step, s *scratch, logs string, out io.Writer) StepResult {
	args := make([]string, len(st.Args))
	for i, a := range st.Args {
		args[i] = s.expand(a)
	}
	logPath := filepath.Join(logs, st.Name+".log")
	r := StepResult{Name: st.Name, Kind: st.Kind, Command: strings.Join(append(append([]string{}, st.Env...), args...), " "), Log: filepath.Base(logPath)}
	f, err := os.Create(logPath)
	if err != nil {
		r.Error = err.Error()
		return r
	}
	defer f.Close()
	ctx, cancel := context.WithTimeout(context.Background(), st.Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Env = append(os.Environ(), st.Env...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 10 * time.Second
	var w io.Writer = f
	if out != nil {
		w = io.MultiWriter(f, out)
	}
	cmd.Stdout, cmd.Stderr = w, w
	r.LoadFrom = load1()
	t0 := time.Now()
	err = cmd.Run()
	r.WallSec = time.Since(t0).Seconds()
	r.LoadTo = load1()
	if ps := cmd.ProcessState; ps != nil {
		r.CPUSec = (ps.UserTime() + ps.SystemTime()).Seconds()
	}
	if err != nil {
		r.Error = err.Error()
		if ctx.Err() != nil {
			r.Error = "timed out after " + st.Timeout.String()
		}
	} else {
		r.OK = true
	}
	return r
}

// parseStep turns a step's log into metrics.
func parseStep(st Step, raw []byte) (map[string]Metric, []string) {
	switch st.Kind {
	case StepBench:
		return ParseBench(bytes.NewReader(raw), st.Name), nil
	case StepProbe:
		return ParseProbeJSON(bytes.NewReader(raw), st.Name, perfFiles)
	case StepRunbench:
		return ParseRunbench(bytes.NewReader(raw), st.Name), nil
	case StepRPCProbe:
		return ParseRPCProbe(bytes.NewReader(raw), st.Name), nil
	case StepDaemonload:
		return ParseDaemonload(bytes.NewReader(raw), st.Name), nil
	}
	return nil, nil
}

// perfFiles are the test files whose t.Logf lines are measurements.
var perfFiles = regexp.MustCompile(`perf`)

// probeFailed reports the tests a go test -json log says failed.
func probeFailed(raw []byte) []string {
	var failed []string
	dec := json.NewDecoder(bytes.NewReader(raw))
	for {
		var ev testEvent
		if err := dec.Decode(&ev); err != nil {
			return failed
		}
		if ev.Action == "fail" && ev.Test != "" {
			failed = append(failed, ev.Test)
		}
	}
}

// probeSkipped reports whether every test of a probe log skipped (the
// probe did not run, e.g. SXH_PERF unset).
func probeSkipped(raw []byte) bool {
	ran, skipped := 0, 0
	dec := json.NewDecoder(bytes.NewReader(raw))
	for {
		var ev testEvent
		if err := dec.Decode(&ev); err != nil {
			break
		}
		if ev.Test == "" {
			continue
		}
		switch ev.Action {
		case "pass", "fail":
			ran++
		case "skip":
			skipped++
		}
	}
	return ran == 0 && skipped > 0
}

func gitOutCmd(name string, args ...string) string {
	out, err := exec.Command(name, args...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
