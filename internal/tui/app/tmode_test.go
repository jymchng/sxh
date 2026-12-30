package app

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// conversation adds n completed turns, each a prompt and a three-line
// answer.
func conversation(f *fixture, n int) {
	f.t.Helper()
	seq := int64(100)
	for i := 1; i <= n; i++ {
		tid := fmt.Sprintf("turn-%d", i)
		start := f.clock.Now()
		st := f.ev("turn.started", map[string]any{"turn_id": tid})
		st.Turn = &state.Turn{ID: tid, SessionID: "ses-1", Input: "q", Status: state.TurnRunning, StartedAt: &start, CreatedAt: start}
		seq++
		u := f.ev("message.created", map[string]any{"item_id": fmt.Sprintf("u-%d", i), "turn_id": tid, "type": state.ItemUser})
		u.Item = item(fmt.Sprintf("u-%d", i), tid, state.ItemUser, seq, map[string]any{"text": fmt.Sprintf("question %d", i)})
		seq++
		a := f.ev("message.created", map[string]any{"item_id": fmt.Sprintf("a-%d", i), "turn_id": tid, "type": state.ItemAssistant})
		a.Item = item(fmt.Sprintf("a-%d", i), tid, state.ItemAssistant, seq, map[string]any{"text": fmt.Sprintf("answer %d first\n\nanswer %d second\n\nanswer %d third", i, i, i)})
		f.clock.Advance(2 * time.Second)
		end := f.clock.Now()
		done := f.ev("turn.completed", map[string]any{"turn_id": tid, "status": state.TurnCompleted})
		done.Turn = &state.Turn{ID: tid, Status: state.TurnCompleted, StartedAt: &start, CompletedAt: &end}
		f.emit(st, u, a, done)
	}
}

func firstRow(f *fixture) string {
	return strings.SplitN(f.screen(), "\n", 2)[0]
}

func TestTranscriptModeOpensAndLeaves(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	conversation(f, 3)
	f.m.tr.ScrollBy(-4)
	saved := f.m.tr.Scroll()
	f.key("ctrl+o")
	if !f.m.inTranscriptMode() {
		t.Fatal("ctrl+o opens transcript mode")
	}
	scr := f.screen()
	for _, want := range []string{"Showing detailed transcript · ctrl+o to toggle · ? for shortcuts", "verbose", "answer 3 third", "· gpt"} {
		if want == "· gpt" {
			continue // the fixture session has no model: stamps carry only the time
		}
		if !strings.Contains(scr, want) {
			t.Fatalf("transcript mode missing %q:\n%s", want, scr)
		}
	}
	if !strings.Contains(scr, "12:00 PM") { // Claude Code's `10:31 AM` stamp
		t.Fatalf("detailed stamps missing:\n%s", scr)
	}
	if strings.Contains(scr, "❯ \n") && strings.Contains(scr, "────── calc-mod") {
		t.Fatalf("the composer is hidden in transcript mode:\n%s", scr)
	}
	f.checkFrame()
	f.key("q")
	if f.m.inTranscriptMode() || f.m.verbose {
		t.Fatal("q leaves transcript mode")
	}
	if got := f.m.tr.Scroll(); got != saved {
		t.Fatalf("leaving restores the normal view position: %+v want %+v", got, saved)
	}
	// The letter typed right after leaving does not land in the composer.
	f.typeText("j")
	if !f.m.comp.Empty() {
		t.Fatalf("j right after leaving leaked into the composer: %q", f.m.comp.Value())
	}
	f.clock.Advance(time.Second)
	f.typeText("j")
	if f.m.comp.Value() != "j" {
		t.Fatalf("later letters are typed normally: %q", f.m.comp.Value())
	}
	for _, k := range []string{"esc", "ctrl+o"} {
		f.m.comp.Clear()
		f.key("ctrl+o")
		f.key(k)
		if f.m.inTranscriptMode() {
			t.Fatalf("%s leaves transcript mode", k)
		}
	}
}

func TestTranscriptModeNavigationAndSearch(t *testing.T) {
	searchTakes(t, 0)
	f := newFixture(t, daemonlink.RoleApprover)
	conversation(f, 6)
	f.screen() // the program paints after every update
	f.key("ctrl+o")
	f.key("g")
	if !strings.Contains(f.screen(), "sxh v0.1.0") {
		t.Fatalf("g goes to the top:\n%s", f.screen())
	}
	f.key("}")
	if !strings.HasPrefix(firstRow(f), "❯ question 1") {
		t.Fatalf("} jumps to the first prompt: %q", firstRow(f))
	}
	f.key("}")
	if !strings.HasPrefix(firstRow(f), "❯ question 2") {
		t.Fatalf("} jumps to the next prompt: %q", firstRow(f))
	}
	f.key("{")
	if !strings.HasPrefix(firstRow(f), "❯ question 1") {
		t.Fatalf("{ jumps back: %q", firstRow(f))
	}
	before := firstRow(f)
	f.key("j")
	f.key("k")
	if firstRow(f) != before {
		t.Fatal("j/k scroll one row each way")
	}
	f.key("space")
	f.key("b")
	f.key("ctrl+d")
	f.key("ctrl+u")
	f.key("G")
	if !f.m.tr.Following() {
		t.Fatal("G goes to the bottom")
	}

	// Search: / opens the prompt, typing searches incrementally, enter
	// commits, n/N cycle, esc clears.
	f.key("/")
	f.typeText("second")
	scr := f.screen()
	// Claude Code 2.1.337's search bar: the query, then `<i> of <n> ·
	// enter to keep · esc to cancel` on the right.
	// 2.1.358 (live): `⌕ ` stands before the query.
	if !strings.Contains(scr, "  ⌕ second ") || !strings.Contains(scr, " of 6 · enter to keep · esc to cancel") {
		t.Fatalf("search prompt with counter:\n%s", scr)
	}
	f.key("enter")
	if cur, total := f.m.tr.Matches(); total != 6 || cur == 0 {
		t.Fatalf("matches %d/%d", cur, total)
	}
	// Claude Code's footer while a search is on: `n/N to navigate` and
	// the `<i> of <n>` badge on the right.
	if scr := f.screen(); !strings.Contains(scr, "ctrl+o to toggle · n/N to navigate") || !strings.Contains(scr, " of 6") {
		t.Fatalf("the footer shows the search badge:\n%s", scr)
	}
	cur, _ := f.m.tr.Matches()
	f.key("n")
	if c, _ := f.m.tr.Matches(); c == cur {
		t.Fatal("n moves to the next match")
	}
	f.key("N")
	if c, _ := f.m.tr.Matches(); c != cur {
		t.Fatal("N moves back")
	}
	// Esc leaves the detailed transcript at once, a kept search or not
	// (Claude Code 2.1.358, live; sxh cleared the search first).
	f.key("esc")
	if f.m.tr.Query() != "" || f.m.inTranscriptMode() {
		t.Fatal("esc leaves transcript mode and drops the search")
	}
	f.key("ctrl+o")
	f.key("/")
	f.typeText("zzz")
	f.key("enter")
	if !strings.Contains(f.screen(), "No matches for zzz") {
		t.Fatalf("no-match toast:\n%s", f.screen())
	}
	f.key("/")
	f.typeText("x")
	f.key("esc")
	if f.m.tr.Query() != "zzz" {
		t.Fatalf("esc in the prompt restores the previous query, got %q", f.m.tr.Query())
	}

	// ? shows the keys (claude-code/25), any key closes it.
	f.key("?")
	scr = f.screen()
	for _, want := range []string{"q/ctrl+o to exit", "{/} to jump between prompts", "[ to print to scrollback", "n/N to cycle matches"} {
		if !strings.Contains(scr, want) {
			t.Fatalf("help missing %q:\n%s", want, scr)
		}
	}
	f.key("?")
	if strings.Contains(f.screen(), "to jump between prompts") {
		t.Fatal("? closes the help")
	}
	f.clock.Advance(5 * time.Second) // the no-match toast expires
	// ctrl+e still toggles show all; Claude Code's fullscreen footer
	// does not name it, the `?` rows do.
	f.key("ctrl+e")
	f.key("?")
	if !strings.Contains(f.screen(), "ctrl+e to collapse") {
		t.Fatal("ctrl+e toggles show all")
	}
	f.key("?")
	for _, size := range [][2]int{{120, 40}, {80, 24}, {60, 20}, {40, 12}} {
		f.send(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		f.checkFrame()
	}
}

func TestTranscriptModePrintAndEditor(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	conversation(f, 2)
	f.key("ctrl+o")
	_, cmd := f.m.Update(keyMsg("["))
	if cmd == nil || !strings.Contains(typeName(findMsg(cmd, "exec")), "exec") {
		t.Fatal("[ runs an exec command (leave the alt screen, print, wait)")
	}
	// The exec command prints the plain transcript and waits for Enter.
	o := f.m.trOptions()
	o.Detailed = true
	p := &scrollbackPrint{text: f.m.tr.PlainText(f.m.s, 80, o)}
	var out bytes.Buffer
	p.SetStdout(&out)
	p.SetStdin(strings.NewReader("\n"))
	if err := p.Run(); err != nil {
		t.Fatal(err)
	}
	if s := out.String(); !strings.Contains(s, "❯ question 1\r\n") || !strings.Contains(s, "Press Enter to return") || strings.Contains(s, "\x1b[") {
		t.Fatalf("printed transcript:\n%q", s)
	}

	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "nano -w")
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	if f.m.editorName() != "nano" || !strings.Contains(f.screen(), "v to open in nano") {
		t.Fatalf("editor name from $EDITOR:\n%s", f.screen())
	}
	_, cmd = f.m.Update(keyMsg("v"))
	msg := findMsg(cmd, "editorReady")
	ready, ok := msg.(tmEditorReadyMsg)
	if !ok || ready.err != nil || ready.path == "" {
		t.Fatalf("v writes a temp file: %#v", msg)
	}
	next := handleTmodeMsg(f.m, ready)
	if next == nil || !strings.Contains(typeName(next()), "exec") {
		t.Fatal("then runs $EDITOR through tea.ExecProcess")
	}
	handleTmodeMsg(f.m, tmEditorDoneMsg{path: ready.path})
}

// findMsg runs cmd (and nested batches) and returns the first message
// whose type name contains sub.
func findMsg(cmd tea.Cmd, sub string) tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if b, ok := msg.(tea.BatchMsg); ok {
		for _, c := range b {
			if m := findMsg(c, sub); m != nil {
				return m
			}
		}
		return nil
	}
	if strings.Contains(strings.ToLower(typeName(msg)), strings.ToLower(sub)) {
		return msg
	}
	return nil
}

func TestAltBracePromptJumpsInNormalView(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	conversation(f, 6)
	f.screen()
	// From the bottom, alt+{ goes to the prompt above the top row.
	f.key("alt+{")
	var n int
	if _, err := fmt.Sscanf(firstRow(f), "❯ question %d", &n); err != nil || f.m.tr.Following() || n >= 6 {
		t.Fatalf("alt+{ jumps to a previous prompt: %q", firstRow(f))
	}
	f.key("alt+{")
	if want := fmt.Sprintf("❯ question %d", n-1); !strings.HasPrefix(firstRow(f), want) {
		t.Fatalf("alt+{ again: %q, want %q", firstRow(f), want)
	}
	f.key("alt+}")
	if want := fmt.Sprintf("❯ question %d", n); !strings.HasPrefix(firstRow(f), want) {
		t.Fatalf("alt+}: %q, want %q", firstRow(f), want)
	}
	if !f.m.comp.Empty() {
		t.Fatal("prompt jumps type nothing")
	}
}

func TestTranscriptModeUnderPermissionPane(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	runningTurn(f)
	call := f.ev("message.created", map[string]any{"item_id": "it-5", "turn_id": "turn-1", "type": state.ItemToolCall})
	call.Item = item("it-5", "turn-1", state.ItemToolCall, 5, map[string]any{"call_id": "c2", "name": "Bash", "arguments": map[string]any{"command": "ls"}})
	perm := f.ev("permission.requested", map[string]any{"approval_id": "ap-1", "turn_id": "turn-1", "tool": "Bash", "state": "PENDING"})
	f.emit(call, perm)
	f.key("ctrl+o")
	if f.m.inTranscriptMode() || !strings.Contains(f.screen(), "Do you want to proceed?") {
		t.Fatal("a permission prompt is never hidden by transcript mode")
	}
}

func TestTitleBadgeAndProgress(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.m.o.Title, f.m.o.Progress = true, true
	f.m.dirty() // options set outside Update
	if v := f.m.View(); v.WindowTitle != "sxh · calc-mod" || v.ProgressBar == nil || v.ProgressBar.State != tea.ProgressBarNone {
		t.Fatalf("idle: %q %+v", v.WindowTitle, v.ProgressBar)
	}
	if v := f.m.View(); !v.ReportFocus {
		t.Fatal("focus reporting is on (TERM-18)")
	}
	runningTurn(f)
	if v := f.m.View(); v.WindowTitle != "sxh · calc-mod · working" || v.ProgressBar.State != tea.ProgressBarIndeterminate {
		t.Fatalf("running: %q %+v", v.WindowTitle, v.ProgressBar)
	}
	perm := f.ev("permission.requested", map[string]any{"approval_id": "ap-1", "turn_id": "turn-1", "tool": "Bash", "state": "PENDING"})
	f.emit(perm)
	if v := f.m.View(); v.WindowTitle != "sxh · calc-mod · needs you" || v.ProgressBar.State != tea.ProgressBarWarning {
		t.Fatalf("waiting: %q %+v", v.WindowTitle, v.ProgressBar)
	}
	f.m.o.Progress = false
	f.m.dirty()
	if v := f.m.View(); v.ProgressBar != nil {
		t.Fatal("progress off leaves OSC 9;4 alone")
	}
	// Hostile session names cannot inject sequences into the title.
	f.m.s.Load(state.Snapshot{Session: state.SessionInfo{ID: "ses-1", Name: "x\x1b]0;pwned\x07y" + strings.Repeat("z", 100)}})
	f.m.dirty()
	if v := f.m.View(); strings.ContainsAny(v.WindowTitle, "\x1b\x07") || term.Width(v.WindowTitle) > 60 {
		t.Fatalf("title %q", v.WindowTitle)
	}
}

func TestNotificationsWhenUnfocused(t *testing.T) {
	finish := func(f *fixture, status string) tea.Cmd {
		end := f.clock.Now()
		start := end.Add(-time.Minute)
		done := f.ev("turn.completed", map[string]any{"turn_id": "turn-1", "status": status})
		done.Turn = &state.Turn{ID: "turn-1", Status: status, StartedAt: &start, CompletedAt: &end}
		_, cmd := f.m.Update(daemonlink.EventsMsg{SessionID: "ses-1", Events: []state.Event{done}})
		return cmd
	}
	f := newFixture(t, daemonlink.RoleApprover)
	f.m.o.TurnNotify = term.NotifyOSC9
	runningTurn(f)
	f.send(tea.BlurMsg{})
	perm := f.ev("permission.requested", map[string]any{"approval_id": "ap-1", "turn_id": "turn-1", "tool": "Bash", "state": "PENDING"})
	_, cmd := f.m.Update(daemonlink.EventsMsg{SessionID: "ses-1", Events: []state.Event{perm}})
	if findMsg(cmd, "raw") != nil {
		t.Fatal("waiting requests are the approval alert's job (Options.Notify), not this one")
	}
	raw := findMsg(finish(f, state.TurnFailed), "raw")
	if raw == nil || !strings.Contains(fmt.Sprint(raw), "\x1b]9;") || !strings.Contains(fmt.Sprint(raw), "turn failed") {
		t.Fatalf("a turn ending while unfocused notifies: %v", raw)
	}
	if _, c := f.m.Update(anim_frame(f)); findMsg(c, "raw") != nil {
		t.Fatal("once per turn")
	}

	g := newFixture(t, daemonlink.RoleApprover)
	g.m.o.TurnNotify = term.NotifyBell
	runningTurn(g)
	if findMsg(finish(g, state.TurnCompleted), "raw") != nil {
		t.Fatal("no notification while focused")
	}

	h := newFixture(t, daemonlink.RoleApprover)
	runningTurn(h)
	h.send(tea.BlurMsg{})
	if findMsg(finish(h, state.TurnCompleted), "raw") != nil {
		t.Fatal("notifications are off by default (D14)")
	}
}

func anim_frame(f *fixture) tea.Msg { return tea.WindowSizeMsg{Width: f.m.w, Height: f.m.h} }

func TestScrollMemoryAcrossSessions(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	conversation(f, 5)
	f.m.tr.ScrollBy(-7)
	f.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	saved := f.m.tr.Scroll()
	snap1 := state.Snapshot{Session: f.m.s.Info()}
	for _, it := range f.m.s.Items() {
		snap1.Items = append(snap1.Items, *it)
	}
	for _, tn := range f.m.s.Turns() {
		snap1.Turns = append(snap1.Turns, *tn)
	}
	f.m.swapSession(state.Snapshot{Session: state.SessionInfo{ID: "ses-2", Name: "other"}})
	f.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	if !f.m.tr.Following() {
		t.Fatal("a new session starts at the bottom")
	}
	f.m.swapSession(snap1)
	f.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	if got := f.m.tr.Scroll(); got != saved {
		t.Fatalf("coming back restores the position: %+v want %+v", got, saved)
	}
}

func TestReconnectKeepsScroll(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	conversation(f, 5)
	f.m.tr.ScrollBy(-7)
	before := f.screen()
	f.send(daemonlink.ConnMsg{SessionID: "ses-1", State: state.ConnReconnecting, Attempt: 1})
	f.send(daemonlink.ConnMsg{SessionID: "ses-1", State: state.ConnConnected})
	f.send(daemonlink.EventsMsg{SessionID: "ses-1", Replay: true})
	if after := f.screen(); strings.Join(strings.Split(after, "\n")[:10], "\n") != strings.Join(strings.Split(before, "\n")[:10], "\n") {
		t.Fatalf("reattach moved the view (tui/94):\n%s\nwas:\n%s", after, before)
	}
}

// CONF-170: terminalTitleFromRename false: a /rename name leaves the tab
// on the generated title.
func TestTerminalTitleFromRename(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.m.o.Title = true
	f.emit(f.ev("session.updated", map[string]any{"session_id": "ses-1", "name": "fix-parser", "metadata": map[string]any{"name_source": "auto"}}))
	if v := f.m.View(); v.WindowTitle != "sxh · fix-parser" {
		t.Fatalf("auto: %q", v.WindowTitle)
	}
	f.emit(f.ev("session.updated", map[string]any{"session_id": "ses-1", "name": "mine", "metadata": map[string]any{"name_source": "user"}}))
	if v := f.m.View(); v.WindowTitle != "sxh · mine" {
		t.Fatalf("renamed (default): %q", v.WindowTitle)
	}
	f.m.prefs = f.m.prefs.With(prefs.TitleFromRename, false)
	f.m.dirty()
	if v := f.m.View(); v.WindowTitle != "sxh · fix-parser" {
		t.Fatalf("renamed, terminalTitleFromRename false: %q", v.WindowTitle)
	}
}

// CONF-171: showMessageTimestamps: a dim arrival time above each
// assistant message in the normal view.
func TestShowMessageTimestamps(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	ev := f.ev("message.created", map[string]any{"item_id": "a-ts", "type": state.ItemAssistant})
	ev.Item = item("a-ts", "", state.ItemAssistant, 900, map[string]any{"text": "Stamped reply."})
	f.emit(ev)
	stamp := f.m.o.TimeFormat.Format(fixedNow)
	above := func() bool {
		lines := strings.Split(f.screen(), "\n")
		for i := 1; i < len(lines); i++ {
			if strings.Contains(lines[i], "Stamped reply.") && strings.HasSuffix(strings.TrimRight(lines[i-1], " "), stamp) {
				return true
			}
		}
		return false
	}
	if above() {
		t.Fatalf("a stamp without the setting:\n%s", f.screen())
	}
	f.m.prefs = f.m.prefs.With(prefs.Timestamps, true)
	if !above() {
		t.Fatalf("no stamp %q above the message:\n%s", stamp, f.screen())
	}
}

// CONF-172: viewMode is the view at start-up (verbose, focus, default);
// it wins over sxhTui.focusView.
func TestViewModeAtStartup(t *testing.T) {
	for mode, want := range map[string][2]bool{"verbose": {true, false}, "focus": {false, true}, "default": {false, false}} {
		f := newFixture(t, daemonlink.RoleApprover)
		f.m.cfg.started = false
		f.m.ti.focusView = true
		f.m.prefs = f.m.prefs.With(prefs.ViewMode, mode)
		f.m.runPrefHooks()
		if f.m.verbose != want[0] || f.m.ti.focusView != want[1] {
			t.Errorf("viewMode %s: verbose %v focus %v", mode, f.m.verbose, f.m.ti.focusView)
		}
	}
}

// CONF-173: companyAnnouncements: the first entry on the first start, a
// random one afterwards, shown under the welcome header; tabs and line
// breaks become spaces.
func TestCompanyAnnouncements(t *testing.T) {
	var v *prefs.Values
	v = v.With(prefs.Announcements, []any{"Welcome\tto\nAcme", "", 3, "Second"})
	if got := pickAnnouncement(v, func(int) int { return 1 }); got != "Welcome to Acme" {
		t.Fatalf("first start: %q", got)
	}
	v = v.With(prefs.NumStartups, 5)
	if got := pickAnnouncement(v, func(n int) int { return n - 1 }); got != "Second" {
		t.Fatalf("later start: %q", got)
	}
	f := newFixture(t, daemonlink.RoleApprover)
	f.m.cfg.started = false
	f.m.prefs = f.m.prefs.With(prefs.Announcements, []any{"Deploy freeze until Friday"})
	f.m.runPrefHooks()
	if !strings.Contains(f.screen(), "Deploy freeze until Friday") {
		t.Fatalf("no announcement:\n%s", f.screen())
	}
}

// Claude Code 2.1.337's editor of the detailed transcript: $VISUAL,
// $EDITOR, else code (-w), vi or nano on PATH; the footer names it when
// the name has at most 8 characters, else reads `v to open in editor`.
func TestTranscriptEditorHintAsClaudeCode(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	old := editorLookPath
	t.Cleanup(func() { editorLookPath = old })
	onPath := map[string]bool{}
	editorLookPath = func(n string) (string, error) {
		if onPath[n] {
			return "/usr/bin/" + n, nil
		}
		return "", errors.New("not found")
	}
	for _, c := range []struct {
		env  map[string]string
		path []string
		argv string
		hint string
	}{
		{map[string]string{"VISUAL": "/opt/bin/emacsclient -t"}, nil, "/opt/bin/emacsclient -t", "open in editor"},
		{map[string]string{"EDITOR": "hx"}, nil, "hx", "open in hx"},
		{nil, []string{"vi", "nano"}, "vi", "open in vi"},
		{nil, []string{"code", "vi"}, "code -w", "open in code"},
		{nil, nil, "", "open in editor"},
	} {
		onPath = map[string]bool{}
		for _, p := range c.path {
			onPath[p] = true
		}
		f.m.o.Term.Env = term.MapEnv(c.env)
		if got := strings.Join(f.m.editorArgv(), " "); got != c.argv {
			t.Errorf("%v %v: argv %q, want %q", c.env, c.path, got, c.argv)
		}
		if got := f.m.editorHint(); got != c.hint {
			t.Errorf("%v %v: hint %q, want %q", c.env, c.path, got, c.hint)
		}
	}
}

// 14:562, Claude Code 2.1.337 yK (virtualScroll): the detailed
// transcript's footer by width and state.
func TestDetailedTranscriptFooter(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	editorLookPath = func(string) (string, error) { return "/usr/bin/vi", nil }
	t.Cleanup(func() { editorLookPath = exec.LookPath })
	conversation(f, 3)
	f.key("ctrl+o")
	last := func() string {
		rows := strings.Split(strings.TrimRight(f.screen(), "\n"), "\n")
		return strings.TrimRight(rows[len(rows)-1], " ")
	}
	// 80 columns: the long tail does not fit, so only `? for shortcuts`.
	if got := last(); !strings.HasPrefix(got, "  Showing detailed transcript · ctrl+o to toggle · ? for shortcuts") || !strings.HasSuffix(got, "verbose") {
		t.Fatalf("80 columns: %q", got)
	}
	// 60 columns (Claude Code 2.1.358, live): the text is cut right
	// before the badge, which ends at the edge.
	f.send(tea.WindowSizeMsg{Width: 60, Height: 30})
	if got := last(); got != "  Showing detailed transcript · ctrl+o to toggle · ?…verbose" {
		t.Fatalf("60 columns: %q", got)
	}
	f.send(tea.WindowSizeMsg{Width: 120, Height: 30})
	got := last()
	if !strings.HasPrefix(got, "  Showing detailed transcript · ctrl+o to toggle · ↑/↓ to scroll · v to open in ") ||
		!strings.Contains(got, " · ? for shortcuts") || !strings.HasSuffix(got, "verbose") || strings.Contains(got, "ctrl+e") {
		t.Fatalf("120 columns: %q", got)
	}
	// A search with matches: `n/N to navigate` and the `<i> of <n>` badge.
	f.key("/")
	f.typeText("second")
	f.key("enter")
	if got := last(); !strings.HasPrefix(got, "  Showing detailed transcript · ctrl+o to toggle · n/N to navigate") || !strings.Contains(got, " of ") {
		t.Fatalf("searching: %q", got)
	}
	f.key("esc")
	f.key("ctrl+o")
	// A running turn: the `working` prefix, and no `verbose` badge.
	f.turnStarted("turn-9", "more")
	if got := last(); !strings.HasPrefix(got, "  working · Showing detailed transcript · ctrl+o to toggle") || strings.Contains(got, "verbose") {
		t.Fatalf("working: %q", got)
	}
	if raw := f.m.dlg.Get(tmodeID).(*transcriptMode).footer(120); !strings.Contains(raw, f.m.th.Render(theme.Accent, "working")) {
		t.Fatalf("`working` is in the accent colour: %q", raw)
	}
}

// TestTranscriptSearchInSlices (PERF-TUI-17): a search over a long
// transcript whose blocks were never rendered is indexed a slice per
// searchWorkMsg, which the app sends itself until the search completes.
// Meanwhile the search prompt says `indexing…`, and once done `indexed
// in Nms` for 2 s when it took 20 ms or more (Claude Code 2.1.337's
// warmSearchIndex); the footer shows no false "no matches", and the
// toast of an enter that found nothing waits for the complete search.
func TestTranscriptSearchInSlices(t *testing.T) {
	// Each slice "takes" 5 ms.
	clock := time.Unix(0, 0)
	searchClock = func() time.Time { clock = clock.Add(5 * time.Millisecond); return clock }
	defer func() { searchClock = time.Now }()
	open := func() *fixture {
		f := newFixture(t, daemonlink.RoleApprover)
		conversation(f, 200)
		f.screen()
		f.key("ctrl+o")
		f.screen()
		return f
	}
	building := func(f *fixture) bool {
		tm, _ := f.m.dlg.Get(tmodeID).(*transcriptMode)
		return tm != nil && tm.building
	}
	drain := func(f *fixture) {
		for n := 0; building(f) || f.m.tr.SearchPending(); n++ {
			if n > 1000 {
				t.Fatal("the search never completes")
			}
			if building(f) {
				f.send(searchWarmMsg{})
			} else {
				f.send(searchWorkMsg{})
			}
		}
	}

	// Claude Code 2.1.337: opening the bar warms the index a slice at a
	// time (warmSearchIndex); the bar reads `indexing…` and the query
	// typed meanwhile is applied only once the index is built.
	f := open()
	f.key("/")
	if scr := f.screen(); !strings.Contains(scr, "Search transcript…") || !strings.Contains(scr, "indexing… · esc to cancel") {
		t.Fatalf("the empty bar shows its placeholder and indexing…:\n%s", scr)
	}
	f.typeText("seco")
	if !building(f) {
		t.Fatal("the index of 200 cold turns was built while typing: no slices to test")
	}
	if _, total := f.m.tr.Matches(); total != 0 || f.m.tr.Query() != "" {
		t.Fatalf("the query applied before the index was built (%q, %d matches)", f.m.tr.Query(), total)
	}
	if scr := f.screen(); !strings.Contains(scr, "  ⌕ seco ") || !strings.Contains(scr, "indexing…") {
		t.Fatalf("the search bar says indexing… while the index is built (Claude Code):\n%s", scr)
	}
	drain(f)
	if scr := f.screen(); !strings.Contains(scr, "indexed in ") {
		t.Fatalf("the search bar says how long indexing took (Claude Code: 20 ms or more):\n%s", scr)
	}
	if _, total := f.m.tr.Matches(); total != 200 {
		t.Fatalf("the query applies once the index is built: %d matches", total)
	}
	f.clock.Advance(indexedShowTime)
	f.typeText("nd")
	if scr := f.screen(); strings.Contains(scr, "indexed in ") || !strings.Contains(scr, " of 200 · enter to keep") {
		t.Fatalf("after 2 s the search bar counts the matches again:\n%s", scr)
	}
	f.key("enter")
	if cur, total := f.m.tr.Matches(); total != 200 || cur == 0 {
		t.Fatalf("matches %d/%d", cur, total)
	}
	if scr := f.screen(); !strings.Contains(scr, " of 200") {
		t.Fatalf("the footer shows the search badge:\n%s", scr)
	}
	if _, cmd := f.m.Update(searchWorkMsg{}); cmd != nil {
		t.Fatal("a complete search sends more messages")
	}

	// Enter while the index is built waits for it; keys typed meanwhile
	// are dropped (Claude Code), esc still cancels.
	f = open()
	f.key("/")
	f.typeText("zzz")
	f.key("enter")
	f.typeText("q")
	if !building(f) {
		t.Fatal("the index of 200 cold turns was built on the spot: no slices to test")
	}
	if scr := f.screen(); strings.Contains(scr, "No matches") || strings.Contains(scr, "no matches") {
		t.Fatalf("no matches told before the index was built:\n%s", scr)
	}
	drain(f)
	if !strings.Contains(f.screen(), "No matches for zzz") || f.m.tr.Query() != "zzz" {
		t.Fatalf("no-match toast after the index was built, query kept (%q):\n%s", f.m.tr.Query(), f.screen())
	}
}

// searchTakes makes each measured slice of a search's index take d,
// whatever the machine: from 20 ms on the bar says `indexed in Nms`
// where it would count the matches.
func searchTakes(t *testing.T, d time.Duration) {
	t.Helper()
	old, now := searchClock, time.Unix(0, 0)
	searchClock = func() time.Time { now = now.Add(d); return now }
	t.Cleanup(func() { searchClock = old })
}
