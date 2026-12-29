package settings

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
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

// Managed settings are read value by value (Claude Code 2.1.346,
// docs/cc-parity/captures/cc-2.1.346/managed-invalid-values): an
// invalid value never drops the file. Locks take their restrictive
// value, allowlists become empty, a block's grants are withheld when
// its restrictions cannot be read, and anything else is ignored alone.
func TestManagedInvalidValuesAreReadOneByOne(t *testing.T) {
	f := newFixture(t)
	write(t, f.managed, `{
		"model": 5, "cleanupPeriodDays": "x", "language": "fr",
		"allowManagedHooksOnly": "yes", "enableAllProjectMcpServers": 3, "disableAutoMode": 7, "allowManagedPermissionRulesOnly": "true",
		"availableModels": 5, "allowedMcpServers": "x", "deniedMcpServers": 5, "allowedHttpHookUrls": ["https://a.example/*", 5],
		"permissions": {"deny": 5, "ask": ["Bash(rm:*)"], "allow": ["Bash(ls)"], "additionalDirectories": ["/x", 3],
			"defaultMode": "acceptEdits", "disableBypassPermissionsMode": true, "denyInsteadOfPrompting": "maybe"},
		"autoMode": {"soft_deny": ["a", 5], "allow": ["b"], "environment": ["c"], "classifyAllShell": 1},
		"worktree": []
	}`)
	snap := f.store.SnapshotFor(Request{Workspace: f.ws, Trusted: true})
	if errs := errorsOf(snap.Diagnostics); len(errs) != 0 {
		t.Fatalf("errors: %+v", errs)
	}
	if v, sc := snap.String("language"); v != "fr" || sc != ScopeManaged {
		t.Fatalf("the rest of the file is not in effect: %q %q", v, sc)
	}
	tree := snap.Tree
	perms, _ := tree["permissions"].(map[string]any)
	auto, _ := tree["autoMode"].(map[string]any)
	for name, got := range map[string]any{
		"allowManagedHooksOnly": tree["allowManagedHooksOnly"], "allowManagedPermissionRulesOnly": tree["allowManagedPermissionRulesOnly"],
		"denyInsteadOfPrompting": perms["denyInsteadOfPrompting"], "classifyAllShell": auto["classifyAllShell"],
	} {
		if got != true {
			t.Errorf("%s = %v, want true", name, got)
		}
	}
	if tree["enableAllProjectMcpServers"] != false || tree["disableAutoMode"] != "disable" || perms["disableBypassPermissionsMode"] != "disable" {
		t.Errorf("locks: %v %v %v", tree["enableAllProjectMcpServers"], tree["disableAutoMode"], perms["disableBypassPermissionsMode"])
	}
	for _, gone := range []string{"model", "cleanupPeriodDays", "deniedMcpServers"} {
		if _, has := tree[gone]; has {
			t.Errorf("%s is still set: %v", gone, tree[gone])
		}
	}
	for _, empty := range []string{"availableModels", "allowedMcpServers"} {
		if l, isList := tree[empty].([]any); !isList || len(l) != 0 {
			t.Errorf("%s = %v, want the empty allowlist", empty, tree[empty])
		}
	}
	if !reflect.DeepEqual(tree["allowedHttpHookUrls"], []any{"https://a.example/*"}) {
		t.Errorf("allowedHttpHookUrls = %v", tree["allowedHttpHookUrls"])
	}
	// permissions.deny could not be read: the grants are withheld.
	if _, has := perms["allow"]; has {
		t.Errorf("permissions.allow stands without deny: %v", perms["allow"])
	}
	if _, has := perms["additionalDirectories"]; has {
		t.Errorf("additionalDirectories stands: %v", perms["additionalDirectories"])
	}
	if perms["defaultMode"] != "default" || !reflect.DeepEqual(perms["ask"], []any{"Bash(rm:*)"}) {
		t.Errorf("defaultMode %v, ask %v", perms["defaultMode"], perms["ask"])
	}
	// autoMode: an entry of soft_deny was dropped, so its grants go too.
	if !reflect.DeepEqual(auto["soft_deny"], []any{"a"}) || auto["allow"] != nil || auto["environment"] != nil {
		t.Errorf("autoMode = %v", auto)
	}
	lines := strings.Join(DoctorLines(snap.ValidationErrors()), "\n")
	for _, want := range []string{
		`› model: Failed schema validation. This field was ignored.`,
		`› cleanupPeriodDays: Failed schema validation. This field was ignored.`,
		`› allowManagedHooksOnly: "allowManagedHooksOnly" was present but invalid; treating it as true (its restrictive value) until it is fixed.`,
		`› enableAllProjectMcpServers: "enableAllProjectMcpServers" was present but invalid; treating it as false (its restrictive value) until it is fixed.`,
		`› disableAutoMode: "disableAutoMode" was present but invalid; treating it as "disable" (its restrictive value) until it is fixed.`,
		`› allowManagedPermissionRulesOnly: "allowManagedPermissionRulesOnly" holds the string "true" where a boolean belongs; reading it as true. Write it without quotes.`,
		`› availableModels: "availableModels" was present but invalid; enforcing an empty allowlist (only the default model is available) until it is fixed.`,
		`› allowedMcpServers: "allowedMcpServers" was present but invalid; enforcing an empty allowlist (no MCP servers admitted) until it is fixed.`,
		`› deniedMcpServers: "deniedMcpServers" was present but invalid and was dropped; its entries cannot be enforced until it is fixed.`,
		`› allowedHttpHookUrls[1]: Invalid entry was ignored: Invalid input: expected string, received number`,
		`› permissions.deny: "deny" was present but invalid (expected array) and was ignored; it cannot take effect until it is fixed.`,
		`› permissions.additionalDirectories[1]: Invalid entry was ignored (expected string); it cannot take effect until it is fixed.`,
		`› permissions.disableBypassPermissionsMode: "disableBypassPermissionsMode" was present but invalid (expected "disable"); treating it as "disable", its restrictive value, until it is fixed.`,
		`› permissions.denyInsteadOfPrompting: "denyInsteadOfPrompting" was present but invalid (expected boolean); treating it as true, its restrictive value, until it is fixed.`,
		`› permissions.allow: "allow" was withheld because "deny" in the same block could not be read; it takes effect again once that is fixed.`,
		`› permissions.additionalDirectories: "additionalDirectories" was withheld because "deny" in the same block could not be read; it takes effect again once that is fixed.`,
		`› permissions.defaultMode: "defaultMode" was withheld because "deny" in the same block could not be read; treating it as "default" until that is fixed.`,
		`› autoMode.soft_deny[1]: Invalid entry was ignored (expected string); it cannot take effect until it is fixed.`,
		`› autoMode.allow: "allow" was withheld because an entry of "soft_deny" in the same block could not be read; it takes effect again once that is fixed.`,
		`› autoMode.classifyAllShell: "classifyAllShell" was present but invalid (expected boolean); treating it as true, its restrictive value, until it is fixed.`,
		`› worktree: "worktree" was present but not an object; treating its locks as their restrictive values (bgIsolation) until it is fixed.`,
	} {
		if !strings.Contains(lines, want) {
			t.Errorf("doctor lines lack %q", want)
		}
	}
	if t.Failed() {
		t.Logf("doctor lines:\n%s", lines)
	}

	// A block that is not an object locks; a list with no string at all
	// cannot be read; a mode that grants nothing stays.
	g := newFixture(t)
	snap = g.store.SnapshotFor(Request{Workspace: g.ws, Trusted: true, Managed: `{"permissions": {"deny": [[1], {"a": 1}], "allow": ["Bash(ls)"], "defaultMode": "plan", "defaultModeX": 1}, "autoMode": "x"}`})
	perms, _ = snap.Tree["permissions"].(map[string]any)
	if perms["allow"] != nil || perms["deny"] != nil {
		t.Errorf("parent tier permissions: %v", perms)
	}
	if auto, _ := snap.Tree["autoMode"].(map[string]any); auto["classifyAllShell"] != true {
		t.Errorf("autoMode not locked: %v", snap.Tree["autoMode"])
	}
	lines = strings.Join(DoctorLines(snap.ValidationErrors()), "\n")
	for _, want := range []string{
		`permissions.deny: "deny" was present but invalid (0: expected string) and was ignored; it cannot take effect until it is fixed.`,
		`autoMode: "autoMode" was present but not an object; treating its locks as their restrictive values (classifyAllShell) until it is fixed.`,
	} {
		if !strings.Contains(lines, want) {
			t.Errorf("parent tier lines lack %q:\n%s", want, lines)
		}
	}
	if strings.Contains(lines, "defaultMode") {
		t.Errorf("plan mode grants nothing and stays:\n%s", lines)
	}

	// A user file keeps the ordinary rule: the file is skipped.
	u := newFixture(t)
	write(t, u.user, `{"model": 5, "language": "fr"}`)
	snap = u.store.SnapshotFor(Request{Workspace: u.ws, Trusted: true})
	if v, _ := snap.String("language"); v == "fr" {
		t.Fatal("a user file with a schema error is in effect")
	}
}

// OWN-122: a managed deny or ask list none of whose rules can be read
// is unreadable as a whole: Claude Code 2.1.358 (live with
// --managed-settings) says so after the skipped rules and withholds
// "allow"; a list that keeps one valid rule only loses the bad ones.
func TestManagedRuleListWithNoValidRuleWithholdsAllow(t *testing.T) {
	messages := func(text string) (out []string, allow any) {
		f := newFixture(t)
		write(t, f.managed, text)
		snap := f.store.SnapshotFor(Request{Workspace: f.ws, Trusted: true})
		for _, d := range snap.Diagnostics {
			if d.Severity == SeverityWarning && d.Kind == KindValidation {
				out = append(out, d.Key+": "+d.Message)
			}
		}
		perms, _ := snap.Tree["permissions"].(map[string]any)
		return out, perms["allow"]
	}
	got, allow := messages(`{"permissions": {"allow": ["Write"], "deny": ["Bash(", "bash"], "ask": ["edit"]}}`)
	for _, want := range []string{
		`permissions.deny: "deny" was present but invalid (0: Malformed Tool(content) rule. Rules take the form Tool or Tool(content) and must end at the closing ")"; parentheses inside the content are literal) and was ignored; it cannot take effect until it is fixed.`,
		`permissions.ask: "ask" was present but invalid (0: Tool names must start with uppercase. Use "Edit") and was ignored; it cannot take effect until it is fixed.`,
		`permissions.allow: "allow" was withheld because "deny" and "ask" in the same block could not be read; it takes effect again once that is fixed.`,
		`permissions.deny: Invalid permission rule "bash" was skipped: Tool names must start with uppercase. Use "Bash"`,
	} {
		if !slices.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, strings.Join(got, "\n"))
		}
	}
	if allow != nil {
		t.Errorf("allow is in effect: %v", allow)
	}
	// One valid rule beside the bad one: nothing is withheld.
	got, allow = messages(`{"permissions": {"allow": ["Write"], "deny": ["Bash(", "Read(x)"]}}`)
	if len(got) != 1 || !strings.Contains(got[0], `Invalid permission rule "Bash(" was skipped`) {
		t.Errorf("a list with a valid rule: %q", got)
	}
	if l, _ := allow.([]any); len(l) != 1 {
		t.Errorf("allow = %v, want [Write]", allow)
	}
	// An allow list of bad rules alone draws only its skipped rule.
	if got, _ = messages(`{"permissions": {"allow": ["read"]}}`); len(got) != 1 {
		t.Errorf("a bad allow list: %q", got)
	}
}
