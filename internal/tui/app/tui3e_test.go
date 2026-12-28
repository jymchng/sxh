package app

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	plugdlg "github.com/sxh-io/sxh/internal/tui/dialogs/plugins"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Claude Code's externalEditorContext: the editor file starts with the
// last response as commented lines; everything up to the marker is
// removed when the editor returns.
func TestExternalEditorContext(t *testing.T) {
	if editorContext("") != "" {
		t.Fatal("no response, no context")
	}
	got := editorContext("First line\n\nSecond line")
	want := "# ─── sxh's last response (for reference; removed on save) ───\n" +
		"# First line\n#\n# Second line\n" +
		"# ─── Write your reply below this line ──────────────────────────\n\n"
	if got != want {
		t.Fatalf("context:\n%q\nwant\n%q", got, want)
	}
	if s := stripEditorContext(got + "my reply\n"); s != "my reply\n" {
		t.Fatalf("stripped: %q", s)
	}
	if s := stripEditorContext("no marker"); s != "no marker" {
		t.Fatalf("without the marker: %q", s)
	}
	// Only the last 50 lines are shown.
	var long []string
	for i := 0; i < 80; i++ {
		long = append(long, "l")
	}
	ctx := editorContext(strings.Join(long, "\n"))
	if !strings.Contains(ctx, "# … (earlier output truncated)\n") || strings.Count(ctx, "# l\n") != 50 {
		t.Fatalf("long response:\n%s", ctx)
	}
	// The last response is the assistant text since the last prompt.
	f := newFixture(t, daemonlink.RoleApprover)
	runningTurn(f)
	msg := f.ev("message.created", map[string]any{"item_id": "it-9", "turn_id": "turn-1", "type": state.ItemAssistant})
	msg.Item = item("it-9", "turn-1", state.ItemAssistant, 9, map[string]any{"text": "Done: mod() added."})
	f.emit(msg)
	if r := lastResponse(f.m.s); r != "Done: mod() added." {
		t.Fatalf("last response %q", r)
	}
}

// The second step back in the prompt history shows Claude Code's hint.
func TestHistorySearchHint(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	for _, p := range []string{"one", "two", "three"} {
		_ = f.m.comp.History().Append(composer.HistoryEntry{TS: f.clock.Now().UTC(), Workspace: f.m.o.Workspace, SessionID: f.m.s.ID(), Text: p})
	}
	f.key("up")
	if f.toastText() != "" {
		t.Fatalf("hint after one step: %q", f.toastText())
	}
	f.key("up")
	if f.toastText() != "ctrl+r to search history" {
		t.Fatalf("hint after two steps: %q", f.toastText())
	}
	f.advance(6 * time.Second)
	if f.toastText() != "" {
		t.Fatalf("the hint stays: %q", f.toastText())
	}
}

// The Auto theme follows the terminal's background and its colour
// scheme reports (DEC mode 2031); another theme stays.
func TestAutoThemeFollowsTheTerminal(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.m.cfg.themeName = "auto"
	f.send(uv.LightColorSchemeEvent{})
	if f.m.th.Name != "light" || f.m.o.Term.DarkBG {
		t.Fatalf("light scheme: theme %q", f.m.th.Name)
	}
	f.send(uv.DarkColorSchemeEvent{})
	if f.m.th.Name != "dark" || !f.m.o.Term.DarkBG {
		t.Fatalf("dark scheme: theme %q", f.m.th.Name)
	}
	f.m.cfg.themeName = "dark-daltonized"
	f.m.showTheme(mustTheme(t, f, "dark-daltonized"))
	f.send(uv.LightColorSchemeEvent{})
	if f.m.th.Name != "dark-daltonized" {
		t.Fatalf("a chosen theme changed: %q", f.m.th.Name)
	}
}

func mustTheme(t *testing.T, f *fixture, name string) *theme.Theme {
	t.Helper()
	th, err := f.m.resolveTheme(name)
	if err != nil || th == nil {
		t.Fatalf("theme %s: %v", name, err)
	}
	return th
}

// Claude Code never uses synchronized output under tmux; the setting
// still decides when it is set.
func TestSyncOutputOffUnderTmux(t *testing.T) {
	f := newFixtureWith(t, fixtureOpts{})
	env := map[string]string{"TMUX": "/tmp/tmux-1000/default,1,0"}
	lookupEnv = func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	t.Cleanup(func() { lookupEnv = os.LookupEnv })
	if f.m.syncOutputAllowed() {
		t.Fatal("on under tmux")
	}
	f.m.prefs = f.m.prefs.With(prefs.SynchronizedOutput, true)
	if !f.m.syncOutputAllowed() {
		t.Fatal("the setting must win")
	}
	delete(env, "TMUX")
	f.m.prefs = f.m.prefs.With(prefs.SynchronizedOutput, nil)
	if !f.m.syncOutputAllowed() {
		t.Fatal("on outside tmux")
	}
}

// A fresh session shows `← for agents` for ten seconds, with or
// without other sessions.
func TestFooterForAgentsInAFreshSession(t *testing.T) {
	agentsHintFor = 10 * time.Second
	t.Cleanup(func() { agentsHintFor = 0 })
	f := newFixture(t, daemonlink.RoleApprover)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	if l := lastLine(f.screen()); !strings.HasSuffix(l, "· ← for agents") {
		t.Fatalf("footer %q", l)
	}
	f.advance(11 * time.Second)
	if l := lastLine(f.screen()); strings.Contains(l, "for agents") {
		t.Fatalf("footer after ten seconds %q", l)
	}
}

// An answered question reads as in Claude Code 2.1.339.
func TestAnsweredQuestionRow(t *testing.T) {
	f := afkFixture(t)
	twoQuestions(f, "int-1", true)
	f.emit(f.ev("interaction.answered", map[string]any{"interaction_id": "int-1", "kind": "question", "state": "ANSWERED",
		"answered_by": f.link.ClientID(), "answer": map[string]any{"answers": map[string]any{"Which colour do you prefer?": "Blue"},
			"annotations": map[string]any{"Which size do you prefer?": map[string]any{"unanswered": "skipped"}}}}))
	r := f.ev("message.created", map[string]any{"item_id": "res-1", "turn_id": "turn-1", "type": state.ItemToolResult})
	r.Item = item("res-1", "turn-1", state.ItemToolResult, 22, map[string]any{"call_id": "cq-int-1",
		"output": map[string]any{"output": `Your questions have been answered: "Which colour do you prefer?"="Blue". You can now continue with these answers in mind.`, "is_error": false}})
	f.emit(r)
	s := f.screen()
	if !strings.Contains(s, "● Answered sxh's questions:\n  ⎿ \u00a0· Which colour do you prefer? → Blue\n") ||
		strings.Contains(s, "Which size") || strings.Contains(s, "Question(") {
		t.Fatalf("answered row:\n%s", s)
	}
}

// An answer of pasted lines keeps them, each under the first (Claude
// Code 2.1.349, live: captures cc-2.1.351/tui/question-paste-lines).
func TestAnsweredQuestionRowLines(t *testing.T) {
	f := afkFixture(t)
	twoQuestions(f, "int-1", true)
	f.emit(f.ev("interaction.answered", map[string]any{"interaction_id": "int-1", "kind": "question", "state": "ANSWERED",
		"answered_by": f.link.ClientID(), "answer": map[string]any{"answers": map[string]any{"Which colour do you prefer?": map[string]any{"other": "first line\nsecond line"}}}}))
	r := f.ev("message.created", map[string]any{"item_id": "res-1", "turn_id": "turn-1", "type": state.ItemToolResult})
	r.Item = item("res-1", "turn-1", state.ItemToolResult, 22, map[string]any{"call_id": "cq-int-1",
		"output": map[string]any{"output": "answered", "is_error": false}})
	f.emit(r)
	if s := f.screen(); !strings.Contains(s, "  ⎿ \u00a0· Which colour do you prefer? → first line\n     second line\n") {
		t.Fatalf("answered row:\n%s", s)
	}
}

// Claude Code's Alt+O (Chat meta+o chat:fastMode) shows the /fast panel;
// without fast mode the key is not taken.
func TestAltOTogglesFastPanel(t *testing.T) {
	f := newTUI4Fixture(t, scriptFast, "fast_mode")
	f.key("alt+o")
	if v := f.screen(); !strings.Contains(v, "High-speed mode for") {
		t.Fatalf("alt+o did not show the fast panel:\n%s", v)
	}
	f.key("esc")
	if v := f.screen(); strings.Contains(v, "High-speed mode for") {
		t.Fatalf("esc left the panel up:\n%s", v)
	}
	if n := len(f.link.CallsTo("session.fast_mode")); n != 0 {
		t.Fatalf("session.fast_mode called %d times", n)
	}

	g := newTUI4Fixture(t, nil)
	g.key("alt+o")
	if v := g.screen(); strings.Contains(v, "High-speed mode for") {
		t.Fatalf("fast panel without fast mode:\n%s", v)
	}
}

// Claude Code's status line keys sxh has the data for: vim.mode, the
// pull request of the footer badge, the worktree of a -w session; the
// command runs again when the vim mode or the terminal size changes.
func TestStatuslineVimPRAndWorktree(t *testing.T) {
	f := slFixture("echo ready")(t)
	f.mustContain("ready")
	f.m.comp.SetVim(true, nil)
	f.m.o.Worktree = &WorktreeInfo{Name: "feat", Path: "/home/dev/src/calc/.wt/feat", Branch: "wt/feat", OriginalCwd: "/home/dev/src/calc", OriginalBranch: "main"}
	footLinks(f.m).prKnown = true
	footLinks(f.m).pr = prStatusMsg{number: 7, url: "https://github.com/o/r/pull/7", state: "OPEN", rv: "CHANGES_REQUESTED", ok: true}
	in := f.m.statuslineInput()
	raw, _ := json.Marshal(in)
	for _, k := range []string{`"vim":{"mode":"INSERT"}`,
		`"pr":{"number":7,"url":"https://github.com/o/r/pull/7","review_state":"changes_requested"}`,
		`"worktree":{"name":"feat","path":"/home/dev/src/calc/.wt/feat","branch":"wt/feat","original_cwd":"/home/dev/src/calc","original_branch":"main"}`} {
		if !strings.Contains(string(raw), k) {
			t.Errorf("input lacks %s: %s", k, raw)
		}
	}
	footLinks(f.m).pr.draft = true
	if pr := f.m.statuslineInput().PR; pr == nil || pr.ReviewState != "draft" {
		t.Errorf("draft pr: %+v", pr)
	}

	gen := f.m.cfg.sl.gen
	f.key("esc") // vim NORMAL
	if f.m.comp.VimModeName() != "NORMAL" || f.m.cfg.sl.gen == gen {
		t.Fatalf("vim mode %q, gen %d (was %d): no new run", f.m.comp.VimModeName(), f.m.cfg.sl.gen, gen)
	}
	if v := f.m.statuslineInput().Vim; v == nil || v.Mode != "NORMAL" {
		t.Fatalf("vim: %+v", v)
	}
	gen = f.m.cfg.sl.gen
	f.send(tea.WindowSizeMsg{Width: 100, Height: 30})
	if f.m.cfg.sl.gen == gen {
		t.Fatal("a resize did not schedule a run")
	}
}

// statusLine.hideVimModeIndicator hides `-- INSERT --` on the rule.
func TestStatuslineHidesVimIndicator(t *testing.T) {
	cfg, _ := json.Marshal(map[string]any{"statusLine": map[string]any{"type": "command", "command": "echo ready", "hideVimModeIndicator": true}})
	f := cfgFixture(t, map[string]string{"settings.json": string(cfg)}, scriptModels, "model_switch")
	f.mustContain("ready")
	f.m.comp.SetVim(true, nil)
	if strings.Contains(f.screen(), "-- INSERT --") {
		t.Fatalf("indicator shown:\n%s", f.screen())
	}
	g := slFixture("echo ready")(t)
	g.mustContain("ready")
	g.m.comp.SetVim(true, nil)
	if !strings.Contains(g.screen(), "-- INSERT --") {
		t.Fatalf("indicator missing:\n%s", g.screen())
	}
}

func TestParseRemote(t *testing.T) {
	for u, want := range map[string]string{
		"https://github.com/anthropics/claude-code.git": "github.com anthropics claude-code",
		"git@github.com:owner/name.git":                 "github.com owner name",
		"ssh://git@gitlab.example:2222/grp/sub/proj":    "gitlab.example grp/sub proj",
		"https://user:tok@host.io/o/r/":                 "host.io o r",
		"":                                              "",
		"/srv/git/local.git":                            "",
	} {
		got := ""
		if r := parseRemote(u); r != nil {
			got = r.Host + " " + r.Owner + " " + r.Name
		}
		if got != want {
			t.Errorf("%q: %q, want %q", u, got, want)
		}
	}
}

// The workspace object's git_worktree and repo come from git.
func TestGitIdentity(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	run("commit", "-q", "--allow-empty", "-m", "x")
	run("remote", "add", "origin", "git@github.com:o/r.git")
	wt := filepath.Join(t.TempDir(), "side")
	run("worktree", "add", "-q", "-b", "side", wt)
	if name, repo := gitIdentity(context.Background(), dir); name != "" || repo == nil || repo.Name != "r" {
		t.Errorf("main checkout: %q %+v", name, repo)
	}
	if name, repo := gitIdentity(context.Background(), wt); name != "side" || repo == nil || repo.Owner != "o" {
		t.Errorf("linked worktree: %q %+v", name, repo)
	}
}

// Claude Code's image attachments in the question dialog's "Type
// something else" field: Ctrl+V pastes a chip below the text, Down
// selects the chips (Attachments context: ←/→, Backspace, Esc), and the
// answer carries the images, uploaded first (feature question_images).
func TestQuestionOtherImages(t *testing.T) {
	old := readClipboardImage
	defer func() { readClipboardImage = old }()
	readClipboardImage = func(context.Context) ([]byte, error) { return tinyPNG, nil }
	f := newFixture(t, daemonlink.RoleApprover)
	withCaps(f, append(tui3Features, "image_input", "question_images")...)
	uploads := 0
	f.link.CallFn = func(method string, params, result any) error {
		if method == "input.image.upload" && result != nil {
			uploads++
			b, _ := json.Marshal(map[string]any{"image_id": "img_" + string(rune('0'+uploads))})
			return json.Unmarshal(b, result)
		}
		return nil
	}
	questionRequested(f, "int-q", "ses-1")
	f.key("3")
	f.typeText("look")
	f.key("ctrl+v")
	f.key("ctrl+v")
	s := f.screen()
	if !strings.Contains(s, "[Image #1] [Image #2] (↓ to select)") {
		t.Fatalf("chips row:\n%s", s)
	}
	f.key("down")
	if s := f.screen(); !strings.Contains(s, "[Image #1] [Image #2] → to next · ← to prev · backspace to remove") {
		t.Fatalf("selected chips:\n%s", s)
	}
	f.key("right")
	f.key("backspace") // removes Image #2
	if s := f.screen(); strings.Contains(s, "[Image #2]") || !strings.Contains(s, "[Image #1] backspace to remove · esc to cancel") {
		t.Fatalf("after remove:\n%s", s)
	}
	f.key("esc") // back to the text, the dialog stays
	if s := f.screen(); !strings.Contains(s, "[Image #1] (↓ to select)") {
		t.Fatalf("after esc:\n%s", s)
	}
	f.key("enter")
	p := rpcParams(t, f, "interaction.answer", 0)
	b, _ := json.Marshal(p["answer"])
	if uploads != 1 || !strings.Contains(string(b), `"images":[{"image_id":"img_1","type":"image"}]`) ||
		!strings.Contains(string(b), `{"other":"look"}`) {
		t.Fatalf("uploads %d, answer = %s", uploads, b)
	}
}

// COMP-06: Ctrl+R is Claude Code 2.1.339's history picker, pre-filled
// with the draft; Enter puts the prompt in the composer without
// submitting it, Esc and Ctrl+C leave the draft alone.
func TestCtrlRHistoryPicker(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	h := f.m.comp.History()
	for i, p := range []string{"run the unit tests", "fix the flaky test in calc_test.py", "write the README"} {
		_ = h.Append(composer.HistoryEntry{TS: fixedNow.Add(time.Duration(i-10) * time.Minute), Workspace: "/elsewhere", SessionID: "ses-9", Text: p})
	}
	f.typeText("flaky")
	f.key("ctrl+r")
	f.mustContain("Search prompts · everywhere", "❯ 9m ago   fix the flaky test in calc_test.py", "⌕ flaky", "enter to use · esc to cancel")
	f.key("esc")
	if f.m.dlg.Get("history-search") != nil || f.m.comp.Value() != "flaky" {
		t.Fatalf("esc: draft %q", f.m.comp.Value())
	}
	f.key("ctrl+r")
	f.key("ctrl+u")
	f.key("up")
	f.key("ctrl+s") // session: none of these prompts
	f.mustContain("Search prompts · session", "No prompts yet", "ctrl+s to change scope · esc to cancel")
	f.key("ctrl+s")
	f.key("ctrl+s")
	f.key("up")
	f.key("enter")
	if f.m.dlg.Get("history-search") != nil || f.m.comp.Value() != "fix the flaky test in calc_test.py" {
		t.Fatalf("enter: draft %q", f.m.comp.Value())
	}
	f.key("ctrl+r")
	f.key("ctrl+c")
	if f.m.dlg.Get("history-search") != nil || f.m.comp.Value() != "fix the flaky test in calc_test.py" {
		t.Fatalf("ctrl+c: draft %q", f.m.comp.Value())
	}
}

// CMD-53: /plugin completes its verbs, then the installed plugins a
// verb applies to (disable: those on, with their version), as Claude
// Code 2.1.339's getPluginArgumentCompletions.
func TestPluginArgumentCompletions(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	feature[pluginNames](f.m, "pluginnames").plugins = []plugdlg.Plugin{
		{Contents: plugdlg.Contents{Name: "lint", Version: "1.2.0"}, Status: "enabled"},
		{Contents: plugdlg.Contents{Name: "format"}, Status: "disabled"},
	}
	if got := plugComplete(f.m, "disable "); len(got) != 1 || got[0] != (commands.Completion{Value: "lint", Description: "v1.2.0", Final: true}) {
		t.Fatalf("plugin disable: %+v", got)
	}
	if got := plugComplete(f.m, "able"); len(got) != 2 || got[0].Value != "enable" {
		t.Fatalf("plugin verbs: %+v", got)
	}
}

// plugComplete runs /plugin's provider on the text after "/plugin ".
func plugComplete(m *Model, s string) []commands.Completion {
	w := strings.Split(s, " ")
	return pluginCompletions(host{m}, w[:len(w)-1], w[len(w)-1])
}

// The Ctrl+R picker asks for every mouse motion while it is open and its
// preview follows the row under the mouse (Claude Code's onItemHover);
// the focus stays, and a key that moves the focus drops the hover.
func TestCtrlRPickerHoverPreview(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.m.o.Term.Mouse, f.m.o.Term.MouseClicks = true, true
	f.m.dirty() // options set outside Update
	h := f.m.comp.History()
	for i, p := range []string{"alpha prompt one", "bravo prompt two"} {
		_ = h.Append(composer.HistoryEntry{TS: fixedNow.Add(time.Duration(i-10) * time.Minute), Workspace: "/elsewhere", SessionID: "ses-9", Text: p})
	}
	if f.m.View().MouseMode != tea.MouseModeCellMotion {
		t.Fatal("all-motion before the picker")
	}
	f.key("ctrl+r")
	if f.m.View().MouseMode != tea.MouseModeAllMotion {
		t.Fatal("the picker does not ask for every motion")
	}
	f.screen()
	scr := f.screen()
	y := -1
	for i, l := range strings.Split(scr, "\n") {
		if strings.Contains(l, "alpha prompt one") && !strings.Contains(l, "│") {
			y = i
		}
	}
	if y < 0 {
		t.Fatalf("no alpha row:\n%s", scr)
	}
	previewHas := func(s string) bool {
		for _, l := range strings.Split(f.screen(), "\n") {
			if strings.Contains(l, "│") && strings.Contains(l, s) {
				return true
			}
		}
		return false
	}
	if !previewHas("bravo prompt two") {
		t.Fatalf("preview is not the focused prompt:\n%s", f.screen())
	}
	f.send(tea.MouseMotionMsg{X: 6, Y: y})
	if !previewHas("alpha prompt one") || !strings.Contains(f.screen(), "❯") {
		t.Fatalf("hover did not move the preview:\n%s", f.screen())
	}
	f.key("down") // the focus moves (stays on the newest): the hover is gone
	if !previewHas("bravo prompt two") {
		t.Fatalf("hover kept after a key:\n%s", f.screen())
	}
	f.key("esc")
	if f.m.View().MouseMode != tea.MouseModeCellMotion {
		t.Fatal("all-motion after the picker closed")
	}
}

// CMD-53: /plugin install and /plugin marketplace complete as Claude
// Code's getPluginArgumentCompletions: the marketplaces' plugins not
// installed (by id, nothing for a path), the marketplace verbs, then the
// marketplaces with their source.
func TestPluginMarketplaceCompletions(t *testing.T) {
	f := newTUI4Fixture(t, scriptPlugins, "plugins", "plugin_marketplaces")
	if got := plugComplete(f.m, "i"); len(got) != 4 || got[0].Value != "install" {
		t.Fatalf("plugin verbs: %+v", got)
	}
	feature[pluginNames](f.m, "pluginnames").markets = []plugdlg.Marketplace{{
		Name: "team", SourceLabel: "acme/plugins",
		Plugins: []plugdlg.Offer{{ID: "zeta@team", Description: "Zeta tools"}, {ID: "lint@team", Installed: true}, {ID: "alpha@team"}},
	}}
	if got := plugComplete(f.m, "install "); len(got) != 2 || got[0].Value != "alpha@team" || got[1] != (commands.Completion{Value: "zeta@team", Description: "Zeta tools", Final: true}) {
		t.Fatalf("plugin install: %+v", got)
	}
	if got := plugComplete(f.m, "install ./x"); got != nil {
		t.Fatalf("plugin install path: %+v", got)
	}
	if got := plugComplete(f.m, "marketplace r"); len(got) != 1 || got[0].Value != "remove" {
		t.Fatalf("marketplace verbs: %+v", got)
	}
	if got := plugComplete(f.m, "marketplace update "); len(got) != 1 || got[0] != (commands.Completion{Value: "team", Description: "acme/plugins", Final: true}) {
		t.Fatalf("marketplace names: %+v", got)
	}
}

// A question closed with Esc reads as in Claude Code 2.1.358 (live,
// OWN-122): the questions with their options, no `Question(…)` row and
// no interrupted row.
func TestDeclinedQuestionRow(t *testing.T) {
	f := afkFixture(t)
	twoQuestions(f, "int-1", true)
	f.emit(f.ev("interaction.cancelled", map[string]any{"interaction_id": "int-1", "kind": "question", "state": "CANCELLED", "cancelled_by": f.link.ClientID()}))
	r := f.ev("message.created", map[string]any{"item_id": "res-1", "turn_id": "turn-1", "type": state.ItemToolResult})
	r.Item = item("res-1", "turn-1", state.ItemToolResult, 22, map[string]any{"call_id": "cq-int-1",
		"output": map[string]any{"output": "The user declined to answer.", "is_error": true}})
	f.emit(r)
	s := f.screen()
	if !strings.Contains(s, "● Declined to answer sxh's questions:\n  ⎿ \u00a0· Which colour do you prefer? (") ||
		!strings.Contains(s, "     · Which size do you prefer? (") || strings.Contains(s, "Question(") || strings.Contains(s, "Interrupted") {
		t.Fatalf("declined row:\n%s", s)
	}
}
