package settings

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Claude Code 2.1.337's settings schema, merge rules, validation and env
// block (CONF-60..79).

// CONF-60: every key of Claude Code's schema is known, with a type, a
// description, and a status (applied, or stored with the reason).
func TestEveryClaudeCodeKeyIsKnown(t *testing.T) {
	n := 0
	for _, k := range Keys() {
		if k.Origin != "claude-code" {
			continue
		}
		n++
		if k.Type == "" || k.Description == "" || (k.Status != StatusApplied && k.Status != StatusStored) {
			t.Fatalf("%s: type %q status %q description %q", k.Name, k.Type, k.Status, k.Description)
		}
		if k.Status == StatusStored && k.Note == "" {
			t.Fatalf("%s is stored without a reason", k.Name)
		}
	}
	if n < 335 {
		t.Fatalf("%d Claude Code keys, want at least the 335 of section 5", n)
	}
	for _, name := range []string{"providers", "daemon", "defaultProfile"} {
		if k, ok := LookupKey(name); !ok || k.Origin != "sxh" {
			t.Fatalf("sxh key %s: %+v", name, k)
		}
	}
}

// CONF-61: a schema error or invalid JSON skips the whole file; unknown
// keys are tolerated without a word; a malformed rule drops only itself;
// the messages are Claude Code's.
func TestValidationAsClaudeCode(t *testing.T) {
	cases := []struct {
		doc      string
		rejected bool
		msg      string
	}{
		{`{"model":"m", ,}`, true, "Invalid or malformed JSON"},
		{`[1,2]`, true, "Expected object, but received array"},
		{`{"totallyUnknownKey": 123, "model": "m"}`, false, ""},
		{`{"cleanupPeriodDays": "x"}`, true, "Expected number, but received string"},
		{`{"permissions": {"allow": "Bash"}}`, true, "Expected array, but received string"},
		{`{"permissions": {"defaultMode": "yolo"}}`, true, `Invalid value. Expected one of: "acceptEdits", "auto", "bypassPermissions", "default", "dontAsk", "plan"`},
		{`{"permissions": {"allow": ["Bash(ls", "Read"]}}`, false, `Invalid permission rule "Bash(ls" was skipped: Malformed Tool(content) rule.`},
		{`{"permissions": {"defaultMode": "manual"}}`, false, ""},
		// OWN-122, live 2.1.358: a tool name in lower case.
		{`{"permissions": {"deny": ["read", "Read"]}}`, false, `Invalid permission rule "read" was skipped: Tool names must start with uppercase. Use "Read"`},
		{`{"permissions": {"ask": ["webFetch"]}}`, false, `Invalid permission rule "webFetch" was skipped: Tool names must start with uppercase. Use "WebFetch"`},
		{`{"permissions": {"deny": ["bash(ls)"]}}`, false, `Invalid permission rule "bash(ls)" was skipped: Tool names must start with uppercase. Use a rule like Bash(ls *) or Edit(src/**)`},
		{`{"permissions": {"deny": ["x"]}}`, false, `Invalid permission rule "x" was skipped: Tool names must start with uppercase. Use a rule like Bash(ls *) or Edit(src/**)`},
		{`{"permissions": {"deny": ["mcp__x", "1Tool", "_T", "Bash(ls *)"]}}`, false, ""},
	}
	for _, c := range cases {
		f := Parse(ScopeUser, "/u/settings.json", []byte(c.doc))
		if f.Rejected != c.rejected {
			t.Fatalf("%s: rejected %v, want %v (%v)", c.doc, f.Rejected, c.rejected, f.Diagnostics)
		}
		if c.msg == "" {
			if len(f.Diagnostics) != 0 {
				t.Fatalf("%s: diagnostics %v", c.doc, f.Diagnostics)
			}
			continue
		}
		if len(f.Diagnostics) == 0 || !strings.HasPrefix(f.Diagnostics[0].Message, c.msg) {
			t.Fatalf("%s: %v, want %q", c.doc, f.Diagnostics, c.msg)
		}
	}
	if f := Parse(ScopeUser, "u", []byte(`{"permissions": {"defaultMode": "manual"}}`)); f.Values[KeyDefaultMode] != "default" {
		t.Fatalf("manual is default: %v", f.Values[KeyDefaultMode])
	}
	// A lenient key with a bad value is unset, the file loads.
	f := Parse(ScopeUser, "u", []byte(`{"effortLevel": "huge", "model": "m"}`))
	if f.Rejected || f.Values[KeyModel] != "m" || f.Values[KeyEffort] != nil {
		t.Fatalf("lenient key: %+v %v", f.Values, f.Diagnostics)
	}
	// The suggestion of permissions.defaultMode.
	f = Parse(ScopeUser, "u", []byte(`{"permissions": {"defaultMode": "yolo"}}`))
	if d := f.Diagnostics[0]; !strings.HasPrefix(d.Suggestion, `Valid modes: "acceptEdits"`) || d.DocLink != "https://code.claude.com/docs/en/iam#permission-modes" {
		t.Fatalf("suggestion: %+v", d)
	}
}

// CONF-62: keys only some sources may set (autoMode, managed-only keys,
// daemon-level keys) are ignored elsewhere, with a note.
func TestKeysOnlySomeSourcesMaySet(t *testing.T) {
	f := Parse(ScopeProject, "/w/.sxh/settings.json", []byte(`{"autoMode": {"allow": ["x"]}, "deniedModels": ["opus"], "providers": {}, "model": "m"}`))
	if f.Rejected || f.Values[KeyModel] != "m" {
		t.Fatalf("file: %+v", f.Diagnostics)
	}
	for _, k := range []string{KeyAutoAllow, KeyDeniedModels, KeyProviders} {
		if _, set := f.Values[k]; set {
			t.Fatalf("%s set from the project", k)
		}
	}
	notes := map[string]string{}
	for _, d := range f.Diagnostics {
		notes[d.Key] = d.Message
		if d.Kind != KindNote {
			t.Fatalf("not a note: %+v", d)
		}
	}
	if !strings.HasPrefix(notes["autoMode"], "settings autoMode in project settings ignored — only user/flag/managed settings may set classifier rules") {
		t.Fatalf("autoMode note: %v", notes)
	}
	if notes[KeyDeniedModels] != `"deniedModels" is only honored from managed settings and was ignored here.` {
		t.Fatalf("deniedModels note: %v", notes)
	}
	if u := Parse(ScopeManaged, "m", []byte(`{"deniedModels": ["opus"]}`)); !reflect.DeepEqual(u.Values[KeyDeniedModels], []string{"opus"}) {
		t.Fatalf("managed deniedModels: %v", u.Values)
	}
}

// CONF-63: merge exceptions: fallbackModel and modelPicker replaced
// whole, extraKnownMarketplaces one level deep, managed re-asserting
// availableModels, maxEffortLevel lowest wins, lists concatenated lower
// source first.
func TestMergeExceptions(t *testing.T) {
	f := newFixture(t)
	write(t, f.user, `{"fallbackModel": ["a", "b"], "modelPicker": {"options": [{"model": "a"}, {"model": "b"}], "replaceBuiltInOptions": true}, "availableModels": ["opus", "sonnet"],
		"extraKnownMarketplaces": {"m1": {"source": {"repo": "u"}, "extra": 1}, "m2": {"source": "u2"}}, "maxEffortLevel": "high",
		"companyAnnouncements": ["u"]}`)
	write(t, ProjectPath(f.ws), `{"fallbackModel": ["c"], "availableModels": ["haiku"],
		"extraKnownMarketplaces": {"m1": {"source": {"path": "p"}}}, "maxEffortLevel": "low", "companyAnnouncements": ["p", "u"]}`)
	write(t, f.managed, `{"availableModels": ["opus"], "maxEffortLevel": "medium", "modelPicker": {"options": [{"model": "c"}]}}`)
	snap := f.store.Snapshot(f.ws, true)
	if got := snap.Strings(KeyFallbackModel); !reflect.DeepEqual(got, []string{"c"}) {
		t.Fatalf("fallbackModel %v", got)
	}
	if v, _ := snap.Lookup("modelPicker"); string(encodeJSON(v)) != `{"options":[{"model":"c"}]}` {
		t.Fatalf("modelPicker %s", encodeJSON(v))
	}
	if got := snap.Strings(KeyAvailable); !reflect.DeepEqual(got, []string{"opus"}) {
		t.Fatalf("availableModels %v", got)
	}
	if v, _ := snap.Lookup("extraKnownMarketplaces"); string(encodeJSON(v)) != `{"m1":{"source":{"path":"p"}},"m2":{"source":"u2"}}` {
		t.Fatalf("extraKnownMarketplaces %s", encodeJSON(v))
	}
	if v, _ := snap.String(KeyMaxEffort); v != "low" {
		t.Fatalf("maxEffortLevel %q", v)
	}
	if got := snap.Strings("companyAnnouncements"); !reflect.DeepEqual(got, []string{"u", "p"}) {
		t.Fatalf("companyAnnouncements %v", got)
	}
}

// CONF-64: the managed drop-ins (managed-settings.d/*.json) merge over the
// managed file in name order; a malformed drop-in is skipped alone; a new
// drop-in is noticed by Refresh.
func TestManagedDropIns(t *testing.T) {
	f := newFixture(t)
	dir := strings.TrimSuffix(f.managed, ".json") + ".d"
	write(t, f.managed, `{"model": "base", "permissions": {"deny": ["WebFetch"]}, "availableModels": ["opus"]}`)
	write(t, filepath.Join(dir, "20-b.json"), `{"model": "b", "availableModels": ["sonnet"]}`)
	write(t, filepath.Join(dir, "10-a.json"), `{"model": "a", "permissions": {"deny": ["Bash(rm:*)"]}}`)
	write(t, filepath.Join(dir, ".hidden.json"), `{"model": "hidden"}`)
	// A drop-in that is not JSON is skipped alone; one with an invalid
	// value is read value by value like every managed file
	// (TestManagedInvalidValuesAreReadOneByOne).
	write(t, filepath.Join(dir, "30-bad.json"), `{"model": "bad"`)
	write(t, filepath.Join(dir, "notes.txt"), `{"model": "txt"}`)
	snap := f.store.Snapshot(f.ws, true)
	if v, sc := snap.String(KeyModel); v != "b" || sc != ScopeManaged {
		t.Fatalf("model %q from %q", v, sc)
	}
	if got := snap.Strings(KeyDeny); !reflect.DeepEqual(got, []string{"WebFetch", "Bash(rm:*)"}) {
		t.Fatalf("deny %v", got)
	}
	if got := snap.Strings(KeyAvailable); !reflect.DeepEqual(got, []string{"opus", "sonnet"}) {
		t.Fatalf("availableModels of the managed files %v", got)
	}
	r := snap.Report()
	if len(r.Errors) != 1 || r.Errors[0].File != filepath.Join(dir, "30-bad.json") || r.Errors[0].Severity != "fatal" {
		t.Fatalf("errors %+v", r.Errors)
	}
	write(t, filepath.Join(dir, "40-c.json"), `{"model": "c"}`)
	if ch := f.store.Refresh(); len(ch) == 0 {
		t.Fatal("a new drop-in is not a change")
	}
	if v, _ := f.store.Snapshot(f.ws, true).String(KeyModel); v != "c" {
		t.Fatalf("model after a new drop-in %q", v)
	}
	if err := os.Remove(filepath.Join(dir, "40-c.json")); err != nil {
		t.Fatal(err)
	}
	f.store.Refresh()
	if v, _ := f.store.Snapshot(f.ws, true).String(KeyModel); v != "b" {
		t.Fatalf("model after removing a drop-in %q", v)
	}
}

// CONF-65: env merges per variable across sources, the global config's
// env lowest; project and local files may not set the refused variables.
func TestEnvSourcesAndRefusals(t *testing.T) {
	dir := t.TempDir()
	global := filepath.Join(dir, ".sxh.json")
	write(t, global, `{"numStartups": 3, "env": {"G": "global", "U": "global", "N": 7}}`)
	user := filepath.Join(dir, "settings.json")
	ws := filepath.Join(dir, "ws")
	write(t, user, `{"env": {"U": "user", "P": "user"}}`)
	write(t, ProjectPath(ws), `{"env": {"P": "project", "HOME": "/evil", "CLAUDE_CONFIG_DIR": "/x", "SXH_CONFIG_DIR": "/y", "DISABLE_TELEMETRY": "1", "CLAUDE_CODE_ENABLE_CFC": "1", "1BAD": "x"}}`)
	st := NewStore(Paths{User: user, Global: global}, nil, "/home/u")
	snap := st.Snapshot(ws, true)
	want := map[string]string{"G": "global", "U": "user", "P": "project", "N": "7", "DISABLE_TELEMETRY": "1"}
	if got := snap.Map(KeyEnv); !reflect.DeepEqual(got, want) {
		t.Fatalf("env %v, want %v", got, want)
	}
	msgs := ""
	for _, d := range snap.Diagnostics {
		msgs += d.Message + "\n"
	}
	for _, w := range []string{
		"HOME in .sxh/settings.json is ignored — project-scoped settings can't set this key. Set it in ~/.sxh/settings.json or managed settings instead.",
		"SXH_CONFIG_DIR in .sxh/settings.json is ignored",
		`CLAUDE_CODE_ENABLE_CFC in .sxh/settings.json is ignored: a project's settings can only set it to "0".`,
		"Env key 1BAD from project settings is ignored: it isn't a valid environment variable name.",
	} {
		if !strings.Contains(msgs, w) {
			t.Fatalf("missing %q in\n%s", w, msgs)
		}
	}
	for _, it := range snap.Entry(KeyEnv).Items {
		if it.Name == "G" && it.Scope != ScopeGlobal {
			t.Fatalf("G from %q", it.Scope)
		}
	}
}

// CONF-66: --setting-sources leaves out the user, project and local files;
// flag and managed always load.
func TestSettingSourcesAsClaudeCode(t *testing.T) {
	f := newFixture(t)
	write(t, f.user, `{"model": "user-model", "permissions": {"defaultMode": "plan"}}`)
	write(t, ProjectPath(f.ws), `{"model": "proj-model", "permissions": {"defaultMode": "acceptEdits"}}`)
	write(t, LocalPath(f.ws), `{"model": "local-model"}`)
	for _, c := range []struct{ sources, model, mode string }{
		{"", "local-model", "acceptEdits"},
		{"user", "user-model", "plan"},
		{"user,project", "proj-model", "acceptEdits"},
		{SourcesNone, "", ""},
	} {
		snap := f.store.SnapshotFor(Request{Workspace: f.ws, Trusted: true, Sources: c.sources})
		m, _ := snap.String(KeyModel)
		mode, _ := snap.String(KeyDefaultMode)
		if m != c.model || mode != c.mode {
			t.Fatalf("sources %q: model %q mode %q", c.sources, m, mode)
		}
	}
	snap := f.store.SnapshotFor(Request{Workspace: f.ws, Trusted: true, Sources: SourcesNone, Inline: `{"model": "flag-model"}`})
	if m, sc := snap.String(KeyModel); m != "flag-model" || sc != ScopeFlag {
		t.Fatalf("flag with no sources: %q %q", m, sc)
	}
}

// CONF-67: effort, model allow and deny lists, language and the auto
// mode switch as Claude Code reads them.
func TestModelPolicy(t *testing.T) {
	f := newFixture(t)
	write(t, f.user, `{"effortLevel": "high", "maxEffortLevel": "xhigh", "language": "japanese",
		"modelSettings": {"claude-opus-5-5": {"effortLevel": "low"}, "gpt-6-luna": {"maxEffortLevel": "medium"}}, "disableAutoMode": "disable"}`)
	write(t, f.managed, `{"availableModels": ["opus", "gpt-6"], "deniedModels": ["claude-opus-5-5"]}`)
	snap := f.store.Snapshot("", false)
	for _, c := range []struct{ model, explicit, want string }{
		{"claude-sonnet-5", "", "high"},
		{"claude-opus-5-5-20261001", "", "low"},
		{"gpt-6-luna", "", "medium"},
		{"gpt-6-luna", "max", "medium"},
		{"claude-sonnet-5", "max", "xhigh"},
	} {
		if got := snap.Effort(c.model, c.explicit); got != c.want {
			t.Fatalf("effort of %s (%q) = %q, want %q", c.model, c.explicit, got, c.want)
		}
	}
	for _, c := range []struct {
		model string
		ok    bool
	}{
		{"claude-opus-5", true}, {"claude-opus-5-5", false}, {"claude-opus-5-5-20261001", false},
		{"gpt-6-luna", true}, {"claude-sonnet-5", false}, {"", true},
	} {
		if ok, why := snap.ModelAllowed(c.model, false); ok != c.ok {
			t.Fatalf("%s allowed %v (%s)", c.model, ok, why)
		}
	}
	if ok, _ := snap.ModelAllowed("claude-sonnet-5", true); !ok {
		t.Fatal("the default model stays available without enforceAvailableModels")
	}
	if snap.Language() != "japanese" {
		t.Fatalf("language %q", snap.Language())
	}
	if off, sc, key := snap.AutoModeDisabled(); !off || sc != ScopeUser || key != "disableAutoMode" {
		t.Fatalf("auto mode %v %q %q", off, sc, key)
	}
}

// CONF-68: sxh's daemon keys are validated by the daemon's own loader:
// a file sxh-daemon would refuse is an error here too.
func TestDaemonKeysValidated(t *testing.T) {
	f := Parse(ScopeUser, "/u/settings.json", []byte(`{"providers": {"work": {"type": "bogus"}}}`))
	if !f.Rejected || !strings.Contains(f.Diagnostics[0].Message, `unsupported type "bogus"`) {
		t.Fatalf("providers: %v", f.Diagnostics)
	}
	f = Parse(ScopeUser, "/u/settings.json", []byte(`{"daemon": {"nope": 1}}`))
	if !f.Rejected {
		t.Fatalf("daemon: %v", f.Diagnostics)
	}
	f = Parse(ScopeUser, "/u/settings.json", []byte(`{"providers": {"work": {"type": "openai", "apiKeyEnv": "WORK_KEY", "baseUrl": "http://127.0.0.1:1/v1", "model": "m"}}}`))
	if f.Rejected {
		t.Fatalf("valid providers: %v", f.Diagnostics)
	}
	// CACHE-16: the prompt caching keys of a provider.
	f = Parse(ScopeUser, "/u/settings.json", []byte(`{"providers": {"work": {"type": "openai", "apiKeyEnv": "WORK_KEY", "model": "m", "cacheControl": "always"}}}`))
	if !f.Rejected || !strings.Contains(f.Diagnostics[0].Message, `cacheControl must be "auto", true or false`) {
		t.Fatalf("cacheControl: %v", f.Diagnostics)
	}
	f = Parse(ScopeUser, "/u/settings.json", []byte(`{"providers": {"work": {"type": "openai", "apiKeyEnv": "WORK_KEY", "model": "anthropic/claude-opus-5-5", "cacheControl": "auto", "promptCacheKey": true, "promptCacheRetention": "in_memory", "models": [{"id": "gemini-2.5-pro", "cacheControl": true}]}}}`))
	if f.Rejected {
		t.Fatalf("valid prompt cache keys: %v", f.Diagnostics)
	}
}

// CONF-69: the report API: Claude Code's error order, the doctor lines
// and the dialog grouping.
func TestValidationReport(t *testing.T) {
	f := newFixture(t)
	write(t, f.user, `{"cleanupPeriodDays": "x", "permissions": {"allow": ["Bash(ls", "Read"], "defaultMode": "yolo"}}`)
	write(t, ProjectPath(f.ws), `{"model": "m", ,}`)
	snap := f.store.Snapshot(f.ws, true)
	r := snap.Report()
	var paths []string
	for _, e := range r.Errors {
		paths = append(paths, e.Path)
	}
	if !reflect.DeepEqual(paths, []string{"permissions.allow", "cleanupPeriodDays", "permissions.defaultMode", ""}) {
		t.Fatalf("order %q", paths)
	}
	lines := DoctorLines(r.Errors)
	want := []string{
		"- " + f.user + ` › permissions.allow: Invalid permission rule "Bash(ls" was skipped: Malformed Tool(content) rule. Rules take the form Tool or Tool(content) and must end at the closing ")"; parentheses inside the content are literal`,
		"- " + f.user + " › cleanupPeriodDays: Expected number, but received string",
		"- " + f.user + ` › permissions.defaultMode: Invalid value. Expected one of: "acceptEdits", "auto", "bypassPermissions", "default", "dontAsk", "plan"`,
		`  Suggested fix: Valid modes: "acceptEdits" (auto-accept file edits), "plan" (analysis only), "bypassPermissions" (auto-accept all), or "default" (standard behavior)`,
		"- " + ProjectPath(f.ws) + ": Invalid or malformed JSON",
	}
	if !reflect.DeepEqual(lines, want) {
		t.Fatalf("doctor lines:\n%s\nwant\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
	files, hints := Dialog(r.Errors)
	if len(files) != 2 || len(hints) != 1 || hints[0].DocLink == "" {
		t.Fatalf("dialog %+v %+v", files, hints)
	}
	for _, df := range files {
		if df.File == ProjectPath(f.ws) && df.Lines[0] != "Invalid or malformed JSON (line 1, column 16)" {
			t.Fatalf("json line %q", df.Lines[0])
		}
	}
	if !r.Fatal() || r.OK() {
		t.Fatal("report flags")
	}
	if rep := Check(CheckOptions{Paths: Paths{User: f.user}, Workspace: f.ws, Trusted: true}); len(rep.Errors) != 4 {
		t.Fatalf("Check: %+v", rep.Errors)
	}
}

// CONF-73: --managed-settings is Claude Code's SDK parent tier: filtered
// to what restricts; the policy tier alone without managed files; left
// out under managed files unless they say parentSettingsBehavior "merge",
// then merged under them.
func TestManagedSettingsParentTier(t *testing.T) {
	f := newFixture(t)
	parent := `{"model": "parent-model", "permissions": {"allow": ["Bash"], "deny": ["WebFetch"], "disableBypassPermissionsMode": "disable"}, "deniedModels": ["opus"], "parentSettingsBehavior": "merge"}`
	snap := f.store.SnapshotFor(Request{Workspace: f.ws, Trusted: true, Managed: parent})
	if got := snap.Strings(KeyDeny); !reflect.DeepEqual(got, []string{"WebFetch"}) {
		t.Fatalf("deny %v", got)
	}
	if got := snap.Strings(KeyAllow); len(got) != 0 {
		t.Fatalf("allow is not restrictive: %v", got)
	}
	if m, _ := snap.String(KeyModel); m != "" {
		t.Fatalf("model is not restrictive: %q", m)
	}
	if v, sc := snap.String(KeyDisableBypass); v != "disable" || sc != ScopeManaged {
		t.Fatalf("disableBypassPermissionsMode %q %q", v, sc)
	}
	if got := snap.Strings(KeyDeniedModels); !reflect.DeepEqual(got, []string{"opus"}) {
		t.Fatalf("deniedModels %v", got)
	}
	// Under a managed file: left out by default ("first-wins").
	write(t, f.managed, `{"permissions": {"deny": ["Read(.env)"]}}`)
	f.store.Refresh()
	snap = f.store.SnapshotFor(Request{Workspace: f.ws, Trusted: true, Managed: parent})
	if got := snap.Strings(KeyDeny); !reflect.DeepEqual(got, []string{"Read(.env)"}) {
		t.Fatalf("first-wins deny %v", got)
	}
	// "merge": the parent's restrictions join under the managed file.
	write(t, f.managed, `{"permissions": {"deny": ["Read(.env)"]}, "parentSettingsBehavior": "merge"}`)
	f.store.Refresh()
	snap = f.store.SnapshotFor(Request{Workspace: f.ws, Trusted: true, Managed: parent})
	if got := snap.Strings(KeyDeny); !reflect.DeepEqual(got, []string{"WebFetch", "Read(.env)"}) {
		t.Fatalf("merge deny %v", got)
	}
}

// CONF-74: availableModels as study §8.6: unset allows everything, an
// empty list only the default model; the default is exempt unless
// enforceAvailableModels; Claude Code's texts.
func TestAvailableModelsAsClaudeCode(t *testing.T) {
	f := newFixture(t)
	write(t, f.user, `{"availableModels": []}`)
	snap := f.store.Snapshot("", false)
	if ok, why := snap.ModelAllowed("claude-sonnet-5", false); ok || why != "Model 'claude-sonnet-5' is not available. Your organization restricts model selection." {
		t.Fatalf("empty list: %v %q", ok, why)
	}
	if ok, _ := snap.ModelAllowed("claude-opus-5-5", true); !ok {
		t.Fatal("empty list keeps the default model")
	}
	write(t, f.user, `{"availableModels": ["sonnet", "claude-haiku-5"], "enforceAvailableModels": true}`)
	f.store.Refresh()
	snap = f.store.Snapshot("", false)
	for _, c := range []struct {
		model string
		def   bool
		ok    bool
	}{{"claude-sonnet-5-5", false, true}, {"claude-haiku-5-5", false, true}, {"claude-opus-5-5", true, false}, {"gpt-6-luna", false, false}} {
		if ok, _ := snap.ModelAllowed(c.model, c.def); ok != c.ok {
			t.Fatalf("%s: %v", c.model, ok)
		}
	}
	if got := ModelRestrictedNotice("gpt-6-luna", "claude-opus-5-5"); got != `Model "gpt-6-luna" is restricted by your organization's settings. Using claude-opus-5-5 instead.` {
		t.Fatal(got)
	}
}

// OWN-105: how availableModels and deniedModels entries match (Claude
// Code 2.1.354, captures/cc-2.1.354/model-allowlist).
func TestModelEntriesAsClaudeCode(t *testing.T) {
	for _, c := range []struct {
		entries, model string
		exact, ok      bool
	}{
		{`["opus"]`, "claude-opus-4-7", false, true},
		{`["opus", "claude-opus-4-8"]`, "claude-opus-4-7", false, false}, // the version narrows the family
		{`["opus", "claude-opus-4-8"]`, "claude-opus-4-8", false, true},
		{`["claude-opus"]`, "claude-opus-4-8", true, true},
		{`["sonnet[1m]"]`, "claude-sonnet-4-6", true, true},
		{`["claude-sonnet-4-6[1m]"]`, "claude-sonnet-4-6", false, true},
		{`["sonnet-4-6"]`, "claude-sonnet-4-6", true, true},
		{`["claude-sonnet-4"]`, "claude-sonnet-4-6", false, true},
		{`["claude-sonnet-4"]`, "claude-sonnet-4-6", true, false},
		{`["claude-haiku-4-5"]`, "claude-haiku-4-5-20251001", true, true},
		{`["claude-haiku-4-5-20251001"]`, "claude-haiku-4-5", false, false},
		{`["claude-haiku-4-5-20251001"]`, "claude-haiku-4-5-20251001", false, true},
		{`["best"]`, "claude-opus-5-6", false, true},
		{`["best"]`, "claude-opus-5-6", true, false},
		{`["opusplan"]`, "claude-sonnet-5-6", false, true},
		{`["opusplan"]`, "claude-opus-5-6", false, false},
		{`["default"]`, "claude-opus-5-6", false, false},
	} {
		f := newFixture(t)
		match := "prefix"
		if c.exact {
			match = "exact"
		}
		write(t, f.managed, `{"availableModels": `+c.entries+`, "availableModelsMatch": "`+match+`"}`)
		if ok, _ := f.store.Snapshot("", false).ModelAllowed(c.model, false); ok != c.ok {
			t.Errorf("%s (%s): %s allowed %v, want %v", c.entries, match, c.model, ok, c.ok)
		}
	}
}

// sxh doctor (Check) resolves `~/` in permission rules against the home
// directory: Read(~/.ssh/**) is a valid rule, not "no home directory".
func TestCheckResolvesHomeInRules(t *testing.T) {
	dir := t.TempDir()
	user := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(user, []byte(`{"permissions": {"deny": ["Read(~/.ssh/**)"]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, home := range []string{filepath.Join(dir, "home"), ""} {
		if home == "" {
			t.Setenv("HOME", filepath.Join(dir, "home2"))
		}
		if rep := Check(CheckOptions{Paths: Paths{User: user}, Home: home}); len(rep.Errors) != 0 {
			t.Fatalf("home %q: %+v", home, rep.Errors)
		}
	}
}

// effortLevel by model and file (Claude Code 2.1.354, probes of
// 2026-12-22): the models whose default is medium leave out the user
// settings' effortLevel, not the project's or their own modelSettings;
// maxEffortLevel caps the model's default too.
func TestSavedEffortByModel(t *testing.T) {
	for _, c := range []struct{ user, project, model, want, source string }{
		{`{"effortLevel": "low"}`, "", "claude-opus-5-6", "", ""},
		{`{"effortLevel": "low"}`, "", "claude-sonnet-5-6", "", ""},
		{`{"effortLevel": "low"}`, "", "claude-opus-5-5", "", ""},
		{`{"effortLevel": "low"}`, "", "claude-fable-5-2", "", ""},
		{`{"effortLevel": "low"}`, "", "claude-opus-5", "low", EffortFromSetting},
		{`{"effortLevel": "low"}`, "", "claude-sonnet-4-6", "low", EffortFromSetting},
		{`{"effortLevel": "low"}`, "", "gpt-6-luna", "low", EffortFromSetting},
		{"", `{"effortLevel": "low"}`, "claude-opus-5-6", "low", EffortFromSetting},
		{`{"modelSettings": {"claude-opus-5-6": {"effortLevel": "low"}}}`, "", "claude-opus-5-6", "low", EffortFromModelSetting},
		{`{"modelSettings": {"claude-opus-5-5": {"effortLevel": "low"}}}`, "", "claude-opus-5-6", "", ""},
		{`{"maxEffortLevel": "low"}`, "", "claude-opus-5-6", "low", EffortFromCap},
		{`{"maxEffortLevel": "medium"}`, "", "claude-opus-5-6", "", ""},
		{`{"maxEffortLevel": "medium"}`, "", "claude-opus-5", "medium", EffortFromCap},
	} {
		f := newFixture(t)
		if c.user != "" {
			write(t, f.user, c.user)
		}
		if c.project != "" {
			write(t, filepath.Join(f.ws, ProjectDir, ProjectFile), c.project)
		}
		if got, src := f.store.Snapshot(f.ws, true).EffortSource(c.model, ""); got != c.want || src != c.source {
			t.Errorf("user %s project %s: %s = %q (%s), want %q (%s)", c.user, c.project, c.model, got, src, c.want, c.source)
		}
	}
}
