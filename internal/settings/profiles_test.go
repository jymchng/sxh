package settings

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func (f *fixture) userProfile(name string) string {
	return filepath.Join(filepath.Dir(f.user), ProfilesDirName, name+".json")
}

func (f *fixture) projectProfile(name string) string {
	return filepath.Join(f.ws, ProjectDir, ProfilesDirName, name+".json")
}

func TestProfileNames(t *testing.T) {
	for _, ok := range []string{"a", "work", "review-2", "a_b", "0x", strings.Repeat("a", 64)} {
		if !ValidProfileName(ok) {
			t.Errorf("%q should be a valid profile name", ok)
		}
	}
	for _, bad := range []string{"", "Work", "-a", "_a", "a.b", "a/b", "../x", "a b", strings.Repeat("a", 65), "é"} {
		if ValidProfileName(bad) {
			t.Errorf("%q should not be a valid profile name", bad)
		}
	}
	f := newFixture(t)
	if _, _, err := f.store.SaveProfile("../evil", ScopeUser, f.ws, []byte(`{}`)); !errors.Is(err, ErrProfileName) {
		t.Fatalf("save with a bad name: %v", err)
	}
	if _, err := f.store.DeleteProfile("A", ScopeUser, f.ws); !errors.Is(err, ErrProfileName) {
		t.Fatalf("delete with a bad name: %v", err)
	}
	if _, err := f.store.Profile("a.b", "", f.ws, true); !errors.Is(err, ErrProfileName) {
		t.Fatalf("get with a bad name: %v", err)
	}
}

// managed > flag (--settings) > profile > local > project > user > system.
func TestFlagScopePrecedence(t *testing.T) {
	f := newFixture(t, SystemValue{Key: KeyDefaultMode, Value: "default", File: "daemon"})
	write(t, f.user, `{"model": "user", "outputStyle": "user", "effortLevel": "low", "cleanupPeriodDays": 1, "includeCoAuthoredBy": true,
		"permissions": {"allow": ["Bash(u:*)"]}, "env": {"A": "user", "U": "user"}}`)
	write(t, ProjectPath(f.ws), `{"model": "project", "outputStyle": "project", "effortLevel": "medium", "cleanupPeriodDays": 2}`)
	write(t, LocalPath(f.ws), `{"model": "local", "outputStyle": "local", "effortLevel": "high", "env": {"A": "local", "L": "local"}}`)
	write(t, f.userProfile("work"), `{"description": "Work", "model": "profile", "outputStyle": "profile",
		"permissions": {"allow": ["Bash(p:*)"], "deny": ["Bash(rm:*)"], "defaultMode": "acceptEdits"}, "env": {"A": "profile", "P": "profile"}}`)
	inline := `{"model": "flag", "permissions": {"ask": ["Bash(f:*)"]}, "env": {"A": "flag", "F": "flag"}}`
	write(t, f.managed, `{"model": "managed"}`)

	snap := f.store.SnapshotFor(Request{Workspace: f.ws, Trusted: true, Profile: "work", Inline: inline})
	want := map[string][2]string{
		KeyModel: {"managed", "managed"}, KeyOutputStyle: {"profile", "profile"}, KeyEffort: {"high", "local"},
		KeyDefaultMode: {"acceptEdits", "profile"},
	}
	for k, w := range want {
		if v, scope := snap.String(k); v != w[0] || string(scope) != w[1] {
			t.Errorf("%s = %q from %q, want %q from %q", k, v, scope, w[0], w[1])
		}
	}
	if snap.Profile != "work" {
		t.Errorf("snapshot profile = %q", snap.Profile)
	}
	e := snap.Entry(KeyModel)
	by := map[string]any{}
	for sc, v := range e.ByScope {
		by[string(sc)] = v
	}
	if !reflect.DeepEqual(by, map[string]any{"managed": "managed", "flag": "flag", "profile": "profile", "local": "local", "project": "project", "user": "user"}) {
		t.Errorf("model by scope: %v", by)
	}
	// Without the managed file the inline settings win over the profile.
	os.Remove(f.managed)
	f.store.Refresh()
	snap = f.store.SnapshotFor(Request{Workspace: f.ws, Trusted: true, Profile: "work", Inline: inline})
	if v, scope := snap.String(KeyModel); v != "flag" || scope != ScopeFlag {
		t.Errorf("model = %q from %q, want the inline settings", v, scope)
	}
	// env merges per variable; lists are unioned.
	if got := snap.Map(KeyEnv); !reflect.DeepEqual(got, map[string]string{"A": "flag", "F": "flag", "P": "profile", "L": "local", "U": "user"}) {
		t.Errorf("env = %v", got)
	}
	if got := snap.Strings(KeyAllow); !reflect.DeepEqual(got, []string{"Bash(u:*)", "Bash(p:*)"}) {
		t.Errorf("allow = %v", got)
	}
	effects := map[string]string{}
	for _, r := range snap.Rules {
		effects[r.Text] = string(r.Effect) + "/" + r.Scope
	}
	if !reflect.DeepEqual(effects, map[string]string{"Bash(p:*)": "allow/profile", "Bash(u:*)": "allow/user", "Bash(rm:*)": "deny/profile", "Bash(f:*)": "ask/flag"}) {
		t.Errorf("rules: %v", effects)
	}
	// Without a profile or inline settings nothing of them remains.
	if v, scope := f.store.Snapshot(f.ws, true).String(KeyModel); v != "local" || scope != ScopeLocal {
		t.Errorf("plain snapshot model = %q from %q", v, scope)
	}
	// Only the profile.
	if v, scope := f.store.SnapshotFor(Request{Workspace: f.ws, Trusted: true, Profile: "work"}).String(KeyModel); v != "profile" || scope != ScopeProfile {
		t.Errorf("profile-only model = %q from %q", v, scope)
	}
}

func TestProjectProfilesNeedTrustAndShadowUserProfiles(t *testing.T) {
	f := newFixture(t)
	write(t, f.userProfile("work"), `{"model": "user-profile", "description": "mine"}`)
	write(t, f.projectProfile("work"), `{"model": "project-profile", "description": "team"}`)
	write(t, f.projectProfile("team"), `{"model": "team-model"}`)

	if v, _ := f.store.SnapshotFor(Request{Workspace: f.ws, Trusted: true, Profile: "work"}).String(KeyModel); v != "project-profile" {
		t.Errorf("trusted: model = %q, want the project profile", v)
	}
	if v, _ := f.store.SnapshotFor(Request{Workspace: f.ws, Trusted: false, Profile: "work"}).String(KeyModel); v != "user-profile" {
		t.Errorf("untrusted: model = %q, want the user profile", v)
	}
	snap := f.store.SnapshotFor(Request{Workspace: f.ws, Trusted: false, Profile: "team"})
	if v, _ := snap.String(KeyModel); v != "" {
		t.Errorf("untrusted: a project-only profile gave model %q", v)
	}
	if len(snap.Diagnostics) != 1 || snap.Diagnostics[0].Severity != SeverityError || !strings.Contains(snap.Diagnostics[0].Message, "does not exist") {
		t.Errorf("diagnostics: %v", snap.Diagnostics)
	}

	list := f.store.Profiles(f.ws, true)
	var got []string
	for _, p := range list {
		s := p.Name + "/" + string(p.Scope) + "/" + p.Description
		if p.Shadowed {
			s += "/shadowed"
		}
		got = append(got, s)
	}
	if !reflect.DeepEqual(got, []string{"team/project/", "work/project/team", "work/user/mine/shadowed"}) {
		t.Errorf("trusted list: %v", got)
	}
	for _, p := range f.store.Profiles(f.ws, false) {
		if p.Scope == ScopeProject && p.Skipped == "" {
			t.Errorf("untrusted list: project profile %s is not marked skipped", p.Name)
		}
		if p.Scope == ScopeUser && p.Shadowed {
			t.Errorf("untrusted list: user profile is shadowed by a profile that cannot load")
		}
	}
	if p, err := f.store.Profile("work", "", f.ws, false); err != nil || p.Scope != ScopeUser {
		t.Errorf("untrusted resolve: %+v %v", p, err)
	}
	if _, err := f.store.Profile("nope", "", f.ws, true); !errors.Is(err, ErrProfileNotFound) {
		t.Errorf("missing profile: %v", err)
	}
}

func TestBypassOnlyFromUserProfiles(t *testing.T) {
	f := newFixture(t)
	write(t, f.projectProfile("yolo"), `{"permissions": {"defaultMode": "bypassPermissions", "allow": ["Bash(ls:*)"]}}`)
	snap := f.store.SnapshotFor(Request{Workspace: f.ws, Trusted: true, Profile: "yolo"})
	if v, _ := snap.String(KeyDefaultMode); v != "" {
		t.Fatalf("a project profile set the default mode to %q", v)
	}
	if len(snap.Rules) != 1 {
		t.Fatalf("the rest of the project profile must still apply: %v", snap.Rules)
	}
	if len(snap.Diagnostics) != 1 || snap.Diagnostics[0].Severity != SeverityWarning || snap.Diagnostics[0].Scope != ScopeProfile {
		t.Fatalf("diagnostics: %v", snap.Diagnostics)
	}
	if _, _, err := f.store.SaveProfile("yolo2", ScopeProject, f.ws, []byte(`{"permissions": {"defaultMode": "bypassPermissions"}}`)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("saving a project profile with bypass: %v", err)
	}
	write(t, f.userProfile("mine"), `{"permissions": {"defaultMode": "bypassPermissions"}}`)
	if v, scope := f.store.SnapshotFor(Request{Workspace: f.ws, Trusted: true, Profile: "mine"}).String(KeyDefaultMode); v != "bypassPermissions" || scope != ScopeProfile {
		t.Fatalf("user profile: %q from %q", v, scope)
	}
	// The managed policy still switches bypass off.
	write(t, f.managed, `{"permissions": {"disableBypassPermissionsMode": "disable"}}`)
	f.store.Refresh()
	if v, _ := f.store.SnapshotFor(Request{Workspace: f.ws, Trusted: true, Profile: "mine"}).String(KeyDisableBypass); v != "disable" {
		t.Fatalf("disableBypassPermissionsMode = %q", v)
	}
	// defaultProfile is a user (or managed) setting only.
	write(t, f.userProfile("p"), `{"defaultProfile": "mine"}`)
	write(t, ProjectPath(f.ws), `{"defaultProfile": "mine"}`)
	f.store.Refresh()
	if v, _ := f.store.SnapshotFor(Request{Workspace: f.ws, Trusted: true, Profile: "p"}).String(KeyDefaultProf); v != "" {
		t.Fatalf("defaultProfile from a profile or the project scope: %q", v)
	}
	write(t, f.user, `{"defaultProfile": "mine"}`)
	f.store.Refresh()
	if v, _ := f.store.Snapshot(f.ws, true).String(KeyDefaultProf); v != "mine" {
		t.Fatalf("defaultProfile from the user scope: %q", v)
	}
}

func TestProfileSaveDeleteAndReload(t *testing.T) {
	f := newFixture(t)
	path, created, err := f.store.SaveProfile("work", ScopeUser, f.ws, []byte(`{"description":"Work","model":"m1","futureKey":{"x":1}}`))
	if err != nil || !created || path != f.userProfile("work") {
		t.Fatalf("save: %q %v %v", path, created, err)
	}
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode: %v %v", fi, err)
	}
	if m := readJSON(t, path); m["model"] != "m1" || m["futureKey"] == nil || m["description"] != "Work" {
		t.Fatalf("content: %v", m)
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
		t.Fatalf("temporary files left behind: %v", entries)
	}
	for _, bad := range []string{`[]`, `{"model": 5}`, `{"permissions": {"allow": ["Bash("]}}`, `not json`, ``, `{"description": 3}`} {
		if _, _, err := f.store.SaveProfile("bad", ScopeUser, f.ws, []byte(bad)); !errors.Is(err, ErrInvalid) {
			t.Errorf("save %q: %v", bad, err)
		}
	}
	if _, err := os.Stat(f.userProfile("bad")); !os.IsNotExist(err) {
		t.Fatal("a refused save wrote the file")
	}
	if _, _, err := f.store.SaveProfile("x", ScopeLocal, f.ws, []byte(`{}`)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("save in the local scope: %v", err)
	}

	req := Request{Workspace: f.ws, Trusted: true, Profile: "work"}
	if v, _ := f.store.SnapshotFor(req).String(KeyModel); v != "m1" {
		t.Fatalf("model = %q", v)
	}
	// Hot reload: an edit, then a broken edit (last good values stay),
	// then removal.
	write(t, path, `{"model": "m2"}`)
	ch := f.store.Refresh()
	if len(ch) != 1 || ch[0].Scope != ScopeProfile || ch[0].Profile != "work" || !reflect.DeepEqual(ch[0].Keys, []string{KeyModel}) {
		t.Fatalf("changes: %+v", ch)
	}
	if v, _ := f.store.SnapshotFor(req).String(KeyModel); v != "m2" {
		t.Fatalf("after the edit model = %q", v)
	}
	write(t, path, `{"model": "m3" oops`)
	if ch = f.store.Refresh(); len(ch) != 1 || ch[0].Errors == 0 {
		t.Fatalf("changes of a broken profile: %+v", ch)
	}
	snap := f.store.SnapshotFor(req)
	if v, _ := snap.String(KeyModel); v != "m2" {
		t.Fatalf("a broken profile lost its last good value: %q", v)
	}
	if len(snap.Diagnostics) == 0 || snap.Diagnostics[0].Line == 0 {
		t.Fatalf("diagnostics: %v", snap.Diagnostics)
	}
	if len(f.store.Refresh()) != 0 {
		t.Fatal("an unchanged broken profile was reported again")
	}
	if _, err := f.store.DeleteProfile("work", ScopeUser, f.ws); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.DeleteProfile("work", ScopeUser, f.ws); !errors.Is(err, ErrProfileNotFound) {
		t.Fatalf("second delete: %v", err)
	}
	if ch = f.store.Refresh(); len(ch) != 1 || ch[0].Profile != "work" {
		t.Fatalf("changes after delete: %+v", ch)
	}
	if v, _ := f.store.SnapshotFor(req).String(KeyModel); v != "" {
		t.Fatalf("a deleted profile still gives model %q", v)
	}
	// Created again later: seen without a new request.
	write(t, path, `{"model": "m4"}`)
	if ch = f.store.Refresh(); len(ch) != 1 {
		t.Fatalf("changes after re-creation: %+v", ch)
	}
	if v, _ := f.store.SnapshotFor(req).String(KeyModel); v != "m4" {
		t.Fatalf("after re-creation model = %q", v)
	}
	// A project profile is written inside the workspace only.
	if p, _, err := f.store.SaveProfile("team", ScopeProject, f.ws, []byte(`{"model":"t"}`)); err != nil || p != f.projectProfile("team") {
		t.Fatalf("project save: %q %v", p, err)
	}
}

// --setting-sources (CFG-15): the canonical form, and which files load.
func TestSettingSources(t *testing.T) {
	for in, want := range map[string]string{
		"": "", "user,project,local": "", " local , project,user": "", "none": "none",
		"user": "user", "local,user": "user,local", "project,project": "project",
	} {
		if got, err := ParseSources(in); err != nil || got != want {
			t.Errorf("ParseSources(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"policy", "user,", "user,flag", "None"} {
		if _, err := ParseSources(bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("ParseSources(%q): %v", bad, err)
		}
	}

	f := newFixture(t)
	write(t, f.user, `{"model": "user", "permissions": {"deny": ["Bash(rm:*)"]}}`)
	write(t, ProjectPath(f.ws), `{"model": "project", "outputStyle": "project"}`)
	write(t, LocalPath(f.ws), `{"model": "local"}`)
	write(t, f.userProfile("work"), `{"effortLevel": "high"}`)
	write(t, f.managed, `{"cleanupPeriodDays": 9}`)
	inline := `{"includeCoAuthoredBy": false}`

	snap := f.store.SnapshotFor(Request{Workspace: f.ws, Trusted: true, Profile: "work", Inline: inline, Sources: "user"})
	if v, scope := snap.String(KeyModel); v != "user" || scope != ScopeUser {
		t.Errorf("model = %q from %q, want the user file only", v, scope)
	}
	if v, _ := snap.String(KeyOutputStyle); v != "" {
		t.Errorf("outputStyle = %q from the excluded project file", v)
	}
	if snap.Sources != "user" {
		t.Errorf("snapshot sources = %q", snap.Sources)
	}
	// The managed policy, the flag scope and the profile always load.
	for _, k := range []string{KeyEffort, "cleanupPeriodDays", "includeCoAuthoredBy"} {
		if !snap.Entry(k).Set {
			t.Errorf("%s not set: the managed, flag and profile layers always load", k)
		}
	}
	for _, fi := range snap.Files {
		excluded := fi.Scope == ScopeProject || fi.Scope == ScopeLocal
		if excluded != (fi.Skipped == SkippedBySources) || (excluded && fi.Loaded) {
			t.Errorf("%s: loaded %v skipped %q", fi.Scope, fi.Loaded, fi.Skipped)
		}
	}
	none := f.store.SnapshotFor(Request{Workspace: f.ws, Trusted: true, Sources: SourcesNone})
	if v, _ := none.String(KeyModel); v != "" {
		t.Errorf("--setting-sources none: model %q", v)
	}
	if len(none.Rules) != 0 {
		t.Errorf("--setting-sources none: rules %v", none.Rules)
	}
	all := f.store.SnapshotFor(Request{Workspace: f.ws, Trusted: true})
	if v, scope := all.String(KeyModel); v != "local" || scope != ScopeLocal {
		t.Errorf("all sources: model = %q from %q", v, scope)
	}
}
