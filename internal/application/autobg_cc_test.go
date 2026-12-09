package application

import (
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tools/builtin"
)

// BG-07: Claude Code moves a foreground command to the background at
// its timeout by default, except a command that starts with sleep;
// negative (or CLAUDE_CODE_DISABLE_BACKGROUND_TASKS) turns it off.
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
	for cmd, want := range map[string]bool{"sleep 5; make": true, "  sleep 1": true, "make && sleep 5": false, "sleepy": false, "": false} {
		if builtin.StartsWithSleep(cmd) != want {
			t.Errorf("StartsWithSleep(%q) != %v", cmd, want)
		}
	}
}
