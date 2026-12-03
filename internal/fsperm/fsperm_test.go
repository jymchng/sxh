//go:build unix

package fsperm

import (
	"bytes"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func mode(t *testing.T, path string) fs.FileMode {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()
}

// withUmask runs the test under a umask (process-wide: no t.Parallel).
func withUmask(t *testing.T, mask int) {
	t.Helper()
	old := syscall.Umask(mask)
	t.Cleanup(func() { syscall.Umask(old) })
}

func logger() (*slog.Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	return slog.New(slog.NewTextHandler(&buf, nil)), &buf
}

func TestMkdirAllIsPrivateUnderAnyUmask(t *testing.T) {
	for _, mask := range []int{0, 0o002, 0o022, 0o077, 0o277} {
		root := t.TempDir()
		old := syscall.Umask(mask)
		dir := filepath.Join(root, "a", "b", "c")
		err := MkdirAll(dir)
		syscall.Umask(old)
		if err != nil {
			t.Fatalf("umask %o: %v", mask, err)
		}
		for _, d := range []string{filepath.Join(root, "a"), filepath.Join(root, "a", "b"), dir} {
			if m := mode(t, d); m != 0o700 {
				t.Errorf("umask %o: %s is %o, want 700", mask, d, m)
			}
		}
	}
	// Existing directories are left alone; a file in the way is an error.
	root := t.TempDir()
	if err := os.Chmod(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := MkdirAll(root); err != nil || mode(t, root) != 0o755 {
		t.Fatalf("existing dir: %v %o", err, mode(t, root))
	}
	file := filepath.Join(root, "f")
	_ = os.WriteFile(file, nil, 0o600)
	if err := MkdirAll(filepath.Join(file, "x")); err == nil {
		t.Fatal("mkdir under a file succeeded")
	}
}

func TestTightenOwnFilesAndDirs(t *testing.T) {
	withUmask(t, 0)
	root := t.TempDir()
	dir := filepath.Join(root, "d")
	if err := os.Mkdir(dir, 0o775); err != nil {
		t.Fatal(err)
	}
	if ok, err := TightenDir(dir); !ok || err != nil || mode(t, dir) != 0o700 {
		t.Fatalf("TightenDir: ok=%v err=%v mode=%o", ok, err, mode(t, dir))
	}
	file := filepath.Join(dir, "f")
	if err := os.WriteFile(file, []byte("x"), 0o664); err != nil {
		t.Fatal(err)
	}
	if err := TightenFile(file); err != nil || mode(t, file) != 0o600 {
		t.Fatalf("TightenFile: %v %o", err, mode(t, file))
	}
	// CreateFile: new files are 0600, existing ones keep their content.
	created := filepath.Join(dir, "new")
	if err := CreateFile(created); err != nil || mode(t, created) != 0o600 {
		t.Fatalf("CreateFile: %v", err)
	}
	_ = os.Chmod(file, 0o644)
	if err := CreateFile(file); err != nil || mode(t, file) != 0o600 {
		t.Fatalf("CreateFile existing: %v %o", err, mode(t, file))
	}
	if b, _ := os.ReadFile(file); string(b) != "x" {
		t.Fatalf("content changed: %q", b)
	}
	// Missing paths and non-regular files are fine.
	if ok, err := TightenDir(filepath.Join(root, "nope")); !ok || err != nil {
		t.Fatal("missing dir")
	}
	if err := TightenFile(filepath.Join(root, "nope")); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	target := filepath.Join(root, "target")
	_ = os.WriteFile(target, nil, 0o644)
	_ = os.Symlink(target, link)
	if err := TightenFile(link); err != nil || mode(t, target) != 0o644 {
		t.Fatal("a symlink target was chmodded")
	}
}

// Paths of another user are never chmodded. Ownership is simulated, so
// this runs without root; TestForeignDirectoryAsRoot does it for real.
func TestForeignPathsAreNeverChanged(t *testing.T) {
	withUmask(t, 0)
	isOwner = func(fs.FileInfo) bool { return false }
	t.Cleanup(func() { isOwner = ownedByUs })
	root := t.TempDir()
	dir := filepath.Join(root, "state")
	if err := os.Mkdir(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "f")
	_ = os.WriteFile(file, nil, 0o666)

	if ok, err := TightenDir(dir); ok || err != nil {
		t.Fatalf("world-writable foreign dir: ok=%v err=%v", ok, err)
	}
	if err := TightenFile(file); err != nil {
		t.Fatal(err)
	}
	if mode(t, dir) != 0o777 || mode(t, file) != 0o666 {
		t.Fatalf("foreign paths changed: %o %o", mode(t, dir), mode(t, file))
	}
	// SecureState warns, names the path, and is not an error.
	log, buf := logger()
	if err := SecureState(log, State{Private: []string{dir}}); err != nil {
		t.Fatalf("SecureState: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "level=WARN") || !strings.Contains(out, dir) || !strings.Contains(out, "WRITABLE BY OTHER USERS") {
		t.Fatalf("no warning:\n%s", out)
	}
	if mode(t, dir) != 0o777 {
		t.Fatal("SecureState chmodded a foreign directory")
	}
	// A foreign directory others cannot write to (0755), or a sticky one
	// (/tmp), is fine: no warning.
	for _, m := range []fs.FileMode{0o755, 0o777 | fs.ModeSticky} {
		if err := os.Chmod(dir, m); err != nil {
			t.Fatal(err)
		}
		log, buf := logger()
		if err := SecureState(log, State{Private: []string{dir}}); err != nil || buf.Len() != 0 {
			t.Fatalf("mode %v: err=%v log=%s", m, err, buf.String())
		}
	}
}

func TestForeignDirectoryAsRoot(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to create a directory owned by another user")
	}
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(dir, 65534, 65534); err != nil {
		t.Skipf("chown: %v", err)
	}
	log, buf := logger()
	if err := SecureState(log, State{Private: []string{dir}}); err != nil {
		t.Fatal(err)
	}
	if mode(t, dir) != 0o777 || !strings.Contains(buf.String(), dir) {
		t.Fatalf("mode=%o log=%s", mode(t, dir), buf.String())
	}
}

func TestSecureState(t *testing.T) {
	withUmask(t, 0o002)
	root := t.TempDir()
	data := filepath.Join(root, "data")       // old installation: 0775
	art := filepath.Join(root, "new", "art")  // does not exist yet
	inside := filepath.Join(data, "run")      // socket dir inside data_dir
	outside := filepath.Join(root, "project") // socket dir the user shares
	for _, d := range []string{data, inside, outside} {
		if err := os.Mkdir(d, 0o775); err != nil {
			t.Fatal(err)
		}
		_ = os.Chmod(d, 0o775)
	}
	log, buf := logger()
	st := State{Private: []string{data, art, ""}, Shared: []string{inside, outside, data, filepath.Join(root, "fresh")}}
	if err := SecureState(log, st); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{data, art, inside, filepath.Join(root, "fresh")} {
		if m := mode(t, d); m != 0o700 {
			t.Errorf("%s is %o, want 700", d, m)
		}
	}
	// A directory outside data_dir is not ours to change, but the risk
	// is reported.
	if m := mode(t, outside); m != 0o775 {
		t.Errorf("shared directory outside data_dir changed to %o", m)
	}
	out := buf.String()
	if strings.Count(out, "level=WARN") != 1 || !strings.Contains(out, outside) {
		t.Fatalf("want exactly one warning, about %s:\n%s", outside, out)
	}
	// Second run: nothing left to do, same single warning.
	log, buf = logger()
	if err := SecureState(log, st); err != nil || strings.Count(buf.String(), "level=WARN") != 1 {
		t.Fatalf("second run: %v\n%s", err, buf.String())
	}
	if err := SecureState(nil, st); err != nil {
		t.Fatal(err)
	}
}
