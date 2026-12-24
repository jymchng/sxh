package application

import (
	"context"
	"errors"
	"testing"

	"github.com/sxh-io/sxh/internal/mods/host"
	"github.com/sxh-io/sxh/internal/settings"
)

// forceHotReloadPrompt is one of the guard's managed options
// (docs/mods/sxh-plan.md §6.1 decision 6; Claude Code 2.1.337: on for
// any value but false, read from managed settings only).
func TestModsGuardReadsForceHotReloadPrompt(t *testing.T) {
	snap := func(scope settings.Scope, opt any) *settings.Snapshot {
		tree := map[string]any{"pluginConfigs": map[string]any{host.GuardID: map[string]any{"options": map[string]any{"forceHotReloadPrompt": opt}}}}
		return &settings.Snapshot{Files: []settings.FileInfo{{File: &settings.File{Scope: scope, Path: "/etc/sxh/managed-settings.json", Exists: true, Tree: tree}, Loaded: true}}}
	}
	for _, tc := range []struct {
		scope settings.Scope
		opt   any
		want  bool
	}{
		{settings.ScopeManaged, true, true},
		{settings.ScopeManaged, "yes", true},
		{settings.ScopeManaged, false, false},
		{settings.ScopeManaged, nil, false},
		{settings.ScopeUser, true, false}, // a person's settings do not set it
	} {
		g, _ := modsGuard(snap(tc.scope, tc.opt), "")
		if got := g != nil && g.ForceHotReloadPrompt; got != tc.want {
			t.Errorf("%s %v: ForceHotReloadPrompt = %v, want %v", tc.scope, tc.opt, got, tc.want)
		}
	}
}

// The organization's question is asked once: "Not now" stands for the
// running session, a stored "Turn them on" is not asked again, and a
// question nobody answered is asked again at the next load.
func TestConfirmHotReloadAsksOnce(t *testing.T) {
	ctx := context.Background()
	ready := make(chan struct{})
	asked := 0
	answer, fail := host.GuardNotNow, error(nil)
	r := &modRoot{ready: ready}
	r.askForce = func(context.Context) (string, error) { asked++; return answer, fail }
	if got := r.confirmHotReload(ctx); got != "" || asked != 0 {
		t.Fatalf("while the mods open: %q, asked %d", got, asked)
	}
	close(ready)
	fail = errors.New("no AskUserQuestion here")
	if got := r.confirmHotReload(ctx); got != "" || asked != 1 {
		t.Fatalf("nobody answered: %q, asked %d", got, asked)
	}
	fail = nil
	for i := 0; i < 2; i++ {
		if got := r.confirmHotReload(ctx); got != host.GuardNotNow || asked != 2 {
			t.Fatalf("Not now: %q, asked %d", got, asked)
		}
	}
	stored := &modRoot{ready: ready, forceYes: true}
	stored.askForce = func(context.Context) (string, error) { t.Fatal("asked although yes is stored"); return "", nil }
	if got := stored.confirmHotReload(ctx); got != host.GuardTurnOn {
		t.Fatalf("stored yes: %q", got)
	}
}
