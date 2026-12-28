package agent

import (
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
)

// OWN-122: a call to an offered tool's name in another case gets Claude
// Code 2.1.358's hint (live, parity run oddtools: `read`, `bash`).
func TestUnavailableToolCaseHint(t *testing.T) {
	allowed := map[string]tools.Definition{"Read": {}, "Bash": {}, "TodoWrite": {}}
	for name, want := range map[string]string{
		"read":       "<tool_use_error>Error: No such tool available: read. Tool names are case-sensitive: call Read instead.</tool_use_error>",
		"BASH":       "<tool_use_error>Error: No such tool available: BASH. Tool names are case-sensitive: call Bash instead.</tool_use_error>",
		"Frobnicate": "<tool_use_error>Error: No such tool available: Frobnicate</tool_use_error>",
		// A tool with its own sentence keeps it.
		"Glob": UnavailableToolText("Glob"),
	} {
		if got := withCaseHint(UnavailableToolText(name), name, allowed); got != want {
			t.Errorf("%s:\n got %q\nwant %q", name, got, want)
		}
	}
}
