package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Metric kinds. Time-like kinds (cpu, time, wall) are divided by the
// machine factor before two runs are compared; the others (bytes,
// allocs, count) are compared as they are.
const (
	KindCPU    = "cpu"    // CPU time (cpu-ns/op, CPU of a process)
	KindTime   = "time"   // benchmark time per op (ns/op and similar)
	KindWall   = "wall"   // wall-clock time measured by a probe or tool
	KindBytes  = "bytes"  // bytes (B/op, frame sizes, wire bytes, RSS)
	KindAllocs = "allocs" // allocations (allocs/op)
	KindCount  = "count"  // any other count
)

// Metric is one measured value. With repeated samples (-count N, or the
// same key printed twice) Value is the median and Min/Max the range.
type Metric struct {
	Value  float64 `json:"value"`
	Min    float64 `json:"min"`
	Max    float64 `json:"max"`
	N      int     `json:"n"`
	Unit   string  `json:"unit"`
	Kind   string  `json:"kind"`
	Source string  `json:"source"` // bench, probe or tool
	Step   string  `json:"step"`
}

// timeLike reports whether a kind scales with the machine's speed.
func timeLike(kind string) bool { return kind == KindCPU || kind == KindTime || kind == KindWall }

// sampleSet gathers samples per key, then reduces them to Metrics.
type sampleSet struct {
	order []string
	vals  map[string][]float64
	meta  map[string]Metric
}

func newSampleSet() *sampleSet {
	return &sampleSet{vals: map[string][]float64{}, meta: map[string]Metric{}}
}

func (s *sampleSet) add(key string, v float64, m Metric) {
	if _, ok := s.vals[key]; !ok {
		s.order = append(s.order, key)
		s.meta[key] = m
	}
	s.vals[key] = append(s.vals[key], v)
}

func (s *sampleSet) metrics() map[string]Metric {
	out := make(map[string]Metric, len(s.vals))
	for k, vs := range s.vals {
		m := s.meta[k]
		m.Value, m.Min, m.Max, m.N = median(vs), minf(vs), maxf(vs), len(vs)
		out[k] = m
	}
	return out
}

func median(vs []float64) float64 {
	if len(vs) == 0 {
		return 0
	}
	s := append([]float64(nil), vs...)
	sort.Float64s(s)
	if len(s)%2 == 1 {
		return s[len(s)/2]
	}
	return (s[len(s)/2-1] + s[len(s)/2]) / 2
}

func minf(vs []float64) float64 {
	m := vs[0]
	for _, v := range vs[1:] {
		m = min(m, v)
	}
	return m
}

func maxf(vs []float64) float64 {
	m := vs[0]
	for _, v := range vs[1:] {
		m = max(m, v)
	}
	return m
}

// shortPkg drops the module path from a package import path.
func shortPkg(p string) string {
	return strings.TrimPrefix(strings.TrimPrefix(p, "github.com/sxh-io/sxh/"), "./")
}

var (
	benchLine  = regexp.MustCompile(`^(Benchmark\S+?)(?:-\d+)?\s+(\d+)\s+(.*)$`)
	pkgLine    = regexp.MustCompile(`^pkg: (\S+)`)
	benchValue = regexp.MustCompile(`([-+]?[0-9.]+(?:e[-+]?\d+)?)\s+(\S+)`)
)

// timeUnit matches the time units benchmarks report: ns/op, ns/delta,
// slice-thread-ns, bus-p99-µs, ms/op.
var timeUnit = regexp.MustCompile(`(^|[-/])(ns|µs|us|ms)($|[-/])`)

// benchKind classifies a benchmark unit.
func benchKind(unit string) string {
	u := strings.ToLower(unit)
	switch {
	case strings.Contains(u, "cpu"):
		return KindCPU
	case u == "allocs/op" || strings.HasPrefix(u, "allocs"):
		return KindAllocs
	case u == "b/op" || strings.HasPrefix(u, "b/") || u == "b" || strings.HasSuffix(u, "-b"):
		return KindBytes
	case timeUnit.MatchString(u):
		return KindTime
	}
	return KindCount
}

// ParseBench reads `go test -bench` text output. Keys are
// "bench:<pkg>.<Benchmark> <unit>"; repeated runs (-count) become the
// median.
func ParseBench(r io.Reader, step string) map[string]Metric {
	set := newSampleSet()
	pkg := ""
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if m := pkgLine.FindStringSubmatch(line); m != nil {
			pkg = shortPkg(m[1])
			continue
		}
		m := benchLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		name := m[1]
		for _, v := range benchValue.FindAllStringSubmatch(m[3], -1) {
			f, err := strconv.ParseFloat(v[1], 64)
			if err != nil {
				continue
			}
			unit := v[2]
			key := fmt.Sprintf("bench:%s.%s %s", pkg, name, unit)
			set.add(key, f, Metric{Unit: unit, Kind: benchKind(unit), Source: "bench", Step: step})
		}
	}
	return set.metrics()
}

// testEvent is one line of `go test -json`.
type testEvent struct {
	Action  string
	Package string
	Test    string
	Output  string
}

var logPrefix = regexp.MustCompile(`^\s+(\S+\.go):\d+: (.*)$`)

// ParseProbeJSON reads `go test -json -v` output of the SXH_PERF probes
// and extracts every number of the t.Logf lines written by files whose
// name matches fileRe (the perf files, not the harness). A Logf with
// several lines continues under the label of its first line.
func ParseProbeJSON(r io.Reader, step string, fileRe *regexp.Regexp) (map[string]Metric, []string) {
	set := newSampleSet()
	var lines []string
	type ctx struct{ label string }
	last := map[string]*ctx{} // per test: the last parsed line's label
	dec := json.NewDecoder(r)
	for {
		var ev testEvent
		if err := dec.Decode(&ev); err != nil {
			break
		}
		if ev.Action != "output" || ev.Test == "" {
			continue
		}
		text := strings.TrimRight(ev.Output, "\n")
		scope := "probe:" + shortPkg(ev.Package) + "." + ev.Test
		if m := logPrefix.FindStringSubmatch(text); m != nil {
			if fileRe != nil && !fileRe.MatchString(m[1]) {
				delete(last, scope)
				continue
			}
			lines = append(lines, ev.Test+": "+m[2])
			label := extractLine(set, scope, m[2], "", step)
			last[scope] = &ctx{label: label}
			continue
		}
		c := last[scope]
		if c == nil || !strings.HasPrefix(text, "    ") || strings.HasPrefix(strings.TrimSpace(text), "---") {
			continue
		}
		lines = append(lines, ev.Test+": "+strings.TrimSpace(text))
		extractLine(set, scope, strings.TrimSpace(text), c.label, step)
	}
	return set.metrics(), lines
}

// value is one number found in a log line.
type value struct {
	v    float64
	unit string
	kind string
}

var (
	plainNum = regexp.MustCompile(`^[-+]?\d+(\.\d+)?$`)
	pctNum   = regexp.MustCompile(`^[-+]?\d+(\.\d+)?%$`)
	durTok   = regexp.MustCompile(`^[-+]?\d+(\.\d+)?(ns|us|µs|ms|s|m|h)([0-9.]+(ns|us|µs|ms|s|m|h))*$`)
	statTok  = regexp.MustCompile(`^(p\d+(\.\d+)?|max|min|med|median|mean|avg|n)$`)
	unitWord = map[string]string{
		"B": KindBytes, "bytes": KindBytes, "kB": KindBytes, "KB": KindBytes, "KiB": KindBytes,
		"MB": KindBytes, "MiB": KindBytes, "KB/s": KindBytes, "B/s": KindBytes,
		"ms": KindWall, "s": KindWall, "%": KindCount,
	}
)

// parseValue reads a token as a number: a Go duration (in ms), a
// percentage or a plain number.
func parseValue(tok string) (value, bool) {
	switch {
	case durTok.MatchString(tok):
		d, err := time.ParseDuration(strings.ReplaceAll(tok, "us", "µs"))
		if err != nil {
			return value{}, false
		}
		return value{v: float64(d) / float64(time.Millisecond), unit: "ms", kind: KindWall}, true
	case pctNum.MatchString(tok):
		f, _ := strconv.ParseFloat(strings.TrimSuffix(tok, "%"), 64)
		return value{v: f, unit: "%", kind: KindCount}, true
	case plainNum.MatchString(tok):
		f, _ := strconv.ParseFloat(tok, 64)
		return value{v: f, kind: KindCount}, true
	}
	return value{}, false
}

var (
	clauseSplit = regexp.MustCompile(`[;,()]`)
	labelParen  = regexp.MustCompile(`\([^)]*\)`)
)

// extractLine adds the numbers of one log line to set, named after the
// words around them, and returns the line's label (the text before its
// first ": ", with durations taken out so the key stays stable). With
// a parent label (a continuation line) the whole line is the body and
// its first word joins the label.
func extractLine(set *sampleSet, scope, line, parent, step string) string {
	label, body := "", line
	if parent != "" {
		f := strings.Fields(line)
		if len(f) == 0 {
			return parent
		}
		label, body = parent+" / "+f[0], strings.Join(f[1:], " ")
	} else if i := strings.Index(line, ": "); i >= 0 {
		label, body = line[:i], line[i+2:]
		// A parenthesis in the label ("1000 items (seeded in 3s)")
		// holds measurements: it leaves the label and is parsed as a
		// clause of its own, so the key stays stable.
		var extra []string
		label = labelParen.ReplaceAllStringFunc(label, func(p string) string {
			extra = append(extra, strings.Trim(p, "()"))
			return ""
		})
		label = strings.Join(strings.Fields(label), " ")
		for _, c := range extra {
			extractClause(set, joinScope(scope, label), c, "", step)
		}
	}
	// A label ending in a unit ("pre-request ms: p50 25.0 p95 30.0")
	// gives that unit to the bare numbers of the line.
	unit := ""
	if f := strings.Fields(label); len(f) > 0 {
		if _, ok := unitWord[f[len(f)-1]]; ok {
			unit = f[len(f)-1]
		}
	}
	for _, clause := range clauseSplit.Split(body, -1) {
		extractClause(set, joinScope(scope, label), clause, unit, step)
	}
	return label
}

// extractClause names each number of a clause: by the words before it
// (since the previous number), else by the words after it. A name made
// only of statistics words (p95, max) takes the clause's first name
// before them ("first byte p50 3ms p95 5ms" gives "first byte p95").
func extractClause(set *sampleSet, scope, clause, defUnit, step string) {
	toks := strings.Fields(clause)
	var words []string
	base := ""
	for i := 0; i < len(toks); i++ {
		tok := strings.TrimSuffix(toks[i], ":")
		name := ""
		v, ok := value{}, false
		if k, rest, found := strings.Cut(tok, "="); found && k != "" {
			if v, ok = parseValue(rest); ok {
				name = k
			}
		} else {
			v, ok = parseValue(tok)
		}
		if !ok {
			if strings.ContainsFunc(tok, isAlnum) { // "/" and "-" name nothing
				words = append(words, tok)
			}
			continue
		}
		if v.unit == "" {
			u := defUnit
			if i+1 < len(toks) {
				if _, isUnit := unitWord[toks[i+1]]; isUnit {
					u = toks[i+1]
					i++
				}
			}
			if u != "" {
				v.unit, v.kind = u, unitWord[u]
				if v.unit == "s" {
					v.v, v.unit = v.v*1000, "ms"
				}
			}
		}
		pre := append(words, name)
		pre = nonEmpty(pre)
		if len(pre) == 0 {
			// Name it by the words that follow, up to the next number.
			for i+1 < len(toks) {
				if _, num := parseValue(strings.TrimSuffix(toks[i+1], ":")); num || strings.Contains(toks[i+1], "=") {
					break
				}
				pre = append(pre, toks[i+1])
				i++
			}
		}
		if v.unit == "" && len(pre) > 0 {
			// "total ms 3.5": a unit as the name's last word.
			if kind, isUnit := unitWord[pre[len(pre)-1]]; isUnit && pre[len(pre)-1] != "%" && pre[len(pre)-1] != "s" {
				v.unit, v.kind = pre[len(pre)-1], kind
			}
		}
		if allStats(pre) && base != "" {
			pre = append([]string{base}, pre...)
		} else if b := nonStats(pre); b != "" {
			base = b
		}
		words = nil
		emit(set, scope, strings.Join(pre, " "), v, step)
	}
}

func isAlnum(r rune) bool {
	return r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r > 127
}

func joinScope(scope, label string) string {
	if label == "" {
		return scope
	}
	return scope + " | " + label
}

func nonEmpty(ss []string) []string {
	var out []string
	for _, s := range ss {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func allStats(ws []string) bool {
	if len(ws) == 0 {
		return false
	}
	for _, w := range ws {
		if !statTok.MatchString(w) {
			return false
		}
	}
	return true
}

func nonStats(ws []string) string {
	var out []string
	for _, w := range ws {
		if !statTok.MatchString(w) {
			out = append(out, w)
		}
	}
	return strings.Join(out, " ")
}

// emit adds one value; a name mentioning CPU or a core makes a time or
// a percentage a CPU metric.
func emit(set *sampleSet, scope, name string, v value, step string) {
	kind := v.kind
	ln := strings.ToLower(name)
	if (kind == KindWall || v.unit == "%") && (strings.Contains(ln, "cpu") || strings.Contains(ln, "core")) {
		kind = KindCPU
	}
	suffix := name
	if v.unit != "" {
		suffix = strings.TrimSpace(name + " [" + v.unit + "]")
	}
	if suffix == "" {
		suffix = "value"
	}
	key := scope + " | " + suffix
	set.add(key, v.v, Metric{Unit: v.unit, Kind: kind, Source: "probe", Step: step})
}

// runbench.py's result line.
var runbenchLine = regexp.MustCompile(`^(.*?)\s+wall ms min\s+([\d.]+) med\s+([\d.]+) p90\s+([\d.]+) \| cpu ms min\s+([\d.]+) med\s+([\d.]+) \| rss MiB\s+([\d.]+)`)

// ParseRunbench reads scripts/perf/runbench.py output.
func ParseRunbench(r io.Reader, step string) map[string]Metric {
	set := newSampleSet()
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		m := runbenchLine.FindStringSubmatch(sc.Text())
		if m == nil {
			continue
		}
		name := "tool:" + step + "." + strings.TrimSpace(m[1])
		put := func(stat, raw, unit, kind string) {
			f, _ := strconv.ParseFloat(raw, 64)
			set.add(name+" "+stat+" ["+unit+"]", f, Metric{Unit: unit, Kind: kind, Source: "tool", Step: step})
		}
		put("wall min", m[2], "ms", KindWall)
		put("wall med", m[3], "ms", KindWall)
		put("wall p90", m[4], "ms", KindWall)
		put("cpu min", m[5], "ms", KindCPU)
		put("cpu med", m[6], "ms", KindCPU)
		put("rss med", m[7], "MiB", KindBytes)
	}
	return set.metrics()
}

// rpcprobe.py's per-method line.
var rpcprobeLine = regexp.MustCompile(`^(\S+)\s+min\s+([\d.]+) med\s+([\d.]+) max\s+([\d.]+) ms\s+(\d+) B`)

// ParseRPCProbe reads scripts/perf/rpcprobe.py output.
func ParseRPCProbe(r io.Reader, step string) map[string]Metric {
	set := newSampleSet()
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		m := rpcprobeLine.FindStringSubmatch(sc.Text())
		if m == nil {
			continue
		}
		name := "tool:" + step + "." + m[1]
		med, _ := strconv.ParseFloat(m[3], 64)
		size, _ := strconv.ParseFloat(m[5], 64)
		set.add(name+" med [ms]", med, Metric{Unit: "ms", Kind: KindWall, Source: "tool", Step: step})
		set.add(name+" response [B]", size, Metric{Unit: "B", Kind: KindBytes, Source: "tool", Step: step})
	}
	return set.metrics()
}

// ParseDaemonload reads scripts/perf/daemonload output: the per-turn
// table (median of each column over the printed turns) and the
// "# label: numbers" lines (pre-request percentiles, idle CPU, the SQL
// statement totals of the counting build).
func ParseDaemonload(r io.Reader, step string) map[string]Metric {
	set := newSampleSet()
	scope := "tool:" + step
	var cols []string
	table := map[string][]float64{}
	section := ""
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "turn\t"):
			cols = strings.Split(line, "\t")
		case strings.HasPrefix(line, "# "):
			text := strings.TrimPrefix(line, "# ")
			section = ""
			if strings.HasSuffix(text, ":") {
				section = strings.TrimSuffix(text, ":")
				continue
			}
			if strings.HasPrefix(text, "daemon pid") || strings.HasPrefix(text, "session ") ||
				strings.HasPrefix(text, "sql turn") || strings.HasPrefix(text, "first submit") {
				continue
			}
			extractLine(set, scope, text, "", step)
		case strings.HasPrefix(line, "total statements") && section != "":
			extractLine(set, scope, section+": "+line, "", step)
		case cols != nil && len(strings.Split(line, "\t")) == len(cols):
			f := strings.Split(line, "\t")
			if _, err := strconv.Atoi(f[0]); err != nil {
				continue
			}
			for i := 1; i < len(cols); i++ {
				if v, err := strconv.ParseFloat(f[i], 64); err == nil {
					table[cols[i]] = append(table[cols[i]], v)
				}
			}
		}
	}
	for _, c := range cols[min(1, len(cols)):] {
		vs := table[c]
		if len(vs) == 0 {
			continue
		}
		kind, unit := KindCount, ""
		switch {
		case strings.HasPrefix(c, "cpu"):
			kind, unit = KindCPU, strings.TrimPrefix(c, "cpu_")
		case strings.HasSuffix(c, "_ms"):
			kind, unit = KindWall, "ms"
		case strings.HasSuffix(c, "_kb"), strings.HasSuffix(c, "_mb"), strings.Contains(c, "_kb_"):
			kind, unit = KindBytes, strings.ToUpper(c[strings.LastIndex(c, "_")+1:])
		}
		key := fmt.Sprintf("%s | turns | %s median", scope, c)
		set.add(key, median(vs), Metric{Unit: unit, Kind: kind, Source: "tool", Step: step})
	}
	// The table holds one row per turn: N is the number of turns.
	out := set.metrics()
	for k, m := range out {
		if strings.Contains(k, " | turns | ") {
			for _, c := range cols {
				if vs := table[c]; len(vs) > 0 && strings.HasSuffix(k, " "+c+" median") {
					m.N, m.Min, m.Max = len(vs), minf(vs), maxf(vs)
				}
			}
			out[k] = m
		}
	}
	return out
}
