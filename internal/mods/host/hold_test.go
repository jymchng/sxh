package host

import (
	"context"
	"testing"
)

// TestHoldKeepsModuleOut (OWN-120): a module the configured hold names
// does not load or reload, with the hold's reason (Claude Code 2.1.337
// `gbt`/`qZ`: the hold under CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG); the
// built-in mods are never asked about.
func TestHoldKeepsModuleOut(t *testing.T) {
	s := &sink{}
	asked := map[string]bool{}
	h := New(Config{Session: SessionInfo{ID: "s1", Cwd: "/w", Surface: "terminal", IsInteractive: true, ConfigDir: t.TempDir()}, Sink: s,
		Hold: func(sp ModSpec) string {
			asked[sp.Name] = true
			if sp.Name == "free" {
				return ""
			}
			return HoldPersonal
		}})
	t.Cleanup(h.Close)
	dir := t.TempDir()
	mine := writeMod(t, dir, "mine", "register.ts", guardProbeMod)
	free := writeMod(t, dir, "free", "register.ts", guardProbeMod)
	built := writeMod(t, dir, "built", "register.ts", guardProbeMod)
	built.Tier, built.Source = TierBuiltin, SourceBuiltin
	fails := h.Load(context.Background(), []ModSpec{mine, free, built})
	if len(fails) != 1 || fails[0].Name != "mine" || fails[0].Reason != "not verified as turned on by you or installed by your organization (CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG)" {
		t.Fatalf("fails = %+v", fails)
	}
	if h.Mod("mine") != nil || h.Mod("free") == nil || h.Mod("built") == nil {
		t.Fatal("only the held mod is left out")
	}
	if asked["built"] {
		t.Error("the hold was asked about a built-in mod")
	}
	if h.Reload(context.Background(), mine) || h.Mod("mine") != nil {
		t.Error("a reload brought the held mod in")
	}
	if idle := h.NotRunning(); len(idle) != 1 || idle[0].Name != "mine" || idle[0].Reason != HoldPersonal {
		t.Errorf("NotRunning = %+v", idle)
	}
}
