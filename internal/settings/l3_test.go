package settings_test

// L3 tests of the settings area (docs/protocol/settings.md) over a real
// Unix socket: the layered files drive permissions, the default mode, the
// model and the shell environment; hot reload; trust gating; refused
// writes.

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

type env struct {
	d             *daemontest.Daemon
	ws            string
	user, managed string
}

// start runs a daemon whose user and managed settings files live in a
// temporary directory and whose settings poll is fast.
func start(t *testing.T, configure func(*config.Config)) *env {
	t.Helper()
	dir := t.TempDir()
	e := &env{user: filepath.Join(dir, "config", "sxh", "settings.json"), managed: filepath.Join(dir, "etc", "managed-settings.json")}
	t.Setenv(settings.EnvUserFile, e.user)
	t.Setenv(settings.EnvManagedFile, e.managed)
	old := application.SettingsPollInterval
	application.SettingsPollInterval = 20 * time.Millisecond
	t.Cleanup(func() { application.SettingsPollInterval = old })
	e.d = daemontest.Start(t, daemontest.Options{Configure: configure})
	e.ws = filepath.Join(e.d.Dir, "ws")
	if err := os.MkdirAll(e.ws, 0o755); err != nil {
		t.Fatal(err)
	}
	return e
}

func put(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	tmp := path + ".new"
	if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
}

func rpcCode(err error) int {
	var re *client.RPCError
	if errors.As(err, &re) {
		return re.Code
	}
	return 0
}

func waitFor(t *testing.T, what string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func (e *env) session(t *testing.T, c *client.Client, role string) string {
	t.Helper()
	created, err := c.SessionCreate(context.Background(), "s", e.ws, "")
	if err != nil {
		t.Fatal(err)
	}
	sid := created["id"].(string)
	if _, err := c.SessionAttach(context.Background(), sid, role); err != nil {
		t.Fatal(err)
	}
	return sid
}

func (e *env) run(t *testing.T, c *client.Client, sid, input, want string) string {
	t.Helper()
	tr, err := c.TurnSubmitWith(context.Background(), sid, input, client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		got, err := e.d.App.TurnGet(context.Background(), sid, tr.ID)
		if err == nil && got.Status.String() == want {
			break
		}
		if time.Now().After(deadline) {
			if err != nil {
				t.Fatalf("turn %q: want %s: %v", input, want, err)
			}
			t.Fatalf("turn %q: want %s, still %s (error %q, metadata %v)", input, want, got.Status, got.Error, got.Metadata)
		}
		time.Sleep(10 * time.Millisecond)
	}
	return tr.ID
}

func shell(callID, cmd string) fake.ToolCallStep {
	args, _ := json.Marshal(map[string]string{"command": cmd})
	return fake.ToolCallStep{CallID: callID, Tool: "Bash", Args: args}
}

func say(s string) fake.TextStep { return fake.TextStep{Chunks: []string{s}} }

func toolResult(t *testing.T, f *fake.Fake, callID string) providers.ToolResultBlock {
	t.Helper()
	for _, req := range f.Requests() {
		for _, m := range req.Messages {
			for _, b := range m.Blocks {
				if r, ok := b.(providers.ToolResultBlock); ok && r.CallID == callID {
					return r
				}
			}
		}
	}
	t.Fatalf("no tool result for %s", callID)
	return providers.ToolResultBlock{}
}

func approvals(t *testing.T, c *client.Client, sid string) []client.Approval {
	t.Helper()
	list, err := c.PermissionList(context.Background(), client.ApprovalListOptions{SessionID: sid})
	if err != nil {
		t.Fatal(err)
	}
	return list
}

type changes struct {
	mu   sync.Mutex
	list []client.SettingsChangedPayload
}

// watch collects the settings.changed events of a session.
func watch(t *testing.T, c *client.Client, sid string) *changes {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	st, err := c.Subscribe(ctx, sid, 0, 1024)
	if err != nil {
		t.Fatal(err)
	}
	out := &changes{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			var ev events.Envelope
			var ok bool
			if ev, ok = st.Next(ctx); !ok {
				return
			}
			if ev.Type != client.EventSettingsChanged {
				continue
			}
			var p client.SettingsChangedPayload
			if json.Unmarshal(ev.Payload, &p) == nil {
				out.mu.Lock()
				out.list = append(out.list, p)
				out.mu.Unlock()
			}
		}
	}()
	t.Cleanup(func() { cancel(); st.Unsubscribe(); <-done })
	return out
}

func (c *changes) find(match func(client.SettingsChangedPayload) bool) (client.SettingsChangedPayload, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, p := range c.list {
		if match(p) {
			return p, true
		}
	}
	return client.SettingsChangedPayload{}, false
}

func (c *changes) wait(t *testing.T, what string, match func(client.SettingsChangedPayload) bool) client.SettingsChangedPayload {
	t.Helper()
	var got client.SettingsChangedPayload
	waitFor(t, "settings.changed: "+what, func() bool {
		p, ok := c.find(match)
		got = p
		return ok
	})
	return got
}

func has(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// The capability is advertised; settings.get describes scopes, keys and
// sources without a session.
func TestL3SettingsGet(t *testing.T) {
	e := start(t, func(c *config.Config) { c.Permissions.DefaultMode = "plan" })
	ctx := context.Background()
	c := e.d.Client(t)
	caps, err := c.Capabilities(ctx)
	if err != nil || !has(caps.Features, "settings") {
		t.Fatalf("capabilities: %v %v", err, caps)
	}
	put(t, e.user, `{"model": "user-model", "permissions": {"allow": ["Bash(git status)"]}, "env": {"TOKEN": "secret"}, "bogus": 1}`)
	put(t, settings.ProjectPath(e.ws), `{"model": "project-model"}`)
	got, err := c.SettingsGetWorkspace(ctx, e.ws)
	if err != nil {
		t.Fatal(err)
	}
	if got.WorkspacePath != e.ws || got.Trusted || strings.Join(got.Precedence, ">") != "managed>flag>profile>local>project>user>system>global" {
		t.Fatalf("view: %+v", got)
	}
	scopes := map[string]client.SettingsScopeFile{}
	for _, s := range got.Scopes {
		scopes[s.Scope] = s
	}
	if len(scopes) != 4 || scopes["managed"].Writable || scopes["managed"].Path != e.managed || !scopes["user"].Writable || !scopes["user"].Exists {
		t.Fatalf("scopes: %+v", got.Scopes)
	}
	if p := scopes["project"]; !p.Exists || p.Loaded || p.Writable || p.Skipped == "" {
		t.Fatalf("an untrusted project file must be listed as skipped: %+v", p)
	}
	model := got.Entry("model")
	if string(model.Value) != `"user-model"` || model.Scope != "user" || model.File != e.user || model.Status != "applied" {
		t.Fatalf("model: %+v", model)
	}
	mode := got.Entry("permissions.defaultMode")
	if string(mode.Value) != `"plan"` || mode.Scope != "system" || len(mode.Enum) == 0 {
		t.Fatalf("the daemon config is the system layer: %+v", mode)
	}
	allow := got.Entry("permissions.allow")
	if len(allow.Items) != 1 || allow.Items[0].Scope != "user" || allow.Items[0].Value != "Bash(git status)" {
		t.Fatalf("allow: %+v", allow)
	}
	if env := got.Entry("env"); env.Redacted || len(env.Items) != 1 || env.Items[0].Value != "secret" {
		t.Fatalf("env on an admin connection: %+v", env)
	}
	if e := got.Entry("statusLine"); e == nil || e.Status != "applied" || e.Note == "" || e.Set {
		t.Fatalf("statusLine: %+v", e)
	}
	// Unknown keys ("bogus") are tolerated without a word, as in Claude
	// Code.
	if len(got.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %+v", got.Diagnostics)
	}
	if a := got.ToolAliases["Task"]; len(a) != 1 || a[0] != "Agent" {
		t.Fatalf("aliases: %v", got.ToolAliases)
	}
	if _, err := c.SettingsGetWorkspace(ctx, "relative/path"); rpcCode(err) != -32602 {
		t.Fatalf("relative workspace: %v", err)
	}
	var out map[string]any
	if err := c.Do(ctx, "settings.get", map[string]any{"session_id": "x", "workspace_path": e.ws}, &out); rpcCode(err) != -32602 {
		t.Fatalf("both selectors: %v", err)
	}
	if _, err := c.SettingsGet(ctx, "sess_missing"); !client.IsNotFound(err) {
		t.Fatalf("unknown session: %v", err)
	}
}

// An observer connection sees the names of env variables, not their
// values.
func TestL3SettingsGetRedactsEnvForObservers(t *testing.T) {
	e := start(t, func(c *config.Config) { c.Auth.Tokens = map[string]string{"tok": "admin"} })
	put(t, e.user, `{"env": {"TOKEN": "secret"}}`)
	anon := e.d.Client(t)
	got, err := anon.SettingsGetWorkspace(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	env := got.Entry("env")
	raw, _ := json.Marshal(got)
	if !env.Redacted || env.Items[0].Name != "TOKEN" || strings.Contains(string(raw), "secret") {
		t.Fatalf("env leaked to an observer: %s", raw)
	}
}

// Settings rules decide tool calls, and a changed file applies from the
// next tool call without a restart (and survives one).
func TestL3RulesApplyAndHotReload(t *testing.T) {
	e := start(t, nil)
	ctx := context.Background()
	put(t, e.user, `{"permissions": {"allow": ["Bash(echo:*)"]}}`)
	c := e.d.Client(t)
	sid := e.session(t, c, "approver")
	ch := watch(t, c, sid)

	e.d.Fake().SetSteps(shell("c1", "env echo one"), say("done"))
	e.run(t, c, sid, "go", "COMPLETED")
	if r := toolResult(t, e.d.Fake(), "c1"); r.IsError || !strings.Contains(r.Content, "one") {
		t.Fatalf("allowed command result: %+v", r)
	}
	if n := len(approvals(t, c, sid)); n != 0 {
		t.Fatalf("the allow rule did not silence the prompt: %d approvals", n)
	}
	rules, err := c.PermissionRules(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	var listed *client.Rule
	for i := range rules.Rules {
		if rules.Rules[i].Source == "settings" {
			listed = &rules.Rules[i]
		}
	}
	if listed == nil || listed.Rule != "Bash(echo:*)" || listed.Scope != "user" || listed.File != e.user || listed.Removable ||
		listed.ToolPattern != "Bash" || listed.ResourcePattern != "echo *" || listed.Effect != "allow" {
		t.Fatalf("permission.rules.list: %+v", rules.Rules)
	}

	// The user edits the file: deny instead of allow.
	put(t, e.user, `{"permissions": {"deny": ["Bash(echo:*)"]}}`)
	p := ch.wait(t, "file edit", func(p client.SettingsChangedPayload) bool {
		return p.Reason == "file" && has(p.Keys, "permissions.deny")
	})
	if p.SessionID != sid || p.WorkspacePath != e.ws || !has(p.Scopes, "user") || !has(p.Files, e.user) || !has(p.Keys, "permissions.allow") || p.Errors != 0 {
		t.Fatalf("settings.changed: %+v", p)
	}
	e.d.Fake().SetSteps(shell("c2", "env echo two"), say("done"))
	e.run(t, c, sid, "again", "COMPLETED")
	if r := toolResult(t, e.d.Fake(), "c2"); !r.IsError || r.Content != "Permission to use Bash with echo:* has been denied." {
		t.Fatalf("denied command result: %+v", r)
	}

	// An invalid edit keeps the deny rule and reports where the error is.
	put(t, e.user, "{\n  \"permissions\": {\"deny\": [\"Bash(echo:*)\"]},\n  \"model\": 5 oops\n}")
	p = ch.wait(t, "broken file", func(p client.SettingsChangedPayload) bool { return p.Errors > 0 })
	if len(p.Keys) != 0 {
		t.Fatalf("a broken file must not change values: %+v", p)
	}
	view, err := c.SettingsGet(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Diagnostics) != 1 || view.Diagnostics[0].File != e.user || view.Diagnostics[0].Line != 3 || view.Diagnostics[0].Severity != "error" {
		t.Fatalf("diagnostics: %+v", view.Diagnostics)
	}
	e.d.Fake().SetSteps(shell("c3", "echo three"), say("done"))
	e.run(t, c, sid, "again", "COMPLETED")
	if r := toolResult(t, e.d.Fake(), "c3"); !r.IsError {
		t.Fatalf("the last valid deny rule must stay in effect: %+v", r)
	}

	// Ask rule, then a restart: the files are the state.
	put(t, e.user, `{"permissions": {"ask": ["Bash(echo:*)"], "allow": ["Bash"]}}`)
	ch.wait(t, "ask rule", func(p client.SettingsChangedPayload) bool { return has(p.Keys, "permissions.ask") })
	e.d.Restart(t)
	c = e.d.Client(t)
	if _, err := c.SessionAttach(ctx, sid, "approver"); err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetSteps(shell("c4", "echo four"), say("done"))
	tr, err := c.TurnSubmitWith(ctx, sid, "after restart", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var pending client.Approval
	waitFor(t, "an approval for the ask rule", func() bool {
		list, err := c.PermissionList(ctx, client.ApprovalListOptions{SessionID: sid, State: "PENDING"})
		if err != nil || len(list) == 0 {
			return false
		}
		pending = list[0]
		return true
	})
	if pending.Reason != "Rule Bash(echo:*) from user settings says to ask.\n/permissions to update rules" {
		t.Fatalf("approval reason: %q", pending.Reason)
	}
	if _, err := c.PermissionApprove(ctx, pending.ID, client.ApproveOptions{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "turn completed", func() bool {
		got, err := e.d.App.TurnGet(ctx, sid, tr.ID)
		return err == nil && got.Status.String() == "COMPLETED"
	})
}

// Project and local scopes load only once the workspace is trusted;
// trusting it is reported as a settings change.
func TestL3ProjectScopeNeedsTrust(t *testing.T) {
	e := start(t, nil)
	ctx := context.Background()
	put(t, settings.ProjectPath(e.ws), `{"permissions": {"allow": ["Bash(env echo:*)"]}, "hooks": {"Stop": [{"command": "true"}]}}`)
	c := e.d.Client(t)
	sid := e.session(t, c, "approver")
	ch := watch(t, c, sid)

	e.d.Fake().SetSteps(shell("c1", "env echo one"), say("done"))
	tr, err := c.TurnSubmitWith(ctx, sid, "go", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var pending client.Approval
	waitFor(t, "an approval in the untrusted workspace", func() bool {
		list, err := c.PermissionList(ctx, client.ApprovalListOptions{SessionID: sid, State: "PENDING"})
		if err != nil || len(list) == 0 {
			return false
		}
		pending = list[0]
		return true
	})
	if _, err := c.PermissionDeny(ctx, pending.ID, "no"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "turn end", func() bool {
		got, err := e.d.App.TurnGet(ctx, sid, tr.ID)
		return err == nil && got.Status.String() == "COMPLETED"
	})
	// Writing a scope that would not load is refused.
	for _, scope := range []string{"project", "local"} {
		_, err := c.SettingsUpdate(ctx, sid, scope, "model", "set", "m")
		if rpcCode(err) != -32006 || !client.IsUntrustedWorkspace(err) {
			t.Fatalf("update of the %s scope of an untrusted workspace: %v", scope, err)
		}
	}
	if _, err := os.Stat(settings.LocalPath(e.ws)); !os.IsNotExist(err) {
		t.Fatal("a refused write created the local file")
	}

	if _, err := c.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
		t.Fatal(err)
	}
	p := ch.wait(t, "trust", func(p client.SettingsChangedPayload) bool { return p.Reason == "trust" })
	if !has(p.Scopes, "project") || !has(p.Scopes, "local") {
		t.Fatalf("settings.changed: %+v", p)
	}
	view, err := c.SettingsGet(ctx, sid)
	if err != nil || !view.Trusted || len(view.Entry("permissions.allow").Items) != 1 || view.Entry("permissions.allow").Items[0].Scope != "project" {
		t.Fatalf("trusted view: %v %+v", err, view)
	}
	before := len(approvals(t, c, sid))
	e.d.Fake().SetSteps(shell("c2", "env echo two"), say("done"))
	e.run(t, c, sid, "again", "COMPLETED")
	if r := toolResult(t, e.d.Fake(), "c2"); r.IsError {
		t.Fatalf("trusted project allow rule: %+v", r)
	}
	if len(approvals(t, c, sid)) != before {
		t.Fatal("the trusted project allow rule still asked")
	}
	// The existing project hooks key keeps loading from the same file,
	// and the user and local scopes carry hooks too.
	hooksView, err := c.SettingsGet(ctx, sid)
	if err != nil || !hooksView.Entry("hooks").Set || hooksView.Entry("hooks").Scope != "project" {
		t.Fatalf("hooks entry: %v %+v", err, hooksView.Entry("hooks"))
	}
	put(t, e.user, `{"hooks": {"Stop": [{"command": "echo user"}]}}`)
	put(t, settings.LocalPath(e.ws), `{"hooks": {"Stop": [{"command": "echo local"}]}}`)
	waitFor(t, "hooks of every scope", func() bool {
		if _, err := c.ExtensionsReload(ctx, sid); err != nil {
			return false
		}
		list, err := c.HooksList(ctx, sid)
		if err != nil {
			return false
		}
		scopes := map[string]string{}
		for _, h := range list.Hooks {
			scopes[h.Scope] = h.Command
		}
		return scopes["user"] == "echo user" && scopes["project"] == "true" && scopes["local"] == "echo local"
	})
}

// settings.update: approver on a session of the workspace, managed scope
// read-only, invalid input refused, bypass default guarded; a write is
// applied and announced.
func TestL3UpdateAuthorizationAndRefusals(t *testing.T) {
	e := start(t, nil)
	ctx := context.Background()
	owner := e.d.Client(t, client.Options{ClientID: "owner"})
	sid := e.session(t, owner, "approver")
	if _, err := owner.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
		t.Fatal(err)
	}
	obs := e.d.Client(t)
	ctl := e.d.Client(t)
	stranger := e.d.Client(t)
	adm := e.d.Client(t, client.Options{ClientID: "boss"})
	for c, role := range map[*client.Client]string{obs: "observer", ctl: "controller", adm: "admin"} {
		if _, err := c.SessionAttach(ctx, sid, role); err != nil {
			t.Fatal(err)
		}
	}
	for _, scope := range []string{"user", "project", "local"} {
		if _, err := obs.SettingsUpdate(ctx, sid, scope, "model", "set", "m"); rpcCode(err) != -32004 {
			t.Fatalf("observer writes %s: %v", scope, err)
		}
		if _, err := ctl.SettingsUpdate(ctx, sid, scope, "permissions.allow", "add", "Bash"); rpcCode(err) != -32004 {
			t.Fatalf("controller writes %s: %v", scope, err)
		}
		if _, err := stranger.SettingsUpdate(ctx, sid, scope, "model", "set", "m"); rpcCode(err) != -32000 {
			t.Fatalf("unattached client writes %s: %v", scope, err)
		}
	}
	var out map[string]any
	if err := owner.Do(ctx, "settings.update", map[string]any{"scope": "user", "key": "model", "value": "m"}, &out); rpcCode(err) != -32602 {
		t.Fatalf("update without a session: %v", err)
	}
	refusals := []struct {
		scope, key, op string
		value          any
		code           int
	}{
		{"managed", "model", "set", "m", -32004},
		{"system", "model", "set", "m", -32602},
		{"user", "nope", "set", "m", -32602},
		{"user", "model", "set", 7, -32602},
		{"user", "permissions.allow", "add", "Bash(", -32602},
		{"user", "permissions.allow", "add", "*", -32602},
		{"user", "permissions.defaultMode", "set", "bypassPermissions", -32004}, // approver, no allow_bypass
		{"project", "permissions.defaultMode", "set", "bypassPermissions", -32004},
		{"user", "model", "frobnicate", "m", -32602},
	}
	for _, r := range refusals {
		if _, err := owner.SettingsUpdate(ctx, sid, r.scope, r.key, r.op, r.value); rpcCode(err) != r.code {
			t.Errorf("update %s %s %s %v: %v, want code %d", r.scope, r.op, r.key, r.value, err, r.code)
		}
	}
	for _, p := range []string{e.user, e.managed, settings.ProjectPath(e.ws), settings.LocalPath(e.ws)} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("a refused write created %s", p)
		}
	}

	// An accepted write: applied at once, announced with its author.
	ch := watch(t, obs, sid)
	res, err := owner.SettingsUpdate(ctx, sid, "local", "permissions.allow", "add", "Bash(echo:*)")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Changed || !res.Created || res.Path != settings.LocalPath(e.ws) || res.Scope != "local" || res.GitIgnore != settings.GitIgnoreNoRepo {
		t.Fatalf("result: %+v", res)
	}
	if it := res.Settings.Entry("permissions.allow").Items; len(it) != 1 || it[0].Scope != "local" {
		t.Fatalf("returned settings: %+v", it)
	}
	p := ch.wait(t, "update", func(p client.SettingsChangedPayload) bool { return p.Reason == "update" })
	if p.By != "owner" || !has(p.Keys, "permissions.allow") || !has(p.Scopes, "local") {
		t.Fatalf("settings.changed: %+v", p)
	}
	e.d.Fake().SetSteps(shell("c1", "env echo one"), say("done"))
	e.run(t, owner, sid, "go", "COMPLETED")
	if r := toolResult(t, e.d.Fake(), "c1"); r.IsError || len(approvals(t, owner, sid)) != 0 {
		t.Fatalf("the written rule is not in effect: %+v", r)
	}
	if res, err = owner.SettingsUpdate(ctx, sid, "local", "permissions.allow", "add", "Bash(echo:*)"); err != nil || res.Changed {
		t.Fatalf("repeating an add: %+v %v", res, err)
	}
	if res, err = owner.SettingsUpdate(ctx, sid, "local", "permissions.allow", "remove", "Bash(echo:*)"); err != nil || !res.Changed {
		t.Fatalf("remove: %+v %v", res, err)
	}
	if res, err = owner.SettingsUpdate(ctx, sid, "user", "env.GREETING", "set", "hello"); err != nil || !res.Created {
		t.Fatalf("env entry: %+v %v", res, err)
	}

	// An admin attachment may make bypassPermissions the default, in the
	// user scope only.
	if _, err := adm.SettingsUpdate(ctx, sid, "user", "permissions.defaultMode", "set", "bypassPermissions"); err != nil {
		t.Fatalf("admin sets the bypass default: %v", err)
	}
	if _, err := adm.SettingsUpdate(ctx, sid, "local", "permissions.defaultMode", "set", "bypassPermissions"); rpcCode(err) != -32602 {
		t.Fatalf("bypass default in the local scope: %v", err)
	}
	rules, err := owner.PermissionRules(ctx, sid)
	if err != nil || rules.Mode != client.ModeBypassPermissions || rules.ModeSource != "settings" {
		t.Fatalf("mode after the update: %v %+v", err, rules)
	}

	// A file the daemon cannot parse is not overwritten.
	put(t, e.user, `{"model": `)
	if _, err := owner.SettingsUpdate(ctx, sid, "user", "model", "set", "m"); !client.IsConflict(err) {
		t.Fatalf("update of a broken file: %v", err)
	}
}

// defaultMode, model, env and disableBypassPermissionsMode reach the
// session; explicit session configuration still wins.
func TestL3DefaultsReachTheSession(t *testing.T) {
	e := start(t, func(c *config.Config) {
		c.Permissions.AllowBypass = true
		yes := true
		p := c.Providers.Registry["fake"]
		p.Models = append(p.Models, config.ModelConfig{ID: "settings-model", SupportsEffort: &yes}, config.ModelConfig{ID: "session-model", SupportsEffort: &yes})
		c.Providers.Registry["fake"] = p
	})
	ctx := context.Background()
	extra := t.TempDir()
	put(t, filepath.Join(extra, "note.txt"), "outside-content")
	put(t, e.user, `{
  "model": "settings-model", "effortLevel": "high",
  "env": {"SXH_SETTINGS_PROBE": "from-settings"},
  "permissions": {"defaultMode": "acceptEdits", "allow": ["Bash(printenv:*)"], "deny": ["git_commit"],
    "additionalDirectories": ["`+extra+`"]}
}`)
	c := e.d.Client(t)
	sid := e.session(t, c, "admin")
	rules, err := c.PermissionRules(ctx, sid)
	if err != nil || rules.Mode != client.ModeAcceptEdits || rules.ModeSource != "settings" {
		t.Fatalf("default mode: %v %+v", err, rules)
	}
	args, _ := json.Marshal(map[string]string{"path": "a.txt", "content": "x"})
	e.d.Fake().SetSteps(fake.ToolCallStep{CallID: "w1", Tool: "Write", Args: args}, shell("c1", "printenv SXH_SETTINGS_PROBE"),
		fake.ToolCallStep{CallID: "r1", Tool: "Read", Args: json.RawMessage(`{"path":"` + filepath.Join(extra, "note.txt") + `"}`)}, say("done"))
	e.run(t, c, sid, "go", "COMPLETED")
	if len(approvals(t, c, sid)) != 0 {
		t.Fatal("acceptEdits from settings still asked for the write")
	}
	if r := toolResult(t, e.d.Fake(), "c1"); r.IsError || !strings.Contains(r.Content, "from-settings") {
		t.Fatalf("env did not reach the shell tool: %+v", r)
	}
	reqs := e.d.Fake().Requests()
	if reqs[0].Model != "settings-model" {
		t.Fatalf("model = %q, want the settings default", reqs[0].Model)
	}
	if reqs[0].Effort != "high" {
		t.Fatalf("effort = %q, want the settings default (effortLevel)", reqs[0].Effort)
	}

	for _, td := range reqs[0].Tools {
		if td.Name == "git_commit" {
			t.Fatal("a tool denied as a whole is still offered to the model")
		}
	}
	if r := toolResult(t, e.d.Fake(), "r1"); r.IsError || !strings.Contains(r.Content, "outside-content") {
		t.Fatalf("additionalDirectories did not reach Read: %+v", r)
	}

	// The session's own configuration wins over the settings defaults.
	if _, err := c.SessionConfigure(ctx, sid, client.ConfigureOptions{Model: client.String("session-model"), Effort: client.String("low"), PermissionMode: client.String(client.ModeDefault)}); err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetSteps(say("ok"))
	e.run(t, c, sid, "again", "COMPLETED")
	reqs = e.d.Fake().Requests()
	if got := reqs[len(reqs)-1].Model; got != "session-model" {
		t.Fatalf("model = %q, want the session's", got)
	}
	if got := reqs[len(reqs)-1].Effort; got != "low" {
		t.Fatalf("effort = %q, want the session's", got)
	}
	if rules, _ = c.PermissionRules(ctx, sid); rules.Mode != client.ModeDefault || rules.ModeSource != "session" {
		t.Fatalf("session mode: %+v", rules)
	}

	// disableBypassPermissionsMode: no bypass, even for an admin with
	// allow_bypass, and a session already in that mode leaves it.
	if _, err := c.SessionConfigure(ctx, sid, client.ConfigureOptions{PermissionMode: client.String(client.ModeBypassPermissions)}); err != nil {
		t.Fatalf("bypass before the policy: %v", err)
	}
	put(t, e.managed, `{"permissions": {"disableBypassPermissionsMode": "disable"}}`)
	waitFor(t, "the managed policy to load", func() bool {
		r, err := c.PermissionRules(ctx, sid)
		return err == nil && r.Mode == client.ModeDefault && r.ModeSource == "settings"
	})
	if _, err := c.SessionConfigure(ctx, sid, client.ConfigureOptions{PermissionMode: client.String(client.ModeBypassPermissions)}); rpcCode(err) != -32004 {
		t.Fatalf("bypass against the managed policy: %v", err)
	}
	if _, err := c.SettingsUpdate(ctx, sid, "managed", "permissions.disableBypassPermissionsMode", "unset", nil); rpcCode(err) != -32004 {
		t.Fatalf("unsetting the managed policy: %v", err)
	}
}
