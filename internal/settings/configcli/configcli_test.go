package configcli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/settings/example"
)

// fixture is a home directory and a project nobody else uses: the
// tests never touch the real ~/.sxh.
type fixture struct {
	t                *testing.T
	home, ws         string
	user, managed    string
	env              map[string]string
	running          bool
	restarts         int
	interactive      bool
	stdin            string
	edit             func(file string) error
	editor           string
	stdout, stderrOf string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	f := &fixture{t: t, home: filepath.Join(dir, "home"), ws: filepath.Join(dir, "proj"), env: map[string]string{}}
	f.user = filepath.Join(f.home, ".sxh", "settings.json")
	f.managed = filepath.Join(dir, "etc", "managed-settings.json")
	for _, d := range []string{f.home, f.ws} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

// run runs `sxh config <args>` and returns the exit status, stdout and
// stderr.
func (f *fixture) run(args ...string) (int, string, string) {
	f.t.Helper()
	var out, errb bytes.Buffer
	env := &Env{
		Stdin: strings.NewReader(f.stdin), Stdout: &out, Stderr: &errb,
		Getenv: func(k string) string { return f.env[k] },
		Cwd:    f.ws, Home: f.home,
		Paths:         settings.Paths{User: f.user, Managed: f.managed},
		Interactive:   f.interactive,
		DaemonRunning: func() bool { return f.running },
		Restart:       func(io.Writer, io.Writer) error { f.restarts++; return nil },
		Edit: func(editor, file string) error {
			f.editor = editor
			if f.edit == nil {
				return nil
			}
			return f.edit(file)
		},
	}
	code := Run(args, env)
	return code, out.String(), errb.String()
}

// ok runs a command that must succeed and returns its stdout.
func (f *fixture) ok(args ...string) string {
	f.t.Helper()
	code, out, errb := f.run(args...)
	if code != 0 {
		f.t.Fatalf("sxh config %v: status %d\nstdout: %s\nstderr: %s", args, code, out, errb)
	}
	return out
}

// fails runs a command that must fail with status 1 and returns its
// stderr.
func (f *fixture) fails(args ...string) string {
	f.t.Helper()
	code, out, errb := f.run(args...)
	if code != 1 {
		f.t.Fatalf("sxh config %v: status %d, want 1\nstdout: %s\nstderr: %s", args, code, out, errb)
	}
	return errb
}

func (f *fixture) write(path, content string) {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) read(path string) string {
	f.t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		f.t.Fatal(err)
	}
	return string(b)
}

// doc decodes a settings file.
func (f *fixture) doc(path string) map[string]any {
	f.t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(f.read(path)), &m); err != nil {
		f.t.Fatalf("%s: %v\n%s", path, err, f.read(path))
	}
	return m
}

func (f *fixture) project() string { return settings.ProjectPath(f.ws) }
func (f *fixture) local() string   { return settings.LocalPath(f.ws) }

func has(t *testing.T, text string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(text, w) {
			t.Errorf("missing %q in:\n%s", w, text)
		}
	}
}

// CFG-19: the readings of a value of `set`.
func TestCandidates(t *testing.T) {
	for _, c := range []struct {
		arg, reading string
		want         []string
		fail         bool
	}{
		{"gpt-6-luna", readAuto, []string{`"gpt-6-luna"`}, false},
		{"true", readAuto, []string{`true`, `"true"`}, false},
		{"90", readAuto, []string{`90`, `"90"`}, false},
		{`["a","b"]`, readAuto, []string{`["a","b"]`, `"[\"a\",\"b\"]"`}, false},
		{`{"enabled":true}`, readAuto, []string{`{"enabled":true}`, `"{\"enabled\":true}"`}, false},
		{`"quoted"`, readAuto, []string{`"quoted"`, `"\"quoted\""`}, false},
		{"", readAuto, []string{`""`}, false},
		{"Bash(git status)", readAuto, []string{`"Bash(git status)"`}, false},
		{"90", readString, []string{`"90"`}, false},
		{"90", readJSON, []string{`90`}, false},
		{"not json", readJSON, nil, true},
	} {
		got, err := candidates(c.arg, c.reading)
		if (err != nil) != c.fail {
			t.Errorf("candidates(%q, %q): %v", c.arg, c.reading, err)
			continue
		}
		var texts []string
		for _, g := range got {
			texts = append(texts, string(g))
		}
		if strings.Join(texts, "|") != strings.Join(c.want, "|") {
			t.Errorf("candidates(%q, %q) = %v, want %v", c.arg, c.reading, texts, c.want)
		}
	}
}

// CFG-19: `set` reads a value as the key's type expects.
func TestSetReadsValuesByType(t *testing.T) {
	f := newFixture(t)
	out := f.ok("set", "model", "gpt-6-luna")
	has(t, out, "Created ~/.sxh/settings.json", `Set model = "gpt-6-luna" in ~/.sxh/settings.json (user)`)
	f.ok("set", "cleanupPeriodDays", "90")
	f.ok("set", "permissions.defaultMode", "acceptEdits")
	f.ok("set", "alwaysThinkingEnabled", "true")
	f.ok("set", "env.RETRIES", "3")
	f.ok("set", "env.GOFLAGS", "--", "-mod=mod")
	f.ok("set", "statusLine", `{"type":"command","command":"~/.sxh/statusline.sh"}`)
	f.ok("set", "availableModels", `["a","b"]`)
	f.ok("set", "modelSettings.gpt-5.5.effortLevel", "high")
	d := f.doc(f.user)
	if d["model"] != "gpt-6-luna" || d["cleanupPeriodDays"] != float64(90) || d["alwaysThinkingEnabled"] != true {
		t.Fatalf("file: %s", f.read(f.user))
	}
	env := d["env"].(map[string]any)
	if env["RETRIES"] != "3" || env["GOFLAGS"] != "-mod=mod" {
		t.Fatalf("env: %v", env)
	}
	if d["permissions"].(map[string]any)["defaultMode"] != "acceptEdits" || d["statusLine"].(map[string]any)["type"] != "command" {
		t.Fatalf("file: %s", f.read(f.user))
	}
	if d["modelSettings"].(map[string]any)["gpt-5.5"].(map[string]any)["effortLevel"] != "high" {
		t.Fatalf("modelSettings: %s", f.read(f.user))
	}
	// A word that looks like JSON where the key takes a string.
	f.ok("set", "model", "123")
	if f.doc(f.user)["model"] != "123" {
		t.Fatalf("model 123: %s", f.read(f.user))
	}
	// The key order of the file is kept.
	text := f.read(f.user)
	if !(strings.Index(text, `"model"`) < strings.Index(text, `"cleanupPeriodDays"`) && strings.Index(text, `"cleanupPeriodDays"`) < strings.Index(text, `"permissions"`)) {
		t.Fatalf("key order: %s", text)
	}
	// Unchanged: said, and nothing is written.
	before := f.read(f.user)
	has(t, f.ok("set", "cleanupPeriodDays", "90"), `cleanupPeriodDays is already 90 in ~/.sxh/settings.json (user)`)
	if f.read(f.user) != before {
		t.Fatal("an unchanged value rewrote the file")
	}

	// Refused values: the key's error with its type and choices, and
	// nothing written.
	errb := f.fails("set", "effortLevel", "bogus")
	has(t, errb, "sxh config:", "effortLevel takes:", "`low`", "`high`")
	has(t, f.fails("set", "cleanupPeriodDays", "soon"), "Expected number", "cleanupPeriodDays takes:")
	has(t, f.fails("set", "--json", "model", "123"), "Expected string")
	has(t, f.fails("set", "--string", "cleanupPeriodDays", "90"), "Expected number")
	has(t, f.fails("set", "--json", "model", "not json"), "not valid JSON")
	has(t, f.fails("set", "--json", "--string", "model", "x"), "exclude each other")
	has(t, f.fails("set", "permissions.allow", "Bash(ls)"), "sxh config add permissions.allow")
	has(t, f.fails("set", "nope", "1"), `unknown key "nope"`, "sxh config keys")
	if f.read(f.user) != before {
		t.Fatal("a refused value changed the file")
	}
	// Keys the file holds that sxh does not know are kept.
	f.write(f.user, `{"futureKey": {"a": 1}, "model": "x"}`)
	f.ok("set", "model", "y")
	if d := f.doc(f.user); d["model"] != "y" || d["futureKey"].(map[string]any)["a"] != float64(1) {
		t.Fatalf("unknown key lost: %s", f.read(f.user))
	}
}

// CFG-19: unset, add and remove.
func TestUnsetAddRemove(t *testing.T) {
	f := newFixture(t)
	has(t, f.ok("add", "permissions.allow", "Bash(git status)", "Bash(git diff:*)"),
		`Added "Bash(git status)", "Bash(git diff:*)" to permissions.allow in ~/.sxh/settings.json (user)`)
	out := f.ok("add", "permissions.allow", "Bash(git status)", "Bash(ls)")
	has(t, out, `Added "Bash(ls)" to permissions.allow`, `permissions.allow already has "Bash(git status)"`)
	allow := f.doc(f.user)["permissions"].(map[string]any)["allow"].([]any)
	if len(allow) != 3 {
		t.Fatalf("allow: %v", allow)
	}
	out = f.ok("remove", "permissions.allow", "Bash(ls)", "Bash(nope)")
	has(t, out, `Removed "Bash(ls)" from permissions.allow`, `permissions.allow has no "Bash(nope)"`)
	// A malformed rule is refused; a key that holds no list too.
	has(t, f.fails("add", "permissions.allow", "Bash(unclosed"), "Invalid permission rule")
	has(t, f.fails("add", "model", "x"), "not supported")
	// An entry of another file is not removed here, and the note says
	// where it is.
	f.write(f.project(), `{"permissions": {"allow": ["Bash(make:*)"]}}`)
	has(t, f.ok("remove", "permissions.allow", "Bash(make:*)"), `has no "Bash(make:*)"`, "project settings (.sxh/settings.json)", "--scope project")
	has(t, f.ok("remove", "permissions.allow", "Bash(make:*)", "--project"), `Removed "Bash(make:*)"`)
	if _, set := f.doc(f.project())["permissions"]; set {
		t.Fatalf("the emptied list stayed: %s", f.read(f.project()))
	}

	f.ok("set", "model", "m")
	has(t, f.ok("unset", "model"), "Unset model in ~/.sxh/settings.json (user)")
	has(t, f.ok("rm", "model"), "model is not set in ~/.sxh/settings.json (user)")
	if _, set := f.doc(f.user)["model"]; set {
		t.Fatal("model stayed")
	}
	// Another file still sets it.
	f.write(f.project(), `{"model": "team"}`)
	f.ok("set", "model", "mine")
	has(t, f.ok("unset", "model"), `Note: model is still "team", from the project settings (.sxh/settings.json)`)
}

// CFG-18: path, get and list read the files with the loader's merge.
func TestPathGetList(t *testing.T) {
	f := newFixture(t)
	if out := f.ok("path"); strings.TrimSpace(out) != f.user {
		t.Fatalf("path: %q", out)
	}
	if out := f.ok("path", "--project"); strings.TrimSpace(out) != f.project() {
		t.Fatalf("path --project: %q", out)
	}
	if out := f.ok("path", "--scope", "local"); strings.TrimSpace(out) != f.local() {
		t.Fatalf("path --scope local: %q", out)
	}
	if out := f.ok("path", "-g"); strings.TrimSpace(out) != f.user {
		t.Fatalf("path -g: %q", out)
	}
	has(t, f.fails("path", "--user", "--project"), "two scopes")

	// Unset: status 1.
	has(t, f.fails("get", "model"), "model is not set")
	has(t, f.fails("get", "nope"), "unknown key")

	f.write(f.user, `{"model": "user-model", "permissions": {"allow": ["Bash(a)"]}, "env": {"A": "1", "B": "u"}, "cleanupPeriodDays": 30}`)
	f.write(f.project(), `{"model": "team-model", "permissions": {"allow": ["Bash(b)"]}, "env": {"B": "p"}}`)
	f.write(f.local(), `{"model": "my-model"}`)
	if out := f.ok("get", "model"); out != "my-model\n" {
		t.Fatalf("get model: %q", out)
	}
	if out := f.ok("get", "model", "--user"); out != "user-model\n" {
		t.Fatalf("get model --user: %q", out)
	}
	if out := f.ok("get", "model", "--json"); out != "\"my-model\"\n" {
		t.Fatalf("get model --json: %q", out)
	}
	has(t, f.fails("get", "cleanupPeriodDays", "--project"), "cleanupPeriodDays is not set in .sxh/settings.json (project)")
	if out := f.ok("get", "permissions.allow"); out != "Bash(a)\nBash(b)\n" {
		t.Fatalf("get permissions.allow: %q", out)
	}
	if out := f.ok("get", "env.B"); out != "p\n" {
		t.Fatalf("get env.B: %q", out)
	}
	if out := f.ok("get", "cleanupPeriodDays"); out != "30\n" {
		t.Fatalf("get cleanupPeriodDays: %q", out)
	}
	// Each file that sets the key, highest first.
	want := "local\t.sxh/settings.local.json\tmy-model\nproject\t.sxh/settings.json\tteam-model\nuser\t~/.sxh/settings.json\tuser-model\n"
	if out := f.ok("get", "model", "--show-origin"); out != want {
		t.Fatalf("get model --show-origin:\n%q\nwant\n%q", out, want)
	}
	var withOrigin struct {
		Key    string
		Value  any
		Origin []origin
	}
	if err := json.Unmarshal([]byte(f.ok("get", "model", "--show-origin", "--json")), &withOrigin); err != nil ||
		withOrigin.Value != "my-model" || len(withOrigin.Origin) != 3 || withOrigin.Origin[0].Scope != "local" {
		t.Fatalf("get --show-origin --json: %+v %v", withOrigin, err)
	}

	out := f.ok("list")
	wantList := "cleanupPeriodDays = 30\nenv.A = \"1\"\nenv.B = \"p\"\nmodel = \"my-model\"\npermissions.allow = [\"Bash(a)\",\"Bash(b)\"]\n"
	if out != wantList {
		t.Fatalf("list:\n%s\nwant\n%s", out, wantList)
	}
	out = f.ok("list", "--show-origin")
	has(t, out, "model = \"my-model\"\t(local: .sxh/settings.local.json)", "cleanupPeriodDays = 30\t(user: ~/.sxh/settings.json)",
		"permissions.allow = [\"Bash(a)\",\"Bash(b)\"]\t(project: .sxh/settings.json, user: ~/.sxh/settings.json)")
	if out := f.ok("list", "--project"); out != "env.B = \"p\"\nmodel = \"team-model\"\npermissions.allow = [\"Bash(b)\"]\n" {
		t.Fatalf("list --project: %q", out)
	}
	var merged map[string]any
	if err := json.Unmarshal([]byte(f.ok("list", "--json")), &merged); err != nil || merged["model"] != "my-model" {
		t.Fatalf("list --json: %v %v", merged, err)
	}
	// --cwd names the project.
	other := t.TempDir()
	if out := f.ok("get", "model", "--cwd", other); out != "user-model\n" {
		t.Fatalf("get model --cwd: %q", out)
	}
	has(t, f.fails("get", "model", "--cwd", filepath.Join(other, "missing")), "not a directory")

	all := f.ok("path", "--all")
	has(t, all, "local", ".sxh/settings.local.json", "project", "user", "~/.sxh/settings.json", "valid", "managed", "not found")
}

// CFG-21: keys and describe print the registry.
func TestKeysAndDescribe(t *testing.T) {
	f := newFixture(t)
	out := f.ok("keys", "permissions")
	has(t, out, "permissions.allow  list of permission rule", "permissions.defaultMode", "applied", "any file")
	if strings.Contains(out, "\nmodel  ") {
		t.Fatalf("keys permissions lists model:\n%s", out)
	}
	has(t, f.ok("keys", "*Mode*"), "permissions.defaultMode")
	has(t, f.ok("keys", "providers"), "providers  object", "user, flag, managed only", "read when sxh-daemon starts")
	has(t, f.fails("keys", "zzzznope"), "no settings key matches")
	if all := f.ok("keys"); strings.Count(all, "\n") < 2*len(settings.Keys()) {
		t.Fatalf("keys lists %d lines for %d keys", strings.Count(all, "\n"), len(settings.Keys()))
	}
	var views []keyView
	if err := json.Unmarshal([]byte(f.ok("keys", "effortLevel", "--json")), &views); err != nil || len(views) == 0 {
		t.Fatalf("keys --json: %v", err)
	}
	if v := views[0]; v.Name != "effortLevel" || len(v.Choices) == 0 || v.Status == "" || len(v.Sources) != 5 || v.Origin != "claude-code" {
		t.Fatalf("keys --json: %+v", v)
	}

	f.write(f.user, `{"permissions": {"defaultMode": "plan"}}`)
	out = f.ok("describe", "permissions.defaultMode")
	has(t, out, "permissions.defaultMode\n", "Type:", "`acceptEdits`", "Status:", "applied", "Set in:", "Reference: docs/config.md",
		`Value now: "plan"`, "user: ~/.sxh/settings.json", "sxh config set permissions.defaultMode <value>")
	out = f.ok("describe", "providers.main.baseUrl")
	has(t, out, "providers\n", "(providers.main.baseUrl is a place in it)", "user, flag, managed only", "sxh daemon restart", "docs/daemon-settings.md", "Origin:    sxh (Claude Code has no such key)", "Value now: not set")
	has(t, f.ok("describe", "modelSettings.<model>.effortLevel"), "modelSettings.<model>.effortLevel")
	has(t, f.fails("describe", "nope"), "unknown key")
}

// CFG-22: validate prints doctor's lines; status 1 on errors.
func TestValidate(t *testing.T) {
	f := newFixture(t)
	has(t, f.ok("validate"), "user", "~/.sxh/settings.json", "not found")
	f.write(f.user, `{"model": "m", "permissions": {"allow": ["Bash(ls)"]}}`)
	out := f.ok("validate")
	has(t, out, "user     ~/.sxh/settings.json", "valid")
	if strings.Contains(out, "Invalid settings") {
		t.Fatalf("validate:\n%s", out)
	}
	// A value of the wrong type: the file is skipped whole.
	f.write(f.project(), `{"cleanupPeriodDays": "soon"}`)
	code, out, _ := f.run("validate")
	if code != 1 {
		t.Fatalf("validate with an invalid file: status %d\n%s", code, out)
	}
	has(t, out, "invalid: skipped whole (1 error)", "Invalid settings", "- .sxh/settings.json › cleanupPeriodDays: ", "Files with errors are skipped entirely")
	// One scope.
	has(t, f.ok("validate", "--user"), "valid")
	if code, _, _ := f.run("validate", "--project"); code != 1 {
		t.Fatal("validate --project: status 0")
	}
	// Not JSON.
	f.write(f.project(), `{"model": `)
	code, out, _ = f.run("validate", "--project")
	if code != 1 || !strings.Contains(out, "- .sxh/settings.json: ") {
		t.Fatalf("validate of a file that is not JSON: %d\n%s", code, out)
	}
	// A malformed rule drops the rule only: still status 1.
	f.write(f.project(), `{"permissions": {"allow": ["Bash(unclosed"]}}`)
	code, out, _ = f.run("validate", "--project")
	if code != 1 || !strings.Contains(out, "valid (1 rule dropped)") || !strings.Contains(out, "The rules above were dropped") {
		t.Fatalf("validate of a dropped rule: %d\n%s", code, out)
	}
	_ = os.Remove(f.project())

	// Named files, with the rules of their scope.
	cand := filepath.Join(f.ws, "candidate.json")
	f.write(cand, `{"model": "x"}`)
	has(t, f.ok("validate", "candidate.json"), "user", "valid")
	f.write(cand, `{"cleanupPeriodDays": "soon"}`)
	if code, out, _ := f.run("validate", cand); code != 1 || !strings.Contains(out, "› cleanupPeriodDays: ") {
		t.Fatalf("validate <file>: %d\n%s", code, out)
	}
	has(t, f.fails("validate", "missing.json"), "missing.json: no such file")
	// A daemon-level key in a project file is a note, not an error.
	f.write(f.project(), `{"daemon": {"http": {"enabled": false}}}`)
	out = f.ok("validate", ".sxh/settings.json")
	has(t, out, "project", "Notes", "daemon-level")
	if r := (&run{Env: &Env{Home: f.home, Paths: settings.Paths{User: f.user}}}); r.guessScope(f.local()) != settings.ScopeLocal ||
		r.guessScope(f.user) != settings.ScopeUser || r.guessScope("/etc/sxh/managed-settings.json") != settings.ScopeManaged ||
		r.guessScope(f.project()) != settings.ScopeProject {
		t.Fatal("guessScope")
	}
}

// CFG-19: a file that cannot be parsed is not overwritten; the managed
// scope is read-only.
func TestBrokenFileAndManaged(t *testing.T) {
	f := newFixture(t)
	f.write(f.user, `{"model": "x",`)
	has(t, f.fails("set", "model", "y"), "the file has errors and was left as it is", "sxh config edit")
	has(t, f.fails("add", "permissions.allow", "Bash(ls)"), "left as it is")
	has(t, f.fails("unset", "model"), "left as it is")
	if f.read(f.user) != `{"model": "x",` {
		t.Fatal("the broken file was rewritten")
	}
	has(t, f.fails("list", "--user"), "has errors", "sxh config validate")

	f.write(f.managed, `{"model": "policy"}`)
	for _, args := range [][]string{
		{"set", "model", "y", "--scope", "managed"}, {"unset", "model", "--scope", "managed"},
		{"add", "permissions.allow", "Bash(ls)", "--scope", "managed"}, {"init", "--scope", "managed"}, {"edit", "--scope", "managed"},
	} {
		has(t, f.fails(args...), "the managed settings are read-only", "administrator")
	}
	if f.read(f.managed) != `{"model": "policy"}` {
		t.Fatal("the managed file changed")
	}
	// It is read.
	if out := f.ok("get", "model", "--scope", "managed"); out != "policy\n" {
		t.Fatalf("get --scope managed: %q", out)
	}
	// And a value it sets wins over the one just written.
	f.write(f.user, `{}`)
	has(t, f.ok("set", "model", "mine"), "Note: the managed settings", `set model too, to "policy", and win over the user settings.`)
}

// CFG-19: what a project file may not hold.
func TestProjectScopeRestrictions(t *testing.T) {
	f := newFixture(t)
	prov := `{"type":"openai","baseUrl":"http://localhost:4000/v1","apiKeyEnv":"K","model":"m"}`
	has(t, f.fails("set", "providers.main", prov, "--project"), "daemon-level")
	has(t, f.fails("set", "providers.main", prov, "--local"), "daemon-level")
	has(t, f.fails("set", "autoMode", `{"allow":["x"]}`, "--project"), "autoMode")
	if _, err := os.Stat(f.project()); err == nil {
		t.Fatal("a refused write created the project file")
	}
	// A secret is refused in the checked-in file, written with a
	// warning elsewhere.
	errb := f.fails("set", "env.MY_API_KEY", "sk-123", "--project")
	has(t, errb, "MY_API_KEY looks like a secret", "checked in", "sxh auth set", "--local")
	has(t, f.fails("set", "env", `{"DB_PASSWORD":"x"}`, "--project"), "DB_PASSWORD looks like a secret")
	if _, err := os.Stat(f.project()); err == nil {
		t.Fatal("a refused secret created the project file")
	}
	code, out, errb := f.run("set", "env.MY_API_KEY", "sk-123", "--local")
	if code != 0 {
		t.Fatalf("secret in the local file: %d %s", code, errb)
	}
	has(t, out, "Set env.MY_API_KEY")
	has(t, errb, "Warning: MY_API_KEY looks like a secret", "apiKeyEnv")
	code, _, errb = f.run("set", "env.GITHUB_TOKEN", "x")
	if code != 0 || !strings.Contains(errb, "Warning: GITHUB_TOKEN looks like a secret") {
		t.Fatalf("secret in the user file: %d %s", code, errb)
	}
	if _, _, errb := f.run("set", "env.GOFLAGS", "x", "--project"); strings.Contains(errb, "secret") {
		t.Fatalf("GOFLAGS is no secret: %s", errb)
	}
	for name, want := range map[string]bool{"OPENAI_API_KEY": true, "gh_token": true, "CLIENT_SECRET_ID": true, "PGPASSWORD": true,
		"MAX_THINKING_TOKENS": false, "EDITOR": false, "KEYBOARD": false} {
		if secretName(name) != want {
			t.Errorf("secretName(%q) = %v", name, !want)
		}
	}
}

// CFG-19: the note about a higher file, and the local file's git
// exclude entry.
func TestShadowingAndGitIgnore(t *testing.T) {
	f := newFixture(t)
	f.write(f.local(), `{"model": "local-model"}`)
	out := f.ok("set", "model", "user-model")
	has(t, out, `Note: the local settings (.sxh/settings.local.json) set model too, to "local-model", and win over the user settings.`)
	// Lists add up: no note.
	f.write(f.local(), `{"permissions": {"allow": ["Bash(a)"]}}`)
	if out := f.ok("add", "permissions.allow", "Bash(b)"); strings.Contains(out, "Note:") {
		t.Fatalf("a list is not shadowed:\n%s", out)
	}
	// A lower file does not shadow.
	if out := f.ok("set", "model", "p", "--project"); strings.Contains(out, "Note:") {
		t.Fatalf("the user file does not win over the project file:\n%s", out)
	}

	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	g := newFixture(t)
	if out, err := exec.Command("git", "-C", g.ws, "init", "-q").CombinedOutput(); err != nil {
		t.Skipf("git init: %v %s", err, out)
	}
	has(t, g.ok("set", "model", "m", "--local"), "Created .sxh/settings.local.json", "git now ignores .sxh/settings.local.json")
	if ex, _ := os.ReadFile(filepath.Join(g.ws, ".git", "info", "exclude")); !strings.Contains(string(ex), "/.sxh/settings.local.json") {
		t.Fatalf("exclude: %s", ex)
	}
}

// CFG-19: a key sxh-daemon reads when it starts.
func TestDaemonRestartNote(t *testing.T) {
	f := newFixture(t)
	prov := `{"type":"openai","baseUrl":"http://localhost:4000/v1","apiKeyEnv":"K","model":"m"}`
	// No daemon: nothing to say.
	if out := f.ok("set", "providers.main", prov); strings.Contains(out, "restart") {
		t.Fatalf("no daemon runs:\n%s", out)
	}
	f.running = true
	has(t, f.ok("set", "providers.main.baseUrl", "http://localhost:4001/v1"),
		`Set providers.main.baseUrl = "http://localhost:4001/v1"`, "sxh-daemon reads providers when it starts: it restarts itself to apply it once no turn is running (give --restart to restart it now).")
	if f.doc(f.user)["providers"].(map[string]any)["main"].(map[string]any)["baseUrl"] != "http://localhost:4001/v1" {
		t.Fatalf("file: %s", f.read(f.user))
	}
	// Unchanged: no note.
	if out := f.ok("set", "providers.main.baseUrl", "http://localhost:4001/v1"); strings.Contains(out, "restart") {
		t.Fatalf("nothing changed:\n%s", out)
	}
	// A session key applies while sxh runs.
	if out := f.ok("set", "model", "main/m"); strings.Contains(out, "restart") {
		t.Fatalf("model needs no restart:\n%s", out)
	}
	has(t, f.ok("set", "apiKeyHelper", "/bin/print-key"), "sxh-daemon reads apiKeyHelper when it starts")
	has(t, f.ok("set", "daemon.http.enabled", "false"), "sxh-daemon reads daemon when it starts")
	if f.restarts != 0 {
		t.Fatal("restarted without --restart")
	}
	has(t, f.ok("set", "daemon.http.enabled", "true", "--restart"), "restarting it")
	if f.restarts != 1 {
		t.Fatalf("restarts = %d", f.restarts)
	}
	has(t, f.ok("unset", "apiKeyHelper", "--restart"), "restarting it")
	f.running = false
	has(t, f.ok("set", "apiKeyHelper", "/bin/k", "--restart"), "sxh-daemon is not running")
	if f.restarts != 2 {
		t.Fatalf("restarts = %d", f.restarts)
	}
	// A provider that cannot work is refused with the way to add one.
	has(t, f.fails("set", "providers.other.baseUrl", "http://x/v1"), "A new provider needs its type and a model at once")
}

// CFG-20: init.
func TestInit(t *testing.T) {
	f := newFixture(t)
	ex := filepath.Join(f.home, ".sxh", example.FileName)
	out := f.ok("init")
	has(t, out, "Wrote ~/.sxh/settings.json (user)", "Wrote ~/.sxh/settings.example.jsonc", "sxh never reads it",
		"No model provider", "sxh auth set anthropic", "Next:", "sxh config set model", "sxh config edit", "sxh config validate")
	d := f.doc(f.user)
	if d["$schema"] != schemaURL {
		t.Fatalf("$schema: %v", d["$schema"])
	}
	if _, has := d["providers"]; has {
		t.Fatal("a provider without a key in the environment")
	}
	perms := d["permissions"].(map[string]any)
	if len(perms["allow"].([]any)) != 0 || len(perms["ask"].([]any)) != 0 || len(perms["additionalDirectories"].([]any)) != 0 || len(perms["deny"].([]any)) != 3 {
		t.Fatalf("permissions: %v", perms)
	}
	if len(d["env"].(map[string]any)) != 0 || len(d["hooks"].(map[string]any)) != 0 {
		t.Fatalf("env/hooks: %s", f.read(f.user))
	}
	// No default is pinned.
	for _, k := range []string{"cleanupPeriodDays", "effortLevel", "outputStyle", "model"} {
		if _, has := d[k]; has {
			t.Errorf("init pins %s", k)
		}
	}
	if _, has := perms["defaultMode"]; has {
		t.Error("init pins permissions.defaultMode")
	}
	// What was written loads without a remark, deny rules included.
	file := settings.Parse(settings.ScopeUser, f.user, []byte(f.read(f.user)))
	if len(file.Diagnostics) != 0 || file.Rejected {
		t.Fatalf("the starter file has problems: %v", file.Diagnostics)
	}
	if got := file.Values[settings.KeyDeny]; len(got.([]string)) != 3 {
		t.Fatalf("deny rules as loaded: %v", got)
	}
	has(t, f.ok("validate"), "valid")
	if !bytes.Equal([]byte(f.read(ex)), example.JSONC) {
		t.Fatal("the example is not the embedded one")
	}
	if fi, _ := os.Stat(f.user); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode of the user file: %v", fi.Mode())
	}

	// An existing file is left alone; the example is refreshed.
	f.write(f.user, `{"model": "mine"}`)
	f.write(ex, "old")
	out = f.ok("init")
	has(t, out, "~/.sxh/settings.json exists: left as it is", "--force", "Wrote ~/.sxh/settings.example.jsonc")
	if f.read(f.user) != `{"model": "mine"}` || !bytes.Equal([]byte(f.read(ex)), example.JSONC) {
		t.Fatal("init without --force")
	}
	// --force keeps the old file.
	out = f.ok("init", "--force")
	has(t, out, "Kept the old file as ~/.sxh/settings.json.bak", "Wrote ~/.sxh/settings.json (user)")
	if f.read(f.user+".bak") != `{"model": "mine"}` {
		t.Fatal("the backup")
	}
	f.write(f.user, `{"model": "second"}`)
	has(t, f.ok("init", "--force"), "settings.json.bak.1")
	if f.read(f.user+".bak") != `{"model": "mine"}` || f.read(f.user+".bak.1") != `{"model": "second"}` {
		t.Fatal("the second backup")
	}
}

// CFG-20: the provider of a starter file.
func TestInitProvider(t *testing.T) {
	f := newFixture(t)
	f.env["ANTHROPIC_API_KEY"] = "sk-ant-secret-value"
	out := f.ok("init")
	has(t, out, `provider "anthropic" (anthropic, $ANTHROPIC_API_KEY is set): the key is read from $ANTHROPIC_API_KEY`)
	text := f.read(f.user)
	if strings.Contains(text, "sk-ant-secret-value") || strings.Contains(out, "sk-ant-secret-value") {
		t.Fatal("init wrote or printed the key")
	}
	p := f.doc(f.user)["providers"].(map[string]any)["anthropic"].(map[string]any)
	if p["type"] != "anthropic" || p["apiKeyEnv"] != "ANTHROPIC_API_KEY" || p["model"] == "" {
		t.Fatalf("provider: %v", p)
	}
	if file := settings.Parse(settings.ScopeUser, f.user, []byte(text)); len(file.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", file.Diagnostics)
	}
	// The provider entry names its type's model (one without a model
	// does not load); the top-level model is not pinned, and the help
	// says both.
	if p["model"] != config.DefaultAnthropicModel {
		t.Fatalf("provider model: %v", p["model"])
	}
	if _, pinned := f.doc(f.user)["model"]; pinned {
		t.Fatal("init pins the top-level model")
	}
	help := strings.Join(strings.Fields(f.ok("init", "--help")), " ") // the page is wrapped
	has(t, help, "No setting is pinned to its current default", "The provider entry alone names a model")
	if strings.Contains(help, "No default is pinned") {
		t.Fatal("the help still says no default is pinned")
	}

	f = newFixture(t)
	f.env["OPENAI_API_KEY"], f.env["OPENAI_BASE_URL"] = "sk-openai-secret", "http://localhost:4000/v1"
	f.running = true
	out = f.ok("init")
	has(t, out, `provider "openai"`, "endpoint http://localhost:4000/v1", "models from the endpoint", "sxh daemon restart")
	p = f.doc(f.user)["providers"].(map[string]any)["openai"].(map[string]any)
	if p["type"] != "openai" || p["baseUrl"] != "http://localhost:4000/v1" || p["apiKeyEnv"] != "OPENAI_API_KEY" || p["discoverModels"] != true {
		t.Fatalf("provider: %v", p)
	}
	if strings.Contains(f.read(f.user), "sk-openai-secret") {
		t.Fatal("init wrote the key")
	}

	// The options decide, over the environment.
	f = newFixture(t)
	f.env["ANTHROPIC_API_KEY"] = "x"
	f.running = true
	out = f.ok("init", "--provider", "work", "--provider-url", "http://localhost:4000/v1", "--api-key-env", "LLM_KEY", "--model", "gpt-6-luna", "--minimal", "--restart")
	has(t, out, `provider "work" (openai, from the options): the key is read from $LLM_KEY`, "restarting it")
	if f.restarts != 1 {
		t.Fatalf("restarts = %d", f.restarts)
	}
	d := f.doc(f.user)
	p = d["providers"].(map[string]any)["work"].(map[string]any)
	if d["model"] != "work/gpt-6-luna" || p["type"] != "openai" || p["model"] != "gpt-6-luna" || p["apiKeyEnv"] != "LLM_KEY" {
		t.Fatalf("file: %s", f.read(f.user))
	}
	if len(d) != 3 {
		t.Fatalf("--minimal wrote more than $schema, model and providers: %s", f.read(f.user))
	}
	if file := settings.Parse(settings.ScopeUser, f.user, []byte(f.read(f.user))); len(file.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", file.Diagnostics)
	}
	has(t, newFixture(t).fails("init", "--provider", "x"), "--provider-type")
	g := newFixture(t)
	has(t, g.fails("init", "--provider-type", "openai", "--provider-url", "not a url"), "is not an http(s) URL")
	has(t, g.fails("init", "--provider-type", "openai", "--api-key-env", "sk-the-key-itself"), "not the key itself")
	if _, err := os.Stat(g.user); err == nil {
		t.Fatal("a refused init wrote the file")
	}
	has(t, g.fails("init", "--provider-type", "gemini"), "Allowed choices are anthropic, openai")
}

// CFG-20: the team and personal files.
func TestInitProjectAndLocal(t *testing.T) {
	f := newFixture(t)
	f.env["ANTHROPIC_API_KEY"] = "x"
	out := f.ok("init", "--project")
	has(t, out, "Wrote .sxh/settings.json (project)", "git add .sxh/settings.json", "sxh config edit --project")
	if strings.Contains(out, "example") {
		t.Fatalf("a project gets no example:\n%s", out)
	}
	d := f.doc(f.project())
	if _, has := d["providers"]; has {
		t.Fatal("providers in a project file")
	}
	if len(d["permissions"].(map[string]any)["deny"].([]any)) != 3 {
		t.Fatalf("project file: %s", f.read(f.project()))
	}
	if file := settings.Parse(settings.ScopeProject, f.project(), []byte(f.read(f.project()))); len(file.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", file.Diagnostics)
	}
	if _, err := os.Stat(filepath.Join(f.ws, ".sxh", example.FileName)); err == nil {
		t.Fatal("the example was written into the project")
	}
	has(t, f.ok("init", "--local"), "Wrote .sxh/settings.local.json (local)")
	if file := settings.Parse(settings.ScopeLocal, f.local(), []byte(f.read(f.local()))); len(file.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", file.Diagnostics)
	}
	has(t, f.fails("init", "--project", "--force", "--provider-type", "openai"), "providers belong to the user settings")
	if _, err := os.Stat(f.user); err == nil {
		t.Fatal("init --project wrote the user file")
	}
}

// CFG-22: edit opens the editor and checks the file afterwards.
func TestEdit(t *testing.T) {
	f := newFixture(t)
	f.env["EDITOR"], f.env["VISUAL"] = "ed", "myvisual --wait"
	// A new file starts from the starter content.
	f.edit = func(file string) error {
		if file != f.user || !strings.Contains(f.read(file), `"$schema"`) {
			t.Errorf("the editor got %s: %s", file, f.read(file))
		}
		return os.WriteFile(file, []byte(`{"model": "edited"}`), 0o600)
	}
	out := f.ok("edit")
	has(t, out, "Created ~/.sxh/settings.json from the starter content", "~/.sxh/settings.json (user) is valid.")
	if f.editor != "myvisual --wait" {
		t.Fatalf("editor = %q", f.editor)
	}
	// No change.
	f.edit = nil
	has(t, f.ok("edit"), "No changes to ~/.sxh/settings.json (user).")

	// Broken, and nobody to ask: the problems, status 1.
	f.edit = func(file string) error { return os.WriteFile(file, []byte(`{"cleanupPeriodDays": "soon"}`), 0o600) }
	errb := f.fails("edit")
	has(t, errb, "~/.sxh/settings.json (user) has problems:", "› cleanupPeriodDays: ", "Files with errors are skipped entirely")
	if strings.Contains(errb, "Fix it now?") {
		t.Fatalf("asked without a terminal:\n%s", errb)
	}

	// At a terminal: asked, and the file is opened again.
	f.interactive, f.stdin = true, "\n"
	calls := 0
	f.edit = func(file string) error {
		calls++
		if calls == 1 {
			return os.WriteFile(file, []byte(`{"model": `), 0o600)
		}
		return os.WriteFile(file, []byte(`{"model": "fixed", "apiKeyHelper": "/bin/k"}`), 0o600)
	}
	f.running = true
	code, out, errb := f.run("edit")
	if code != 0 || calls != 2 {
		t.Fatalf("edit, fixed at the second try: status %d, %d calls\n%s\n%s", code, calls, out, errb)
	}
	has(t, errb, "has problems:", "Fix it now? [Y/n]")
	has(t, out, "is valid.", "sxh-daemon reads apiKeyHelper when it starts")
	// "n" leaves it broken.
	f.stdin, calls = "n\n", 0
	f.edit = func(file string) error { calls++; return os.WriteFile(file, []byte(`{`), 0o600) }
	has(t, f.fails("edit"), "Left as it is.")
	if calls != 1 {
		t.Fatalf("calls = %d", calls)
	}
	// The editor fails.
	f.edit = func(string) error { return errors.New("exit status 127") }
	has(t, f.fails("edit"), "the editor (myvisual --wait) failed", "$VISUAL or $EDITOR")
	// A project file.
	f.edit = func(file string) error {
		if file != f.project() {
			t.Errorf("edit --project opened %s", file)
		}
		return nil
	}
	f.interactive = false
	has(t, f.ok("edit", "--project"), "Created .sxh/settings.json from the starter content")
}

// CFG-23: every verb has a help page with examples.
func TestHelp(t *testing.T) {
	f := newFixture(t)
	out := f.ok("--help")
	has(t, out, "Usage: sxh config [options] [command]", "(sxh only", "Examples:", "sxh config init", "docs/configuration.md")
	for _, verb := range []string{"path", "init", "get", "set", "unset", "add", "remove", "list", "keys", "describe", "edit", "validate"} {
		has(t, out, "  "+verb)
		page := f.ok(verb, "--help")
		has(t, page, "Usage: sxh config "+verb, "Examples:", "sxh config "+verb)
		if page2 := f.ok("help", verb); page2 != page {
			t.Errorf("sxh config help %s differs from sxh config %s --help", verb, verb)
		}
	}
	has(t, f.ok("rm", "--help"), "Usage: sxh config unset|rm")
	// Without a verb: the usage on stderr, status 1, as sxh's other
	// commands with subcommands.
	has(t, f.fails(), "Usage: sxh config")
	has(t, f.fails("frobnicate"), "error: unknown command 'frobnicate'")
	has(t, f.fails("set", "model"), "error: missing required argument 'value'")
	has(t, f.fails("get", "model", "--scope", "everywhere"), "Allowed choices are user, project, local, managed")
	has(t, f.fails("get", "model", "--nope"), "error: unknown option '--nope'")
}

// The tests above never touch a real settings file: the fixture's paths
// are the only ones a command can reach.
func TestFixtureIsIsolated(t *testing.T) {
	f := newFixture(t)
	f.ok("init")
	real, _ := os.UserHomeDir()
	if strings.HasPrefix(f.user, filepath.Join(real, ".sxh")) {
		t.Fatalf("the fixture writes the real settings: %s", f.user)
	}
}
