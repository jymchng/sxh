package extmodule_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	extmodule "github.com/sxh-io/sxh/internal/extensions/module"
	"github.com/sxh-io/sxh/internal/interactions"
	"github.com/sxh-io/sxh/internal/mcp/mcptest"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

// TestMain lets the test binary act as the stdio MCP test server
// (mcptest.Command re-executes it with SXH_MCP_TEST_SERVER set).
func TestMain(m *testing.M) {
	mcptest.MaybeServeStdio()
	os.Exit(m.Run())
}

// trustStub is a stand-in for BE-A's "trust" module: a set of trusted
// workspace paths shared across daemon restarts.
type trustStub struct {
	mu    sync.Mutex
	paths map[string]bool
}

func (t *trustStub) Name() string                     { return extmodule.TrustModuleName }
func (t *trustStub) Init(*application.Services) error { return nil }
func (t *trustStub) Recover(context.Context) error    { return nil }
func (t *trustStub) Close(context.Context) error      { return nil }

func (t *trustStub) Trusted(_ context.Context, path string) (bool, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.paths[filepath.Clean(path)], nil
}

func (t *trustStub) trust(path string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.paths[filepath.Clean(path)] = true
}

// env is one test daemon with a user extension directory and a
// workspace.
type env struct {
	t     *testing.T
	d     *daemontest.Daemon
	c     *client.Client
	user  string // user extension directory
	ws    string // workspace
	trust *trustStub
}

type envOpts struct {
	// trusted marks the workspace trusted; noTrustModule runs without
	// any trust module at all.
	trusted       bool
	noTrustModule bool
	// interactions also runs the interactions module (elicitation).
	interactions bool
	configure    func(c *config.Config)
	// policyFile is the managed plugin policy file ("" = none).
	policyFile string
	// files are written before the daemon starts: path relative to the
	// workspace, or "~/" + path relative to the user directory.
	files map[string]string
	// modules are extra application modules (e.g. processes) to run.
	modules func() []application.Module
	// skillWatchPoll makes the skill folder watcher poll; module gets
	// the extensions module before it starts.
	skillWatchPoll bool
	module         func(*extmodule.Module)
}

// newEnv starts a daemon running only the core, the extensions module
// and (unless noTrustModule) the trust stub. Running without the other
// registered modules keeps the tests independent of other areas (and
// of the real trust module once it is linked).
func newEnv(t *testing.T, o envOpts) *env {
	t.Helper()
	e := &env{t: t, user: t.TempDir(), ws: t.TempDir(), trust: &trustStub{paths: map[string]bool{}}}
	for p, content := range o.files {
		e.write(p, content)
	}
	if o.trusted {
		e.trust.trust(e.ws)
	}
	e.d = daemontest.Start(t, daemontest.Options{
		NoRegisteredModules: true,
		Modules: func() []application.Module {
			ext := extmodule.New()
			ext.PolicyFile = o.policyFile
			// ~/.sxh.json and managed-mcp.json of the test, never the
			// developer's own.
			ext.Home = sxhhome.At(e.user)
			ext.ManagedMCPDir = filepath.Join(e.user, "managed")
			ext.SkillWatchPoll = o.skillWatchPoll
			if o.module != nil {
				o.module(ext)
			}
			mods := []application.Module{ext}
			if o.interactions {
				mods = append(mods, &interactions.Module{})
			}
			if !o.noTrustModule {
				mods = append(mods, e.trust)
			}
			if o.modules != nil {
				mods = append(mods, o.modules()...)
			}
			return mods
		},
		Configure: func(c *config.Config) {
			c.Extensions.UserDir = e.user
			// The tests call MCP tools directly: tool search (on by
			// default, as Claude Code's) is set off here and tested by
			// TestMCPToolSearch.
			c.MCP.ToolSearch = "false"
			if o.configure != nil {
				o.configure(c)
			}
		},
	})
	e.c = e.d.Client(t)
	return e
}

// path resolves a test file path ("~/x" is in the user directory).
func (e *env) path(p string) string {
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		return filepath.Join(e.user, rest)
	}
	return filepath.Join(e.ws, p)
}

func (e *env) write(p, content string) {
	e.t.Helper()
	full := e.path(p)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

// session creates a session on the workspace and attaches c with role.
func (e *env) session(c *client.Client, role string) string {
	e.t.Helper()
	ctx := context.Background()
	created, err := c.SessionCreate(ctx, "ext", e.ws, "")
	if err != nil {
		e.t.Fatal(err)
	}
	sid := created["id"].(string)
	if _, err := c.SessionAttach(ctx, sid, role); err != nil {
		e.t.Fatal(err)
	}
	return sid
}

// allowSkills lets the Skill tool load every skill without asking (one
// with allowed-tools or hooks asks).
func allowSkills(c *config.Config) {
	c.Permissions.Rules = append([]config.RuleConfig{{Tools: []string{"Skill"}, Effect: "allow"}}, c.Permissions.Rules...)
}

// headless is a session of sxh -p, where a forked skill the model calls
// runs in the foreground.
func (e *env) headless(c *client.Client, role string) string {
	e.t.Helper()
	sid := e.session(c, role)
	if err := c.Do(context.Background(), "session.configure", map[string]any{"session_id": sid, "entrypoint": "sdk-cli"}, nil); err != nil {
		e.t.Fatal(err)
	}
	return sid
}

// run submits a user turn and waits for a final status.
func (e *env) run(c *client.Client, sid, input string) *client.Turn {
	e.t.Helper()
	ctx := context.Background()
	tr, err := c.TurnSubmitWith(ctx, sid, input, client.SubmitOptions{})
	if err != nil {
		e.t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		var got client.Turn
		if err := c.Do(ctx, "turn.get", map[string]any{"session_id": sid, "turn_id": tr.ID}, &got); err == nil {
			switch got.Status {
			case "COMPLETED", "FAILED", "CANCELLED":
				return &got
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	e.t.Fatalf("turn %s did not finish", tr.ID)
	return nil
}

// events returns the durable events of a type, in order.
func (e *env) events(sid, typ string) []map[string]any {
	e.t.Helper()
	var res struct {
		Events []struct {
			Payload map[string]any `json:"payload"`
		} `json:"events"`
	}
	if err := e.c.Do(context.Background(), "events.replay", map[string]any{
		"session_id": sid, "after": 0, "limit": 1000, "types": []string{typ},
	}, &res); err != nil {
		e.t.Fatal(err)
	}
	out := make([]map[string]any, 0, len(res.Events))
	for _, ev := range res.Events {
		out = append(out, ev.Payload)
	}
	return out
}

// waitFor polls cond until it holds.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// rpcCode returns the JSON-RPC error code of err (0 when none).
func rpcCode(err error) int {
	var re *client.RPCError
	if errors.As(err, &re) {
		return re.Code
	}
	return 0
}

// toolNames lists the tools offered in a provider request.
func toolNames(req providers.Request) []string {
	var out []string
	for _, t := range req.Tools {
		out = append(out, t.Name)
	}
	return out
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// reqText is the JSON text of a provider request (for substring checks).
func reqText(req providers.Request) string {
	b, _ := json.Marshal(req)
	return string(b)
}

// mcpServerJSON is a .mcp.json server entry running the test server.
func mcpServerJSON(extraArgs ...string) map[string]any {
	cmd, env := mcptest.Command()
	args := []string{"-test.run=^$"}
	args = append(args, extraArgs...)
	return map[string]any{"command": cmd, "args": args, "env": env}
}

// mcpExtendedConfig is a daemon-config server running the test server
// with the EXT-10 tools (ask, slow, channel) and, with channel, the
// claude/channel capability.
func mcpExtendedConfig(channel bool) config.MCPServer {
	cmd, env := mcptest.CommandWith(true, channel)
	return config.MCPServer{Command: cmd, Args: []string{"-test.run=^$"}, Env: env}
}

// mcpServerConfig is a daemon-config server running the test server.
func mcpServerConfig() config.MCPServer {
	cmd, env := mcptest.Command()
	return config.MCPServer{Command: cmd, Args: []string{"-test.run=^$"}, Env: env}
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// modelContext is what a request tells the model besides the
// conversation: the system prompt and the mid-conversation system
// messages (skills, deferred tools), each line ending with a newline.
func modelContext(req providers.Request) string {
	out := req.System
	for _, m := range req.Messages {
		if m.Role == providers.RoleSystem {
			out += "\n" + m.Text() + "\n"
		}
	}
	return out
}

// ownCommands drops the bundled skills (bundled_test.go covers them)
// from a commands.list result.
func ownCommands(list *client.CommandList, err error) (*client.CommandList, error) {
	if list == nil {
		return list, err
	}
	cp := *list
	cp.Commands = nil
	for _, c := range list.Commands {
		if c.Scope != "bundled" && c.Source != "workflow" && c.Source != "bundled" {
			cp.Commands = append(cp.Commands, c)
		}
	}
	return &cp, err
}

// ownSkills drops the bundled skills from a skills.list result.
func ownSkills(list []client.SkillInfo) []client.SkillInfo {
	var out []client.SkillInfo
	for _, s := range list {
		if s.Scope != "bundled" {
			out = append(out, s)
		}
	}
	return out
}
