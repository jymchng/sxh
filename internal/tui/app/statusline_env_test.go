package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// ENV-04: the statusLine command runs with the session's variables the
// daemon gives for it (session.child_env, place "statusline"): Claude
// Code 2.1.341 sets them for its statusLine command.
func TestStatuslineCommandGetsSessionEnv(t *testing.T) {
	out := filepath.Join(t.TempDir(), "env.txt")
	cfg, _ := json.Marshal(map[string]any{"statusLine": map[string]any{"type": "command",
		"command": `printf '%s|%s|%s|%s\n' "$CLAUDE_CODE_SESSION_ID" "$AI_AGENT" "$CLAUDE_CODE_ENTRYPOINT" "$CLAUDE_PID" > ` + out + "; echo ready"}})
	f := cfgFixture(t, map[string]string{"settings.json": string(cfg)}, func(l *daemonlink.FakeLink) {
		scriptModels(l)
		l.Caps.Methods["session.child_env"] = true
		l.Respond("session.child_env", map[string]any{"session_id": "ses-1", "place": "statusline", "env": map[string]string{
			"CLAUDE_CODE_SESSION_ID": "ses-1", "AI_AGENT": "sxh_0-1-0_harness", "CLAUDE_CODE_ENTRYPOINT": "cli", "CLAUDE_PID": "4242",
		}})
	}, "model_switch")
	f.mustContain("ready")
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(raw)); got != "ses-1|sxh_0-1-0_harness|cli|4242" {
		t.Fatalf("statusLine env = %q", got)
	}
	calls := f.link.CallsTo("session.child_env")
	if len(calls) == 0 {
		t.Fatal("session.child_env not asked")
	}
	b, _ := json.Marshal(calls[0])
	if !strings.Contains(string(b), `"place":"statusline"`) || !strings.Contains(string(b), `"session_id":"ses-1"`) {
		t.Fatalf("session.child_env params = %s", b)
	}
}
