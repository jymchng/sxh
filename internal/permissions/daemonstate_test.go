package permissions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// PERM-20: the daemon's own state is never written by a tool.

func daemonFixture(t *testing.T) (st *DaemonState, data, run, work string) {
	t.Helper()
	base := t.TempDir()
	data, run, work = filepath.Join(base, "data"), filepath.Join(base, "rt", "ab12cd34"), filepath.Join(base, "work")
	for _, d := range []string{filepath.Join(data, "shell"), run, work} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	st = NewDaemonState(
		[]string{run, filepath.Join(data, "run"), filepath.Join(data, "shell")},
		[]string{filepath.Join(data, "sxh.pid"), filepath.Join(data, "sxh.db"), filepath.Join(data, "http.token")},
		filepath.Join(data, "shell", "output"),
	)
	return st, data, run, work
}

func TestDaemonStateReason(t *testing.T) {
	st, data, run, work := daemonFixture(t)
	refused := []string{
		filepath.Join(run, "sxh.sock"),
		run, // the folder itself
		filepath.Join(data, "run", "x"),
		filepath.Join(data, "shell", "snapshot.sh"),
		filepath.Join(data, "sxh.pid"),
		filepath.Join(data, "http.token"),
		filepath.Join(work, "..", "data", "sxh.db"), // not clean
	}
	for _, p := range refused {
		if st.Reason(p, work, "") == "" {
			t.Errorf("%s: not refused", p)
		}
	}
	allowed := []string{
		filepath.Join(work, "main.go"),
		filepath.Join(data, "memory", "note.md"), // user data, not daemon state
		filepath.Join(data, "sxh.pid.bak"),
		filepath.Join(data, "shell", "output", "ses-1", "cmd.log"), // saved output: open
		run + "x", // a sibling whose name starts the same
		"main.go",
	}
	for _, p := range allowed {
		if why := st.Reason(p, work, ""); why != "" {
			t.Errorf("%s: refused: %s", p, why)
		}
	}
	// The reason names the folder, says why, and what a person can do.
	why := st.Reason(filepath.Join(run, "sxh.sock"), work, "")
	for _, want := range []string{"in, or leads into", run, "tools cannot write", "sxh daemon status"} {
		if !strings.Contains(why, want) {
			t.Errorf("reason %q lacks %q", why, want)
		}
	}
	var none *DaemonState
	if none.Reason(run, work, "") != "" {
		t.Error("nil state refuses")
	}
}

func TestDaemonStateThroughLinksAndRelativePaths(t *testing.T) {
	st, data, run, work := daemonFixture(t)
	// A link in the workspace that leads into the runtime directory.
	if err := os.Symlink(run, filepath.Join(work, "innocent")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	if st.Reason("innocent/sxh.sock", work, "") == "" {
		t.Error("relative path through a link into the runtime dir is not refused")
	}
	if st.Reason(filepath.Join(work, "innocent", "new", "deep.txt"), work, "") == "" {
		t.Error("missing path below a link into the runtime dir is not refused")
	}
	// A link to a state file.
	if err := os.WriteFile(filepath.Join(data, "sxh.pid"), []byte("1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(data, "sxh.pid"), filepath.Join(work, "pid")); err != nil {
		t.Fatal(err)
	}
	if st.Reason("pid", work, "") == "" {
		t.Error("link to the pid file is not refused")
	}
	// The protected directory itself reached through a link (the state
	// was built from the linked spelling).
	alias := filepath.Join(filepath.Dir(work), "alias")
	if err := os.Symlink(data, alias); err != nil {
		t.Fatal(err)
	}
	st2 := NewDaemonState([]string{filepath.Join(alias, "shell")}, nil)
	if st2.Reason(filepath.Join(data, "shell", "s.sh"), work, "") == "" {
		t.Error("real path of a protected dir named through a link is not refused")
	}
	// Home-relative.
	if st.Reason("~/data/sxh.db", work, filepath.Dir(data)) == "" {
		t.Error("~/ path is not refused")
	}
}

func TestEvaluateDeniesDaemonStateInEveryMode(t *testing.T) {
	st, data, run, work := daemonFixture(t)
	sock := filepath.Join(run, "sxh.sock")
	// Even an allow rule naming exactly the path does not lift it.
	rs := RuleSet{Default: Allow, Session: []PolicyRule{
		{ID: "s", Source: SourceSession, ToolPattern: "edit_file", ResourcePattern: sock, Effect: Allow},
		{ID: "all", Source: SourceSession, ToolPattern: "*", ResourcePattern: "*", Effect: Allow},
	}}
	mk := func(m Mode, tool string, fx []string, res string) Query {
		qq := q(m, tool, fx, res)
		qq.WorkspaceRoot, qq.Daemon = work, st
		return qq
	}
	for _, m := range []Mode{ModeDefault, ModeAcceptEdits, ModePlan, ModeDontAsk, ModeBypass} {
		v := Evaluate(mk(m, "edit_file", writeFx, sock), rs)
		if v.Effect != Deny || v.Source != SourceProtected || !strings.Contains(v.Reason, run) {
			t.Errorf("mode %s edit_file: %+v", m, v)
		}
	}
	for _, cmd := range []string{
		"echo x > " + filepath.Join(data, "sxh.pid"),
		"rm -rf " + run,
		"cd /tmp && cp evil.sh " + filepath.Join(data, "shell", "snapshot.sh"),
		"ln -sf /tmp/evil " + sock,
		"tee " + filepath.Join(data, "http.token"),
	} {
		if v := Evaluate(mk(ModeBypass, "execute_shell", shellFx, cmd), rs); v.Effect != Deny || v.Source != SourceProtected {
			t.Errorf("shell %q: %+v", cmd, v)
		}
	}
	// sed edits only with -i.
	snap := filepath.Join(data, "shell", "snapshot.sh")
	if v := Evaluate(mk(ModeBypass, "execute_shell", shellFx, "sed -n '1,5p' "+snap), rs); v.Effect != Allow {
		t.Errorf("sed -n (read): %+v", v)
	}
	if v := Evaluate(mk(ModeBypass, "execute_shell", shellFx, "sed -i s/a/b/ "+snap), rs); v.Effect != Deny {
		t.Errorf("sed -i: %+v", v)
	}
	// Saved output stays writable, but not as a way out through a link.
	out := filepath.Join(data, "shell", "output")
	if err := os.MkdirAll(out, 0o700); err != nil {
		t.Fatal(err)
	}
	if v := Evaluate(mk(ModeBypass, "execute_shell", shellFx, "rm "+filepath.Join(out, "old.log")), rs); v.Effect != Allow {
		t.Errorf("rm of saved output: %+v", v)
	}
	if err := os.Symlink(run, filepath.Join(out, "escape")); err == nil {
		if v := Evaluate(mk(ModeBypass, "edit_file", writeFx, filepath.Join(out, "escape", "sxh.sock")), rs); v.Effect != Deny {
			t.Errorf("link out of the open folder: %+v", v)
		}
	}
	// Reading and unrelated writes are untouched.
	if v := Evaluate(mk(ModeBypass, "execute_shell", shellFx, "ls "+run), rs); v.Effect != Allow {
		t.Errorf("ls of the runtime dir: %+v", v)
	}
	if v := Evaluate(mk(ModeBypass, "edit_file", writeFx, filepath.Join(work, "a.go")), rs); v.Effect != Allow {
		t.Errorf("workspace edit: %+v", v)
	}
	if v := Evaluate(mk(ModeBypass, "read_file", readFx, sock), rs); v.Effect != Allow {
		t.Errorf("read: %+v", v)
	}
	// Without daemon paths the query behaves as before.
	qq := q(ModeBypass, "edit_file", writeFx, sock)
	if v := Evaluate(qq, rs); v.Effect != Allow {
		t.Errorf("no daemon state: %+v", v)
	}
}
