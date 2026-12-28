package ide

import (
	"os/exec"
	"testing"
)

// Claude Code 2.1.358, live (OWN-122): with no `code` on PATH the install
// fails with "Command failed with ENOENT: code --force
// --install-extension anthropic.claude-code" and "Executable not found
// in $PATH: "code"".
func TestInstallFailureOfAMissingCommand(t *testing.T) {
	got := installFailure("code", CommandResult{Code: -1, Err: &exec.Error{Name: "code", Err: exec.ErrNotFound}}, "--force", "--install-extension", ExtensionID)
	want := "Command failed with ENOENT: code --force --install-extension anthropic.claude-code\nExecutable not found in $PATH: \"code\""
	if got != want {
		t.Fatalf("got %q", got)
	}
}
