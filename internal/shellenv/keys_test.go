package shellenv

import "testing"

// OWN-100: a client sends only the key variables the daemon names, set
// to a usable value, and none from inside a session's environment.
func TestKeyEnvFor(t *testing.T) {
	environ := []string{"ANTHROPIC_API_KEY=sk-test-a", "OPENAI_API_KEY=", "GW_KEY=sk-test-gw", "OTHER_SECRET=x", "BAD=a\nb", "PATH=/bin"}
	got := KeyEnvFor(environ, []string{"ANTHROPIC_API_KEY", "OPENAI_API_KEY", "GW_KEY", "BAD", "bad name"})
	if len(got) != 2 || got["ANTHROPIC_API_KEY"] != "sk-test-a" || got["GW_KEY"] != "sk-test-gw" {
		t.Fatalf("KeyEnvFor = %v", got)
	}
	if got := KeyEnvFor(environ, nil); got == nil || len(got) != 0 {
		t.Fatalf("no names: %v", got)
	}
	for env, want := range map[string]bool{
		"": false, "SXH_SESSION_ID=ses-1": true, "SXH_SESSION_ID=": false, "SXHCODE=1": true, "CLAUDECODE=1": true, "CLAUDECODE=0": false,
	} {
		if InsideSessionEnv([]string{"PATH=/bin", env}) != want {
			t.Errorf("%q: InsideSessionEnv != %v", env, want)
		}
	}
}
