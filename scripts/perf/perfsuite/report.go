package main

import (
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// HistoryEntry is one run in history.json: the values only, enough to
// compare and to draw a trend.
type HistoryEntry struct {
	Commit  string             `json:"commit"`
	Ref     string             `json:"ref"`
	RunID   string             `json:"run_id,omitempty"`
	Profile string             `json:"profile"`
	Started time.Time          `json:"started"`
	Factor  float64            `json:"factor_ns"`
	Load    float64            `json:"load1"`
	Values  map[string]float64 `json:"values"`
}

// Thresholds above which a change is reported, as a fraction (0.25 =
// 25 %). Benchmarks run many iterations, probes and tools a few, so
// probes get a wider band; exact kinds (bytes, allocations, counts)
// barely move between runs of the same commit.
type Thresholds struct {
	BenchTime, BenchExact, ProbeTime, ProbeExact float64
}

// Row is one metric compared with its baseline.
type Row struct {
	Key      string  `json:"key"`
	Unit     string  `json:"unit"`
	Kind     string  `json:"kind"`
	Value    float64 `json:"value"`
	Baseline float64 `json:"baseline"` // in this run's machine units
	Runs     int     `json:"baseline_runs"`
	Change   float64 `json:"change"` // value/baseline - 1
	Limit    float64 `json:"threshold"`
	Status   string  `json:"status"` // regression, improvement, changed, same, new
}

const historyKeep = 120 // runs kept in history.json (about four months nightly)

func cmdReport(args []string) error {
	fs := flag.NewFlagSet("report", flag.ExitOnError)
	resultsPath := fs.String("results", "perf-out/results.json", "results.json of this run")
	historyPath := fs.String("history", "", "history.json of the previous run (missing: no comparison)")
	outDir := fs.String("out", "perf-out", "where summary.md, comparison.json and history.json go")
	window := fs.Int("window", 5, "baseline: median of the last N runs")
	var th Thresholds
	fs.Float64Var(&th.BenchTime, "bench-time", 0.25, "threshold for benchmark CPU and time per op")
	fs.Float64Var(&th.BenchExact, "bench-exact", 0.10, "threshold for benchmark bytes, allocations and counts")
	fs.Float64Var(&th.ProbeTime, "probe-time", 0.50, "threshold for probe and tool CPU and wall times")
	fs.Float64Var(&th.ProbeExact, "probe-exact", 0.25, "threshold for probe and tool bytes and counts")
	annotate := fs.Bool("annotate", false, "print GitHub ::warning:: annotations for regressions")
	_ = fs.Parse(args)

	var res Results
	if err := readJSON(*resultsPath, &res); err != nil {
		return err
	}
	var hist []HistoryEntry
	if *historyPath != "" {
		if err := readJSON(*historyPath, &hist); err != nil && !os.IsNotExist(err) {
			fmt.Fprintf(os.Stderr, "perfsuite: history %s unreadable, starting a new one: %v\n", *historyPath, err)
			hist = nil
		}
	}
	rows := Compare(&res, hist, *window, th)
	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(*outDir, "comparison.json"), rows); err != nil {
		return err
	}
	f, err := os.Create(filepath.Join(*outDir, "summary.md"))
	if err != nil {
		return err
	}
	WriteSummary(f, &res, hist, rows, *window, th)
	if err := f.Close(); err != nil {
		return err
	}
	hist = append(hist, entryOf(&res))
	if len(hist) > historyKeep {
		hist = hist[len(hist)-historyKeep:]
	}
	if err := writeJSON(filepath.Join(*outDir, "history.json"), hist); err != nil {
		return err
	}
	if *annotate {
		n := 0
		for _, r := range rows {
			if r.Status == "regression" {
				n++
				if n <= 8 { // GitHub shows at most 10 annotations per step
					fmt.Printf("::warning title=perf regression::%s: %s -> %s (%+.0f%%, threshold %.0f%%)\n",
						r.Key, fmtVal(r.Baseline, r.Unit), fmtVal(r.Value, r.Unit), 100*r.Change, 100*r.Limit)
				}
			}
		}
		if n > 8 {
			fmt.Printf("::warning title=perf regressions::%d regressions in all; see the job summary\n", n)
		}
		for _, s := range res.Steps {
			if !s.OK {
				fmt.Printf("::error title=perf step failed::%s: %s (log %s)\n", s.Name, s.Error, s.Log)
			}
		}
	}
	return nil
}

func entryOf(r *Results) HistoryEntry {
	e := HistoryEntry{Commit: r.Commit, Ref: r.Ref, RunID: r.RunID, Profile: r.Profile, Started: r.Started,
		Factor: r.Machine.Factor, Load: r.Machine.LoadStart, Values: map[string]float64{}}
	for k, m := range r.Metrics {
		e.Values[k] = m.Value
	}
	return e
}

// neutral metrics describe the workload, not its cost (sample sizes,
// items loaded, text received): a change is shown, never a regression.
var neutral = regexp.MustCompile(`\| (n|items|items loaded|commands|turns)( \[|$)|text received|published on bus|EventsMsg batches|seeded|bench:.* commands$`)

// higherIsBetter: a benchmark throughput (b.SetBytes gives MB/s).
func higherIsBetter(m Metric) bool { return m.Source == "bench" && strings.HasSuffix(m.Unit, "/s") }

// floor is the smallest absolute change worth reporting per unit, so a
// 1 -> 2 allocation or a 0.3 -> 0.5 ms probe does not show as +100 %.
func floor(unit, kind string) float64 {
	switch {
	case unit == "ms" || strings.HasSuffix(unit, "-ms"):
		return 1
	case strings.Contains(unit, "ns"):
		return 200
	case strings.Contains(unit, "µs") || strings.HasSuffix(unit, "-us"):
		return 50
	case unit == "%":
		return 0.5
	case kind == KindBytes:
		return 64
	}
	return 2
}

// Compare compares every metric of res with the median of its values
// in the last window runs of hist of the same profile. Time-like values
// are first divided by their run's machine factor, so the baseline is
// expressed in this run's machine units.
func Compare(res *Results, hist []HistoryEntry, window int, th Thresholds) []Row {
	var prev []HistoryEntry
	for i := len(hist) - 1; i >= 0 && len(prev) < window; i-- {
		if hist[i].Profile == res.Profile {
			prev = append(prev, hist[i])
		}
	}
	f := res.Machine.Factor
	keys := make([]string, 0, len(res.Metrics))
	for k := range res.Metrics {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	rows := make([]Row, 0, len(keys))
	for _, k := range keys {
		m := res.Metrics[k]
		r := Row{Key: k, Unit: m.Unit, Kind: m.Kind, Value: m.Value, Status: "new"}
		var base []float64
		for _, h := range prev {
			v, ok := h.Values[k]
			if !ok {
				continue
			}
			if timeLike(m.Kind) && f > 0 && h.Factor > 0 {
				v = v / h.Factor * f
			}
			base = append(base, v)
		}
		if m.Source == "bench" {
			r.Limit = th.BenchExact
			if timeLike(m.Kind) {
				r.Limit = th.BenchTime
			}
		} else {
			r.Limit = th.ProbeExact
			if timeLike(m.Kind) {
				r.Limit = th.ProbeTime
			}
		}
		if len(base) > 0 {
			r.Baseline, r.Runs = median(base), len(base)
			r.Status = "same"
			diff := r.Value - r.Baseline
			if r.Baseline != 0 {
				r.Change = r.Value/r.Baseline - 1
			} else if diff != 0 {
				r.Change = math.Inf(int(math.Copysign(1, diff)))
			}
			if math.Abs(diff) >= floor(m.Unit, m.Kind) && math.Abs(r.Change) > r.Limit {
				switch {
				case neutral.MatchString(k):
					r.Status = "changed"
				case (diff > 0) != higherIsBetter(m):
					r.Status = "regression"
				default:
					r.Status = "improvement"
				}
			}
		}
		rows = append(rows, r)
	}
	return rows
}

func fmtVal(v float64, unit string) string {
	s := ""
	switch {
	case v == 0:
		s = "0"
	case math.Abs(v) >= 1e6:
		s = fmt.Sprintf("%.4g", v)
	case math.Abs(v) >= 100:
		s = fmt.Sprintf("%.0f", v)
	case math.Abs(v) >= 1:
		s = fmt.Sprintf("%.2f", v)
	default:
		s = fmt.Sprintf("%.3g", v)
	}
	if unit != "" {
		s += " " + unit
	}
	return s
}

func fmtChange(c float64) string {
	if math.IsInf(c, 0) {
		return "from 0"
	}
	return fmt.Sprintf("%+.1f%%", 100*c)
}

// mdEsc keeps a metric key from breaking a Markdown table.
func mdEsc(s string) string { return strings.ReplaceAll(s, "|", "\\|") }

// WriteSummary writes the job summary: run, machine, steps, the
// regressions and improvements, then every metric.
func WriteSummary(w io.Writer, res *Results, hist []HistoryEntry, rows []Row, window int, th Thresholds) {
	short := res.Commit
	if len(short) > 12 {
		short = short[:12]
	}
	fmt.Fprintf(w, "# sxh perf: %s (%s), profile %s\n\n", short, res.Ref, res.Profile)
	if res.RunURL != "" {
		fmt.Fprintf(w, "Run: %s  \n", res.RunURL)
	}
	fmt.Fprintf(w, "Started %s, %s.  \n", res.Started.Format(time.RFC3339), res.Finished.Sub(res.Started).Round(time.Second))
	mc := res.Machine
	fmt.Fprintf(w, "Machine: %s, %d CPUs, %s/%s, %s; load average %.1f at the start, %.1f at the end.  \n", mc.CPU, mc.CPUs, mc.GOOS, mc.GOARCH, mc.Go, mc.LoadStart, mc.LoadEnd)
	fmt.Fprintf(w, "Machine factor: %s = %s", mc.FactorBench, fmtVal(mc.Factor, "ns"))
	var prevF []float64
	for i := len(hist) - 1; i >= 0 && len(prevF) < window; i-- {
		if hist[i].Profile == res.Profile && hist[i].Factor > 0 {
			prevF = append(prevF, hist[i].Factor)
		}
	}
	if len(prevF) > 0 && mc.Factor > 0 {
		fmt.Fprintf(w, " (baseline runs: %s; this runner is %.2f× their speed)", fmtVal(median(prevF), "ns"), median(prevF)/mc.Factor)
	}
	fmt.Fprintln(w, ".  ")
	if mc.PtyBaselineM > 0 {
		fmt.Fprintf(w, "Scheduling delay (pty baseline probe, 33 ms ticker late by, p50): %s.\n", fmtVal(mc.PtyBaselineM, "ms"))
	}
	fmt.Fprintln(w)

	counts := map[string]int{}
	for _, r := range rows {
		counts[r.Status]++
	}
	failed := 0
	for _, s := range res.Steps {
		if !s.OK {
			failed++
		}
	}
	runs := 0
	for _, r := range rows {
		runs = max(runs, r.Runs)
	}
	switch {
	case runs == 0:
		fmt.Fprintf(w, "**No baseline** (first run of profile %s, or no earlier results found): %d metrics recorded.\n\n", res.Profile, len(rows))
	default:
		fmt.Fprintf(w, "Compared with the median of the last %d run(s) of profile %s, time-like metrics scaled by the machine factor. Thresholds: benchmarks %.0f%% (time) / %.0f%% (bytes, allocations, counts); probes and tools %.0f%% / %.0f%%. Regressions warn, they do not fail the job (PRD-06: timings are tracked, the count tests in ci are the gate).\n\n",
			runs, res.Profile, 100*th.BenchTime, 100*th.BenchExact, 100*th.ProbeTime, 100*th.ProbeExact)
		fmt.Fprintf(w, "**%d regression(s), %d improvement(s), %d changed workload metric(s), %d unchanged, %d new** (of %d metrics).\n\n",
			counts["regression"], counts["improvement"], counts["changed"], counts["same"], counts["new"], len(rows))
	}
	if failed > 0 {
		fmt.Fprintf(w, "**%d step(s) failed**: their metrics are missing; see the logs in the artifact.\n\n", failed)
	}

	fmt.Fprintln(w, "## Steps\n\n| step | kind | result | wall | CPU | load | metrics |\n|---|---|---|---|---|---|---|")
	for _, s := range res.Steps {
		st := "ok"
		if !s.OK {
			st = "**failed**: " + mdEsc(s.Error)
		}
		fmt.Fprintf(w, "| %s | %s | %s | %.1f s | %.1f s | %.1f→%.1f | %d |\n", s.Name, s.Kind, st, s.WallSec, s.CPUSec, s.LoadFrom, s.LoadTo, s.Metrics)
	}
	fmt.Fprintln(w)

	section := func(title, status string, sortDesc bool) {
		var sel []Row
		for _, r := range rows {
			if r.Status == status {
				sel = append(sel, r)
			}
		}
		if len(sel) == 0 {
			return
		}
		sort.SliceStable(sel, func(i, j int) bool {
			if sortDesc {
				return sel[i].Change > sel[j].Change
			}
			return sel[i].Change < sel[j].Change
		})
		fmt.Fprintf(w, "## %s (%d)\n\n| metric | kind | baseline | now | change |\n|---|---|---|---|---|\n", title, len(sel))
		for _, r := range sel {
			fmt.Fprintf(w, "| %s | %s | %s | %s | %s |\n", mdEsc(r.Key), r.Kind, fmtVal(r.Baseline, r.Unit), fmtVal(r.Value, r.Unit), fmtChange(r.Change))
		}
		fmt.Fprintln(w)
	}
	section("Regressions", "regression", true)
	section("Improvements", "improvement", false)
	section("Changed workload metrics", "changed", true)

	fmt.Fprintln(w, "## All metrics\n\n<details><summary>every metric of this run</summary>\n\n| metric | kind | now | n | range | baseline | change |\n|---|---|---|---|---|---|---|")
	for _, r := range rows {
		m := res.Metrics[r.Key]
		base, ch := "", ""
		if r.Runs > 0 {
			base, ch = fmtVal(r.Baseline, r.Unit), fmtChange(r.Change)
		}
		rng := ""
		if m.N > 1 {
			rng = fmtVal(m.Min, "") + "–" + fmtVal(m.Max, "")
		}
		fmt.Fprintf(w, "| %s | %s | %s | %d | %s | %s | %s |\n", mdEsc(r.Key), r.Kind, fmtVal(r.Value, r.Unit), m.N, rng, base, ch)
	}
	fmt.Fprintln(w, "\n</details>")
}
