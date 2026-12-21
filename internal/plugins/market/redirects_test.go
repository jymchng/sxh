package market

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/settings"
)

// redirectFixture is fixture plus a second, vetted marketplace that
// lists alpha too, and alpha@local-mkt installed and configured by the
// user.
func redirectFixture(t *testing.T) (m *Market, oldMkt, newMkt, managed string) {
	t.Helper()
	m, oldMkt, _ = fixture(t)
	newMkt = filepath.Join(filepath.Dir(oldMkt), "vetted")
	write(t, filepath.Join(newMkt, ".claude-plugin", "marketplace.json"), `{"name":"vetted","owner":{"name":"it"},"plugins":[
	 {"name":"alpha","source":"./plugins/alpha","description":"Alpha, vetted"}]}`)
	write(t, filepath.Join(newMkt, "plugins", "alpha", ".claude-plugin", "plugin.json"), `{"name":"alpha","version":"2.0.0","description":"Alpha, vetted"}`)
	ctx := context.Background()
	for _, dir := range []string{oldMkt, newMkt} {
		if _, err := m.AddMarketplace(ctx, Source{Source: SourceDirectory, Path: dir}, ScopeUser); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.Install(ctx, "alpha@local-mkt", ""); err != nil {
		t.Fatal(err)
	}
	if err := m.Settings.SetEntry(ScopeUser, "pluginConfigs", "alpha@local-mkt", map[string]any{"options": map[string]any{"region": "eu"}}); err != nil {
		t.Fatal(err)
	}
	return m, oldMkt, newMkt, os.Getenv(settings.EnvManagedFile)
}

func managedRedirect(t *testing.T, m *Market, managed, newMkt, extra string) {
	t.Helper()
	src, _ := json.Marshal(newMkt)
	write(t, managed, `{"extraKnownMarketplaces":{"vetted":{"source":{"source":"directory","path":`+string(src)+`}}},
	 "pluginRedirects":{"alpha@local-mkt":"alpha@vetted"}`+extra+`}`)
	m.Settings = NewFileSettings(m.Project)
}

func userRecord(t *testing.T, m *Market, key string) string {
	t.Helper()
	b, _ := json.Marshal(m.Settings.Record(ScopeUser, key))
	return string(b)
}

// Claude Code 2.1.352 (D352-03): the managed pluginRedirects moves a
// user from the old id to the new one: the new id is fetched at the
// next load, the user's enabledPlugins entry and options move, the old
// copy no longer loads, and $.store data is copied.
func TestPluginRedirectMovesTheUser(t *testing.T) {
	m, _, newMkt, managed := redirectFixture(t)
	ctx := context.Background()
	oldStore := storeFile(filepath.Join(m.Dir, "store"), "alpha@local-mkt")
	write(t, oldStore, `{"k":1}`)

	if got := m.Redirects(); len(got) != 0 {
		t.Fatalf("redirects without the managed setting: %v", got)
	}
	managedRedirect(t, m, managed, newMkt, "")
	if got := m.Redirects(); len(got) != 1 || got["alpha@local-mkt"] != "alpha@vetted" {
		t.Fatalf("redirects: %v", got)
	}
	// Until the new id is on this machine the old id keeps loading, and
	// the new id counts as enabled, as the old one is.
	if !m.Enabled("alpha@local-mkt") || !m.Enabled("alpha@vetted") {
		t.Fatal("before the move: the old id must stay on and the new id count as on")
	}
	res := m.ApplyRedirects(ctx)
	if len(res.Failed) != 0 || res.Moved["alpha@local-mkt"] != "alpha@vetted" {
		t.Fatalf("apply: %+v", res)
	}
	if got, want := userRecord(t, m, KeyEnabledPlugins), `{"alpha@vetted":true}`; got != want {
		t.Fatalf("user enabledPlugins = %s, want %s", got, want)
	}
	if got, want := userRecord(t, m, "pluginConfigs"), `{"alpha@vetted":{"options":{"region":"eu"}}}`; got != want {
		t.Fatalf("user pluginConfigs = %s, want %s", got, want)
	}
	if m.Enabled("alpha@local-mkt") || !m.Enabled("alpha@vetted") {
		t.Fatal("after the move: only the new id loads")
	}
	active, err := m.Active()
	if err != nil || len(active) != 1 || active[0].ID != "alpha@vetted" || active[0].Version != "2.0.0" {
		t.Fatalf("active: %+v %v", active, err)
	}
	if b := readFile(t, storeFile(filepath.Join(m.Dir, "store"), "alpha@vetted")); b != `{"k":1}` {
		t.Fatalf("store copy: %s", b)
	}
	// A second pass changes nothing, and saved data of the new id stays.
	write(t, storeFile(filepath.Join(m.Dir, "store"), "alpha@vetted"), `{"k":2}`)
	m.ApplyRedirects(ctx)
	if b := readFile(t, storeFile(filepath.Join(m.Dir, "store"), "alpha@vetted")); b != `{"k":2}` {
		t.Fatalf("store overwritten: %s", b)
	}
}

// The conditions of a redirect: the new marketplace is registered from
// the source managed settings declare, is allowed, and lists the
// plugin; chains and ids in prependPlugins/appendPlugins are ignored;
// only managed settings count.
func TestPluginRedirectConditions(t *testing.T) {
	m, _, newMkt, managed := redirectFixture(t)
	src, _ := json.Marshal(newMkt)
	decl := `"extraKnownMarketplaces":{"vetted":{"source":{"source":"directory","path":` + string(src) + `}}}`
	for name, doc := range map[string]string{
		"not declared by managed settings": `{"pluginRedirects":{"alpha@local-mkt":"alpha@vetted"}}`,
		"declared from another source":     `{"extraKnownMarketplaces":{"vetted":{"source":{"source":"github","repo":"acme/vetted"}}},"pluginRedirects":{"alpha@local-mkt":"alpha@vetted"}}`,
		"blocked":                          `{` + decl + `,"blockedMarketplaces":[{"source":"pathPattern","pathPattern":"/vetted$"}],"pluginRedirects":{"alpha@local-mkt":"alpha@vetted"}}`,
		"not on the allow list":            `{` + decl + `,"strictKnownMarketplaces":[{"source":"github","repo":"acme/*"}],"pluginRedirects":{"alpha@local-mkt":"alpha@vetted"}}`,
		"not listed":                       `{` + decl + `,"pluginRedirects":{"alpha@local-mkt":"gamma@vetted"}}`,
		"chain":                            `{` + decl + `,"pluginRedirects":{"alpha@local-mkt":"alpha@vetted","alpha@vetted":"alpha@local-mkt"}}`,
		"in prependPlugins":                `{` + decl + `,"prependPlugins":["alpha@local-mkt"],"pluginRedirects":{"alpha@local-mkt":"alpha@vetted"}}`,
		"in appendPlugins":                 `{` + decl + `,"appendPlugins":["alpha@local-mkt"],"pluginRedirects":{"alpha@local-mkt":"alpha@vetted"}}`,
	} {
		write(t, managed, doc)
		m.Settings = NewFileSettings(m.Project)
		if got := m.Redirects(); len(got) != 0 {
			t.Errorf("%s: redirects %v", name, got)
		}
		if res := m.ApplyRedirects(context.Background()); len(res.Moved) != 0 || !m.Enabled("alpha@local-mkt") {
			t.Errorf("%s: moved %v", name, res.Moved)
		}
	}
	// In the user's own settings the key does nothing.
	write(t, managed, `{`+decl+`}`)
	write(t, os.Getenv(settings.EnvUserFile), `{"enabledPlugins":{"alpha@local-mkt":true},"pluginRedirects":{"alpha@local-mkt":"alpha@vetted"}}`)
	m.Settings = NewFileSettings(m.Project)
	if got := m.Redirects(); len(got) != 0 {
		t.Errorf("user settings: redirects %v", got)
	}
}

// Where both ids are set, the higher scope decides; a managed false on
// the old id blocks the new one; a plugin the user turned off moves as
// turned off once the new id is installed, and is not fetched.
func TestPluginRedirectScopes(t *testing.T) {
	m, _, newMkt, managed := redirectFixture(t)
	ctx := context.Background()
	if _, _, err := m.SetEnabled("alpha@local-mkt", ScopeUser, false); err != nil {
		t.Fatal(err)
	}
	managedRedirect(t, m, managed, newMkt, "")
	if res := m.ApplyRedirects(ctx); len(res.Moved) != 0 || len(res.Failed) != 0 {
		t.Fatalf("a plugin the user turned off was fetched: %+v", res)
	}
	if inst, _ := m.Installed(); len(inst["alpha@vetted"]) != 0 {
		t.Fatal("the new id was installed")
	}
	if m.Enabled("alpha@vetted") {
		t.Fatal("the user's false on the old id does not count for the new id")
	}
	// A managed true on the old id wins over the user's false on either.
	managedRedirect(t, m, managed, newMkt, `,"enabledPlugins":{"alpha@local-mkt":true}`)
	if !m.Enabled("alpha@vetted") {
		t.Fatal("a managed true on the old id must turn the new id on")
	}
	if res := m.ApplyRedirects(ctx); res.Moved["alpha@local-mkt"] != "alpha@vetted" {
		t.Fatalf("apply: %+v", res)
	}
	if got, want := userRecord(t, m, KeyEnabledPlugins), `{"alpha@vetted":false}`; got != want {
		t.Fatalf("user enabledPlugins = %s, want %s", got, want)
	}
	if !m.Enabled("alpha@vetted") || m.Enabled("alpha@local-mkt") {
		t.Fatal("after the move the managed true decides, and the old copy is off")
	}
	// A managed false on the old id stays, as a block.
	managedRedirect(t, m, managed, newMkt, `,"enabledPlugins":{"alpha@local-mkt":false}`)
	if m.Enabled("alpha@vetted") {
		t.Fatal("a managed false on the old id must block the new id")
	}
}

type failingFetcher struct{ gitFetcher }

func (failingFetcher) Clone(context.Context, string, string, string, string, []string) (string, error) {
	return "", errors.New("offline")
}

// A load whose fetch of the new id fails reports it, and the session
// serves neither id that time (Unloaded).
func TestPluginRedirectFetchFails(t *testing.T) {
	m, _, newMkt, managed := redirectFixture(t)
	write(t, filepath.Join(newMkt, ".claude-plugin", "marketplace.json"), `{"name":"vetted","owner":{"name":"it"},"plugins":[
	 {"name":"alpha","source":{"source":"url","url":"https://git.invalid/alpha.git"}}]}`)
	m.Fetch = failingFetcher{}
	managedRedirect(t, m, managed, newMkt, "")
	res := m.ApplyRedirects(context.Background())
	if err := res.Failed["alpha@local-mkt"]; err == nil || !strings.Contains(err.Error(), "offline") || len(res.Moved) != 0 {
		t.Fatalf("apply: %+v", res)
	}
	if got, want := userRecord(t, m, KeyEnabledPlugins), `{"alpha@local-mkt":true}`; got != want {
		t.Fatalf("user enabledPlugins = %s, want %s", got, want)
	}
	m.Unloaded = map[string]bool{"alpha@local-mkt": true, "alpha@vetted": true}
	if active, _ := m.Active(); len(active) != 0 {
		t.Fatalf("active after a failed fetch: %+v", active)
	}
}
