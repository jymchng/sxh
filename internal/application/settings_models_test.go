package application

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/observability"
)

// modelsSvc is a daemon whose default provider is the anthropic one set
// up from the environment (Claude Code's own models), with an
// OpenAI-compatible provider beside it.
func modelsSvc(t *testing.T) *Services {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	for _, k := range []string{"MODEL", "DEFAULT_MODEL", "DEFAULT_OPUS_MODEL", "DEFAULT_SONNET_MODEL", "DEFAULT_HAIKU_MODEL", "DEFAULT_FABLE_MODEL", "SMALL_FAST_MODEL"} {
		t.Setenv("ANTHROPIC_"+k, "")
		t.Setenv("SXH_ANTHROPIC_"+k, "")
	}
	cfg := config.Default()
	cfg.DataDir = dir
	cfg.Database.Path = filepath.Join(dir, "wb.db")
	cfg.Socket.Path = filepath.Join(dir, "wb.sock")
	cfg.HTTP.Enabled = false
	cfg.Artifacts.Dir = filepath.Join(dir, "art")
	cfg.Log.Level = "error"
	cfg.Providers.Default, cfg.Providers.Detected = "anthropic", true
	cfg.Providers.Registry = map[string]config.ProviderConfig{
		"anthropic": {Type: "anthropic", Model: config.DefaultAnthropicModel, BaseURL: "http://127.0.0.1:1", APIKeyEnv: "SXH_TEST_NO_KEY"},
		"gw": {Type: "openai", Model: "gpt-6-luna", BaseURL: "http://127.0.0.1:1", APIKeyEnv: "SXH_TEST_NO_KEY",
			Models: []config.ModelConfig{{ID: "gpt-6-luna"}, {ID: "gpt-6-terra", Aliases: []string{"opus"}}, {ID: "gpt-5"}}},
	}
	app, err := New(context.Background(), &cfg, observability.NewNopLogger())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close(context.Background()) })
	return app
}

// modelsSession creates a session with flag settings (user) and managed
// settings (deniedModels and availableModelsMatch are read from those
// only).
func modelsSession(t *testing.T, s *Services, user, managed, provider, model string) *session.Session {
	t.Helper()
	cfg := map[string]string{}
	for k, v := range map[string]string{ConfigSettings: user, ConfigManagedSettings: managed, ConfigProvider: provider, ConfigModel: model} {
		if v != "" {
			cfg[k] = v
		}
	}
	sess, err := s.SessionCreateWith(context.Background(), CreateOptions{Name: "m", WorkspacePath: filepath.Join(t.TempDir(), "ws"), Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	return sess
}

func avail(entries ...string) string { return modelsJSON("availableModels", entries, false) }
func enforced(entries ...string) string {
	return modelsJSON("availableModels", entries, true)
}
func denied(entries ...string) string { return modelsJSON("deniedModels", entries, false) }
func exact(entries ...string) string {
	return strings.TrimSuffix(avail(entries...), "}") + `,"availableModelsMatch":"exact"}`
}

func modelsJSON(key string, entries []string, enforce bool) string {
	if entries == nil {
		entries = []string{}
	}
	m := map[string]any{key: entries}
	if enforce {
		m["enforceAvailableModels"] = true
	}
	b, _ := json.Marshal(m)
	return string(b)
}

// OWN-105 (D354-121): the default model under enforceAvailableModels,
// deniedModels and an "exact" list, as Claude Code 2.1.354 chooses it
// (2.1.353 where only the models differ).
func TestDefaultModelUnderPolicy(t *testing.T) {
	s := modelsSvc(t)
	for _, c := range []struct{ name, user, managed, want string }{
		{"unset", "", "", "claude-opus-5-6"},
		{"not enforced", avail("claude-sonnet-5-6"), "", "claude-opus-5-6"},
		{"enforced", enforced("claude-sonnet-5-6"), "", "claude-sonnet-5-6"},
		{"default listed", enforced("claude-sonnet-5-6", "claude-opus-5-6"), "", "claude-opus-5-6"},
		{"older opus is an entry like any", enforced("claude-sonnet-5-6", "claude-opus-4-8"), "", "claude-sonnet-5-6"},
		{"prefix", enforced("claude-sonnet-5-6", "claude-opus-5"), "", "claude-opus-5-6"},
		{"alias", enforced("sonnet"), "", "claude-sonnet-5-6"},
		{"alias narrowed", enforced("sonnet", "claude-sonnet-4-6"), "", "claude-sonnet-4-6"},
		{"short name", enforced("sonnet-4-6"), "", "claude-sonnet-4-6"},
		{"unknown word first", enforced("nonsense", "claude-haiku-5-5"), "", "claude-haiku-5-5"},
		{"only an unknown word", enforced("nonsense"), "", "claude-opus-5-5"},
		{"empty", enforced(), "", "claude-opus-5-6"},
		{"first entry denied", enforced("claude-sonnet-5-6", "claude-haiku-5-5"), denied("claude-sonnet-5-6"), "claude-haiku-5-5"},
		{"exact, replaced default", "", strings.TrimSuffix(exact("claude-sonnet-5-6", "claude-opus-5-5"), "}") + `,"enforceAvailableModels":true}`, "claude-opus-5-5"},
		{"exact, not enforced", "", exact("claude-sonnet-5-5", "claude-haiku-5-5"), "claude-sonnet-5-5"},
		{"exact, no model named", "", exact("opusplan"), "claude-opus-5-6"},
		{"denied", "", denied("claude-opus-5-6"), "claude-opus-5-5"},
		{"denied by prefix", "", denied("claude-opus-5"), "claude-opus-4-8"},
		{"family denied", "", denied("opus"), "claude-sonnet-5-6"},
		{"two families denied", "", denied("opus", "sonnet"), "claude-haiku-5-5"},
		{"release alias denied", "", denied("best"), "claude-opus-5-6"},
		{"denied beside a list", avail("claude-sonnet-4-6"), denied("opus"), "claude-sonnet-4-6"},
	} {
		sess := modelsSession(t, s, c.user, c.managed, "", "")
		if _, got := s.ModelSelection(sess); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	for managed, want := range map[string]string{
		denied("opus", "sonnet", "haiku"): `your organization's managed settings block the default model (claude-opus-5-6) in "deniedModels"`,
		exact("foo-bar"):                  `none of them can be used as the default model (claude-opus-5-6 isn't listed)`,
	} {
		if _, err := s.modelSettings(modelsSession(t, s, "", managed, "", "")); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", managed, err)
		}
	}
	// A pinned default (ANTHROPIC_DEFAULT_OPUS_MODEL).
	t.Setenv("ANTHROPIC_DEFAULT_OPUS_MODEL", "my-opus")
	for _, c := range []struct{ user, managed, want string }{
		{enforced("claude-sonnet-5-6", "claude-opus-5-6"), "", "claude-sonnet-5-6"},
		{enforced("claude-sonnet-5-6", "my-opus"), "", "my-opus[1m]"},
		{"", denied("my-opus"), "claude-opus-5-6"},
	} {
		if _, got := s.ModelSelection(modelsSession(t, s, c.user, c.managed, "", "")); got != c.want {
			t.Errorf("pinned %s %s: %q, want %q", c.user, c.managed, got, c.want)
		}
	}
}

// The model a session names (--model, /model, the model setting).
func TestNamedModelUnderPolicy(t *testing.T) {
	s := modelsSvc(t)
	for _, c := range []struct{ name, user, managed, want string }{
		{"sonnet", avail("claude-sonnet-5-6"), "", "sonnet"},
		{"sonnet", avail("claude-sonnet-4-6"), "", "claude-sonnet-4-6"},
		{"sonnet", avail("claude-sonnet-4-5"), "", "claude-opus-5-6"},
		{"sonnet[1m]", avail("claude-sonnet-4-6"), "", "claude-sonnet-4-6[1m]"},
		{"haiku", avail("claude-haiku-4-5"), "", "claude-haiku-4-5-20251001"},
		{"sonnet", "", denied("claude-sonnet-5-6"), "claude-sonnet-5-5"},
		{"opus", avail("claude-sonnet-5-6"), "", "opus"}, // the exempt default
		{"opus", enforced("claude-sonnet-5-6"), "", "claude-sonnet-5-6"},
		{"claude-haiku-5-5", enforced("claude-sonnet-5-6"), "", "claude-sonnet-5-6"},
		{"opusplan", avail("claude-sonnet-5-6"), "", "opusplan"},
		{"opusplan", avail("claude-sonnet-4-6"), "", "claude-opus-5-6"},
		{"claude-sonnet-5-5", "", denied("sonnet"), "claude-opus-5-6"},
		{"default", enforced("claude-sonnet-5-6"), "", "claude-sonnet-5-6"},
	} {
		sess := modelsSession(t, s, c.user, c.managed, "", c.name)
		if _, got := s.ModelSelection(sess); got != c.want {
			t.Errorf("%s with %s%s: %q, want %q", c.name, c.user, c.managed, got, c.want)
		}
		notice := s.ModelRestriction(sess)
		if changed := c.want != c.name && c.name != "default"; changed != (notice != "") ||
			changed && notice != `Model "`+c.name+`" is restricted by your organization's settings. Using `+c.want+` instead.` {
			t.Errorf("%s with %s%s: notice %q", c.name, c.user, c.managed, notice)
		}
	}
	set := strings.TrimSuffix(avail("claude-sonnet-4-6"), "}") + `,"model":"sonnet"}`
	sess := modelsSession(t, s, set, "", "", "")
	if _, got := s.ModelSelection(sess); got != "claude-sonnet-4-6" || !strings.HasPrefix(s.ModelRestriction(sess), `Model "sonnet" is restricted`) {
		t.Errorf("model setting: %q %q", got, s.ModelRestriction(sess))
	}
	t.Setenv("ANTHROPIC_DEFAULT_MODEL", "claude-haiku-5-5")
	if _, got := s.ModelSelection(modelsSession(t, s, avail("claude-sonnet-5-6", "claude-haiku-5-5"), "", "", "")); got != "claude-haiku-5-5" {
		t.Errorf("ANTHROPIC_DEFAULT_MODEL: %q", got)
	}
	if _, got := s.ModelSelection(modelsSession(t, s, enforced("claude-sonnet-5-6", "claude-haiku-5-5"), "", "", "")); got != "claude-sonnet-5-6" {
		t.Errorf("ANTHROPIC_DEFAULT_MODEL under an enforced list: %q", got)
	}
}

// A name typed after /model does not reach the exempt default model;
// "default" and --model do.
func TestTypedModelUnderPolicy(t *testing.T) {
	s := modelsSvc(t)
	for _, c := range []struct {
		model     string
		typed, ok bool
	}{
		{"opus", true, false}, {"opus", false, true}, {"claude-opus-5-6", true, false}, {"best", true, false},
		{"default", true, true}, {"sonnet", true, true}, {"haiku", true, false},
	} {
		sess := modelsSession(t, s, avail("claude-sonnet-4-6"), "", "", "")
		_, err := s.SessionConfigureWith(context.Background(), sess.ID, map[string]string{ConfigModel: c.model}, "", ConfigureOptions{TypedModel: c.typed})
		if (err == nil) != c.ok {
			t.Errorf("%s (typed %v): %v", c.model, c.typed, err)
		}
		if err != nil && !strings.Contains(err.Error(), "Model '"+c.model+"' is not available. Your organization restricts model selection.") {
			t.Errorf("%s: %v", c.model, err)
		}
	}
}

// OWN-105 (D354-53): the `model:` of a skill or command ("" = the
// session's model).
func TestSkillModelUnderPolicy(t *testing.T) {
	s := modelsSvc(t)
	list := avail("claude-haiku-5-5", "claude-sonnet-4-6")
	for _, c := range []struct{ model, user, managed, want string }{
		{"sonnet", "", "", "claude-sonnet-5-6"},
		{"sonnet", avail("claude-haiku-5-5", "claude-sonnet-5-6"), "", "claude-sonnet-5-6"},
		{"sonnet", list, "", ""},
		{"sonnet[1m]", list, "", "claude-sonnet-4-6[1m]"},
		{"sonnet", "", exact("claude-haiku-5-5", "claude-sonnet-5-5"), "claude-sonnet-5-5"},
		{"sonnet", "", denied("claude-sonnet-5-6"), "claude-sonnet-5-5"},
		{"sonnet", "", denied("claude-sonnet-5"), ""},
		{"opus", "", denied("claude-opus-5"), "claude-opus-4-8"},
		{"fable", avail("claude-haiku-5-5", "claude-fable-5-1"), "", "claude-fable-5-1"},
		{"claude-sonnet-5-6", list, "", ""},
		{"claude-sonnet-4-6", list, "", "claude-sonnet-4-6"},
		{"sonnet-4-6", list, "", ""},
		{"opus", list, "", "claude-opus-5-6"}, // the exempt default
		{"opus", enforced("claude-haiku-5-5"), "", ""},
		{"haiku", avail("claude-sonnet-5-6", "claude-haiku-4-5"), "", ""},
		{"inherit", list, "", ""},
	} {
		sess := modelsSession(t, s, c.user, c.managed, "", "claude-haiku-5-5")
		if got := s.SkillModel(context.Background(), sess.ID, c.model); got != c.want {
			t.Errorf("%s with %s%s: %q, want %q", c.model, c.user, c.managed, got, c.want)
		}
	}
}

// OWN-105: a subagent's model ("" = the parent's) from the call, the
// definition and CLAUDE_CODE_SUBAGENT_MODEL.
func TestSubagentModelUnderPolicy(t *testing.T) {
	s := modelsSvc(t)
	m := &AgentsModule{s: s}
	list := avail("claude-opus-5-6", "claude-sonnet-4-6")
	for _, c := range []struct{ call, def, conf, user, managed, want string }{
		{"sonnet", "", "", "", "", "claude-sonnet-5-6"},
		{"sonnet", "", "", list, "", "claude-sonnet-4-6"},
		{"", "sonnet", "", list, "", "claude-sonnet-4-6"},
		{"sonnet", "", "", avail("claude-opus-5-6"), "", ""},
		{"sonnet", "", "", "", denied("sonnet"), ""},
		{"", "claude-sonnet-5-6", "", list, "", ""},
		{"", "claude-sonnet-4-6", "", list, "", "claude-sonnet-4-6"},
		{"", "", "sonnet", list, "", "claude-sonnet-4-6"},
		{"", "", "claude-haiku-5-5", list, "", ""},
		{"sonnet", "", "claude-haiku-5-5", avail("claude-opus-5-6", "claude-haiku-5-5"), "", "claude-haiku-5-5"},
		{"sonnet", "claude-haiku-5-5", "", avail("claude-opus-5-6", "claude-haiku-5-5"), "", ""},
		{"opus", "", "", avail("claude-haiku-5-5"), "", ""}, // no exemption for the default
	} {
		sess := modelsSession(t, s, c.user, c.managed, "", "claude-opus-5-6")
		s.cfg.Agents.SubagentModel = c.conf
		got, alias := m.childModel(context.Background(), sess, map[string]string{ConfigModel: "claude-opus-5-6"}, c.call, c.def)
		if got != c.want {
			t.Errorf("call %q def %q conf %q with %s%s: %q, want %q", c.call, c.def, c.conf, c.user, c.managed, got, c.want)
		}
		if (alias != "") != (got == "claude-sonnet-5-6") {
			t.Errorf("call %q def %q: alias %q for %q", c.call, c.def, alias, got)
		}
	}
}

// A workflow agent's model follows the same rule.
func TestWorkflowAgentModelUnderPolicy(t *testing.T) {
	s := modelsSvc(t)
	m := &AgentsModule{s: s}
	list := avail("claude-opus-5-5", "claude-sonnet-4-6")
	for _, c := range []struct{ call, def, user, want string }{
		{"sonnet", "", "", "sonnet"},
		{"", "haiku", "", "haiku"},
		{"", "inherit", "", "claude-opus-5-5"},
		{"sonnet", "", list, "claude-sonnet-4-6"},
		{"", "sonnet", list, "claude-sonnet-4-6"},
		{"claude-haiku-5-5", "", list, "claude-opus-5-5"},
		{"", "", list, "claude-opus-5-5"},
	} {
		sess := modelsSession(t, s, c.user, "", "", "claude-opus-5-5")
		cfg := map[string]string{ConfigModel: "claude-opus-5-5"}
		m.workflowModel(context.Background(), sess, cfg, c.call, c.def)
		if cfg[ConfigModel] != c.want {
			t.Errorf("call %q def %q with %s: %q, want %q", c.call, c.def, c.user, cfg[ConfigModel], c.want)
		}
	}
}

// The small, fast model and a hook's own model: only deniedModels
// restricts them, to the session's model.
func TestHelperModelsUnderPolicy(t *testing.T) {
	s := modelsSvc(t)
	// The Anthropic API itself: behind a gateway a hook without a model
	// runs on the session's (TestHookDefaultModelBehindGateway).
	t.Setenv("_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL", "1")
	for _, c := range []struct{ model, user, managed, want string }{
		{"", avail("claude-opus-5-5"), "", "claude-haiku-5-5"},
		{"", "", denied("haiku"), "claude-opus-5-5"},
		{"claude-sonnet-5-5", "", "", "claude-sonnet-5-5"},
		{"claude-sonnet-5-5", avail("claude-opus-5-5"), "", "claude-sonnet-5-5"},
		{"claude-sonnet-5-5", "", denied("sonnet"), "claude-opus-5-5"},
		{"sonnet", "", denied("sonnet"), "claude-opus-5-5"},
	} {
		sess := modelsSession(t, s, c.user, c.managed, "", "claude-opus-5-5")
		if _, _, got, err := s.hookModel(context.Background(), sess.ID, c.model); err != nil || got != c.want {
			t.Errorf("%q with %s%s: %q %v, want %q", c.model, c.user, c.managed, got, err, c.want)
		}
	}
}

// A prompt hook without a model behind a gateway: the session's model,
// unless the environment names a small, fast one (Claude Code 2.1.354).
func TestHookDefaultModelBehindGateway(t *testing.T) {
	s := modelsSvc(t)
	sess := modelsSession(t, s, "", "", "", "claude-opus-5-5")
	for _, c := range []struct{ env, val, want string }{
		{"", "", "claude-opus-5-5"},
		{"ANTHROPIC_SMALL_FAST_MODEL", "claude-haiku-5-5", "claude-haiku-5-5"},
		{"ANTHROPIC_DEFAULT_HAIKU_MODEL", "my-haiku", "my-haiku"},
	} {
		t.Run(c.env, func(t *testing.T) {
			if c.env != "" {
				t.Setenv(c.env, c.val)
			}
			if _, _, got, err := s.hookModel(context.Background(), sess.ID, ""); err != nil || got != c.want {
				t.Fatalf("%q %v, want %q", got, err, c.want)
			}
		})
	}
}

// A hook's model on another provider: the provider's own aliases and
// model ids, without any model setting.
func TestHookModelOtherProvider(t *testing.T) {
	s := modelsSvc(t)
	sess := modelsSession(t, s, "", "", "gw", "gpt-6-luna")
	for model, want := range map[string]string{"opus": "gpt-6-terra", "gpt-5": "gpt-5", "sonnet": ""} {
		if _, _, got, err := s.hookModel(context.Background(), sess.ID, model); err != nil || got != want {
			t.Errorf("%s: %q %v, want %q", model, got, err, want)
		}
	}
}

// opusplan and haiku in plan mode.
func TestPlanModelUnderPolicy(t *testing.T) {
	s := modelsSvc(t)
	for _, c := range []struct{ alias, plan, user, managed, want string }{
		{"opusplan", "claude-opus-5-6", avail("sonnet"), "", ""},
		{"opusplan", "claude-opus-5-6", avail("sonnet", "claude-opus-4-8"), "", "claude-opus-4-8"},
		{"opusplan", "claude-opus-5-6", "", denied("claude-opus-5-6"), "claude-opus-5-5"},
		{"haiku", "claude-sonnet-5-6", avail("haiku"), "", ""},
		{"haiku", "claude-sonnet-5-6", avail("haiku", "claude-sonnet-4-6"), "", "claude-sonnet-4-6"},
		{"haiku", "claude-sonnet-5-6", "", "", "claude-sonnet-5-6"},
	} {
		sess := modelsSession(t, s, c.user, c.managed, "", c.alias)
		if got := s.AllowedPlanModel(sess, "anthropic", c.alias, c.plan); got != c.want {
			t.Errorf("%s with %s%s: %q, want %q", c.alias, c.user, c.managed, got, c.want)
		}
	}
}

// Another provider's default follows the same settings with its own
// models, and nothing changes without them.
func TestOtherProviderUnderPolicy(t *testing.T) {
	s := modelsSvc(t)
	for _, c := range []struct{ user, managed, model, want string }{
		{"", "", "", "gpt-6-luna"},
		{"", "", "opus", "opus"},
		{avail("gpt-5"), "", "", "gpt-6-luna"},
		{enforced("claude-sonnet-5-5", "gpt-5"), "", "", "gpt-5"},
		{enforced("gpt-6-terra"), "", "", "gpt-6-terra"},
		{"", denied("gpt-6-luna"), "", "gpt-6-terra"},
		{avail("gpt-6-terra"), "", "opus", "opus"},
		{avail("gpt-5"), "", "opus", "gpt-6-luna"},
	} {
		sess := modelsSession(t, s, c.user, c.managed, "gw", c.model)
		if p, got := s.ModelSelection(sess); p != "gw" || got != c.want {
			t.Errorf("%q with %s%s: %s/%s, want %q", c.model, c.user, c.managed, p, got, c.want)
		}
	}
}
