package shellenv

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

func bashOrSkip(t *testing.T) Shell {
	t.Helper()
	sh := Detect("", "")
	if sh.Kind != Bash {
		t.Skip("bash is not installed")
	}
	return sh
}

// testEnv is a minimal environment with a private HOME.
func testEnv(home string) []string {
	return []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "USER=tester", "LANG=C"}
}

func run(t *testing.T, argv []string, dir string, env []string) (string, int) {
	t.Helper()
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir, cmd.Env = dir, env
	out, err := cmd.CombinedOutput()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("run: %v", err)
	}
	return string(out), code
}

func TestDetect(t *testing.T) {
	if _, err := os.Stat("/bin/bash"); err != nil {
		t.Skip("no /bin/bash")
	}
	if sh := Detect("", "/bin/bash"); sh.Kind != Bash || sh.Path != "/bin/bash" {
		t.Fatalf("$SHELL=bash: %+v", sh)
	}
	// A shell that is neither bash nor zsh is not used: bash is.
	if sh := Detect("", "/usr/bin/fish"); sh.Kind != Bash {
		t.Fatalf("fish must fall back to bash: %+v", sh)
	}
	if sh := Detect("", "/nonexistent/zsh"); sh.Kind != Bash {
		t.Fatalf("a missing $SHELL must fall back to bash: %+v", sh)
	}
	if sh := Detect("/bin/sh", "/bin/bash"); sh.Path != "/bin/sh" || sh.Kind != Posix {
		t.Fatalf("configured shell wins: %+v", sh)
	}
	if sh := Detect("/nonexistent/shell", "/bin/bash"); sh.Path != "/bin/bash" {
		t.Fatalf("an unusable configured shell is skipped: %+v", sh)
	}
}

// Claude Code 2.1.341's shell search and its "Shell:" value (live,
// docs/cc-parity/captures/cc-2.1.341/shell.txt).
func TestDetectLikeClaudeCode(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	for _, d := range []string{"/bin", "/usr/bin", "/usr/local/bin", "/opt/homebrew/bin"} {
		if _, err := os.Stat(d + "/zsh"); err == nil {
			t.Skip("a zsh is installed: the folder search would find it")
		}
	}
	dir := t.TempDir()
	link := func(name string) string {
		p := filepath.Join(dir, name)
		if err := os.Symlink(bash, p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	zsh, zsh59, mybash := link("zsh"), link("zsh-5.9"), link("mybash2")
	// $SHELL naming bash or zsh is used as it is.
	for _, sh := range []string{zsh, zsh59, mybash} {
		if got := Detect("", sh); got.Path != sh || got.Kind == Posix {
			t.Fatalf("$SHELL=%s: %+v", sh, got)
		}
	}
	if got := Detect("", zsh59).EnvironmentName(zsh59); got != "zsh-5.9" {
		t.Fatalf("name %q", got)
	}
	// No $SHELL, or one that is not bash: zsh on PATH comes first.
	pathDir := t.TempDir()
	if err := os.Symlink(bash, filepath.Join(pathDir, "zsh")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", pathDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, env := range []string{"", "/bin/dash", "/usr/bin/fish"} {
		if got := Detect("", env); got.Path != filepath.Join(pathDir, "zsh") || got.Kind != Zsh {
			t.Fatalf("$SHELL=%q: %+v", env, got)
		}
	}
	got := Detect("", "/bin/dash")
	if name := got.EnvironmentName("/bin/dash"); name != "zsh (login shell: dash)" {
		t.Fatalf("name %q", name)
	}
	// A $SHELL naming bash that is missing prefers bash.
	if got := Detect("", "/opt/nope/bash"); got.Kind != Bash || got.EnvironmentName("/opt/nope/bash") != "bash" {
		t.Fatalf("missing bash: %+v %q", got, got.EnvironmentName("/opt/nope/bash"))
	}
	// The login shell note.
	for _, c := range []struct{ env, want string }{
		{"", "bash"}, {"/bin/bash", "bash"}, {"/bin/dash", "bash (login shell: dash)"},
		{"/usr/bin/zsh", "bash (login shell: zsh)"}, {"/usr/bin/BASH", "bash (login shell: BASH)"},
	} {
		if got := (Shell{Path: "/bin/bash", Kind: Bash}).EnvironmentName(c.env); got != c.want {
			t.Fatalf("$SHELL=%q: %q, want %q", c.env, got, c.want)
		}
	}
}

func TestWrapKeepsExitCodeAndReportsCwd(t *testing.T) {
	for _, sh := range []Shell{bashOrSkip(t), {Path: "/bin/sh", Kind: Posix}} {
		root := t.TempDir()
		if err := os.Mkdir(filepath.Join(root, "sub dir"), 0o755); err != nil {
			t.Fatal(err)
		}
		p, err := Prepare(PrepareOptions{Shell: sh, Command: "cd 'sub dir' && echo hi; (exit 7)", Primary: root, Track: true, TmpDir: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		if out, code := run(t, p.Argv, p.Dir, testEnv(root)); code != 7 || out != "hi\n" {
			t.Fatalf("%s: out=%q code=%d", sh.Kind, out, code)
		}
		if cwd, _, ok := p.Finish(); ok {
			t.Fatalf("%s: a failed command keeps no directory, got %q", sh.Kind, cwd)
		}
		p, err = Prepare(PrepareOptions{Shell: sh, Command: "cd 'sub dir' && echo hi", Primary: root, Track: true, TmpDir: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		out, code := run(t, p.Argv, p.Dir, testEnv(root))
		if code != 0 || out != "hi\n" {
			t.Fatalf("%s: out=%q code=%d", sh.Kind, out, code)
		}
		cwd, reset, ok := p.Finish()
		want, _ := filepath.EvalSymlinks(filepath.Join(root, "sub dir"))
		if !ok || reset || cwd != want {
			t.Fatalf("%s: cwd=%q reset=%v ok=%v, want %q", sh.Kind, cwd, reset, ok, want)
		}
		if _, err := os.Stat(p.cwdFile); !os.IsNotExist(err) {
			t.Fatalf("the report file must be removed")
		}
	}
}

func TestWrapSurvivesExitAndSyntaxErrors(t *testing.T) {
	sh := bashOrSkip(t)
	root := t.TempDir()
	// "exit" inside the command ends the shell before it reports the directory.
	p, _ := Prepare(PrepareOptions{Shell: sh, Command: "mkdir d; cd d; exit 3", Primary: root, Track: true, TmpDir: t.TempDir()})
	if _, code := run(t, p.Argv, p.Dir, testEnv(root)); code != 3 {
		t.Fatalf("exit code %d", code)
	}
	if cwd, _, ok := p.Finish(); ok {
		t.Fatalf("cwd after exit: %q ok=%v", cwd, ok)
	}
	// A syntax error fails the command, not the wrapper.
	p, _ = Prepare(PrepareOptions{Shell: sh, Command: "if then fi (", Primary: root, Track: true, TmpDir: t.TempDir()})
	out, code := run(t, p.Argv, p.Dir, testEnv(root))
	if code == 0 || !strings.Contains(out, "syntax error") {
		t.Fatalf("syntax error: out=%q code=%d", out, code)
	}
	if cwd, reset, ok := p.Finish(); ok {
		t.Fatalf("cwd after a syntax error: %q reset=%v ok=%v", cwd, reset, ok)
	}
}

func TestBashismsNeedBash(t *testing.T) {
	sh := bashOrSkip(t)
	root := t.TempDir()
	cmd := `set -o pipefail; a=(x y z); [[ ${#a[@]} -eq 3 ]] && echo "n=${a[2]}"; false | true; echo "pipe=$?"; source /dev/null && echo sourced`
	p, _ := Prepare(PrepareOptions{Shell: sh, Command: cmd, Primary: root})
	out, code := run(t, p.Argv, p.Dir, testEnv(root))
	if code != 0 || out != "n=z\npipe=1\nsourced\n" {
		t.Fatalf("out=%q code=%d", out, code)
	}
}

func TestCwdOutsideRootsResets(t *testing.T) {
	sh := bashOrSkip(t)
	root, extra, outside := t.TempDir(), t.TempDir(), t.TempDir()
	// Ending outside the roots resets to the primary root.
	p, _ := Prepare(PrepareOptions{Shell: sh, Command: "cd " + Quote(outside), Primary: root, Roots: []string{extra}, Track: true, TmpDir: t.TempDir()})
	run(t, p.Argv, p.Dir, testEnv(root))
	if cwd, reset, ok := p.Finish(); !ok || !reset || cwd != root {
		t.Fatalf("outside: cwd=%q reset=%v ok=%v", cwd, reset, ok)
	}
	// An additional root is inside.
	p, _ = Prepare(PrepareOptions{Shell: sh, Command: "cd " + Quote(extra), Primary: root, Roots: []string{extra}, Track: true, TmpDir: t.TempDir()})
	run(t, p.Argv, p.Dir, testEnv(root))
	if cwd, reset, ok := p.Finish(); !ok || reset || !Within(extra, cwd) {
		t.Fatalf("extra root: cwd=%q reset=%v ok=%v", cwd, reset, ok)
	}
	// A symlink that leads out of the root does not count as inside.
	link := filepath.Join(root, "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	p, _ = Prepare(PrepareOptions{Shell: sh, Command: "cd link", Primary: root, Track: true, TmpDir: t.TempDir()})
	run(t, p.Argv, p.Dir, testEnv(root))
	if _, reset, ok := p.Finish(); !ok || !reset {
		t.Fatalf("symlink escape must reset: reset=%v ok=%v", reset, ok)
	}
	// A carried-over directory that is gone or outside starts in the root.
	for _, cwd := range []string{filepath.Join(root, "gone"), outside, link} {
		p, _ = Prepare(PrepareOptions{Shell: sh, Command: "true", Cwd: cwd, Primary: root})
		if !p.StartReset || p.Dir != root {
			t.Fatalf("carried %s: dir=%q reset=%v", cwd, p.Dir, p.StartReset)
		}
	}
	sub := filepath.Join(root, "sub")
	_ = os.Mkdir(sub, 0o755)
	if p, _ = Prepare(PrepareOptions{Shell: sh, Command: "true", Cwd: sub, Primary: root}); p.StartReset || p.Dir != sub {
		t.Fatalf("carried subdirectory: dir=%q reset=%v", p.Dir, p.StartReset)
	}
}

func TestExportWinsOverSnapshot(t *testing.T) {
	sh := bashOrSkip(t)
	root := t.TempDir()
	snap := filepath.Join(root, "snap.sh")
	_ = os.WriteFile(snap, []byte("export FOO=from-snapshot\nexport BAR=bar\n"), 0o600)
	argv := sh.Argv(WrapOptions{Command: `echo "$FOO $BAR"`, Snapshot: snap, Export: []string{"FOO=it's mine", "bad name=x"}})
	if out, _ := run(t, argv, root, testEnv(root)); out != "it's mine bar\n" {
		t.Fatalf("out=%q", out)
	}
	// A missing snapshot file is not an error.
	argv = sh.Argv(WrapOptions{Command: "echo ok", Snapshot: filepath.Join(root, "missing")})
	if out, code := run(t, argv, root, testEnv(root)); out != "ok\n" || code != 0 {
		t.Fatalf("missing snapshot: out=%q code=%d", out, code)
	}
}

// The shell counts the command's lines from 1 in its messages, whatever
// the prologue holds (Claude Code: `bash: line 1: … command not found`).
func TestCommandLinesCountFromOne(t *testing.T) {
	sh := bashOrSkip(t)
	root := t.TempDir()
	snap := filepath.Join(root, "snap.sh")
	_ = os.WriteFile(snap, []byte("export BAR=bar\n"), 0o600)
	export := []string{"FOO=one\ntwo\nthree", "BAZ=it's"}
	cwd := filepath.Join(root, "cwd")
	for _, tc := range []struct{ cmd, want string }{
		{"nosuchcommand_zz 2>&1", "line 1: nosuchcommand_zz: command not found\n"},
		{"echo a\nnosuchcommand_zz 2>&1", "a\n"},
		{`printf '%s|%s|%s\n' "$FOO" "$BAR" "$BAZ"`, "one\ntwo\nthree|bar|it's\n"},
	} {
		out, _ := run(t, sh.Argv(WrapOptions{Command: tc.cmd, Snapshot: snap, Export: export, CwdFile: cwd}), root, testEnv(root))
		if !strings.HasSuffix(out, tc.want) && !strings.HasPrefix(out, tc.want) {
			t.Errorf("%q: out=%q, want %q", tc.cmd, out, tc.want)
		}
		if strings.Contains(tc.cmd, "\n") && !strings.Contains(out, "line 2: nosuchcommand_zz") {
			t.Errorf("%q: the second line is not line 2: %q", tc.cmd, out)
		}
	}
	if b, err := os.ReadFile(cwd); err != nil || strings.TrimSpace(string(b)) == "" {
		t.Errorf("the exit trap did not write the directory: %q %v", b, err)
	}
}

func newSnap(t *testing.T, home string, timeout time.Duration) *Snapshotter {
	t.Helper()
	return NewSnapshotter(SnapshotOptions{Shell: bashOrSkip(t), Dir: filepath.Join(t.TempDir(), "snap"), Timeout: timeout, Env: testEnv(home), Home: home})
}

func TestSnapshotCapturesAliasesFunctionsAndEnv(t *testing.T) {
	home := t.TempDir()
	rc := `
alias greet='echo hello-from-alias'
myfn() { echo "fn:$1"; }
_completion_helper() { :; }
__kept_helper() { echo kept; }
command_not_found_handle() { echo "hook: $1"; return 127; }
export MY_TOOL_HOME="/opt/my tool"
export PATH="$HOME/bin:$PATH"
shopt -s globstar
`
	if err := os.WriteFile(filepath.Join(home, ".bashrc"), []byte(rc), 0o644); err != nil {
		t.Fatal(err)
	}
	s := newSnap(t, home, 30*time.Second)
	st := s.Refresh(context.Background())
	if st.State != StateReady || st.Mode != ModeInteractive {
		t.Fatalf("status: %+v", st)
	}
	if st.Aliases < 1 || st.Functions < 2 || st.Exports < 2 {
		t.Fatalf("counts: %+v", st)
	}
	path := s.Path(context.Background())
	if path == "" {
		t.Fatal("no snapshot path")
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Fatalf("snapshot mode %v", fi.Mode())
	}
	cmd := `greet; myfn x; __kept_helper; echo "$MY_TOOL_HOME"; case ":$PATH:" in *":$HOME/bin:"*) echo path-ok;; esac; shopt -q globstar && echo globstar; type _completion_helper >/dev/null 2>&1 || echo no-helper`
	out, code := run(t, s.opts.Shell.Argv(WrapOptions{Command: cmd, Snapshot: path}), home, testEnv(home))
	want := "hello-from-alias\nfn:x\nkept\n/opt/my tool\npath-ok\nglobstar\nno-helper\n"
	if code != 0 || out != want {
		t.Fatalf("out=%q code=%d\nwant %q", out, code, want)
	}

	// The hook for a missing command is not captured: the shell reports
	// it itself, as in Claude Code.
	out, code = run(t, s.opts.Shell.Argv(WrapOptions{Command: "nosuchcommand_zz 2>&1", Snapshot: path}), home, testEnv(home))
	if code != 127 || strings.Contains(out, "hook:") || !strings.Contains(out, "line 1: nosuchcommand_zz: command not found") {
		t.Fatalf("a missing command: out=%q code=%d", out, code)
	}

	// A second snapshotter over the same directory adopts the file.
	s2 := NewSnapshotter(SnapshotOptions{Shell: s.opts.Shell, Dir: s.opts.Dir, Env: testEnv(home), Home: home})
	if st2 := s2.Status(); st2.State != StateReady || st2.Aliases != st.Aliases || st2.Mode != ModeInteractive {
		t.Fatalf("adopted: %+v", st2)
	}

	// A newer rc file makes it stale: the old file is served while the
	// new capture runs, then the new alias appears.
	future := time.Now().Add(2 * time.Second)
	_ = os.WriteFile(filepath.Join(home, ".bashrc"), []byte(rc+"alias later='echo later'\n"), 0o644)
	_ = os.Chtimes(filepath.Join(home, ".bashrc"), future, future)
	s.mu.Lock()
	s.lastCheck = time.Time{}
	s.mu.Unlock()
	if s.Path(context.Background()) != path {
		t.Fatal("a stale snapshot must keep being served")
	}
	deadline := time.Now().Add(60 * time.Second)
	for {
		raw, _ := os.ReadFile(path)
		if strings.Contains(string(raw), "alias later=") && !s.Status().Refreshing {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("snapshot not refreshed: %+v", s.Status())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestSnapshotHangingRcFallsBack(t *testing.T) {
	home := t.TempDir()
	// Hangs in every mode: .bashrc for the interactive shell, .profile
	// for the login shell.
	_ = os.WriteFile(filepath.Join(home, ".bashrc"), []byte("sleep 300\n"), 0o644)
	_ = os.WriteFile(filepath.Join(home, ".profile"), []byte(". ~/.bashrc\n"), 0o644)
	s := newSnap(t, home, 700*time.Millisecond)
	s.Start()
	start := time.Now()
	if p := s.Path(context.Background()); p != "" {
		t.Fatalf("a hanging rc file must not yield a snapshot: %s", p)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("Path blocked for %s", d)
	}
	st := s.Refresh(context.Background())
	if st.State != StateFailed || !strings.Contains(st.Error, "timed out") {
		t.Fatalf("status: %+v", st)
	}
	// Later calls return at once.
	start = time.Now()
	if s.Path(context.Background()) != "" || time.Since(start) > time.Second {
		t.Fatalf("a failed snapshot must not be waited for again")
	}
}

func TestSnapshotBrokenRcFallsBackToLoginShell(t *testing.T) {
	home := t.TempDir()
	// The interactive shell dies in .bashrc; the login shell, which does
	// not read it, still yields a snapshot.
	_ = os.WriteFile(filepath.Join(home, ".bashrc"), []byte("exit 3\n"), 0o644)
	_ = os.WriteFile(filepath.Join(home, ".profile"), []byte("export FROM_PROFILE=1\ncase $- in *i*) . ~/.bashrc;; esac\n"), 0o644)
	s := newSnap(t, home, 30*time.Second)
	st := s.Refresh(context.Background())
	if st.State != StateReady || st.Mode != ModeLogin {
		t.Fatalf("status: %+v", st)
	}
	out, _ := run(t, s.opts.Shell.Argv(WrapOptions{Command: `echo "p=$FROM_PROFILE"`, Snapshot: st.Path}), home, testEnv(home))
	if out != "p=1\n" {
		t.Fatalf("out=%q", out)
	}
}

// Claude Code 2.1.354 (D354-83): the snapshot's bash is always a login
// shell, so that /etc/profile.d's `module`, `ml` and `spack` are there,
// and ~/.bashrc is read also when no login file reads it.
func TestSnapshotLoginShellForEveryAccount(t *testing.T) {
	const rc = "rcfn() { echo rc; }\nshopt -q login_shell && login_seen() { echo login; }\n_module_raw() { echo raw; }\n_other() { :; }\n"
	for name, c := range map[string]struct{ rc, profile, want string }{
		"no startup files":      {},
		"only bashrc":           {rc: rc, want: "rc login raw no-other"},
		"profile without it":    {rc: rc, profile: "# not ~/.bashrc\nbpfn() { echo bp; }\n", want: "rc login raw no-other bp"},
		"profile that reads it": {rc: "N=${N:-0}; N=$((N+1)); eval \"times_read() { echo $N; }\"\n", profile: ". ~/.bashrc\n", want: "1"},
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			if c.rc != "" {
				_ = os.WriteFile(filepath.Join(home, ".bashrc"), []byte(c.rc), 0o644)
			}
			if c.profile != "" {
				_ = os.WriteFile(filepath.Join(home, ".bash_profile"), []byte(c.profile), 0o644)
			}
			s := newSnap(t, home, 30*time.Second)
			st := s.Refresh(context.Background())
			if st.State != StateReady || st.Mode != ModeInteractive {
				t.Fatalf("status: %+v", st)
			}
			if c.rc == "" {
				return // /etc/profile.d is the machine's own
			}
			out, _ := run(t, s.opts.Shell.Argv(WrapOptions{Command: `for f in rcfn login_seen _module_raw bpfn times_read; do declare -F $f >/dev/null && $f; done; declare -F _other >/dev/null || [ -n "$(declare -F times_read)" ] || echo no-other`, Snapshot: st.Path}), home, testEnv(home))
			got := strings.Fields(out)
			sort.Strings(got)
			want := strings.Fields(c.want)
			sort.Strings(want)
			if strings.Join(got, " ") != strings.Join(want, " ") {
				t.Fatalf("got %q, want %q", got, want)
			}
		})
	}
}

// A file left by an sxh that captured less is captured again.
func TestSnapshotOfAnOlderFormatIsStale(t *testing.T) {
	home := t.TempDir()
	s := newSnap(t, home, 30*time.Second)
	st := s.Refresh(context.Background())
	raw, err := os.ReadFile(st.Path)
	if err != nil {
		t.Fatal(err)
	}
	stale := func() bool {
		n := NewSnapshotter(SnapshotOptions{Shell: s.opts.Shell, Dir: s.opts.Dir, Env: testEnv(home), Home: home})
		n.mu.Lock()
		defer n.mu.Unlock()
		if n.st.State != StateReady {
			t.Fatalf("not adopted: %+v", n.st)
		}
		return n.staleLocked()
	}
	if stale() {
		t.Fatal("this format is stale")
	}
	_ = os.WriteFile(st.Path, []byte(strings.Replace(string(raw), "format=2 ", "", 1)), 0o600)
	if !stale() {
		t.Fatal("the older format is not stale")
	}
}

func TestSnapshotDisabledAndPosix(t *testing.T) {
	s := NewSnapshotter(SnapshotOptions{Shell: Shell{Path: "/bin/sh", Kind: Posix}, Dir: t.TempDir()})
	if s.Status().State != StateUnsupported || s.Path(context.Background()) != "" {
		t.Fatalf("posix: %+v", s.Status())
	}
	s = NewSnapshotter(SnapshotOptions{Shell: Shell{Path: "/bin/bash", Kind: Bash}, Dir: t.TempDir(), Disabled: true})
	s.Start()
	if s.Status().State != StateDisabled || s.Path(context.Background()) != "" {
		t.Fatalf("disabled: %+v", s.Status())
	}
}

func TestFilterClientEnv(t *testing.T) {
	got, err := FilterClientEnv(map[string]string{
		"PATH": "/venv/bin::relative/bin:/usr/bin/", "VIRTUAL_ENV": "/venv", "LC_ALL": "C.UTF-8",
		"SECRET_TOKEN": "x", "MY_EXTRA": "1", "PYTHONPATH": "/x",
	}, []string{"MY_EXTRA"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Env["PATH"] != "/venv/bin:/usr/bin" || got.Env["VIRTUAL_ENV"] != "/venv" || got.Env["LC_ALL"] != "C.UTF-8" || got.Env["MY_EXTRA"] != "1" {
		t.Fatalf("accepted: %v", got.Env)
	}
	if strings.Join(got.Ignored, ",") != "PYTHONPATH,SECRET_TOKEN" {
		t.Fatalf("ignored: %v", got.Ignored)
	}
	for _, k := range []string{"LD_PRELOAD", "LD_LIBRARY_PATH", "DYLD_INSERT_LIBRARIES", "BASH_ENV", "ENV", "PROMPT_COMMAND", "BASH_FUNC_x%%", "NODE_OPTIONS", "HOME", "bad-name", "GIT_SSH_COMMAND"} {
		if _, err := FilterClientEnv(map[string]string{"PATH": "/usr/bin", k: "v"}, []string{k}); err == nil {
			t.Fatalf("%s must be refused", k)
		}
	}
	if _, err := FilterClientEnv(map[string]string{"LANG": "a\x00b"}, nil); err == nil {
		t.Fatal("NUL must be refused")
	}
	if _, err := FilterClientEnv(map[string]string{"LANG": strings.Repeat("x", MaxClientEnvValue+1)}, nil); err == nil {
		t.Fatal("an oversized value must be refused")
	}
	le := LaunchEnv([]string{"PATH=/a:/b", "LD_PRELOAD=/x.so", "VIRTUAL_ENV=/v", "API_KEY=secret", "LC_CTYPE=C", "EMPTY="})
	if len(le) != 3 || le["PATH"] != "/a:/b" || le["VIRTUAL_ENV"] != "/v" || le["LC_CTYPE"] != "C" {
		t.Fatalf("LaunchEnv: %v", le)
	}
	if DecodeEnv(EncodeEnv(le))["VIRTUAL_ENV"] != "/v" || EncodeEnv(nil) != "" || DecodeEnv("{bad") != nil {
		t.Fatal("encode/decode")
	}
}

// TestSnapshotCloseKillsTheCapture: a daemon that stops while its rc
// files still run leaves no shell behind, and nothing captures after.
func TestSnapshotCloseKillsTheCapture(t *testing.T) {
	home := t.TempDir()
	marker := filepath.Join(home, "still-running")
	_ = os.WriteFile(filepath.Join(home, ".bashrc"), []byte("sleep 2; touch "+marker+"\n"), 0o644)
	s := newSnap(t, home, 60*time.Second)
	s.Start()
	time.Sleep(200 * time.Millisecond)
	start := time.Now()
	s.Close(5 * time.Second)
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("Close waited %s", d)
	}
	if st := s.Status(); st.State == StateCapturing || st.State == StateReady {
		t.Fatalf("status after Close: %+v", st)
	}
	time.Sleep(2500 * time.Millisecond)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the capture's shell outlived Close")
	}
	start = time.Now()
	if st := s.Refresh(context.Background()); time.Since(start) > time.Second || st.State == StateReady {
		t.Fatalf("Refresh after Close: %+v", st)
	}
	if old, _ := filepath.Glob(filepath.Join(s.opts.Dir, "capture-*")); len(old) != 0 {
		t.Fatalf("capture directories left: %v", old)
	}
}
