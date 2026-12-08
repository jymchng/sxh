package extmodule

import "testing"

// TestRunTrustIgnoresPersisted (PROMPT-24): Claude Code 2.1.337 reads
// the folder of a print-mode session as trusted (Sg), and with
// --ignore-persisted-trust as untrusted whatever was recorded (uve),
// leaving pending .mcp.json servers pending (J_ in y0t).
func TestRunTrustIgnoresPersisted(t *testing.T) {
	sel, _ := selOf(map[string]string{ConfigMCPNonInteractive: "true"})
	if !sel.runTrusted() || sel.trustIgnored() || !sel.autoApprove(false) {
		t.Fatalf("print mode: %+v", sel)
	}
	sel, _ = selOf(map[string]string{ConfigMCPNonInteractive: "true", "ignore_persisted_trust": "true"})
	if sel.runTrusted() || !sel.trustIgnored() || sel.autoApprove(true) {
		t.Fatalf("print mode with --ignore-persisted-trust: %+v", sel)
	}
	sel, _ = selOf(map[string]string{"ignore_persisted_trust": "true"})
	if sel.runTrusted() || sel.trustIgnored() {
		t.Fatalf("interactive with --ignore-persisted-trust: %+v", sel)
	}
	a, _ := selOf(map[string]string{ConfigMCPNonInteractive: "true"})
	b, _ := selOf(map[string]string{ConfigMCPNonInteractive: "true", "ignore_persisted_trust": "true"})
	if a.variant() == b.variant() {
		t.Fatal("the two selections share a snapshot")
	}
}
