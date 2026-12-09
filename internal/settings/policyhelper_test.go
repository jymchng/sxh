package settings

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
)

// The policy helper's output is the managed tier of every session: it
// replaces the managed files (or merges over them), and a refresh that
// changes it is reported as a change of the managed scope.
func TestStorePolicyHelper(t *testing.T) {
	keys := config.PolicyPlatforms()
	if len(keys) == 0 {
		t.Skip("no policy platform key for this system")
	}
	dir := t.TempDir()
	state := filepath.Join(dir, "value")
	if err := os.WriteFile(state, []byte("helper"), 0o644); err != nil {
		t.Fatal(err)
	}
	helper := filepath.Join(dir, "helper.sh")
	if err := os.WriteFile(helper, []byte("#!/bin/sh\necho \"{\\\"managedSettings\\\":{\\\"language\\\":\\\"$(cat '"+state+"')\\\"}}\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	managed := filepath.Join(dir, "managed-settings.json")
	write := func(behavior string) {
		t.Helper()
		body := `{"language":"file","outputStyle":"Explanatory","policyHelpers":{"` + keys[0] + `":{"path":"` + helper + `","refreshIntervalMs":1000` + behavior + `}}}`
		if err := os.WriteFile(managed, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("")
	config.ResetPolicyForTest()
	t.Cleanup(config.ResetPolicyForTest)
	st := NewStore(Paths{Managed: managed}, nil, dir)
	s := st.Snapshot("", false)
	if v, sc := s.String("language"); v != "helper" || sc != ScopeManaged {
		t.Fatalf("language %q from %s", v, sc)
	}
	if v, _ := s.String("outputStyle"); v != "" {
		t.Fatalf("the replaced managed file still sets outputStyle=%q", v)
	}
	if e := s.Entry("language"); e == nil || e.File != config.PolicyHelperPath {
		t.Fatalf("language entry %+v", e)
	}

	// A refresh with new output.
	if err := os.WriteFile(state, []byte("refreshed"), 0o644); err != nil {
		t.Fatal(err)
	}
	var changed bool
	for i := 0; i < 300 && !changed; i++ {
		for _, c := range st.Refresh() {
			changed = changed || (c.Scope == ScopeManaged && c.Path == config.PolicyHelperPath)
		}
		if !changed {
			waitTick()
		}
	}
	if !changed {
		t.Fatal("the refresh was not reported")
	}
	if v, _ := st.Snapshot("", false).String("language"); v != "refreshed" {
		t.Fatalf("after refresh: %q", v)
	}

	// "merge": the managed file's other keys stay.
	write(`,"outputBehavior":"merge"`)
	st.Refresh()
	s = st.Snapshot("", false)
	if v, _ := s.String("language"); v != "refreshed" {
		t.Fatalf("merge language %q", v)
	}
	if v, _ := s.String("outputStyle"); v != "Explanatory" {
		t.Fatalf("merge outputStyle %q", v)
	}
}

func waitTick() { time.Sleep(20 * time.Millisecond) }
