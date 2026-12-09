package plugineval

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Arms of a run.
const (
	ArmWith    = "with"
	ArmWithout = "without"
)

// Ablation modes.
const (
	AblationNone        = "none"
	AblationWithWithout = "with-without"
)

// readOnlyTools are the built-in tools every run has without a grant
// (docs: "Pre-approved read-only set").
var readOnlyTools = []string{"Read", "Glob", "Grep", "Skill", "Agent", "TodoWrite", "TaskCreate", "TaskGet", "TaskList", "TaskUpdate", "TaskStop"}

// gatedTools are the built-ins that need a grant (allowed_tools or
// --allow-tools); without one they are removed from the session.
var gatedTools = []string{"Bash", "Write", "Edit", "NotebookEdit", "WebFetch", "WebSearch"}

// Options are the flags of a run.
type Options struct {
	// Exe is the sxh executable the runs start (print mode).
	Exe string
	// MockExe serves the MCP mocks (`<MockExe> plugin eval
	// --mock-server <config>`); Exe when empty.
	MockExe         string
	Runs            int
	Concurrency     int
	Model           string
	JudgeModel      string
	Ablation        string
	Threshold       float64
	MaxCostUSD      float64
	AllowTools      []string
	DisallowTools   []string
	Scaffold        bool
	Mocks           string
	AllowRealServer bool
	KeepTemp        bool
	Verbose         bool
	// ResultsDir receives aggregate-result.json, report.html and the
	// traces.
	ResultsDir string
	// Log receives progress lines (--verbose).
	Log io.Writer
}

// Plugin is the plugin under test.
type Plugin struct {
	Name string `json:"name"`
	Dir  string `json:"dir"`
	// EvalDir is its eval directory.
	EvalDir string `json:"evalDir"`
}

// RunResult is one run of one case in one arm.
type RunResult struct {
	Index           int       `json:"index"`
	Score           float64   `json:"score"`
	Graders         []Verdict `json:"graders"`
	CostUSD         float64   `json:"costUsd"`
	DurationSeconds float64   `json:"durationSeconds"`
	Turns           int       `json:"turns"`
	Error           string    `json:"error,omitempty"`
	Aborted         bool      `json:"aborted,omitempty"`
	AbortReason     string    `json:"abortReason,omitempty"`
	// SkippedPaidGraders: the llm and baseline graders were not run
	// (the cost ceiling was reached).
	SkippedPaidGraders bool     `json:"skippedPaidGraders,omitempty"`
	NotStarted         bool     `json:"notStarted,omitempty"`
	Trace              string   `json:"trace,omitempty"`
	Workspace          string   `json:"workspace,omitempty"`
	FilesCreated       []string `json:"filesCreated"`
	Notes              []string `json:"notes,omitempty"`
}

// CaseAggregates are a case's scores.
type CaseAggregates struct {
	Score        float64  `json:"score"`
	ScoreWithout *float64 `json:"scoreWithout,omitempty"`
	Delta        *float64 `json:"delta,omitempty"`
	PassRate     float64  `json:"passRate"`
	Passed       bool     `json:"passed"`
}

// CaseResult is one case's runs.
type CaseResult struct {
	Name        string         `json:"name"`
	Dir         string         `json:"dir"`
	Description string         `json:"description,omitempty"`
	Tags        []string       `json:"tags,omitempty"`
	Prompt      string         `json:"prompt"`
	Graders     []Grader       `json:"graders"`
	Aggregates  CaseAggregates `json:"aggregates"`
	Arms        struct {
		With    []RunResult `json:"with"`
		Without []RunResult `json:"without,omitempty"`
	} `json:"arms"`
	CostUSD float64  `json:"costUsd"`
	Notes   []string `json:"notes,omitempty"`
}

// LoadError is a case that failed to load.
type LoadError struct {
	Dir   string `json:"dir"`
	Error string `json:"error"`
}

// Result is the result document (aggregate-result.json and --json):
// versioned, camelCase, fields only ever added.
type Result struct {
	SchemaVersion int     `json:"schemaVersion"`
	ClaudeVersion string  `json:"claudeVersion"`
	SxhVersion    string  `json:"sxhVersion"`
	Plugin        Plugin  `json:"plugin"`
	StartedAt     string  `json:"startedAt"`
	Partial       bool    `json:"partial"`
	PartialReason string  `json:"partialReason,omitempty"`
	Threshold     float64 `json:"threshold"`
	Ablation      string  `json:"ablation"`
	Model         string  `json:"model,omitempty"`
	JudgeModel    string  `json:"judgeModel"`
	Aggregates    struct {
		OverallScore float64  `json:"overallScore"`
		CasesPassed  int      `json:"casesPassed"`
		CasesTotal   int      `json:"casesTotal"`
		MeanDelta    *float64 `json:"meanDelta,omitempty"`
	} `json:"aggregates"`
	Cases           []CaseResult `json:"cases"`
	LoadErrors      []LoadError  `json:"loadErrors,omitempty"`
	CostUSD         float64      `json:"costUsd"`
	DurationSeconds float64      `json:"durationSeconds"`
	ResultsDir      string       `json:"resultsDir,omitempty"`
}

// Partial reasons.
const (
	PartialCost        = "cost_ceiling"
	PartialInterrupted = "interrupted"
	PartialAuth        = "auth_failed"
)

// job is one run to do.
type job struct {
	ci, idx int
	arm     string
}

// runner holds a run of a suite.
type runner struct {
	opts   Options
	plugin Plugin
	mu     sync.Mutex
	cost   float64
	stop   string // a partial reason, once set no run starts
}

func (r *runner) addCost(c float64) {
	r.mu.Lock()
	r.cost += c
	r.mu.Unlock()
}

// ceiling reports whether the cost ceiling is reached.
func (r *runner) ceiling() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.opts.MaxCostUSD > 0 && r.cost >= r.opts.MaxCostUSD
}

func (r *runner) logf(format string, a ...any) {
	if r.opts.Verbose && r.opts.Log != nil {
		r.mu.Lock()
		fmt.Fprintf(r.opts.Log, format+"\n", a...)
		r.mu.Unlock()
	}
}

// Run runs the cases of a suite.
func Run(ctx context.Context, plugin Plugin, cases []*Case, opts Options) *Result {
	start := time.Now()
	if opts.Concurrency < 1 {
		opts.Concurrency = 1
	}
	if opts.Ablation == "" {
		opts.Ablation = AblationWithWithout
	}
	if opts.Mocks == "" {
		opts.Mocks = "record"
	}
	if opts.JudgeModel == "" {
		opts.JudgeModel = "haiku"
	}
	r := &runner{opts: opts, plugin: plugin}
	res := &Result{SchemaVersion: 1, Plugin: plugin, StartedAt: start.UTC().Format(time.RFC3339), Threshold: opts.Threshold,
		Ablation: opts.Ablation, Model: opts.Model, JudgeModel: opts.JudgeModel, ResultsDir: opts.ResultsDir}
	res.Cases = make([]CaseResult, len(cases))
	var jobs []job
	for ci, c := range cases {
		n := c.Runs
		if opts.Runs > 0 {
			n = opts.Runs
		}
		cr := &res.Cases[ci]
		cr.Name, cr.Dir, cr.Description, cr.Tags, cr.Prompt, cr.Graders = c.Name, c.Dir, c.Description, c.Tags, c.Prompt, c.Graders
		cr.Arms.With = make([]RunResult, n)
		if opts.Ablation == AblationWithWithout {
			cr.Arms.Without = make([]RunResult, n)
		}
		if c.ScaffoldScript != "" && !opts.Scaffold {
			cr.Notes = append(cr.Notes, "scaffold_script not run (pass --scaffold)")
		}
		for i := 0; i < n; i++ {
			jobs = append(jobs, job{ci, i, ArmWith})
			if opts.Ablation == AblationWithWithout {
				jobs = append(jobs, job{ci, i, ArmWithout})
			}
		}
	}
	sem := make(chan struct{}, opts.Concurrency)
	var wg sync.WaitGroup
	for _, j := range jobs {
		j := j
		c := cases[j.ci]
		slot := &res.Cases[j.ci].Arms.With[j.idx]
		if j.arm == ArmWithout {
			slot = &res.Cases[j.ci].Arms.Without[j.idx]
		}
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
		}
		reason := ""
		r.mu.Lock()
		switch {
		case ctx.Err() != nil:
			r.stop = PartialInterrupted
		case r.stop == "" && r.opts.MaxCostUSD > 0 && r.cost >= r.opts.MaxCostUSD:
			r.stop = PartialCost
		}
		reason = r.stop
		r.mu.Unlock()
		if reason != "" {
			*slot = RunResult{Index: j.idx, NotStarted: true, Error: "not started (" + reason + ")", FilesCreated: []string{}}
			if ctx.Err() == nil {
				<-sem
			}
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			*slot = r.runOne(ctx, c, j)
			if strings.Contains(slot.Error, "authentication") || strings.Contains(slot.Error, "401") {
				r.mu.Lock()
				if r.stop == "" {
					r.stop = PartialAuth
				}
				r.mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if ctx.Err() != nil && r.stop == "" {
		r.stop = PartialInterrupted
	}
	res.Partial, res.PartialReason = r.stop != "", r.stop
	r.aggregate(res, cases)
	res.CostUSD = r.cost
	res.DurationSeconds = time.Since(start).Seconds()
	return res
}

// aggregate scores the cases and the suite.
func (r *runner) aggregate(res *Result, cases []*Case) {
	var sum, dsum float64
	deltas := 0
	for i := range res.Cases {
		cr := &res.Cases[i]
		with := meanScore(cr.Arms.With)
		cr.Aggregates.Score = with
		cr.Aggregates.PassRate = passRate(cr.Arms.With, r.opts.Threshold)
		cr.Aggregates.Passed = with >= r.opts.Threshold && started(cr.Arms.With) > 0
		for _, rr := range append(append([]RunResult(nil), cr.Arms.With...), cr.Arms.Without...) {
			cr.CostUSD += rr.CostUSD
		}
		if len(cr.Arms.Without) > 0 {
			wo := meanScore(cr.Arms.Without)
			d := with - wo
			cr.Aggregates.ScoreWithout, cr.Aggregates.Delta = &wo, &d
			dsum += d
			deltas++
		}
		sum += with
		res.Aggregates.CasesTotal++
		if cr.Aggregates.Passed {
			res.Aggregates.CasesPassed++
		}
	}
	if n := len(res.Cases); n > 0 {
		res.Aggregates.OverallScore = sum / float64(n)
	}
	if deltas > 0 {
		md := dsum / float64(deltas)
		res.Aggregates.MeanDelta = &md
	}
}

func started(runs []RunResult) int {
	n := 0
	for _, r := range runs {
		if !r.NotStarted {
			n++
		}
	}
	return n
}

func meanScore(runs []RunResult) float64 {
	n, sum := 0, 0.0
	for _, r := range runs {
		if r.NotStarted {
			continue
		}
		sum += r.Score
		n++
	}
	if n == 0 {
		return 0
	}
	return sum / float64(n)
}

func passRate(runs []RunResult, threshold float64) float64 {
	n, ok := 0, 0
	for _, r := range runs {
		if r.NotStarted {
			continue
		}
		n++
		if r.Score >= threshold {
			ok++
		}
	}
	if n == 0 {
		return 0
	}
	return float64(ok) / float64(n)
}

// runOne runs one case once in one arm and grades it.
func (r *runner) runOne(ctx context.Context, c *Case, j job) RunResult {
	start := time.Now()
	out := RunResult{Index: j.idx, FilesCreated: []string{}}
	defer func() { out.DurationSeconds = time.Since(start).Seconds() }()
	tmp, err := os.MkdirTemp("", "sxh-eval-")
	if err != nil {
		out.Error = err.Error()
		return out
	}
	if !r.opts.KeepTemp {
		defer os.RemoveAll(tmp)
	} else {
		out.Workspace = tmp
	}
	ws := filepath.Join(tmp, "workspace")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		out.Error = err.Error()
		return out
	}
	runDir := filepath.Join(r.opts.ResultsDir, safeName(c.Name), fmt.Sprintf("%s-%d", j.arm, j.idx+1))
	_ = os.MkdirAll(runDir, 0o755)
	r.logf("%s [%s %d] starting", c.Name, j.arm, j.idx+1)

	for _, d := range c.AddDirs {
		src, err := inside(c.Dir, d)
		if err != nil {
			out.Error = "context.add_dirs: " + err.Error()
			return out
		}
		if err := copyDir(src, filepath.Join(ws, filepath.Base(src))); err != nil {
			out.Error = "context.add_dirs: " + err.Error()
			return out
		}
	}
	if c.ScaffoldScript != "" && r.opts.Scaffold {
		script, err := inside(c.Dir, c.ScaffoldScript)
		if err == nil {
			sctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			cmd := exec.CommandContext(sctx, "sh", script)
			cmd.Dir = ws
			cmd.Env = r.childEnv(c)
			b, serr := cmd.CombinedOutput()
			cancel()
			err = serr
			if serr != nil {
				err = fmt.Errorf("%v: %s", serr, strings.TrimSpace(string(b)))
			}
		}
		if err != nil {
			out.Error = "scaffold_script: " + err.Error()
			return out
		}
	}
	before := listFiles(ws)

	prompt := c.Prompt
	if c.HistoryFile != "" {
		if p, err := inside(c.Dir, c.HistoryFile); err == nil {
			if b, err := os.ReadFile(p); err == nil {
				t := ParseTrace(b)
				hist := t.Text
				if hist == "" {
					hist = string(b)
				}
				prompt = "Earlier in this conversation:\n<history>\n" + strings.TrimSpace(hist) + "\n</history>\n\n" + prompt
			}
		}
	}

	mockLog := filepath.Join(runDir, "mock-calls.jsonl")
	args := r.childArgs(c)
	if j.arm == ArmWith {
		dirs, err := r.casePlugins(c)
		if err != nil {
			out.Error = err.Error()
			return out
		}
		for i, src := range dirs {
			dir := src
			if r.opts.Mocks != "off" {
				dir = filepath.Join(tmp, fmt.Sprintf("plugin-%d", i+1), filepath.Base(src))
				mocked, dropped, err := preparePlugin(src, dir, r.mockDirsFor(c), r.mockConfigFor(c, tmp, mockLog), r.mockExe(), r.opts.AllowRealServer)
				if err != nil {
					out.Error = err.Error()
					return out
				}
				if len(mocked) > 0 {
					out.Notes = append(out.Notes, "mocked: "+strings.Join(mocked, ", "))
				}
				if len(dropped) > 0 {
					out.Notes = append(out.Notes, "not started (no mock; --allow-real-servers starts it): "+strings.Join(dropped, ", "))
				}
			}
			args = append(args, "--plugin-dir", dir)
		}
	}
	tctx, cancel := context.WithTimeout(ctx, time.Duration(c.TimeoutSeconds)*time.Second)
	defer cancel()
	cmd := exec.CommandContext(tctx, r.opts.Exe, args...)
	cmd.Dir = ws
	cmd.Env = r.childEnv(c)
	cmd.Stdin = strings.NewReader(prompt)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	runErr := cmd.Run()
	tracePath := filepath.Join(runDir, "trace.jsonl")
	_ = os.WriteFile(tracePath, stdout.Bytes(), 0o644)
	out.Trace = tracePath
	t := ParseTrace(stdout.Bytes())
	out.CostUSD, out.Turns = t.CostUSD, t.Turns
	r.addCost(t.CostUSD)
	switch {
	case errors.Is(tctx.Err(), context.DeadlineExceeded):
		out.Error = fmt.Sprintf("timed out after %ds", c.TimeoutSeconds)
	case ctx.Err() != nil:
		out.Error = "interrupted"
	case t.IsError:
		out.Error = t.Error
	case runErr != nil && !t.Result:
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = runErr.Error()
		}
		out.Error = msg
	}
	out.FilesCreated = created(before, listFiles(ws))
	var mockCalls string
	if b, err := os.ReadFile(mockLog); err == nil {
		mockCalls = string(b)
		for _, line := range strings.Split(strings.TrimSpace(mockCalls), "\n") {
			var mc MockCall
			if json.Unmarshal([]byte(line), &mc) == nil && mc.Abort {
				out.Aborted, out.AbortReason = true, mc.Server+"/"+mc.Tool+": "+mc.Reason
			}
		}
	}
	view := runView{trace: t, workspace: ws, created: out.FilesCreated, mockCalls: mockCalls, caseDir: c.Dir, evalDir: r.plugin.EvalDir, plugin: r.plugin.Dir}
	twoArm := r.opts.Ablation == AblationWithWithout
	var total, passed float64
	for _, g := range c.Graders {
		if j.arm == ArmWithout && g.Arm == "with-only" {
			continue
		}
		v := Verdict{Name: g.Name, Type: g.Type, Weight: g.Weight, Scored: !(twoArm && excluded(g))}
		switch {
		case g.paid() && (out.Error != "" || out.Aborted):
			v.Skipped, v.Reason = true, "not run: the run failed"
		case g.paid() && r.ceiling():
			v.Skipped, v.Reason = true, "not run: the cost ceiling was reached"
			out.SkippedPaidGraders = true
		default:
			var cost float64
			v.Passed, v.Reason, cost = grade(ctx, g, view, r.judge)
			out.CostUSD += cost
			r.addCost(cost)
		}
		out.Graders = append(out.Graders, v)
		if v.Scored {
			total += g.Weight
			if v.Passed {
				passed += g.Weight
			}
		}
	}
	switch {
	case out.Error != "" || out.Aborted:
		out.Score = 0
	case total > 0:
		out.Score = passed / total
	default:
		out.Score = 1
	}
	r.logf("%s [%s %d] score %.2f  $%.2f%s", c.Name, j.arm, j.idx+1, out.Score, out.CostUSD, map[bool]string{true: "  error: " + out.Error}[out.Error != ""])
	b, _ := json.MarshalIndent(out, "", "  ")
	_ = os.WriteFile(filepath.Join(runDir, "result.json"), b, 0o644)
	return out
}

func (r *runner) mockExe() string {
	if r.opts.MockExe != "" {
		return r.opts.MockExe
	}
	return r.opts.Exe
}

// casePlugins are the plugin folders a case loads: its plugins list,
// relative to the case and inside the plugin under test, else the plugin
// under test.
func (r *runner) casePlugins(c *Case) ([]string, error) {
	if len(c.Plugins) == 0 {
		return []string{r.plugin.Dir}, nil
	}
	root := filepath.Clean(r.plugin.Dir)
	var out []string
	for _, p := range c.Plugins {
		abs := filepath.Clean(filepath.Join(c.Dir, p))
		if abs != root && !strings.HasPrefix(abs, root+string(filepath.Separator)) {
			return nil, fmt.Errorf("plugin eval: plugins entry %q is outside the containment root %s, which is not loaded", p, root)
		}
		if manifestPath(abs) == "" {
			return nil, fmt.Errorf("plugin eval: plugins entry absent or unreadable, which is not loaded: %s", p)
		}
		out = append(out, abs)
	}
	return out, nil
}

// mockDirsFor returns the mock folders of a server for a case: the
// case's own mocks/<server>, then the suite's.
func (r *runner) mockDirsFor(c *Case) func(string) []string {
	return func(server string) []string {
		return []string{filepath.Join(c.Dir, "mocks", server), filepath.Join(r.plugin.EvalDir, "mocks", server)}
	}
}

func (r *runner) mockConfigFor(c *Case, tmp, log string) func(string) (string, error) {
	return func(server string) (string, error) {
		cfg := MockConfig{Server: server, Dirs: r.mockDirsFor(c)(server), FixtureRoots: []string{c.Dir, r.plugin.EvalDir},
			Log: log, RecordDir: filepath.Join(r.opts.ResultsDir, "mock-recordings"), ReplayDir: filepath.Join(r.plugin.EvalDir, "mocks", ".replay"),
			Exe: r.opts.Exe, Model: r.opts.JudgeModel}
		b, _ := json.MarshalIndent(cfg, "", "  ")
		p := filepath.Join(tmp, "mock-"+safeName(server)+".json")
		return p, os.WriteFile(p, b, 0o600)
	}
}

// childArgs are the print-mode flags of a run: stream-json output, no
// settings of the user or the project, no persisted session, no
// permission prompts (dontAsk), the case's limits and tools.
func (r *runner) childArgs(c *Case) []string {
	granted := append(append([]string(nil), c.AllowedTools...), r.opts.AllowTools...)
	denied := append(append([]string(nil), c.DisallowedTools...), r.opts.DisallowTools...)
	builtins := map[string]bool{}
	for _, t := range readOnlyTools {
		builtins[t] = true
	}
	for _, g := range granted {
		name, _, _ := strings.Cut(g, "(")
		for _, t := range gatedTools {
			if name == t {
				builtins[t] = true
			}
		}
	}
	for _, d := range denied {
		delete(builtins, d)
	}
	tools := make([]string, 0, len(builtins))
	for t := range builtins {
		tools = append(tools, t)
	}
	sort.Strings(tools)
	allowed := append(append([]string(nil), readOnlyTools...), granted...)
	args := []string{"-p", "--output-format", "stream-json", "--verbose", "--setting-sources", "",
		"--no-session-persistence", "--permission-mode", "dontAsk",
		"--max-turns", fmt.Sprint(c.MaxTurns), "--tools", strings.Join(tools, ","),
		"--allowed-tools", strings.Join(allowed, ",")}
	if len(denied) > 0 {
		args = append(args, "--disallowed-tools", strings.Join(denied, ","))
	}
	model := r.opts.Model
	if model == "" {
		model = c.Model
	}
	if model != "" {
		args = append(args, "--model", model)
	}
	if c.AppendSystem != "" {
		args = append(args, "--append-system-prompt", c.AppendSystem)
	}
	settings := map[string]any{}
	if len(c.Env) > 0 {
		settings["env"] = c.Env
	}
	if builtins["Bash"] {
		// Shell grants run under the OS sandbox, or not at all.
		settings["sandbox"] = map[string]any{"enabled": true, "failIfUnavailable": true, "allowUnsandboxedCommands": false}
	}
	if len(settings) > 0 {
		b, _ := json.Marshal(settings)
		args = append(args, "--settings", string(b))
	}
	return args
}

// passEnv are the variables a run's client keeps; the rest of the
// shell's environment is withheld.
var passEnv = []string{"PATH", "HOME", "USER", "LOGNAME", "SHELL", "LANG", "TERM", "TMPDIR", "TZ", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy", "ANTHROPIC_MODEL"}

// passPrefix are prefixes of variables a run's client keeps: sxh's own
// (how to reach the daemon) and the locale.
var passPrefix = []string{"SXH_", "LC_", "XDG_"}

func (r *runner) childEnv(c *Case) []string {
	keep := map[string]bool{}
	for _, k := range passEnv {
		keep[k] = true
	}
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		ok := keep[k]
		for _, p := range passPrefix {
			ok = ok || strings.HasPrefix(k, p)
		}
		if ok {
			env = append(env, kv)
		}
	}
	for k, v := range c.Env {
		env = append(env, k+"="+v)
	}
	return env
}

// judge answers a grading prompt with the judge model.
func (r *runner) judge(ctx context.Context, prompt string) (string, float64, error) {
	return runJudge(ctx, r.opts.Exe, r.opts.JudgeModel, prompt)
}

// runJudge runs a one-turn, tool-less print-mode call.
func runJudge(ctx context.Context, exe, model, prompt string) (string, float64, error) {
	if exe == "" {
		return "", 0, errors.New("no sxh executable")
	}
	tctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	args := []string{"-p", "--output-format", "json", "--setting-sources", "", "--no-session-persistence",
		"--tools", "", "--max-turns", "1", "--permission-mode", "dontAsk"}
	if model != "" {
		args = append(args, "--model", model)
	}
	dir, err := os.MkdirTemp("", "sxh-eval-judge-")
	if err != nil {
		return "", 0, err
	}
	defer os.RemoveAll(dir)
	cmd := exec.CommandContext(tctx, exe, args...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(prompt)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	runErr := cmd.Run()
	var res struct {
		Result  string  `json:"result"`
		Cost    float64 `json:"total_cost_usd"`
		IsError bool    `json:"is_error"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &res); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" && runErr != nil {
			msg = runErr.Error()
		}
		if msg == "" {
			msg = "no answer"
		}
		return "", 0, errors.New(msg)
	}
	if res.IsError {
		return "", res.Cost, errors.New(res.Result)
	}
	return res.Result, res.Cost, nil
}

// listFiles lists the regular files below dir (slash-separated
// relative paths).
func listFiles(dir string) map[string]bool {
	out := map[string]bool{}
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if d.Type().IsRegular() {
			rel, _ := filepath.Rel(dir, p)
			out[filepath.ToSlash(rel)] = true
		}
		return nil
	})
	return out
}

func created(before, after map[string]bool) []string {
	out := []string{}
	for f := range after {
		if !before[f] {
			out = append(out, f)
		}
	}
	sort.Strings(out)
	return out
}

func safeName(s string) string {
	b := []byte(s)
	for i, c := range b {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.') {
			b[i] = '-'
		}
	}
	if len(b) == 0 {
		return "case"
	}
	return string(b)
}
