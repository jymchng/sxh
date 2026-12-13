package envx

import (
	"os"
	"path/filepath"
	"testing"
)

// Fact 16:33: CLAUDE_TMPDIR (SXH_SANDBOX_TMPDIR) holds the temporary
// folders of sandboxed commands when CLAUDE_CODE_TMPDIR is not set
// (Claude Code 2.1.337 `oIt`).
func TestSandboxTmpBase(t *testing.T) {
	for _, k := range []string{"CLAUDE_CODE_TMPDIR", "SXH_TMPDIR", "CLAUDE_TMPDIR", "SXH_SANDBOX_TMPDIR"} {
		t.Setenv(k, "")
	}
	if got := SandboxTmpBase(); got != "" {
		t.Fatalf("unset: %q", got)
	}
	dir := filepath.Join(t.TempDir(), "sb")
	t.Setenv("CLAUDE_TMPDIR", dir)
	if got := SandboxTmpBase(); got != dir {
		t.Fatalf("CLAUDE_TMPDIR: %q", got)
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		t.Fatalf("not created: %v", err)
	}
	t.Setenv("CLAUDE_CODE_TMPDIR", t.TempDir())
	if got := SandboxTmpBase(); got != "" {
		t.Fatalf("CLAUDE_CODE_TMPDIR wins: %q", got)
	}
	t.Setenv("CLAUDE_CODE_TMPDIR", "")
	t.Setenv("CLAUDE_TMPDIR", "relative/dir")
	if got := SandboxTmpBase(); got != "" {
		t.Fatalf("relative: %q", got)
	}
}
