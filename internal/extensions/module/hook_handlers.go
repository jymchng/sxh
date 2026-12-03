package extmodule

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/plugins"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

// Hook handler types beyond command (EXT-02): the module gives the
// hooks runner what the http, prompt, agent and mcp_tool handlers need
// for one dispatch (the session's model, its subagents, its MCP
// servers), evaluates "if" rules against the tool call, and handles
// async hooks (their answer reaches the model at the next turn;
// asyncRewake starts a turn on exit code 2).

// MetaAsyncHook marks a turn started by an asyncRewake hook.
const MetaAsyncHook = "async_hook_rewake"

// asyncHookState holds, per session, what async hooks answered for the
// next turn.
type asyncHookState struct {
	mu      sync.Mutex
	pending map[string][]string
}

func (a *asyncHookState) add(sessionID, text string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.pending == nil {
		a.pending = map[string][]string{}
	}
	a.pending[sessionID] = append(a.pending[sessionID], text)
}

func (a *asyncHookState) take(sessionID string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := a.pending[sessionID]
	delete(a.pending, sessionID)
	return out
}

// runnerFor returns the hooks runner of one dispatch.
func (m *Module) runnerFor(snap *snapshot, hr hookRun) *hooks.Runner {
	r := *m.runner
	r.Model = func(ctx context.Context, h hooks.Hook, p hooks.Payload, system, user string, transcript bool) (string, error) {
		return m.hookModel(ctx, hr.log, h, system, user, transcript)
	}
	r.Agent = func(ctx context.Context, h hooks.Hook, p hooks.Payload, prompt string) (string, error) {
		return m.hookAgent(ctx, hr, h, prompt)
	}
	r.MCPTool = func(ctx context.Context, h hooks.Hook, p hooks.Payload, args map[string]any) (string, bool, error) {
		return m.hookMCPTool(ctx, snap, h, args)
	}
	r.If = hr.cond
	r.AsyncDone = func(o hooks.Outcome) { m.asyncHookDone(hr, o) }
	return &r
}

// hookModel makes a prompt hook's model call on the session's provider
// (and the hook's model, when set).
func (m *Module) hookModel(ctx context.Context, sessionID string, h hooks.Hook, system, user string, transcript bool) (string, error) {
	ms, err := m.app.ModelSettings(ctx, sessionID)
	if err != nil {
		return "", err
	}
	if ms.Provider == nil {
		return "", errors.New("the session has no model provider")
	}
	model := ms.Model
	if h.Model != "" {
		model = h.Model
	}
	var msgs []providers.Message
	if transcript {
		if pv, err := m.app.PreviewRequest(ctx, sessionID); err == nil {
			msgs = append(msgs, pv.Messages...)
		}
	}
	msgs = append(msgs, providers.Message{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: user}}})
	stream, err := ms.Provider.CreateResponse(ctx, providers.Request{Model: model, System: system, MaxTokens: 1024, Messages: msgs})
	if err != nil {
		return "", err
	}
	defer stream.Close()
	var text strings.Builder
	for {
		ev, err := stream.Next(ctx)
		if errors.Is(err, providers.ErrStreamClosed) || errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}
		switch ev.Kind {
		case providers.EventDelta:
			text.WriteString(ev.Delta)
		case providers.EventMessageComplete:
			if ev.Message != nil {
				return ev.Message.Text(), nil
			}
			return text.String(), nil
		case providers.EventError:
			return "", ev.Err
		}
	}
	return text.String(), nil
}

// hookAgent runs an agent hook's verifier as a foreground subagent of
// the session (the task tool's path) and returns its final text.
func (m *Module) hookAgent(ctx context.Context, hr hookRun, h hooks.Hook, prompt string) (string, error) {
	cc := tools.CallContext{SessionID: hr.log, TurnID: hr.turnID, CallID: hr.callID, Tool: "hook:" + h.Event}
	res, err := m.app.RunSubagent(tools.WithCall(ctx, cc), builtin.TaskRequest{
		Description: h.Event + " agent hook", Prompt: prompt, Model: h.Model,
	})
	if err != nil {
		return "", err
	}
	if res.IsError {
		return "", errors.New(res.Output)
	}
	return res.Output, nil
}

// mcpHookServer resolves the server name of an mcp_tool hook: a
// configured server's name, or Claude Code's "plugin:<plugin>:<server>"
// for a plugin's server.
func mcpHookServer(name string) string {
	if rest, ok := strings.CutPrefix(name, "plugin:"); ok {
		if plugin, server, ok := strings.Cut(rest, ":"); ok {
			return plugins.MCPServerName(plugin, server)
		}
	}
	return name
}

// hookMCPTool calls the tool of an mcp_tool hook on a server of the
// session's workspace. The server must be one the session may use (an
// unapproved project server is not called).
func (m *Module) hookMCPTool(ctx context.Context, snap *snapshot, h hooks.Hook, args map[string]any) (string, bool, error) {
	name := mcpHookServer(h.Server)
	if snap == nil {
		return "", false, fmt.Errorf("MCP server '%s' not connected", h.Server)
	}
	if _, ok := snap.server(name); !ok {
		return "", false, fmt.Errorf("MCP server '%s' not connected", h.Server)
	}
	if st, ok := m.pool.State(snap.workspace, name); ok && st.Status != mcp.StatusConnected {
		if _, err := m.pool.Ensure(ctx, snap.workspace, name); err != nil {
			return "", false, fmt.Errorf("MCP server '%s' not connected", h.Server)
		}
	}
	if args == nil {
		args = map[string]any{}
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return "", false, err
	}
	res, err := m.pool.CallTool(ctx, snap.workspace, name, h.Tool, raw)
	if err != nil {
		return "", false, err
	}
	text := mcp.ContentText(res.Content)
	if text == "" && len(res.StructuredContent) > 0 {
		text = string(res.StructuredContent)
	}
	return text, res.IsError, nil
}

// asyncHookDone handles an async hook that ended: it is recorded; with
// asyncRewake an exit code 2 starts a turn carrying its output (Claude
// Code's "Stop hook feedback" wake-up); otherwise its additional
// context or system message waits for the session's next turn.
func (m *Module) asyncHookDone(hr hookRun, o hooks.Outcome) {
	m.record(hr.log, hr.turnID, hr.tool, hr.callID, o)
	h := o.Hook
	if h.AsyncRewake && o.ExitCode == 2 {
		label := h.Event
		if hr.tool != "" {
			label += ":" + hr.tool
		}
		prefix := h.RewakeMessage
		if prefix == "" {
			prefix = fmt.Sprintf("Stop hook blocking error from command %q:", label)
		}
		body := strings.TrimSpace(o.Stderr)
		if body == "" {
			body = strings.TrimSpace(o.Stdout)
		}
		summary := h.RewakeSummary
		if summary == "" {
			summary = "Stop hook feedback"
		}
		ctx := context.Background()
		if _, err := m.app.EnqueueInput(ctx, hr.log, prefix+" "+body, application.SourceSystem,
			map[string]string{MetaAsyncHook: summary}); err != nil {
			m.app.Logger().Warn("hooks: asyncRewake", "session", hr.log, "err", err)
		}
		return
	}
	var parts []string
	if o.AdditionalContext != "" {
		parts = append(parts, o.AdditionalContext)
	}
	if o.SystemMessage != "" && o.SystemMessage != o.AdditionalContext {
		parts = append(parts, o.SystemMessage)
	}
	if len(parts) > 0 {
		m.asyncHooks.add(hr.log, fmt.Sprintf("Async %s hook [%s] answered: %s", h.Event, h.Command, strings.Join(parts, "\n")))
	}
}

// toolCond evaluates the "if" rule of a hook against a tool call: the
// rule is parsed as a settings permission rule and matches when it
// would apply to the call.
func (m *Module) toolCond(workspace, tool string, input json.RawMessage) func(rule string) bool {
	def, _ := m.app.ToolDefinition(tool)
	if def.Name == "" {
		def.Name = tool
	}
	home, _ := os.UserHomeDir()
	return func(rule string) bool {
		rules, err := permissions.ParseRule(rule, permissions.Deny, permissions.RuleContext{WorkspaceRoot: workspace, Home: home})
		if err != nil {
			return false // a rule that cannot be read matches nothing
		}
		q := permissions.Query{
			Tool: tool, Resource: tools.ResourceOf(def, input), Effects: effectClasses(def.Effects),
			WorkspaceRoot: workspace, Home: home,
		}
		v := permissions.Evaluate(q, permissions.RuleSet{Config: rules, Default: permissions.Allow})
		return v.Effect == permissions.Deny && v.Source == permissions.SourceSettings
	}
}

func effectClasses(fx []tools.Effect) []string {
	out := make([]string, 0, len(fx))
	for _, e := range fx {
		out = append(out, string(e))
	}
	return out
}

// stopTurnIf ends the turn when a blocking hook asked for it (a prompt
// hook's ok: false without continueOnBlock): Claude Code's
// preventContinuation. The running turn is cancelled through its
// session (the worker stops it; it ends CANCELLED once the hook's
// caller returns).
func (m *Module) stopTurnIf(ctx context.Context, sessionID, turnID string, res hooks.Result) {
	stop := false
	for _, o := range res.Outcomes {
		stop = stop || (o.Blocked && o.StopTurn)
	}
	if !stop || turnID == "" {
		return
	}
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if _, err := m.app.TurnCancel(cctx, sessionID, turnID); err != nil {
		m.app.Logger().Warn("hooks: end the turn after a prompt hook's block", "session", sessionID, "err", err)
	}
}
