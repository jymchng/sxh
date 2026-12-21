package extmodule_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/settings"
)

// TestDisableDirectMcpSkillsManaged (D353-01): disableDirectMcpSkills
// true in the managed settings lists no skill of a connected MCP server
// (its tools stay); in the user settings it has no effect.
func TestDisableDirectMcpSkillsManaged(t *testing.T) {
	for _, tc := range []struct {
		name, managed, user string
		want                bool
	}{
		{"managed", `{"disableDirectMcpSkills": true}`, `{}`, false},
		{"user only", `{}`, `{"disableDirectMcpSkills": true}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			managed := filepath.Join(dir, "managed-settings.json")
			user := filepath.Join(dir, "user-settings.json")
			writeFile(t, managed, tc.managed)
			writeFile(t, user, tc.user)
			t.Setenv(settings.EnvManagedFile, managed)
			t.Setenv(settings.EnvUserFile, user)
			e := fullEnv(t, nil, func(c *config.Config) {
				c.MCP.Servers = map[string]config.MCPServer{"sk": modernServerConfig("modern,skills")}
				c.MCP.Blocking = true
				allowMCP(c)
			})
			sid := e.session(e.c, "admin")
			e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"ok"}})
			if got := e.run(e.c, sid, "hello"); got.Status != "COMPLETED" {
				t.Fatalf("first turn = %+v", got)
			}
			waitFor(t, "the server connected with its tools", func() bool {
				s := mcpServerOf(e, sid, "sk")
				return s.Status == "connected" && len(s.Tools) > 0
			})
			has := func() bool {
				l, err := e.c.SkillsList(context.Background(), sid)
				if err != nil {
					return false
				}
				for _, sk := range l.Skills {
					if sk.Name == "sk:greet-user" {
						return true
					}
				}
				return false
			}
			if tc.want {
				waitFor(t, "the MCP skill in the listing", has)
			} else if has() {
				t.Fatal("the MCP skill is listed although the managed settings turn MCP skills off")
			}
		})
	}
}
