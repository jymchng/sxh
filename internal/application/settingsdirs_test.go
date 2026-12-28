package application

import (
	"path/filepath"
	"reflect"
	"testing"
)

// OWN-122: the settings' additional directories that exist are named in
// the environment text with the session's roots (Claude Code 2.1.358,
// live, parity run oddsettings/add-dirs).
func TestSettingsDirsInTheEnvironmentText(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	missing := filepath.Join(a, "nope")
	got := withSettingsDirs([]string{a}, []string{b, missing, a})
	if !reflect.DeepEqual(got, []string{a, b}) {
		t.Fatalf("roots %v", got)
	}
	if got := withSettingsDirs(nil, []string{missing}); len(got) != 0 {
		t.Fatalf("a missing directory: %v", got)
	}
	text := environmentBody(false, false, "/w", withSettingsDirs(nil, []string{b}), "bash")
	if want := " - Additional working directories:\n  - " + b + "\n"; !containsText(text, want) {
		t.Fatalf("text:\n%s", text)
	}
}

func containsText(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// OWN-122: a launch whose --tools list or --allowedTools rules name a
// todo tool opts the session into the task list tools (Claude Code
// 2.1.358, live, parity run oddtools).
func TestNamesTodoTool(t *testing.T) {
	for _, tc := range []struct {
		cfg  map[string]string
		want bool
	}{
		{map[string]string{ConfigCLIPermissionRules: `{"allow":["Bash","TodoWrite"]}`}, true},
		{map[string]string{ConfigCLIPermissionRules: `{"allow":["TaskCreate(x)"]}`}, true},
		{map[string]string{ConfigCLIPermissionRules: `{"allow":["Bash","Read"]}`}, false},
		{map[string]string{ConfigCLIPermissionRules: `{"deny":["TodoWrite"]}`}, false},
		{map[string]string{ConfigTools: "Bash,TaskList"}, true},
		{map[string]string{ConfigTools: "Bash,Read"}, false},
		{map[string]string{ConfigTools: "default"}, false},
		{nil, false},
	} {
		if got := namesTodoTool(tc.cfg); got != tc.want {
			t.Errorf("%v: %v", tc.cfg, got)
		}
	}
}

// OWN-122: the spending-limit line as Claude Code 2.1.358 writes it
// (live, parity runs oddcli/budget-tiny and oddcli2/budget-big).
func TestBudgetLine(t *testing.T) {
	for _, tc := range []struct {
		spent, limit float64
		want         string
	}{
		{0, 5, "USD budget: $0/$5; $5 remaining"},
		{0, 0.000001, "USD budget: $0/$0.000001; $0.000001 remaining"},
		{0.0006000000000000001, 5, "USD budget: $0.0006000000000000001/$5; $4.9994 remaining"},
		{6, 5, "USD budget: $6/$5; $0 remaining"},
		{0, 0.0000001, "USD budget: $0/$1e-7; $1e-7 remaining"},
	} {
		if got := BudgetLine(tc.spent, tc.limit); got != tc.want {
			t.Errorf("%q, want %q", got, tc.want)
		}
	}
}
