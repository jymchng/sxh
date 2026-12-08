package application

import "testing"

// Claude Code 2.1.337: Glob and Grep are offered when the launch's
// --tools list or an --allowedTools rule names one of them.
func TestNamesSearchTool(t *testing.T) {
	for _, c := range []struct {
		cfg  map[string]string
		want bool
	}{
		{nil, false},
		{map[string]string{ConfigTools: "default"}, false},
		{map[string]string{ConfigTools: "Bash,Read"}, false},
		{map[string]string{ConfigTools: "Bash,Grep"}, true},
		{map[string]string{ConfigTools: "Glob"}, true},
		{map[string]string{ConfigCLIPermissionRules: `{"allow":["Bash(git *)"]}`}, false},
		{map[string]string{ConfigCLIPermissionRules: `{"allow":["Grep(*)"]}`}, true},
		{map[string]string{ConfigCLIPermissionRules: `{"allow":["Glob"]}`}, true},
		{map[string]string{ConfigCLIPermissionRules: `{"deny":["Glob"]}`}, false},
	} {
		if got := namesSearchTool(c.cfg); got != c.want {
			t.Errorf("%v: %v, want %v", c.cfg, got, c.want)
		}
	}
}
