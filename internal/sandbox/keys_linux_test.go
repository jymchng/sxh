//go:build linux

package sandbox

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// PERM-17: the file-system keys of Claude Code's sandbox settings.
// denyRead hides a directory and a file, allowRead opens a path inside
// a denied directory again, and an unset variable is gone.
func TestBubblewrapDenyAndAllowRead(t *testing.T) {
	b := backendOrSkip(t)
	base := t.TempDir()
	root := filepath.Join(base, "root")
	secrets := filepath.Join(root, "secrets")
	for _, d := range []string{filepath.Join(secrets, "open"), filepath.Join(base, "outside", "keep")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{
		filepath.Join(secrets, "key"):                   "k3y",
		filepath.Join(secrets, "open", "pub"):           "public",
		filepath.Join(root, "token"):                    "t0ken",
		filepath.Join(base, "outside", "keep", "notes"): "notes",
		filepath.Join(base, "outside", "private"):       "pr1vate",
	}
	for p, body := range files {
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(base, "outside")
	script := strings.Join([]string{
		"cat " + secrets + "/key 2>/dev/null || echo dir-denied",
		"cat " + secrets + "/open/pub",
		"echo more >> " + secrets + "/open/pub && echo reopened-writable",
		"echo x > " + secrets + "/new 2>/dev/null || echo denied-dir-read-only",
		"test -s " + root + "/token || echo file-denied",
		"cat " + outside + "/private 2>/dev/null || echo outside-denied",
		"cat " + outside + "/keep/notes",
		"echo x >> " + outside + "/keep/notes 2>/dev/null || echo reopened-read-only",
		"echo \"gone=[${SXH_T_SECRET-unset}] kept=[$SXH_T_KEPT]\"",
	}, "; ")
	w, err := b.Wrap(Spec{
		Argv: []string{"/bin/sh", "-c", script}, WriteDirs: []string{root},
		DenyRead:  []string{secrets, filepath.Join(root, "token"), outside},
		AllowRead: []string{filepath.Join(secrets, "open"), filepath.Join(outside, "keep")},
		UnsetEnv:  []string{"SXH_T_SECRET"},
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := run(t, w, "SXH_T_SECRET=s3cret", "SXH_T_KEPT=yes")
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for _, want := range []string{
		"dir-denied", "public", "reopened-writable", "denied-dir-read-only", "file-denied", "outside-denied", "notes",
		"reopened-read-only", "gone=[unset] kept=[yes]",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	for _, secret := range []string{"k3y", "t0ken", "pr1vate", "s3cret"} {
		if strings.Contains(out, secret) {
			t.Errorf("%q was readable:\n%s", secret, out)
		}
	}
	if got, _ := os.ReadFile(filepath.Join(secrets, "open", "pub")); string(got) != "publicmore\n" {
		t.Errorf("write to the reopened path did not land on the host: %q", got)
	}
}

// sandbox.filesystem.disabled: no file-system isolation, but the hidden
// paths (the daemon's state) stay hidden and the network stays closed.
func TestBubblewrapFilesystemDisabled(t *testing.T) {
	b := backendOrSkip(t)
	base := t.TempDir()
	outside, hidden := filepath.Join(base, "outside"), filepath.Join(base, "hidden")
	for _, d := range []string{outside, hidden} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(hidden, "secret"), []byte("s3cret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "denied"), []byte("still-readable"), 0o600); err != nil {
		t.Fatal(err)
	}
	script := "echo x > " + outside + "/f && echo outside-write-ok; cat " + hidden + "/secret 2>/dev/null || echo hidden-unreadable; cat " + outside + "/denied"
	self, _ := os.Executable()
	w, err := b.Wrap(Spec{
		Argv: []string{"/bin/sh", "-c", script + "; " + self + " dial 1.1.1.1:53"}, NoFilesystem: true,
		HideDirs: []string{hidden}, DenyRead: []string{filepath.Join(outside, "denied")}, GuardDirs: []string{filepath.Join(outside, "guard")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Guards) != 0 {
		t.Errorf("guards without file-system isolation: %v", w.Guards)
	}
	out, err := run(t, w, "SXH_SANDBOX_TEST_HELPER=1")
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for _, want := range []string{"outside-write-ok", "hidden-unreadable", "still-readable", "dial failed"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if _, err := os.Stat(filepath.Join(outside, "f")); err != nil {
		t.Errorf("the write did not land on the host: %v", err)
	}
}

// sandbox.network.allowAllUnixSockets: no seccomp filter, so a Unix
// socket the command can see is reachable.
func TestBubblewrapAllowAllUnixSockets(t *testing.T) {
	b := backendOrSkip(t)
	if !b.impl.(*bubblewrap).seccomp {
		t.Skipf("no seccomp filter here: %v", b.Status().Warnings)
	}
	dir, err := os.MkdirTemp("", "sxhsb")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "s.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	self, _ := os.Executable()
	w, err := b.Wrap(Spec{Argv: []string{self, "unix", sock}, AllowAllUnixSockets: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(w.Argv, " "), seccompArg) {
		t.Fatalf("the filter is installed: %v", w.Argv)
	}
	if out, _ := run(t, w, "SXH_SANDBOX_TEST_HELPER=1"); !strings.Contains(out, "unix ok") {
		t.Fatalf("Unix socket with allowAllUnixSockets: %s", out)
	}
}

// enableWeakerNestedSandbox and allowNestedUserNamespaces: the host's
// /proc is bound and user namespaces are not disabled.
func TestBubblewrapWeakerArguments(t *testing.T) {
	b := &bubblewrap{path: "/usr/bin/bwrap", noUserns: true}
	args := func(s Spec) string {
		s.Argv = []string{"true"}
		w, err := b.wrap(s)
		if err != nil {
			t.Fatal(err)
		}
		return " " + strings.Join(w.Argv, " ") + " "
	}
	if got := args(Spec{}); !strings.Contains(got, " --proc /proc ") || !strings.Contains(got, " --disable-userns ") || !strings.Contains(got, " --ro-bind / / ") {
		t.Errorf("default: %s", got)
	}
	if got := args(Spec{WeakerNested: true}); !strings.Contains(got, " --bind /proc /proc ") || strings.Contains(got, "--proc /proc") || strings.Contains(got, "--disable-userns") {
		t.Errorf("weaker nested: %s", got)
	}
	if got := args(Spec{NestedUserns: true}); !strings.Contains(got, " --proc /proc ") || strings.Contains(got, "--disable-userns") || strings.Contains(got, "--unshare-user") {
		t.Errorf("nested user namespaces: %s", got)
	}
	if got := args(Spec{NoFilesystem: true, UnsetEnv: []string{"A_TOKEN"}}); !strings.Contains(got, " --bind / / ") || !strings.Contains(got, " --unsetenv A_TOKEN ") {
		t.Errorf("no file system: %s", got)
	}
}
