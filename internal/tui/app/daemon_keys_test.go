package app

import "testing"

// AUTH-09 (security review 2026-12-11): a terminal that is a session's
// shell never offers its keys to the daemon.
func TestDaemonKeysOfferSkipsSessionShells(t *testing.T) {
	old := keyLookupEnv
	t.Cleanup(func() { keyLookupEnv = old })
	for _, tc := range []struct {
		env  map[string]string
		want bool
	}{
		{map[string]string{}, false},
		{map[string]string{"SXH_SESSION_ID": "ses-1"}, true},
		{map[string]string{"SXHCODE": "1"}, true},
		{map[string]string{"CLAUDECODE": "1"}, true},
		{map[string]string{"CLAUDECODE": "0"}, false},
	} {
		keyLookupEnv = func(k string) (string, bool) { v, ok := tc.env[k]; return v, ok }
		if got := insideSessionEnv(); got != tc.want {
			t.Errorf("%v: insideSessionEnv = %v", tc.env, got)
		}
	}
}
