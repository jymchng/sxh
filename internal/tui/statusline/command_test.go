package statusline

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

func TestParseCommandConfig(t *testing.T) {
	for _, raw := range []string{"", "null", " "} {
		if c, err := ParseCommandConfig(json.RawMessage(raw)); err != nil || c.Enabled() {
			t.Errorf("%q: %+v %v", raw, c, err)
		}
	}
	c, err := ParseCommandConfig(json.RawMessage(`{"type": "command", "command": "~/s.sh", "padding": 2, "refreshInterval": 5}`))
	if err != nil || !c.Enabled() || c != (CommandConfig{Type: "command", Command: "~/s.sh", Padding: 2, RefreshInterval: 5}) {
		t.Fatalf("%+v %v", c, err)
	}
	// The type defaults to command.
	if c, err := ParseCommandConfig(json.RawMessage(`{"command": "date"}`)); err != nil || c.Type != "command" {
		t.Fatalf("%+v %v", c, err)
	}
	for raw, want := range map[string]string{
		`{"type": "http", "command": "x"}`:           `statusLine.type: "http" is not supported`,
		`{"command": "  "}`:                          "statusLine.command: empty",
		`{"command": "x", "padding": -1}`:            "statusLine.padding",
		`"echo hi"`:                                  "statusLine:",
		`{"command": "x", "padding": "wide"}`:        "statusLine:",
		`{"command": ["x"]}`:                         "statusLine:",
		`{"type": "command", "refreshInterval": 3}`:  "statusLine.command: empty",
		`{"type": "", "command": "", "padding": 10}`: "statusLine.command: empty",
	} {
		c, err := ParseCommandConfig(json.RawMessage(raw))
		if err == nil || !strings.Contains(err.Error(), want) || c.Enabled() {
			t.Errorf("%s: %+v, error %v, want %q", raw, c, err, want)
		}
	}
}

func TestInputOmitsWhatIsUnknown(t *testing.T) {
	raw, _ := json.Marshal(Input{SessionID: "ses-1"})
	if string(raw) != `{"session_id":"ses-1","output_style":{"name":""},"exceeds_200k_tokens":false,"fast_mode":false,"thinking":{"enabled":false}}` {
		t.Fatalf("%s", raw)
	}
	pct, usd := int64(12), 0.5
	raw, _ = json.Marshal(Input{
		SessionID: "s", Cwd: "/w", Version: "1.0",
		Model:         &InputModel{ID: "m", DisplayName: "M"},
		Effort:        &InputEffort{Level: "high"},
		Workspace:     &InputWorkspace{CurrentDir: "/w", ProjectDir: "/p"},
		Cost:          &InputCost{TotalCostUSD: &usd, TotalAPIDurationMS: 900},
		ContextWindow: &InputContext{ContextWindowSize: 1000, UsedPercentage: &pct, TotalInputTokens: 120, TotalOutputTokens: 7},
		Sxh:           &InputSxh{SessionState: "ACTIVE", Connection: "connected"},
	})
	for _, want := range []string{`"model":{"id":"m","display_name":"M"}`, `"effort":{"level":"high"}`, `"workspace":{"current_dir":"/w","project_dir":"/p","added_dirs":null}`,
		`"cost":{"total_cost_usd":0.5,"total_duration_ms":0,"total_api_duration_ms":900,"total_lines_added":0,"total_lines_removed":0}`, `"used_percentage":12`, `"pending_approvals":0`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("input lacks %s: %s", want, raw)
		}
	}
}

func TestRunCommand(t *testing.T) {
	ctx := context.Background()
	// Commands that should finish get a generous budget: a loaded machine
	// (the full parallel test run) can take over a second to start a shell.
	const budget = 10 * time.Second
	// stdin reaches the command; the first non-empty line is the result.
	out, err := RunCommand(ctx, `printf '\n\n'; cat | tr a-z A-Z; echo; echo second`, []byte(`{"session_id":"x"}`), budget)
	if err != nil || out != `{"SESSION_ID":"X"}` {
		t.Fatalf("%q %v", out, err)
	}
	// No output is an empty line, not an error.
	if out, err := RunCommand(ctx, "true", nil, 0); err != nil || out != "" {
		t.Fatalf("%q %v", out, err)
	}
	// A failing command reports its status and the first stderr line.
	_, err = RunCommand(ctx, `echo partial; printf 'bad \033[31mthing\033[0m\nmore\n' >&2; exit 4`, nil, budget)
	if err == nil || err.Error() != "exit status 4: bad thing" {
		t.Fatalf("error %v", err)
	}
	if _, err = RunCommand(ctx, "/nonexistent/sxh-statusline", nil, budget); err == nil || !strings.Contains(err.Error(), "exit status 127") {
		t.Fatalf("error %v", err)
	}
	// A slow command is stopped at the timeout, even with a child that
	// keeps the pipe open.
	start := time.Now()
	_, err = RunCommand(ctx, "sleep 10 & sleep 10", nil, 150*time.Millisecond)
	if err == nil || err.Error() != "timed out after 150ms" {
		t.Fatalf("error %v", err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("the timeout took %s", d)
	}
	// A cancelled context ends the run.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = RunCommand(cctx, "sleep 10", nil, time.Second); err == nil {
		t.Fatal("no error for a cancelled context")
	}
	// Output is capped.
	out, err = RunCommand(ctx, `head -c 200000 /dev/zero | tr '\0' x`, nil, 5*time.Second)
	if err != nil || term.Width(out) != maxCells {
		t.Fatalf("width %d, %v", term.Width(out), err)
	}
}

func TestSanitizeOutput(t *testing.T) {
	for in, want := range map[string]string{
		"plain text":                                "plain text",
		"\x1b[32mgreen\x1b[0m":                      "\x1b[32mgreen\x1b[0m\x1b[m",
		"\x1b[38;5;208m\x1b[1mbold\x1b[m tail":      "\x1b[38;5;208m\x1b[1mbold\x1b[m tail\x1b[m",
		"a\x1b[2Jb\x1b[Hc\x1b[?25ld":                "abcd",
		"a\x1b]0;title\x07b":                        "ab",
		"a\x1b]8;;http://x\x1b\\link\x1b]8;;\x1b\\": "alink",
		"tab\there\rcr":                             "tab here cr",
		"\x1b[31":                                   "",
		"cut \x1b[":                                 "cut ",
		"\x1b[>4;2m mode":                           " mode",
		"\x1b[31;1":                                 "",
	} {
		got := SanitizeOutput(in)
		if got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
		// Whatever comes in, only SGR sequences survive.
		rest := ansi.Strip(got)
		if strings.ContainsAny(rest, "\x1b\x07\r\n\t") {
			t.Errorf("%q: control characters left in %q", in, got)
		}
	}
	long := SanitizeOutput(strings.Repeat("\x1b[31mab", 200))
	if term.Width(long) != maxCells || !strings.HasSuffix(long, "\x1b[m") {
		t.Fatalf("long output: %d cells", term.Width(long))
	}
}

func TestFooterRightOverride(t *testing.T) {
	s := state.New()
	s.Load(state.Snapshot{Session: state.SessionInfo{ID: "s", Config: map[string]string{"model": "gpt-6-luna"}}})
	c := Ctx{S: s, Theme: theme.Default(), Glyphs: term.Unicode, ComposerEmpty: true, Keys: func(string) string { return "?" }}
	plain := func() string { return strings.TrimRight(ansi.Strip(Footer(c, "", 80)), " ") }
	if got := plain(); got != "  ? for shortcuts" {
		t.Fatalf("built-in footer (no model name): %q", got)
	}

	// The command's line replaces the built-in right side, and
	// `? for shortcuts` goes (Claude Code hides it beside a custom
	// status line).
	s.SetExt(ExtCommand, &CommandState{Text: "calc ⎇ main"})
	if got := plain(); !strings.HasSuffix(got, "calc ⎇ main") || strings.Contains(got, "gpt-6-luna") || strings.Contains(got, "for shortcuts") {
		t.Fatalf("command footer: %q", got)
	}
	if w := term.Width(Footer(c, "", 80)); w > 80 {
		t.Fatalf("footer is %d cells", w)
	}
	// Padding moves it left; coloured output is passed through.
	s.SetExt(ExtCommand, &CommandState{Text: "\x1b[32mok\x1b[m", Padding: 3})
	full := Footer(c, "", 80)
	if !strings.Contains(full, "\x1b[32mok\x1b[m") || !strings.HasSuffix(ansi.Strip(full), "ok   ") {
		t.Fatalf("padded footer: %q", full)
	}
	// An empty line shows nothing on the right.
	s.SetExt(ExtCommand, &CommandState{})
	if got := plain(); got != "" {
		t.Fatalf("empty output: %q", got)
	}
	// An error is shown, shortened, and never widens the row.
	s.SetExt(ExtCommand, &CommandState{Err: "exit status 1: " + strings.Repeat("very long ", 30) + "\x1b[2J"})
	got := plain()
	if !strings.Contains(got, "statusline: exit status 1: very long") || term.Width(Footer(c, "", 80)) > 80 || strings.Contains(got, "\x1b") {
		t.Fatalf("error footer: %q", got)
	}
	// A toast still wins.
	if got := ansi.Strip(Footer(c, "Saved", 80)); !strings.Contains(got, "Saved") || strings.Contains(got, "statusline:") {
		t.Fatalf("toast: %q", got)
	}

	// Without a command, ExtHideRight hides the built-in right side.
	s.SetExt(ExtCommand, nil)
	s.SetExt(ExtHideRight, true)
	if got := plain(); strings.Contains(got, "gpt-6-luna") {
		t.Fatalf("hidden right side: %q", got)
	}
	s.SetExt(ExtHideRight, false)
	if got := plain(); got != "  ? for shortcuts" { // no model name on the right
		t.Fatalf("right side back: %q", got)
	}
	// No session: no override, no panic.
	c.S = nil
	Footer(c, "", 80)
}

// Claude Code drops a refreshInterval under 1 or not a number
// (number().min(1).optional().catch(undefined)); a fraction is kept.
func TestRefreshIntervalAsClaudeCode(t *testing.T) {
	for raw, want := range map[string]time.Duration{
		`{"command": "x", "refreshInterval": 0}`:      0,
		`{"command": "x", "refreshInterval": -2}`:     0,
		`{"command": "x", "refreshInterval": "5"}`:    0,
		`{"command": "x", "refreshInterval": 1.5}`:    1500 * time.Millisecond,
		`{"command": "x", "refreshInterval": 10}`:     10 * time.Second,
		`{"command": "x", "hideVimModeIndicator": 1}`: -1,
	} {
		c, err := ParseCommandConfig(json.RawMessage(raw))
		if want < 0 {
			if err == nil {
				t.Errorf("%s: no error", raw)
			}
			continue
		}
		if err != nil || c.Refresh() != want {
			t.Errorf("%s: %v %v, want %v", raw, c.Refresh(), err, want)
		}
	}
}
