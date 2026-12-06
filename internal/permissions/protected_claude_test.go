package permissions

import "testing"

// .claude is not a protected directory (owner instruction, 2026-12-07):
// .git and .sxh still are.
func TestClaudeDirNotProtected(t *testing.T) {
	if r := ProtectedPath("/w/.claude/settings.json"); r != "" {
		t.Fatalf(".claude protected: %q", r)
	}
	if r := ProtectedPath("/w/.git/config"); r == "" {
		t.Fatal(".git must stay protected")
	}
	dirs, _ := ProtectedPaths()
	for _, d := range dirs {
		if d == ".claude" {
			t.Fatal(".claude listed in ProtectedPaths")
		}
	}
}
