package runtimedir

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// env builds a Getenv from pairs.
func env(kv ...string) func(string) string {
	m := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	return func(k string) string { return m[k] }
}

// restoreSys undoes replacements of sys after the test.
func restoreSys(t *testing.T) {
	t.Helper()
	saved := sys
	t.Cleanup(func() { sys = saved })
}

// asOwner makes every path at or below root look owned by uid:gid.
func asOwner(t *testing.T, root string, uid, gid int) {
	t.Helper()
	restoreSys(t)
	real := sys.lstat
	sys.lstat = func(p string) (stat, error) {
		st, err := real(p)
		if err == nil && (p == root || strings.HasPrefix(p, root+"/")) {
			st.UID, st.GID = uid, gid
		}
		return st, err
	}
}

func skipWithoutOwners(t *testing.T) {
	t.Helper()
	if osUID() < 0 {
		t.Skip("file ownership is not available on this platform")
	}
}

func TestCandidatesOrder(t *testing.T) {
	skipWithoutOwners(t)
	restoreSys(t)
	sys.uid = func() int { return 1000 }
	o := Options{DataDir: "/home/u/.local/share/sxh", TempDir: "/tmp", Getenv: env("SXH_RUNTIME_DIR", "/custom", "XDG_RUNTIME_DIR", "/run/user/1000")}
	id := instanceDir(o)
	if len(id) != 8 || strings.Trim(id, "0123456789abcdef") != "" {
		t.Fatalf("instance id %q is not 8 hex digits", id)
	}
	want := []Candidate{
		{"/custom/" + id, SourceEnv},
		{"/run/user/1000/sxh/" + id, SourceXDG},
		{"/tmp/sxh-1000/" + id, SourceTemp},
		{"/home/u/.local/share/sxh/run", SourceDataDir},
	}
	got := Candidates(o)
	if len(got) != len(want) {
		t.Fatalf("candidates: %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("candidate %d: got %+v want %+v", i, got[i], want[i])
		}
	}
	// Without the variables only the temp and data candidates remain.
	o.Getenv = env()
	if got := Candidates(o); len(got) != 2 || got[0].Source != SourceTemp || got[1].Source != SourceDataDir {
		t.Fatalf("no env: %+v", got)
	}
	// Another data directory never shares a folder.
	o2 := o
	o2.DataDir = "/srv/other"
	if instanceDir(o2) == id {
		t.Fatal("two data directories share an instance id")
	}
}

func TestResolveCreatesPrivateDirectory(t *testing.T) {
	base := t.TempDir()
	o := Options{DataDir: filepath.Join(base, "data"), Getenv: env("SXH_RUNTIME_DIR", filepath.Join(base, "rt"))}
	res, err := Resolve(o)
	if err != nil {
		t.Fatal(err)
	}
	if res.Source != SourceEnv || res.Dir != filepath.Join(base, "rt", instanceDir(o)) || res.Socket != filepath.Join(res.Dir, SocketName) || len(res.Refused) != 0 {
		t.Fatalf("result: %+v", res)
	}
	for _, d := range []string{filepath.Join(base, "rt"), res.Dir} {
		fi, err := os.Lstat(d)
		if err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
			t.Fatalf("%s: %v %v", d, fi, err)
		}
	}
	// Resolving again gives the same answer (daemon and clients agree).
	if again, err := Resolve(o); err != nil || again.Socket != res.Socket {
		t.Fatalf("second resolve: %+v %v", again, err)
	}
}

func TestVetTightensOwnDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "rt")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if ref := Vet(dir); ref != nil {
		t.Fatalf("own loose directory refused: %s", ref.Message())
	}
	if fi, _ := os.Lstat(dir); fi.Mode().Perm() != 0o700 {
		t.Fatalf("mode %v, want 0700", fi.Mode().Perm())
	}
}

func TestVetRefusesForeignOwner(t *testing.T) {
	skipWithoutOwners(t)
	dir := filepath.Join(t.TempDir(), "sxh-1000")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	other := 0 // root pre-created it, as /tmp/cc-socks-1000 was
	if os.Geteuid() == 0 {
		other = 4242
	}
	asOwner(t, dir, other, other)
	chmodded := false
	sys.chmod = func(string, fs.FileMode) error { chmodded = true; return nil }

	ref := Vet(dir)
	if ref == nil || ref.Kind != KindForeignOwner || ref.Path != dir {
		t.Fatalf("refusal: %+v", ref)
	}
	if chmodded {
		t.Fatal("a directory of another user was chmodded")
	}
	// Claude Code's wording: who owns it, its mode, how to fix it.
	want := fmt.Sprintf("'%s' is owned by another user (owner %d:%d, mode 0700) — use a private directory (SXH_RUNTIME_DIR / XDG_RUNTIME_DIR), or pass --socket", dir, other, other)
	if got := ref.Message(); got != want {
		t.Fatalf("message:\n got %s\nwant %s", got, want)
	}
}

func TestVetRefusesSymlinkAndFile(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "target")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	ref := Vet(link)
	if ref == nil || ref.Kind != KindLeafShape || !strings.Contains(ref.Message(), "is a symlink, not a directory") {
		t.Fatalf("symlink leaf: %+v", ref)
	}
	file := filepath.Join(base, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if ref := Vet(file); ref == nil || ref.Kind != KindLeafShape || !strings.Contains(ref.Message(), "is not a directory") {
		t.Fatalf("file leaf: %+v", ref)
	}
	// A file among the ancestors.
	if ref := Vet(filepath.Join(file, "sub", "rt")); ref == nil || ref.Kind != KindNotDirectory {
		t.Fatalf("file ancestor: %+v", ref)
	}
	if ref := Vet("relative/dir"); ref == nil || ref.Kind != KindRelative {
		t.Fatalf("relative: %+v", ref)
	}
}

func TestVetAncestorRules(t *testing.T) {
	skipWithoutOwners(t)
	base := t.TempDir()
	shared := filepath.Join(base, "shared")
	if err := os.Mkdir(shared, 0o700); err != nil {
		t.Fatal(err)
	}
	chmod := func(mode fs.FileMode) {
		t.Helper()
		if err := os.Chmod(shared, mode); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(shared, "rt")

	// World-writable without the sticky bit: anyone can replace "rt".
	chmod(0o777)
	ref := Vet(dir)
	if ref == nil || ref.Kind != KindDirRule || ref.Path != shared || !strings.Contains(ref.Message(), "is world-writable without the sticky bit") || !strings.Contains(ref.Message(), "mode 0777") {
		t.Fatalf("world-writable ancestor: %+v", ref)
	}
	if _, err := os.Lstat(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("the directory was created under a refused ancestor")
	}
	// With the sticky bit (as /tmp) it is fine.
	chmod(0o777 | fs.ModeSticky)
	if ref := Vet(dir); ref != nil {
		t.Fatalf("sticky ancestor refused: %s", ref.Message())
	}

	// Group-writable: fine only in the user's own private group.
	chmod(0o770)
	restoreSys(t)
	sys.gid = func() int { return sys.uid() + 1 } // a shared group
	ref = Vet(dir)
	if ref == nil || ref.Kind != KindDirRule || !strings.Contains(ref.Message(), "is group-writable without the sticky bit") {
		t.Fatalf("group-writable ancestor: %+v", ref)
	}

	// An ancestor owned by a third user (not us, not root).
	chmod(0o755)
	asOwner(t, shared, 4242, 4242)
	sys.lstat = func(inner func(string) (stat, error)) func(string) (stat, error) {
		return func(p string) (stat, error) {
			st, err := inner(p)
			if p == dir { // the leaf itself stays ours
				st.UID = sys.uid()
			}
			return st, err
		}
	}(sys.lstat)
	ref = Vet(dir)
	if ref == nil || ref.Kind != KindDirRule || !ref.OwnerRefused || !strings.Contains(ref.Message(), "is not owned by you or root (owner 4242:4242") {
		t.Fatalf("foreign ancestor: %+v", ref)
	}
}

func TestVetRefusesForeignSymlinkAncestor(t *testing.T) {
	skipWithoutOwners(t)
	base := t.TempDir()
	real := filepath.Join(base, "real")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	// Our own link among the ancestors is followed and its target checked.
	if ref := Vet(filepath.Join(link, "rt")); ref != nil {
		t.Fatalf("own symlink ancestor refused: %s", ref.Message())
	}
	// Someone else's link is not.
	restoreSys(t)
	inner := sys.lstat
	sys.lstat = func(p string) (stat, error) {
		st, err := inner(p)
		if p == link {
			st.UID, st.GID = 4242, 4242
		}
		return st, err
	}
	if ref := Vet(filepath.Join(link, "rt2")); ref == nil || ref.Kind != KindForeignOwner || ref.Path != link {
		t.Fatalf("foreign symlink ancestor: %+v", ref)
	}
	// A loop ends.
	a, b := filepath.Join(base, "a"), filepath.Join(base, "b")
	_ = os.Symlink(b, a)
	_ = os.Symlink(a, b)
	sys.lstat = inner
	if ref := Vet(filepath.Join(a, "rt")); ref == nil || ref.Kind != KindSymlinkLoop {
		t.Fatalf("symlink loop: %+v", ref)
	}
}

// The machine this was written on: uid 1000 with XDG_RUNTIME_DIR=/run/user/0,
// root's 0700 directory. The user cannot even look inside (EACCES), so
// the candidate is refused and the next one is used.
func TestResolveFallsBackFromRootOwnedXDGRuntimeDir(t *testing.T) {
	skipWithoutOwners(t)
	base := t.TempDir()
	xdg := filepath.Join(base, "run-user-0")
	if err := os.Mkdir(xdg, 0o700); err != nil {
		t.Fatal(err)
	}
	asOwner(t, xdg, 0, 0)
	restoreSys(t)
	sys.uid, sys.gid = func() int { return 1000 }, func() int { return 1000 }
	innerLstat, innerMkdir := sys.lstat, sys.mkdir
	denied := func(op, p string) error { return &fs.PathError{Op: op, Path: p, Err: syscall.EACCES} }
	sys.lstat = func(p string) (stat, error) {
		if strings.HasPrefix(p, xdg+"/") {
			return stat{}, denied("lstat", p)
		}
		st, err := innerLstat(p)
		if err == nil && !strings.HasPrefix(p, xdg) && st.UID == os.Geteuid() {
			st.UID, st.GID = 1000, 1000 // what is really ours belongs to "uid 1000"
		}
		return st, err
	}
	sys.mkdir = func(p string, m fs.FileMode) error {
		if strings.HasPrefix(p, xdg+"/") {
			return denied("mkdir", p)
		}
		return innerMkdir(p, m)
	}

	o := Options{DataDir: filepath.Join(base, "data"), TempDir: filepath.Join(base, "tmp"), Getenv: env("XDG_RUNTIME_DIR", xdg)}
	if err := os.Mkdir(o.TempDir, 0o777|fs.ModeSticky); err != nil {
		t.Fatal(err)
	}
	res, err := Resolve(o)
	if err != nil {
		t.Fatal(err)
	}
	if res.Source != SourceTemp || res.Dir != filepath.Join(o.TempDir, "sxh-1000", instanceDir(o)) {
		t.Fatalf("not the temp candidate: %+v", res)
	}
	if len(res.Refused) != 1 || res.Refused[0].Source != SourceXDG || res.Refused[0].Kind != KindPermission {
		t.Fatalf("refusals: %+v", res.Refused)
	}
	msg := res.Refused[0].Message()
	for _, want := range []string{"'" + xdg + "'", "permission denied", "(owner 0:0, mode 0700)", "SXH_RUNTIME_DIR / XDG_RUNTIME_DIR", "--socket"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message %q lacks %q", msg, want)
		}
	}
}

// The same, against the real directory when this machine has it.
func TestResolveWithRealForeignXDGRuntimeDir(t *testing.T) {
	skipWithoutOwners(t)
	const xdg = "/run/user/0"
	st, err := osLstat(xdg)
	if err != nil || os.Geteuid() == 0 || st.UID == os.Geteuid() {
		t.Skip("no foreign /run/user/0 here")
	}
	base := t.TempDir()
	o := Options{DataDir: filepath.Join(base, "data"), TempDir: base, Getenv: env("XDG_RUNTIME_DIR", xdg)}
	res, err := Resolve(o)
	if err != nil {
		t.Fatal(err)
	}
	if res.Source != SourceTemp || len(res.Refused) != 1 || res.Refused[0].Source != SourceXDG {
		t.Fatalf("result: %+v", res)
	}
	t.Log(res.Refused[0].Message())
}

func TestResolveFallsBackToDataDirThenFails(t *testing.T) {
	skipWithoutOwners(t)
	base := t.TempDir()
	tmp := filepath.Join(base, "tmp")
	foreign := filepath.Join(tmp, "sxh-1000")
	if err := os.MkdirAll(foreign, 0o700); err != nil {
		t.Fatal(err)
	}
	restoreSys(t)
	sys.uid, sys.gid = func() int { return 1000 }, func() int { return 1000 }
	inner := sys.lstat
	var foreignRoots []string
	sys.lstat = func(p string) (stat, error) {
		st, err := inner(p)
		if err != nil {
			return st, err
		}
		st.UID, st.GID = 1000, 1000
		for _, r := range foreignRoots {
			if p == r || strings.HasPrefix(p, r+"/") {
				st.UID, st.GID = 0, 0
			}
		}
		return st, nil
	}
	foreignRoots = []string{foreign}

	o := Options{DataDir: filepath.Join(base, "data"), TempDir: tmp, Getenv: env()}
	res, err := Resolve(o)
	if err != nil {
		t.Fatal(err)
	}
	// The per-uid temp folder belongs to someone else: the socket goes to
	// <data_dir>/run, verified like the others.
	if res.Source != SourceDataDir || res.Dir != filepath.Join(o.DataDir, "run") {
		t.Fatalf("result: %+v", res)
	}
	if fi, err := os.Lstat(res.Dir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("data run dir: %v %v", fi, err)
	}
	if len(res.Refused) != 1 || res.Refused[0].Kind != KindDirRule && res.Refused[0].Kind != KindForeignOwner {
		t.Fatalf("refusals: %+v", res.Refused)
	}

	// When the data directory's run folder is not ours either, nothing
	// is used and the error lists every refusal.
	foreignRoots = append(foreignRoots, filepath.Join(o.DataDir, "run"))
	res, err = Resolve(o)
	if !errors.Is(err, ErrNoRuntimeDir) || res.Dir != "" || res.Socket != "" || len(res.Refused) != 2 {
		t.Fatalf("all refused: %+v %v", res, err)
	}
	for _, want := range []string{foreign, filepath.Join(o.DataDir, "run"), "is owned by another user"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
}

func TestResolveSkipsTooLongPath(t *testing.T) {
	base := t.TempDir()
	long := filepath.Join(base, strings.Repeat("x", 120))
	o := Options{DataDir: filepath.Join(base, "d"), Getenv: env("SXH_RUNTIME_DIR", long, "XDG_RUNTIME_DIR", filepath.Join(base, "x"))}
	res, err := Resolve(o)
	if err != nil {
		t.Fatal(err)
	}
	if res.Source != SourceXDG || len(res.Refused) != 1 || res.Refused[0].Kind != KindTooLong {
		t.Fatalf("result: %+v", res)
	}
	if _, err := os.Lstat(long); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("the too-long candidate was created")
	}
	if !strings.Contains(res.Refused[0].Message(), "too long for a Unix socket") {
		t.Fatalf("message: %s", res.Refused[0].Message())
	}
}

func TestQuoteHidesControlCharacters(t *testing.T) {
	if got := quote("/tmp/a\x1b[31m b"); got != "'/tmp/a??31m b'" {
		t.Fatalf("quote: %q", got)
	}
}
