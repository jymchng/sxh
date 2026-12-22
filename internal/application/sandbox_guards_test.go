package application

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sxh-io/sxh/internal/sandbox"
)

// A mount point another running command made is shared, not bound as a
// directory of the project: it stays until the last of them ends. A real
// directory is left as it was found.
func TestSharedGuards(t *testing.T) {
	dir := t.TempDir()
	guard, own := filepath.Join(dir, "guard"), filepath.Join(dir, "own")
	for _, d := range []string{guard, own} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	sb := &sandboxState{guards: map[string]int{}}
	sb.holdGuards([]string{guard})
	spec := sandbox.Spec{ReadOnly: []string{own, guard}, DenyRead: []string{guard}}
	sb.adoptGuards(&spec)
	if !slices.Equal(spec.ReadOnly, []string{own}) || len(spec.DenyRead) != 0 || !slices.Equal(spec.GuardDirs, []string{guard}) {
		t.Fatalf("read-only %v, closed %v, guards %v", spec.ReadOnly, spec.DenyRead, spec.GuardDirs)
	}
	sb.holdGuards(spec.GuardDirs)
	sb.releaseGuards([]string{guard})
	if !exists(guard) {
		t.Fatal("the mount point went away under the second command")
	}
	// Filled meanwhile from outside: it is the project's now.
	if err := os.WriteFile(filepath.Join(guard, "f"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	spec = sandbox.Spec{ReadOnly: []string{guard}}
	if sb.adoptGuards(&spec); !slices.Equal(spec.ReadOnly, []string{guard}) || len(spec.GuardDirs) != 0 {
		t.Fatalf("a filled directory: read-only %v, guards %v", spec.ReadOnly, spec.GuardDirs)
	}
}
