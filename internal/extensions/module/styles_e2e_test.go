package extmodule_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

// fullEnv starts a daemon with every registered module (the workspace
// module owns output styles, the agents module owns subagents) and a
// private user extension directory.
func fullEnv(t *testing.T, files map[string]string, configure func(*config.Config)) *env {
	t.Helper()
	e := &env{t: t, user: t.TempDir(), ws: t.TempDir(), trust: &trustStub{paths: map[string]bool{}}}
	for p, content := range files {
		e.write(p, content)
	}
	e.d = daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Extensions.UserDir = e.user
		if configure != nil {
			configure(c)
		}
	}})
	e.c = e.d.Client(t)
	return e
}

// TestPluginOutputStyles: the output styles of an enabled plugin are
// listed as "<plugin>:<name>" (source "plugin"), selectable, injected
// into the system prompt, and gone when the plugin is disabled (EXT-12,
// EXT-13).
func TestPluginOutputStyles(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, map[string]string{
		"~/plugins/poet/plugin.json":            `{"name":"poet"}`,
		"~/plugins/poet/output-styles/haiku.md": "---\nname: Haiku\ndescription: Seventeen syllables\n---\nAnswer in HAIKU-MARKER form.\n",
		"~/plugins/poet/output-styles/keep.md":  "---\nkeep-coding-instructions: true\n---\nKEEP-MARKER\n",
	}, nil)
	ctx := context.Background()
	sid := e.session(e.c, "admin")

	find := func() map[string]client.OutputStyle {
		l, err := e.c.OutputStyleList(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]client.OutputStyle{}
		for _, s := range l.Styles {
			out[s.Name] = s
		}
		return out
	}
	if _, ok := find()["poet:Haiku"]; ok {
		t.Fatal("a disabled plugin must not provide styles")
	}
	if _, err := e.c.SetOutputStyle(ctx, sid, "poet:Haiku"); rpcCode(err) != -32602 {
		t.Fatalf("selecting a style of a disabled plugin: %v", err)
	}
	if _, err := e.c.PluginEnable(ctx, client.PluginEnableOptions{SessionID: sid, Name: "poet", Scope: "user"}); err != nil {
		t.Fatal(err)
	}
	styles := find()
	h := styles["poet:Haiku"]
	if h.Source != "plugin" || h.Plugin != "poet" || h.Description != "Seventeen syllables" || h.KeepCodingInstructions ||
		h.Path != filepath.Join(e.user, "plugins", "poet", "output-styles", "haiku.md") {
		t.Fatalf("plugin style = %+v (all %+v)", h, styles)
	}
	if k := styles["poet:keep"]; k.Source != "plugin" || !k.KeepCodingInstructions {
		t.Fatalf("poet:keep = %+v", k)
	}

	system := func(input string) string {
		e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"ok"}})
		if tr := e.run(e.c, sid, input); tr.Status != "COMPLETED" {
			t.Fatalf("turn %s", tr.Status)
		}
		// The system prompt, then the call's notices (Claude Code puts the
		// style's instructions in a system message).
		reqs := e.d.Fake().Requests()
		req := reqs[len(reqs)-1]
		out := req.System
		for i := len(req.Messages) - 1; i >= 0; i-- {
			if req.Messages[i].Role == providers.RoleSystem {
				out += "\n" + req.Messages[i].Text()
				break
			}
		}
		return out
	}
	if _, err := e.c.SetOutputStyle(ctx, sid, "poet:haiku"); err != nil {
		t.Fatal(err)
	}
	sys := system("one")
	if !strings.Contains(sys, "# Output Style: poet:Haiku") || !strings.Contains(sys, "HAIKU-MARKER") ||
		!strings.Contains(sys, ccprompt.OpeningOutputStyle) {
		t.Fatalf("system prompt with the plugin style:\n%s", sys)
	}
	if _, err := e.c.SetOutputStyle(ctx, sid, "poet:keep"); err != nil {
		t.Fatal(err)
	}
	if sys := system("two"); !strings.Contains(sys, "KEEP-MARKER") || !strings.Contains(sys, ccprompt.OpeningOutputStyle) {
		t.Fatalf("keep-coding-instructions plugin style:\n%s", sys)
	}

	if _, err := e.c.PluginDisable(ctx, sid, "poet", "user"); err != nil {
		t.Fatal(err)
	}
	l, err := e.c.OutputStyleList(ctx, sid)
	if err != nil || !l.CurrentMissing {
		t.Fatalf("after disable the current style is missing: %+v %v", l, err)
	}
	if sys := system("three"); strings.Contains(sys, "KEEP-MARKER") {
		t.Fatalf("a disabled plugin's style must not be injected:\n%s", sys)
	}
}
