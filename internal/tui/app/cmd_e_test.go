package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs/powerup"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// Group E commands (Claude Code 2.1.337 commands sxh lacked): golden
// texts from the bundle (docs/cc-parity/commands-audit.md §4).

func TestRadioStickersStub(t *testing.T) {
	f := cfgFixture(t, nil, withRecords(nil), recFeatures...)
	f.command("/radio")
	wantRecord(t, f, "radio", "", "/radio comes from Extras, which isn't running in this session.", "", false)
	f.command("/stickers")
	wantRecord(t, f, "stickers", "", "/stickers comes from Extras, which isn't running in this session.", "", false)
	for _, e := range f.m.commandEntries() {
		if e.Name == "radio" || e.Name == "stickers" {
			t.Fatalf("/%s is listed; Claude Code hides it", e.Name)
		}
	}
}

func TestTUICommand(t *testing.T) {
	f := cfgFixture(t, nil, withRecords(nil), recFeatures...)
	f.command("/tui")
	wantRecord(t, f, "tui", "", "Current renderer: fullscreen. Usage: /tui <classic|fullscreen>", "system", false)
	f.command("/tui Weird")
	wantRecord(t, f, "tui", "Weird", `Unknown renderer "weird". Usage: /tui <classic|fullscreen>`, "system", false)
	f.command("/tui classic")
	wantRecord(t, f, "tui", "classic", "sxh only has the fullscreen renderer.", "system", false)
	f.command("/tui fullscreen")
	wantRecord(t, f, "tui", "fullscreen", "Already using the fullscreen renderer.", "system", false)
	raw, err := os.ReadFile(filepath.Join(f.m.o.ConfigDir, "settings.json"))
	if err != nil || !strings.Contains(string(raw), `"tui": "fullscreen"`) {
		t.Fatalf("settings.json %s (%v); want tui fullscreen", raw, err)
	}
}

func TestRecapCommand(t *testing.T) {
	f := cfgFixture(t, nil, withRecords(func(l *daemonlink.FakeLink) {
		l.Respond("session.side_query", map[string]any{"answer": "  Fixing the parser; next: tests.  "})
	}), append([]string{gateSidePurpose}, recFeatures...)...)
	f.command("/recap")
	wantRecord(t, f, "recap", "", "Nothing to recap yet — send a message first.", "", false)
	it := item("it-1", "turn-1", state.ItemUser, 1, map[string]any{"text": "fix the parser"})
	f.m.s.PutLocalItem(it)
	f.command("/recap")
	wantRecord(t, f, "recap", "", "Fixing the parser; next: tests.", "", false)
	var p map[string]any
	lastParams(t, f.link, "session.side_query", &p)
	if p["purpose"] != "away_summary" {
		t.Fatalf("side_query params %v", p)
	}
	f.link.Respond("session.side_query", map[string]any{"answer": ""})
	f.command("/recap")
	wantRecord(t, f, "recap", "", "Couldn't generate a recap. Run with --debug for details.", "", false)
}

func TestCCTokens(t *testing.T) {
	for n, want := range map[int64]string{999: "999", 100000: "100k", 200000: "200k", 150000: "150k",
		1000000: "1m", 1500000: "1.5m", 10000000: "10m", 1234567: "1.2m"} {
		if got := ccTokens(n); got != want {
			t.Errorf("ccTokens(%d) = %q, want %q", n, got, want)
		}
	}
	for in, want := range map[string]int64{"200k": 200000, "1m": 1000000, "200": 200000, "250000": 250000} {
		if auto, n, ok := parseACWindow(in); auto || !ok || n != want {
			t.Errorf("parseACWindow(%q) = %v %d %v", in, auto, n, ok)
		}
	}
	for _, in := range []string{"50", "99k", "x", ""} {
		if _, _, ok := parseACWindow(in); ok {
			t.Errorf("parseACWindow(%q) accepted", in)
		}
	}
	if got := acEnvWarning("abc", true); got != `CLAUDE_CODE_AUTO_COMPACT_WINDOW="abc" isn't a usable size, so sxh ignores it. Set it to a size of at least 100k, such as 200k or 200000, or unset it.` {
		t.Errorf("env warning %q", got)
	}
	if got := acEnvWarning("50k", true); got != `CLAUDE_CODE_AUTO_COMPACT_WINDOW="50k" reads as 50,000 tokens, so sxh treats it as the 100k minimum. Set it to a size of at least 100k, such as 200k or 200000, or unset it.` {
		t.Errorf("env warning %q", got)
	}
}

// acFixture answers session.context from the window in the settings
// file the command writes.
func acFixture(t *testing.T) *fixture {
	t.Helper()
	var f *fixture
	f = cfgFixture(t, nil, withRecords(func(l *daemonlink.FakeLink) {
		l.Handle("session.context", func(any) (any, error) {
			res := map[string]any{"model": "gpt-6-luna", "context_window": 400000, "context_window_source": "catalog", "auto_compact": true}
			if f != nil {
				raw, _ := os.ReadFile(filepath.Join(f.m.o.ConfigDir, "settings.json"))
				if i := strings.Index(string(raw), `"autoCompactWindow": `); i >= 0 {
					v := strings.TrimSpace(strings.SplitN(string(raw)[i+len(`"autoCompactWindow": `):], "\n", 2)[0])
					if n, err := strconv.ParseInt(strings.TrimSuffix(v, ","), 10, 64); err == nil {
						res["auto_compact_window"], res["auto_compact_window_source"] = n, "settings"
					}
				}
			}
			return res, nil
		})
	}), append([]string{"context_accounting"}, recFeatures...)...)
	return f
}

func TestAutocompactArgs(t *testing.T) {
	f := acFixture(t)
	f.command("/autocompact 200k")
	wantRecord(t, f, "autocompact", "200k", "Auto-compact window for gpt-6-luna set to 200k tokens", "", false)
	raw, _ := os.ReadFile(filepath.Join(f.m.o.ConfigDir, "settings.json"))
	if !strings.Contains(string(raw), `"gpt-6-luna"`) || !strings.Contains(string(raw), `"autoCompactWindow": 200000`) {
		t.Fatalf("settings.json: %s", raw)
	}
	f.command("/autocompact 600k")
	wantRecord(t, f, "autocompact", "600k", "Auto-compact window for gpt-6-luna set to 600k tokens (capped to model limit of 400k)", "", false)
	f.command("/autocompact reset")
	wantRecord(t, f, "autocompact", "reset", "Auto-compact window for gpt-6-luna set to auto", "", false)
	f.command("/autocompact 50")
	wantRecord(t, f, "autocompact", "50", "Couldn't parse '50'. Expected 'auto' or at least 100k tokens (e.g. 500k, 200000, or 200 as shorthand)", "", false)
	f.command("/autocompact not now")
	wantRecord(t, f, "autocompact", "not now", "Autocompact unchanged · /autocompact to set a size", "", false)
}

func TestAutocompactDialog(t *testing.T) {
	f := acFixture(t)
	f.command("/autocompact")
	f.mustContain("Auto-compact window", "Current setting for gpt-6-luna: auto", "strongly", "Window: auto")
	f.key("esc")
	wantRecord(t, f, "autocompact", "", "Auto-compact window for gpt-6-luna unchanged: auto", "", false)
	f.command("/autocompact")
	f.key("right")
	f.key("right")
	f.mustContain("Window: 200k tokens")
	f.key("enter")
	wantRecord(t, f, "autocompact", "", "Auto-compact window for gpt-6-luna set to 200k tokens", "", false)
	f.command("/autocompact")
	f.mustContain("Current setting for gpt-6-luna: 200k tokens (from settings)", "Window: 200k tokens")
	f.key("enter")
	wantRecord(t, f, "autocompact", "", "Auto-compact window for gpt-6-luna unchanged: 200k tokens (from settings)", "", false)
}

func TestScrollSpeedDialog(t *testing.T) {
	scrollEnv(t, map[string]string{"TERM_PROGRAM": "ghostty"})
	f := cfgFixture(t, nil, withRecords(nil), recFeatures...)
	f.command("/scroll-speed")
	f.mustContain("Scroll speed", "Speed: 1 line per notch (auto)", "Terminal:  Ghostty · ", "Scroll to feel it")
	f.key("right")
	f.mustContain("Speed: 2 lines per notch (auto is 1)")
	if b := f.m.scrollBase(); b != 2 {
		t.Fatalf("live base %v", b)
	}
	f.key("esc")
	wantRecord(t, f, "scroll-speed", "", "Scroll speed unchanged", "", false)
	if b := f.m.scrollBase(); b != 1 {
		t.Fatalf("base after esc %v", b)
	}
	f.command("/scroll-speed")
	f.key("right")
	f.key("right")
	f.key("enter")
	wantRecord(t, f, "scroll-speed", "", "Scroll speed set to 3 lines per notch · saved to `~/.sxh/settings.json`", "", false)
	raw, _ := os.ReadFile(filepath.Join(f.m.o.ConfigDir, "settings.json"))
	if !strings.Contains(string(raw), `"CLAUDE_CODE_SCROLL_SPEED": "3"`) {
		t.Fatalf("settings.json: %s", raw)
	}
	if b := f.m.scrollBase(); b != 3 {
		t.Fatalf("saved base %v", b)
	}
	f.command("/scroll-speed")
	f.mustContain("Speed: 3 lines per notch (auto is 1)")
	f.key("r")
	f.key("enter")
	wantRecord(t, f, "scroll-speed", "", "Scroll speed reset to auto (1 line per notch) · removed from `~/.sxh/settings.json`", "", false)
	raw, _ = os.ReadFile(filepath.Join(f.m.o.ConfigDir, "settings.json"))
	if strings.Contains(string(raw), "SCROLL_SPEED") {
		t.Fatalf("settings.json kept the speed: %s", raw)
	}
}

// sbFixture answers sandbox.status and sandbox.update from a fake state.
func sbFixture(t *testing.T, st map[string]any) (*fixture, *[]map[string]any) {
	t.Helper()
	var updates []map[string]any
	f := cfgFixture(t, nil, withRecords(func(l *daemonlink.FakeLink) {
		l.Handle("sandbox.status", func(any) (any, error) { return st, nil })
		l.Handle("sandbox.update", func(p any) (any, error) {
			raw, _ := json.Marshal(p)
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			updates = append(updates, m)
			for k, v := range m {
				st[k] = v
			}
			if e, ok := m["exclude"].(string); ok {
				st["excluded_commands"] = []any{e}
			}
			return map[string]any{"path": "/home/u/.sxh/settings.json", "changed": true, "status": st}, nil
		})
	}), append([]string{"sandbox", "sandbox_update"}, recFeatures...)...)
	return f, &updates
}

func TestSandboxCommand(t *testing.T) {
	st := map[string]any{"platform": "linux", "backend": "bubblewrap", "available": true, "enabled": false,
		"allow_unsandboxed_commands": true, "excluded_commands": []any{},
		"dependencies": []any{map[string]any{"name": "bwrap", "found": true, "required": true}, map[string]any{"name": "socat", "found": false}}}
	f, updates := sbFixture(t, st)
	f.command("/sandbox exclude")
	wantRecord(t, f, "sandbox", "exclude", `Nothing excluded. Add a pattern, like /sandbox exclude "npm run test:*"`, "", true)
	f.command(`/sandbox exclude "npm run test:*"`)
	wantRecord(t, f, "sandbox", `exclude "npm run test:*"`, `Added "npm run test:*" to excluded commands in /home/u/.sxh/settings.json`, "", false)
	if u := (*updates)[0]; u["exclude"] != "npm run test:*" {
		t.Fatalf("update %v", u)
	}
	f.command("/sandbox frob")
	wantRecord(t, f, "sandbox", "frob", `Unknown subcommand "frob". Available: exclude`, "", true)

	f.command("/sandbox")
	f.mustContain("Sandbox", "Mode", "Overrides", "Config", "Sandbox commands, with auto-allow", "No sandbox", "Auto-allow mode:")
	// The focus starts on the tab row (Claude Code 2.1.351): Enter does
	// nothing there, Down enters the list on the current mode.
	f.mustContain("↓ to navigate · ←/→ to switch · esc to close", "✔ No sandbox", "Learn more: https://code.claude.com/docs/en/sandboxing")
	f.key("enter")
	f.mustContain("Auto-allow mode:")
	f.key("down")
	f.mustContain("↑/↓ to navigate · ←/→ to switch · enter to select · esc to close")
	f.key("enter") // the cursor is on the current mode: No sandbox
	wantRecord(t, f, "sandbox", "", "○ Sandbox disabled", "", false)
	f.command("/sandbox")
	f.key("down")
	f.key("up")
	f.key("up")
	f.key("enter")
	wantRecord(t, f, "sandbox", "", "✓ Sandbox enabled with auto-allow for bash commands", "", false)
	if u := (*updates)[len(*updates)-1]; u["enabled"] != true || u["auto_allow"] != true {
		t.Fatalf("update %v", u)
	}
	if d := sandboxDescription(sandboxCache(f.m)); d != "✔ sandbox enabled (auto-allow), fallback allowed (⏎ to configure)" {
		t.Fatalf("description %q", d)
	}
	f.command("/sandbox")
	f.key("right")
	f.mustContain("✔ Allow unsandboxed fallback", "Strict sandbox mode:", "sxh can retry with dangerouslyDisableSandbox",
		"Learn more: https://code.claude.com/docs/en/sandboxing#configure-sandboxing")
	f.key("down")
	f.key("down")
	f.key("enter")
	wantRecord(t, f, "sandbox", "", "✓ Strict sandbox mode - all commands must run in sandbox or be excluded via the `excludedCommands` option", "", false)
	f.command("/sandbox")
	f.key("right")
	f.key("right")
	f.mustContain("Excluded commands:", "npm run test:*", "←/→ to switch · esc to close")
	f.key("esc")
}

func TestSandboxManagedAndDeps(t *testing.T) {
	st := map[string]any{"platform": "linux", "backend": "bubblewrap", "managed": true, "enabled": true}
	f, _ := sbFixture(t, st)
	f.command("/sandbox")
	wantRecord(t, f, "sandbox", "", "Sandbox settings can't be changed here. Higher-priority settings override them.", "", true)
	st["managed"] = false
	st["errors"] = []any{"bubblewrap (bwrap) not installed"}
	st["dependencies"] = []any{map[string]any{"name": "bwrap", "found": false, "required": true}}
	f.command("/sandbox")
	// Claude Code 2.1.358 (live): labels end in a colon, what to install
	// is on its own row two cells right of the values, and the footer
	// names the tab keys with one tab too.
	f.mustContain("Dependencies", "  bubblewrap (bwrap):  ✘ not installed\n                         apt install bubblewrap\n  seccomp filter:      ✔ installed\n",
		"←/→ to switch · esc to close")
	if d := sandboxDescription(sandboxCache(f.m)); !strings.HasPrefix(d, "⚠ sandbox enabled") {
		t.Fatalf("description %q", d)
	}
	// Off and unable to run: the open circle, as when it is only off.
	c := *sandboxCache(f.m)
	c.st.Enabled = false
	if d := sandboxDescription(&c); d != "◯ sandbox disabled (⏎ to configure)" {
		t.Fatalf("description, off with errors: %q", d)
	}
}

// /insights: the command line and "analyzing your sessions…" show while
// the daemon makes the prompt; the prompt is then a command turn. Esc
// stops waiting and drops the late answer.
func TestInsightsProgressAndCancel(t *testing.T) {
	link := newScriptLink("builtin_prompts", gateCommandInvocation)
	link.on("commands.builtin_prompt", func(p map[string]any) (any, error) {
		return map[string]any{"name": p["name"], "prompt": "INSIGHTS-PROMPT"}, nil
	})
	f := newFixtureWith(t, fixtureOpts{link: link})
	cmd := f.m.runBuiltinPrompt("insights", "")
	rows := strings.Join(f.m.builtinPromptLiveRows(80), "\n")
	if !strings.Contains(rows, "/insights") || !strings.Contains(rows, "analyzing your sessions…") {
		t.Fatalf("live rows %q", rows)
	}
	f.key("esc")
	if len(f.m.builtinPromptLiveRows(80)) != 0 {
		t.Fatal("esc left the progress rows")
	}
	f.run(cmd, 3)
	if n := len(f.link.CallsTo("turn.submit")); n != 0 {
		t.Fatalf("a cancelled /insights submitted %d turns", n)
	}
	f.typeText("/insights")
	f.key("enter")
	calls := f.link.CallsTo("turn.submit")
	if len(calls) != 1 {
		t.Fatalf("turn.submit = %+v", calls)
	}
	if o, _ := calls[0].Args[2].(daemonlink.SubmitOptions); o.Command == nil || o.Command.Name != "insights" || o.Command.Prompt != "INSIGHTS-PROMPT" {
		t.Fatalf("submit command = %+v", o.Command)
	}
}

func TestPowerup(t *testing.T) {
	f := cfgFixture(t, nil, withRecords(nil), recFeatures...)
	f.command("/powerup")
	f.mustContain("Power-ups", "0/10 done", "Each power-up teaches one thing sxh can do", "Talk to your codebase", "@ files, line refs", "Dial the model",
		// Claude Code 2.1.341 (live): the aligned tagline column and the hint.
		"❯ ◯ Talk to your codebase        @ files, line refs", "◯ Undo anything                /rewind, esc twice", "↑/↓ to navigate · enter to view · esc to close")
	f.key("enter")
	f.mustContain("Talk to your codebase", "The model reads it", "◐ demo", "what does", "enter to mark done · esc to go back")
	f.advance(powerup.FrameEvery)
	f.mustContain("src/auth.ts")
	f.key("enter")
	f.mustContain("1/10 done")
	if raw, ok := f.m.prefs.Raw(powerupsUnlocked); !ok || !strings.Contains(string(raw), "at-mentions") {
		t.Fatalf("powerupsUnlocked %s %v", raw, ok)
	}
	f.key("down")
	f.key("enter")
	f.mustContain("Steer with modes", "Press shift+tab now", "default")
	f.key("shift+tab")
	f.mustContain("accept edits on")
	f.key("esc")
	f.mustContain("1/10 done")
	f.key("esc")
	wantRecord(t, f, "powerup", "", "Power-ups closed", "system", false)
}

func TestBackgroundCommand(t *testing.T) {
	f := cfgFixture(t, nil, withRecords(func(l *daemonlink.FakeLink) {
		l.Respond("session.update", map[string]any{})
	}), recFeatures...)
	f.command("/bg")
	wantRecord(t, f, "background", "", "Nothing to background yet. Send a message first.", "", false)
	if f.m.Exit().Backgrounded {
		t.Fatal("backgrounded with nothing to carry on")
	}
	// Claude Code 2.1.358, in a client that opened the agents view
	// before: the command is recorded without output and the agents view
	// opens with "Your session moved to the background".
	hubUI(f.m).held = true
	f.command("/background run the tests")
	wantRecord(t, f, "background", "run the tests", "", "", false)
	if f.m.Exit().Backgrounded || f.m.hub() == nil {
		t.Fatalf("agents view not open (exit %+v)", f.m.Exit())
	}
	var upd struct {
		Metadata map[string]string `json:"metadata"`
	}
	lastParams(t, f.link, "session.update", &upd)
	if upd.Metadata["background"] != "1" {
		t.Fatalf("session.update metadata %v", upd.Metadata)
	}
	if calls := f.link.CallsTo("turn.submit"); len(calls) != 1 || calls[0].Args[1] != "run the tests" {
		t.Fatalf("turn.submit %+v", calls)
	}
	// In a client that never opened the agents view the terminal is
	// freed with the backgrounded block (Claude Code 2.1.358, live).
	h := cfgFixture(t, nil, withRecords(func(l *daemonlink.FakeLink) {
		l.Respond("session.update", map[string]any{})
	}), recFeatures...)
	h.command("/background run the tests")
	if !h.m.Exit().Backgrounded || h.m.hub() != nil {
		t.Fatalf("not backgrounded in a client that never opened the agents view (exit %+v)", h.m.Exit())
	}
	// With the agents view turned off, sxh exits as Claude Code 2.1.337.
	t.Setenv("CLAUDE_CODE_DISABLE_AGENT_VIEW", "1")
	g := cfgFixture(t, nil, withRecords(func(l *daemonlink.FakeLink) {
		l.Respond("session.update", map[string]any{})
	}), recFeatures...)
	g.command("/background run the tests")
	if !g.m.Exit().Backgrounded {
		t.Fatal("not backgrounded with the agents view off")
	}
}

func TestSubtaskCommand(t *testing.T) {
	started := false
	f := cfgFixture(t, nil, withRecords(func(l *daemonlink.FakeLink) {
		l.Handle("agent.fork", func(any) (any, error) {
			if !started {
				started = true
				return map[string]any{"started": false}, nil
			}
			return map[string]any{"started": true, "name": "check-the-parser", "child_session_id": "ses-01J9ABCD"}, nil
		})
	}), append([]string{"agent_fork_directive"}, recFeatures...)...)
	f.command("/subtask")
	wantRecord(t, f, "subtask", "", "Usage: /subtask <task>", "system", false)
	f.command("/subtask check the parser tests")
	wantRecord(t, f, "subtask", "check the parser tests", "Can't start a subtask yet. Send a message first.", "system", false)
	f.command("/subtask check the parser tests")
	wantRecord(t, f, "subtask", "check the parser tests", "⑂ forked check-the-parser (ABCD)", "system", false)
}
