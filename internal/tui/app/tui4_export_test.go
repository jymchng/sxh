package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// fakeNativeCopy replaces the native copy for a test.
func fakeNativeCopy(t *testing.T, err error) *[]string {
	var got []string
	saved, savedMethod := nativeCopy, nativeCopyMethod
	nativeCopy = func(s string) error { got = append(got, s); return err }
	nativeCopyMethod = func(s string) (term.CopyMethod, error) {
		got = append(got, s)
		if err != nil {
			return term.CopyOSC52, err
		}
		return term.CopyNativeTool, nil
	}
	t.Cleanup(func() { nativeCopy, nativeCopyMethod = saved, savedMethod })
	return &got
}

func exportFixture(t *testing.T) *fixture {
	return newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("session.export", map[string]any{"format": "text", "content": "> write a calculator\n\nDone: calc.go\n", "items": 2})
	}, "session_export")
}

// cdTo moves the session's working directory as "/cd" or "!cd" does.
func cdTo(f *fixture, dir string) {
	f.emit(f.ev("shell.cwd_changed", map[string]any{"session_id": "ses-1", "cwd": dir, "previous": "/home/dev/src/calc"}))
}

func TestExportToFile(t *testing.T) {
	f := exportFixture(t)
	dir := t.TempDir()
	cdTo(f, dir)
	f.command("/export notes.md")
	var p struct {
		SessionID string `json:"session_id"`
		Format    string `json:"format"`
	}
	lastParams(t, f.link, "session.export", &p)
	// Claude Code writes the plain-text render whatever the extension.
	if p.SessionID != "ses-1" || p.Format != "text" {
		t.Fatalf("params %+v", p)
	}
	b, err := os.ReadFile(filepath.Join(dir, "notes.md"))
	if err != nil || !strings.Contains(string(b), "write a calculator") {
		t.Fatalf("file %q %v", b, err)
	}
	// The path is the full one; a long temp path (macOS, or TMPDIR set)
	// wraps before it, so only the text and the file name are matched (the
	// file check above holds).
	f.mustContain("Conversation exported to")
	f.mustContain("notes.md")
}

// OWN-122: Claude Code 2.1.358 exports the conversation as its screen
// draws it (live: header rows, `❯ hello one`, `● OK.`, `✻ Brewed for
// 2s · done 10:14 AM`, `❯ /rename` with its `⎿` row). sxh wrote the
// title, a rule and `> prompt` paragraphs.
func TestExportWritesTheRenderedConversation(t *testing.T) {
	f := exportFixture(t)
	dir := t.TempDir()
	cdTo(f, dir)
	f.turnStarted("turn-1", "hello one")
	user := f.ev("message.created", map[string]any{"item_id": "it-u", "turn_id": "turn-1", "type": state.ItemUser})
	user.Item = item("it-u", "turn-1", state.ItemUser, 1, map[string]any{"text": "hello one"})
	msg := f.ev("message.created", map[string]any{"item_id": "it-a", "turn_id": "turn-1", "type": state.ItemAssistant})
	msg.Item = item("it-a", "turn-1", state.ItemAssistant, 2, map[string]any{"text": "OK."})
	f.emit(user, msg)
	f.advance(2 * time.Second)
	done := f.ev("turn.completed", map[string]any{"turn_id": "turn-1", "status": state.TurnCompleted})
	at := f.clock.Now()
	start := at.Add(-2 * time.Second)
	done.Turn = &state.Turn{ID: "turn-1", SessionID: "ses-1", Input: "hello one", Status: state.TurnCompleted, StartedAt: &start, CompletedAt: &at, CreatedAt: start}
	f.emit(done)
	f.command("/export out")
	b, err := os.ReadFile(filepath.Join(dir, "out.txt"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	for _, want := range []string{"sxh v", "\n❯ hello one\n\n● OK.\n\n✻ ", " for 2s · done "} {
		if !strings.Contains(got, want) {
			t.Fatalf("the export lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "> write a calculator") || strings.Contains(got, "/export") {
		t.Fatalf("the export is not the rendered conversation:\n%s", got)
	}
}

// Claude Code 2.1.336: a relative name is taken from the session's current
// directory (not the directory the client started in), a name without an
// extension gets .txt, missing directories are created, and an existing
// file is refused.
func TestExportUsesSessionCwd(t *testing.T) {
	f := exportFixture(t)
	start, moved := t.TempDir(), t.TempDir()
	f.m.o.Workspace = start
	cdTo(f, moved)
	if f.m.s.Cwd() != moved {
		t.Fatalf("cwd %q", f.m.s.Cwd())
	}
	f.command("/export sub/notes")
	if _, err := os.Stat(filepath.Join(moved, "sub", "notes.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(start, "sub")); err == nil {
		t.Fatal("written to the start directory")
	}
	f.key("esc")
	f.command("/export sub/notes")
	f.mustContain("Couldn't export conversation: the file already exists · run /export to", "overwrite it")
	f.key("esc")
	// Back in the workspace, the workspace is the base again.
	cdTo(f, "/home/dev/src/calc")
	if f.m.s.Cwd() != "/home/dev/src/calc" {
		t.Fatalf("cwd %q", f.m.s.Cwd())
	}
}

func TestGoldenExportMenu(t *testing.T) {
	goldens(t, "export-menu", exportFixture, func(f *fixture) { f.command("/export") })
}

func TestExportMenuClipboardAndFile(t *testing.T) {
	got := fakeNativeCopy(t, nil)
	f := exportFixture(t)
	f.command("/export")
	f.mustContain("Export conversation", "❯ Copy to clipboard  Copy the conversation to your system clipboard",
		// Claude Code 2.1.341 at 80 columns wraps the detail in its
		// column (live, captures cc-2.1.341/small).
		"  Save to file       Save the conversation to a file in the current\n                       directory",
		"↑/↓ to navigate · enter to select · esc to cancel")
	if strings.Contains(f.screen(), "1. Copy") {
		t.Fatal("Claude Code hides the option numbers")
	}
	f.key("enter")
	if len(*got) != 1 || !strings.Contains((*got)[0], "write a calculator") {
		t.Fatalf("clipboard %q", *got)
	}
	if f.toastText() != "Conversation copied to clipboard" {
		t.Fatalf("toast %q", f.toastText())
	}
	dir := t.TempDir()
	cdTo(f, dir)
	f.command("/export")
	f.key("down")
	f.key("enter")
	name := "conversation-2026-12-02-" + fixedNow.Format("150405") + ".txt"
	f.mustContain("Export conversation", "File name", "> "+name)
	f.key("enter")
	if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
		t.Fatal(err)
	}
	f.key("esc")
	// The same name again asks before overwriting; "No" goes back to the name.
	f.command("/export")
	f.key("down")
	f.key("enter")
	f.key("enter")
	f.mustContain("Overwrite this file?", "A file with this name is already there.", "❯ No, change the name", "Yes, overwrite", "enter to confirm · esc to go back")
	f.key("enter")
	f.mustContain("> " + name)
	f.key("enter")
	f.key("down")
	f.key("enter")
	f.mustContain("Conversation exported to")
	g := newTUI4Fixture(t, nil)
	g.command("/export x.txt")
	if !strings.Contains(g.toastText(), "export") {
		t.Fatalf("closed gate toast %q", g.toastText())
	}
}

func TestExportError(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Handle("session.export", func(any) (any, error) { return nil, errors.New("boom") })
	}, "session_export")
	f.command("/export a.txt")
	if f.toastText() != "Couldn't export conversation: boom" {
		t.Fatalf("toast %q", f.toastText())
	}
}

func reply(f *fixture, id string, seq int64, text string) {
	ev := f.ev("message.created", map[string]any{"item_id": id, "turn_id": "t1", "type": state.ItemAssistant})
	ev.Item = item(id, "t1", state.ItemAssistant, seq, map[string]any{"text": text})
	f.emit(ev)
}

func TestCopyLastAndNthReply(t *testing.T) {
	got := fakeNativeCopy(t, nil)
	t.Setenv("TMPDIR", t.TempDir())
	f := newTUI4Fixture(t, withRecords(nil), recFeatures...)
	f.command("/copy")
	wantRecord(t, f, "copy", "", "No assistant message to copy", "", false)
	reply(f, "a1", 1, "first **reply**")
	reply(f, "a2", 2, "second reply")
	f.command("/copy")
	path := filepath.Join(copyDir(), "response.md")
	wantRecord(t, f, "copy", "", "Copied to clipboard (12 characters, 1 line)\nAlso written to "+path, "", false)
	if b, err := os.ReadFile(path); err != nil || string(b) != "second reply" {
		t.Fatalf("file %q %v", b, err)
	}
	f.command("/copy 2")
	if len(*got) != 2 || (*got)[0] != "second reply" || (*got)[1] != "first **reply**" {
		t.Fatalf("clipboard %q", *got)
	}
	f.command("/copy 5")
	wantRecord(t, f, "copy", "5", "Only 2 assistant messages available to copy", "", false)
	f.command("/copy x")
	wantRecord(t, f, "copy", "x", "Usage: /copy [N] where N is 1 (latest), 2, 3, … Got: x", "", false)

	// Without records: a toast.
	g := newTUI4Fixture(t, nil)
	g.command("/copy")
	if g.toastText() != "No assistant message to copy" {
		t.Fatalf("toast %q", g.toastText())
	}
}

func TestCopyCodeBlockPicker(t *testing.T) {
	got := fakeNativeCopy(t, term.ErrNoClipboardTool)
	t.Setenv("TMPDIR", t.TempDir())
	f := newTUI4Fixture(t, withRecords(nil), recFeatures...)
	reply(f, "a1", 1, "Here:\n\n```go\nfunc main() {}\n```\n\n> quoted\n> twice\n\nand\n\n```sh\ngo run .\n```\n")
	f.command("/copy")
	f.mustContain("Copy response", "Full response", "func main() {}", "go", "quoted", "quote · 2 lines", "go run .",
		"Always copy full response", "Skip this picker in the future")
	if strings.Contains(f.screen(), "1. Full") {
		t.Fatal("Claude Code's list has no numbers")
	}
	f.key("down")
	f.key("down")
	f.key("down")
	f.key("enter")
	if len(*got) != 1 || (*got)[0] != "go run ." {
		t.Fatalf("clipboard %q", *got)
	}
	wantRecord(t, f, "copy", "", "Sent to your terminal's clipboard (8 characters, 1 line)\nIf paste fails, use "+filepath.Join(copyDir(), "copy.sh"), "", false)
	// w writes the row to a file; Esc records "Copy cancelled".
	f.command("/copy")
	f.key("down")
	f.key("down")
	f.key("w")
	wantRecord(t, f, "copy", "", "Written to "+filepath.Join(copyDir(), "copy.md"), "", false)
	if b, _ := os.ReadFile(filepath.Join(copyDir(), "copy.md")); string(b) != "quoted\ntwice" {
		t.Fatalf("quote file %q", b)
	}
	f.command("/copy")
	f.key("esc")
	wantRecord(t, f, "copy", "", "Copy cancelled", "system", false)
}

func TestGoldenCopyPicker(t *testing.T) {
	goldens(t, "copy-picker", func(t *testing.T) *fixture { return newTUI4Fixture(t, nil) }, func(f *fixture) {
		reply(f, "a1", 1, "Here:\n\n```go\nfunc main() {}\n```\n")
		f.command("/copy")
	})
}

// CMD-21: the picker's last entry, like CC's "always" option, copies the
// full reply and saves copyFullResponse; with it set (or set in /config)
// /copy no longer asks.
func TestCopySkipPickerSetting(t *testing.T) {
	got := fakeNativeCopy(t, term.ErrNoClipboardTool)
	t.Setenv("TMPDIR", t.TempDir())
	f := cfgFixture(t, nil, withRecords(nil), recFeatures...)
	text := "Here:\n\n```go\nfunc main() {}\n```"
	reply(f, "a1", 1, text)
	f.command("/copy")
	f.mustContain("Always copy full response")
	f.key("up")
	f.key("enter")
	if len(*got) != 1 || (*got)[0] != text {
		t.Fatalf("clipboard %q", *got)
	}
	wantRecord(t, f, "copy", "", "Sent to your terminal's clipboard (31 characters, 5 lines)\nIf paste fails, use "+filepath.Join(copyDir(), "response.md")+"\n/copy now skips this picker. Change it in /config", "", false)
	if globalJSON(t, f)["copyFullResponse"] != true {
		t.Fatal("copyFullResponse not saved")
	}
	f.command("/copy")
	if f.topID() == "copy" || len(*got) != 2 {
		t.Fatalf("picker shown with copyFullResponse on (top %q, copies %d)", f.topID(), len(*got))
	}
	f.command("/config copyFullResponse=off")
	f.command("/copy")
	if f.topID() != "copy" {
		t.Fatalf("picker not shown after copyFullResponse=off (top %q)", f.topID())
	}
}

// /copy re-draws tables with padded columns (Claude Code's
// normalizeTablesInMarkdown) and finds top-level blocks only.
func TestCopyMarkdownPieces(t *testing.T) {
	md := "Table:\n\n|a|bb|\n|:-|-:|\n|x|y|\n\nend"
	want := "Table:\n\n| a   | bb  |\n| :-- | --: |\n| x   | y   |\n\nend"
	if got := normalizeTables(md); got != want {
		t.Fatalf("table\n%s\nwant\n%s", got, want)
	}
	bl := copyBlocksOf("- item\n  ```go\n  x\n  ```\n\n    in the list\n\ntext\n\n    indented\n\n> a\n\n> b\n")
	if len(bl) != 2 || bl[0].text != "indented" || !bl[1].quote || bl[1].text != "a\n\nb" {
		t.Fatalf("blocks %+v", bl)
	}
}

// The default name is Claude Code's: <YYYY-MM-DD-HHMMSS>-<first prompt
// slug>.txt, the prompt cut at 49 characters.
func TestExportDefaultNameFromFirstPrompt(t *testing.T) {
	f := exportFixture(t)
	user := f.ev("message.created", map[string]any{"item_id": "it-1", "turn_id": "t1", "type": state.ItemUser})
	user.Item = item("it-1", "t1", state.ItemUser, user.Sequence, map[string]any{"text": "Fix the /export bug: it writes to the wrong directory, please!"})
	f.emit(user)
	want := "2026-12-02-120000-fix-the-export-bug-it-writes-to-the-wrong-direc.txt"
	if got := f.m.defaultExportName(); got != want {
		t.Fatalf("name %q, want %q", got, want)
	}
}

// A session holding only "!" commands is named after the first one, as
// Claude Code names it after "<bash-input>cmd</bash-input>".
func TestExportDefaultNameFromFirstBangCommand(t *testing.T) {
	f := exportFixture(t)
	ev := f.ev("message.created", map[string]any{"item_id": "it-9", "type": state.ItemUserShell})
	ev.Item = item("it-9", "", state.ItemUserShell, ev.Sequence, map[string]any{"shell_id": "sh1", "command": "cd /tmp", "stdout": ""})
	f.emit(ev)
	want := "2026-12-02-120000-bash-inputcd-tmpbash-input.txt"
	if got := f.m.defaultExportName(); got != want {
		t.Fatalf("name %q, want %q", got, want)
	}
}

// CMD-20 with local command records (feature local_commands): the result
// of /export stays in the transcript as "❯ /export <args>" and
// "⎿  <output>", recorded through session.record_local_command, as Claude
// Code 2.1.336 keeps it; a refused record falls back to the notice.
func TestExportRecordedAsLocalCommand(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("session.export", map[string]any{"format": "text", "content": "> hi\n", "items": 1})
		l.Respond("session.record_local_command", map[string]any{"item_id": "itm-lc1", "deferred": false})
	}, "session_export", "local_commands")
	dir := t.TempDir()
	cdTo(f, dir)
	f.command("/export notes")
	var p struct {
		SessionID      string  `json:"session_id"`
		Command        string  `json:"command"`
		Args           string  `json:"args"`
		Stdout         *string `json:"stdout"`
		Stderr         *string `json:"stderr"`
		IdempotencyKey string  `json:"idempotency_key"`
	}
	lastParams(t, f.link, "session.record_local_command", &p)
	want := "Conversation exported to " + filepath.Join(dir, "notes.txt")
	if p.SessionID != "ses-1" || p.Command != "export" || p.Args != "notes" || p.Stdout == nil || *p.Stdout != want || p.Stderr != nil || p.IdempotencyKey == "" {
		t.Fatalf("params %+v", p)
	}
	// Shown at once, before the item lands.
	f.mustContain("❯ /export notes", "⎿ \u00a0Conversation exported to")
	if f.toastText() != "" {
		t.Fatalf("toast %q", f.toastText())
	}
	// The item lands: drawn once, from the item.
	ev := f.ev("message.created", map[string]any{"item_id": "itm-lc1", "turn_id": "", "type": ItemLocalCommand})
	ev.Item = item("itm-lc1", "", ItemLocalCommand, 5, map[string]any{"command": "export", "args": "notes", "stdout": want})
	f.emit(ev)
	if n := strings.Count(f.screen(), "❯ /export notes"); n != 1 {
		t.Fatalf("drawn %d times:\n%s", n, f.screen())
	}

	// Cancelling the menu records "Export cancelled" without arguments.
	f.command("/export")
	f.key("esc")
	lastParams(t, f.link, "session.record_local_command", &p)
	if p.Args != "" || p.Stdout == nil || *p.Stdout != "Export cancelled" {
		t.Fatalf("cancel params %+v", p)
	}

	// A refused record falls back to the notice.
	g := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("session.export", map[string]any{"format": "text", "content": "> hi\n", "items": 1})
		l.Handle("session.record_local_command", func(any) (any, error) { return nil, errors.New("no") })
	}, "session_export", "local_commands")
	cdTo(g, t.TempDir())
	g.command("/export other")
	g.mustContain("Conversation exported to")
	if strings.Contains(g.screen(), "❯ /export other") {
		t.Fatalf("a refused record stayed:\n%s", g.screen())
	}
}

// A stderr record is drawn in the error colour under the command.
func TestLocalCommandStderrRender(t *testing.T) {
	f := newTUI4Fixture(t, nil)
	ev := f.ev("message.created", map[string]any{"item_id": "itm-lc2", "turn_id": "", "type": ItemLocalCommand})
	ev.Item = item("itm-lc2", "", ItemLocalCommand, 5, map[string]any{"command": "export", "args": "x", "stderr": "Couldn't export conversation: boom"})
	f.emit(ev)
	f.mustContain("❯ /export x", "⎿ \u00a0Couldn't export conversation: boom")
}
