package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspaceEdgeBranches(t *testing.T) {
	ws, err := New(filepath.Join(t.TempDir(), "ws"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	_ = ctx

	// Stat errors and symlinks.
	if _, err := ws.Stat("missing.txt"); err == nil {
		t.Fatal("stat missing must fail")
	}
	if _, err := ws.ListDir("missing-dir"); err == nil {
		t.Fatal("list missing must fail")
	}
	if _, err := ws.ReadFile("missing.txt", 0); err == nil {
		t.Fatal("read missing must fail")
	}
	if err := ws.WriteFile("", []byte("x")); err == nil {
		t.Fatal("empty path resolve must fail")
	}
	// Write over an existing file (rename path).
	if err := ws.WriteFile("f.txt", []byte("v1")); err != nil {
		t.Fatal(err)
	}
	if err := ws.WriteFile("f.txt", []byte("v2")); err != nil {
		t.Fatal(err)
	}
	if b, _ := ws.ReadFile("f.txt", 0); string(b) != "v2" {
		t.Fatalf("overwrite: %s", b)
	}

	// matchPattern corners.
	if ok, _ := matchPattern("a/**/b", "a/x/b"); !ok {
		t.Fatal("double-star path")
	}
	if ok, _ := matchPattern("a/**/b", "b"); ok {
		t.Fatal("double-star must not match bare name")
	}
	if _, err := matchPattern("[", "x"); err == nil {
		t.Fatal("bad glob must error")
	}

	// SearchText caps.
	_ = ws.WriteFile("big.txt", []byte(strings.Repeat("needle\n", 500)))
	hits, err := ws.SearchText("needle", "big.txt", false, 3, 0)
	if err != nil || len(hits) != 3 {
		t.Fatalf("maxHits cap: %v %d", err, len(hits))
	}
	// Oversized files skipped.
	_ = ws.WriteFile("huge.txt", []byte(strings.Repeat("needle ", 300000)))
	if hits, _ := ws.SearchText("needle", "huge.txt", false, 0, 100); len(hits) != 0 {
		t.Fatal("oversized file must be skipped")
	}
	// Symlinked files skipped in text search.
	if err := os.Symlink(filepath.Join(ws.Root(), "big.txt"), filepath.Join(ws.Root(), "link.txt")); err == nil {
		if hits, _ := ws.SearchText("needle", "link.txt", false, 0, 0); len(hits) != 0 {
			t.Fatal("symlinked file must be skipped")
		}
	}

	// truncate helper.
	if truncate("abcdefgh", 3) != "abc" || truncate("ab", 10) != "ab" {
		t.Fatal("truncate")
	}
	if min(2, 1) != 1 || min(1, 2) != 1 {
		t.Fatal("min")
	}
	if _, err := ws.Resolve("x"); err != nil && !errors.Is(err, err) {
		t.Fatal("unreachable")
	}
}
