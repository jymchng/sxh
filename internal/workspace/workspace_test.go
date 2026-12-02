package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveContainment(t *testing.T) {
	ws, err := New(filepath.Join(t.TempDir(), "ws"))
	if err != nil {
		t.Fatal(err)
	}
	ok, err := ws.Resolve("a/b/c.txt")
	if err != nil || ok != filepath.Join(ws.Root(), "a", "b", "c.txt") {
		t.Fatalf("resolve: %v %s", err, ok)
	}
	if p, err := ws.Resolve("."); err != nil || p != ws.Root() {
		t.Fatalf("resolve root: %v %s", err, p)
	}
	if p, err := ws.Resolve(ws.Root() + "/inside.txt"); err != nil || !ws.contains(p) {
		t.Fatalf("absolute-inside must resolve: %v %s", err, p)
	}
	for _, bad := range []string{"..", "../..", "/etc/passwd", "a/../../outside", "sub/../../../x"} {
		if _, err := ws.Resolve(bad); err == nil {
			t.Fatalf("escape %q must be rejected", bad)
		}
	}
}

func TestAtomicWriteAndReadCap(t *testing.T) {
	ws, _ := New(filepath.Join(t.TempDir(), "ws"))
	if err := ws.WriteFile("deep/nested/file.txt", []byte("hello world")); err != nil {
		t.Fatal(err)
	}
	data, err := ws.ReadFile("deep/nested/file.txt", 0)
	if err != nil || string(data) != "hello world" {
		t.Fatalf("read: %v %s", err, data)
	}
	capped, err := ws.ReadFile("deep/nested/file.txt", 5)
	if err != nil || string(capped) != "hello" {
		t.Fatalf("cap: %v %s", err, capped)
	}
	// No temp leftovers.
	entries, _ := ws.ListDir("deep/nested")
	if len(entries) != 1 {
		t.Fatalf("temp files leaked: %+v", entries)
	}
	if _, err := ws.Stat("deep/nested/file.txt"); err != nil {
		t.Fatalf("stat: %v", err)
	}
}

func TestListDirAndSearch(t *testing.T) {
	ws, _ := New(filepath.Join(t.TempDir(), "ws"))
	_ = ws.WriteFile("code/app.go", []byte("package app\n\nfunc main() {}\n"))
	_ = ws.WriteFile("code/util.go", []byte("package app\n\nfunc helper() {}\n"))
	_ = ws.WriteFile("docs/readme.md", []byte("hello sxh\n"))

	entries, err := ws.ListDir("")
	if err != nil || len(entries) != 2 {
		t.Fatalf("list root: %v %+v", err, entries)
	}
	files, err := ws.SearchFiles("*.go")
	if err != nil || len(files) != 2 {
		t.Fatalf("search files: %v %v", err, files)
	}
	deep, err := ws.SearchFiles("**/readme.md")
	if err != nil || len(deep) != 1 {
		t.Fatalf("deep glob: %v %v", err, deep)
	}
	hits, err := ws.SearchText("func ", "", false, 0, 0)
	if err != nil || len(hits) != 2 {
		t.Fatalf("text search: %v %+v", err, hits)
	}
	reHits, err := ws.SearchText(`func \w+\(\)`, "", true, 0, 0)
	if err != nil || len(reHits) != 2 {
		t.Fatalf("regex search: %v %+v", err, reHits)
	}
	globHits, err := ws.SearchText("hello", "*.md", false, 0, 0)
	if err != nil || len(globHits) != 1 || globHits[0].Path != "docs/readme.md" {
		t.Fatalf("glob search: %v %+v", err, globHits)
	}
	if _, err := ws.SearchText("(", "", true, 0, 0); err == nil {
		t.Fatal("invalid regex must error")
	}
}

func TestBinaryFilesSkippedInTextSearch(t *testing.T) {
	ws, _ := New(filepath.Join(t.TempDir(), "ws"))
	_ = ws.WriteFile("blob.bin", append([]byte{0, 1, 2, 0}, []byte("func needle")...))
	hits, err := ws.SearchText("needle", "", false, 0, 0)
	if err != nil || len(hits) != 0 {
		t.Fatalf("binary file must be skipped: %v %+v", err, hits)
	}
}

func TestNewCreatesMissingRoot(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "fresh")
	if _, err := New(dir); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		t.Fatal("root not created")
	}
	// A file path is not a valid workspace.
	f := filepath.Join(t.TempDir(), "f.txt")
	_ = os.WriteFile(f, []byte("x"), 0o644)
	if _, err := New(f); err == nil {
		t.Fatal("file as root must fail")
	}
	if !strings.Contains(func() string { _, err := New(""); return errStr(err) }(), "required") {
		t.Fatal("empty root handling")
	}
}

func errStr(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
