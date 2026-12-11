package main

import (
	"context"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/tui/app"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// firstRun asks the daemon whether a model provider is configured. It
// returns the first-run notice when the daemon's default provider is the
// "unconfigured" placeholder (docs/protocol/models.md), and "" otherwise,
// including for daemons without model.list. noKey is the notice shown
// when the default provider has no API key anywhere (AUTH-05); it does
// not stop -p, whose request then fails with the same explanation (a
// project's settings env may still supply the key).
func firstRun(ctx context.Context, link daemonlink.Link, home string) (setup, noKey string) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var res struct {
		Default struct {
			Provider string `json:"provider"`
		} `json:"default"`
		Providers []struct {
			Name       string `json:"name"`
			Type       string `json:"type"`
			AuthEnv    string `json:"auth_env"`
			KeyProblem string `json:"key_problem"`
		} `json:"providers"`
	}
	if err := link.Call(ctx, "model.list", map[string]any{}, &res); err != nil {
		return "", ""
	}
	for _, p := range res.Providers {
		if p.Name != res.Default.Provider {
			continue
		}
		if p.Type == config.ProviderTypeUnconfigured {
			return app.FirstRunNotice(term.HomeRel(config.DefaultPath(), home)), ""
		}
		if p.KeyProblem == "missing" {
			return "", app.NoKeyNotice(p.Name, p.AuthEnv)
		}
	}
	return "", ""
}
