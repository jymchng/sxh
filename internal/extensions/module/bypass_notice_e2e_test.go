package extmodule_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// The paragraph on working through Bash is told in bypass permissions
// mode too, once, and stands in auto mode after it; leaving auto mode
// takes it back. The Bash text stays what the first request had
// (Claude Code 2.1.354, live, zbp, zbq and zbr).
func TestBypassModeNotice(t *testing.T) {
	t.Parallel()
	const head, auto, exit = "While bypass permissions mode is active:", "While auto mode is active:", "## Exited Auto Mode"
	ctx := context.Background()
	avoid := func(r providers.Request) bool {
		for _, d := range r.Tools {
			if d.Name == "Bash" {
				return strings.Contains(d.Description, "Avoid using this tool to run")
			}
		}
		t.Fatal("no Bash")
		return false
	}
	for _, c := range []struct {
		modes []string
		want  []string // heads the last request has
		avoid bool
	}{
		{[]string{"bypassPermissions", "auto", "default", "bypassPermissions"}, []string{head, exit, head}, false},
		{[]string{"bypassPermissions", "default", "bypassPermissions"}, []string{head}, false},
		{[]string{"default", "auto"}, []string{auto}, true},
	} {
		e := fullEnv(t, nil, func(c *config.Config) { c.Permissions.AllowBypass = true })
		e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{Name: "main", Match: ".*", Then: "repeat_last", Steps: []fake.ScriptStep{{Text: []string{"ok"}}}}}})
		sid := e.session(e.c, "admin")
		model := "claude-opus-5-6"
		if _, err := e.c.SessionConfigure(ctx, sid, client.ConfigureOptions{Model: &model}); err != nil {
			t.Fatal(err)
		}
		for _, mode := range c.modes {
			if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "permission_mode": mode}, nil); err != nil {
				t.Fatal(err)
			}
			if tr := e.run(e.c, sid, "go"); tr.Status != "COMPLETED" {
				t.Fatalf("turn = %+v", tr)
			}
		}
		reqs := e.d.Fake().RequestsFor("main")
		txt := reqText(reqs[len(reqs)-1])
		var got []string
		for rest := txt; ; {
			at, which := -1, ""
			for _, h := range []string{head, auto, exit} {
				if i := strings.Index(rest, h); i >= 0 && (at < 0 || i < at) {
					at, which = i, h
				}
			}
			if at < 0 {
				break
			}
			got, rest = append(got, which), rest[at+len(which):]
		}
		if strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("%v: %q, want %q", c.modes, got, c.want)
		}
		for i, r := range reqs {
			if avoid(r) != c.avoid {
				t.Errorf("%v: Bash text of request %d changed", c.modes, i)
			}
		}
	}
}

// A subagent is told of the permission mode with its first tool results,
// not before (Claude Code 2.1.354, live, zfm_noagent, zpr_zpagent).
func TestSubagentPermissionModeNotice(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for mode, head := range map[string]string{"bypassPermissions": "While bypass permissions mode is active:", "auto": "While auto mode is active:"} {
		e := fullEnv(t, map[string]string{"a.txt": "x\n"}, func(c *config.Config) {
			c.Permissions.AllowBypass = true
			c.Permissions.Rules = append([]config.RuleConfig{{Tools: []string{"Agent"}, Effect: "allow"}}, c.Permissions.Rules...)
		})
		sid := e.headless(e.c, "admin")
		model := "claude-opus-5-6"
		if _, err := e.c.SessionConfigure(ctx, sid, client.ConfigureOptions{Model: &model}); err != nil {
			t.Fatal(err)
		}
		if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "permission_mode": mode}, nil); err != nil {
			t.Fatal(err)
		}
		args, _ := json.Marshal(map[string]any{"description": "d", "prompt": "CHILD", "subagent_type": "general-purpose", "run_in_background": false, "model": "opus"})
		read, _ := json.Marshal(map[string]any{"file_path": e.path("a.txt")})
		e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
			{Name: "check", Match: "<transcript>", Then: "repeat_last", Steps: []fake.ScriptStep{{Text: []string{"<severity>0</severity>"}}}},
			{Name: "main", Match: "^go$", Then: "repeat_last", Steps: []fake.ScriptStep{{ToolCalls: []fake.ToolCall{{ID: "a1", Name: "Agent", Args: args}}}, {Text: []string{"done"}}}},
			{Name: "child", Match: ".*", Then: "repeat_last", Steps: []fake.ScriptStep{{ToolCalls: []fake.ToolCall{{ID: "r1", Name: "Read", Args: read}}}, {Text: []string{"ok"}}}},
		}})
		e.run(e.c, sid, "go")
		var got []bool
		for _, r := range e.d.Fake().Requests() {
			if strings.HasPrefix(r.Messages[0].Text(), "CHILD") || strings.Contains(r.Messages[0].Text(), "\nCHILD") {
				got = append(got, strings.Contains(reqText(r), head))
			}
		}
		if len(got) < 2 || got[0] || !got[1] {
			t.Errorf("%s: the subagent's requests with the notice: %v, want it from the second on", mode, got)
		}
	}
}
