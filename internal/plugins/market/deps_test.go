package market

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/settings"
)

// depFixture is a local marketplace "mk" where deploy-kit needs
// audit-logger (any version) and secrets-vault (~2.1.0), and
// secrets-vault needs audit-logger in turn.
func depFixture(t *testing.T, vault string) (*Market, string) {
	t.Helper()
	root := t.TempDir()
	mkt := filepath.Join(root, "mkt")
	project := filepath.Join(root, "proj")
	write(t, filepath.Join(mkt, ".claude-plugin", "marketplace.json"), `{"name":"mk","owner":{"name":"me"},"plugins":[
	 {"name":"deploy-kit","source":"./plugins/deploy-kit"},
	 {"name":"audit-logger","source":"./plugins/audit-logger"},
	 {"name":"secrets-vault","source":"./plugins/secrets-vault"},
	 {"name":"loner","source":"./plugins/loner"}]}`)
	write(t, filepath.Join(mkt, "plugins", "deploy-kit", ".claude-plugin", "plugin.json"), `{"name":"deploy-kit","version":"3.1.0","dependencies":["audit-logger",{"name":"secrets-vault","version":"~2.1.0"}]}`)
	write(t, filepath.Join(mkt, "plugins", "audit-logger", ".claude-plugin", "plugin.json"), `{"name":"audit-logger","version":"1.0.0"}`)
	write(t, filepath.Join(mkt, "plugins", "secrets-vault", ".claude-plugin", "plugin.json"), `{"name":"secrets-vault","version":"`+vault+`","dependencies":["audit-logger"]}`)
	write(t, filepath.Join(mkt, "plugins", "loner", ".claude-plugin", "plugin.json"), `{"name":"loner","version":"1.0.0","dependencies":["ghost@elsewhere"]}`)
	write(t, filepath.Join(project, ".keep"), "")
	t.Setenv(settings.EnvUserFile, filepath.Join(root, "home", "settings.json"))
	t.Setenv(settings.EnvManagedFile, filepath.Join(root, "managed.json"))
	t.Setenv("CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "")
	t.Setenv("SXH_DISABLE_NONESSENTIAL_TRAFFIC", "")
	m := &Market{Dir: filepath.Join(root, "home", "plugins"), Settings: NewFileSettings(project), Project: project,
		Now: func() time.Time { return time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC) }}
	src, err := ParseSource(mkt, "/")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.AddMarketplace(context.Background(), src, ""); err != nil {
		t.Fatal(err)
	}
	return m, mkt
}

func TestInstallDependencies(t *testing.T) {
	m, _ := depFixture(t, "2.1.4")
	ctx := context.Background()
	res, err := m.Install(ctx, "deploy-kit", "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(res.Dependencies, ",") != "audit-logger@mk,secrets-vault@mk" {
		t.Fatalf("deps = %v", res.Dependencies)
	}
	if want := "Successfully installed plugin: deploy-kit@mk (scope: user) (+ 2 dependencies: audit-logger, secrets-vault)"; res.Message() != want {
		t.Fatalf("message = %q", res.Message())
	}
	installed, _ := m.Installed()
	if !installed["audit-logger@mk"][0].AutoInstalled || installed["deploy-kit@mk"][0].AutoInstalled {
		t.Fatalf("records = %+v", installed)
	}
	for _, id := range []string{"deploy-kit@mk", "audit-logger@mk", "secrets-vault@mk"} {
		if !m.Enabled(id) {
			t.Fatalf("%s is off", id)
		}
	}
	if errs := m.DependencyErrors(mustListed(t, m, "deploy-kit@mk"), m.DependencyStates()); len(errs) != 0 {
		t.Fatalf("errors = %+v", errs)
	}

	// Disabling a needed plugin is refused, with the commands that do it.
	_, err = m.Toggle("audit-logger", "", false)
	wantErr(t, err, `audit-logger is still required by deploy-kit, secrets-vault. Disable those plugins first, or disable everything together: sxh plugin disable deploy-kit@mk && sxh plugin disable secrets-vault@mk && sxh plugin disable audit-logger@mk`)
	// Disable the dependent, then its dependency; enabling the dependent
	// turns the dependency back on.
	if _, err := m.Toggle("deploy-kit", "", false); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Toggle("secrets-vault", "", false); err != nil {
		t.Fatal(err)
	}
	tg, err := m.Toggle("deploy-kit", "", true)
	if err != nil || strings.Join(tg.Also, ",") != "secrets-vault@mk" {
		t.Fatalf("toggle = %+v, %v", tg, err)
	}
	// Installing a dependency by name makes it the user's.
	again, err := m.Install(ctx, "audit-logger", "")
	if err != nil || !again.MarkedManual || !strings.Contains(again.Message(), " — marked as manually installed — it loads in place from ") {
		t.Fatalf("again = %+v, %v", again, err)
	}
	// Uninstalling the dependent leaves its dependencies until prune.
	if _, err := m.Uninstall("deploy-kit", "user", false); err != nil {
		t.Fatal(err)
	}
	pr, err := m.Prunable("user")
	if err != nil || len(pr) != 1 || pr[0].ID != "secrets-vault@mk" {
		t.Fatalf("prunable = %+v, %v", pr, err)
	}
}

func mustListed(t *testing.T, m *Market, id string) Listed {
	t.Helper()
	list, err := m.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range list {
		if l.ID == id {
			return l
		}
	}
	t.Fatalf("%s not listed", id)
	return Listed{}
}

func TestInstallDependencyErrors(t *testing.T) {
	m, mkt := depFixture(t, "2.2.0")
	ctx := context.Background()
	// A relative plugin out of range is installed from the marketplace's
	// copy; the dependent then does not load.
	if _, err := m.Install(ctx, "deploy-kit", ""); err != nil {
		t.Fatal(err)
	}
	errs := m.DependencyErrors(mustListed(t, m, "deploy-kit@mk"), m.DependencyStates())
	if len(errs) != 1 || errs[0].Message != `Requires "secrets-vault@mk" ~2.1.0, installed 2.2.0` || errs[0].Type != "dependency-version-unsatisfied" {
		t.Fatalf("errors = %+v", errs)
	}
	// A dependency in a marketplace that is not added.
	_, err := m.Install(ctx, "loner", "")
	wantErr(t, err, `Dependency "ghost@elsewhere" (required by loner@mk) is in marketplace "elsewhere", which is not in the allowlist`)
	if _, ok := mustInstalled(m)["loner@mk"]; ok {
		t.Fatal("loner was installed")
	}
	// Enabling a plugin whose dependency is gone fails.
	if _, err := m.Uninstall("audit-logger", "user", false); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Toggle("deploy-kit", "", false); err != nil {
		t.Fatal(err)
	}
	_, err = m.Toggle("deploy-kit", "", true)
	wantErr(t, err, `Dependency "audit-logger@mk" is not installed. Install it first: sxh plugin install audit-logger@mk`)

	// Non-essential traffic off: a dependency of a local marketplace is
	// installed all the same (Claude Code 2.1.358, live: nothing is
	// fetched for it).
	t.Setenv("CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "1")
	res, err := m.Install(ctx, "deploy-kit", "")
	if err != nil || !strings.HasSuffix(res.Message(), " (+ 1 dependency: audit-logger)") || len(res.Unresolved) != 0 {
		t.Fatalf("res = %q, %v", res.Message(), err)
	}
	// One that is not there is left unresolved, as before.
	if _, err := m.Uninstall("audit-logger", "user", false); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(mkt, ".claude-plugin", "marketplace.json"), `{"name":"mk","owner":{"name":"me"},"plugins":[
	 {"name":"deploy-kit","source":"./plugins/deploy-kit"},
	 {"name":"secrets-vault","source":"./plugins/secrets-vault"}]}`)
	res, err = m.Install(ctx, "deploy-kit", "")
	if err != nil || !strings.Contains(res.Message(), "Dependencies still unresolved: audit-logger@mk\nDependencies are not installed while non-essential traffic is turned off.") {
		t.Fatalf("res = %q, %v", res.Message(), err)
	}
}

func mustInstalled(m *Market) map[string][]Install {
	in, _ := m.Installed()
	return in
}

// TestDependencyGitTags resolves a range against the dependency
// repository's "<name>--v<version>" tags.
func TestDependencyGitTags(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	m, mkt := depFixture(t, "2.1.4")
	repo := filepath.Join(t.TempDir(), "vault")
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	run("init", "-q", "-b", "main")
	for _, v := range []string{"2.0.0", "2.1.3", "2.1.7", "2.2.0"} {
		write(t, filepath.Join(repo, ".claude-plugin", "plugin.json"), `{"name":"secrets-vault","version":"`+v+`"}`)
		run("add", "-A")
		run("commit", "-q", "-m", v)
		run("tag", "secrets-vault--v"+v)
	}
	var cat map[string]any
	if err := json.Unmarshal([]byte(readFile(t, filepath.Join(mkt, ".claude-plugin", "marketplace.json"))), &cat); err != nil {
		t.Fatal(err)
	}
	for _, p := range cat["plugins"].([]any) {
		if e := p.(map[string]any); e["name"] == "secrets-vault" {
			e["source"] = map[string]any{"source": "url", "url": "file://" + repo}
		}
	}
	b, _ := json.Marshal(cat)
	write(t, filepath.Join(mkt, ".claude-plugin", "marketplace.json"), string(b))
	if _, err := m.Install(context.Background(), "deploy-kit", ""); err != nil {
		t.Fatal(err)
	}
	if v := mustInstalled(m)["secrets-vault@mk"][0].Version; v != "2.1.7" {
		t.Fatalf("secrets-vault version = %s", v)
	}
}

// Enabling a plugin does not turn on, or write beside, a dependency
// that another scope turns off: Claude Code 2.1.358 refuses with the
// scope's name (live, capture cc-2.1.358/extensions-cli, pl3); at that
// very scope the dependency is turned on with the plugin.
func TestEnableWithDependencyOffAtAnotherScope(t *testing.T) {
	m, _ := depFixture(t, "2.1.4")
	if _, err := m.Install(context.Background(), "deploy-kit", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Toggle("deploy-kit", "", false); err != nil {
		t.Fatal(err)
	}
	// The project turns the dependency's dependency off.
	if err := m.Settings.SetEntry(ScopeProject, KeyEnabledPlugins, "secrets-vault@mk", false); err != nil {
		t.Fatal(err)
	}
	_, err := m.Toggle("deploy-kit", "", true)
	wantErr(t, err, `deploy-kit depends on secrets-vault@mk (project scope), which is disabled there. Enable it at that scope, or use --scope project to write where the override lives.`)
	if m.Enabled("deploy-kit@mk") || m.Enabled("secrets-vault@mk") {
		t.Fatal("the refused plugin or its dependency is on")
	}
	// The other way round: the user's own "off" is not overridden from
	// the project's settings.
	if err := m.Settings.SetEntry(ScopeProject, KeyEnabledPlugins, "secrets-vault@mk", true); err != nil {
		t.Fatal(err)
	}
	if err := m.Settings.SetEntry(ScopeUser, KeyEnabledPlugins, "audit-logger@mk", false); err != nil {
		t.Fatal(err)
	}
	_, err = m.Toggle("deploy-kit", "project", true)
	wantErr(t, err, `deploy-kit depends on audit-logger@mk (user scope), which is disabled there. Enable it at that scope, or use --scope user to write where the override lives.`)
	// At the scope that holds the "off", the dependency comes with it.
	tg, err := m.Toggle("deploy-kit", "user", true)
	if err != nil || strings.Join(tg.Also, ",") != "audit-logger@mk" || !m.Enabled("deploy-kit@mk") || !m.Enabled("audit-logger@mk") {
		t.Fatalf("toggle = %+v, %v", tg, err)
	}
}
