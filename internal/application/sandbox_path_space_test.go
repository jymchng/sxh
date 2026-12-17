package application

import (
	"os"
	"path/filepath"
	"testing"
)

// D349-51: a sandbox path that ends in a space opens only that exact
// name (Claude Code 2.1.349).
func TestSandboxPathKeepsTrailingSpace(t *testing.T) {
	ws := t.TempDir()
	if got, want := sandboxPath("out ", ws), filepath.Join(ws, "out "); got != want {
		t.Fatalf("sandboxPath(%q) = %q, want %q", "out ", got, want)
	}
	if got, want := sandboxPath("  /abs/dir ", ws), "/abs/dir "; got != want {
		t.Fatalf("sandboxPath = %q, want %q", got, want)
	}
	if err := os.Mkdir(filepath.Join(ws, "out"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := sandboxPaths("out ", ws); len(got) != 0 {
		t.Fatalf("sandboxPaths(%q) opened %v; only the exact name \"out \" may open", "out ", got)
	}
}
