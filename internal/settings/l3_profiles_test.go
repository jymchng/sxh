package settings_test

// L3 tests of profiles and the flag scope (docs/protocol/profiles.md)
// over a real Unix socket.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/pkg/client"
)

func (e *env) userProfile(name string) string {
	return filepath.Join(filepath.Dir(e.user), "profiles", name+".json")
}

func (e *env) projectProfile(name string) string {
	return filepath.Join(e.ws, ".sxh", "profiles", name+".json")
}

// create makes a session with a flag scope and attaches with a role.
func (e *env) create(t *testing.T, c *client.Client, role string, opts client.CreateOptions) *client.Session {
	t.Helper()
	opts.Name, opts.WorkspacePath = "s", e.ws
	sess, err := c.SessionCreateWith(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.SessionAttach(context.Background(), sess.ID, role); err != nil {
		t.Fatal(err)
	}
	return sess
}

func lastModel(e *env) string {
	reqs := e.d.Fake().Requests()
	return reqs[len(reqs)-1].Model
}

// profiles.save and profiles.delete need the approver role; content is
// validated; the file is private; list and get describe the profiles.
func TestL3ProfilesSaveListGetDelete(t *testing.T) {
	e := start(t, nil)
	ctx := context.Background()
	owner := e.d.Client(t, client.Options{ClientID: "owner"})
	caps, err := owner.Capabilities(ctx)
	if err != nil || !has(caps.Features, "profiles") {
		t.Fatalf("capabilities: %v %v", err, caps)
	}
	sid := e.session(t, owner, "approver")
	obs, ctl, stranger := e.d.Client(t), e.d.Client(t), e.d.Client(t)
	adm := e.d.Client(t, client.Options{ClientID: "boss"})
	for c, role := range map[*client.Client]string{obs: "observer", ctl: "controller", adm: "admin"} {
		if _, err := c.SessionAttach(ctx, sid, role); err != nil {
			t.Fatal(err)
		}
	}
	content := map[string]any{"description": "Careful work", "model": "work-model", "env": map[string]string{"TOKEN": "secret"},
		"permissions": map[string]any{"deny": []string{"Bash(rm:*)"}}}
	for name, c := range map[string]*client.Client{"observer": obs, "controller": ctl} {
		if _, err := c.ProfilesSave(ctx, sid, "work", "user", content); rpcCode(err) != -32004 {
			t.Fatalf("%s saves a profile: %v", name, err)
		}
		if err := c.ProfilesDelete(ctx, sid, "work", "user"); rpcCode(err) != -32004 {
			t.Fatalf("%s deletes a profile: %v", name, err)
		}
	}
	if _, err := stranger.ProfilesSave(ctx, sid, "work", "user", content); rpcCode(err) != -32000 {
		t.Fatalf("unattached client saves a profile: %v", err)
	}
	if err := owner.Do(ctx, "profiles.save", map[string]any{"name": "work", "scope": "user", "content": content}, nil); rpcCode(err) != -32602 {
		t.Fatalf("save without a session: %v", err)
	}
	refusals := []struct {
		name, scope string
		content     any
		code        int
	}{
		{"Work", "user", content, -32602},
		{"../x", "user", content, -32602},
		{"work", "local", content, -32602},
		{"work", "managed", content, -32602},
		{"work", "user", []string{"x"}, -32602},
		{"work", "user", map[string]any{"model": 5}, -32602},
		{"work", "user", map[string]any{"permissions": map[string]any{"allow": []string{"Bash("}}}, -32602},
		{"work", "user", map[string]any{"permissions": map[string]any{"defaultMode": "bypassPermissions"}}, -32004}, // approver, no allow_bypass
		{"work", "project", content, -32006}, // untrusted workspace
	}
	for _, r := range refusals {
		if _, err := owner.ProfilesSave(ctx, sid, r.name, r.scope, r.content); rpcCode(err) != r.code {
			t.Errorf("save %s/%s %v: got %v, want code %d", r.scope, r.name, r.content, err, r.code)
		}
	}
	if entries, _ := os.ReadDir(filepath.Dir(e.userProfile("x"))); len(entries) != 0 {
		t.Fatalf("refused saves wrote files: %v", entries)
	}

	res, err := owner.ProfilesSave(ctx, sid, "work", "user", content)
	if err != nil || !res.Created || res.Profile.Path != e.userProfile("work") || res.Profile.Scope != "user" || !res.Profile.Valid || res.Profile.Description != "Careful work" {
		t.Fatalf("save: %+v %v", res, err)
	}
	if fi, err := os.Stat(e.userProfile("work")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("profile file mode: %v %v", fi, err)
	}
	if res, err = owner.ProfilesSave(ctx, sid, "work", "user", content); err != nil || res.Created {
		t.Fatalf("second save: %+v %v", res, err)
	}
	// An admin may save a bypass profile in the user scope, never in the
	// project scope.
	if _, err := owner.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
		t.Fatal(err)
	}
	bypass := map[string]any{"permissions": map[string]any{"defaultMode": "bypassPermissions"}}
	if _, err := adm.ProfilesSave(ctx, sid, "yolo", "user", bypass); err != nil {
		t.Fatalf("admin saves a bypass user profile: %v", err)
	}
	waitFor(t, "trust to reach the settings", func() bool {
		_, err := adm.ProfilesSave(ctx, sid, "yolo", "project", bypass)
		return rpcCode(err) == -32602
	})
	if _, err := owner.ProfilesSave(ctx, sid, "team", "project", map[string]any{"model": "team-model"}); err != nil {
		t.Fatalf("project save in a trusted workspace: %v", err)
	}
	put(t, e.projectProfile("work"), `{"model": "project-work"}`)
	put(t, e.userProfile("broken"), `{"model": 5}`)

	list, err := obs.ProfilesList(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range list.Profiles {
		s := p.Scope + "/" + p.Name
		if p.Shadowed {
			s += "/shadowed"
		}
		if !p.Valid {
			s += "/invalid"
			if !strings.Contains(p.Error, "model") {
				t.Errorf("error of %s: %q", p.Name, p.Error)
			}
		}
		got = append(got, s)
	}
	if strings.Join(got, " ") != "project/team project/work user/broken/invalid user/work/shadowed user/yolo" ||
		list.UserDir != filepath.Dir(e.userProfile("x")) || list.ProjectDir != filepath.Dir(e.projectProfile("x")) || !list.Trusted || list.Active != "" {
		t.Fatalf("list: %v %+v", got, list)
	}

	// profiles.get: the content and the settings that would result. An
	// observer connection does not see env values.
	d, err := owner.ProfilesGet(ctx, sid, "work", "user")
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(d.Content, &body); err != nil || body["model"] != "work-model" || d.Profile.Scope != "user" || d.Active {
		t.Fatalf("get: %+v %v", d, err)
	}
	if e := d.Effective.Entry("model"); e == nil || string(e.Value) != `"project-work"` || e.Scope != "profile" || d.Effective.Profile != "work" {
		t.Fatalf("effective settings resolve the name as a session does: %+v", e)
	}
	if d, err = owner.ProfilesGet(ctx, sid, "work", ""); err != nil || d.Profile.Scope != "project" {
		t.Fatalf("get without a scope: %+v %v", d, err)
	}
	if _, err := owner.ProfilesGet(ctx, sid, "nope", ""); !client.IsNotFound(err) {
		t.Fatalf("get of a missing profile: %v", err)
	}
	if _, err := owner.ProfilesGet(ctx, sid, "No", ""); rpcCode(err) != -32602 {
		t.Fatalf("get with a bad name: %v", err)
	}

	for name, c := range map[string]*client.Client{"observer": obs, "controller": ctl} {
		if err := c.ProfilesDelete(ctx, sid, "work", "user"); rpcCode(err) != -32004 {
			t.Fatalf("%s deletes a profile: %v", name, err)
		}
	}
	if err := owner.ProfilesDelete(ctx, sid, "work", "user"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(e.userProfile("work")); !os.IsNotExist(err) {
		t.Fatal("the profile file is still there")
	}
	if err := owner.ProfilesDelete(ctx, sid, "work", "user"); !client.IsNotFound(err) {
		t.Fatalf("second delete: %v", err)
	}
}

// A session's profile decides its permissions and model; switching it
// needs the approver role, applies at once, is announced, follows edits
// of the file and survives a daemon restart.
func TestL3ProfileSwitchHotReloadAndRestart(t *testing.T) {
	e := start(t, nil)
	ctx := context.Background()
	put(t, e.user, `{"model": "user-model"}`)
	put(t, e.userProfile("strict"), `{"description": "No echo", "model": "strict-model", "permissions": {"deny": ["Bash(echo:*)"]}}`)
	put(t, e.userProfile("loose"), `{"model": "loose-model", "permissions": {"allow": ["Bash(echo:*)", "Bash(printenv:*)"]}, "env": {"SXH_PROFILE_PROBE": "loose"}}`)
	c := e.d.Client(t)
	if _, err := c.SessionCreateWith(ctx, client.CreateOptions{Name: "s", WorkspacePath: e.ws, Profile: "nope"}); !client.IsNotFound(err) {
		t.Fatalf("create with a missing profile: %v", err)
	}
	if _, err := c.SessionCreateWith(ctx, client.CreateOptions{Name: "s", WorkspacePath: e.ws, Profile: "Bad"}); rpcCode(err) != -32602 {
		t.Fatalf("create with a bad profile name: %v", err)
	}
	sess := e.create(t, c, "approver", client.CreateOptions{Profile: "strict"})
	sid := sess.ID
	if sess.Config["profile"] != "strict" {
		t.Fatalf("session config: %v", sess.Config)
	}
	ch := watch(t, c, sid)

	e.d.Fake().SetSteps(shell("c1", "echo one"), say("done"))
	e.run(t, c, sid, "go", "COMPLETED")
	if r := toolResult(t, e.d.Fake(), "c1"); !r.IsError || r.Content != "Permission to use Bash with command echo one has been denied." {
		t.Fatalf("the strict profile did not deny: %+v", r)
	}
	if got := lastModel(e); got != "strict-model" {
		t.Fatalf("model = %q, want the profile's", got)
	}
	view, err := c.SettingsGet(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	if view.Profile != "strict" || strings.Join(view.Precedence, ">") != "managed>flag>profile>local>project>user>system>global" {
		t.Fatalf("settings.get: profile %q precedence %v", view.Profile, view.Precedence)
	}
	var layer *client.SettingsScopeFile
	for i := range view.Scopes {
		if view.Scopes[i].Scope == "profile" {
			layer = &view.Scopes[i]
		}
	}
	if layer == nil || layer.Profile != "strict" || layer.ProfileScope != "user" || layer.Path != e.userProfile("strict") || !layer.Loaded || layer.Writable {
		t.Fatalf("profile layer: %+v in %+v", layer, view.Scopes)
	}
	if m := view.Entry("model"); string(m.Value) != `"strict-model"` || m.Scope != "profile" || string(m.ByScope["user"]) != `"user-model"` {
		t.Fatalf("model entry: %+v", m)
	}

	// Switching: not for a controller; not to a profile that is missing
	// or broken.
	ctl := e.d.Client(t)
	if _, err := ctl.SessionAttach(ctx, sid, "controller"); err != nil {
		t.Fatal(err)
	}
	if _, err := ctl.SessionConfigure(ctx, sid, client.ConfigureOptions{Profile: client.String("loose")}); rpcCode(err) != -32004 {
		t.Fatalf("controller switches the profile: %v", err)
	}
	if _, err := ctl.SessionConfigure(ctx, sid, client.ConfigureOptions{Profile: client.String("")}); rpcCode(err) != -32004 {
		t.Fatalf("controller clears the profile: %v", err)
	}
	if err := ctl.Do(ctx, "session.configure", map[string]any{"session_id": sid, "settings": map[string]any{"model": "x"}}, nil); rpcCode(err) != -32004 {
		t.Fatalf("controller sets session settings: %v", err)
	}
	if _, err := c.SessionConfigure(ctx, sid, client.ConfigureOptions{Profile: client.String("nope")}); err == nil {
		t.Fatal("switched to a missing profile")
	}
	put(t, e.userProfile("broken"), `{"model": 5}`)
	if _, err := c.SessionConfigure(ctx, sid, client.ConfigureOptions{Profile: client.String("broken")}); rpcCode(err) != -32602 {
		t.Fatalf("switch to a broken profile: %v", err)
	}
	// A hand-written bypass profile is not a way around the bypass guard.
	put(t, e.userProfile("yolo"), `{"permissions": {"defaultMode": "bypassPermissions"}}`)
	if _, err := c.SessionConfigure(ctx, sid, client.ConfigureOptions{Profile: client.String("yolo")}); rpcCode(err) != -32004 {
		t.Fatalf("approver without bypass rights selects a bypass profile: %v", err)
	}
	after, err := c.SessionConfigure(ctx, sid, client.ConfigureOptions{Profile: client.String("loose")})
	if err != nil || after.Config["profile"] != "loose" {
		t.Fatalf("switch: %+v %v", after, err)
	}
	p := ch.wait(t, "profile switch", func(p client.SettingsChangedPayload) bool { return p.Reason == "profile" })
	if p.Profile != "loose" || !has(p.Scopes, "profile") || !has(p.Files, e.userProfile("loose")) || p.SessionID != sid {
		t.Fatalf("settings.changed: %+v", p)
	}
	page, err := c.EventsReplay(ctx, sid, 0, 500, "session.config_changed")
	if err != nil {
		t.Fatal(err)
	}
	announced := false
	for _, ev := range page.Events {
		if ev.Type == "session.config_changed" && strings.Contains(string(ev.Payload), `"profile":"loose"`) {
			announced = true
		}
	}
	if !announced {
		t.Fatal("no session.config_changed with the profile")
	}
	e.d.Fake().SetSteps(shell("c2", "echo two"), shell("c3", "printenv SXH_PROFILE_PROBE"), say("done"))
	e.run(t, c, sid, "again", "COMPLETED")
	if r := toolResult(t, e.d.Fake(), "c2"); r.IsError || !strings.Contains(r.Content, "two") {
		t.Fatalf("the loose profile did not allow: %+v", r)
	}
	if r := toolResult(t, e.d.Fake(), "c3"); r.IsError || !strings.Contains(r.Content, "loose") {
		t.Fatalf("the profile's env is missing: %+v", r)
	}
	if n := len(approvals(t, c, sid)); n != 0 {
		t.Fatalf("the loose profile still asked: %d approvals", n)
	}
	if got := lastModel(e); got != "loose-model" {
		t.Fatalf("model = %q after the switch", got)
	}

	// Hot reload of the active profile's file. Sessions on another
	// profile hear nothing.
	other := e.create(t, c, "approver", client.CreateOptions{Profile: "strict"})
	och := watch(t, c, other.ID)
	put(t, e.userProfile("loose"), `{"model": "loose-2", "permissions": {"ask": ["Bash(echo:*)"]}}`)
	p = ch.wait(t, "profile file edit", func(p client.SettingsChangedPayload) bool { return p.Reason == "file" && has(p.Scopes, "profile") })
	if !has(p.Keys, "model") || !has(p.Keys, "permissions.ask") || p.Profile != "loose" || !has(p.Files, e.userProfile("loose")) {
		t.Fatalf("settings.changed for the file: %+v", p)
	}
	if _, found := och.find(func(p client.SettingsChangedPayload) bool { return p.Reason == "file" }); found {
		t.Fatal("a session on another profile was told about the edit")
	}
	e.d.Fake().SetSteps(say("ok"))
	e.run(t, c, sid, "third", "COMPLETED")
	if got := lastModel(e); got != "loose-2" {
		t.Fatalf("model = %q after the edit", got)
	}

	// Restart: the selection is part of the session.
	e.d.Restart(t)
	c = e.d.Client(t)
	if _, err := c.SessionAttach(ctx, sid, "approver"); err != nil {
		t.Fatal(err)
	}
	got, err := c.SessionGet(ctx, sid)
	if err != nil || got.Config["profile"] != "loose" {
		t.Fatalf("after restart: %+v %v", got, err)
	}
	if view, err = c.SettingsGet(ctx, sid); err != nil || view.Profile != "loose" || string(view.Entry("model").Value) != `"loose-2"` {
		t.Fatalf("settings after restart: %v %+v", err, view)
	}
	list, err := c.ProfilesList(ctx, sid)
	if err != nil || list.Active != "loose" {
		t.Fatalf("profiles.list after restart: %+v %v", list, err)
	}
	// No profile again: back to the user settings.
	if _, err := c.SessionConfigure(ctx, sid, client.ConfigureOptions{Profile: client.String("")}); err != nil {
		t.Fatal(err)
	}
	if view, _ = c.SettingsGet(ctx, sid); view.Profile != "" || string(view.Entry("model").Value) != `"user-model"` {
		t.Fatalf("settings without a profile: %+v", view.Entry("model"))
	}
}

// Session settings ("--settings") rank above the profile and below the
// managed policy; defaultProfile applies when the client names none;
// project profiles need trust and never bring bypassPermissions.
func TestL3InlineSettingsDefaultProfileAndProjectProfiles(t *testing.T) {
	e := start(t, func(c *config.Config) { c.Permissions.AllowBypass = true })
	ctx := context.Background()
	put(t, e.user, `{"defaultProfile": "base", "model": "user-model"}`)
	put(t, e.userProfile("base"), `{"model": "base-model", "outputStyle": "base-style", "env": {"A": "base", "B": "base"}}`)
	put(t, e.projectProfile("team"), `{"model": "team-model", "permissions": {"defaultMode": "bypassPermissions", "deny": ["Bash(echo:*)"]}}`)
	put(t, e.userProfile("yolo"), `{"permissions": {"defaultMode": "bypassPermissions"}}`)
	c := e.d.Client(t)

	// defaultProfile.
	def := e.create(t, c, "admin", client.CreateOptions{})
	if def.Config["profile"] != "base" {
		t.Fatalf("defaultProfile did not apply: %v", def.Config)
	}
	list, err := c.ProfilesList(ctx, def.ID)
	if err != nil || list.Default != "base" || list.Active != "base" {
		t.Fatalf("profiles.list: %+v %v", list, err)
	}

	// Inline settings above the profile, the managed policy above both.
	inline := map[string]any{"model": "flag-model", "env": map[string]string{"A": "flag"}, "permissions": map[string]any{"allow": []string{"Bash(printenv:*)"}}}
	// A malformed rule is dropped with a warning, as in Claude Code's
	// --settings; a schema error refuses the settings.
	for _, bad := range []any{"a string", []int{1}, map[string]any{"model": 5}, map[string]any{"permissions": map[string]any{"defaultMode": "yolo"}}} {
		if _, err := c.SessionCreateWith(ctx, client.CreateOptions{Name: "s", WorkspacePath: e.ws, Settings: bad}); rpcCode(err) != -32602 {
			t.Errorf("create with settings %v: %v", bad, err)
		}
	}
	sess := e.create(t, c, "admin", client.CreateOptions{Profile: "base", Settings: inline})
	sid := sess.ID
	view, err := c.SettingsGet(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	if m := view.Entry("model"); string(m.Value) != `"flag-model"` || m.Scope != "flag" || string(m.ByScope["profile"]) != `"base-model"` || string(m.ByScope["user"]) != `"user-model"` {
		t.Fatalf("model: %+v", m)
	}
	if s := view.Entry("outputStyle"); string(s.Value) != `"base-style"` || s.Scope != "profile" {
		t.Fatalf("outputStyle: %+v", s)
	}
	origin := map[string]string{}
	for _, it := range view.Entry("env").Items {
		origin[it.Name] = it.Value + "/" + it.Scope
	}
	if origin["A"] != "flag/flag" || origin["B"] != "base/profile" {
		t.Fatalf("env: %v", origin)
	}
	e.d.Fake().SetSteps(shell("c1", "printenv A B"), say("done"))
	e.run(t, c, sid, "go", "COMPLETED")
	if r := toolResult(t, e.d.Fake(), "c1"); r.IsError || !strings.Contains(r.Content, "flag") || !strings.Contains(r.Content, "base") {
		t.Fatalf("flag scope env or allow rule: %+v", r)
	}
	if got := lastModel(e); got != "flag-model" {
		t.Fatalf("model = %q, want the session settings'", got)
	}
	put(t, e.managed, `{"model": "managed-model"}`)
	waitFor(t, "the managed policy to outrank the flag scope", func() bool {
		v, err := c.SettingsGet(ctx, sid)
		return err == nil && string(v.Entry("model").Value) == `"managed-model"`
	})
	// Replacing and clearing the session settings.
	if err := c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "settings": map[string]any{"outputStyle": "flag-style"}}, nil); err != nil {
		t.Fatal(err)
	}
	if view, _ = c.SettingsGet(ctx, sid); string(view.Entry("outputStyle").Value) != `"flag-style"` || view.Entry("outputStyle").Scope != "flag" {
		t.Fatalf("replaced session settings: %+v", view.Entry("outputStyle"))
	}
	if err := c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "settings": ""}, nil); err != nil {
		t.Fatal(err)
	}
	if view, _ = c.SettingsGet(ctx, sid); view.Entry("outputStyle").Scope != "profile" {
		t.Fatalf("cleared session settings: %+v", view.Entry("outputStyle"))
	}

	// Project profiles: not in an untrusted workspace.
	if _, err := c.SessionCreateWith(ctx, client.CreateOptions{Name: "s", WorkspacePath: e.ws, Profile: "team"}); rpcCode(err) != -32006 {
		t.Fatalf("create with a project profile, untrusted: %v", err)
	}
	if _, err := c.SessionConfigure(ctx, sid, client.ConfigureOptions{Profile: client.String("team")}); !client.IsUntrustedWorkspace(err) {
		t.Fatalf("switch to a project profile, untrusted: %v", err)
	}
	list, _ = c.ProfilesList(ctx, sid)
	for _, p := range list.Profiles {
		if p.Scope == "project" && p.Skipped == "" {
			t.Fatalf("untrusted project profile not marked: %+v", p)
		}
	}
	if _, err := c.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the project profile to become usable", func() bool {
		_, err := c.SessionConfigure(ctx, sid, client.ConfigureOptions{Profile: client.String("team")})
		return err == nil
	})
	// Its rules apply; its bypassPermissions default does not.
	rules, err := c.PermissionRules(ctx, sid)
	if err != nil || rules.Mode != client.ModeDefault {
		t.Fatalf("a project profile changed the mode: %+v %v", rules, err)
	}
	found := false
	for _, r := range rules.Rules {
		if r.Source == "settings" && r.Scope == "profile" && r.Effect == "deny" && r.File == e.projectProfile("team") {
			found = true
		}
	}
	if !found {
		t.Fatalf("the project profile's deny rule is not listed: %+v", rules.Rules)
	}
	view, _ = c.SettingsGet(ctx, sid)
	warned := false
	for _, d := range view.Diagnostics {
		if d.Scope == "profile" && d.Severity == "warning" && strings.Contains(d.Message, "bypassPermissions") {
			warned = true
		}
	}
	if !warned {
		t.Fatalf("no warning about the ignored bypass default: %+v", view.Diagnostics)
	}
	// A user profile may bring it.
	if _, err := c.SessionConfigure(ctx, sid, client.ConfigureOptions{Profile: client.String("yolo")}); err != nil {
		t.Fatal(err)
	}
	if rules, _ = c.PermissionRules(ctx, sid); rules.Mode != client.ModeBypassPermissions || rules.ModeSource != "settings" {
		t.Fatalf("user profile bypass: %+v", rules)
	}
	// Trust withdrawn: a session on a project profile loses it.
	if _, err := c.SessionConfigure(ctx, sid, client.ConfigureOptions{Profile: client.String("team")}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.WorkspaceTrustSet(ctx, e.ws, false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the project profile to stop applying", func() bool {
		v, err := c.SettingsGet(ctx, sid)
		if err != nil || len(v.Entry("permissions.deny").Items) != 0 {
			return false
		}
		for _, d := range v.Diagnostics {
			if d.Scope == "profile" && d.Severity == "error" {
				return true
			}
		}
		return false
	})
	_ = settings.ScopeProfile
}

// Creating a session with a flag scope needs the approver role on the
// connection; subagent and fork sessions inherit their parent's profile
// and session settings.
func TestL3FlagScopeTransportRoleAndInheritance(t *testing.T) {
	e := start(t, func(c *config.Config) {
		c.Auth.Tokens = map[string]string{"tok-ctl": "controller", "tok-apr": "approver"}
	})
	ctx := context.Background()
	put(t, e.userProfile("strict"), `{"model": "strict-model", "permissions": {"deny": ["Bash(echo:*)"]}}`)
	auth := func(token string) *client.Client {
		t.Helper()
		c := e.d.Client(t)
		var out map[string]any
		if err := c.Do(ctx, "runtime.auth", map[string]any{"token": token}, &out); err != nil {
			t.Fatal(err)
		}
		return c
	}
	ctl, apr := auth("tok-ctl"), auth("tok-apr")
	if _, err := ctl.SessionCreateWith(ctx, client.CreateOptions{Name: "s", WorkspacePath: e.ws, Profile: "strict"}); rpcCode(err) != -32004 {
		t.Fatalf("controller connection creates a session with a profile: %v", err)
	}
	if _, err := ctl.SessionCreateWith(ctx, client.CreateOptions{Name: "s", WorkspacePath: e.ws, Settings: map[string]any{"model": "m"}}); rpcCode(err) != -32004 {
		t.Fatalf("controller connection creates a session with settings: %v", err)
	}
	if _, err := ctl.SessionCreateWith(ctx, client.CreateOptions{Name: "s", WorkspacePath: e.ws}); err != nil {
		t.Fatalf("controller connection creates a plain session: %v", err)
	}
	parent, err := apr.SessionCreateWith(ctx, client.CreateOptions{Name: "s", WorkspacePath: e.ws, Profile: "strict",
		Settings: map[string]any{"outputStyle": "flag-style"}})
	if err != nil {
		t.Fatal(err)
	}
	child, err := e.d.App.SessionCreateWith(ctx, application.CreateOptions{
		Name: "child", WorkspacePath: e.ws, Lineage: session.Lineage{Kind: session.KindSubagent, ParentSessionID: parent.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	view, err := apr.SettingsGet(ctx, child.ID)
	if err != nil {
		t.Fatal(err)
	}
	if view.Profile != "strict" || string(view.Entry("model").Value) != `"strict-model"` || string(view.Entry("outputStyle").Value) != `"flag-style"` ||
		len(view.Entry("permissions.deny").Items) != 1 {
		t.Fatalf("child settings: profile %q model %s", view.Profile, view.Entry("model").Value)
	}
}

// env values of session settings and profiles are for approvers: every
// other reader gets the variable names and their source, never the
// values, from session.get, events, settings.get and profiles.get.
func TestL3EnvValuesAreHiddenBelowApprover(t *testing.T) {
	e := start(t, nil)
	ctx := context.Background()
	put(t, e.user, `{"env": {"USER_TOKEN": "s3cret-user"}}`)
	put(t, e.userProfile("work"), `{"model": "m", "env": {"PROFILE_TOKEN": "s3cret-profile"}}`)
	owner := e.d.Client(t)
	sess := e.create(t, owner, "approver", client.CreateOptions{Profile: "work",
		Settings: map[string]any{"model": "flag-model", "env": map[string]string{"FLAG_TOKEN": "s3cret-flag"}}})
	sid := sess.ID
	obs, ctl, stranger := e.d.Client(t), e.d.Client(t), e.d.Client(t)
	for c, role := range map[*client.Client]string{obs: "observer", ctl: "controller"} {
		if _, err := c.SessionAttach(ctx, sid, role); err != nil {
			t.Fatal(err)
		}
	}
	secrets := []string{"s3cret-user", "s3cret-profile", "s3cret-flag", "s3cret-new"}
	leaks := func(v any) string {
		raw, _ := json.Marshal(v)
		for _, s := range secrets {
			if strings.Contains(string(raw), s) {
				return s + " in " + string(raw)
			}
		}
		return ""
	}
	low := map[string]*client.Client{"observer": obs, "controller": ctl, "unattached": stranger}

	// The session record (readable by observers): names only, for
	// everyone, the creator included.
	if l := leaks(sess); l != "" || !strings.Contains(sess.Config["settings"], `"FLAG_TOKEN":"<redacted>"`) || !strings.Contains(sess.Config["settings"], "flag-model") {
		t.Fatalf("session.create result: %q %s", sess.Config["settings"], l)
	}
	for name, c := range map[string]*client.Client{"observer": obs, "controller": ctl, "approver": owner, "unattached": stranger} {
		got, err := c.SessionGet(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		if l := leaks(got); l != "" || !strings.Contains(got.Config["settings"], "FLAG_TOKEN") {
			t.Errorf("session.get for %s: %q %s", name, got.Config["settings"], l)
		}
	}

	// settings.get: keys and source layers for everyone, values for the
	// approver only.
	for name, c := range low {
		view, err := c.SettingsGet(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		env := view.Entry("env")
		origin := map[string]string{}
		for _, it := range env.Items {
			origin[it.Name] = it.Value + "/" + it.Scope
		}
		if l := leaks(view); l != "" || !env.Redacted || origin["FLAG_TOKEN"] != "<redacted>/flag" ||
			origin["PROFILE_TOKEN"] != "<redacted>/profile" || origin["USER_TOKEN"] != "<redacted>/user" {
			t.Errorf("settings.get for %s: %v %s", name, origin, l)
		}
		if view.Entry("model").Redacted || string(view.Entry("model").Value) != `"flag-model"` {
			t.Errorf("settings.get for %s hides more than env: %+v", name, view.Entry("model"))
		}
	}
	view, err := owner.SettingsGet(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	for _, it := range view.Entry("env").Items {
		seen[it.Name] = it.Value
	}
	if view.Entry("env").Redacted || seen["FLAG_TOKEN"] != "s3cret-flag" || seen["PROFILE_TOKEN"] != "s3cret-profile" || seen["USER_TOKEN"] != "s3cret-user" {
		t.Fatalf("settings.get for the approver: %v", seen)
	}

	// profiles.get: content, text and effective settings.
	for name, c := range low {
		d, err := c.ProfilesGet(ctx, sid, "work", "")
		if err != nil {
			t.Fatal(err)
		}
		var body struct {
			Env map[string]string `json:"env"`
		}
		_ = json.Unmarshal(d.Content, &body)
		if l := leaks(d); l != "" || !d.Redacted || body.Env["PROFILE_TOKEN"] != "<redacted>" || !strings.Contains(d.Text, `"PROFILE_TOKEN":"<redacted>"`) {
			t.Errorf("profiles.get for %s: %s %s", name, d.Content, l)
		}
	}
	d, err := owner.ProfilesGet(ctx, sid, "work", "")
	if err != nil || d.Redacted || !strings.Contains(string(d.Content), "s3cret-profile") || !strings.Contains(d.Text, "s3cret-profile") {
		t.Fatalf("profiles.get for the approver: %+v %v", d, err)
	}
	// A profile that is not valid JSON gives such readers no text at all.
	put(t, e.userProfile("broken"), `{"env": {"X": "s3cret-new"} oops`)
	if d, err = obs.ProfilesGet(ctx, sid, "broken", ""); err != nil || leaks(d) != "" || d.Text != "" || !d.Redacted {
		t.Fatalf("profiles.get of a broken profile for an observer: %+v %v", d, err)
	}

	// session.configure {settings}: the answer and the durable event.
	if err := owner.Do(ctx, "session.configure", map[string]any{"session_id": sid,
		"settings": map[string]any{"outputStyle": "x", "env": map[string]string{"NEW_TOKEN": "s3cret-new"}}}, &sess); err != nil {
		t.Fatal(err)
	}
	if l := leaks(sess); l != "" {
		t.Fatalf("session.configure result: %s", l)
	}
	page, err := obs.EventsReplay(ctx, sid, 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	named := false
	for _, ev := range page.Events {
		if l := leaks(ev); l != "" {
			t.Errorf("event %s: %s", ev.Type, l)
		}
		if ev.Type == "session.config_changed" && strings.Contains(string(ev.Payload), "NEW_TOKEN") {
			named = true
		}
	}
	if !named {
		t.Fatal("session.config_changed does not name the changed variable")
	}
	// The value is in effect all the same.
	if view, _ = owner.SettingsGet(ctx, sid); string(view.Entry("outputStyle").Value) != `"x"` {
		t.Fatalf("session settings after the change: %+v", view.Entry("outputStyle"))
	}
	for _, it := range view.Entry("env").Items {
		if it.Name == "NEW_TOKEN" && it.Value != "s3cret-new" {
			t.Fatalf("the stored value was redacted, not only the view: %+v", it)
		}
	}
}

// The launch environment (session.create {env}, session.env.set) follows
// the same rule: names for every reader of the session, values for
// approvers through shell.status only.
func TestL3LaunchEnvValuesAreHiddenBelowApprover(t *testing.T) {
	e := start(t, func(c *config.Config) { c.Tools.ShellEnvAllow = []string{"MY_TOKEN", "OTHER_TOKEN"} })
	ctx := context.Background()
	put(t, e.user, `{"permissions": {"allow": ["Bash(printenv:*)"]}}`)
	owner := e.d.Client(t)
	created, err := owner.SessionCreateWithEnv(ctx, "s", e.ws, "", map[string]string{"MY_TOKEN": "s3cret-launch"})
	if err != nil {
		t.Fatal(err)
	}
	sid := created["id"].(string)
	leaks := func(v any) bool {
		raw, _ := json.Marshal(v)
		return strings.Contains(string(raw), "s3cret-")
	}
	if cfg := created["config"].(map[string]any)["shell.env"]; leaks(created) || cfg != `{"MY_TOKEN":"<redacted>"}` {
		t.Fatalf("session.create result: %v", created["config"])
	}
	obs, ctl, stranger := e.d.Client(t), e.d.Client(t), e.d.Client(t)
	for c, role := range map[*client.Client]string{owner: "approver", obs: "observer", ctl: "controller"} {
		if _, err := c.SessionAttach(ctx, sid, role); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := owner.SessionEnvSet(ctx, sid, map[string]string{"MY_TOKEN": "s3cret-launch", "OTHER_TOKEN": "s3cret-two"}); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]*client.Client{"observer": obs, "controller": ctl, "approver": owner, "unattached": stranger} {
		got, err := c.SessionGet(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		if leaks(got) || got.Config["shell.env"] != `{"MY_TOKEN":"<redacted>","OTHER_TOKEN":"<redacted>"}` {
			t.Errorf("session.get for %s: %q", name, got.Config["shell.env"])
		}
		list, err := c.SessionList(ctx, client.SessionListOptions{})
		if err != nil || leaks(list) {
			t.Errorf("session.list for %s: %v %v", name, err, list)
		}
		st, err := c.ShellStatus(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		if name == "approver" {
			if st.Env["MY_TOKEN"] != "s3cret-launch" || st.Env["OTHER_TOKEN"] != "s3cret-two" {
				t.Errorf("shell.status for the approver: %v", st.Env)
			}
		} else if leaks(st) || st.Env["MY_TOKEN"] != "<redacted>" || st.Env["OTHER_TOKEN"] != "<redacted>" {
			t.Errorf("shell.status for %s: %v", name, st.Env)
		}
	}
	page, err := obs.EventsReplay(ctx, sid, 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	named := false
	for _, ev := range page.Events {
		if leaks(ev) {
			t.Errorf("event %s carries a value: %s", ev.Type, ev.Payload)
		}
		if ev.Type == "shell.env_changed" && strings.Contains(string(ev.Payload), "OTHER_TOKEN") {
			named = true
		}
	}
	if !named {
		t.Fatal("shell.env_changed does not name the variables")
	}
	// The real values still reach commands.
	e.d.Fake().SetSteps(shell("c1", "printenv MY_TOKEN"), say("done"))
	e.run(t, owner, sid, "go", "COMPLETED")
	if r := toolResult(t, e.d.Fake(), "c1"); r.IsError || !strings.Contains(r.Content, "s3cret-launch") {
		t.Fatalf("the launch environment no longer reaches the shell: %+v", r)
	}
}

// session.configure {setting_sources} (--setting-sources, CFG-15): the
// approver role, the canonical form, which files load and whose rules
// apply, settings.get sources, the event, and restart.
func TestL3SettingSources(t *testing.T) {
	e := start(t, nil)
	ctx := context.Background()
	put(t, e.user, `{"model": "user-model", "permissions": {"deny": ["Bash(echo:*)"]}}`)
	put(t, filepath.Join(e.ws, ".sxh", "settings.json"), `{"outputStyle": "project-style"}`)
	put(t, e.userProfile("work"), `{"effortLevel": "high"}`)
	c := e.d.Client(t)
	if _, err := c.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
		t.Fatal(err)
	}
	sess := e.create(t, c, "approver", client.CreateOptions{Profile: "work"})
	sid := sess.ID
	ch := watch(t, c, sid)
	ctl := e.d.Client(t)
	if _, err := ctl.SessionAttach(ctx, sid, "controller"); err != nil {
		t.Fatal(err)
	}
	if _, err := ctl.SessionConfigure(ctx, sid, client.ConfigureOptions{SettingSources: client.String("project")}); rpcCode(err) != -32004 {
		t.Fatalf("controller limits the setting sources: %v", err)
	}
	for _, bad := range []string{"policy", "project,user", "user,project,local", "user,"} {
		if _, err := c.SessionConfigure(ctx, sid, client.ConfigureOptions{SettingSources: client.String(bad)}); rpcCode(err) != -32602 {
			t.Errorf("setting_sources %q: %v", bad, err)
		}
	}
	loaded := func(v *client.Settings, scope string) bool {
		for _, s := range v.Scopes {
			if s.Scope == scope {
				return s.Loaded
			}
		}
		return false
	}
	view, err := c.SettingsGet(ctx, sid)
	if err != nil || strings.Join(view.Sources, ",") != "user,project,local" || !loaded(view, "user") || !loaded(view, "project") {
		t.Fatalf("default sources: %v %v", view.Sources, err)
	}

	// Only the project file: the user model and deny rule are gone; the
	// profile still loads.
	after, err := c.SessionConfigure(ctx, sid, client.ConfigureOptions{SettingSources: client.String("project")})
	if err != nil || after.Config["setting_sources"] != "project" {
		t.Fatalf("configure: %+v %v", after, err)
	}
	p := ch.wait(t, "sources change", func(p client.SettingsChangedPayload) bool { return p.Reason == "profile" && has(p.Scopes, "user") })
	if !has(p.Scopes, "project") || !has(p.Scopes, "local") {
		t.Fatalf("settings.changed: %+v", p)
	}
	view, _ = c.SettingsGet(ctx, sid)
	if strings.Join(view.Sources, ",") != "project" || loaded(view, "user") || !loaded(view, "project") || !loaded(view, "profile") {
		t.Fatalf("limited view: sources %v scopes %+v", view.Sources, view.Scopes)
	}
	if view.Entry("model").Set || string(view.Entry("outputStyle").Value) != `"project-style"` || string(view.Entry("effortLevel").Value) != `"high"` {
		t.Fatalf("limited values: model %+v outputStyle %s", view.Entry("model"), view.Entry("outputStyle").Value)
	}
	for _, s := range view.Scopes {
		if s.Scope == "user" && s.Skipped != settings.SkippedBySources {
			t.Fatalf("user scope: %+v", s)
		}
	}
	rules, err := c.PermissionRules(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rules.Rules {
		if r.Source == "settings" && r.Scope == "user" {
			t.Fatalf("an excluded user rule applies: %+v", r)
		}
	}

	// "none", then restart: the limit is part of the session.
	if _, err := c.SessionConfigure(ctx, sid, client.ConfigureOptions{SettingSources: client.String("none")}); err != nil {
		t.Fatal(err)
	}
	e.d.Restart(t)
	c = e.d.Client(t)
	if _, err := c.SessionAttach(ctx, sid, "approver"); err != nil {
		t.Fatal(err)
	}
	if view, err = c.SettingsGet(ctx, sid); err != nil || len(view.Sources) != 0 || loaded(view, "project") || !loaded(view, "profile") {
		t.Fatalf("after restart: %v sources %v", err, view.Sources)
	}
	// "" clears the limit.
	if _, err := c.SessionConfigure(ctx, sid, client.ConfigureOptions{SettingSources: client.String("")}); err != nil {
		t.Fatal(err)
	}
	if view, _ = c.SettingsGet(ctx, sid); strings.Join(view.Sources, ",") != "user,project,local" || string(view.Entry("model").Value) != `"user-model"` {
		t.Fatalf("cleared: sources %v model %s", view.Sources, view.Entry("model").Value)
	}
}
