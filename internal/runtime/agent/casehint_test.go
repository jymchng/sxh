package agent

import (
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
)

// OWN-122: a call to an offered tool's name in another case gets Claude
// Code 2.1.358's hint, when the tool is one that tool search never
// defers; the API's names of its web tools point to the session's
// (live, parity runs oddtools and oddnames).
func TestUnavailableToolCaseHint(t *testing.T) {
	allowed := map[string]tools.Definition{"Read": {}, "Bash": {}, "TodoWrite": {}, "WebFetch": {}, "mcp__odd__multi": {}}
	quiet := map[string]bool{"TodoWrite": true, "WebFetch": true, "WebSearch": true}
	for name, want := range map[string]string{
		"read":       "<tool_use_error>Error: No such tool available: read. Tool names are case-sensitive: call Read instead.</tool_use_error>",
		"BASH":       "<tool_use_error>Error: No such tool available: BASH. Tool names are case-sensitive: call Bash instead.</tool_use_error>",
		"bAsh":       "<tool_use_error>Error: No such tool available: bAsh. Tool names are case-sensitive: call Bash instead.</tool_use_error>",
		"Frobnicate": "<tool_use_error>Error: No such tool available: Frobnicate</tool_use_error>",
		"todowrite":  "<tool_use_error>Error: No such tool available: todowrite</tool_use_error>",
		"webfetch":   "<tool_use_error>Error: No such tool available: webfetch</tool_use_error>",
		"web_fetch":  "<tool_use_error>Error: No such tool available: web_fetch. Call WebFetch instead.</tool_use_error>",
		// WebSearch is not offered here.
		"web_search":      "<tool_use_error>Error: No such tool available: web_search</tool_use_error>",
		"mcp__odd__Multi": "<tool_use_error>Error: No such tool available: mcp__odd__Multi</tool_use_error>",
		// A tool with its own sentence keeps it.
		"Glob": UnavailableToolText("Glob"),
	} {
		if got := withCaseHint(UnavailableToolText(name), name, allowed, quiet); got != want {
			t.Errorf("%s:\n got %q\nwant %q", name, got, want)
		}
	}
}
