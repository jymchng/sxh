package plugincli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sxh-io/sxh/internal/plugins"
	"github.com/sxh-io/sxh/internal/plugins/market"
	"github.com/sxh-io/sxh/internal/plugins/plugineval"
	"github.com/sxh-io/sxh/internal/version"
)

// `sxh plugin eval`: Claude Code 2.1.339's `claude plugin eval` and
// `claude plugin eval init` (help texts from its bundle; "claude" ->
// "sxh", "Claude" -> "the model"). The runs are print-mode sessions of
// sxh-daemon on the user's provider; the report is never published.

const evalUsage = `Usage: sxh plugin eval [options] [target] [command]

Run eval cases (<eval dir>/**/case.yaml or prompt.md + graders/*.md; the eval dir is evals/ unless --eval-dir or the manifest says otherwise) against a plugin and report scored results. Target is a path, a plugin name, or a ` + "`plugin@marketplace`" + ` id — installed and skills-dir plugins both resolve (and add a no-plugin baseline arm). It loads the plugin and runs its eval suite (prompts, graders; scaffold scripts and real MCP servers only when you opt in) on your machine, as you: only evaluate plugins you trust — the run's sandboxing limits what a malicious plugin can reach but is not a guarantee, and a bundled suite passing is not a security vetting. The first run in an untrusted plugin directory asks you to confirm (--trust-plugin answers for CI)

Options:
  --ablation <mode>            Run a no-plugin baseline arm and report the score delta (none | with-without; default: with-without)
  --allow-real-servers         With --mocks record: also start the plugin's REAL MCP server processes for servers that have no mock (they run as you, outside the OS sandbox that confines shell tools; use only on plugins you trust)
  --allow-tools <tools...>     Operator grant for gated tools (Bash, Write, Edit, WebFetch, mcp__*). Supports Tool(pattern:*) syntax
  --case <glob>                Filter cases by name glob
  -j, --concurrency <n>        Run up to <n> agent runs at once (1-8; default 1). Each run is a full sxh child on your own credential, so they share one rate limit; results and the report keep case order
  --disallow-tools <tools...>  Built-in tools to keep from the model in every case, even if granted (e.g. Agent TaskStop)
  --eval-dir <dir>             Directory of eval cases, relative to the plugin root (default: experimental.evals from plugin.json, else evals/)
  -h, --help                   Display help for command
  --json [path]                Print the full run result (prompts, graders, per-run scores) as JSON to stdout, or write it to this .json file
  --judge-model <model>        Override LLM-grader model (default: haiku)
  --keep-temp                  Keep scaffold directories for debugging
  --max-cost-usd <usd>         Optional hard cost ceiling; abort and report partial results if hit (exit 2). Use --report <path> to write the report locally.
  --mocks <mode>               Mock stand-ins for MCP servers, from <eval dir>/mocks/ (record | off; default: record). record: a plugin server with no mock is NOT started (see --allow-real-servers); off: no stand-ins, every real server starts (as you, outside the OS sandbox), its tools gated by --allow-tools
  --model <model>              Override model for all cases
  --no-publish                 Keep the HTML report local only (sxh never publishes it)
  --no-scaffold                Explicitly skip scaffold_script
  --output-dir <dir>           Directory for aggregate-result.json (default: ./<eval dir>/results/<timestamp>/)
  --publish-report             Publish the report (not available in sxh)
  --report <path>              Write the self-contained HTML report (scores, prompts, grader verdicts) to <path> instead of the results dir
  --runs <n>                   Override per-case runs (default: case.runs ?? 3)
  --scaffold                   Also run each case's scaffold_script before its runs (on this machine, as you)
  --tag <tag...>               Filter cases by tag (repeatable)
  --threshold <0..1>           Exit 1 if any case score is below this threshold (default: 1.0)
  --trust-plugin               Assert that you trust this plugin's code and eval suite, and skip the first-run trust prompt (for CI; like --dangerously-skip-permissions, only pass it for plugins you would run yourself). Does not imply --scaffold, --allow-tools or --mocks off
  --verbose                    Print each run's progress on stderr

Commands:
  init [options] [name]        Author an eval suite under the eval dir (evals/ unless --eval-dir or the manifest says otherwise) via an interview that sources inputs and designs graders. Use --bare <name> for a blank single-case template.`

const evalInitUsage = `Usage: sxh plugin eval init [options] [name]

Author an eval suite under the eval dir (evals/ unless --eval-dir or the manifest says otherwise) via an interview that sources inputs and designs graders. Use --bare <name> for a blank single-case template.

Options:
  --bare                 Write a blank template (prompt.md + graders/criteria.md) instead of running the interview
  --eval-dir <dir>       Directory (below the current directory) to write cases into (default: experimental.evals from the plugin.json in the current directory, else evals/)
  -h, --help             Display help for command
  -i, --interactive      Run the authoring interview (already the default in a terminal); requires an interactive terminal
  --interview            Alias for --interactive`

var evalSpec = map[string]string{
	"--ablation": "ablation=", "--allow-real-servers": "realservers", "--allow-tools": "allow...", "--case": "case=",
	"-j": "concurrency=", "--concurrency": "concurrency=", "--disallow-tools": "disallow...", "--eval-dir": "evaldir=",
	"--judge-model": "judge=", "--keep-temp": "keeptemp", "--max-cost-usd": "maxcost=", "--mocks": "mocks=",
	"--model": "model=", "--no-publish": "nopublish", "--no-scaffold": "noscaffold", "--output-dir": "outdir=",
	"--publish-report": "publish", "--report": "report=", "--runs": "runs=", "--scaffold": "scaffold",
	"--tag": "tag...", "--threshold": "threshold=", "--trust-plugin": "trust", "--verbose": "verbose",
	"--json": "json", "--mock-server": "mockserver=",
}

// evalExe is the sxh client the runs start: `sxh plugin` runs inside
// sxh-daemon's binary, so the client is the "sxh" next to it, else the
// one on PATH.
var evalExe = func() (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	if filepath.Base(self) == "sxh" {
		return self, nil
	}
	if p := filepath.Join(filepath.Dir(self), "sxh"); isExec(p) {
		return p, nil
	}
	if p, err := exec.LookPath("sxh"); err == nil {
		return p, nil
	}
	return "", fmt.Errorf("sxh not found next to %s or on PATH", self)
}

// mockExe runs `plugin eval --mock-server` (this binary).
var mockExe = os.Executable

func isExec(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0
}

// eval runs `sxh plugin eval`. Exit codes: 0 the suite passed; 1 a case
// below the threshold, a case that failed to load, no cases, a run that
// could not start or ended on an API error, an untrusted plugin, an
// invalid option or an unwritable --json file; 2 a partial run (cost
// ceiling, rejected credential); 130 interrupted; 143 terminated.
func (c *cli) eval(args []string) int {
	if len(args) > 0 && args[0] == "init" {
		return c.evalInit(args[1:])
	}
	// --json takes an optional path: the next argument when it ends in
	// .json.
	jsonPath := ""
	for i, a := range args {
		if a == "--json" && i+1 < len(args) && strings.HasSuffix(args[i+1], ".json") && !strings.HasPrefix(args[i+1], "-") {
			jsonPath = args[i+1]
			args = append(append([]string(nil), args[:i+1]...), args[i+2:]...)
			break
		}
		if p, ok := strings.CutPrefix(a, "--json="); ok {
			jsonPath = p
			args = append(append(append([]string(nil), args[:i]...), "--json"), args[i+1:]...)
			break
		}
	}
	o, err := parse(args, evalSpec)
	if err != nil {
		fmt.Fprintln(c.err, err)
		return 1
	}
	if o.bools["help"] {
		fmt.Fprintln(c.out, evalUsage)
		return 0
	}
	if cfg := o.vals["mockserver"]; cfg != "" {
		return c.mockServer(cfg)
	}
	if len(o.pos) > 1 {
		return c.fail("error: too many arguments for 'eval'. Expected 1 argument but got %d.", len(o.pos))
	}
	if o.bools["publish"] && o.bools["nopublish"] {
		fmt.Fprintln(c.err, "Error: --no-publish and --publish-report can't be used together.")
		return 1
	}
	if o.bools["publish"] {
		return c.fail("--publish-report isn't available: sxh does not publish eval reports. The report is written locally.")
	}
	opts := plugineval.Options{Threshold: 1, Ablation: plugineval.AblationWithWithout, Mocks: "record", Concurrency: 1,
		Model: o.vals["model"], JudgeModel: o.vals["judge"], AllowTools: splitTools(o.multi["allow"]),
		DisallowTools: splitTools(o.multi["disallow"]), Scaffold: o.bools["scaffold"] && !o.bools["noscaffold"],
		AllowRealServer: o.bools["realservers"], KeepTemp: o.bools["keeptemp"], Verbose: o.bools["verbose"], Log: c.err}
	if v := o.vals["ablation"]; v != "" {
		if v != plugineval.AblationNone && v != plugineval.AblationWithWithout {
			return c.fail("error: option '--ablation <mode>' argument '%s' is invalid. Allowed choices are none, with-without.", v)
		}
		opts.Ablation = v
	}
	if v := o.vals["mocks"]; v != "" {
		if v != "record" && v != "off" {
			return c.fail("error: option '--mocks <mode>' argument '%s' is invalid. Allowed choices are record, off.", v)
		}
		opts.Mocks = v
	}
	if v := o.vals["threshold"]; v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f < 0 || f > 1 {
			return c.fail("--threshold must be a number from 0 to 1")
		}
		opts.Threshold = f
	}
	if v := o.vals["runs"]; v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > plugineval.MaxRuns {
			return c.fail("--runs must be 1 to %d", plugineval.MaxRuns)
		}
		opts.Runs = n
	}
	if v := o.vals["concurrency"]; v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 8 {
			return c.fail("--concurrency must be 1 to 8")
		}
		opts.Concurrency = n
	}
	if v := o.vals["maxcost"]; v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f <= 0 {
			return c.fail("--max-cost-usd must be a positive number")
		}
		opts.MaxCostUSD = f
	}
	target := ""
	if len(o.pos) == 1 {
		target = o.pos[0]
	}
	plugin, below, err := c.resolveEvalTarget(target)
	if err != nil {
		return c.fail("%v", err)
	}
	p, err := plugins.Load(plugin.Dir, plugins.ScopeUser)
	if err != nil {
		return c.fail("plugin eval: cannot read the plugin manifest (%v)", err)
	}
	plugin.Name = p.Name
	if plugin.EvalDir, err = plugineval.EvalDir(plugin.Dir, o.vals["evaldir"], p.Manifest.Experimental.Evals); err != nil {
		return c.fail("%v", err)
	}
	cases, bad, err := plugineval.Discover(plugin.EvalDir)
	if err != nil {
		return c.fail("%v. Write one with `sxh plugin eval init`.", err)
	}
	cases = filterCases(cases, below, o.vals["case"], o.multi["tag"])
	if len(cases) == 0 && len(bad) == 0 {
		return c.fail("No eval cases found in %s. Write one with `sxh plugin eval init`.", plugin.EvalDir)
	}
	if !o.bools["trust"] {
		if code, ok := c.evalTrust(plugin.Dir); !ok {
			return code
		}
	}
	exe, err := evalExe()
	if err != nil {
		return c.fail("%v", err)
	}
	opts.Exe = exe
	if opts.MockExe, err = mockExe(); err != nil {
		return c.fail("%v", err)
	}
	stamp := time.Now().UTC().Format("2006-01-02T15-04-05.000Z")
	opts.ResultsDir = o.vals["outdir"]
	if opts.ResultsDir == "" {
		opts.ResultsDir = filepath.Join(plugin.EvalDir, "results", strings.Replace(stamp, ".", "-", 1))
	}
	if abs, err := filepath.Abs(opts.ResultsDir); err == nil {
		opts.ResultsDir = abs
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigs)
	var got os.Signal
	go func() {
		if s, ok := <-sigs; ok {
			got = s
			cancel()
		}
	}()
	res := plugineval.Run(ctx, plugin, cases, opts)
	res.ClaudeVersion, res.SxhVersion = version.Version, version.Version
	for dir, e := range bad {
		res.LoadErrors = append(res.LoadErrors, plugineval.LoadError{Dir: dir, Error: e.Error()})
	}
	report, werr := plugineval.WriteFiles(res, opts.ResultsDir, o.vals["report"])
	asJSON := o.bools["json"]
	switch {
	case asJSON && jsonPath != "":
		b, _ := json.MarshalIndent(res, "", "  ")
		if err := os.WriteFile(jsonPath, append(b, '\n'), 0o644); err != nil {
			return c.fail("Could not write %s: %v", jsonPath, err)
		}
	case asJSON:
		b, _ := json.MarshalIndent(res, "", "  ")
		fmt.Fprintln(c.out, string(b))
	}
	if !asJSON || jsonPath != "" {
		for _, le := range res.LoadErrors {
			fmt.Fprintf(c.err, "%s %s: %s\n", failMark, le.Dir, le.Error)
		}
		plugineval.WriteTable(c.out, res)
		if werr == nil {
			fmt.Fprintf(c.out, "Report: %s\n", report)
		}
		if !opts.KeepTemp && runErrors(res) {
			fmt.Fprintln(c.out, "\nRe-run with --keep-temp to preserve each run's sandbox (workspace + trace.jsonl) for debugging.")
		}
	}
	if werr != nil {
		fmt.Fprintf(c.err, "%s Could not write the results: %v\n", failMark, werr)
	}
	switch {
	case got == syscall.SIGTERM:
		return 143
	case got != nil || res.PartialReason == plugineval.PartialInterrupted:
		return 130
	case res.Partial:
		return 2
	}
	if len(res.LoadErrors) > 0 || res.Aggregates.CasesPassed < res.Aggregates.CasesTotal || runErrors(res) {
		return 1
	}
	return 0
}

// runErrors reports whether a run could not start or ended on an error.
func runErrors(res *plugineval.Result) bool {
	for _, cr := range res.Cases {
		for _, r := range append(append([]plugineval.RunResult(nil), cr.Arms.With...), cr.Arms.Without...) {
			if r.Error != "" && !r.NotStarted {
				return true
			}
		}
	}
	return false
}

func splitTools(list []string) []string {
	var out []string
	for _, l := range list {
		for _, t := range strings.FieldsFunc(l, func(r rune) bool { return r == ',' || r == ' ' }) {
			out = append(out, t)
		}
	}
	return out
}

// filterCases keeps the cases below a folder, matching a name glob and
// carrying one of the tags.
func filterCases(cases []*plugineval.Case, below, glob string, tags []string) []*plugineval.Case {
	var out []*plugineval.Case
	for _, cs := range cases {
		if below != "" && cs.Dir != below && !strings.HasPrefix(cs.Dir, below+string(filepath.Separator)) {
			continue
		}
		if glob != "" {
			if ok, _ := filepath.Match(glob, cs.Name); !ok {
				continue
			}
		}
		if len(tags) > 0 {
			hit := false
			for _, t := range tags {
				for _, ct := range cs.Tags {
					hit = hit || t == ct
				}
			}
			if !hit {
				continue
			}
		}
		out = append(out, cs)
	}
	return out
}

// enclosingPlugin is the nearest folder at or above dir with a plugin
// manifest.
func enclosingPlugin(dir string) string {
	for d := dir; ; d = filepath.Dir(d) {
		for _, m := range []string{filepath.Join(d, ".claude-plugin", "plugin.json"), filepath.Join(d, "plugin.json")} {
			if st, err := os.Stat(m); err == nil && st.Mode().IsRegular() {
				return d
			}
		}
		if filepath.Dir(d) == d {
			return ""
		}
	}
}

// resolveEvalTarget finds the plugin under test: a path (a plugin
// folder, or a folder inside one: then only the cases below it run), an
// installed plugin's name or id, or a skills-dir plugin; with no target,
// the plugin around the current folder.
func (c *cli) resolveEvalTarget(target string) (plugineval.Plugin, string, error) {
	var p plugineval.Plugin
	if target == "" || strings.ContainsAny(target, `/\`) || target == "." || target == ".." {
		start := c.cwd
		if target != "" {
			start = target
			if !filepath.IsAbs(start) {
				start = filepath.Join(c.cwd, target)
			}
		}
		if st, err := os.Stat(start); err != nil || !st.IsDir() {
			return p, "", fmt.Errorf("%s: no such file or directory (or not readable)", target)
		}
		dir := enclosingPlugin(start)
		if dir == "" {
			return p, "", fmt.Errorf("No plugin here: %s has no .claude-plugin/plugin.json, and neither has a folder above it. Name a plugin directory, a plugin name, or a plugin@marketplace id.", start)
		}
		p.Dir = dir
		below := ""
		if filepath.Clean(start) != dir {
			below = filepath.Clean(start)
		}
		return p, below, nil
	}
	if st, err := os.Stat(filepath.Join(c.cwd, target)); err == nil && st.IsDir() {
		if dir := enclosingPlugin(filepath.Join(c.cwd, target)); dir != "" {
			p.Dir = dir
			return p, "", nil
		}
	}
	list, err := c.mk.List()
	if err == nil {
		for _, l := range list {
			if l.ID == target || l.Name == target {
				p.Dir = l.ReadFrom
				return p, "", nil
			}
		}
	}
	for _, sp := range c.skillsDirPlugins() {
		if sp.ID() == target || sp.Name == target {
			p.Dir = sp.Dir
			return p, "", nil
		}
	}
	name, _ := market.SplitID(target)
	return p, "", fmt.Errorf("Plugin %q is not installed, and %s is not a plugin directory. Install it, or name its folder.", name, target)
}

// evalTrustFile records the plugin folders the user trusted for eval
// runs.
func (c *cli) evalTrustFile() string {
	return filepath.Join(plugins.UserPluginsDir(c.userDir), "eval-trusted.json")
}

// evalTrust asks, the first time, whether the user trusts a plugin
// folder for eval runs; without a terminal it refuses.
func (c *cli) evalTrust(dir string) (int, bool) {
	trusted := map[string]bool{}
	if b, err := os.ReadFile(c.evalTrustFile()); err == nil {
		_ = json.Unmarshal(b, &trusted)
	}
	if trusted[dir] {
		return 0, true
	}
	if !interactive() {
		return c.fail("This plugin directory is not trusted for `sxh plugin eval` runs: %s\nRun the command in a terminal to confirm, or pass --trust-plugin (for CI; only for plugins you would run yourself).", dir), false
	}
	fmt.Fprintf(c.out, "`sxh plugin eval` loads this plugin (its skills, hooks and MCP servers) and runs its eval suite - prompts and graders; scaffold scripts only with --scaffold - on this machine, as you. The run is sandboxed where the platform supports it, which limits what a malicious plugin can reach but is not a guarantee against one. A plugin's own suite passing says nothing about whether the plugin is safe.\n  Plugin directory: %s\nTrust this plugin directory? (y/N) ", dir)
	var answer string
	_, _ = fmt.Fscanln(confirmIn, &answer)
	if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
		fmt.Fprintln(c.out, "Nothing was run.")
		return 1, false
	}
	trusted[dir] = true
	b, _ := json.MarshalIndent(trusted, "", "  ")
	if err := os.MkdirAll(filepath.Dir(c.evalTrustFile()), 0o700); err == nil {
		_ = os.WriteFile(c.evalTrustFile(), b, 0o600)
	}
	return 0, true
}

// mockServer serves one run's MCP mock (the command a mocked server of
// the plugin copy runs).
func (c *cli) mockServer(cfgPath string) int {
	b, err := os.ReadFile(cfgPath)
	if err != nil {
		return c.fail("%v", err)
	}
	var cfg plugineval.MockConfig
	if err := json.Unmarshal(b, &cfg); err != nil {
		return c.fail("%v", err)
	}
	if err := plugineval.ServeMock(context.Background(), cfg, os.Stdin, c.out); err != nil {
		return c.fail("%v", err)
	}
	return 0
}

// evalInit is `sxh plugin eval init`: a blank template (--bare, or a
// name outside a terminal), or the authoring interview, an interactive
// sxh session that interviews the user and writes the cases.
func (c *cli) evalInit(args []string) int {
	o, err := parse(args, map[string]string{"--bare": "bare", "--eval-dir": "evaldir=", "-i": "interactive", "--interactive": "interactive", "--interview": "interactive"})
	if err != nil || o.bools["help"] || len(o.pos) > 1 {
		return c.usage(evalInitUsage)
	}
	name := ""
	if len(o.pos) == 1 {
		name = o.pos[0]
	}
	var manifestEvals []string
	if dir := enclosingPlugin(c.cwd); dir == c.cwd {
		if p, err := plugins.Load(dir, plugins.ScopeUser); err == nil {
			manifestEvals = p.Manifest.Experimental.Evals
		}
	}
	evalDir, err := plugineval.EvalDir(c.cwd, o.vals["evaldir"], manifestEvals)
	if err != nil {
		return c.fail("%v", err)
	}
	interview := o.bools["interactive"] || (!o.bools["bare"] && name == "")
	if interview {
		if !interactive() {
			return c.fail("The authoring interview needs an interactive terminal. Run `sxh plugin eval init` in a terminal, or drop --interactive and pass a case name (e.g. `sxh plugin eval init my-case`) to write a blank template instead.")
		}
		return c.evalInterview(evalDir)
	}
	if name == "" {
		return c.usage(evalInitUsage)
	}
	if !plugins.ValidName(name) {
		return c.fail("Invalid case name %q: use lowercase letters, digits, - and _", name)
	}
	dir := filepath.Join(evalDir, name)
	if _, err := os.Stat(dir); err == nil {
		return c.fail("%s already exists", dir)
	}
	if err := plugineval.WriteTemplate(dir, name); err != nil {
		return c.fail("%v", err)
	}
	return c.ok("Wrote a blank eval case at %s (prompt.md + graders/criteria.md). Edit them, then run `sxh plugin eval`.", dir)
}

// evalInterview starts an interactive sxh session in the plugin folder
// whose first prompt asks the model to interview the user and write the
// eval suite.
func (c *cli) evalInterview(evalDir string) int {
	exe, err := evalExe()
	if err != nil {
		return c.fail("%v", err)
	}
	rel, _ := filepath.Rel(c.cwd, evalDir)
	cmd := exec.Command(exe, plugineval.InterviewPrompt(rel))
	cmd.Dir = c.cwd
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return ee.ExitCode()
		}
		return c.fail("%v", err)
	}
	return 0
}
