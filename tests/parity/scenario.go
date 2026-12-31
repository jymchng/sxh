// Package parity is the side-by-side verification harness (wave 5):
// it drives Claude Code and sxh through the same scenarios against the
// recording Messages API stand-in (package stub), normalizes what
// legitimately differs and reports the differences in the requests
// they send, their print-mode output and their screens.
//
// scripts/parity/run.sh runs both programs (cmd/parity-run) and writes
// docs/cc-parity/harness-report.md; TestRequestShapes runs sxh alone in
// `go test` and compares its requests with the Claude Code captures
// stored under testdata/golden.
package parity

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/tests/parity/stub"
)

// Modes a scenario runs in.
const (
	ModeText       = "text"        // -p, --output-format text
	ModeJSON       = "json"        // -p, --output-format json
	ModeStreamJSON = "stream-json" // -p, --output-format stream-json --verbose
	ModeTUI        = "tui"         // interactive, in tmux
	// ModeSDK: -p --input-format stream-json --output-format
	// stream-json --verbose, driven by the scenario's SDK steps (Claude
	// Code's SDK control protocol).
	ModeSDK = "sdk"
)

// Networks a scenario runs on.
const (
	// NetBaseURL points ANTHROPIC_BASE_URL at the stub; HTTPS_PROXY is
	// a dead local port, so any other connection fails.
	NetBaseURL = "base_url"
	// NetProxy leaves the base URL alone and makes the stub the HTTPS
	// proxy, with its authority trusted: requests to api.anthropic.com
	// (and any other host) end at the stub.
	NetProxy = "proxy"
)

// Scenario is one scenario file of scenarios/.
type Scenario struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// Prompt of the print-mode runs (and typed in the TUI).
	Prompt string `json:"prompt"`
	// Args and Env apply to both programs; CCArgs/SxhArgs to one.
	Args    []string          `json:"args,omitempty"`
	CCArgs  []string          `json:"cc_args,omitempty"`
	SxhArgs []string          `json:"sxh_args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	// Settings is written as the user settings of both programs.
	Settings map[string]any `json:"settings,omitempty"`
	// Files are created in the workspace ({{ws}} expanded).
	Files   map[string]string `json:"files,omitempty"`
	Modes   []string          `json:"modes"`
	Network string            `json:"network,omitempty"`
	// CI marks the runs TestRequestShapes replays with sxh.
	CI bool `json:"ci,omitempty"`
	// Before are print-mode runs made first, in the same home and
	// workspace (a conversation to continue with -c).
	Before []Step `json:"before,omitempty"`
	// Script answers the requests ({{ws}} expanded).
	Script stub.Script `json:"script"`
	// TUI drives the interactive run.
	TUI []TUIStep `json:"tui,omitempty"`
	// SDK drives the sdk runs: lines written on stdin, and the answers
	// to the program's own control requests.
	SDK []SDKStep `json:"sdk,omitempty"`
	// Timeout of one program run, in seconds (default 120).
	Timeout  int       `json:"timeout,omitempty"`
	Variants []Variant `json:"variants,omitempty"`
}

// Step is one earlier print-mode invocation.
type Step struct {
	Prompt string   `json:"prompt"`
	Args   []string `json:"args,omitempty"`
}

// Variant changes a scenario: its runs are named <scenario>/<variant>.
type Variant struct {
	Name     string            `json:"name"`
	Prompt   string            `json:"prompt,omitempty"`
	Args     []string          `json:"args,omitempty"`
	Env      map[string]string `json:"env,omitempty"`
	Settings map[string]any    `json:"settings,omitempty"`
	Modes    []string          `json:"modes,omitempty"`
	Network  string            `json:"network,omitempty"`
	Script   *stub.Script      `json:"script,omitempty"`
	CI       *bool             `json:"ci,omitempty"`
	Before   []Step            `json:"before,omitempty"`
	TUI      []TUIStep         `json:"tui,omitempty"`
	SDK      []SDKStep         `json:"sdk,omitempty"`
}

// SDKStep is one action of an sdk run.
type SDKStep struct {
	// Send writes one JSON line on the program's stdin.
	Send json.RawMessage `json:"send,omitempty"`
	// Wait waits for a stdout line matching this regular expression
	// (Timeout seconds, default 30); the run goes on when it times out.
	Wait string `json:"wait,omitempty"`
	// Answer registers the answer to the program's control requests of
	// that subtype (can_use_tool, hook_callback, mcp_message): the
	// success response, with "{{input}}" (a JSON string) replaced by
	// the request's input. Subtype "mcp_message" with the response
	// "calc" serves a small MCP server (one tool, add); "calc2" the same
	// server with tools.listChanged, which also lists mul once the host
	// sent it notifications/tools/list_changed.
	Answer   string          `json:"answer,omitempty"`
	Response json.RawMessage `json:"response,omitempty"`
	// Error answers the program's requests of the Answer subtype with an
	// error response carrying this text.
	Error string `json:"error,omitempty"`
	// Served waits until the stub answers a request with this rule: the
	// program is in the middle of it when the rule has a delay (Timeout
	// as for Wait).
	Served string `json:"served,omitempty"`
	// Sleep waits this many milliseconds.
	Sleep int `json:"sleep,omitempty"`
	// Close closes stdin.
	Close   bool `json:"close,omitempty"`
	Timeout int  `json:"timeout,omitempty"`
}

// TUIStep is one action of an interactive run.
type TUIStep struct {
	// Preset expands to a standard sequence: "start" answers the
	// folder trust dialog with "Yes" (capture "trust") and waits for
	// the prompt (capture "start"); "ask" types the run's prompt and
	// sends it.
	Preset string `json:"preset,omitempty"`
	// Type types text (literally); Key sends tmux key names
	// ("Enter", "Escape", "C-c", "Down").
	Type string `json:"type,omitempty"`
	Key  string `json:"key,omitempty"`
	// Wait waits for a regular expression on the screen (Timeout
	// seconds, default 30); the run goes on when it times out.
	Wait string `json:"wait,omitempty"`
	// Settle waits until the screen is unchanged for this many
	// milliseconds (at most Timeout seconds).
	Settle int `json:"settle,omitempty"`
	// Capture stores the screen under this name.
	Capture string `json:"capture,omitempty"`
	// Colours keeps the capture's colours and attributes (SGR codes).
	Colours bool `json:"colours,omitempty"`
	// Size makes the terminal COLUMNSxROWS ("60x24"; it starts as
	// 120x40).
	Size    string `json:"size,omitempty"`
	Timeout int    `json:"timeout,omitempty"`
	// Since waits until this many seconds have passed since the folder
	// was trusted (the start preset's Enter), so that both programs'
	// timed notices (the effort notice and "← for agents" for 10 s,
	// "1 teammate started" for 5 s after it) are gone on both sides.
	Since int `json:"since,omitempty"`
	// mark records the moment Since counts from.
	mark bool
}

// presets are the standard TUI sequences.
var presets = map[string][]TUIStep{
	"start": {
		{Wait: "Yes, I trust this folder", Timeout: 60}, {Settle: 800}, {Capture: "trust"},
		{Key: "Down"}, {Key: "Enter", mark: true},
		{Wait: `shift\+tab to cycle|for shortcuts`, Timeout: 60}, {Settle: 2500, Timeout: 40}, {Capture: "start"},
	},
	"ask": {{Type: "{{prompt}}"}, {Key: "Enter"}},
}

// Expand returns the steps with the presets expanded.
func expandSteps(steps []TUIStep) []TUIStep {
	var out []TUIStep
	for _, st := range steps {
		if p, ok := presets[st.Preset]; ok {
			out = append(out, p...)
			continue
		}
		out = append(out, st)
	}
	return out
}

// Run is one scenario variant in one mode.
type Run struct {
	Scenario string // scenario name
	Variant  string // "" for the scenario itself
	Mode     string
	Desc     string
	Prompt   string
	Args     []string
	CCArgs   []string
	SxhArgs  []string
	Env      map[string]string
	Settings map[string]any
	Files    map[string]string
	Network  string
	CI       bool
	Before   []Step
	Script   stub.Script
	TUI      []TUIStep
	SDK      []SDKStep
	Timeout  int
}

// ID names the run: scenario[/variant].mode.
func (r Run) ID() string { return r.Name() + "." + r.Mode }

// Name is scenario[/variant].
func (r Run) Name() string {
	if r.Variant == "" {
		return r.Scenario
	}
	return r.Scenario + "/" + r.Variant
}

// FileID is ID with the slash replaced, for file names.
func (r Run) FileID() string { return strings.ReplaceAll(r.ID(), "/", "_") }

// LoadScenarios reads every scenario of dir, sorted by name.
func LoadScenarios(dir string) ([]Scenario, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	sort.Strings(paths)
	var out []Scenario
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		var s Scenario
		dec := json.NewDecoder(strings.NewReader(string(b)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&s); err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		if s.Name == "" {
			s.Name = strings.TrimSuffix(filepath.Base(p), ".json")
		}
		out = append(out, s)
	}
	return out, nil
}

// Runs expands the scenario's variants and modes.
func (s Scenario) Runs() []Run {
	base := Run{
		Scenario: s.Name, Desc: s.Description, Prompt: s.Prompt,
		Args: s.Args, CCArgs: s.CCArgs, SxhArgs: s.SxhArgs, Env: s.Env, Settings: s.Settings,
		Files: s.Files, Network: s.Network, CI: s.CI, Before: s.Before, Script: s.Script,
		TUI: s.TUI, SDK: s.SDK, Timeout: s.Timeout,
	}
	if base.Network == "" {
		base.Network = NetBaseURL
	}
	if base.Timeout == 0 {
		base.Timeout = 120
	}
	variants := s.Variants
	if len(variants) == 0 {
		variants = []Variant{{}}
	}
	var out []Run
	for _, v := range variants {
		r := base
		r.Variant = v.Name
		if v.Prompt != "" {
			r.Prompt = v.Prompt
		}
		r.Args = append(append([]string(nil), base.Args...), v.Args...)
		r.Env = mergeMap(base.Env, v.Env)
		if v.Settings != nil {
			r.Settings = v.Settings
		}
		if v.Network != "" {
			r.Network = v.Network
		}
		if v.Script != nil {
			r.Script = *v.Script
		}
		if v.CI != nil {
			r.CI = *v.CI
		}
		if v.Before != nil {
			r.Before = v.Before
		}
		if v.TUI != nil {
			r.TUI = v.TUI
		}
		if v.SDK != nil {
			r.SDK = v.SDK
		}
		modes := s.Modes
		if len(v.Modes) > 0 {
			modes = v.Modes
		}
		for _, m := range modes {
			rm := r
			rm.Mode = m
			out = append(out, rm)
		}
	}
	return out
}

func mergeMap(a, b map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}

// expand replaces the run's placeholders in s.
func expand(s, ws string) string { return strings.ReplaceAll(s, "{{ws}}", ws) }

// ScriptFor returns the run's script with {{ws}} expanded.
func (r Run) ScriptFor(ws string) (*stub.Script, error) {
	b, err := json.Marshal(r.Script)
	if err != nil {
		return nil, err
	}
	// The workspace path is JSON-escaped like any string value.
	q, _ := json.Marshal(ws)
	b = []byte(strings.ReplaceAll(string(b), "{{ws}}", strings.Trim(string(q), `"`)))
	return stub.ParseScript(b)
}
