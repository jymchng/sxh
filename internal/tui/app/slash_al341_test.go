package app

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs/btw"
)

// Slash commands a–l as Claude Code 2.1.341 (CMD-84 to CMD-90), checked
// live side by side (docs/cc-parity/captures/cc-2.1.341/slash-a-l/).

// claudeACFixture reports a Claude 1M model whose auto window Claude
// Code tunes to 400k.
func claudeACFixture(t *testing.T) *fixture {
	t.Helper()
	return cfgFixture(t, nil, withRecords(func(l *daemonlink.FakeLink) {
		l.Handle("session.context", func(any) (any, error) {
			return map[string]any{"model": "claude-opus-5-5", "context_window": 1000000, "context_window_source": "model",
				"auto_compact": true, "auto_compact_auto_window": 400000}, nil
		})
	}), append([]string{"context_accounting"}, recFeatures...)...)
}

// CMD-84: the model's display name and the tuned window "auto" stands for.
func TestAutocompactClaudeAutoWindow(t *testing.T) {
	if got := headerModelName(nil, "anthropic", "claude-opus-5-5"); got != "Opus 5.5" {
		t.Fatalf("display name %q", got)
	}
	// The fixture's session runs gpt-6-luna; the context reports the
	// tuned window.
	f := claudeACFixture(t)
	f.command("/autocompact")
	f.mustContain("Current setting for gpt-6-luna: auto (400k tokens)", "Window: auto (400k tokens)")
	f.key("esc")
	wantRecord(t, f, "autocompact", "", "Auto-compact window for gpt-6-luna unchanged: auto (400k tokens)", "", false)
	f.command("/autocompact reset")
	wantRecord(t, f, "autocompact", "reset", "Auto-compact window for gpt-6-luna set to auto (400k tokens)", "", false)
}

// CMD-89: the chosen level, the ▲ and Ultracode are bold.
func TestEffortSliderBold(t *testing.T) {
	f := modelFixture(t)
	f.command("/effort")
	lines, _ := f.m.Render(f.m.w, f.m.h)
	raw := strings.Join(lines, "\n")
	if !strings.Contains(raw, "\x1b[1m▲") && !strings.Contains(raw, "1m▲") {
		t.Fatalf("▲ not bold: %q", raw)
	}
}

// CMD-85: where a /fork edits decides the chip and the briefing: no
// repository, the main checkout (own worktree, briefed), a linked
// worktree or isolation off (this checkout, chip).
func TestForkEditsIn(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	plain := t.TempDir()
	if got := forkEditsIn(plain, false); got != forkNoRepo {
		t.Fatalf("plain dir: %d", got)
	}
	repo := t.TempDir()
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git(repo, "init", "-q")
	git(repo, "commit", "-q", "--allow-empty", "-m", "x")
	if got := forkEditsIn(repo, false); got != forkOwnWorktree {
		t.Fatalf("main checkout: %d", got)
	}
	if got := forkEditsIn(repo, true); got != forkThisTree {
		t.Fatalf("isolation off: %d", got)
	}
	wt := filepath.Join(t.TempDir(), "wt")
	git(repo, "worktree", "add", "-q", wt)
	if got := forkEditsIn(wt, false); got != forkThisTree {
		t.Fatalf("linked worktree: %d", got)
	}
	if !strings.Contains(forkOwnWorktreeBriefing(repo), "create a new worktree of your own with EnterWorktree") {
		t.Fatal("briefing text")
	}
}

// CMD-91: `← for agents` shows for 10 s from the start and again for
// 10 s each time the agents view hands the screen back (Claude Code
// 2.1.341 live: shown 0.8 s after Esc, gone 11.5 s after it).
func TestAgentsHintBackFromHub(t *testing.T) {
	agentsHintFor = 10 * time.Second
	t.Cleanup(func() { agentsHintFor = 0 })
	f := tui5Fixture(t)
	f.route(router{"session.overview": okv(map[string]any{"sessions": []any{}})})
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.has("← for agents")
	f.advance(agentsHintFor + time.Second)
	f.lacks("← for agents")
	f.key("left")
	f.hub()
	f.advance(15 * time.Second) // long past the first 10 s
	f.key("esc")
	if f.m.hub() != nil {
		t.Fatal("esc did not leave the hub")
	}
	f.has("← for agents")
	f.advance(agentsHintFor - time.Second)
	f.has("← for agents")
	f.advance(2 * time.Second)
	f.lacks("← for agents")
}

// OWN-129: in a session that runs in the background the agents hint
// stands right after the mode, before `esc to interrupt`, and `? for
// shortcuts` is not shown beside it (Claude Code 2.1.358, live, captures
// cc-2.1.358/session-marks: `⏸ manual mode on · ← for agents` after the
// agents view handed the screen back and after `claude attach`, where a
// session started in the terminal reads `⏸ manual mode on · ? for
// shortcuts · ← for agents`).
func TestAgentsHintLeadsInABackgroundSession(t *testing.T) {
	agentsHintFor = 10 * time.Second
	t.Cleanup(func() { agentsHintFor = 0 })
	f := tui5Fixture(t)
	f.route(router{"session.overview": okv(map[string]any{"sessions": []any{}})})
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.has("? for shortcuts · ← for agents")
	f.key("left")
	f.hub()
	f.key("esc")
	f.has("  ← for agents")
	f.lacks("? for shortcuts")
	f.advance(agentsHintFor + time.Second)
	f.has("? for shortcuts")
	f.lacks("← for agents")
	// A session started in the background (`sxh attach`, a task of the
	// agents view) from its first frame.
	g := tui5Fixture(t)
	g.emit(g.ev("session.config_changed", map[string]any{"changed": map[string]any{"background": "true"}, "by": "test"}))
	g.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	g.has("  ← for agents")
	g.lacks("? for shortcuts")
	// During a turn: before `esc to interrupt` (`⏸ manual mode on · ←
	// for agents · esc to interrupt`), after it in a session started in
	// the terminal.
	g.typeText("work")
	g.key("enter")
	g.has("← for agents · esc to interrupt")
	h := tui5Fixture(t)
	h.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	h.typeText("work")
	h.key("enter")
	h.has("esc to interrupt · ← for agents")
}

// CMD-92: the /btw pane ends its footer with `← for agents`, never
// expiring, once the agents view opened in this client (Claude Code
// 2.1.341: the background service holds the session), and ← there
// leads to the agents view.
func TestBtwAgentsHint(t *testing.T) {
	f := hubFixture(t)
	open := func() *btw.Panel {
		p := btw.New("", "q", false)
		p.Finish("short", "m", "")
		f.m.dlg.Push(p)
		f.advance(0)
		return p
	}
	f.advance(time.Minute)
	p := open()
	if !strings.HasSuffix(strings.TrimSpace(f.screen()), "c to copy · esc to close") || p.LeftAgents {
		t.Fatalf("before the agents view:\n%s", f.screen())
	}
	f.key("left") // nothing before the background service holds the session
	if f.m.hub() != nil || f.m.dlg.Get(btw.ID) == nil {
		t.Fatal("← in the pane acted before the agents view opened")
	}
	f.key("esc")
	f.key("left")
	f.hub()
	f.key("esc")
	f.advance(time.Minute)
	open()
	f.has("c to copy · esc to close · ← 1 agent")
	// One ←: the pane closes and the agents view opens.
	f.key("left")
	f.hub()
	if f.m.dlg.Get(btw.ID) != nil {
		t.Fatal("the pane is still open")
	}
}

// HUB-01: the ← gesture of Claude Code 2.1.341. One solo ← on an empty
// prompt opens the agents view; a ← that came in one read with another
// key (just before or just after it) does nothing (2.1.337 Qx:
// soloKeypress; live 2.1.341: `send-keys Left Left` in one write opens
// nothing); a second solo ← right after returning opens it again (no
// absorb, no `Ambiguous ←` in 2.1.341).
func TestLeftSoloGesture(t *testing.T) {
	soloGap = 8 * time.Millisecond
	clock := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	soloNow = func() time.Time { return clock }
	t.Cleanup(func() { soloGap, soloNow = 0, time.Now })
	f := hubFixture(t)
	step := func(d time.Duration) { clock = clock.Add(d) }

	step(time.Second)
	f.key("left")
	f.hub()
	f.key("esc")
	step(300 * time.Millisecond) // 2.1.341 absorbs nothing
	f.key("left")
	f.hub()
	f.key("esc")

	// Two ← in one read: neither opens it.
	step(time.Second)
	_, held := f.m.Update(keyMsg("left"))
	step(time.Millisecond)
	f.key("left")
	f.run(held, 0)
	if f.m.hub() != nil {
		t.Fatal("a burst of ← opened the agents view")
	}
	// Another key just before the ←, in the same read.
	step(time.Second)
	f.key("right")
	step(time.Millisecond)
	f.key("left")
	if f.m.hub() != nil {
		t.Fatal("a ← after another key of its read opened the agents view")
	}
	// Alone again: it opens.
	step(time.Second)
	f.key("left")
	f.hub()

	// `!` alone (shell mode, nothing typed) counts as empty.
	g := footerFixture(t)
	g.route(router{"session.overview": okv(map[string]any{"sessions": []any{}})})
	g.typeText("!")
	if !g.m.comp.ShellMode() || g.m.comp.Value() != "" {
		t.Fatalf("not an empty shell prompt: %q", g.m.comp.Value())
	}
	step(time.Second)
	g.key("left")
	g.hub()
}
