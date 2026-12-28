package market

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/settings"
)

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// fixture is a local marketplace "local-mkt" with the plugins alpha
// (1.2.0, with plugin.json) and beta (no version, strict false).
func fixture(t *testing.T) (m *Market, mkt, project string) {
	t.Helper()
	root := t.TempDir()
	mkt = filepath.Join(root, "mkt")
	project = filepath.Join(root, "proj")
	write(t, filepath.Join(mkt, ".claude-plugin", "marketplace.json"), `{"name":"local-mkt","owner":{"name":"me"},"plugins":[
	 {"name":"alpha","source":"./plugins/alpha","description":"Alpha plugin"},
	 {"name":"beta","source":"./plugins/beta","description":"Beta plugin","strict":false}]}`)
	write(t, filepath.Join(mkt, "plugins", "alpha", ".claude-plugin", "plugin.json"), `{"name":"alpha","version":"1.2.0","description":"Alpha plugin"}`)
	write(t, filepath.Join(mkt, "plugins", "alpha", "skills", "hello", "SKILL.md"), "---\ndescription: say hello\n---\nHello.\n")
	write(t, filepath.Join(mkt, "plugins", "beta", "commands", "b.md"), "Beta.\n")
	write(t, filepath.Join(project, ".keep"), "")
	t.Setenv(settings.EnvUserFile, filepath.Join(root, "home", "settings.json"))
	t.Setenv(settings.EnvManagedFile, filepath.Join(root, "managed.json"))
	m = &Market{Dir: filepath.Join(root, "home", "plugins"), Settings: NewFileSettings(project), Project: project,
		Now: func() time.Time { return time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC) }}
	return m, mkt, project
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func wantErr(t *testing.T, err error, text string) {
	t.Helper()
	if err == nil || err.Error() != text {
		t.Fatalf("error = %v\nwant    %s", err, text)
	}
}

// TestMarketplaceAndInstallFiles follows Claude Code 2.1.339's files and
// error texts through add, install, enable, update, uninstall, remove.
func TestMarketplaceAndInstallFiles(t *testing.T) {
	m, mkt, project := fixture(t)
	ctx := context.Background()
	src, err := ParseSource(mkt, "/")
	if err != nil || src.Source != SourceDirectory {
		t.Fatalf("ParseSource = %+v, %v", src, err)
	}
	if _, err := ParseSource("file://"+mkt, "/"); err != ErrSourceFormat {
		t.Fatalf("file:// source: %v", err)
	}
	added, err := m.AddMarketplace(ctx, src, "")
	if err != nil || added.Name != "local-mkt" || added.Scope != "user" {
		t.Fatalf("add = %+v, %v", added, err)
	}
	var known map[string]map[string]any
	if err := json.Unmarshal([]byte(readFile(t, m.knownPath())), &known); err != nil {
		t.Fatal(err)
	}
	k := known["local-mkt"]
	if k["installLocation"] != mkt || k["lastUpdated"] != "2026-12-09T10:00:00.000Z" ||
		k["source"].(map[string]any)["source"] != "directory" || k["source"].(map[string]any)["path"] != mkt {
		t.Fatalf("known_marketplaces.json = %v", k)
	}
	user := os.Getenv(settings.EnvUserFile)
	if got := readFile(t, user); !strings.Contains(got, `"extraKnownMarketplaces"`) || !strings.Contains(got, `"source": "directory"`) {
		t.Fatalf("user settings = %s", got)
	}

	// install
	_, err = m.Install(ctx, "nope", "")
	wantErr(t, err, `Plugin "nope" not found in any configured marketplace`)
	_, err = m.Install(ctx, "beta@nowhere", "")
	wantErr(t, err, "Plugin \"beta\" not found in marketplace \"nowhere\". No marketplace by that name has been added. Check the name. If it's right, ask whoever shared the plugin for the marketplace's source (a GitHub repository, git URL, or path), run `sxh plugin marketplace add <source>`, then run the install again.")
	_, err = m.Install(ctx, "nope@local-mkt", "")
	wantErr(t, err, "Plugin \"nope\" not found in marketplace \"local-mkt\". Your local copy may be out of date — try `sxh plugin marketplace update local-mkt`.")
	res, err := m.Install(ctx, "alpha", "")
	if err != nil || res.ID != "alpha@local-mkt" || res.Scope != "user" || res.Version != "1.2.0" || res.Already {
		t.Fatalf("install = %+v, %v", res, err)
	}
	cache := filepath.Join(m.Dir, "cache", "local-mkt", "alpha", "1.2.0")
	if _, err := os.Stat(filepath.Join(cache, "skills", "hello", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	var inst struct {
		Version int
		Plugins map[string][]Install
	}
	if err := json.Unmarshal([]byte(readFile(t, m.installedPath())), &inst); err != nil {
		t.Fatal(err)
	}
	if rec := inst.Plugins["alpha@local-mkt"]; inst.Version != 2 || len(rec) != 1 || rec[0].InstallPath != cache || rec[0].Scope != "user" || rec[0].Version != "1.2.0" || rec[0].ProjectPath != "" {
		t.Fatalf("installed_plugins.json = %+v", inst)
	}
	if !m.Enabled("alpha@local-mkt") {
		t.Fatal("alpha is not enabled after install")
	}
	again, err := m.Install(ctx, "alpha@local-mkt", "")
	if err != nil || !again.Already || again.ReadFrom != filepath.Join(mkt, "plugins", "alpha") {
		t.Fatalf("second install = %+v, %v", again, err)
	}
	// A project install: version "unknown", manifest from the entry.
	pres, err := m.Install(ctx, "beta", "project")
	if err != nil || pres.Version != "unknown" || pres.ReadFrom != filepath.Join(m.Dir, "cache", "local-mkt", "beta", "unknown") {
		t.Fatalf("project install = %+v, %v", pres, err)
	}
	if got := readFile(t, filepath.Join(pres.ReadFrom, ".claude-plugin", "plugin.json")); !strings.Contains(got, `"name": "beta"`) || strings.Contains(got, "strict") {
		t.Fatalf("entry manifest = %s", got)
	}
	if got := readFile(t, settings.ProjectPath(project)); !strings.Contains(got, `"beta@local-mkt": true`) {
		t.Fatalf("project settings = %s", got)
	}
	list, _ := m.List()
	if len(list) != 2 || list[1].ProjectPath != project {
		t.Fatalf("list = %+v", list)
	}
	// Another project does not see the project install.
	other := *m
	other.Project = t.TempDir()
	other.Settings = NewFileSettings(other.Project)
	if l, _ := other.List(); len(l) != 1 || l[0].ID != "alpha@local-mkt" {
		t.Fatalf("list of another project = %+v", l)
	}

	// enable and disable
	_, _, err = m.SetEnabled("alpha", "", true)
	wantErr(t, err, `Plugin "alpha" is already enabled`)
	id, scope, err := m.SetEnabled("alpha", "", false)
	if err != nil || id != "alpha@local-mkt" || scope != "user" || m.Enabled(id) {
		t.Fatalf("disable = %s %s %v", id, scope, err)
	}
	_, _, err = m.SetEnabled("alpha", "", false)
	wantErr(t, err, `Plugin "alpha" is already disabled`)
	_, _, err = m.SetEnabled("nope", "", true)
	wantErr(t, err, `Plugin "nope" not found in any editable settings scope. Use plugin@marketplace format.`)
	if act, _ := m.Active(); len(act) != 1 || act[0].ID != "beta@local-mkt" {
		t.Fatalf("active = %+v", act)
	}
	if _, _, err := m.SetEnabled("alpha", "", true); err != nil {
		t.Fatal(err)
	}
	if n, err := m.DisableAll(""); err != nil || n != 2 {
		t.Fatalf("disable all = %d, %v", n, err)
	}
	if _, _, err := m.SetEnabled("alpha", "", true); err != nil {
		t.Fatal(err)
	}

	// update
	_, err = m.Update(ctx, "nope", "")
	wantErr(t, err, `Plugin "nope" is not installed`)
	up, err := m.Update(ctx, "alpha", "")
	if err != nil || !up.Current || up.New != "1.2.0" {
		t.Fatalf("update = %+v, %v", up, err)
	}
	write(t, filepath.Join(mkt, "plugins", "alpha", ".claude-plugin", "plugin.json"), `{"name":"alpha","version":"1.3.0"}`)
	up, err = m.Update(ctx, "alpha", "")
	if err != nil || up.Current || up.Old != "1.2.0" || up.New != "1.3.0" {
		t.Fatalf("update = %+v, %v", up, err)
	}
	if got := readFile(t, filepath.Join(cache, OrphanFile)); got != "1796810400000" {
		t.Fatalf("orphan mark of the old version = %q", got)
	}

	// uninstall
	_, err = m.Uninstall("nope", "", false)
	wantErr(t, err, `Plugin "nope" not found in installed plugins`)
	// Claude Code 2.1.358 (live): installed for the project, so the
	// shared settings are named.
	_, err = m.Uninstall("beta", "", false)
	wantErr(t, err, "Plugin \"beta\" is enabled at project scope (.sxh/settings.json, shared with your team). To disable just for you: sxh plugin disable beta@local-mkt --scope local")
	// A data folder that cannot be deleted is reported, and the
	// uninstall still succeeds (Claude Code 2.1.346, D346-02).
	// Options and secrets that may be left are reported too.
	removeAll = func(string) error { return errors.New("busy") }
	m.Secrets = brokenSecrets{}
	id, left, optionsLeft, err := m.UninstallLeft("beta", "project", false)
	removeAll = os.RemoveAll
	m.Secrets = nil
	if err != nil || id != "beta@local-mkt" || left != m.DataDir(id) || !optionsLeft {
		t.Fatalf("uninstall = %s, %q, %v, %v", id, left, optionsLeft, err)
	}
	if OptionsLeftMessage != "Its saved options and secrets may not have been deleted." {
		t.Fatal(OptionsLeftMessage)
	}
	if got, want := DataLeftMessage(left), "Its data folder could not be deleted ("+left+"); you can delete it yourself."; got != want {
		t.Fatalf("message = %q", got)
	}
	if _, err := os.Stat(filepath.Join(pres.ReadFrom, OrphanFile)); err != nil {
		t.Fatal("no orphan mark after uninstall")
	}
	if got := readFile(t, settings.ProjectPath(project)); strings.Contains(got, "beta@local-mkt") {
		t.Fatalf("project settings after uninstall = %s", got)
	}
	if removed := m.Prune(0); len(removed) != 2 {
		t.Fatalf("prune = %v", removed)
	}

	// marketplace update and remove
	wantErr(t, m.UpdateMarketplace(ctx, "nope"), `Marketplace 'nope' not found. Available marketplaces: local-mkt`)
	if err := m.UpdateMarketplace(ctx, "local-mkt"); err != nil {
		t.Fatal(err)
	}
	rm, err := m.RemoveMarketplace("local-mkt")
	if err != nil || len(rm.Uninstalled) != 1 || rm.Uninstalled[0] != "alpha@local-mkt" {
		t.Fatalf("remove = %+v, %v", rm, err)
	}
	_, err = m.RemoveMarketplace("local-mkt")
	wantErr(t, err, `Marketplace 'local-mkt' not found`)
	if got := readFile(t, user); strings.Contains(got, "local-mkt") {
		t.Fatalf("user settings after remove = %s", got)
	}
	if _, err := os.Stat(mkt); err != nil {
		t.Fatal("removing a local marketplace deleted the user's folder")
	}
}

func TestParseSourceAndNames(t *testing.T) {
	for in, want := range map[string]Source{
		"owner/repo":                         {Source: SourceGitHub, Repo: "owner/repo"},
		"owner/repo#v2":                      {Source: SourceGitHub, Repo: "owner/repo", Ref: "v2"},
		"owner/repo@v2":                      {Source: SourceGitHub, Repo: "owner/repo", Ref: "v2"},
		"https://gitlab.com/a/b.git":         {Source: SourceGit, URL: "https://gitlab.com/a/b.git"},
		"https://gitlab.com/a/b.git#dev":     {Source: SourceGit, URL: "https://gitlab.com/a/b.git", Ref: "dev"},
		"git@github.com:a/b.git":             {Source: SourceGit, URL: "git@github.com:a/b.git"},
		"https://github.com/a/b":             {Source: SourceGit, URL: "https://github.com/a/b.git"},
		"https://example.com/m/catalog.json": {Source: SourceURL, URL: "https://example.com/m/catalog.json"},
	} {
		got, err := ParseSource(in, "/")
		if err != nil || !got.Same(want) {
			t.Errorf("ParseSource(%q) = %+v, %v; want %+v", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "just-a-name", "file:///x", "a b/c"} {
		if _, err := ParseSource(bad, "/"); err == nil {
			t.Errorf("ParseSource(%q) passed", bad)
		}
	}
	local := Source{Source: SourceDirectory, Path: "/x"}
	if err := CheckName("claude-plugins-official", local); err == nil || !strings.Contains(err.Error(), "reserved for official Anthropic marketplaces") {
		t.Errorf("official name from a folder: %v", err)
	}
	if err := CheckName("claude-plugins-official", Source{Source: SourceGitHub, Repo: "anthropics/claude-plugins-official"}); err != nil {
		t.Errorf("official name from anthropics: %v", err)
	}
	if err := CheckName("claude-official", local); err == nil || err.Error() != "Marketplace name impersonates an official Anthropic/Claude marketplace" {
		t.Errorf("look-alike name: %v", err)
	}
	if err := CheckName("skills-dir", local); err == nil {
		t.Error("reserved name passed")
	}
	if err := CheckName("my-tools", local); err != nil {
		t.Error(err)
	}
}

// TestManagedMarketplacePolicy: blockedMarketplaces and
// strictKnownMarketplaces of the managed settings.
func TestManagedMarketplacePolicy(t *testing.T) {
	m, mkt, _ := fixture(t)
	ctx := context.Background()
	src := Source{Source: SourceDirectory, Path: mkt}
	managed := os.Getenv(settings.EnvManagedFile)
	write(t, managed, `{"blockedMarketplaces":[{"source":"pathPattern","pathPattern":"/mkt$"}]}`)
	m.Settings = NewFileSettings(m.Project)
	if _, err := m.AddMarketplace(ctx, src, ""); err == nil || !strings.Contains(err.Error(), "is blocked by enterprise policy") {
		t.Fatalf("blocked add: %v", err)
	}
	write(t, managed, `{"strictKnownMarketplaces":[{"source":"github","repo":"acme/*"}]}`)
	m.Settings = NewFileSettings(m.Project)
	if _, err := m.AddMarketplace(ctx, src, ""); err == nil || !strings.Contains(err.Error(), "is not in the allowed marketplace list") {
		t.Fatalf("strict add: %v", err)
	}
	if err := m.CheckPolicy(Source{Source: SourceGitHub, Repo: "Acme/tools"}); err != nil {
		t.Fatal(err)
	}
	if err := m.CheckPolicy(Source{Source: SourceGit, URL: "https://github.com/acme/x.git"}); err != nil {
		t.Fatal(err)
	}
	write(t, managed, `{"strictKnownMarketplaces":[]}`)
	m.Settings = NewFileSettings(m.Project)
	if err := m.CheckPolicy(Source{Source: SourceGitHub, Repo: "acme/tools"}); err == nil {
		t.Fatal("an empty allow list allowed a source")
	}
}

// Claude Code 2.1.341: a blockedMarketplaces file or directory entry with
// a full or ~/ path matches other spellings of the same path; a path
// with a folder named ~ is blocked while such an entry is set; a
// strictKnownMarketplaces pathPattern never matches ".." or ~ folders.
func TestBlockedMarketplacePathSpellings(t *testing.T) {
	m, _, _ := fixture(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	managed := os.Getenv(settings.EnvManagedFile)
	write(t, managed, `{"blockedMarketplaces":[{"source":"directory","path":"~/Market/tools"},{"source":"directory","path":"rel/x"}]}`)
	m.Settings = NewFileSettings(m.Project)
	for _, p := range []string{
		home + "/Market/tools", home + "/market/TOOLS/", home + "/Market/./tools", home + "/Market/x/../tools",
		home + "/Market/tools. ", home + "/Mar​ket/tools", "~/Market/tools/",
		"Rel/X/", // a relative entry ignores the name differences
	} {
		if err := m.CheckPolicy(Source{Source: SourceDirectory, Path: p}); err == nil {
			t.Errorf("%q is not blocked", p)
		}
	}
	for _, p := range []string{home + "/Market/other", "/elsewhere/rel/x"} {
		if err := m.CheckPolicy(Source{Source: SourceDirectory, Path: p}); err != nil {
			t.Errorf("%q: %v", p, err)
		}
	}
	// A relative source resolving to the entry from the project folder.
	write(t, managed, `{"blockedMarketplaces":[{"source":"directory","path":"`+filepath.Join(m.Project, "mk")+`"}]}`)
	m.Settings = NewFileSettings(m.Project)
	if err := m.CheckPolicy(Source{Source: SourceDirectory, Path: "mk"}); err == nil {
		t.Error("relative source not blocked")
	}
	if err := m.CheckPolicy(Source{Source: SourceDirectory, Path: "/p/~/mk"}); err == nil {
		t.Error("a folder named ~ is not blocked")
	}
	write(t, managed, `{"strictKnownMarketplaces":[{"source":"pathPattern","pathPattern":".*"}]}`)
	m.Settings = NewFileSettings(m.Project)
	for _, p := range []string{"/a/../b", "/a/~/b"} {
		if err := m.CheckPolicy(Source{Source: SourceDirectory, Path: p}); err == nil {
			t.Errorf("strict pathPattern matched %q", p)
		}
	}
	if err := m.CheckPolicy(Source{Source: SourceDirectory, Path: "/a/b"}); err != nil {
		t.Error(err)
	}
}

// brokenSecrets is a credential store that cannot be read.
type brokenSecrets struct{}

func (brokenSecrets) PluginSecrets(context.Context) (map[string]map[string]string, error) {
	return nil, errors.New("locked")
}

func (brokenSecrets) SetPluginSecrets(context.Context, map[string]map[string]string) (string, error) {
	return "", errors.New("locked")
}
