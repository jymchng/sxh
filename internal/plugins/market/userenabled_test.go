package market

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/settings"
)

// D347-26, D349-47/48 (live 2.1.351): the user's enabledPlugins load a
// plugin never installed here from a marketplace the user declares; a
// marketplace only the project declares, or a project's enabledPlugins
// entry, loads nothing that is not installed.
func TestUserEnabledPluginsLoadInPlace(t *testing.T) {
	m, mkt, project := fixture(t)
	home := filepath.Dir(m.Dir)
	projFile := m.Settings.(*FileSettings).path(ScopeProject)
	_ = project
	write(t, filepath.Join(home, "settings.json"), `{"extraKnownMarketplaces":{"local-mkt":{"source":{"source":"directory","path":"`+mkt+`"}}},"enabledPlugins":{"alpha@local-mkt":true,"beta@local-mkt":false}}`)
	act, err := m.Active()
	if err != nil {
		t.Fatal(err)
	}
	if len(act) != 1 || act[0].ID != "alpha@local-mkt" || act[0].ReadFrom != filepath.Join(mkt, "plugins", "alpha") || act[0].Scope != ScopeUser {
		t.Fatalf("active = %+v", act)
	}
	// The project turns it off: it stays off.
	write(t, projFile, `{"enabledPlugins":{"alpha@local-mkt":false}}`)
	if act, _ := m.Active(); len(act) != 0 {
		t.Fatalf("project off: %+v", act)
	}
	// Only the project declares the marketplace, and only the project
	// enables the plugin: nothing loads.
	write(t, filepath.Join(home, "settings.json"), `{}`)
	write(t, projFile, `{"extraKnownMarketplaces":{"local-mkt":{"source":{"source":"directory","path":"`+mkt+`"}}},"enabledPlugins":{"alpha@local-mkt":true}}`)
	if act, _ := m.Active(); len(act) != 0 {
		t.Fatalf("project only: %+v", act)
	}
	write(t, filepath.Join(home, "settings.json"), `{"enabledPlugins":{"alpha@local-mkt":true}}`)
	if act, _ := m.Active(); len(act) != 0 {
		t.Fatalf("marketplace declared by the project only: %+v", act)
	}
}

// startFake is a Fetcher that serves one git marketplace and one
// git-hosted plugin, and counts what it was asked for.
type startFake struct {
	market, plugin string // clone URLs
	urls           []string
}

func (f *startFake) Clone(_ context.Context, url, _, _, dir string, _ []string) (string, error) {
	f.urls = append(f.urls, url)
	put := func(rel, body string) error {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		return os.WriteFile(p, []byte(body), 0o644)
	}
	switch url {
	case f.market:
		return "m1", put(".claude-plugin/marketplace.json", `{"name":"remote-mkt","owner":{"name":"me"},"plugins":[
		 {"name":"ext","source":{"source":"url","url":"`+f.plugin+`"}},
		 {"name":"pkg","source":{"source":"npm","package":"some-pkg"}}]}`)
	case f.plugin:
		if err := put(".claude-plugin/plugin.json", `{"name":"ext","version":"2.0.0"}`); err != nil {
			return "", err
		}
		return "p1", put("commands/hi.md", "Hi.\n")
	}
	return "", errors.New("unknown repository " + url)
}
func (f *startFake) Pull(context.Context, string, string) (string, error) { return "m1", nil }
func (f *startFake) Get(context.Context, string) ([]byte, error)          { return nil, errors.New("no") }
func (f *startFake) Tags(context.Context, string) ([]string, error)       { return nil, nil }

// Claude Code 2.1.347 (D347-26) and 2.1.349 (D349-48): a plugin that the
// user's own enabledPlugins turn on and that is not installed here is
// downloaded at start-up, from a marketplace the user's settings name;
// never for a project's entry or a marketplace only a project declares,
// not past the managed marketplace rules, and not while
// CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC is set (2.1.337 `AOi`, `xOi`;
// the reasons are the debug-log texts of 2.1.351).
func TestInstallUserEnabledAtStart(t *testing.T) {
	const mktURL, pluginURL = "https://git.example/mkt.git", "https://git.example/ext.git"
	const declared = `"extraKnownMarketplaces":{"remote-mkt":{"source":{"source":"git","url":"` + mktURL + `"},"autoUpdate":true}}`
	ctx := context.Background()
	setup := func(t *testing.T) (*Market, *startFake, string, string) {
		m, _, _ := fixture(t)
		f := &startFake{market: mktURL, plugin: pluginURL}
		m.Fetch = f
		return m, f, filepath.Join(filepath.Dir(m.Dir), "settings.json"), m.Settings.(*FileSettings).path(ScopeProject)
	}

	t.Run("downloaded and recorded", func(t *testing.T) {
		m, f, user, _ := setup(t)
		write(t, user, `{`+declared+`,"enabledPlugins":{"ext@remote-mkt":true,"pkg@remote-mkt":true,"off@remote-mkt":false}}`)
		res := m.InstallUserEnabled(ctx)
		if len(res.Plugins) != 1 || res.Plugins[0] != "ext@remote-mkt" || len(res.Marketplaces) != 1 || res.Marketplaces[0] != "remote-mkt" || len(res.Skipped) != 0 {
			t.Fatalf("result = %+v", res)
		}
		if len(f.urls) != 2 || f.urls[0] != mktURL || f.urls[1] != pluginURL {
			t.Fatalf("fetched %v", f.urls)
		}
		act, err := m.Active()
		if err != nil || len(act) != 1 || act[0].ID != "ext@remote-mkt" || act[0].Scope != ScopeUser || act[0].Version != "2.0.0" {
			t.Fatalf("active = %+v, %v", act, err)
		}
		// The user's declaration is left as it was written.
		if got := userRecord(t, m, KeyExtraKnown); !strings.Contains(got, `"autoUpdate":true`) {
			t.Fatalf("extraKnownMarketplaces = %s", got)
		}
		// A second start fetches nothing.
		f.urls = nil
		if res := m.InstallUserEnabled(ctx); len(res.Plugins) != 0 || len(f.urls) != 0 {
			t.Fatalf("second pass: %+v, fetched %v", res, f.urls)
		}
	})

	skipped := func(t *testing.T, m *Market, f *startFake, id, why string) {
		t.Helper()
		res := m.InstallUserEnabled(ctx)
		if len(res.Plugins) != 0 || len(f.urls) != 0 || res.Skipped[id] != why {
			t.Fatalf("result = %+v, fetched %v, want %s skipped with %q", res, f.urls, id, why)
		}
		if act, _ := m.Active(); len(act) != 0 {
			t.Fatalf("active = %+v", act)
		}
	}

	t.Run("a project's entry downloads nothing", func(t *testing.T) {
		m, f, user, proj := setup(t)
		write(t, user, `{`+declared+`}`)
		write(t, proj, `{"enabledPlugins":{"ext@remote-mkt":true}}`)
		if res := m.InstallUserEnabled(ctx); len(res.Plugins) != 0 || len(res.Skipped) != 0 || len(f.urls) != 0 {
			t.Fatalf("result = %+v, fetched %v", res, f.urls)
		}
	})
	t.Run("a marketplace only the project declares", func(t *testing.T) {
		m, f, user, proj := setup(t)
		write(t, user, `{"enabledPlugins":{"ext@remote-mkt":true}}`)
		write(t, proj, `{`+declared+`}`)
		skipped(t, m, f, "ext@remote-mkt", SkipNotRegistered)
	})
	t.Run("the project turns it off", func(t *testing.T) {
		m, f, user, proj := setup(t)
		write(t, user, `{`+declared+`,"enabledPlugins":{"ext@remote-mkt":true}}`)
		write(t, proj, `{"enabledPlugins":{"ext@remote-mkt":false}}`)
		skipped(t, m, f, "ext@remote-mkt", SkipNotEnabled)
	})
	t.Run("non-essential traffic is off", func(t *testing.T) {
		m, f, user, _ := setup(t)
		t.Setenv("CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "1")
		write(t, user, `{`+declared+`,"enabledPlugins":{"ext@remote-mkt":true}}`)
		skipped(t, m, f, "ext@remote-mkt", SkipNoTraffic)
	})
	t.Run("managed rules refuse the marketplace", func(t *testing.T) {
		m, f, user, _ := setup(t)
		write(t, user, `{`+declared+`,"enabledPlugins":{"ext@remote-mkt":true}}`)
		write(t, os.Getenv(settings.EnvManagedFile), `{"blockedMarketplaces":[{"source":"git","url":"`+mktURL+`"}]}`)
		skipped(t, m, f, "ext@remote-mkt", SkipBlocked)
		write(t, os.Getenv(settings.EnvManagedFile), `{"strictKnownMarketplaces":[]}`)
		skipped(t, m, f, "ext@remote-mkt", SkipBlocked)
	})
	t.Run("a marketplace in a folder of this computer", func(t *testing.T) {
		m, f, user, _ := setup(t)
		dir := t.TempDir()
		write(t, filepath.Join(dir, ".claude-plugin", "marketplace.json"), `{"name":"here","owner":{"name":"me"},"plugins":[{"name":"ext","source":{"source":"url","url":"`+pluginURL+`"}}]}`)
		write(t, user, `{"extraKnownMarketplaces":{"here":{"source":{"source":"directory","path":"`+dir+`"}}},"enabledPlugins":{"ext@here":true}}`)
		skipped(t, m, f, "ext@here", SkipLocalMarket)
	})
}

// OWN-120: two guards of the start-up fetch, as Claude Code's: nothing
// is fetched while another process (or pass) fetches into the same
// plugin cache, and nothing for a folder whose own settings set an
// environment variable a folder may not set freely (or an AWS_ one).
func TestInstallUserEnabledGuards(t *testing.T) {
	const mktURL, pluginURL = "https://git.example/mkt.git", "https://git.example/ext.git"
	const user = `{"extraKnownMarketplaces":{"remote-mkt":{"source":{"source":"git","url":"` + mktURL + `"}}},"enabledPlugins":{"ext@remote-mkt":true}}`
	ctx := context.Background()
	setup := func(t *testing.T) (*Market, *startFake, string) {
		m, _, _ := fixture(t)
		f := &startFake{market: mktURL, plugin: pluginURL}
		m.Fetch = f
		write(t, filepath.Join(filepath.Dir(m.Dir), "settings.json"), user)
		return m, f, m.Settings.(*FileSettings).path(ScopeProject)
	}
	t.Run("another process fetches", func(t *testing.T) {
		m, f, _ := setup(t)
		held, err := m.fetchLock()
		if err != nil {
			t.Fatal(err)
		}
		if res := m.InstallUserEnabled(ctx); res.Held != FetchHeld || len(res.Plugins) != 0 || len(f.urls) != 0 {
			t.Fatalf("while held: %+v, fetched %v", res, f.urls)
		}
		_ = held.Release()
		if res := m.InstallUserEnabled(ctx); res.Held != "" || len(res.Plugins) != 1 {
			t.Fatalf("after the release: %+v", res)
		}
		// The lock is free again for the next pass.
		l, err := m.fetchLock()
		if err != nil {
			t.Fatalf("lock after a pass: %v", err)
		}
		_ = l.Release()
	})
	for name, c := range map[string]struct {
		env  string
		held bool
	}{
		"a proxy":         {`{"HTTPS_PROXY":"http://127.0.0.1:1"}`, true},
		"an AWS variable": {`{"AWS_PROFILE":"x"}`, true},
		"a free variable": {`{"BASH_DEFAULT_TIMEOUT_MS":"1000"}`, false},
		"no env":          {`{}`, false},
	} {
		t.Run("folder env: "+name, func(t *testing.T) {
			m, f, project := setup(t)
			write(t, project, `{"env":`+c.env+`}`)
			res := m.InstallUserEnabled(ctx)
			if c.held {
				if len(res.Plugins) != 0 || len(f.urls) != 0 || res.Skipped["ext@remote-mkt"] != SkipFolderEnv {
					t.Fatalf("result = %+v, fetched %v", res, f.urls)
				}
				return
			}
			if len(res.Plugins) != 1 {
				t.Fatalf("result = %+v", res)
			}
		})
	}
}
