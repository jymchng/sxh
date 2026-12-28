package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/pkg/client"
)

// purgeHome is a config folder with two projects: /w/app (session s1
// with a task list and edit history, session s2 with a task list) and
// /w/other.
func purgeHome(t *testing.T) sxhhome.Layout {
	t.Helper()
	t.Setenv(sxhhome.EnvDir, t.TempDir())
	purgeDial = func(context.Context) (*client.Client, error) { return nil, errors.New("no daemon") }
	notes := purgeStderr
	t.Cleanup(func() {
		purgeDial = func(ctx context.Context) (*client.Client, error) { return connectStarting(ctx) }
		purgeStderr = notes
	})
	l := sxhhome.Default()
	for _, dir := range []string{l.Project("/w/app"), l.Project("/w/other"), l.Tasks("s1"), l.Tasks("s2"), l.FileHistory("s1")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for path, body := range map[string]string{
		l.Transcript("/w/app", "s1"):   "{}\n",
		l.Transcript("/w/app", "s2"):   "{}\n",
		l.Transcript("/w/other", "s3"): "{}\n",
		l.History():                    `{"display":"a","project":"/w/app"}` + "\n",
		l.GlobalFile():                 `{"projects":{"/w/zeta":{},"/w/app":{},"/w/other":{}}}`,
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return l
}

// fakeTerminal stands in for the keyboard and the screen.
func fakeTerminal(t *testing.T, keys string) *bytes.Buffer {
	t.Helper()
	screen := &bytes.Buffer{}
	prev := openAskTerminal
	t.Cleanup(func() { openAskTerminal = prev })
	openAskTerminal = func() (*askTerminal, error) {
		return &askTerminal{keys: newKeySource(strings.NewReader(keys)), screen: screen, raw: func() func() { return func() {} }, close: func() {}}, nil
	}
	return screen
}

var ansi = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)

// lastFrame is what a terminal shows of the screen writes: every
// redraw of a list overwrites the one before.
func lastFrame(screen string) string {
	var lines []string
	row := 0
	for _, part := range strings.SplitAfter(screen, "\n") {
		for {
			m := regexp.MustCompile(`^\x1b\[(\d+)A`).FindStringSubmatch(part)
			if m == nil {
				break
			}
			n := 0
			fmt.Sscan(m[1], &n)
			row -= n
			part = part[len(m[0]):]
		}
		text := strings.TrimRight(ansi.ReplaceAllString(strings.ReplaceAll(part, "\r", ""), ""), "\n")
		if !strings.HasSuffix(part, "\n") {
			continue
		}
		for len(lines) <= row {
			lines = append(lines, "")
		}
		lines[row] = text
		row++
	}
	return strings.Join(lines, "\n")
}

// Claude Code 2.1.358: `claude purge` without a path asks which
// project, the current folder first and marked, then the projects of
// the global file in its order; where no keyboard can be read it says
// so and exits with status 1.
func TestPurgeAsksWhichProject(t *testing.T) {
	l := purgeHome(t)
	t.Chdir(t.TempDir())
	cwd, _ := os.Getwd()
	cwd, _ = filepath.EvalSymlinks(cwd)
	t.Chdir(cwd)

	// Down twice, Enter: the third row is /w/app.
	screen := fakeTerminal(t, "\x1b[B\x1b[B\r")
	var out bytes.Buffer
	p, _ := run(t, purgeCommand(), "--dry-run")
	if err := purge(context.Background(), p, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	want := "\nDelete data for which project?\n\n" +
		"  1. " + cwd + " ✔  current directory\n" +
		"  2. /w/zeta" + strings.Repeat(" ", len(cwd)-len("/w/zeta")+4) + " \n" +
		"❯ 3. /w/app" + strings.Repeat(" ", len(cwd)-len("/w/app")+4) + " \n"
	if got := lastFrame(screen.String()); !strings.HasPrefix(got, want) {
		t.Fatalf("the list:\n%q\nwant\n%q", got, want)
	}
	if !strings.Contains(out.String(), "Purge plan for /w/app:") || !strings.Contains(out.String(), "Dry run: 6 item(s) would be deleted.") {
		t.Fatalf("plan: %s", out.String())
	}

	// A digit takes its row at once; -y then deletes without asking.
	fakeTerminal(t, "4")
	out.Reset()
	p, _ = run(t, purgeCommand(), "-y")
	if err := purge(context.Background(), p, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Purged 2 items for /w/other.") || exists(l.Project("/w/other")) || !exists(l.Project("/w/app")) {
		t.Fatalf("picked by digit: %s", out.String())
	}

	// Esc gives up: nothing is deleted, status 1.
	for _, keys := range []string{"\x1b", "\x03", "k\x1b"} {
		fakeTerminal(t, keys)
		p, _ = run(t, purgeCommand())
		err := purge(context.Background(), p, strings.NewReader(""), &out)
		if err == nil || err.Error() != "Stopped. Nothing was deleted." || report(io.Discard, err) != 1 || !exists(l.Project("/w/app")) {
			t.Fatalf("given up with %q: %v", keys, err)
		}
	}

	// No keyboard: Claude Code's three lines.
	prev := openAskTerminal
	t.Cleanup(func() { openAskTerminal = prev })
	openAskTerminal = func() (*askTerminal, error) { return nil, errNoKeyboard }
	p, _ = run(t, purgeCommand(), "--dry-run")
	err := purge(context.Background(), p, strings.NewReader(""), &out)
	wantErr := "sxh can't read the keyboard here: stdin is not a terminal (it is piped, redirected, or supplied by the program that launched sxh), and the terminal device (/dev/tty) couldn't be opened to read the keyboard instead.\n" +
		"Start sxh directly from a terminal.\n" +
		"Or name a project path, without -i: sxh purge <path>. Add --dry-run to see what it would delete."
	if err == nil || err.Error() != wantErr {
		t.Fatalf("no keyboard: %v", err)
	}
	// With a path nothing is asked.
	out.Reset()
	p, _ = run(t, purgeCommand(), "/w/app", "--dry-run")
	if err := purge(context.Background(), p, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
}

// Claude Code 2.1.358: `purge -i` asks about each item with a list of
// Delete, Skip, Delete this and all remaining and Stop, read from the
// keyboard; it names what was deleted and what was not, and a stop
// exits with status 1.
func TestPurgeInteractiveList(t *testing.T) {
	const app = "/w/app"
	// Six items: two task lists, one edit history, the project folder,
	// the entry of the global file and the prompts.
	t.Run("delete, skip, then stop", func(t *testing.T) {
		l := purgeHome(t)
		screen := fakeTerminal(t, "\r"+"2"+"\x1b[B\x1b[B\x1b[B\r")
		var out bytes.Buffer
		p, _ := run(t, purgeCommand(), app, "-i")
		err := purge(context.Background(), p, strings.NewReader(""), &out)
		if err == nil || err.Error() != "Stopped. 1 item deleted." || report(io.Discard, err) != 1 {
			t.Fatalf("stop: %v", err)
		}
		if exists(l.Tasks("s1")) || !exists(l.Tasks("s2")) || !exists(l.Project(app)) {
			t.Fatal("the wrong items were deleted")
		}
		saved := "Saved the session ids and folder names of what's left, with this project's path, in " + l.Join("state", "deleted-transcripts") + " so that the next purge can find them.\n"
		if !strings.HasSuffix(out.String(), "Deleted:\n  session task lists\nNot deleted, because you skipped or stopped:\n  session task lists\n  session file edit history\n"+
			"  project transcripts (.jsonl)\n  project entry in "+tildePath(l.GlobalFile())+" (trust, history, MCP servers)\n  1 prompt(s) typed in this project\n"+saved) {
			t.Fatalf("result: %s", out.String())
		}
		got := lastFrame(screen.String())
		for _, want := range []string{
			"[1/6] dir:    " + l.Tasks("s1") + "\n           tasks for session s1\n❯ 1. Delete\n  2. Skip\n  3. Delete this and all remaining\n  4. Stop\n",
			"[2/6] dir:    " + l.Tasks("s2") + "\n           tasks for session s2\n  1. Delete\n❯ 2. Skip\n",
			"[3/6] dir:    " + l.FileHistory("s1") + "\n           file edit history for session s1\n  1. Delete\n  2. Skip\n  3. Delete this and all remaining\n❯ 4. Stop",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("the screen lacks %q:\n%s", want, got)
			}
		}
	})
	t.Run("skip, then all remaining", func(t *testing.T) {
		l := purgeHome(t)
		fakeTerminal(t, "23")
		var out bytes.Buffer
		p, _ := run(t, purgeCommand(), app, "-i")
		if err := purge(context.Background(), p, strings.NewReader(""), &out); err != nil {
			t.Fatal(err)
		}
		if !exists(l.Tasks("s1")) || exists(l.Tasks("s2")) || exists(l.Project(app)) {
			t.Fatal("the wrong items were deleted")
		}
		saved := "Saved the session ids and folder names of what's left, with this project's path, in " + l.Join("state", "deleted-transcripts") + " so that the next purge can find them.\n"
		if !strings.Contains(out.String(), "Not deleted, because you skipped or stopped:\n  session task lists\n"+saved+"Purged 5 of 6 items for /w/app.\n") {
			t.Fatalf("result: %s", out.String())
		}
	})
	t.Run("every item skipped", func(t *testing.T) {
		purgeHome(t)
		fakeTerminal(t, "222222")
		var out bytes.Buffer
		p, _ := run(t, purgeCommand(), app, "-i")
		if err := purge(context.Background(), p, strings.NewReader(""), &out); err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(out.String(), "  session task lists (2)\n  session file edit history\n  project transcripts (.jsonl)\n  project entry in "+
			tildePath(sxhhome.Default().GlobalFile())+" (trust, history, MCP servers)\n  1 prompt(s) typed in this project\nPurged 0 of 6 items for /w/app.\n") {
			t.Fatalf("result: %s", out.String())
		}
	})
	t.Run("Esc stops", func(t *testing.T) {
		purgeHome(t)
		fakeTerminal(t, "\x1b")
		var out bytes.Buffer
		p, _ := run(t, purgeCommand(), app, "-i")
		if err := purge(context.Background(), p, strings.NewReader(""), &out); err == nil || err.Error() != "Stopped. 0 items deleted." {
			t.Fatalf("Esc: %v", err)
		}
	})
	t.Run("no keyboard", func(t *testing.T) {
		l := purgeHome(t)
		prev := openAskTerminal
		t.Cleanup(func() { openAskTerminal = prev })
		openAskTerminal = func() (*askTerminal, error) { return nil, errNoKeyboard }
		var out bytes.Buffer
		p, _ := run(t, purgeCommand(), app, "-i")
		// Answers on stdin are not read.
		err := purge(context.Background(), p, strings.NewReader("y\ny\ny\ny\ny\ny\n"), &out)
		if err == nil || !strings.HasSuffix(err.Error(), "Start sxh directly from a terminal.\nOr run without -i to confirm the whole list once; that [y/N] prompt reads stdin.\nStopped. Nothing was deleted.") || !exists(l.Tasks("s1")) {
			t.Fatalf("no keyboard: %v", err)
		}
		// A dry run needs none.
		p, _ = run(t, purgeCommand(), app, "-i", "--dry-run")
		if err := purge(context.Background(), p, strings.NewReader(""), &out); err != nil {
			t.Fatal(err)
		}
	})
}

// Claude Code 2.1.358: the groups of the "Deleted:" list carry the
// number of their items when more than one, a folder with memory/ is
// named with it, and stderr says that backups/ may keep the entry.
func TestPurgeCountsMemoryAndBackups(t *testing.T) {
	l := purgeHome(t)
	var notes bytes.Buffer
	purgeStderr = &notes
	for _, dir := range []string{filepath.Join(l.Project("/w/app"), "memory"), l.Backups()} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	p, _ := run(t, purgeCommand(), "/w/app", "-y")
	if err := purge(context.Background(), p, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "           project transcripts (.jsonl) and memory/\n") ||
		!strings.Contains(out.String(), "Deleted:\n  session task lists (2)\n  session file edit history\n  project transcripts (.jsonl) and memory/\n") ||
		!strings.Contains(out.String(), "Purged 6 items for /w/app.\n") {
		t.Fatalf("output: %s", out.String())
	}
	if want := "backups/ may still contain this project entry in old .sxh.json snapshots (" + l.Backups() + "); at most 5 are kept and they rotate out automatically\n"; notes.String() != want {
		t.Fatalf("stderr: %q", notes.String())
	}
}

// Claude Code 2.1.358: `purge --all` takes its folders whole and the
// prompt history as a file, so that what no transcript names goes too.
func TestPurgeAllTakesFoldersWhole(t *testing.T) {
	l := purgeHome(t)
	var notes bytes.Buffer
	purgeStderr = &notes
	// A task list no transcript names, a debug log, shell snapshots.
	for _, dir := range []string{l.Tasks("orphan"), l.Debug(), l.ShellSnapshots(), l.Backups(), filepath.Join(l.Project("/w/other"), "memory")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	p, _ := run(t, purgeCommand(), "--all", "--dry-run")
	if err := purge(context.Background(), p, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	global := tildePath(l.GlobalFile())
	want := "\nPurge plan for all projects:\n\n" +
		"  dir:    " + l.Projects() + "\n           all project transcripts (.jsonl), memory/ and files saved from connectors\n" +
		"  dir:    " + filepath.Dir(l.Tasks("x")) + "\n           all session task lists\n" +
		"  dir:    " + l.Debug() + "\n           all session debug logs\n" +
		"  dir:    " + filepath.Dir(l.FileHistory("x")) + "\n           all session file edit history\n" +
		"  file:    " + l.History() + "\n           prompt history across all projects\n" +
		"  config: projects[\"/w/app\"]\n           project entry in " + global + " (trust, history, MCP servers)\n" +
		"  config: projects[\"/w/other\"]\n           project entry in " + global + " (trust, history, MCP servers)\n" +
		"  config: projects[\"/w/zeta\"]\n           project entry in " + global + " (trust, history, MCP servers)\n\n"
	if !strings.HasPrefix(out.String(), want) || !strings.HasSuffix(out.String(), "Dry run: 8 item(s) would be deleted.\n") {
		t.Fatalf("plan:\n%s\nwant\n%s", out.String(), want)
	}
	if want := "shell-snapshots/ are not project-scoped and will not be touched\nbackups/ may still contain project entries in old .sxh.json snapshots (" + l.Backups() + "); at most 5 are kept and they rotate out automatically\n"; notes.String() != want {
		t.Fatalf("stderr: %q", notes.String())
	}
	out.Reset()
	p, _ = run(t, purgeCommand(), "--all", "-y")
	if err := purge(context.Background(), p, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(out.String(), "Deleted:\n  all project transcripts (.jsonl), memory/ and files saved from connectors\n  all session task lists\n  all session debug logs\n"+
		"  all session file edit history\n  prompt history across all projects\n  project entry in "+global+" (trust, history, MCP servers) (3)\nPurged 8 items across all projects.\n") {
		t.Fatalf("result: %s", out.String())
	}
	for _, gone := range []string{l.Projects(), l.Tasks("orphan"), l.Debug(), l.History()} {
		if exists(gone) {
			t.Errorf("%s stays", gone)
		}
	}
	if !exists(l.ShellSnapshots()) || !exists(l.Backups()) {
		t.Fatal("purge --all removed a folder that is not a project's")
	}
}

// Claude Code 2.1.358: a purge that deleted some items and left others
// records the sessions and folders in state/deleted-transcripts, so
// that the next purge finds the session folders even when no transcript
// names them any more; a complete purge removes the record.
func TestPurgeRecordsWhatIsLeft(t *testing.T) {
	l := purgeHome(t)
	purgeStderr = io.Discard
	dir := l.Join("state", "deleted-transcripts")

	// Delete the first item, then Stop.
	fakeTerminal(t, "14")
	var out bytes.Buffer
	p, _ := run(t, purgeCommand(), "-i", "/w/app")
	err := purge(context.Background(), p, strings.NewReader(""), &out)
	if err == nil || err.Error() != "Stopped. 1 item deleted." {
		t.Fatalf("stopped purge: %v\n%s", err, out.String())
	}
	if want := "Saved the session ids and folder names of what's left, with this project's path, in " + dir + " so that the next purge can find them.\n"; !strings.HasSuffix(out.String(), want) {
		t.Fatalf("no record line:\n%s", out.String())
	}
	files, _ := os.ReadDir(dir)
	if len(files) != 1 {
		t.Fatalf("records: %v", files)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, files[0].Name()))
	if want := `{"projectPaths":["/w/app"],"sessionIds":["s1","s2"],"projectFolders":["` + filepath.Base(l.Project("/w/app")) + `"]}`; string(raw) != want {
		t.Fatalf("record:\n%s\nwant\n%s", raw, want)
	}
	if st, _ := os.Stat(filepath.Join(dir, files[0].Name())); st.Mode().Perm() != 0o600 {
		t.Fatalf("record mode %v", st.Mode())
	}
	if st, _ := os.Stat(dir); st.Mode().Perm() != 0o700 {
		t.Fatalf("record folder mode %v", st.Mode())
	}

	// The transcripts go by another way: only the record still names
	// the sessions of the folders that are left.
	if err := os.RemoveAll(l.Project("/w/app")); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	p, _ = run(t, purgeCommand(), "-y", "/w/app")
	if err := purge(context.Background(), p, strings.NewReader(""), &out); err != nil {
		t.Fatalf("second purge: %v\n%s", err, out.String())
	}
	for _, gone := range []string{l.Tasks("s2"), l.FileHistory("s1")} {
		if exists(gone) {
			t.Errorf("%s is still there:\n%s", gone, out.String())
		}
	}
	if files, _ := os.ReadDir(dir); len(files) != 0 {
		t.Errorf("the record stayed after a complete purge: %v", files)
	}

	// A record with a path in an id reaches nothing outside the folders.
	outside := filepath.Join(filepath.Dir(l.Tasks("x")), "..", "keep")
	if err := os.MkdirAll(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writePurgeRecord(dir, purgeRecord{ProjectPaths: []string{"/w/app"}, SessionIDs: []string{"../keep", ".."}}); err != nil {
		t.Fatal(err)
	}
	if got := purgeRecordSessions(dir, "/w/app"); len(got) != 0 {
		t.Fatalf("ids with a path were kept: %q", got)
	}
}

// A project folder that cannot be read keeps its sessions' task lists
// and edit history under --all too, as the message says: the folders
// are then not taken whole. (A dangling link cannot be read by root
// either.)
func TestPurgeAllKeepsWhatAnUnreadableFolderNames(t *testing.T) {
	l := purgeHome(t)
	purgeStderr = &bytes.Buffer{}
	if err := os.Symlink(filepath.Join(l.Root, "nowhere"), filepath.Join(l.Projects(), "-closed")); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{l.Tasks("theirs"), l.FileHistory("theirs")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	p, _ := run(t, purgeCommand(), "--all", "-y")
	err := purge(context.Background(), p, strings.NewReader(""), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "They stay, with their sessions' edit history, task lists and debug logs.") {
		t.Fatalf("result: %v", err)
	}
	for _, kept := range []string{l.Tasks("theirs"), l.FileHistory("theirs")} {
		if !exists(kept) {
			t.Errorf("%s was deleted", kept)
		}
	}
	// What the readable projects name goes.
	for _, gone := range []string{l.Tasks("s1"), l.Tasks("s2"), l.FileHistory("s1"), l.Transcript("/w/other", "s3")} {
		if exists(gone) {
			t.Errorf("%s stays", gone)
		}
	}
}
