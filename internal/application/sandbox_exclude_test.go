package application

import (
	"testing"

	"github.com/sxh-io/sxh/internal/settings"
)

// D352-45 (Claude Code 2.1.352, live on 2.1.353): --settings that turn
// the sandbox on do not refuse /sandbox exclude; the exclusion is
// refused when the session loads no local settings beside them, and
// when they set allowUnsandboxedCommands to false.
func TestSandboxExcludeUnderFlagSettings(t *testing.T) {
	on := `{"sandbox":{"enabled":true}}`
	strict := `{"sandbox":{"enabled":true,"allowUnsandboxedCommands":false}}`
	for _, c := range []struct {
		name    string
		files   map[settings.Scope]string
		sources string
		text    string
		reason  string
	}{
		{"no --settings", map[settings.Scope]string{settings.ScopeUser: on}, "", "", ""},
		{"user settings, local off", map[settings.Scope]string{settings.ScopeUser: on}, "user,project", "", ""},
		{"user strict", map[settings.Scope]string{settings.ScopeUser: strict}, "", "", ""},
		{"--settings on", map[settings.Scope]string{settings.ScopeFlag: on}, "", "", ""},
		{"--settings on, local off", map[settings.Scope]string{settings.ScopeFlag: on}, "user", SandboxExcludeNoProject, "no_project_scope"},
		{"--settings on, no sources", map[settings.Scope]string{settings.ScopeFlag: on}, "none", SandboxExcludeNoProject, "no_project_scope"},
		{"--settings strict", map[settings.Scope]string{settings.ScopeFlag: strict}, "", SandboxExcludeFlagStrict, "flag_strict"},
		{"--settings strict, user off", map[settings.Scope]string{settings.ScopeFlag: strict}, "project,local", SandboxExcludeFlagStrict, "flag_strict"},
	} {
		snap := presetSnap(c.files)
		snap.Sources = c.sources
		if text, reason := sandboxExcludeUseless(snap); text != c.text || reason != c.reason {
			t.Errorf("%s: %q (%s)", c.name, text, reason)
		}
	}
	const a = "Nothing excluded. This session can't exclude a command for just this project.\nAdd the pattern to sandbox.excludedCommands in --settings, then restart sxh."
	const b = "Nothing excluded. --settings sets allowUnsandboxedCommands to false, so project exclusions are ignored.\nAdd the pattern to sandbox.excludedCommands in --settings, then restart sxh."
	if SandboxExcludeNoProject != a || SandboxExcludeFlagStrict != b {
		t.Error("texts changed")
	}
	// The flag scope alone no longer locks an exclusion.
	if !sandboxLocked(presetSnap(map[settings.Scope]string{settings.ScopeFlag: on})) || sandboxLockedBy(presetSnap(map[settings.Scope]string{settings.ScopeFlag: on}), settings.ScopeManaged) {
		t.Error("lock detection")
	}
}
