// Package plugineval is `sxh plugin eval`, Claude Code's plugin
// evaluation harness (2.1.339; docs plugin-evals): it runs a plugin's eval
// suite — prompts sent to fresh, isolated print-mode sessions that load
// only the plugin — grades each run and reports scores, with a no-plugin
// baseline arm. The runs go through sxh-daemon to the user's configured
// provider; nothing is published or sent to Anthropic.
//
// Built from a best guess: the case format, graders, flags, exit codes
// and result fields follow Claude Code's documentation and the bundle's
// help texts; how a session is isolated is sxh's (a print-mode child
// with --setting-sources none, an empty working folder and only the
// plugin under test), and so are the judge prompt and the HTML report.
package plugineval

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// SchemaVersion is the case schema version written by eval init.
const SchemaVersion = "1.1"

// Defaults and limits of a case (docs: prompt.md frontmatter table).
const (
	DefaultRuns     = 3
	MaxRuns         = 50
	DefaultMaxTurns = 10
	MaxMaxTurns     = 200
	DefaultTimeout  = 300
	MaxTimeout      = 3600
)

// Case is one eval case: a folder with prompt.md, case.yaml or both.
type Case struct {
	Dir             string            `json:"dir"`
	Name            string            `json:"name"`
	Description     string            `json:"description,omitempty"`
	Tags            []string          `json:"tags,omitempty"`
	Plugins         []string          `json:"plugins,omitempty"`
	Runs            int               `json:"runs"`
	Model           string            `json:"model,omitempty"`
	MaxTurns        int               `json:"maxTurns"`
	TimeoutSeconds  int               `json:"timeoutSeconds"`
	AllowedTools    []string          `json:"allowedTools,omitempty"`
	DisallowedTools []string          `json:"disallowedTools,omitempty"`
	AppendSystem    string            `json:"appendSystemPrompt,omitempty"`
	Env             map[string]string `json:"env,omitempty"`
	ExpectedOutcome string            `json:"expectedOutcome,omitempty"`
	Prompt          string            `json:"prompt"`
	ScaffoldScript  string            `json:"scaffoldScript,omitempty"`
	HistoryFile     string            `json:"historyFile,omitempty"`
	AddDirs         []string          `json:"addDirs,omitempty"`
	Graders         []Grader          `json:"graders"`
}

// Grader is one check of a run.
type Grader struct {
	Name   string  `json:"name"`
	Type   string  `json:"type"`
	Weight float64 `json:"weight"`
	// Arm is "" (both arms, except the graders that only make sense with
	// the plugin), "with-only" or "both".
	Arm string `json:"arm,omitempty"`

	// regex
	Pattern string `json:"pattern,omitempty"`
	Flags   string `json:"flags,omitempty"`
	Match   string `json:"match,omitempty"`
	Target  any    `json:"target,omitempty"`
	// tool_used
	Tool       string `json:"tool,omitempty"`
	InputMatch string `json:"input_match,omitempty"`
	Min        *int   `json:"min,omitempty"`
	Max        *int   `json:"max,omitempty"`
	// tool_order
	Before any `json:"before,omitempty"`
	After  any `json:"after,omitempty"`
	// file_exists
	Path   string `json:"path,omitempty"`
	Exists *bool  `json:"exists,omitempty"`
	// llm, baseline
	Criteria     string `json:"criteria,omitempty"`
	Focus        any    `json:"focus,omitempty"`
	BaselineFile string `json:"baseline_file,omitempty"`
}

// Grader types.
const (
	GradeRegex      = "regex"
	GradeToolUsed   = "tool_used"
	GradeToolOrder  = "tool_order"
	GradeFileExists = "file_exists"
	GradeLLM        = "llm"
	GradeBaseline   = "baseline"
)

var graderTypes = map[string]bool{GradeRegex: true, GradeToolUsed: true, GradeToolOrder: true, GradeFileExists: true, GradeLLM: true, GradeBaseline: true}

// paid reports whether a grader calls a model.
func (g Grader) paid() bool { return g.Type == GradeLLM || g.Type == GradeBaseline }

// promptKeys are prompt.md's frontmatter keys; any other is an error.
var promptKeys = map[string]bool{
	"name": true, "description": true, "tags": true, "plugins": true, "runs": true, "model": true,
	"max_turns": true, "timeout_seconds": true, "allowed_tools": true, "disallowed_tools": true,
	"append_system_prompt": true, "env": true, "schema_version": true, "expected_outcome": true,
}

var envKeyRE = regexp.MustCompile(`^EVAL_[A-Z0-9_]*$`)

// inlineFlagRE finds inline flags such as (?i) or (?s:…), which Claude
// Code's JavaScript patterns do not have.
var inlineFlagRE = regexp.MustCompile(`\(\?[a-zA-Z-]+[):]`)

// fields is the shape shared by prompt.md's frontmatter and case.yaml's
// execution block.
type fields struct {
	SchemaVersion   string            `yaml:"schema_version"`
	Name            string            `yaml:"name"`
	Description     string            `yaml:"description"`
	Tags            []string          `yaml:"tags"`
	Plugins         []string          `yaml:"plugins"`
	Runs            int               `yaml:"runs"`
	ExpectedOutcome string            `yaml:"expected_outcome"`
	Model           string            `yaml:"model"`
	MaxTurns        int               `yaml:"max_turns"`
	TimeoutSeconds  int               `yaml:"timeout_seconds"`
	AllowedTools    []string          `yaml:"allowed_tools"`
	DisallowedTools []string          `yaml:"disallowed_tools"`
	AppendSystem    string            `yaml:"append_system_prompt"`
	Env             map[string]string `yaml:"env"`
}

type caseFile struct {
	fields  `yaml:",inline"`
	Context struct {
		ScaffoldScript string   `yaml:"scaffold_script"`
		HistoryFile    string   `yaml:"history_file"`
		AddDirs        []string `yaml:"add_dirs"`
	} `yaml:"context"`
	Execution struct {
		fields `yaml:",inline"`
		Prompt string `yaml:"prompt"`
	} `yaml:"execution"`
	Graders []map[string]any `yaml:"graders"`
}

// splitFrontmatter returns a markdown file's frontmatter and body.
func splitFrontmatter(b []byte) (front, body string) {
	s := strings.ReplaceAll(string(b), "\r\n", "\n")
	if !strings.HasPrefix(s, "---\n") {
		return "", s
	}
	rest := s[4:]
	if i := strings.Index(rest, "\n---"); i >= 0 {
		front = rest[:i]
		body = rest[i+4:]
		body = strings.TrimPrefix(body, "\n")
		return front, body
	}
	return "", s
}

// LoadCase reads the case in dir.
func LoadCase(dir string) (*Case, error) {
	c := &Case{Dir: dir, Name: filepath.Base(dir)}
	var cf caseFile
	hasYAML, hasPrompt := false, false
	if b, err := os.ReadFile(filepath.Join(dir, "case.yaml")); err == nil && len(bytes.TrimSpace(b)) > 0 {
		hasYAML = true
		dec := yaml.NewDecoder(bytes.NewReader(b))
		dec.KnownFields(true)
		if err := dec.Decode(&cf); err != nil {
			return nil, fmt.Errorf("invalid case.yaml: %v", err)
		}
		if cf.SchemaVersion == "" || cf.Name == "" {
			return nil, errors.New(`invalid case.yaml: "schema_version" and "name" are required`)
		}
		apply(c, cf.fields)
		apply(c, cf.Execution.fields)
		c.Prompt = cf.Execution.Prompt
		c.ScaffoldScript, c.HistoryFile, c.AddDirs = cf.Context.ScaffoldScript, cf.Context.HistoryFile, cf.Context.AddDirs
	}
	if b, err := os.ReadFile(filepath.Join(dir, "prompt.md")); err == nil && len(bytes.TrimSpace(b)) > 0 {
		hasPrompt = true
		front, body := splitFrontmatter(b)
		if strings.TrimSpace(front) != "" {
			var keys map[string]any
			if err := yaml.Unmarshal([]byte(front), &keys); err != nil {
				return nil, fmt.Errorf("invalid prompt.md frontmatter: %v", err)
			}
			var unknown []string
			for k := range keys {
				if !promptKeys[k] {
					unknown = append(unknown, k)
				}
			}
			if len(unknown) > 0 {
				sort.Strings(unknown)
				return nil, fmt.Errorf("invalid prompt.md frontmatter: unknown key %q", unknown[0])
			}
			var f fields
			if err := yaml.Unmarshal([]byte(front), &f); err != nil {
				return nil, fmt.Errorf("invalid prompt.md frontmatter: %v", err)
			}
			apply(c, f)
		}
		if p := strings.TrimSpace(body); p != "" {
			c.Prompt = p
		}
	}
	if !hasYAML && !hasPrompt {
		return nil, errors.New("no case definition: case.yaml and prompt.md are empty or missing here (write the user prompt to test in prompt.md, or define the case in case.yaml)")
	}
	if strings.TrimSpace(c.Prompt) == "" {
		return nil, errors.New("invalid case: no prompt (write it in the body of prompt.md, or as execution.prompt in case.yaml)")
	}
	for i, g := range cf.Graders {
		gr, err := graderFromMap(g, fmt.Sprintf("grader-%d", i+1), "")
		if err != nil {
			return nil, fmt.Errorf("invalid case.yaml: graders: %v", err)
		}
		c.Graders = append(c.Graders, gr)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "graders", "*.md"))
	sort.Strings(files)
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		front, body := splitFrontmatter(b)
		var m map[string]any
		if err := yaml.Unmarshal([]byte(front), &m); err != nil {
			return nil, fmt.Errorf("invalid grader %s: %v", filepath.Base(f), err)
		}
		gr, err := graderFromMap(m, strings.TrimSuffix(filepath.Base(f), ".md"), strings.TrimSpace(body))
		if err != nil {
			return nil, fmt.Errorf("invalid grader %s: %v", filepath.Base(f), err)
		}
		c.Graders = append(c.Graders, gr)
	}
	if len(c.Graders) == 0 {
		return nil, errors.New(`invalid case.yaml: "graders" must list at least one grader (or add graders/*.md)`)
	}
	if c.Runs == 0 {
		c.Runs = DefaultRuns
	}
	if c.MaxTurns == 0 {
		c.MaxTurns = DefaultMaxTurns
	}
	if c.TimeoutSeconds == 0 {
		c.TimeoutSeconds = DefaultTimeout
	}
	switch {
	case c.Runs < 1 || c.Runs > MaxRuns:
		return nil, fmt.Errorf("invalid case: runs must be 1 to %d", MaxRuns)
	case c.MaxTurns < 1 || c.MaxTurns > MaxMaxTurns:
		return nil, fmt.Errorf("invalid case: max_turns must be 1 to %d", MaxMaxTurns)
	case c.TimeoutSeconds < 1 || c.TimeoutSeconds > MaxTimeout:
		return nil, fmt.Errorf("invalid case: timeout_seconds must be 1 to %d", MaxTimeout)
	}
	for k := range c.Env {
		if !envKeyRE.MatchString(k) {
			return nil, fmt.Errorf("invalid case: env key %q must match EVAL_[A-Z0-9_]*", k)
		}
	}
	for _, p := range append(append([]string{c.ScaffoldScript, c.HistoryFile}, c.AddDirs...), c.Plugins...) {
		if p != "" && filepath.IsAbs(p) {
			return nil, fmt.Errorf("invalid case: %q must be a relative path", p)
		}
	}
	return c, nil
}

func apply(c *Case, f fields) {
	set := func(dst *string, v string) {
		if v != "" {
			*dst = v
		}
	}
	set(&c.Name, f.Name)
	set(&c.Description, f.Description)
	set(&c.ExpectedOutcome, f.ExpectedOutcome)
	set(&c.Model, f.Model)
	set(&c.AppendSystem, f.AppendSystem)
	if f.Tags != nil {
		c.Tags = f.Tags
	}
	if f.Plugins != nil {
		c.Plugins = f.Plugins
	}
	if f.Runs != 0 {
		c.Runs = f.Runs
	}
	if f.MaxTurns != 0 {
		c.MaxTurns = f.MaxTurns
	}
	if f.TimeoutSeconds != 0 {
		c.TimeoutSeconds = f.TimeoutSeconds
	}
	if f.AllowedTools != nil {
		c.AllowedTools = f.AllowedTools
	}
	if f.DisallowedTools != nil {
		c.DisallowedTools = f.DisallowedTools
	}
	if f.Env != nil {
		c.Env = f.Env
	}
}

// graderFromMap reads a grader from its frontmatter (or case.yaml
// entry); body is the grader file's text: the pattern of a regex, the
// rubric of an llm or baseline grader.
func graderFromMap(m map[string]any, name, body string) (Grader, error) {
	b, _ := json.Marshal(m)
	var g Grader
	if err := json.Unmarshal(b, &g); err != nil {
		return g, err
	}
	if n, ok := m["name"].(string); ok && n != "" {
		name = n
	}
	g.Name = name
	if !graderTypes[g.Type] {
		return g, fmt.Errorf("unknown type %q (regex, tool_used, tool_order, file_exists, llm, baseline)", g.Type)
	}
	if _, set := m["weight"]; !set {
		g.Weight = 1
	}
	if g.Weight < 0 {
		return g, errors.New("weight must not be negative")
	}
	switch g.Arm {
	case "", "with-only", "both":
	default:
		return g, fmt.Errorf("arm must be with-only or both, not %q", g.Arm)
	}
	switch g.Type {
	case GradeRegex:
		if g.Pattern == "" {
			g.Pattern = body
		}
		if g.Pattern == "" {
			return g, errors.New("a regex grader needs a pattern")
		}
		if inlineFlagRE.MatchString(g.Pattern) {
			return g, errors.New("inline flags such as (?i) aren't supported: put them in flags")
		}
		if _, err := compile(g.Pattern, g.Flags); err != nil {
			return g, err
		}
	case GradeToolUsed:
		if g.Tool == "" {
			return g, errors.New("a tool_used grader needs a tool")
		}
	case GradeToolOrder:
		if g.Before == nil || g.After == nil {
			return g, errors.New("a tool_order grader needs before and after")
		}
	case GradeFileExists:
		if g.Path == "" {
			return g, errors.New("a file_exists grader needs a path")
		}
	case GradeLLM, GradeBaseline:
		if g.Criteria == "" {
			g.Criteria = body
		}
		if g.Criteria == "" {
			return g, fmt.Errorf("a %s grader needs criteria (the body of its file)", g.Type)
		}
		if g.Type == GradeBaseline && g.BaselineFile == "" {
			return g, errors.New("a baseline grader needs baseline_file")
		}
	}
	return g, nil
}

// compile builds a regex grader's pattern with its JavaScript-style
// flags (i, m, s; g and u are accepted and change nothing).
func compile(pattern, flags string) (*regexp.Regexp, error) {
	prefix := ""
	for _, f := range flags {
		switch f {
		case 'i', 'm', 's':
			prefix += string(f)
		case 'g', 'u':
		default:
			return nil, fmt.Errorf("unsupported regex flag %q", f)
		}
	}
	if prefix != "" {
		pattern = "(?" + prefix + ")" + pattern
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, fmt.Errorf("invalid pattern: %v", err)
	}
	return re, nil
}

// EvalDir is a plugin's eval directory: --eval-dir, else the manifest's
// experimental.evals (its first entry), else evals/. Absolute paths and
// ".." are refused.
func EvalDir(pluginDir, override string, manifestEvals []string) (string, error) {
	rel := "evals"
	switch {
	case override != "":
		rel = override
	case len(manifestEvals) > 0 && manifestEvals[0] != "":
		rel = manifestEvals[0]
	}
	clean := filepath.Clean(rel)
	if filepath.IsAbs(rel) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("the eval directory %q must be a relative path inside the plugin (no '..')", rel)
	}
	return filepath.Join(pluginDir, clean), nil
}

// Discover finds the cases below an eval directory: every folder with a
// prompt.md or a case.yaml, except results/ and mocks/. Cases that fail
// to load come back as errors, by folder.
func Discover(evalDir string) ([]*Case, map[string]error, error) {
	if st, err := os.Stat(evalDir); err != nil || !st.IsDir() {
		return nil, nil, fmt.Errorf("no eval directory at %s", evalDir)
	}
	var cases []*Case
	bad := map[string]error{}
	err := filepath.WalkDir(evalDir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		if p != evalDir {
			switch d.Name() {
			case "results", "mocks", "graders", "fixtures", ".replay":
				return filepath.SkipDir
			}
			if strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
		}
		if !exists(filepath.Join(p, "prompt.md")) && !exists(filepath.Join(p, "case.yaml")) {
			return nil
		}
		c, err := LoadCase(p)
		if err != nil {
			bad[p] = err
		} else {
			cases = append(cases, c)
		}
		return filepath.SkipDir
	})
	sort.Slice(cases, func(i, j int) bool { return cases[i].Dir < cases[j].Dir })
	return cases, bad, err
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
