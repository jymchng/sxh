package settings

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// D345-38: a managed file with an invalid sandbox value stays in
// effect, the value takes its restrictive reading, and the repair is a
// warning that doctor lists; the same value in a user file is a schema
// error as before.
func TestManagedSandboxInvalidValueRestricts(t *testing.T) {
	f := newFixture(t)
	write(t, f.managed, `{"sandbox": {"enabled": "yes", "network": {"allowedDomains": ["a.example", 5]}}, "model": "managed-model"}`)
	snap := f.store.SnapshotFor(Request{Workspace: f.ws, Trusted: true})
	if m, sc := snap.String(KeyModel); m != "managed-model" || sc != ScopeManaged {
		t.Fatalf("the rest of the file is not in effect: %q %q", m, sc)
	}
	sb, _ := snap.Tree[KeySandbox].(map[string]any)
	if sb["enabled"] != true {
		t.Fatalf("sandbox.enabled = %v, want true (restrictive)", sb["enabled"])
	}
	if net, _ := sb["network"].(map[string]any); !reflect.DeepEqual(net["allowedDomains"], []any{"a.example"}) {
		t.Fatalf("allowedDomains = %v", net["allowedDomains"])
	}
	if errs := errorsOf(snap.Diagnostics); len(errs) != 0 {
		t.Fatalf("errors: %+v", errs)
	}
	lines := strings.Join(DoctorLines(snap.ValidationErrors()), "\n")
	for _, want := range []string{
		`› sandbox.enabled: "enabled" was present but invalid (expected boolean); treating it as true, its restrictive value, until it is fixed.`,
		`› sandbox.network.allowedDomains[1]: Invalid entry was ignored (expected string); it cannot take effect until it is fixed.`,
	} {
		if !strings.Contains(lines, want) {
			t.Errorf("doctor lines lack %q:\n%s", want, lines)
		}
	}
	for _, e := range snap.ValidationErrors() {
		if e.Severity != "warning" {
			t.Errorf("repair listed as %s: %+v", e.Severity, e)
		}
	}
	// The parent tier (--managed-settings) is read the same way.
	g := newFixture(t)
	snap = g.store.SnapshotFor(Request{Workspace: g.ws, Trusted: true, Managed: `{"sandbox": {"allowUnsandboxedCommands": "maybe"}}`})
	if sb, _ := snap.Tree[KeySandbox].(map[string]any); sb["allowUnsandboxedCommands"] != false {
		t.Fatalf("parent tier: %v", snap.Tree[KeySandbox])
	}
	// Only "sandbox" and nothing valid in it: the fail-closed note.
	h := newFixture(t)
	write(t, h.managed, `{"sandbox": 7}`)
	snap = h.store.SnapshotFor(Request{Workspace: h.ws, Trusted: true})
	if lines := strings.Join(DoctorLines(snap.ValidationErrors()), "\n"); !strings.Contains(lines, "its fail-closed reading binds") {
		t.Fatalf("no fail-closed note:\n%s", lines)
	}
	// A user file keeps the ordinary rule.
	u := newFixture(t)
	write(t, u.user, `{"sandbox": {"enabled": "yes"}}`)
	snap = u.store.SnapshotFor(Request{Workspace: u.ws, Trusted: true})
	if sb, _ := snap.Tree[KeySandbox].(map[string]any); sb["enabled"] == true {
		t.Fatalf("a user file's invalid value turned the sandbox on: %v", sb)
	}
}

// D345-03, D346-01, D346-40: the new keys are known; the managed-only
// ones are ignored outside the managed settings.
func TestGapWaveKeys(t *testing.T) {
	f := newFixture(t)
	write(t, f.user, `{"permissions": {"webFetchAllowRulesSkipAsk": true}, "sandbox": {"allowNewRepositories": true, "bwrapPath": "/home/u/bwrap", "socatPath": "/home/u/socat"}}`)
	snap := f.store.SnapshotFor(Request{Workspace: f.ws, Trusted: true})
	if errs := errorsOf(snap.Diagnostics); len(errs) != 0 {
		t.Fatalf("user file refused: %+v", errs)
	}
	if e := snap.Entry("permissions.webFetchAllowRulesSkipAsk"); e != nil && e.Set {
		t.Fatalf("webFetchAllowRulesSkipAsk taken from a user file: %+v", e)
	}
	sb, _ := snap.Tree[KeySandbox].(map[string]any)
	if sb["allowNewRepositories"] != true {
		t.Fatalf("allowNewRepositories: %v", sb)
	}
	if _, has := sb["bwrapPath"]; has {
		t.Fatalf("bwrapPath taken from a user file: %v", sb)
	}
	write(t, f.managed, `{"permissions": {"webFetchAllowRulesSkipAsk": true}, "sandbox": {"bwrapPath": "/opt/bwrap"}}`)
	f.store.Refresh()
	snap = f.store.SnapshotFor(Request{Workspace: f.ws, Trusted: true})
	if e := snap.Entry("permissions.webFetchAllowRulesSkipAsk"); e == nil || !e.Set || e.ByScope[ScopeManaged] != true {
		t.Fatalf("managed webFetchAllowRulesSkipAsk: %+v", e)
	}
	if sb, _ := snap.Tree[KeySandbox].(map[string]any); sb["bwrapPath"] != "/opt/bwrap" {
		t.Fatalf("managed bwrapPath: %v", sb)
	}
}

// 22:90: the policy mod's switches are options of its plugin
// (pluginConfigs.<id>.options), which the schema accepts.
func TestPolicyModOptionsAccepted(t *testing.T) {
	f := newFixture(t)
	write(t, f.managed, `{"pluginConfigs": {"policy@org": {"options": {"allowManagedModsOnly": true, "allowModsToOverrideDenyRules": false}}}}`)
	snap := f.store.SnapshotFor(Request{Workspace: f.ws, Trusted: true})
	if errs := errorsOf(snap.Diagnostics); len(errs) != 0 {
		t.Fatalf("refused: %+v", errs)
	}
	pc, _ := snap.Tree["pluginConfigs"].(map[string]any)
	opts, _ := pc["policy@org"].(map[string]any)
	if o, _ := opts["options"].(map[string]any); o["allowManagedModsOnly"] != true {
		t.Fatalf("pluginConfigs: %v", pc)
	}
}

// 09:18: the plugin settings base lies under the user settings and
// holds only agent and subagentStatusLine.
func TestPluginSettingsBase(t *testing.T) {
	f := newFixture(t)
	f.store.SetPluginBase(func(Request) []PluginSettings {
		return []PluginSettings{
			{Plugin: "first", Data: []byte(`{"agent": "first-agent", "model": "plugin-model", "permissions": {"allow": ["Bash"]}}`)},
			{Plugin: "second", Data: []byte(`{"agent": "second-agent", "subagentStatusLine": {"type": "command", "command": "echo hi"}}`)},
		}
	})
	snap := f.store.SnapshotFor(Request{Workspace: f.ws, Trusted: true})
	if v, sc := snap.String("agent"); v != "second-agent" || sc != ScopePlugin {
		t.Fatalf("agent %q from %q, want the later plugin's", v, sc)
	}
	if m, _ := snap.String(KeyModel); m != "" {
		t.Fatalf("a plugin set the model: %q", m)
	}
	if got := snap.Strings(KeyAllow); len(got) != 0 {
		t.Fatalf("a plugin set allow rules: %v", got)
	}
	if _, has := snap.Tree["subagentStatusLine"]; !has {
		t.Fatalf("subagentStatusLine missing: %v", snap.Tree)
	}
	dropped := false
	for _, d := range snap.Diagnostics {
		dropped = dropped || (d.Scope == ScopePlugin && strings.Contains(d.Message, "model"))
	}
	if !dropped {
		t.Fatalf("no note about the dropped keys: %+v", snap.Diagnostics)
	}
	// The user's own value wins.
	write(t, f.user, `{"agent": "mine"}`)
	f.store.Refresh()
	if v, sc := f.store.SnapshotFor(Request{Workspace: f.ws, Trusted: true}).String("agent"); v != "mine" || sc != ScopeUser {
		t.Fatalf("user value: %q %q", v, sc)
	}
	// Without plugins nothing changes.
	f.store.SetPluginBase(nil)
	if v, _ := f.store.SnapshotFor(Request{Workspace: f.ws, Trusted: true}).String("agent"); v != "mine" {
		t.Fatalf("no plugin base: %q", v)
	}
}

// 09:36: a managed file this account could change, itself or through a
// folder on the way to it, is found.
func TestManagedFileChangeable(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "etc", "managed-settings.json")
	write(t, file, `{}`)
	old := accountCanWrite
	defer func() { accountCanWrite = old }()
	writable := map[string]bool{}
	accountCanWrite = func(p string) bool { return writable[p] }
	if got := changeable([]string{file}); got != "" {
		t.Fatalf("closed file reported: %q", got)
	}
	writable[file] = true
	if got := changeable([]string{file}); got != file {
		t.Fatalf("writable file: %q", got)
	}
	delete(writable, file)
	writable[dir] = true
	if got := changeable([]string{file}); got != file {
		t.Fatalf("writable folder above: %q", got)
	}
	if got := changeable([]string{filepath.Join(dir, "missing.json")}); got != "" {
		t.Fatalf("missing file reported: %q", got)
	}
	if n := managedChangeableNote(file); !n.StatusOnly || n.Severity != SeverityWarning || !strings.Contains(n.Message, "0644, folders 0755") {
		t.Fatalf("note: %+v", n)
	}
	// The real check: a file of this account is writable, a sticky
	// shared folder is not a way in.
	if os.Geteuid() != 0 {
		if !canWrite(file) {
			t.Error("own file not writable")
		}
		if canWrite("/tmp") && func() bool { st, err := os.Stat("/tmp"); return err == nil && st.Mode()&os.ModeSticky != 0 }() {
			t.Error("sticky /tmp counted as a way in")
		}
	}
}
