package facts

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
)

// tempDir is a test folder with its links resolved (the cache answers
// for the paths it is asked about; t.TempDir may sit behind a link).
func tempDir(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func names(list []fs.DirEntry) string {
	var out []string
	for _, e := range list {
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}

// check asks c and the file system the same questions about path and
// fails when an answer differs.
func check(t *testing.T, c *Cache, path, when string) {
	t.Helper()
	got, gerr := c.ReadFile(path)
	want, werr := os.ReadFile(path)
	if string(got) != string(want) || (gerr == nil) != (werr == nil) {
		t.Fatalf("%s: ReadFile(%s) = %q, %v; the file system says %q, %v", when, path, got, gerr, want, werr)
	}
	gfi, gerr := c.Stat(path)
	wfi, werr := os.Stat(path)
	if (gerr == nil) != (werr == nil) || gerr == nil && (gfi.Size() != wfi.Size() || gfi.Mode() != wfi.Mode() || !gfi.ModTime().Equal(wfi.ModTime())) {
		t.Fatalf("%s: Stat(%s) = %v, %v; the file system says %v, %v", when, path, gfi, gerr, wfi, werr)
	}
	if (gerr != nil) && IsNotExist(gerr) != IsNotExist(werr) {
		t.Fatalf("%s: Stat(%s) error %v, the file system's %v", when, path, gerr, werr)
	}
	glfi, gerr := c.Lstat(path)
	wlfi, werr := os.Lstat(path)
	if (gerr == nil) != (werr == nil) || gerr == nil && glfi.Mode() != wlfi.Mode() {
		t.Fatalf("%s: Lstat(%s) = %v, %v; the file system says %v, %v", when, path, glfi, gerr, wlfi, werr)
	}
	gs, gerr := c.EvalSymlinks(path)
	ws, werr := filepath.EvalSymlinks(path)
	if gs != ws || (gerr == nil) != (werr == nil) {
		t.Fatalf("%s: EvalSymlinks(%s) = %q, %v; the file system says %q, %v", when, path, gs, gerr, ws, werr)
	}
	dir := filepath.Dir(path)
	gl, gerr := c.ReadDir(dir)
	wl, werr := OS.ReadDir(dir)
	if names(gl) != names(wl) || (gerr == nil) != (werr == nil) {
		t.Fatalf("%s: ReadDir(%s) = %s, %v; the file system says %s, %v", when, dir, names(gl), gerr, names(wl), werr)
	}
}

// PERF-DMN-15: every kind of change is seen by the very next question,
// as when the question went to the file system: an edit, a creation, a
// removal, a rename (of the file and of a folder above it), a changed
// link and an edit of a link's target, a new folder on the way, a mode
// change.
func TestCacheSeesEveryChangeAtOnce(t *testing.T) {
	c := New()
	defer c.Close()
	root := tempDir(t)
	ws := filepath.Join(root, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(ws, "CLAUDE.md")
	nested := filepath.Join(ws, ".claude", "CLAUDE.md")
	link := filepath.Join(ws, "AGENTS.md")
	other := filepath.Join(root, "elsewhere")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(other, "target.md")
	target2 := filepath.Join(other, "target2.md")
	hard := filepath.Join(ws, "HARD.md")
	all := func(when string) {
		t.Helper()
		for _, p := range []string{f, nested, link, target, hard, ws, filepath.Join(ws, "renamed.md")} {
			check(t, c, p, when)
			check(t, c, p, when+" (again, from the cache)")
		}
	}
	all("nothing yet")
	write(t, f, "one")
	all("created")
	write(t, f, "two, longer")
	all("edited")
	write(t, f, "thr") // same size as before? no: shorter, and again same size
	write(t, f, "abc")
	all("edited, same size")
	if err := os.Chmod(f, 0o600); err != nil {
		t.Fatal(err)
	}
	all("mode changed")
	if err := os.Rename(f, filepath.Join(ws, "renamed.md")); err != nil {
		t.Fatal(err)
	}
	all("renamed away")
	if err := os.Rename(filepath.Join(ws, "renamed.md"), f); err != nil {
		t.Fatal(err)
	}
	all("renamed back")
	if err := os.MkdirAll(filepath.Dir(nested), 0o755); err != nil {
		t.Fatal(err)
	}
	all("folder created")
	write(t, nested, "nested")
	all("nested created")
	write(t, target, "target one")
	write(t, target2, "target two")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	all("link created")
	write(t, target, "target one, edited")
	all("link target edited")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target2, link); err != nil {
		t.Fatal(err)
	}
	all("link changed")
	if err := os.Remove(target2); err != nil {
		t.Fatal(err)
	}
	all("link target removed")
	if err := os.RemoveAll(filepath.Dir(nested)); err != nil {
		t.Fatal(err)
	}
	all("folder removed")
	// A hard link edited through its other name.
	write(t, target, "linked twice")
	if err := os.Link(target, hard); err != nil {
		t.Fatal(err)
	}
	all("hard link created")
	write(t, target, "edited through the other name")
	all("hard link edited elsewhere")
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	all("other name of the hard link removed")
	// A folder above: renamed away and back, then replaced by a link.
	if err := os.Rename(ws, ws+".old"); err != nil {
		t.Fatal(err)
	}
	all("workspace renamed away")
	if err := os.Rename(ws+".old", ws); err != nil {
		t.Fatal(err)
	}
	all("workspace renamed back")
	// The workspace moved away and a new one made under its name: the
	// old folder's watch must not stand for the new one.
	if err := os.Rename(ws, ws+".moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(nested), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, f, "fresh")
	all("a new workspace under the old name")
	write(t, f, "fresh, edited")
	write(t, nested, "fresh nested")
	all("edited in the new workspace")
	write(t, filepath.Join(ws+".moved", "CLAUDE.md"), "the moved one, edited")
	all("edited in the moved workspace")
	// An ancestor moved away and back with a change in between.
	if err := os.Rename(root, root+".up"); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root+".up", "ws", "CLAUDE.md"), "edited while the ancestor was away")
	if err := os.Rename(root+".up", root); err != nil {
		t.Fatal(err)
	}
	all("ancestor moved back")
	write(t, f, "after the ancestor came back")
	all("edited after the ancestor came back")
	if err := os.RemoveAll(ws); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(ws+".moved", ws); err != nil {
		t.Fatal(err)
	}
	all("the moved workspace back")
	alt := filepath.Join(root, "alt")
	if err := os.MkdirAll(alt, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(alt, "CLAUDE.md"), "from the alternative")
	if err := os.Rename(ws, ws+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(alt, ws); err != nil {
		t.Fatal(err)
	}
	all("workspace is a link")
	write(t, filepath.Join(alt, "CLAUDE.md"), "from the alternative, edited")
	all("edited behind the linked workspace")
	if err := os.Remove(f); err != nil {
		t.Fatal(err)
	}
	all("removed")
}

// PERF-GUARD-09 (unit): a question asked again while nothing changed
// does not reach the file system; a change makes the next one reach it.
func TestCacheAnswersFromMemory(t *testing.T) {
	c := New()
	defer c.Close()
	dir := tempDir(t)
	p := filepath.Join(dir, "settings.json")
	write(t, p, "{}")
	ask := func() {
		_, _ = c.ReadFile(p)
		_, _ = c.Stat(p)
		_, _ = c.Stat(filepath.Join(dir, "missing.json"))
		_, _ = c.ReadDir(dir)
		_, _ = c.EvalSymlinks(p)
	}
	ask()
	before := ReadCounts()
	for i := 0; i < 50; i++ {
		ask()
	}
	if d := ReadCounts().Sub(before); runtime.GOOS == "linux" && d.Total() != 0 {
		// (Elsewhere the cache asks the file system every time.)
		t.Fatalf("50 rounds of the same questions reached the file system: %+v", d)
	}
	write(t, p, `{"a":1}`)
	before = ReadCounts()
	ask()
	if d := ReadCounts().Sub(before); d.Total() == 0 {
		t.Fatal("after an edit the questions were answered from memory")
	}
	if got, _ := c.ReadFile(p); string(got) != `{"a":1}` {
		t.Fatalf("content after the edit = %q", got)
	}
}

// Concurrent questions and changes: every answer is one the file system
// gave at some moment, and once the changes stop the answers are the
// file system's.
func TestCacheConcurrent(t *testing.T) {
	c := New()
	defer c.Close()
	dir := tempDir(t)
	p := filepath.Join(dir, "f")
	write(t, p, "0")
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				if b, err := c.ReadFile(p); err == nil && len(b) > 1 { // (empty: read between the truncation and the write)
					t.Errorf("read %q", b)
					return
				}
				_, _ = c.ReadDir(dir)
			}
		}()
	}
	for i := 0; i < 200; i++ {
		write(t, p, string(rune('0'+i%10)))
	}
	close(stop)
	wg.Wait()
	write(t, p, "z")
	if b, _ := c.ReadFile(p); string(b) != "z" {
		t.Fatalf("after the writes: %q", b)
	}
}

// A relative path is never cached (its meaning changes with the working
// folder).
func TestCacheRelativePathPassesThrough(t *testing.T) {
	c := New()
	defer c.Close()
	before := ReadCounts()
	_, err := c.Stat("no-such-relative-file")
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("err = %v", err)
	}
	_, _ = c.Stat("no-such-relative-file")
	if d := ReadCounts().Sub(before); d.Stat != 2 {
		t.Fatalf("relative stats = %+v", d)
	}
}
