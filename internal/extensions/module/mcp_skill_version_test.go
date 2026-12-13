package extmodule

import (
	"context"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/tools"
)

// OWN-045 (Claude Code `Zgc`): in a Skill call, the version served at
// load must be the one the call's permission check saw; a load outside a
// call is not checked here.
func TestCheckMCPSkillVersion(t *testing.T) {
	m := &Module{}
	entry := mcp.SkillEntry{URI: "skill://sk/greet/SKILL.md", Files: []mcp.SkillFile{{URI: "skill://sk/greet/SKILL.md", Digest: "sha256:" + strings.Repeat("a", 64)}}}
	ctx := tools.WithCall(context.Background(), tools.CallContext{SessionID: "s1", CallID: "c1"})
	m.checkedSkills.put("s1\x00c1", mcp.SkillVersion("sk", entry))
	if err := m.checkMCPSkillVersion(ctx, "sk:greet", "sk", entry); err != nil {
		t.Fatalf("same version: %v", err)
	}
	changed := entry
	changed.Files = []mcp.SkillFile{{URI: entry.URI, Digest: "sha256:" + strings.Repeat("b", 64)}}
	want := `The skill "sk:greet" from an MCP server was not loaded, because sxh could not confirm that the version that the server serves now was approved. Use the Skill tool once more. If the skill is refused again, stop and tell the user.`
	if err := m.checkMCPSkillVersion(ctx, "sk:greet", "sk", changed); err == nil || err.Error() != want {
		t.Fatalf("changed version: %v", err)
	}
	other := tools.WithCall(context.Background(), tools.CallContext{SessionID: "s1", CallID: "c2"})
	if err := m.checkMCPSkillVersion(other, "sk:greet", "sk", entry); err == nil {
		t.Fatal("a call whose check saw no version loaded the skill")
	}
	if err := m.checkMCPSkillVersion(context.Background(), "sk:greet", "sk", changed); err != nil {
		t.Fatalf("outside a call: %v", err)
	}
}

// The server-wide rule Skill(mcp__<server>__*) exists for a server of
// the user, local, enterprise or managed scope whose rule no other
// server shares (Claude Code `Wfa`).
func TestMCPSkillServerRule(t *testing.T) {
	snap := &snapshot{servers: []serverEntry{
		{cfg: mcp.ServerConfig{Name: "docs", Scope: mcp.ScopeUser}},
		{cfg: mcp.ServerConfig{Name: "proj", Scope: mcp.ScopeProject}},
		{cfg: mcp.ServerConfig{Name: "a.b", Scope: mcp.ScopeLocal}},
		{cfg: mcp.ServerConfig{Name: "a_b", Scope: mcp.ScopeUser}},
		{cfg: mcp.ServerConfig{Name: "plug", Scope: mcp.ScopeUser, Plugin: "p"}},
	}}
	for server, want := range map[string]string{"docs": "mcp__docs__*", "proj": "", "a.b": "", "a_b": "", "plug": "", "none": ""} {
		if got := mcpSkillServerRule(snap, server); got != want {
			t.Errorf("%s: %q, want %q", server, got, want)
		}
	}
}
