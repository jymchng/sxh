package runtimedir

import (
	"os"
	"path/filepath"
	"testing"
)

// OWN-041, fact 16:38: on Termux (TERMUX_VERSION and PREFIX set) the
// temporary runtime folder is under $PREFIX/tmp, and the ancestor check
// stops at the app's own folder, two levels above $PREFIX.
func TestTermuxRuntimeFolders(t *testing.T) {
	skipWithoutOwners(t)
	restoreSys(t)
	sys.uid = func() int { return 10123 }
	const prefix = "/data/data/com.termux/files/usr"
	o := Options{DataDir: "/data/data/com.termux/files/home/.sxh", Getenv: env("TERMUX_VERSION", "0.118.0", "PREFIX", prefix)}
	id := instanceDir(o)
	got := Candidates(o)
	if len(got) != 2 || got[0] != (Candidate{prefix + "/tmp/sxh-10123/" + id, SourceTemp}) {
		t.Fatalf("candidates on Termux: %+v", got)
	}
	// Without PREFIX, or outside Termux: the system's folder.
	for _, e := range []func(string) string{env("TERMUX_VERSION", "0.118.0"), env("PREFIX", prefix)} {
		o.Getenv = e
		if c := Candidates(o); c[0].Dir != filepath.Join(os.TempDir(), "sxh-10123", id) {
			t.Fatalf("candidates: %+v", c)
		}
	}
	// An explicit TempDir wins.
	o.Getenv, o.TempDir = env("TERMUX_VERSION", "1", "PREFIX", prefix), "/elsewhere"
	if c := Candidates(o); c[0].Dir != "/elsewhere/sxh-10123/"+id {
		t.Fatalf("candidates: %+v", c)
	}
}

func TestTermuxAncestorCheckStopsAtTheAppFolder(t *testing.T) {
	skipWithoutOwners(t)
	base := t.TempDir()
	app := filepath.Join(base, "data", "com.termux")
	prefix := filepath.Join(app, "files", "usr")
	if err := os.MkdirAll(filepath.Join(prefix, "tmp"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Android's folders above the app's belong to another user.
	restoreSys(t)
	inner := sys.lstat
	sys.lstat = func(p string) (stat, error) {
		st, err := inner(p)
		if err == nil && (p == base || p == filepath.Join(base, "data")) {
			st.UID, st.GID = 4242, 4242
		}
		return st, err
	}
	saved := termuxEnv
	t.Cleanup(func() { termuxEnv = saved })
	dir := filepath.Join(prefix, "tmp", "sxh-1", "ab12cd34")
	termuxEnv = env()
	if ref := Vet(dir); ref == nil || ref.Kind != KindDirRule {
		t.Fatalf("outside Termux a foreign ancestor is refused: %+v", ref)
	}
	termuxEnv = env("TERMUX_VERSION", "0.118.0", "PREFIX", prefix)
	if termuxRoot() != app {
		t.Fatalf("termuxRoot = %q", termuxRoot())
	}
	if ref := Vet(dir); ref != nil {
		t.Fatalf("on Termux: %s", ref.Message())
	}
}
