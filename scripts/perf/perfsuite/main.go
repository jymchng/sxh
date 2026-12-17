// Command perfsuite runs sxh's timing benchmarks and SXH_PERF=1 probes
// and tracks them over time (PERF-GUARD-11, docs/perf/prd-06-perf-guards.md).
// The `perf` GitHub Actions workflow (.github/workflows/perf.yml) runs
// it nightly and on demand; it can run anywhere with Go, Python 3 and a
// Linux /proc:
//
//	go run ./scripts/perf/perfsuite run -profile quick -out perf-out
//	go run ./scripts/perf/perfsuite report -results perf-out/results.json \
//	    -history prev/history.json -out perf-out
//
// `run` executes the suite and writes results.json (every metric: CPU
// time, counts, bytes, allocations and wall times, with the machine
// factor) and logs/. `report` compares results.json with the median of
// the last runs of history.json, time-like metrics divided by the
// machine factor (BenchmarkWireCalibrate), and writes summary.md,
// comparison.json and the new history.json. Regressions are reported,
// never fatal: timings on shared runners are noisy (PRD-06 §1), the
// deterministic budgets are the PERF-GUARD count tests of ci.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	var err error
	switch os.Args[1] {
	case "run":
		err = cmdRun(os.Args[2:])
	case "report":
		err = cmdReport(os.Args[2:])
	case "list":
		err = cmdList(os.Args[2:])
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "perfsuite:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: perfsuite run|report|list [flags] (see -h of each)")
	os.Exit(2)
}

func cmdList(args []string) error {
	fs := flag.NewFlagSet("list", flag.ExitOnError)
	profile := fs.String("profile", "full", "full or quick")
	_ = fs.Parse(args)
	p, ok := profiles[*profile]
	if !ok {
		return fmt.Errorf("unknown profile %q", *profile)
	}
	for _, st := range selectSteps(suite(p), p, nil) {
		fmt.Printf("%-24s %-10s %s %s\n", st.Name, st.Kind, strings.Join(st.Env, " "), strings.Join(st.Args, " "))
	}
	return nil
}

func selectSteps(all []Step, p Profile, only *regexp.Regexp) []Step {
	var out []Step
	for _, st := range all {
		if p.Name == "quick" && !st.Quick {
			continue
		}
		if only != nil && st.Name != "calibrate" && !only.MatchString(st.Name) {
			continue
		}
		out = append(out, st)
	}
	return out
}

func cmdRun(args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	profile := fs.String("profile", "full", "full (nightly) or quick (a few minutes)")
	outDir := fs.String("out", "perf-out", "output directory (results.json, logs/)")
	onlyRe := fs.String("only", "", "run only the steps whose name matches this regexp (calibrate always runs)")
	_ = fs.Parse(args)
	p, ok := profiles[*profile]
	if !ok {
		return fmt.Errorf("unknown profile %q", *profile)
	}
	var only *regexp.Regexp
	if *onlyRe != "" {
		var err error
		if only, err = regexp.Compile(*onlyRe); err != nil {
			return err
		}
	}
	logs := filepath.Join(*outDir, "logs")
	if err := os.MkdirAll(logs, 0o755); err != nil {
		return err
	}
	res := &Results{Schema: 1, Profile: p.Name, Started: time.Now().UTC(), Metrics: map[string]Metric{},
		Commit: firstNonEmpty(os.Getenv("GITHUB_SHA"), gitOut("rev-parse", "HEAD")),
		Ref:    firstNonEmpty(os.Getenv("GITHUB_REF_NAME"), gitOut("rev-parse", "--abbrev-ref", "HEAD")),
		RunID:  os.Getenv("GITHUB_RUN_ID"),
		Machine: Machine{CPU: cpuModel(), CPUs: runtime.NumCPU(), GOOS: runtime.GOOS, GOARCH: runtime.GOARCH,
			Go: goVersion(), FactorBench: "internal/tui/daemonlink.BenchmarkWireCalibrate ns/op", LoadStart: load1()}}
	if res.RunID != "" {
		res.RunURL = fmt.Sprintf("%s/%s/actions/runs/%s", os.Getenv("GITHUB_SERVER_URL"), os.Getenv("GITHUB_REPOSITORY"), res.RunID)
	}
	steps := selectSteps(suite(p), p, only)
	needTools := false
	for _, st := range steps {
		needTools = needTools || st.Daemon || st.Kind == StepDaemonload
	}
	var s *scratch
	if needTools {
		var builds []StepResult
		var err error
		s, builds, err = newScratch(logs)
		res.Steps = append(res.Steps, builds...)
		if s != nil {
			defer s.close()
			s.binarySizes(res.Metrics)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "perfsuite:", err)
			s = nil
		}
	}
	if s == nil {
		s = &scratch{}
	}
	for _, st := range steps {
		fmt.Printf("== %s (%s)\n", st.Name, st.Kind)
		if (st.Daemon || st.Kind == StepDaemonload) && s.bin == "" {
			res.Steps = append(res.Steps, StepResult{Name: st.Name, Kind: st.Kind, Error: "binaries were not built"})
			continue
		}
		if st.Daemon {
			if err := s.startDaemon(logs); err != nil {
				res.Steps = append(res.Steps, StepResult{Name: st.Name, Kind: st.Kind, Error: err.Error()})
				continue
			}
		}
		r := runCmd(st, s, logs, nil)
		raw, _ := os.ReadFile(filepath.Join(logs, r.Log))
		ms, lines := parseStep(st, raw)
		if st.Kind == StepProbe {
			r.Lines = lines
			if failed := probeFailed(raw); len(failed) > 0 {
				r.OK, r.Error = false, "failed: "+strings.Join(failed, ", ")
			} else if probeSkipped(raw) {
				r.OK, r.Error = false, "every test skipped"
			}
		}
		if r.OK && len(ms) == 0 {
			r.OK, r.Error = false, "no metric in the output"
		}
		r.Metrics = len(ms)
		for k, m := range ms {
			res.Metrics[k] = m
		}
		status := "ok"
		if !r.OK {
			status = "FAILED: " + r.Error
		}
		fmt.Printf("   %s in %.1fs (cpu %.1fs, load %.1f->%.1f), %d metrics\n", status, r.WallSec, r.CPUSec, r.LoadFrom, r.LoadTo, len(ms))
		res.Steps = append(res.Steps, r)
	}
	res.Finished = time.Now().UTC()
	res.Machine.LoadEnd = load1()
	if m, ok := res.Metrics["bench:"+calibKey]; ok {
		res.Machine.Factor = m.Value
	}
	for k, m := range res.Metrics {
		if strings.Contains(k, "machine baseline") && strings.Contains(k, "p50") && strings.Contains(k, "120x40") && strings.Contains(k, "TestPerfStreamAndType/") {
			res.Machine.PtyBaselineM = m.Value
		}
	}
	if err := writeJSON(filepath.Join(*outDir, "results.json"), res); err != nil {
		return err
	}
	var failed []string
	for _, r := range res.Steps {
		if !r.OK {
			failed = append(failed, r.Name)
		}
	}
	fmt.Printf("results: %s (%d metrics, factor %.1f ns)\n", filepath.Join(*outDir, "results.json"), len(res.Metrics), res.Machine.Factor)
	if res.Machine.Factor == 0 {
		return fmt.Errorf("no machine factor: the calibrate step failed")
	}
	if len(failed) > 0 {
		sort.Strings(failed)
		return fmt.Errorf("%d step(s) failed: %s", len(failed), strings.Join(failed, ", "))
	}
	return nil
}

// calibKey is the machine factor's metric (without the "bench:" prefix).
const calibKey = "internal/tui/daemonlink.BenchmarkWireCalibrate ns/op"

func goVersion() string {
	if out := gitOutCmd("go", "env", "GOVERSION"); out != "" {
		return out
	}
	return runtime.Version()
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}
