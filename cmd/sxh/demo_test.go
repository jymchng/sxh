package main

import "testing"

// OWN-041, fact 16:34: IS_DEMO (or SXH_IS_DEMO), set to anything, is
// demo mode: the launch asks for folder trust as usual and skips the
// start-up steps after it (the Bypass Permissions warning, the project
// MCP server approvals).
func TestDemoMode(t *testing.T) {
	t.Setenv("IS_DEMO", "")
	t.Setenv("SXH_IS_DEMO", "")
	if demoMode() {
		t.Fatal("demo mode without the variable")
	}
	t.Setenv("IS_DEMO", "0") // Claude Code tests Boolean(value): any text
	if !demoMode() {
		t.Fatal("IS_DEMO=0 is demo mode in Claude Code")
	}
	t.Setenv("IS_DEMO", "")
	t.Setenv("SXH_IS_DEMO", "1")
	if !demoMode() {
		t.Fatal("SXH_IS_DEMO")
	}
}
