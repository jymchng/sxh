package settings

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/permissions"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

type fixture struct {
	ws, user, managed string
	store             *Store
}

func newFixture(t *testing.T, system ...SystemValue) *fixture {
	t.Helper()
	dir := t.TempDir()
	f := &fixture{ws: filepath.Join(dir, "ws"), user: filepath.Join(dir, "cfg", "settings.json"), managed: filepath.Join(dir, "etc", "managed-settings.json")}
	if err := os.MkdirAll(f.ws, 0o755); err != nil {
		t.Fatal(err)
	}
	f.store = NewStore(Paths{User: f.user, Managed: f.managed}, system, "/home/u")
	return f
}

func errorsOf(diags []Diagnostic) []Diagnostic {
	var out []Diagnostic
	for _, d := range diags {
		if d.Severity == SeverityError {
			out = append(out, d)
		}
	}
	return out
}

// CFG-01: precedence managed > local > project > user > system for
// scalars, with the scope and file of the winning value.
func TestPrecedenceOfScalars(t *testing.T) {
	f := newFixture(t, SystemValue{Key: KeyDefaultMode, Value: "plan", File: "daemon configuration"})
	snap := f.store.Snapshot(f.ws, true)
	if v, scope := snap.String(KeyDefaultMode); v != "plan" || scope != ScopeSystem {
		t.Fatalf("system layer: %q from %q", v, scope)
	}
	steps := []struct {
		scope Scope
		path  string
		model string
	}{
		{ScopeUser, f.user, "user-model"},
		{ScopeProject, ProjectPath(f.ws), "project-model"},
		{ScopeLocal, LocalPath(f.ws), "local-model"},
		{ScopeManaged, f.managed, "managed-model"},
	}
	for _, s := range steps {
		write(t, s.path, `{"model": "`+s.model+`", "permissions": {"defaultMode": "acceptEdits"}}`)
		if got := f.store.Refresh(); len(got) != 1 || got[0].Scope != s.scope {
			t.Fatalf("refresh after writing %s: %+v", s.scope, got)
		}
		snap = f.store.Snapshot(f.ws, true)
		e := snap.Entry(KeyModel)
		if e.Value != s.model || e.Scope != s.scope || e.File != s.path {
			t.Fatalf("after %s: model %v from %s (%s)", s.scope, e.Value, e.Scope, e.File)
		}
		if v, scope := snap.String(KeyDefaultMode); v != "acceptEdits" || scope != s.scope {
			t.Fatalf("after %s: defaultMode %q from %q", s.scope, v, scope)
		}
	}
	by := snap.Entry(KeyModel).ByScope
	if len(by) != 4 || by[ScopeUser] != "user-model" || by[ScopeManaged] != "managed-model" {
		t.Fatalf("by scope: %v", by)
	}
	if by := snap.Entry(KeyDefaultMode).ByScope; by[ScopeSystem] != "plan" {
		t.Fatalf("system value missing from by_scope: %v", by)
	}
}

// Permission rule arrays and directories are the union of every scope;
// env merges per variable; each element records its origin.
func TestArraysMergeAcrossScopes(t *testing.T) {
	f := newFixture(t)
	write(t, f.user, `{"permissions": {"allow": ["Bash(git status)", "Read"], "deny": ["Read(.env)"], "additionalDirectories": ["~/notes"]}, "env": {"A": "user", "B": "user"}}`)
	write(t, ProjectPath(f.ws), `{"permissions": {"allow": ["Bash(make:*)", "Read"], "ask": ["Bash(git push:*)"]}, "env": {"B": "project", "C": 3}}`)
	write(t, LocalPath(f.ws), `{"permissions": {"allow": ["Bash(make:*)"], "deny": ["Bash(curl:*)"], "additionalDirectories": ["/data"]}, "env": {"A": "local"}}`)
	write(t, f.managed, `{"permissions": {"deny": ["WebFetch"]}}`)
	snap := f.store.Snapshot(f.ws, true)
	if errs := errorsOf(snap.Diagnostics); len(errs) > 0 {
		t.Fatalf("diagnostics: %v", errs)
	}
	// Claude Code's order: lower sources first, duplicates dropped.
	if got, want := snap.Strings(KeyAllow), []string{"Bash(git status)", "Read", "Bash(make:*)"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("allow = %v, want %v", got, want)
	}
	if got, want := snap.Strings(KeyDeny), []string{"Read(.env)", "Bash(curl:*)", "WebFetch"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("deny = %v, want %v", got, want)
	}
	if got, want := snap.Strings(KeyAdditionalDir), []string{"~/notes", "/data"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("dirs = %v, want %v", got, want)
	}
	origin := map[string]Scope{}
	for _, it := range snap.Entry(KeyAllow).Items {
		origin[it.Value] = it.Scope
	}
	if origin["Bash(make:*)"] != ScopeLocal || origin["Read"] != ScopeProject || origin["Bash(git status)"] != ScopeUser {
		t.Fatalf("origins: %v", origin)
	}
	if got, want := snap.Map(KeyEnv), map[string]string{"A": "local", "B": "project", "C": "3"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("env = %v, want %v", got, want)
	}
	// Compiled rules: deny first, then ask, then allow, each with scope.
	var order []string
	for _, r := range snap.Rules {
		order = append(order, string(r.Effect))
		if r.Source != permissions.SourceSettings || r.Scope == "" || r.File == "" || r.ID == "" {
			t.Fatalf("rule without origin: %+v", r)
		}
	}
	joined := strings.Join(order, ",")
	if strings.Contains(joined, "allow,deny") || strings.Contains(joined, "ask,deny") || strings.Contains(joined, "allow,ask") {
		t.Fatalf("rules are not ordered deny, ask, allow: %s", joined)
	}
	// A deny of the lowest scope beats an allow of a higher one.
	q := permissions.Query{Tool: "Read", Resource: "sub/.env", Effects: []string{"read"}, WorkspaceRoot: f.ws}
	if v := permissions.Evaluate(q, permissions.RuleSet{Default: permissions.Ask, Settings: snap.Rules}); v.Effect != permissions.Deny {
		t.Fatalf("user deny vs project allow: %s (%s)", v.Effect, v.Reason)
	}
}

// Project and local files load only for a trusted workspace.
func TestTrustGating(t *testing.T) {
	f := newFixture(t)
	write(t, f.user, `{"model": "user-model"}`)
	write(t, ProjectPath(f.ws), `{"model": "project-model", "permissions": {"allow": ["Bash"]}}`)
	write(t, LocalPath(f.ws), `{"env": {"X": "1"}, "permissions": {"defaultMode": "dontAsk"}}`)
	un := f.store.Snapshot(f.ws, false)
	if v, scope := un.String(KeyModel); v != "user-model" || scope != ScopeUser {
		t.Fatalf("untrusted: model %q from %q", v, scope)
	}
	if len(un.Rules) != 0 || len(un.Map(KeyEnv)) != 0 {
		t.Fatalf("untrusted workspace loaded project rules %v or env %v", un.Rules, un.Map(KeyEnv))
	}
	if v, _ := un.String(KeyDefaultMode); v != "" {
		t.Fatalf("untrusted workspace loaded defaultMode %q", v)
	}
	skipped := 0
	for _, fi := range un.Files {
		if (fi.Scope == ScopeProject || fi.Scope == ScopeLocal) && !fi.Loaded && fi.Skipped != "" && fi.Exists {
			skipped++
		}
	}
	if skipped != 2 {
		t.Fatalf("project and local files must be reported as skipped: %+v", un.Files)
	}
	tr := f.store.Snapshot(f.ws, true)
	if v, scope := tr.String(KeyModel); v != "project-model" || scope != ScopeProject {
		t.Fatalf("trusted: model %q from %q", v, scope)
	}
	if len(tr.Rules) != 1 || tr.Map(KeyEnv)["X"] != "1" {
		t.Fatalf("trusted workspace did not load project settings: %v %v", tr.Rules, tr.Map(KeyEnv))
	}
}

// Diagnostics carry file, line and column. As in Claude Code, a schema
// error skips the whole file, a malformed permission rule drops only
// that rule, and unknown keys are not reported.
func TestDiagnosticsWithLocation(t *testing.T) {
	f := newFixture(t)
	write(t, f.user, `{
  "model": 42,
  "permissions": {
    "allow": ["Bash(ok)", "Bash(", 7],
    "defaultMode": "yolo",
    "futureKey": true
  },
  "env": {"1BAD": "x"},
  "theme": "dark",
  "cleanupPeriodDays": 30
}`)
	snap := f.store.Snapshot("", false)
	got := map[string]Diagnostic{}
	for _, d := range snap.Diagnostics {
		if d.File != f.user || d.Scope != ScopeUser {
			t.Fatalf("diagnostic without file/scope: %+v", d)
		}
		got[d.Key+"@"+strconv.Itoa(d.Column)] = d
	}
	want := map[string]struct {
		line, col int
		severity  string
		msg       string
	}{
		"model@3":                   {2, 3, SeverityError, "Expected string, but received number"},
		"permissions.allow@27":      {4, 27, SeverityWarning, `Invalid permission rule "Bash(" was skipped: Malformed Tool(content) rule.`},
		"permissions.allow@36":      {4, 36, SeverityWarning, "Non-string value in permissions.allow array was removed"},
		"permissions.defaultMode@5": {5, 5, SeverityError, `Invalid value. Expected one of: "acceptEdits", "auto", "bypassPermissions", "default", "dontAsk", "plan"`},
	}
	for key, w := range want {
		d, ok := got[key]
		if !ok {
			t.Fatalf("no diagnostic for %s in %v", key, snap.Diagnostics)
		}
		if d.Line != w.line || d.Column != w.col || d.Severity != w.severity || !strings.HasPrefix(d.Message, w.msg) {
			t.Errorf("%s: %d:%d %s (%s), want %d:%d %s %q", key, d.Line, d.Column, d.Severity, d.Message, w.line, w.col, w.severity, w.msg)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("unexpected diagnostics: %v", snap.Diagnostics)
	}
	if e := snap.Entry(KeyCleanupDays); e.Set {
		t.Fatalf("a file with a schema error must be skipped whole: %+v", e)
	}

	// Only malformed rules and an unknown key: the rest of the file loads.
	write(t, f.user, `{"permissions": {"allow": ["Bash(ok)", "Bash("], "futureKey": true}, "totallyUnknownKey": 1, "cleanupPeriodDays": 30}`)
	f.store.Refresh()
	snap = f.store.Snapshot("", false)
	if got := snap.Strings(KeyAllow); !reflect.DeepEqual(got, []string{"Bash(ok)"}) {
		t.Fatalf("valid entries must survive: %v", got)
	}
	if e := snap.Entry(KeyCleanupDays); !e.Set || e.Value != int64(30) {
		t.Fatalf("valid key lost: %+v", e)
	}
	if len(snap.Diagnostics) != 1 || snap.Diagnostics[0].Severity != SeverityWarning {
		t.Fatalf("diagnostics: %v", snap.Diagnostics)
	}

	// A syntax error has a position too.
	write(t, f.user, "{\n  \"model\": \"m\",\n  oops\n}")
	f.store.Refresh()
	snap = f.store.Snapshot("", false)
	errs := errorsOf(snap.Diagnostics)
	if len(errs) != 1 || errs[0].Line != 3 || errs[0].Column != 3 || errs[0].Message != "Invalid or malformed JSON" {
		t.Fatalf("syntax diagnostic: %+v", errs)
	}
}

// Hot reload: a file that becomes invalid while the daemon runs is
// skipped whole, and its last valid version stays in effect until it is
// fixed; fixing it applies the new values.
func TestInvalidFileKeepsLastGoodValues(t *testing.T) {
	f := newFixture(t)
	write(t, f.user, `{"model": "good", "permissions": {"deny": ["Bash(rm:*)"], "defaultMode": "plan"}}`)
	snap := f.store.Snapshot("", false)
	if v, _ := snap.String(KeyModel); v != "good" {
		t.Fatalf("model = %q", v)
	}
	if got := f.store.Refresh(); len(got) != 0 {
		t.Fatalf("refresh without a change reported %+v", got)
	}

	// Broken JSON: everything stays.
	write(t, f.user, `{"model": "new", `)
	changes := f.store.Refresh()
	if len(changes) != 1 || changes[0].Errors != 1 || len(changes[0].Keys) != 0 {
		t.Fatalf("changes: %+v", changes)
	}
	snap = f.store.Snapshot("", false)
	if v, _ := snap.String(KeyModel); v != "good" {
		t.Fatalf("broken file replaced model with %q", v)
	}
	if len(snap.Rules) != 1 || !snap.HasErrors() {
		t.Fatalf("broken file dropped the deny rule (%d rules) or its diagnostic", len(snap.Rules))
	}
	if d := errorsOf(snap.Diagnostics)[0]; !d.KeptLastValid || d.Message != "Invalid or malformed JSON" {
		t.Fatalf("diagnostic does not say what stays in effect: %v", snap.Diagnostics)
	}
	if got := f.store.Refresh(); len(got) != 0 {
		t.Fatalf("an unchanged broken file is reported again: %+v", got)
	}

	// A schema error: the whole new version is skipped.
	write(t, f.user, `{"model": "newer", "permissions": {"deny": ["Bash(rm:*)"], "defaultMode": "nope"}}`)
	changes = f.store.Refresh()
	if len(changes) != 1 || len(changes[0].Keys) != 0 || changes[0].Errors != 1 {
		t.Fatalf("changes: %+v", changes)
	}
	snap = f.store.Snapshot("", false)
	if v, _ := snap.String(KeyModel); v != "good" {
		t.Fatalf("model = %q", v)
	}
	if v, _ := snap.String(KeyDefaultMode); v != "plan" {
		t.Fatalf("invalid defaultMode replaced the last valid value with %q", v)
	}

	// Fixed.
	write(t, f.user, `{"model": "newer", "permissions": {"defaultMode": "acceptEdits"}}`)
	changes = f.store.Refresh()
	if len(changes) != 1 || !reflect.DeepEqual(changes[0].Keys, []string{KeyModel, "permissions", KeyDefaultMode, KeyDeny}) || changes[0].Errors != 0 {
		t.Fatalf("changes: %+v", changes)
	}
	snap = f.store.Snapshot("", false)
	if v, _ := snap.String(KeyDefaultMode); v != "acceptEdits" || snap.HasErrors() || len(snap.Rules) != 0 {
		t.Fatalf("after the fix: mode %q errors %v rules %d", v, snap.HasErrors(), len(snap.Rules))
	}

	// Deleting the file removes its values.
	if err := os.Remove(f.user); err != nil {
		t.Fatal(err)
	}
	if changes = f.store.Refresh(); len(changes) != 1 {
		t.Fatalf("changes: %+v", changes)
	}
	if snap = f.store.Snapshot("", false); snap.Entry(KeyModel).Set {
		t.Fatal("deleted file still sets model")
	}
}

// bypassPermissions as a default is honoured only in the user and
// managed scopes.
func TestBypassDefaultOnlyFromOwnerScopes(t *testing.T) {
	f := newFixture(t)
	write(t, ProjectPath(f.ws), `{"permissions": {"defaultMode": "bypassPermissions"}}`)
	snap := f.store.Snapshot(f.ws, true)
	if v, _ := snap.String(KeyDefaultMode); v != "" {
		t.Fatalf("project scope set the default mode to %q", v)
	}
	if len(snap.Diagnostics) != 1 || snap.Diagnostics[0].Severity != SeverityWarning {
		t.Fatalf("diagnostics: %v", snap.Diagnostics)
	}
	write(t, f.user, `{"permissions": {"defaultMode": "bypassPermissions"}}`)
	f.store.Refresh()
	if v, scope := f.store.Snapshot(f.ws, true).String(KeyDefaultMode); v != "bypassPermissions" || scope != ScopeUser {
		t.Fatalf("user scope: %q from %q", v, scope)
	}
}

func readJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("%s is not valid JSON: %v\n%s", path, err, b)
	}
	return m
}

func raw(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

// Writes are atomic, keep unknown keys and their order, and support set,
// unset, add and remove.
func TestUpdatePreservesUnknownKeys(t *testing.T) {
	f := newFixture(t)
	path := ProjectPath(f.ws)
	write(t, path, `{
  "zeta": {"nested": [1, 2, {"deep": null}]},
  "permissions": {"future": 1.50, "allow": ["Read"]},
  "hooks": {"Stop": [{"command": "true"}]},
  "alpha": "kept"
}
`)
	mustUpdate := func(key string, op Op, value any) *UpdateResult {
		t.Helper()
		var v json.RawMessage
		if value != nil {
			v = raw(value)
		}
		res, err := f.store.Update(f.ws, ScopeProject, key, op, v)
		if err != nil {
			t.Fatalf("update %s %s: %v", op, key, err)
		}
		return res
	}
	if res := mustUpdate(KeyAllow, OpAdd, "Bash(make:*)"); !res.Changed || res.Created {
		t.Fatalf("add: %+v", res)
	}
	if res := mustUpdate(KeyAllow, OpAdd, []string{"Bash(make:*)", "Read"}); res.Changed {
		t.Fatal("adding existing rules must not rewrite the file")
	}
	mustUpdate(KeyModel, OpSet, "m1")
	mustUpdate("env.FOO", OpSet, "bar")
	mustUpdate("env.BAZ", OpSet, "qux")
	mustUpdate("env.BAZ", OpUnset, nil)
	mustUpdate(KeyDefaultMode, OpSet, "plan")
	mustUpdate(KeyAllow, OpRemove, "Read")

	b, _ := os.ReadFile(path)
	text := string(b)
	// Unknown keys survive byte for byte in value, and the key order is kept.
	for _, want := range []string{`"deep": null`, `"future": 1.50`, `"alpha": "kept"`, `"command": "true"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("lost %s in:\n%s", want, text)
		}
	}
	idx := func(s string) int { return strings.Index(text, s) }
	if !(idx(`"zeta"`) < idx(`"permissions"`) && idx(`"permissions"`) < idx(`"hooks"`) && idx(`"hooks"`) < idx(`"alpha"`) && idx(`"alpha"`) < idx(`"model"`)) {
		t.Fatalf("key order changed:\n%s", text)
	}
	if !strings.HasSuffix(text, "}\n") {
		t.Fatalf("file must end with a newline:\n%q", text)
	}
	m := readJSON(t, path)
	perms := m["permissions"].(map[string]any)
	if !reflect.DeepEqual(perms["allow"], []any{"Bash(make:*)"}) || perms["defaultMode"] != "plan" || perms["future"] != 1.5 {
		t.Fatalf("permissions: %v", perms)
	}
	if !reflect.DeepEqual(m["env"], map[string]any{"FOO": "bar"}) || m["model"] != "m1" {
		t.Fatalf("env/model: %v %v", m["env"], m["model"])
	}
	// The cache reflects the write without a refresh.
	snap := f.store.Snapshot(f.ws, true)
	if v, scope := snap.String(KeyModel); v != "m1" || scope != ScopeProject {
		t.Fatalf("snapshot after update: %q from %q", v, scope)
	}
	if got := f.store.Refresh(); len(got) != 0 {
		t.Fatalf("the daemon's own write is reported as an external change: %+v", got)
	}

	// Emptying a list and the permissions object removes them, not the
	// unknown sibling.
	mustUpdate(KeyAllow, OpRemove, "Bash(make:*)")
	mustUpdate(KeyDefaultMode, OpUnset, nil)
	perms = readJSON(t, path)["permissions"].(map[string]any)
	if len(perms) != 1 || perms["future"] != 1.5 {
		t.Fatalf("permissions after removals: %v", perms)
	}
	mustUpdate("env.FOO", OpUnset, nil)
	if _, has := readJSON(t, path)["env"]; has {
		t.Fatal("an emptied env must be removed")
	}
	// No temporary files are left behind.
	entries, _ := os.ReadDir(filepath.Dir(path))
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp") {
			t.Fatalf("temporary file left: %s", e.Name())
		}
	}
}

// Refused writes: managed scope, unknown keys, invalid values, a broken
// file, a scope without a file, wrong operations.
func TestUpdateRefusals(t *testing.T) {
	f := newFixture(t)
	cases := []struct {
		scope Scope
		key   string
		op    Op
		value any
		want  error
	}{
		{ScopeManaged, KeyModel, OpSet, "m", ErrReadOnly},
		{ScopeUser, "nope", OpSet, "x", ErrUnknownKey},
		{ScopeUser, "permissions.nope", OpSet, "x", ErrUnknownKey},
		{ScopeUser, KeyModel, OpSet, 42, ErrInvalid},
		{ScopeUser, KeyModel, OpSet, nil, ErrInvalid},
		{ScopeUser, KeyModel, OpAdd, "x", ErrInvalid},
		{ScopeUser, KeyDefaultMode, OpSet, "yolo", ErrInvalid},
		{ScopeUser, KeyAllow, OpAdd, "Bash(", ErrInvalid},
		{ScopeUser, KeyAllow, OpAdd, "*", ErrInvalid},
		{ScopeUser, KeyAllow, OpSet, []string{"Read", "Bash("}, ErrInvalid},
		{ScopeUser, KeyAllow, OpAdd, 3, ErrInvalid},
		{ScopeUser, "env.1BAD", OpSet, "x", ErrInvalid},
		{ScopeUser, "env.OK", OpSet, 3, ErrInvalid},
		{ScopeUser, "env.OK", OpAdd, "x", ErrInvalid},
		{ScopeUser, KeyModel, "frobnicate", "x", ErrInvalid},
		{ScopeUser, KeyStatusLine, OpSet, map[string]any{"type": "static"}, ErrInvalid},
		{ScopeUser, KeyHooks, OpSet, map[string]any{"NoSuchEvent": []any{}}, ErrInvalid},
		{ScopeProject, KeyDefaultMode, OpSet, "bypassPermissions", ErrInvalid},
	}
	for _, c := range cases {
		var v json.RawMessage
		if c.value != nil {
			v = raw(c.value)
		}
		_, err := f.store.Update(f.ws, c.scope, c.key, c.op, v)
		if !errors.Is(err, c.want) {
			t.Errorf("update %s %s %s %v: %v, want %v", c.scope, c.op, c.key, c.value, err, c.want)
		}
	}
	for _, p := range []string{f.user, f.managed, ProjectPath(f.ws)} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("a refused write created %s", p)
		}
	}
	if _, err := f.store.Update("", ScopeProject, KeyModel, OpSet, raw("m")); !errors.Is(err, ErrNoScope) {
		t.Fatalf("project scope without a workspace: %v", err)
	}
	// A file the daemon cannot parse is never overwritten.
	write(t, f.user, `{"model": `)
	if _, err := f.store.Update(f.ws, ScopeUser, KeyModel, OpSet, raw("m")); !errors.Is(err, ErrBrokenFile) {
		t.Fatalf("broken file: %v", err)
	}
	if b, _ := os.ReadFile(f.user); string(b) != `{"model": ` {
		t.Fatalf("broken file was rewritten: %q", b)
	}
	// A symlinked .sxh directory must not redirect the write.
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(f.ws, ProjectDir)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Update(f.ws, ScopeLocal, KeyModel, OpSet, raw("m")); err == nil || !strings.Contains(err.Error(), "outside the workspace") {
		t.Fatalf("write through a symlinked .sxh: %v", err)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("the write escaped the workspace: %v", entries)
	}
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// Creating settings.local.json makes git ignore it (through the clone's
// exclude file); outside a repository nothing happens.
func TestLocalFileIsGitIgnored(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	f := newFixture(t)
	res, err := f.store.Update(f.ws, ScopeLocal, KeyAllow, OpAdd, raw("Bash(make test:*)"))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Created || res.GitIgnore != GitIgnoreNoRepo {
		t.Fatalf("outside a repository: %+v", res)
	}
	if err := os.Remove(LocalPath(f.ws)); err != nil {
		t.Fatal(err)
	}

	// The workspace is a subdirectory of the repository.
	repo := filepath.Dir(f.ws)
	git(t, repo, "init", "-q")
	res, err = f.store.Update(f.ws, ScopeLocal, KeyAllow, OpAdd, raw("Bash(make test:*)"))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Created || res.GitIgnore != GitIgnoreAdded {
		t.Fatalf("in a repository: %+v", res)
	}
	exclude, _ := os.ReadFile(filepath.Join(repo, ".git", "info", "exclude"))
	if !strings.Contains(string(exclude), "/ws/.sxh/settings.local.json\n") {
		t.Fatalf("exclude file:\n%s", exclude)
	}
	if out := git(t, f.ws, "status", "--porcelain", "--untracked-files=all"); strings.Contains(out, "settings.local.json") {
		t.Fatalf("git still sees the local file:\n%s", out)
	}
	// The project file is not ignored, and a second write adds nothing.
	if _, err := f.store.Update(f.ws, ScopeProject, KeyModel, OpSet, raw("m")); err != nil {
		t.Fatal(err)
	}
	if out := git(t, f.ws, "status", "--porcelain", "--untracked-files=all"); !strings.Contains(out, ".sxh/settings.json") {
		t.Fatalf("the project file must stay visible to git:\n%s", out)
	}
	res, err = f.store.Update(f.ws, ScopeLocal, KeyModel, OpSet, raw("m"))
	if err != nil || res.Created || res.GitIgnore != "" {
		t.Fatalf("second write: %+v %v", res, err)
	}
	again, _ := os.ReadFile(filepath.Join(repo, ".git", "info", "exclude"))
	if string(again) != string(exclude) {
		t.Fatal("the exclude file was changed again")
	}
	// Recreated while already ignored (a .gitignore covers it).
	if err := os.Remove(LocalPath(f.ws)); err != nil {
		t.Fatal(err)
	}
	res, err = f.store.Update(f.ws, ScopeLocal, KeyModel, OpSet, raw("m"))
	if err != nil || res.GitIgnore != GitIgnoreAlready {
		t.Fatalf("already ignored: %+v %v", res, err)
	}
	if fi, err := os.Stat(LocalPath(f.ws)); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("the local file must be private: %v %v", fi, err)
	}
}

func TestHooksMergeAndObjects(t *testing.T) {
	f := newFixture(t)
	write(t, f.user, `{"hooks": {"Stop": [{"command": "echo user"}]}, "statusLine": {"type": "command", "command": "~/bin/status"}}`)
	write(t, ProjectPath(f.ws), `{"hooks": {"Stop": [{"command": "echo project"}], "PreToolUse": [{"matcher": "Bash", "command": "check"}]}}`)
	snap := f.store.Snapshot(f.ws, true)
	if errs := errorsOf(snap.Diagnostics); len(errs) > 0 {
		t.Fatalf("diagnostics: %v", errs)
	}
	var merged map[string][]map[string]any
	if err := json.Unmarshal(snap.Entry(KeyHooks).Value.(json.RawMessage), &merged); err != nil {
		t.Fatal(err)
	}
	if len(merged["Stop"]) != 2 || merged["Stop"][0]["command"] != "echo user" || len(merged["PreToolUse"]) != 1 {
		t.Fatalf("merged hooks: %v", merged)
	}
	if e := snap.Entry(KeyStatusLine); !e.Set || e.Scope != ScopeUser || e.Key.Status != StatusApplied {
		t.Fatalf("statusLine: %+v", e)
	}
}

func TestSplitKeyAndScopes(t *testing.T) {
	if k, entry, err := SplitKey("env.MY_VAR"); err != nil || k.Name != KeyEnv || entry != "MY_VAR" {
		t.Fatalf("env.MY_VAR: %v %q %v", k, entry, err)
	}
	if _, _, err := SplitKey("model.x"); !errors.Is(err, ErrUnknownKey) {
		t.Fatalf("model.x: %v", err)
	}
	for _, s := range []string{"user", "project", "local", "managed"} {
		if _, err := ParseScope(s); err != nil {
			t.Fatal(err)
		}
	}
	for _, s := range []string{"", "system", "session"} {
		if _, err := ParseScope(s); err == nil {
			t.Fatalf("scope %q accepted", s)
		}
	}
	for _, k := range Keys() {
		if k.Description == "" || (k.Status != StatusApplied && k.Status != StatusStored) || (k.Status == StatusStored && k.Note == "") {
			t.Fatalf("key %s lacks a description, status or note", k.Name)
		}
	}
}

func TestResolvePathsUnderTest(t *testing.T) {
	t.Setenv(EnvUserFile, "")
	t.Setenv(EnvManagedFile, "")
	if p := ResolvePaths(); p.User != "" || p.Managed != "" {
		t.Fatalf("tests must not see real settings: %+v", p)
	}
	t.Setenv(EnvUserFile, "/x/settings.json")
	t.Setenv(EnvManagedFile, "/y/managed.json")
	if p := ResolvePaths(); p.User != "/x/settings.json" || p.Managed != "/y/managed.json" {
		t.Fatalf("overrides: %+v", p)
	}
	// The user directory is ~/.sxh, or $SXH_CONFIG_DIR (STORE-01);
	// CLAUDE_CONFIG_DIR is Claude Code's and no alias of it.
	t.Setenv("HOME", "/home/u")
	t.Setenv("SXH_CONFIG_DIR", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	if d := UserConfigDir(); d != "/home/u/.sxh" {
		t.Fatalf("user config dir: %s", d)
	}
	t.Setenv("SXH_CONFIG_DIR", "/x/sxh")
	if d := UserConfigDir(); d != "/x/sxh" {
		t.Fatalf("user config dir: %s", d)
	}
	if d := ClaudeUserDir(); d != "/home/u/.claude" {
		t.Fatalf("claude dir: %s", d)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", "/x/claude")
	if d := ClaudeUserDir(); d != "/x/claude" {
		t.Fatalf("claude dir: %s", d)
	}
}

// Review C item 19: before a folder is trusted its settings files stay
// out, except the env variables of Claude Code's short list (Gwl) and
// the truthy-only names with a true value; the others are named in a
// note.
func TestUntrustedEnvAllowlist(t *testing.T) {
	f := newFixture(t)
	write(t, ProjectPath(f.ws), `{"model": "project-model", "env": {"BASH_DEFAULT_TIMEOUT_MS": "5000", "SXH_MAX_OUTPUT_TOKENS": "9000",
		"DISABLE_TELEMETRY": "1", "CLAUDE_CODE_DISABLE_CRON": "0", "FOO": "x", "MCP_TIMEOUT": "70000"}}`)
	un := f.store.Snapshot(f.ws, false)
	env := un.Map(KeyEnv)
	for _, k := range []string{"BASH_DEFAULT_TIMEOUT_MS", "SXH_MAX_OUTPUT_TOKENS", "DISABLE_TELEMETRY", "MCP_TIMEOUT"} {
		if env[k] == "" {
			t.Errorf("%s of an untrusted project is not applied: %v", k, env)
		}
	}
	for _, k := range []string{"FOO", "CLAUDE_CODE_DISABLE_CRON"} {
		if _, ok := env[k]; ok {
			t.Errorf("%s of an untrusted project is applied: %v", k, env)
		}
	}
	if v, _ := un.String(KeyModel); v != "" {
		t.Fatalf("untrusted workspace loaded the model %q", v)
	}
	noted := false
	for _, d := range un.Diagnostics {
		if d.Key == KeyEnv && strings.Contains(d.Message, "Ignoring FOO in the env block of .sxh/settings.json") {
			noted = true
		}
	}
	if !noted {
		t.Fatalf("no note about the ignored names: %+v", un.Diagnostics)
	}
	// Trusted: everything applies.
	if env := f.store.Snapshot(f.ws, true).Map(KeyEnv); env["FOO"] != "x" {
		t.Fatalf("trusted: %v", env)
	}
}

// Claude Code 2.1.341 (live, docs/cc-parity/captures/cc-2.1.341/slash-mz/
// cc-cd-subperms, cc-start-subperms): a folder trusted only through a
// folder above it loads its project and local files without their allow
// rules and additional directories; the rest (deny, ask, env, hooks)
// applies; the user's own rules are untouched.
func TestInheritedTrustDropsProjectRules(t *testing.T) {
	f := newFixture(t)
	write(t, f.user, `{"permissions": {"allow": ["Read"], "additionalDirectories": ["~/notes"]}}`)
	write(t, ProjectPath(f.ws), `{"permissions": {"allow": ["Bash(rm:*)"], "deny": ["WebFetch"], "additionalDirectories": ["../other"]}, "env": {"A": "1"}}`)
	write(t, LocalPath(f.ws), `{"permissions": {"allow": ["Bash(make:*)"]}}`)
	snap := f.store.SnapshotFor(Request{Workspace: f.ws, Trusted: true, Inherited: true})
	if got, want := snap.Strings(KeyAllow), []string{"Read"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("allow = %v, want %v", got, want)
	}
	if got, want := snap.Strings(KeyAdditionalDir), []string{"~/notes"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("dirs = %v, want %v", got, want)
	}
	if got := snap.Strings(KeyDeny); !reflect.DeepEqual(got, []string{"WebFetch"}) {
		t.Fatalf("deny = %v", got)
	}
	if got := snap.Map(KeyEnv); got["A"] != "1" {
		t.Fatalf("env = %v", got)
	}
	notes := 0
	for _, d := range snap.Diagnostics {
		if strings.Contains(d.Message, "trusted only through a parent directory") {
			notes++
		}
	}
	if notes != 3 { // project allow, project dirs, local allow
		t.Fatalf("notes = %d: %v", notes, snap.Diagnostics)
	}
	// Trusted explicitly: everything applies.
	snap = f.store.SnapshotFor(Request{Workspace: f.ws, Trusted: true})
	if got := snap.Strings(KeyAllow); len(got) != 3 {
		t.Fatalf("explicit: allow = %v", got)
	}
}
