package transcript

import "sync/atomic"

// Mods seam (mods area 5): a mod's drawing of a transcript site
// (Welcome; Placed rows are an item type of their own) arrives after the
// frame that asked for it, so the transcript is told to draw again.

// WelcomeOverride, when set and ok, draws the welcome header in place of
// the logo block (a mod's Welcome site, Claude Code 2.1.339 capture 53).
var WelcomeOverride func(w int) ([]string, bool)

var modsGen atomic.Uint64

// RedrawMods drops the cached rows a mod's drawing may change.
func RedrawMods() {
	modsGen.Add(1)
	hlGen.Add(1)
}

func welcomeOverride(w int) ([]string, bool) {
	if WelcomeOverride == nil {
		return nil, false
	}
	return WelcomeOverride(w)
}
