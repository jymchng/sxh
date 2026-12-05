package runtimedir

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSessionShort(t *testing.T) {
	if got := SessionShort("ses_0123456789abcdef01234567"); got != "01234567" {
		t.Fatalf("generated id: %s", got)
	}
	got := SessionShort("my session")
	if len(got) != 8 || strings.Trim(got, "0123456789abcdef") != "" {
		t.Fatalf("hashed short name: %q", got)
	}
	if got != SessionShort("my session") || got == SessionShort("other") {
		t.Fatal("hashed short names must be stable and distinct")
	}
}

func TestSessionDirsAndFallback(t *testing.T) {
	skipWithoutOwners(t)
	base := shortDir(t)
	rt := filepath.Join(base, "rt", "inst")
	o := Options{DataDir: filepath.Join(base, "data"), TempDir: filepath.Join(base, "tmp")}
	dirs := SessionDirs(rt, o)
	if len(dirs) != 2 || dirs[0].Dir != filepath.Join(rt, SessionDirName) || dirs[1].Source != SourceTemp ||
		!strings.HasPrefix(dirs[1].Dir, filepath.Join(base, "tmp")) || filepath.Base(dirs[1].Dir) != SessionDirName {
		t.Fatalf("dirs: %+v", dirs)
	}
	res, err := ResolveSessionDir(rt, o)
	if err != nil || res.Dir != dirs[0].Dir || len(res.Refused) != 0 {
		t.Fatalf("own runtime dir: %+v %v", res, err)
	}
	if fi, err := os.Stat(res.Dir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("session dir mode: %v %v", fi, err)
	}

	// The runtime dir now belongs to someone else: the temp folder is
	// used, as Claude Code falls back to /tmp/cc-socks-<uid>.
	other := 0
	if os.Geteuid() == 0 {
		other = 4242
	}
	asOwner(t, filepath.Join(base, "rt"), other, other)
	res, err = ResolveSessionDir(rt, o)
	if err != nil || res.Source != SourceTemp || len(res.Refused) != 1 {
		t.Fatalf("foreign runtime dir: %+v %v", res, err)
	}
	if !strings.Contains(res.Refused[0].Message(), "owned by another user") && !strings.Contains(res.Refused[0].Message(), "not owned by you or root") {
		t.Fatalf("refusal: %s", res.Refused[0].Message())
	}
}

func TestSessionDirTooLongFallsBack(t *testing.T) {
	base := shortDir(t)
	long := filepath.Join(base, strings.Repeat("d", maxSocketPath-len(base)-10))
	o := Options{DataDir: filepath.Join(base, "data"), TempDir: base}
	res, err := ResolveSessionDir(long, o)
	if err != nil {
		t.Fatal(err)
	}
	if res.Source != SourceTemp || len(res.Refused) != 1 || res.Refused[0].Kind != KindTooLong {
		t.Fatalf("result: %+v", res)
	}
	if len(filepath.Join(res.Dir, strings.Repeat("x", SessionNameRoom))) > MaxSocketPath {
		t.Fatal("the fallback leaves no room for a session socket name")
	}
	// Nothing fits: an error naming every refusal.
	o.TempDir = long
	if _, err := ResolveSessionDir(long, o); err == nil || !strings.Contains(err.Error(), "too long") {
		t.Fatalf("err: %v", err)
	}
}

func TestVetRefusesUIDCollapse(t *testing.T) {
	restoreSys(t)
	sys.collapsed = func() bool { return true }
	ref := Vet(filepath.Join(shortDir(t), "x"))
	if ref == nil || ref.Kind != KindUIDCollapse || !strings.Contains(ref.Message(), "user namespace without a uid mapping") || !strings.Contains(ref.Message(), "unshare -Ur") {
		t.Fatalf("refusal: %+v", ref)
	}
}

func TestVetRefusesDanglingLink(t *testing.T) {
	base := shortDir(t)
	link := filepath.Join(base, "link")
	if err := os.Symlink(filepath.Join(base, "missing"), link); err != nil {
		t.Fatal(err)
	}
	ref := Vet(filepath.Join(link, "rt"))
	if ref == nil || ref.Kind != KindDanglingLink || !strings.Contains(ref.Message(), "target does not exist") {
		t.Fatalf("refusal: %+v", ref)
	}
}
