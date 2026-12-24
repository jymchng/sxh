package server

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sxh-io/sxh/internal/mods/host"
	"github.com/sxh-io/sxh/internal/mods/render"
	"github.com/sxh-io/sxh/pkg/client"
)

// MOD-60, MOD-61: the mods protocol end to end through the SDK, with a
// mod host wired to the session as area 3's seam does.
func TestModsRoutes(t *testing.T) {
	d := newTestDaemon(t)
	ctx := context.Background()
	unixT := NewUnixTransport(d.Srv, socketOf(d))
	if err := unixT.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unixT.Stop(context.Background()) })
	c, err := client.DialUnix(ctx, socketOf(d), client.Options{ClientID: "mods"})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	var caps struct {
		Features []string `json:"features"`
	}
	mustDo(t, c, ctx, "runtime.capabilities", nil, &caps)
	for _, f := range []string{client.FeatureMods, client.FeatureModsRender, client.FeatureModsClient} {
		if !slices.Contains(caps.Features, f) {
			t.Errorf("feature %s not advertised", f)
		}
	}
	var created map[string]any
	mustDo(t, c, ctx, "session.create", map[string]any{"name": "mods", "workspace_path": filepath.Join(d.Dir, "ws")}, &created)
	sid := created["id"].(string)
	mustDo(t, c, ctx, "session.attach", map[string]any{"session_id": sid, "client_id": "mods", "role": "controller"}, nil)

	l, err := c.ModsList(ctx, sid)
	if err != nil || l.Loaded {
		t.Fatalf("a session with no host: %+v %v", l, err)
	}
	// The built-in plugins are listed with their switches, also with no
	// host (docs/mods/interfaces.md §9.1, feature mods_builtins).
	if !slices.Contains(caps.Features, client.FeatureModsBuiltins) {
		t.Errorf("feature %s not advertised", client.FeatureModsBuiltins)
	}
	if len(l.Builtins) == 0 || l.Builtins[0].ID != "cc-plugin-example-prompts@builtin" || l.Builtins[0].Group != "Interface" || !l.Builtins[0].Enabled {
		t.Fatalf("builtins: %+v", l.Builtins)
	}
	if last := l.Builtins[len(l.Builtins)-1]; last.ID != "cc-plugin-plugin-authoring@builtin" || len(last.Parts) == 0 {
		t.Fatalf("the last built-in: %+v", last)
	}

	root := filepath.Join(t.TempDir(), "band")
	_ = os.MkdirAll(filepath.Join(root, "hooks"), 0o755)
	src := `export const register = (on) => {
  on('ui.render', { component: 'AbovePrompt' }, ($, e) => {
    const { Box, Button } = $.ui.resolve(e)
    return <Box><Button key="hi" label="Hi" onPress={() => $.ui.status('pressed')} /></Box>
  })
}`
	_ = os.WriteFile(filepath.Join(root, "hooks", "register.tsx"), []byte(src), 0o644)
	ui := render.NewSession(sid, d.App.Events(), nil, nil)
	h, fails := host.Sessions.Open(ctx, sid, host.Config{Session: host.SessionInfo{ID: sid, Surface: "terminal", IsInteractive: true, ConfigDir: d.Dir},
		Sink: ui.Sink(), OnStateSet: ui.OnStateSet, OnChange: ui.OnChange},
		[]host.ModSpec{{Name: "band", Root: root, Module: filepath.Join(root, "hooks", "register.tsx"), Source: host.SourcePluginDir}})
	if len(fails) > 0 {
		t.Fatal(fails[0])
	}
	ui.Bind(h)
	t.Cleanup(func() { host.Sessions.Close(context.Background(), sid, "exit"); ui.Close() })

	l, err = c.ModsList(ctx, sid)
	if err != nil || !l.Loaded || len(l.Mods) != 1 || len(l.Sites) != 1 || l.Sites[0].Component != "AbovePrompt" {
		t.Fatalf("list %+v %v", l, err)
	}
	r, err := c.ModsRender(ctx, client.ModsRenderParams{SessionID: sid, Component: "AbovePrompt", Plugin: "band", RequestID: "band"})
	if err != nil || r.Engine || r.Tree == nil || r.Tree.Children[0].Type != "Button" || r.Tree.Children[0].Plugin != "band" || r.Tree.Children[0].Key() != "hi" {
		t.Fatalf("render %+v %v", r, err)
	}
	res, err := c.ModsUIEvent(ctx, client.ModsUIEventParams{SessionID: sid, Kind: client.ModsUIPress, Plugin: "band", Component: "AbovePrompt", RequestID: "band", Element: "hi"})
	if err != nil || string(res.Result) != `{"element":"hi"}` {
		t.Fatalf("press %+v %v", res, err)
	}
	l, _ = c.ModsList(ctx, sid)
	if len(l.Statuses) != 1 || l.Statuses[0].Text != "pressed" {
		t.Fatalf("status after press %+v", l.Statuses)
	}
	if _, err := c.ModsUIEvent(ctx, client.ModsUIEventParams{SessionID: sid, Kind: client.ModsUIPress, Plugin: "band", Component: "AbovePrompt", RequestID: "band", Element: "nope"}); err == nil {
		t.Fatal("press on a key not drawn")
	}
	if err := c.ModsReply(ctx, sid, "mc_none", nil, ""); err == nil {
		t.Fatal("reply to no call was taken")
	}
	if _, err := c.ModsReload(ctx, sid, "band"); err != nil {
		t.Fatal(err)
	}
}
