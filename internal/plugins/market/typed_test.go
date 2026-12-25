package market

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// TestTypedInstallMarker (OWN-120): the typed-install marker of Claude
// Code 2.1.337 (pluginConfigs[<id>].options["claude-code:typed-install"],
// `aXa`) is written by InstallTyped only, for the plugins that install
// turns on, and TypedInstall reads it as `Tmn` does. Install, the
// dependency installs of an untyped install and the start-up download
// never write it.
func TestTypedInstallMarker(t *testing.T) {
	ctx := context.Background()
	userFile := func(m *Market) string { return filepath.Join(filepath.Dir(m.Dir), "settings.json") }
	managedFile := func(m *Market) string { return filepath.Join(filepath.Dir(filepath.Dir(m.Dir)), "managed.json") }
	marked := func(m *Market, ids ...string) (out []string) {
		for _, id := range ids {
			if m.TypedInstall(id) {
				out = append(out, id)
			}
		}
		return out
	}
	all := []string{"deploy-kit@mk", "audit-logger@mk", "secrets-vault@mk"}

	t.Run("an install that was not typed", func(t *testing.T) {
		m, _ := depFixture(t, "2.1.4")
		if _, err := m.Install(ctx, "deploy-kit", ""); err != nil {
			t.Fatal(err)
		}
		if got := marked(m, all...); len(got) != 0 || strings.Contains(readFile(t, userFile(m)), TypedInstallOption) {
			t.Fatalf("marked %v:\n%s", got, readFile(t, userFile(m)))
		}
	})
	t.Run("the start-up download", func(t *testing.T) {
		const mktURL, pluginURL = "https://git.example/mkt.git", "https://git.example/ext.git"
		m, _, _ := fixture(t)
		m.Fetch = &startFake{market: mktURL, plugin: pluginURL}
		write(t, userFile(m), `{"extraKnownMarketplaces":{"remote-mkt":{"source":{"source":"git","url":"`+mktURL+`"},"autoUpdate":true}},"enabledPlugins":{"ext@remote-mkt":true}}`)
		if res := m.InstallUserEnabled(ctx); len(res.Plugins) != 1 {
			t.Fatalf("result = %+v", res)
		}
		if m.TypedInstall("ext@remote-mkt") || strings.Contains(readFile(t, userFile(m)), TypedInstallOption) {
			t.Fatalf("the start-up download marked its plugin:\n%s", readFile(t, userFile(m)))
		}
	})
	t.Run("typed", func(t *testing.T) {
		m, _ := depFixture(t, "2.1.4")
		// Options the person saved before stay.
		write(t, userFile(m), `{"pluginConfigs":{"deploy-kit@mk":{"options":{"region":"eu"},"mcpServers":{"x":{"a":"b"}}}}}`)
		res, err := m.InstallTyped(ctx, "deploy-kit")
		if err != nil || res.Scope != ScopeUser || res.ID != "deploy-kit@mk" {
			t.Fatalf("install = %+v, %v", res, err)
		}
		if got := marked(m, all...); len(got) != 3 {
			t.Fatalf("marked %v:\n%s", got, readFile(t, userFile(m)))
		}
		text := readFile(t, userFile(m))
		if !strings.Contains(text, `"region": "eu"`) && !strings.Contains(text, `"region":"eu"`) || !strings.Contains(text, "mcpServers") {
			t.Fatalf("the saved options are gone:\n%s", text)
		}
		// The managed settings lift it only when they turn the plugin on
		// and declare its marketplace.
		write(t, managedFile(m), `{"enabledPlugins":{"deploy-kit@mk":true}}`)
		if !m.TypedInstall("deploy-kit@mk") {
			t.Fatal("managed enabledPlugins alone lifted the marker")
		}
		write(t, managedFile(m), `{"extraKnownMarketplaces":{"mk":{"source":{"source":"directory","path":"/x"}}}}`)
		if !m.TypedInstall("deploy-kit@mk") {
			t.Fatal("a declared marketplace alone lifted the marker")
		}
		write(t, managedFile(m), `{"enabledPlugins":{"deploy-kit@mk":true},"extraKnownMarketplaces":{"mk":{"source":{"source":"directory","path":"/x"}}}}`)
		if m.TypedInstall("deploy-kit@mk") || !m.TypedInstall("audit-logger@mk") {
			t.Fatal("managed settings that turn the plugin on and declare its marketplace: the plugin is still marked, or its dependency no longer is")
		}
	})
	t.Run("typed, for plugins that were on", func(t *testing.T) {
		m, _ := depFixture(t, "2.1.4")
		if _, err := m.Install(ctx, "audit-logger", ""); err != nil {
			t.Fatal(err)
		}
		if _, err := m.InstallTyped(ctx, "audit-logger"); err != nil {
			t.Fatal(err)
		}
		if _, err := m.InstallTyped(ctx, "deploy-kit"); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(marked(m, all...), ","); got != "deploy-kit@mk,secrets-vault@mk" {
			t.Fatalf("marked %q, want the two this install turned on", got)
		}
	})
	t.Run("typed, and the install fails", func(t *testing.T) {
		m, _ := depFixture(t, "2.1.4")
		if _, err := m.InstallTyped(ctx, "loner"); err == nil {
			t.Skip("the fixture's loner installed")
		}
		if m.Enabled("loner@mk") && !m.TypedInstall("loner@mk") {
			t.Fatal("a failed typed install left the plugin on without its marker")
		}
		if _, err := m.InstallTyped(ctx, "nothing-of-that-name"); err == nil {
			t.Fatal("an unknown plugin installed")
		}
	})
}
