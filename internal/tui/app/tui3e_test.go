package app

import (
	"os"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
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
	want := "# ─── Claude's last response (for reference; removed on save) ───\n" +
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
	if !strings.Contains(s, "● Answered sxh's questions:\n  ⎿  · Which colour do you prefer? → Blue\n") ||
		strings.Contains(s, "Which size") || strings.Contains(s, "Question(") {
		t.Fatalf("answered row:\n%s", s)
	}
}
