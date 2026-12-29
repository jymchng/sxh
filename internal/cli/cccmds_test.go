package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/cli/cmdline"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/version"
	"github.com/sxh-io/sxh/pkg/client"
)

// CONF-44: every Claude Code 2.1.337 command exists under its name, with
// its aliases (study 1.1).
func TestTreeHasClaudeCodeCommands(t *testing.T) {
	names := map[string]*cmdline.Command{}
	for _, c := range Tree() {
		names[c.Name] = c
		for _, a := range c.Aliases {
			names[a] = c
		}
	}
	for _, n := range []string{"accept-program", "auth", "auto-mode", "doctor", "gateway", "import", "install",
		"logs", "plugin", "plugins", "purge", "respawn", "rm", "setup-token", "stop", "kill", "ultrareview",
		"update", "upgrade"} {
		if names[n] == nil {
			t.Errorf("no command %q", n)
		}
	}
	// Claude Code 2.1.337 removed `claude config`. sxh has `sxh config`
	// as a command of its own (owner decision 2026-12-12, D22; a marked
	// difference, docs/differences-from-cc.md §4d): it is listed with
	// sxh's commands below, and must say so in its summary.
	for _, own := range []string{"config", "daemon", "session", "turn", "events", "worker", "permission", "message", "peers", "memory", "instructions", "profile", "version"} {
		if c := names[own]; c == nil || !strings.HasSuffix(c.Summary, "(sxh only)") {
			t.Errorf("own command %q is not marked (sxh only)", own)
		}
	}
}

func run(t *testing.T, c *cmdline.Command, args ...string) (*cmdline.Parsed, error) {
	t.Helper()
	root := &cmdline.Command{Name: "sxh", Commands: []*cmdline.Command{c}}
	return root.Parse(append([]string{c.Name}, args...))
}

// CONF-45: unavailable services answer with one line and status 1, and
// take Claude Code's options.
func TestUnavailableCommands(t *testing.T) {
	for _, c := range []struct {
		cmd  *cmdline.Command
		args []string
	}{
		{gatewayCommand(), []string{"--check", "config", "--config", "g.yaml"}},
		{importCommand(), []string{"codex", "--dry-run", "--yes=abc"}},
		{setupTokenCommand(), nil},
		{ultrareviewCommand(), []string{"123", "--json", "--timeout", "5", "--trust-workspace"}},
	} {
		p, err := run(t, c.cmd, c.args...)
		if err != nil {
			t.Fatalf("%s %q: %v", c.cmd.Name, c.args, err)
		}
		if code := p.Command.Run(p); code != 1 {
			t.Errorf("%s: exit %d", c.cmd.Name, code)
		}
	}
}

func TestAcceptProgram(t *testing.T) {
	p, _ := run(t, acceptProgramCommand())
	if p.Command.Run(p) != 0 {
		t.Error("accept-program without a path should exit 0")
	}
	p, _ = run(t, acceptProgramCommand(), "/usr/bin/git")
	if p.Command.Run(p) != 1 {
		t.Error("accept-program with a path should exit 1")
	}
	if _, err := run(t, acceptProgramCommand(), "a", "b"); err == nil {
		t.Error("two paths accepted")
	}
}

// CONF-46: purge deletes a project's files, history lines and
// ~/.sxh.json entry, and nothing of other projects.
func TestPurgeProject(t *testing.T) {
	home := t.TempDir()
	t.Setenv(sxhhome.EnvDir, home)
	purgeDial = func(context.Context) (*client.Client, error) { return nil, errors.New("no daemon") }
	t.Cleanup(func() { purgeDial = func(ctx context.Context) (*client.Client, error) { return connect(ctx) } })
	l := sxhhome.Default()
	proj, other := "/w/app", "/w/other"
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(l.Project(proj), 0o700))
	must(os.WriteFile(l.Transcript(proj, "s1"), []byte("{}\n"), 0o600))
	must(os.MkdirAll(l.Project(other), 0o700))
	must(os.MkdirAll(l.Tasks("s1"), 0o700))
	must(os.MkdirAll(l.FileHistory("s1"), 0o700))
	hist := fmt.Sprintf(`{"display":"a","project":%q}`+"\n"+`{"display":"b","project":%q}`+"\n", proj, other)
	must(os.WriteFile(l.History(), []byte(hist), 0o600))
	must(os.WriteFile(l.GlobalFile(), []byte(fmt.Sprintf(`{"keep":1,"projects":{%q:{},%q:{}}}`, proj, other)), 0o600))

	var out bytes.Buffer
	p, _ := run(t, purgeCommand(), proj, "--dry-run")
	if err := purge(context.Background(), p, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Purge plan for /w/app:", "  dir:    " + l.Project(proj) + "\n           project transcripts (.jsonl)\n",
		"  dir:    " + l.Tasks("s1") + "\n           tasks for session s1\n", "  filter: " + l.History() + "\n", "  config: projects[\"/w/app\"]\n           project entry in ", "file edit history for session s1", "1 prompt(s) typed in this project", `projects["/w/app"]`, "Dry run: 5 item(s) would be deleted."} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("plan lacks %q:\n%s", want, out.String())
		}
	}
	// Declined: nothing deleted.
	out.Reset()
	p, _ = run(t, purgeCommand(), proj)
	// Claude Code 2.1.358: "item(s)" in the question; the refusal goes
	// to stderr with status 1.
	err := purge(context.Background(), p, strings.NewReader("n\n"), &out)
	if err == nil || err.Error() != "Stopped. Nothing was deleted." || report(io.Discard, err) != 1 || !exists(l.Project(proj)) ||
		!strings.HasSuffix(out.String(), "Delete 5 item(s) for /w/app from this computer? This can't be undone. [y/N] ") {
		t.Fatalf("declined purge: %v\n%s", err, out.String())
	}
	out.Reset()
	p, _ = run(t, purgeCommand(), proj, "-y")
	must(purge(context.Background(), p, strings.NewReader(""), &out))
	if !strings.Contains(out.String(), "Deleted:\n  session task lists\n  session file edit history\n  project transcripts (.jsonl)\n  project entry in ") ||
		!strings.Contains(out.String(), "  1 prompt(s) typed in this project\nPurged 5 items for /w/app.") {
		t.Fatalf("purge: %s", out.String())
	}
	if exists(l.Project(proj)) || exists(l.Tasks("s1")) || exists(l.FileHistory("s1")) || !exists(l.Project(other)) {
		t.Fatal("purge deleted the wrong folders")
	}
	if b, _ := os.ReadFile(l.History()); strings.Contains(string(b), proj) || !strings.Contains(string(b), other) {
		t.Fatalf("history after purge: %s", b)
	}
	var g map[string]any
	b, _ := os.ReadFile(l.GlobalFile())
	must(json.Unmarshal(b, &g))
	if ps := g["projects"].(map[string]any); len(ps) != 1 || ps[other] == nil || g["keep"] == nil {
		t.Fatalf(".sxh.json after purge: %s", b)
	}
	// Nothing left.
	out.Reset()
	if err := purge(context.Background(), p, strings.NewReader(""), &out); err == nil || !strings.HasPrefix(err.Error(), "No sxh project data found for /w/app under ") {
		t.Fatalf("second purge: %v %s", err, out.String())
	}
	// Claude Code's refusals.
	p, _ = run(t, purgeCommand(), proj, "--all")
	if err := purge(context.Background(), p, nil, &out); err == nil || err.Error() != "Use either a path or --all, not both." {
		t.Fatalf("path and --all: %v", err)
	}
	p, _ = run(t, purgeCommand(), "--all", "-i")
	if err := purge(context.Background(), p, nil, &out); err == nil || err.Error() != "-i/--interactive doesn't work with --all." {
		t.Fatalf("--all -i: %v", err)
	}
}

func tarball(t *testing.T, top string, files map[string]string) []byte {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for name, body := range files {
		_ = tw.WriteHeader(&tar.Header{Name: top + "/" + name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg})
		_, _ = tw.Write([]byte(body))
	}
	_ = tw.Close()
	_ = zw.Close()
	return buf.Bytes()
}

// CONF-47: install and update fetch the release for this machine, check
// its checksum and replace sxh and sxh-daemon side by side.
func TestInstallAndUpdate(t *testing.T) {
	const latest = "99.0.0"
	name := fmt.Sprintf("sxh_%s_%s_%s", latest, runtime.GOOS, runtime.GOARCH)
	archive := tarball(t, name, map[string]string{"sxh": "new sxh", "sxh-daemon": "new daemon"})
	sum := sha256.Sum256(archive)
	bad := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			http.Redirect(w, r, "/releases/tag/v"+latest, http.StatusFound)
		case "/releases/download/v" + latest + "/" + name + ".tar.gz":
			_, _ = w.Write(archive)
		case "/releases/download/v" + latest + "/checksums.txt":
			s := hex.EncodeToString(sum[:])
			if bad {
				s = strings.Repeat("0", 64)
			}
			fmt.Fprintf(w, "%s  %s.tar.gz\n", s, name)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	t.Setenv("SXH_DOWNLOAD_BASE", srv.URL+"/releases")
	dir := t.TempDir()
	installDir = func() (string, error) { return dir, nil }

	var out bytes.Buffer
	if err := updateRun(&out, nil); err != nil {
		t.Fatalf("update: %v", err)
	}
	if !strings.Contains(out.String(), "Current version: "+version.String()) || !strings.Contains(out.String(), "Successfully updated from "+version.String()+" to version "+latest) {
		t.Fatalf("update output:\n%s", out.String())
	}
	for bin, want := range map[string]string{"sxh": "new sxh", "sxh-daemon": "new daemon"} {
		if b, _ := os.ReadFile(filepath.Join(dir, bin)); string(b) != want {
			t.Errorf("%s = %q", bin, b)
		}
	}
	// A wrong checksum installs nothing.
	bad = true
	_ = os.Remove(filepath.Join(dir, "sxh"))
	p, _ := run(t, installCommand(), "latest")
	if err := installDo(&out, p); err == nil || !strings.Contains(err.Error(), "checksum mismatch") || exists(filepath.Join(dir, "sxh")) {
		t.Fatalf("bad checksum: %v", err)
	}
	// Claude Code 2.1.358: a failure is printed on stdout under a
	// heading, with status 1 and nothing on stderr.
	p, _ = run(t, installCommand(), "nonsense")
	out.Reset()
	err := installRun(&out, p)
	var stderr bytes.Buffer
	if code := report(&stderr, err); code != 1 || stderr.Len() != 0 ||
		out.String() != "\nChecking installation…\n✘ Couldn't install sxh\n\nInvalid channel: nonsense. Use 'latest' or 'stable'\n\n\nTry running with --force to override checks\n" {
		t.Fatalf("bad target (exit %d, stderr %q): %q", code, stderr.String(), out.String())
	}
	if !newer("0.1.10", "0.1.9") || newer("0.1.9", "0.1.9") || newer("0.1.8", "0.1.9") {
		t.Error("newer")
	}
}

// S346-28 (Claude Code 2.1.346): an update run inside a session says how
// that session gets the new version, in Claude Code's words; outside a
// session it names the daemon restart.
func TestUpdateRestartNotice(t *testing.T) {
	env := map[string]string{}
	old := sessionGetenv
	sessionGetenv = func(k string) string { return env[k] }
	defer func() { sessionGetenv = old }()
	var out bytes.Buffer
	restartNotice(&out)
	if got := out.String(); got != "A running sxh-daemon restarts onto the new version once no turn is running (sxh daemon restart does it now)\n" {
		t.Fatalf("outside a session: %q", got)
	}
	for _, k := range []string{"SXH_SESSION_ID", "CLAUDE_CODE_SESSION_ID"} {
		env = map[string]string{k: "ses_45ad3788904b2fa78e32afcf"}
		out.Reset()
		restartNotice(&out)
		if got := out.String(); got != "After updating, restart this background session from another terminal (may end running work): sxh respawn 45ad3788\n" {
			t.Fatalf("%s: %q", k, got)
		}
	}
}

// rm's help is Claude Code's hand-written page; its options parse.
func TestRmParsesItsOptions(t *testing.T) {
	p, err := run(t, rmCommand(), "--help")
	if err != nil || !p.Command.Raw {
		t.Fatalf("%v", err)
	}
	if !strings.HasPrefix(p.Command.Text, "Usage: sxh rm <id> [--discard-unpushed") {
		t.Fatalf("rm help: %q", p.Command.Text)
	}
	if p.Command.Run(p) != 0 {
		t.Error("rm --help should exit 0")
	}
}

// Claude Code 2.1.345 and 2.1.346 (D345-23, D346-29): a project folder
// that is a link is left with what lies behind it, a folder that cannot
// be read is listed, and both end purge with status 1; the rest of the
// project's data is deleted.
func TestPurgeLinkedAndUnreadableFolders(t *testing.T) {
	home := t.TempDir()
	t.Setenv(sxhhome.EnvDir, home)
	purgeDial = func(context.Context) (*client.Client, error) { return nil, errors.New("no daemon") }
	var notes bytes.Buffer
	purgeStderr = &notes
	t.Cleanup(func() {
		purgeDial = func(ctx context.Context) (*client.Client, error) { return connect(ctx) }
		purgeStderr = os.Stderr
	})
	l := sxhhome.Default()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// A linked project folder.
	proj := "/w/linked"
	behind := filepath.Join(t.TempDir(), "elsewhere")
	must(os.MkdirAll(behind, 0o700))
	must(os.WriteFile(filepath.Join(behind, "s1.jsonl"), []byte("{}\n"), 0o600))
	must(os.MkdirAll(l.Projects(), 0o700))
	must(os.Symlink(behind, l.Project(proj)))
	must(os.MkdirAll(l.FileHistory("s1"), 0o700))
	var out bytes.Buffer
	p, _ := run(t, purgeCommand(), proj, "--dry-run")
	must(purge(context.Background(), p, strings.NewReader(""), &out))
	if !strings.Contains(out.String(), "Dry run: 2 item(s) would be deleted.") {
		t.Fatalf("dry run: %s", out.String())
	}
	out.Reset()
	p, _ = run(t, purgeCommand(), proj, "-y")
	err := purge(context.Background(), p, strings.NewReader(""), &out)
	want := "Couldn't delete 1 item:\n  project transcripts (.jsonl)\n    " + l.Project(proj) +
		" is a link, so it was left. Another project may use the folder behind it. Delete only what this project saved there, then remove the link if this message stays."
	if err == nil || err.Error() != want {
		t.Fatalf("linked folder: %v", err)
	}
	if report(io.Discard, err) != 1 {
		t.Fatal("exit status is not 1")
	}
	if !strings.Contains(out.String(), "Deleted:\n  session file edit history\n") || strings.Contains(out.String(), "Purged") {
		t.Fatalf("output: %s", out.String())
	}
	if !exists(filepath.Join(behind, "s1.jsonl")) || !isLink(l.Project(proj)) || exists(l.FileHistory("s1")) {
		t.Fatal("the link or what lies behind it was touched, or the session's history stayed")
	}
	must(os.Remove(l.Project(proj)))

	// --all: the linked entry stays, the others go.
	must(os.Symlink(behind, filepath.Join(l.Projects(), "-linked")))
	must(os.MkdirAll(filepath.Join(l.Projects(), "-plain"), 0o700))
	out.Reset()
	p, _ = run(t, purgeCommand(), "--all", "-y")
	err = purge(context.Background(), p, strings.NewReader(""), &out)
	if err == nil || !strings.Contains(err.Error(), filepath.Join(l.Projects(), "-linked")+" is a link, so it was left. Delete what sxh saved behind it, then remove the link if this message stays.") {
		t.Fatalf("--all with a link: %v", err)
	}
	if exists(filepath.Join(l.Projects(), "-plain")) || !exists(filepath.Join(behind, "s1.jsonl")) {
		t.Fatal("--all deleted behind the link or kept the plain folder")
	}
	must(os.Remove(filepath.Join(l.Projects(), "-linked")))

	// A folder that cannot be read.
	if os.Geteuid() == 0 {
		return // root reads everything
	}
	proj = "/w/closed"
	must(os.MkdirAll(l.Project(proj), 0o700))
	must(os.WriteFile(l.Transcript(proj, "s2"), []byte("{}\n"), 0o600))
	must(os.WriteFile(l.History(), []byte(fmt.Sprintf(`{"display":"a","project":%q}`+"\n", proj)), 0o600))
	must(os.Chmod(l.Project(proj), 0))
	t.Cleanup(func() { _ = os.Chmod(l.Project(proj), 0o700) })
	why := "Couldn't read the transcripts in " + l.Project(proj) + ": permission denied, or another program has the file open (EACCES). They stay, with their sessions' edit history, task lists and debug logs. Fix the cause and run the command again."
	out.Reset()
	notes.Reset()
	p, _ = run(t, purgeCommand(), proj, "--dry-run")
	must(purge(context.Background(), p, strings.NewReader(""), &out))
	if !strings.Contains(notes.String(), why) || !strings.Contains(out.String(), "Dry run: 1 item(s) would be deleted.") {
		t.Fatalf("dry run: %s / %s", notes.String(), out.String())
	}
	out.Reset()
	p, _ = run(t, purgeCommand(), proj, "-y")
	err = purge(context.Background(), p, strings.NewReader(""), &out)
	if err == nil || err.Error() != "Couldn't delete 1 item:\n  project transcripts (.jsonl) and memory/\n    "+why {
		t.Fatalf("unreadable folder: %v", err)
	}
	if !strings.Contains(out.String(), "Deleted:\n  1 prompt(s) typed in this project\n") {
		t.Fatalf("output: %s", out.String())
	}
}
