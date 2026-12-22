package config

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func repairOf(t *testing.T, doc string) (map[string]any, []SandboxRepair, bool) {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(doc))
	dec.UseNumber()
	var top map[string]any
	if err := dec.Decode(&top); err != nil {
		t.Fatal(err)
	}
	r, only := RepairManagedSandbox(top)
	return top, r, only
}

// D345-38: an invalid value of the managed "sandbox" object takes its
// restrictive reading or is ignored, each with Claude Code 2.1.346's
// message (docs/cc-parity/captures/cc-2.1.346/managed-sandbox-invalid).
func TestRepairManagedSandbox(t *testing.T) {
	top, repairs, only := repairOf(t, `{"sandbox": {
		"enabled": "yes", "autoAllowBashIfSandboxed": 1, "allowUnsandboxedCommands": "no", "failIfUnavailable": "true",
		"allowNewRepositories": "x", "allowManagedExcludedCommandsOnly": null,
		"excludedCommands": "git", "bwrapPath": 3,
		"network": {"strictAllowlist": "on", "allowedDomains": ["a.example", 7, "b.example"], "deniedDomains": {}, "httpProxyPort": "80", "allowLocalBinding": true},
		"filesystem": "all",
		"ignoreViolations": [],
		"credentials": {"preset": "loose", "files": "x", "allowPlaintextInject": "yes"}
	}}`)
	if only {
		t.Fatal("network.allowLocalBinding applied as written: not fail-closed only")
	}
	want := map[string]any{
		"enabled": true, "autoAllowBashIfSandboxed": false, "allowUnsandboxedCommands": false,
		"allowNewRepositories": false, "allowManagedExcludedCommandsOnly": true,
		// deniedDomains could not be read: allowedDomains is withheld.
		"network":     map[string]any{"strictAllowlist": true, "allowLocalBinding": true},
		"filesystem":  map[string]any{"allowManagedReadPathsOnly": true, "disabled": false},
		"credentials": map[string]any{"preset": "standard", "allowPlaintextInject": false},
	}
	if got := top["sandbox"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("repaired sandbox:\n got %v\nwant %v", got, want)
	}
	msgs := map[string]string{}
	for _, r := range repairs {
		msgs[r.Path] = r.Message
	}
	for path, msg := range map[string]string{
		"sandbox.enabled":                          `"enabled" was present but invalid (expected boolean); treating it as true, its restrictive value, until it is fixed.`,
		"sandbox.autoAllowBashIfSandboxed":         `"autoAllowBashIfSandboxed" was present but invalid (expected boolean); treating it as false, its restrictive value, until it is fixed.`,
		"sandbox.allowManagedExcludedCommandsOnly": `"allowManagedExcludedCommandsOnly" was present but invalid (expected boolean); treating it as true, its restrictive value, until it is fixed.`,
		"sandbox.failIfUnavailable":                `"failIfUnavailable" was present but invalid (expected boolean) and was ignored, not treated as true; it cannot take effect until it is fixed.`,
		"sandbox.excludedCommands":                 `"excludedCommands" was present but invalid (expected array) and was ignored; it cannot take effect until it is fixed.`,
		"sandbox.bwrapPath":                        `"bwrapPath" was present but invalid (failed validation) and was ignored; it cannot take effect until it is fixed.`,
		"sandbox.network.strictAllowlist":          `"strictAllowlist" was present but invalid (expected boolean); treating it as true, its restrictive value, until it is fixed.`,
		"sandbox.network.allowedDomains[1]":        `Invalid entry was ignored (expected string); it cannot take effect until it is fixed.`,
		"sandbox.network.allowedDomains":           `"allowedDomains" was withheld because "deniedDomains" in the same block could not be read; it takes effect again once that is fixed.`,
		"sandbox.network.deniedDomains":            `"deniedDomains" was present but invalid (expected array) and was ignored; it cannot take effect until it is fixed.`,
		"sandbox.network.httpProxyPort":            `"httpProxyPort" was present but invalid (expected number) and was ignored; it cannot take effect until it is fixed.`,
		"sandbox.filesystem":                       `"filesystem" was present but not an object; treating its locks as their restrictive values (allowManagedReadPathsOnly, disabled) until it is fixed.`,
		"sandbox.ignoreViolations":                 `"ignoreViolations" was present but invalid (expected record) and was ignored; it cannot take effect until it is fixed.`,
		"sandbox.credentials.preset":               `Invalid value. "preset" was read as "standard". Sandboxed commands cannot read the known credential stores until it is fixed.`,
		"sandbox.credentials.files":                `Invalid value. "files" was ignored; these credential entries are NOT protected until it is fixed.`,
	} {
		if msgs[path] != msg {
			t.Errorf("%s:\n got %q\nwant %q", path, msgs[path], msg)
		}
	}

	// A valid object is left alone.
	valid := `{"sandbox": {"enabled": true, "network": {"allowedDomains": ["a"], "httpProxyPort": 8080}, "filesystem": {"denyRead": ["~/.ssh"]}}, "model": "m"}`
	top, repairs, _ = repairOf(t, valid)
	if len(repairs) != 0 {
		t.Fatalf("valid object repaired: %v", repairs)
	}
	if b, _ := json.Marshal(top); !json.Valid(b) || !strings.Contains(string(b), `"httpProxyPort":8080`) {
		t.Fatalf("valid object changed: %s", b)
	}

	// "sandbox" that is no object: every lock restrictive, enabled not
	// among them; with nothing else in the file the fail-closed reading
	// is the source's only content.
	top, repairs, only = repairOf(t, `{"sandbox": "on"}`)
	sb := top["sandbox"].(map[string]any)
	if _, has := sb["enabled"]; has || sb["allowUnsandboxedCommands"] != false || sb["network"].(map[string]any)["strictAllowlist"] != true || !only {
		t.Fatalf("sandbox not an object: %v (only=%v)", sb, only)
	}
	if len(repairs) != 1 || !strings.HasPrefix(repairs[0].Message, `"sandbox" was present but not an object; treating its locks as their restrictive values (autoAllowBashIfSandboxed, allowUnsandboxedCommands, network, filesystem, credentials, windows,`) {
		t.Fatalf("repairs: %v", repairs)
	}
	if _, _, only = repairOf(t, `{"sandbox": {"enabled": "yes"}, "model": "m"}`); only {
		t.Fatal("another key in the file: not the only policy content")
	}
	if _, _, only = repairOf(t, `{"sandbox": {"enabled": "yes"}}`); !only {
		t.Fatal("nothing applied as written and no other key: fail-closed only")
	}
}

// D345-38 for the daemon: the managed source's invalid sandbox value
// restricts (the sandbox is on) instead of failing the load, and is
// listed; D346-40: only a managed source sets the bwrap path.
func TestManagedSandboxSources(t *testing.T) {
	cfg := Default()
	sources := []Source{
		{Label: SourceUser, Path: "/u/settings.json", Doc: json.RawMessage(`{"sandbox": {"bwrapPath": "/home/u/bin/bwrap"}}`)},
		{Label: SourceManaged, Path: "/etc/sxh/managed-settings.json", Doc: json.RawMessage(`{"sandbox": {"enabled": "yes", "failIfUnavailable": true}}`)},
	}
	if err := applySources(&cfg, sources); err != nil {
		t.Fatalf("applySources: %v", err)
	}
	if !cfg.Sandbox.Enabled || !cfg.Sandbox.FailIfUnavailable {
		t.Fatalf("sandbox: %+v", cfg.Sandbox)
	}
	if len(cfg.SandboxRepairs) != 1 || !strings.Contains(cfg.SandboxRepairs[0].Path, "(sandbox.enabled)") || !strings.Contains(cfg.SandboxRepairs[0].Message, "treating it as true") {
		t.Fatalf("repairs: %+v", cfg.SandboxRepairs)
	}
	if cfg.Sandbox.BwrapPath != "" {
		t.Fatalf("a user file set the bwrap path: %q", cfg.Sandbox.BwrapPath)
	}
	sources[1].Doc = json.RawMessage(`{"sandbox": {"bwrapPath": "/opt/bwrap/bin/bwrap"}}`)
	if got := ManagedBwrapPath(sources); got != "/opt/bwrap/bin/bwrap" {
		t.Fatalf("ManagedBwrapPath = %q", got)
	}
	cfg = Default()
	if err := applySources(&cfg, sources); err != nil || cfg.Sandbox.BwrapPath != "/opt/bwrap/bin/bwrap" {
		t.Fatalf("managed bwrapPath: %q %v", cfg.Sandbox.BwrapPath, err)
	}
}

// The granting lists of a sandbox object are withheld when one of its
// restricting lists cannot be read or loses an entry (live 2.1.346).
func TestRepairManagedSandboxWithholdsGrants(t *testing.T) {
	top, repairs, _ := repairOf(t, `{"sandbox": {"filesystem": {"denyRead": ["/x", 5], "denyWrite": 7, "allowWrite": ["/w"], "allowRead": ["/r"]},
		"network": {"deniedDomains": ["d.example"], "allowedDomains": ["a.example"]}}}`)
	sb := top["sandbox"].(map[string]any)
	if got, want := sb["filesystem"], (map[string]any{"denyRead": []any{"/x"}}); !reflect.DeepEqual(got, want) {
		t.Fatalf("filesystem: %v", got)
	}
	if got := sb["network"].(map[string]any)["allowedDomains"]; !reflect.DeepEqual(got, []any{"a.example"}) {
		t.Fatalf("a readable deny list withholds nothing: %v", got)
	}
	msgs := map[string]string{}
	for _, r := range repairs {
		msgs[r.Path] = r.Message
	}
	for _, g := range []string{"allowWrite", "allowRead"} {
		want := `"` + g + `" was withheld because "denyWrite" and an entry of "denyRead" in the same block could not be read; it takes effect again once that is fixed.`
		if msgs["sandbox.filesystem."+g] != want {
			t.Errorf("%s: %q", g, msgs["sandbox.filesystem."+g])
		}
	}
}

// A deny entry of the managed settings that names no path is left out,
// and the lists that open paths are withheld (Claude Code 2.1.354, live:
// captures cc-2.1.354/sandbox-allow-deny, mg2 and mg3).
func TestRepairManagedSandboxDeny(t *testing.T) {
	fs := map[string]any{"deny": []any{"~/priv", json.Number("7"), map[string]any{"path": []any{}}}, "allow": []any{"~/a"}, "allowWrite": []any{"~/b"}, "allowRead": []any{"~/c"}}
	repairs, _ := RepairManagedSandbox(map[string]any{"sandbox": map[string]any{"filesystem": fs}})
	if len(fs) != 1 || !reflect.DeepEqual(fs["deny"], []any{"~/priv"}) {
		t.Fatalf("left: %v", fs)
	}
	var got []string
	for _, r := range repairs {
		got = append(got, r.Path+": "+r.Message)
	}
	for _, want := range []string{
		"sandbox.filesystem.deny[2]: Invalid entry was ignored (failed validation); it cannot take effect until it is fixed.",
		"sandbox.filesystem.deny[3]: Invalid entry was ignored (nested value: failed validation); it cannot take effect until it is fixed.",
		`sandbox.filesystem.allowWrite: "allowWrite" was withheld because an entry of "deny" in the same block could not be read; it takes effect again once that is fixed.`,
	} {
		if !slices.Contains(got, want) {
			t.Errorf("no %q in %q", want, got)
		}
	}
}
