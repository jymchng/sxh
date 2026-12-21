package extmodule

import (
	"os"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/settings"
)

// guardSnap merges settings files that set key in the given sources
// ('n' unset, 't' true, 'f' false; user, project, local, flag).
func guardSnap(key, combo string) *settings.Snapshot {
	scopes := []settings.Scope{settings.ScopeUser, settings.ScopeProject, settings.ScopeLocal, settings.ScopeFlag}
	bodies := map[settings.Scope]string{}
	for i, c := range combo {
		switch c {
		case 't':
			bodies[scopes[i]] = `{"` + key + `":true}`
		case 'f':
			bodies[scopes[i]] = `{"` + key + `":false}`
		}
	}
	var infos []settings.FileInfo
	for _, sc := range settings.Precedence {
		if body, ok := bodies[sc]; ok {
			infos = append(infos, settings.FileInfo{File: settings.Parse(sc, string(sc)+".json", []byte(body)), Loaded: true})
		}
	}
	return settings.Merge("/w", true, infos, nil, "/home")
}

// D353-108: disableAllHooks true in the user settings is not undone by
// the project's settings file, while the local file and --settings
// still win, for each of the 81 combinations measured on Claude Code
// 2.1.353 (docs/cc-parity/captures/cc-2.1.353/user-over-project/).
func TestDisableAllHooksUserOverProject(t *testing.T) {
	data, err := os.ReadFile("../../../docs/cc-parity/captures/cc-2.1.353/user-over-project/disableAllHooks-2.1.353.txt")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		f := strings.Fields(line)
		if len(f) != 2 || len(f[0]) != 4 {
			t.Fatalf("bad line %q", line)
		}
		n++
		s := guardSnap(keyDisableAllHooks, f[0])
		want, wantBy := hooksAll, ""
		if f[1] == "hook-off" {
			want, wantBy = hooksManagedOnly, "settings"
		}
		if got := hookPolicy(s); got != want {
			t.Errorf("%s: hookPolicy %q, want %q (Claude Code: %s)", f[0], got, want, f[1])
		}
		if got := hooksOffBy(s); got != wantBy {
			t.Errorf("%s: hooksOffBy %q, want %q", f[0], got, wantBy)
		}
	}
	if n != 81 {
		t.Fatalf("%d combinations, want 81", n)
	}
	// The one row that differs from "the last source wins".
	if hookPolicy(guardSnap(keyDisableAllHooks, "tfnn")) != hooksManagedOnly {
		t.Error("user true + project false: the hooks must stay off")
	}
}

// D353-108: disableSkillShellExecution follows the same rule
// (disableSkillShellExecution.txt of the same capture).
func TestDisableSkillShellUserOverProject(t *testing.T) {
	for combo, want := range map[string]bool{
		"tfnn": true, "tffn": false, "nfnn": false, "tnnn": true, "ntnn": true, "ftnn": true, "fnnn": false, "nnnn": false,
		"tfnf": false, "tftn": true,
	} {
		if got := userGuardedBool(guardSnap(keyDisableSkillShellExecution, combo), keyDisableSkillShellExecution, true); got != want {
			t.Errorf("%s: shell off %v, want %v", combo, got, want)
		}
	}
}
