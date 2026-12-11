package app

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	cfgdlg "github.com/sxh-io/sxh/internal/tui/dialogs/config"
)

// Slash commands typed while a turn runs, as Claude Code 2.1.341 handles
// them (live 2026-12-10, docs/cc-parity/knowledge/14-tui.md "Slash
// commands typed mid-turn"; captures in
// docs/cc-parity/captures/cc-2.1.341/midturn-commands/).

// CMD-79: /diff (and /vim, /output-style, /tui, ...) wait for the
// turn's end; the immediate set is Claude Code 2.1.341's.
func TestMidTurnImmediateSet341(t *testing.T) {
	immediate := []string{
		"model", "effort", "color", "rename", "status", "help", "usage", "config",
		"permissions", "mcp", "tasks", "hooks", "btw", "theme", "add-dir", "sandbox",
		"workflows", "autocompact", "feedback", "fast", "focus", "skills", "plugin",
		"goal", "background", "exit", "artifacts", "skill-doctor",
	}
	for _, name := range immediate {
		c, ok := commands.Lookup(name)
		if !ok {
			continue // a command this build does not have
		}
		if !runsMidTurn(c, "") {
			t.Errorf("/%s must run mid-turn", name)
		}
	}
	queued := []string{
		"diff", "vim", "output-style", "tui", "ide", "cd", "branch", "keybindings",
		"statusline", "release-notes", "export", "copy", "plan", "clear", "compact",
		"context", "memory", "resume", "rewind", "terminal-setup",
	}
	for _, name := range queued {
		c, ok := commands.Lookup(name)
		if !ok {
			continue
		}
		if runsMidTurn(c, "") {
			t.Errorf("/%s must wait for the turn's end", name)
		}
	}
	// Aliases follow their command: /bashes is /tasks, /settings is
	// /config, /allowed-tools is /permissions (all immediate); /new,
	// /continue, /checkpoint wait.
	for alias, want := range map[string]bool{"bashes": true, "settings": true, "allowed-tools": true, "stats": true, "new": false, "continue": false, "checkpoint": false} {
		c, ok := commands.Lookup(alias)
		if !ok {
			continue
		}
		if runsMidTurn(c, "") != want {
			t.Errorf("/%s: immediate = %v, want %v", alias, !want, want)
		}
	}
}

// CMD-79: /diff typed while a turn runs is queued and runs after it.
func TestMidTurnDiffIsQueued(t *testing.T) {
	link := newScriptLink("turn_queue", "queue_mid_turn", "workspace_git")
	f := newFixtureWith(t, fixtureOpts{link: link})
	f.turnStarted("t1", "work")
	f.typeText("/diff")
	f.key("enter")
	if len(f.m.queue) != 1 || f.m.queue[0].text != "/diff" || f.m.queue[0].kind != inputCommand {
		t.Fatalf("queue = %+v", f.m.queue)
	}
	if scr := f.screen(); !strings.Contains(scr, f.m.g.Prompt+" /diff") || !strings.Contains(scr, "Queued") {
		t.Fatalf("queued /diff not shown:\n%s", scr)
	}
}

// CMD-79: an unknown name typed while a turn runs is queued like a
// command and answered when its turn comes (Claude Code 2.1.341: `❯ /stop`
// queued, then `∷ Unknown command: /stop. Did you mean /loop?`).
func TestMidTurnUnknownCommandWaits(t *testing.T) {
	f, link := midTurnFixture(t)
	f.typeText("/nosuchcmd now")
	f.key("enter")
	if len(f.m.queue) != 1 || f.m.queue[0].text != "/nosuchcmd now" {
		t.Fatalf("queue = %+v", f.m.queue)
	}
	if n := len(link.CallsTo("turn.submit")); n != 0 {
		t.Fatalf("sent as a prompt: %d submits", n)
	}
	scr := f.screen()
	if strings.Contains(scr, "Unknown command") {
		t.Fatalf("reported before the turn ended:\n%s", scr)
	}
	if !strings.Contains(scr, f.m.g.Prompt+" /nosuchcmd now") {
		t.Fatalf("not in the queue view:\n%s", scr)
	}
	endTurn(f, "t1")
	if len(f.m.queue) != 0 {
		t.Fatalf("still queued: %+v", f.m.queue)
	}
	if scr := f.screen(); !strings.Contains(scr, "Unknown command: /nosuchcmd") {
		t.Fatalf("not reported after the turn:\n%s", scr)
	}
}

// CMD-80: a dialog dismissed while a turn runs shows Claude Code's
// "… dismissed" text on the notifications row; idle, nothing (its
// fullscreen screen drops it).
func TestMidTurnDialogDismissedNotice(t *testing.T) {
	f, _ := midTurnFixture(t)
	f.typeText("/help")
	f.key("enter")
	if f.m.dlg.Get("help") == nil {
		t.Fatal("/help did not open mid-turn")
	}
	f.key("esc")
	if f.m.dlg.Get("help") != nil {
		t.Fatal("help still open")
	}
	if got := f.m.toasts.Current(f.m.now); got != "Help dialog dismissed" {
		t.Fatalf("notice = %q", got)
	}
	if s := f.screen(); !strings.Contains(s, "Help dialog dismissed") {
		t.Fatalf("notice not on screen:\n%s", s)
	}
	if got := f.m.toasts.Current(f.m.now.Add(midTurnResultFor + 1)); got != "" {
		t.Fatalf("notice after %s: %q", midTurnResultFor, got)
	}

	// The Settings dialog's text follows the command that opened it.
	for cmd, want := range map[string]string{
		"status": "Settings dialog dismissed", "usage": "Settings dialog dismissed",
		"cost": "Settings dialog dismissed", "stats": "Stats dialog dismissed",
		"config": "Config dialog dismissed",
	} {
		f.m.toasts.Show("", f.m.now, 0)
		f.m.openedBy(cfgdlg.ID, cmd, "")
		closeRecorders[cfgdlg.ID](f.m, "")
		if got := f.m.toasts.Current(f.m.now); got != want {
			t.Errorf("/%s: notice %q, want %q", cmd, got, want)
		}
	}

	// A result shown while the dialog was open wins over its dismissal.
	f.m.toasts.Show("", f.m.now, 0)
	f.typeText("/help")
	f.key("enter")
	f.m.midTurnResult("Added allow rule Bash")
	f.key("esc")
	if got := f.m.toasts.Current(f.m.now); got != "Added allow rule Bash" {
		t.Fatalf("result replaced by the dismissal: %q", got)
	}

	// Blocked calls approved or retried in /permissions: the dialog ends
	// with an outcome, not "Permissions dialog dismissed" (Claude Code
	// 2.1.341, PERM-40).
	f.m.toasts.Show("", f.m.now, 0)
	open := func() {
		f.m.dlg.Push(dialogs.NewPermissions(dialogs.PermissionsOptions{AutoMode: true, BlockedRetry: true}))
	}
	open()
	f.send(dialogs.CloseMsg{ID: "permissions", Done: true})
	if got := f.m.toasts.Current(f.m.now); got != "" {
		t.Fatalf("approval closed with notice %q", got)
	}
	open()
	f.send(dialogs.CloseMsg{ID: "permissions"})
	if got := f.m.toasts.Current(f.m.now); got != "Permissions dialog dismissed" {
		t.Fatalf("plain esc: notice %q", got)
	}

	// Idle: nothing.
	f.m.toasts.Show("", f.m.now, 0)
	endTurn(f, "t1")
	f.m.toasts.Show("", f.m.now, 0)
	f.typeText("/help")
	f.key("enter")
	f.key("esc")
	if got := f.m.toasts.Current(f.m.now); got != "" {
		t.Fatalf("idle notice %q", got)
	}
}

// CMD-80: the /model result shown while a turn runs has no code span
// (the record keeps it), and an /effort change shows only the effort
// notice, whose hint reads "may wait for your next message".
func TestMidTurnModelAndEffortNotices(t *testing.T) {
	link := newScriptLink("turn_queue", "queue_mid_turn", "local_commands")
	records := 0
	link.on("session.record_local_command", func(map[string]any) (any, error) {
		records++
		return map[string]any{"item_id": "itm-rec"}, nil
	})
	f := newFixtureWith(t, fixtureOpts{link: link})
	f.turnStarted("t1", "work")

	f.m.showMidTurn("Set model to Sonnet 5.5 and saved as your default for new sessions")
	if cmd := f.m.record("model", "", "Set model to `Sonnet 5.5` and saved as your default for new sessions", recUser, nil); cmd != nil {
		f.m.Update(cmd())
	}
	if got := f.m.toasts.Current(f.m.now); got != "Set model to Sonnet 5.5 and saved as your default for new sessions" {
		t.Fatalf("model notice = %q", got)
	}

	f.m.toasts.Show("", f.m.now, 0)
	f.m.showMidTurn("")
	if cmd := f.m.record("effort", "low", "Set effort level to low (saved as your default for new sessions): Quick", recUser, nil); cmd != nil {
		f.m.Update(cmd())
	}
	if got := f.m.toasts.Current(f.m.now); got != "" {
		t.Fatalf("effort text shown mid-turn: %q", got)
	}
	if records != 0 {
		t.Fatalf("records mid-turn: %d", records)
	}
	if got := f.m.effortNoticeText("○ low · /effort"); got != "○ low · may wait for your next message" {
		t.Fatalf("busy effort notice = %q", got)
	}

	endTurn(f, "t1")
	if got := f.m.effortNoticeText("○ low · /effort"); got != "○ low · /effort" {
		t.Fatalf("idle effort notice = %q", got)
	}
	// Idle, showMidTurn changes nothing: the record keeps its text.
	f.m.showMidTurn("")
	if midTurnUI(f.m).shown != nil {
		t.Fatal("idle showMidTurn was kept")
	}
}
