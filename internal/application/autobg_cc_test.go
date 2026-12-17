package application

import (
	"testing"
	"time"
)

// BG-07: Claude Code moves a foreground command to the background at
// its timeout by default, a command that starts with sleep included
// (2.1.349); negative (or CLAUDE_CODE_DISABLE_BACKGROUND_TASKS) turns it off.
func TestAutoBackgroundAtTimeoutByDefault(t *testing.T) {
	def := procShellRunner{defaultTimeout: 2 * time.Minute}
	if got := def.autoBackgroundAfter(0); got != 2*time.Minute {
		t.Fatalf("default at the default timeout: %v", got)
	}
	if got := def.autoBackgroundAfter(30 * time.Second); got != 30*time.Second {
		t.Fatalf("default at the call's timeout: %v", got)
	}
	if got := (procShellRunner{autoAfter: -1, defaultTimeout: time.Minute}).autoBackgroundAfter(0); got != 0 {
		t.Fatalf("off: %v", got)
	}
	if got := (procShellRunner{autoAfter: 10 * time.Second, defaultTimeout: time.Minute}).autoBackgroundAfter(0); got != 10*time.Second {
		t.Fatalf("configured: %v", got)
	}
}
