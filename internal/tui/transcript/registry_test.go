package transcript

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

func viewText(m *Model, s *state.Session, o Options) string {
	return strings.Join(strip(m.View(s, 80, 24, o)), "\n")
}

func TestRegisterToolSeam(t *testing.T) {
	RegisterTool("deploy", ToolRenderer{
		Title: "Deploy",
		Arg:   func(a json.RawMessage) string { return argString(a, "env") },
		Body: func(call, result *state.Item, c RenderCtx) []string {
			_, out, _ := result.ToolResult()
			return ResultRows(c, []string{"Deployed: " + out})
		},
	})
	t.Cleanup(func() {
		regMu.Lock()
		delete(toolRenderers, "deploy")
		regMu.Unlock()
	})
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "ship it")
	f.runTool("T1", "c1", "deploy", map[string]any{"env": "staging"}, "v42", false)
	f.runTool("T1", "c2", "deploy", map[string]any{"env": "prod"}, "boom", true)
	got := viewText(m, f.s, opts())
	for _, want := range []string{"● Deploy(staging)\n  ⎿ \u00a0Deployed: v42", "● Deploy(prod)\n  ⎿ \u00a0Error: boom"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}

func TestUnknownToolFallsBackToRawNameAndJSON(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	f.runTool("T1", "c1", "mcp__thing", map[string]any{"b": 2, "a": "x"}, "", false)
	got := viewText(m, f.s, opts())
	if !strings.Contains(got, `● mcp__thing({"a":"x","b":2})`+"\n  ⎿ \u00a0(No output)") {
		t.Errorf("fallback header and empty output:\n%s", got)
	}
}

func TestRegisterItemRendererSeam(t *testing.T) {
	RegisterItemRenderer("agent_message", func(it *state.Item, c RenderCtx) []string {
		return []string{"› from peer: " + it.Text()}
	})
	RegisterItemRenderer("hidden_kind", func(*state.Item, RenderCtx) []string { return nil })
	t.Cleanup(func() {
		RegisterItemRenderer("agent_message", nil)
		RegisterItemRenderer("hidden_kind", nil)
	})
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	f.item("T1", "agent_message", map[string]any{"text": "hello"})
	f.item("T1", "hidden_kind", map[string]any{"text": "secret"})
	f.item("T1", "future_kind", map[string]any{})
	got := viewText(m, f.s, opts())
	if !strings.Contains(got, "❯ x") || !strings.Contains(got, "\n\n› from peer: hello\n\n  (future_kind)") {
		t.Errorf("custom renderer, hidden item (no blank rows) and generic unknown kind:\n%s", got)
	}
	if strings.Contains(got, "secret") {
		t.Error("a renderer returning nil hides the item")
	}
}

func TestMissingAndOrphanItems(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	// message.created whose item could not be fetched: a Missing stub.
	f.seq++
	f.apply(state.Event{Envelope: events.Envelope{Type: "message.created", Sequence: f.seq,
		Payload: mustJSON(t, map[string]any{"item_id": "gone", "turn_id": "T1", "type": "assistant_message"})}})
	f.result("T1", "nocall", "orphan output", false)
	got := viewText(m, f.s, opts())
	if !strings.Contains(got, "  ⎿ \u00a0(content unavailable)") || !strings.Contains(got, "  ⎿ \u00a0orphan output") {
		t.Errorf("missing item placeholder and orphan result:\n%s", got)
	}
}

func TestHeaderLines(t *testing.T) {
	c := RenderCtx{W: 80, O: opts().withDefaults()}
	if got := renderHeader(Header{}, c); got != nil {
		t.Errorf("a zero header renders nothing, got %q", got)
	}
	got := strip(renderHeader(Header{Version: "v0.2.0", Cwd: "~/a/b"}, c))
	want := []string{"", "▄▀▀▀ ▀▄ ▄▀ █     sxh v0.2.0", " ▀▀▄   █   █▀▀▄  ~/a/b", "▀▀▀  ▄▀ ▀▄ ▀  ▀"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("lines with empty values are omitted:\n%q\nwant\n%q", got, want)
	}
	// A session the agents view started; the folder gives way, not the
	// mark.
	got = strip(renderHeader(Header{Version: "v0.2.0", Mark: "@sxh", Cwd: "~/a/b"}, c))
	if got[2] != " ▀▀▄   █   █▀▀▄  @sxh · ~/a/b" {
		t.Errorf("the mark: %q", got)
	}
	long := RenderCtx{W: 60, O: opts().withDefaults()}
	got = strip(renderHeader(Header{Version: "v0.2.0", Mark: "@sxh", Cwd: "~/" + strings.Repeat("folder/", 12) + "ws"}, long))
	if !strings.Contains(got[2], "@sxh · ~/") || !strings.HasSuffix(got[2], "/ws") || term.Width(got[2]) > 56 {
		t.Errorf("the mark with a long folder: %q", got[2])
	}
	// A narrow window: the mark and the folder are one text, wrapped at
	// its words (Claude Code 2.1.358, live, captures
	// cc-2.1.358/session-marks/agent-long-narrow.txt).
	narrow := RenderCtx{W: 40, O: opts().withDefaults()}
	text := strings.Join(strip(renderHeader(Header{Version: "v0.2.0", Mark: "@rev", Cwd: "~/a/b"}, narrow)), "\n")
	if !strings.Contains(text, "@rev · ~/a/b") {
		t.Errorf("the mark in a narrow window:\n%s", text)
	}
	text = strings.Join(strip(renderHeader(Header{Version: "v0.2.0", Mark: "@claude-code-guide", Cwd: "~/ws/proj"}, narrow)), "\n")
	if !strings.Contains(text, "@claude-code-guide ·\n") || !strings.Contains(text, "~/ws/proj") {
		t.Errorf("a long mark in a narrow window:\n%s", text)
	}
	c.O.Glyphs = term.ASCIIGlyphs
	got = strip(renderHeader(testHeader, c))
	if len(got) != 4 || got[0] != "" || got[1] != "sxh  sxh v0.1.0" || got[3] != "     ~/src/calc" {
		t.Errorf("ASCII logo is one row: %q", got)
	}
	// Claude Code names one version; the daemon's shows only when it is
	// not the client's.
	older := testHeader
	older.DaemonVersion = "v0.0.9"
	if got = strip(renderHeader(older, c)); got[1] != "sxh  sxh v0.1.0 - sxh-daemon v0.0.9" {
		t.Errorf("another daemon version: %q", got)
	}
	c = RenderCtx{W: 30, O: opts().withDefaults()}
	got = strip(renderHeader(Header{Cwd: "~/very/long/path/to/the/project"}, c))
	if strings.Join(got, "|") != "|▄▀▀▀ ▀▄ ▄▀ █     ~/…/to/the/pr| ▀▀▄   █   █▀▀▄  oject|▀▀▀  ▄▀ ▀▄ ▀  ▀" {
		t.Errorf("narrow: the cwd keeps its last three folders and wraps: %q", got)
	}
	// TERM-11, Claude Code 2.1.341 (live, 42 columns): each part on its
	// own lines beside the logo, centred on them; under 14 columns no
	// header.
	c = RenderCtx{W: 42, O: opts().withDefaults()}
	got = strip(renderHeader(Header{Version: "v0.1.0", DaemonVersion: "v0.1.0", Model: "Opus 5.5", Provider: "API Usage Billing", Cwd: "/home/u/.cache/slashal/runs/m3/ws"}, c))
	if strings.Join(got, "|") != "|                 sxh v0.1.0|▄▀▀▀ ▀▄ ▄▀ █     Opus 5.5| ▀▀▄   █   █▀▀▄  API Usage Billing|▀▀▀  ▄▀ ▀▄ ▀  ▀  /…/runs/m3/ws" {
		t.Errorf("42 columns: %q", got)
	}
	if got := renderHeader(Header{Version: "v0.1.0"}, RenderCtx{W: 13, O: opts().withDefaults()}); got != nil {
		t.Errorf("13 columns: %q", got)
	}
	if got := wrapHard("Claude Code v2.1.341", 7); strings.Join(got, "|") != "Claude|Code v2|.1.341" {
		t.Errorf("wrapHard: %q", got)
	}
}

func TestToolPhasesWithoutResult(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	f.call("T1", "c1", "Bash", map[string]any{"command": "deploy"})
	f.permission("permission.requested", "a1", "T1", "Bash", "c1", "")
	f.permission("permission.expired", "a1", "T1", "Bash", "c1", "")
	f.call("T1", "c2", "Bash", map[string]any{"command": "never ran"})
	f.finish("T1", state.TurnFailed, "")
	got := viewText(m, f.s, opts())
	for _, want := range []string{"● Bash(deploy)\n  ⎿ \u00a0Approval expired", "● Bash(never ran)\n  ⎿ \u00a0(No result)", "✻ Failed after 0s"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}

// LAUNCH-10: a safe-mode session shows Claude Code's notice under the
// header (2.1.339: "⚠ Safe mode: all customizations are off (CLAUDE.md,
// skills, plugins, hooks, MCP, agents, and more)" and, indented, how to
// leave it).
func TestHeaderSafeMode(t *testing.T) {
	c := RenderCtx{W: 110, O: opts().withDefaults()}
	h := testHeader
	h.SafeMode = "Restart without --safe-mode to turn customizations back on"
	got := strip(renderHeader(h, c))
	n := len(got)
	if n < 3 || got[n-3] != "" ||
		got[n-2] != "⚠ Safe mode: all customizations are off (CLAUDE.md, skills, plugins, hooks, MCP, agents, and more)" ||
		got[n-1] != "  Restart without --safe-mode to turn customizations back on" {
		t.Fatalf("safe-mode notice:\n%s", strings.Join(got, "\n"))
	}
	// Without the flag there is no notice.
	if plain := strip(renderHeader(testHeader, c)); len(plain) != n-3 {
		t.Fatalf("a normal header has %d lines, the safe one %d", len(plain), n)
	}
}

// LAUNCH-17: Claude Code 2.1.339's model line is "Opus 5.5 with high
// effort · API Usage Billing" when an effort level is set and "Sonnet
// 5.5 · API Usage Billing" on auto.
func TestHeaderEffort(t *testing.T) {
	c := RenderCtx{W: 110, O: opts().withDefaults()}
	h := testHeader
	h.Model, h.Provider, h.Effort = "Opus 5.5", "anthropic", "high"
	if got := strings.Join(strip(renderHeader(h, c)), "\n"); !strings.Contains(got, "Opus 5.5 with high effort · anthropic") {
		t.Fatalf("header with effort:\n%s", got)
	}
	h.Effort = ""
	if got := strings.Join(strip(renderHeader(h, c)), "\n"); !strings.Contains(got, "Opus 5.5 · anthropic") || strings.Contains(got, "effort") {
		t.Fatalf("header on auto:\n%s", got)
	}
	// No model, no effort words.
	h.Model, h.Effort = "", "high"
	if got := strings.Join(strip(renderHeader(h, c)), "\n"); strings.Contains(got, "effort") {
		t.Fatalf("effort without a model:\n%s", got)
	}
}

// OWN-122: the warning about the session's model is a row under the
// header, behind the warning sign, wrapped with a two-space indent, an
// empty row above it and above the notice that follows (Claude Code
// 2.1.358, live, parity runs oddcli2/model-unknown-claude-tui and
// model-remap-tui).
func TestHeaderModelWarning(t *testing.T) {
	c := RenderCtx{W: 120, O: opts().withDefaults()}
	h := Header{Version: "v0.1.0", Model: "claude-opus-5-7", Provider: "API Usage Billing", Cwd: "~/ws", AutoModeNotice: true,
		ModelWarning: `Model "claude-opus-5-7" isn't recognized · context assumed to be 1m tokens · update Claude Code, or see https://code.claude.com/docs/en/model-config`}
	got := strip(renderHeader(h, c))
	at := -1
	for i, l := range got {
		if strings.HasPrefix(l, "⚠ Model ") {
			at = i
		}
	}
	if at < 1 || got[at-1] != "" || got[at] != `⚠ Model "claude-opus-5-7" isn't recognized · context assumed to be 1m tokens · update Claude Code, or see` ||
		got[at+1] != "  https://code.claude.com/docs/en/model-config" || got[at+2] != "" || !strings.HasPrefix(got[at+3], "▎ Auto mode is now") {
		t.Fatalf("header:\n%s", strings.Join(got, "\n"))
	}
	if got := strip(renderHeader(Header{ModelWarning: "Claude Opus 4.5 retires January 22, 2027 · /model to switch"}, c)); len(got) < 2 || got[len(got)-1] != "⚠ Claude Opus 4.5 retires January 22, 2027 · /model to switch" || got[len(got)-2] != "" {
		t.Fatalf("alone: %q", got)
	}
}
