package application

import (
	"testing"

	"github.com/sxh-io/sxh/internal/settings"
)

// D353-108: "skipWebFetchPreflight": false in the user settings is not
// undone by true in the project's settings file; the local file (and
// the flag and managed settings) still win over the user file
// (docs/cc-parity/captures/cc-2.1.353/user-over-project/skipWebFetchPreflight.txt).
func TestSkipPreflightUserOverProject(t *testing.T) {
	const on, off = `{"skipWebFetchPreflight":true}`, `{"skipWebFetchPreflight":false}`
	cases := []struct {
		name  string
		files map[settings.Scope]string
		want  bool
	}{
		{"unset", nil, false},
		{"project true", map[settings.Scope]string{settings.ScopeProject: on}, true},
		{"user false, project true", map[settings.Scope]string{settings.ScopeUser: off, settings.ScopeProject: on}, false},
		{"user false, project true, local true", map[settings.Scope]string{settings.ScopeUser: off, settings.ScopeProject: on, settings.ScopeLocal: on}, true},
		{"user false, local true", map[settings.Scope]string{settings.ScopeUser: off, settings.ScopeLocal: on}, true},
		{"user false, project true, flag true", map[settings.Scope]string{settings.ScopeUser: off, settings.ScopeProject: on, settings.ScopeFlag: on}, true},
		{"user false, project true, managed true", map[settings.Scope]string{settings.ScopeUser: off, settings.ScopeProject: on, settings.ScopeManaged: on}, true},
		{"user true, project false", map[settings.Scope]string{settings.ScopeUser: on, settings.ScopeProject: off}, false},
		{"user true", map[settings.Scope]string{settings.ScopeUser: on}, true},
	}
	for _, tc := range cases {
		if got := skipPreflightSetting(presetSnap(tc.files)); got != tc.want {
			t.Errorf("%s: skip %v, want %v", tc.name, got, tc.want)
		}
	}
}
