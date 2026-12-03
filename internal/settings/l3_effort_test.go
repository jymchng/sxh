package settings_test

import (
	"context"
	"testing"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/pkg/client"
)

// CFG-10: effort persistence, caps and precedence, resolved by the daemon
// and reported by model.list with its source.
func TestL3EffortPrecedenceAndCaps(t *testing.T) {
	e := start(t, func(c *config.Config) {
		yes := true
		p := c.Providers.Registry["fake"]
		p.Models = append(p.Models, config.ModelConfig{ID: "big-model", SupportsEffort: &yes}, config.ModelConfig{ID: "small-model", SupportsEffort: &yes})
		c.Providers.Registry["fake"] = p
	})
	ctx := context.Background()
	c := e.d.Client(t)
	sid := e.session(t, c, "admin")
	if _, err := c.SessionConfigure(ctx, sid, client.ConfigureOptions{Model: client.String("big-model")}); err != nil {
		t.Fatal(err)
	}
	report := func() *client.SessionModel {
		t.Helper()
		ml, err := c.ModelList(ctx, sid)
		if err != nil || ml.Session == nil {
			t.Fatalf("model.list: %v %+v", err, ml)
		}
		return ml.Session
	}
	sent := func() string {
		t.Helper()
		e.d.Fake().SetSteps(say("ok"))
		e.run(t, c, sid, "go", "COMPLETED")
		reqs := e.d.Fake().Requests()
		return reqs[len(reqs)-1].Effort
	}
	waitEffort := func(what, level, source string) {
		t.Helper()
		waitFor(t, what, func() bool {
			s := report()
			return s.Effort == level && s.EffortSource == source
		})
	}

	// No setting: the model's default, nothing sent.
	if s := report(); s.Effort != "" || s.EffortSource != "default" {
		t.Fatalf("default: %+v", s)
	}
	// Saved global, then saved per model (which wins).
	put(t, e.user, `{"effortLevel": "medium"}`)
	waitEffort("effortLevel", "medium", "settings")
	put(t, e.user, `{"effortLevel": "medium", "modelSettings": {"big-model": {"effortLevel": "xhigh"}, "small-model": {"effortLevel": "low"}}}`)
	waitEffort("modelSettings", "xhigh", "model_settings")
	if got := sent(); got != "xhigh" {
		t.Fatalf("sent %q, want the per-model default", got)
	}
	// The session pick wins over both saved defaults.
	if _, err := c.SessionConfigure(ctx, sid, client.ConfigureOptions{Effort: client.String("high")}); err != nil {
		t.Fatal(err)
	}
	waitEffort("session pick", "high", "session")
	// The environment wins over the session pick.
	t.Setenv(application.EnvEffortLevel, "max")
	waitEffort("SXH_EFFORT_LEVEL", "max", "env")
	if got := sent(); got != "max" {
		t.Fatalf("sent %q, want the environment's level", got)
	}
	// The cap clamps every source: top-level maxEffortLevel...
	put(t, e.managed, `{"maxEffortLevel": "high"}`)
	waitFor(t, "the top-level cap", func() bool { s := report(); return s.Effort == "high" && s.EffortCap == "high" && s.EffortCapped })
	if got := sent(); got != "high" {
		t.Fatalf("sent %q, want the capped level", got)
	}
	// ...a per-model cap replaces it within one file, "max" exempts the
	// model in that file, and across files the lowest cap wins.
	put(t, e.managed, `{"maxEffortLevel": "low", "modelSettings": {"big-model": {"maxEffortLevel": "max"}}}`)
	waitFor(t, "the per-model exemption", func() bool { s := report(); return s.Effort == "max" && s.EffortCap == "" && !s.EffortCapped })
	put(t, e.user, `{"maxEffortLevel": "medium"}`)
	waitFor(t, "the lowest cap across files", func() bool { s := report(); return s.Effort == "medium" && s.EffortCap == "medium" })
	// Without the environment the session pick is capped too.
	t.Setenv(application.EnvEffortLevel, "")
	waitFor(t, "the capped session pick", func() bool {
		s := report()
		return s.Effort == "medium" && s.EffortSource == "session" && s.EffortCapped
	})
	if got := sent(); got != "medium" {
		t.Fatalf("sent %q, want the capped session pick", got)
	}
}
