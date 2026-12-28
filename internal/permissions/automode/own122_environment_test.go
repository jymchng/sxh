package automode

import (
	"strings"
	"testing"
)

// Claude Code 2.1.358 (`claude auto-mode defaults`, and the Auto mode
// tab of /permissions, live): an environment entry with nothing to say
// reads "None configured", with no full stop; more follows after " — ".
// sxh wrote "none configured.".
func TestDefaultEnvironmentReadsNoneConfigured(t *testing.T) {
	env := Defaults().Environment
	if len(env) != 21 {
		t.Fatalf("%d entries", len(env))
	}
	for i, want := range []string{
		"**Organization**: None configured",
		"**Primary use of sxh**: software development",
		"**Cloud provider(s)**: None configured",
	} {
		if env[i] != want {
			t.Errorf("entry %d = %q, want %q", i, env[i], want)
		}
	}
	if !strings.HasPrefix(env[4], "**Internal sharing / snippet hosting**: None configured — ") {
		t.Errorf("entry 4 = %q", env[4])
	}
	for _, e := range env {
		if strings.Contains(e, "none configured") || strings.HasSuffix(e, "None configured.") {
			t.Errorf("entry %q", e)
		}
	}
}
