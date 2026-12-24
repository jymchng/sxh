package agents_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/teammode"
)

func (h *harness) config(sessionID string) map[string]string {
	h.t.Helper()
	sess, err := h.d.App.SessionGet(h.ctx, sessionID)
	if err != nil {
		h.t.Fatal(err)
	}
	return sess.Config
}

func (h *harness) waitMode(sessionID, want string) {
	h.t.Helper()
	h.eventually("mode "+want+" of "+sessionID, func() bool { return h.config(sessionID)["permission_mode"] == want })
	if m := h.mode(sessionID); m != want {
		h.t.Fatalf("mode in force %q, want %q", m, want)
	}
}

// AGENT-16 (Claude Code 2.1.337, bundle functions Jto, ZVs, Wy, Bzn): a
// teammate follows its lead's later acceptEdits, auto or
// bypassPermissions mode; its own mode comes back when the lead leaves
// such a mode. A mode a person picks for it holds while the lead's mode
// covers it. A prompt of the teammate that waits is judged again under
// the mode it follows.
func TestAgentTeamsModeFollowsLead(t *testing.T) {
	h := start(t, teamsOn, func(c *config.Config) { c.Permissions.AllowBypass = true })
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "lead", Match: "^launch$", Steps: []fake.ScriptStep{
			calls(spawnCall("c1", "mate", "Wait", "HOLD wait for instructions")), text("spawned"),
		}},
		{Name: "nudge", Match: "^nudge$", Steps: []fake.ScriptStep{
			calls(messageCall("n1", "mate", "write now", "WRITENOW write the file")), text("nudged"),
		}},
		{Name: "mate", Match: `^<teammate-message teammate_id="team-lead" summary="Wait">`, Steps: []fake.ScriptStep{text("ready")}},
		{Name: "matewrite", Match: `WRITENOW`, Steps: []fake.ScriptStep{
			calls(toolCall("w1", "Write", map[string]any{"file_path": "followed.txt", "content": "ok\n"})), text("written"),
		}},
		{Name: "peer", Match: "^Another Claude session sent a message:", Steps: []fake.ScriptStep{text("ack")}, Then: "repeat_last"},
	}})
	sid := h.session("lead", "controller")
	h.waitTurn(sid, h.submit(sid, "launch"), "COMPLETED")
	h.req("mate", 0)
	mate := h.children(sid)[0]
	h.eventually("teammate idle", func() bool { return strings.Contains(h.peerText(), `"type":"idle_notification"`) })
	if cfg := h.config(mate); cfg[teammode.KeyOwn] != "default" || cfg[teammode.KeyLead] != "default" || cfg[teammode.KeyPicked] != "" || h.mode(mate) != "default" {
		t.Fatalf("a new teammate's mode keys: %v", cfg)
	}

	// The lead's later mode is followed, and left again.
	h.setMode(sid, "acceptEdits")
	h.waitMode(mate, "acceptEdits")
	if cfg := h.config(mate); cfg[teammode.KeyOwn] != "default" || cfg[teammode.KeyLead] != "acceptEdits" {
		t.Fatalf("following keeps the own mode: %v", cfg)
	}
	evs := h.events(mate, "session.config_changed")
	if by := payload(evs[len(evs)-1])["by"]; by != "team-lead" {
		t.Fatalf("the daemon's change is by %v", by)
	}
	h.setMode(sid, "plan") // plan is not followed
	h.waitMode(mate, "default")
	h.setMode(sid, "default")
	h.eventually("lead mode stored", func() bool { return h.config(mate)[teammode.KeyLead] == "default" })

	// No client sets the daemon's keys.
	if err := h.c.Do(h.ctx, "session.configure", map[string]any{"session_id": mate, teammode.KeyOwn: "bypassPermissions"}, nil); err == nil {
		t.Fatal("a client set teammate_own_mode")
	}

	// A person's pick within the lead's mode holds; one beyond it does
	// not, and comes into force when the lead stops being followed.
	h.setMode(sid, "bypassPermissions")
	h.waitMode(mate, "bypassPermissions")
	h.setMode(mate, "acceptEdits")
	h.waitMode(mate, "acceptEdits")
	if cfg := h.config(mate); cfg[teammode.KeyOwn] != "acceptEdits" || cfg[teammode.KeyPicked] != "true" {
		t.Fatalf("a person's pick: %v", cfg)
	}
	h.setMode(sid, "default")
	h.eventually("lead mode stored", func() bool { return h.config(mate)[teammode.KeyLead] == "default" })
	h.waitMode(mate, "acceptEdits")
	h.setMode(sid, "acceptEdits")
	h.eventually("lead mode stored", func() bool { return h.config(mate)[teammode.KeyLead] == "acceptEdits" })
	h.setMode(mate, "default")
	h.waitMode(mate, "default") // picked, and within acceptEdits
	h.setMode(mate, "bypassPermissions")
	if cfg := h.config(mate); cfg[teammode.KeyOwn] != "bypassPermissions" || cfg["permission_mode"] != "acceptEdits" {
		t.Fatalf("a pick beyond the lead's mode: %v", cfg)
	}
	h.setMode(sid, "default")
	h.waitMode(mate, "bypassPermissions")

	// A waiting prompt is judged again under the followed mode. Choosing
	// the lead's own mode is not a pick: the teammate follows again.
	h.setMode(mate, "default")
	h.waitMode(mate, "default")
	if cfg := h.config(mate); cfg[teammode.KeyPicked] != "" {
		t.Fatalf("the lead's mode is not a pick: %v", cfg)
	}
	h.waitTurn(sid, h.submitIdle(sid, "nudge"), "COMPLETED")
	h.eventually("the teammate's prompt", func() bool { return len(h.events(mate, "permission.requested")) == 1 })
	h.setMode(sid, "acceptEdits")
	h.waitMode(mate, "acceptEdits")
	h.eventually("the write ran", func() bool {
		_, err := os.Stat(filepath.Join(h.ws, "followed.txt"))
		return err == nil
	})
}
