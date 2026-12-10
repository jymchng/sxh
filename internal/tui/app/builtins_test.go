package app

import (
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/prefs"
)

// MOD-57: the built-ins the terminal draws natively follow their
// enabledPlugins entries (on by default).
func TestBuiltinPluginsSwitch(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	if !f.m.tipsEnabled() || f.m.plainVerbs() || !f.m.builtinOn(builtinTitleMark) {
		t.Fatal("built-ins are on by default")
	}
	for _, id := range []string{builtinSpinnerTips, builtinVerbs, builtinTitleMark, builtinTerminalProgress, builtinDiff} {
		f.m.prefs = f.m.prefs.With(prefs.U("enabledPlugins", id), false)
	}
	if f.m.tipsEnabled() || !f.m.plainVerbs() || f.m.builtinOn(builtinTitleMark) || f.m.builtinOn(builtinDiff) {
		t.Fatal("a built-in turned off still runs")
	}
	f.m.o.Progress = true
	if f.m.progressBar() != nil {
		t.Fatal("terminal progress drawn while its built-in is off")
	}
}
