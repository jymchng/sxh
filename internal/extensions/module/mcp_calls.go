package extmodule

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain"
	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/interactions"
	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/procs"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

// EXT-10: what happens while an MCP tool call runs.
//
//   - Elicitation. An MCP server's elicitation/create is routed to the
//     session whose call is running on that server (the latest one when
//     several are) and becomes an interaction of kind "elicitation"
//     (internal/interactions). The MCP connection is shared by the
//     sessions of a workspace, so the call in flight is what names the
//     session; with none in flight the request goes to the session that
//     used the server last, without a turn.
//   - Auto-backgrounding. A call still running after mcp.auto_background
//     (2 min) moves to the background as an MCP task, as in Claude Code:
//     the tool returns at once, the call keeps running, and its result
//     reaches the model as an automatic input when it ends. The model
//     stops one with TaskStop, a client with mcp.task_stop.
//   - Channels. A server listed in mcp.channels that declares the
//     claude/channel capability may push notifications/claude/channel;
//     each message is queued as an automatic input of the workspace's
//     sessions.

// MCP task events (durable).
const (
	// EventMCPTaskStarted: a call moved to the background. Payload:
	// {task_id, server, tool, description, call_id, turn_id, started_at,
	// after_ms}.
	EventMCPTaskStarted = "mcp.task_started"
	// EventMCPTaskEnded: a task ended. Payload: {task_id, server, tool,
	// description, status (completed|failed|stopped), error?, by?,
	// duration_ms, output_bytes}.
	EventMCPTaskEnded = "mcp.task_ended"
)

// MCP task states.
const (
	TaskRunning   = "running"
	TaskCompleted = "completed"
	TaskFailed    = "failed"
	TaskStopped   = "stopped"
)

// Input metadata of automatic inputs raised here (Services.EnqueueInput).
const (
	metaTrigger     = "trigger"
	triggerMCPChan  = "mcp_channel"
	metaMCPTaskID   = "mcp_task_id"
	metaMCPServer   = "mcp_server"
	maxChannelText  = 64 << 10
	keptEndedTasks  = 50
	elicitHoldRetry = time.Second
	taskIDPrefix    = "mcpt"
	channelTag      = "channel"
)

// callRef is one MCP tool call in flight.
type callRef struct {
	key                       string // workspace + "\x00" + server
	seq                       uint64
	sessionID, turnID, callID string
	tool                      string
	elicits                   int           // elicitations waiting for a person
	done                      chan struct{} // closed when the call ends
	// move asks the call to go to the background now, for a message
	// sent now (mcp_sendnow.go); forMessage records that it did.
	move       chan struct{}
	forMessage bool
}

// MCPTask is an MCP tool call moved to the background.
type MCPTask struct {
	ID          string     `json:"task_id"`
	SessionID   string     `json:"session_id"`
	TurnID      string     `json:"turn_id,omitempty"`
	CallID      string     `json:"call_id,omitempty"`
	Server      string     `json:"server"`
	Tool        string     `json:"tool"`
	Description string     `json:"description"`
	Status      string     `json:"status"`
	Error       string     `json:"error,omitempty"`
	StartedAt   time.Time  `json:"started_at"`
	MovedAt     time.Time  `json:"moved_at"`
	EndedAt     *time.Time `json:"ended_at,omitempty"`
	// Kind is "event_subscription" for an McpEvents subscription
	// (feature mcp_events), empty for a call moved to the background.
	// Event and Delivery name the subscription's event type and how
	// its events come (push or poll); DeadlineAt is its timeout_ms.
	Kind       string     `json:"kind,omitempty"`
	Event      string     `json:"event,omitempty"`
	Delivery   string     `json:"delivery,omitempty"`
	DeadlineAt *time.Time `json:"deadline_at,omitempty"`

	cancel  context.CancelFunc
	stopper string // who stopped it ("" = not stopped)
}

// mcpCalls tracks calls in flight and MCP tasks.
type mcpCalls struct {
	mu       sync.Mutex
	seq      uint64
	inflight map[string][]*callRef
	last     map[string]callRef
	tasks    map[string]*MCPTask
	order    []string
	// urlWaits are the accepted url-mode elicitations whose completion
	// the server has yet to confirm: workspace, server and elicitation
	// id to the session.
	urlWaits map[string]string
}

func (c *mcpCalls) init() {
	if c.inflight == nil {
		c.inflight = map[string][]*callRef{}
		c.last = map[string]callRef{}
		c.tasks = map[string]*MCPTask{}
	}
}

func callKey(workspace, server string) string { return workspace + "\x00" + server }

func (c *mcpCalls) begin(workspace, server, tool string, cc tools.CallContext) *callRef {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.init()
	c.seq++
	ref := &callRef{key: callKey(workspace, server), seq: c.seq, sessionID: cc.SessionID, turnID: cc.TurnID, callID: cc.CallID, tool: tool, done: make(chan struct{}), move: make(chan struct{}, 1)}
	c.inflight[ref.key] = append(c.inflight[ref.key], ref)
	if cc.SessionID != "" {
		c.last[ref.key] = *ref
	}
	return ref
}

func (c *mcpCalls) end(ref *callRef) {
	c.mu.Lock()
	defer c.mu.Unlock()
	list := c.inflight[ref.key]
	for i, r := range list {
		if r == ref {
			c.inflight[ref.key] = append(list[:i:i], list[i+1:]...)
			close(ref.done)
			break
		}
	}
	if len(c.inflight[ref.key]) == 0 {
		delete(c.inflight, ref.key)
	}
}

// route picks the call an elicitation belongs to: the latest call in
// flight on the server with a session, else the server's last caller
// (without a turn). ok is false when no session ever used the server.
func (c *mcpCalls) route(workspace, server string) (ref *callRef, last callRef, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.init()
	key := callKey(workspace, server)
	list := c.inflight[key]
	for i := len(list) - 1; i >= 0; i-- {
		if list[i].sessionID != "" {
			return list[i], callRef{}, true
		}
	}
	last, ok = c.last[key]
	return nil, last, ok
}

func (c *mcpCalls) hold(ref *callRef, d int) {
	c.mu.Lock()
	ref.elicits += d
	c.mu.Unlock()
}

func (c *mcpCalls) held(ref *callRef) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return ref.elicits > 0
}

// runningIn reports whether a task of one of the sessions still runs.
func (c *mcpCalls) runningIn(sessions []string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, t := range c.tasks {
		if t.Status != TaskRunning {
			continue
		}
		for _, id := range sessions {
			if t.SessionID == id {
				return true
			}
		}
	}
	return false
}

func (c *mcpCalls) addTask(t *MCPTask) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.init()
	c.tasks[t.ID] = t
	c.order = append(c.order, t.ID)
	// Forget the oldest ended tasks beyond the cap.
	ended := 0
	for i := len(c.order) - 1; i >= 0; i-- {
		if tk := c.tasks[c.order[i]]; tk != nil && tk.Status != TaskRunning {
			ended++
			if ended > keptEndedTasks {
				delete(c.tasks, c.order[i])
				c.order = append(c.order[:i:i], c.order[i+1:]...)
			}
		}
	}
}

func (c *mcpCalls) task(id string) (MCPTask, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.init()
	t := c.tasks[id]
	if t == nil {
		return MCPTask{}, false
	}
	return *t, true
}

// sessionTasks lists a session's tasks, oldest first.
func (c *mcpCalls) sessionTasks(sessionID string, runningOnly bool) []MCPTask {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []MCPTask
	for _, id := range c.order {
		t := c.tasks[id]
		if t == nil || t.SessionID != sessionID || (runningOnly && t.Status != TaskRunning) {
			continue
		}
		cp := *t
		cp.cancel = nil
		out = append(out, cp)
	}
	return out
}

// stop cancels a running task's call; it returns false when the task is
// not running.
func (c *mcpCalls) stop(id, by string) (MCPTask, bool) {
	c.mu.Lock()
	t := c.tasks[id]
	if t == nil || t.Status != TaskRunning || t.stopper != "" {
		var cp MCPTask
		if t != nil {
			cp = *t
		}
		c.mu.Unlock()
		return cp, false
	}
	t.stopper = by
	cancel := t.cancel
	cp := *t
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return cp, true
}

// finish records a task's end; it returns the stopper ("" when the call
// ended on its own) and false when the task was already finished.
func (c *mcpCalls) finish(id, status, errText string) (MCPTask, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.tasks[id]
	if t == nil || t.Status != TaskRunning {
		return MCPTask{}, false
	}
	now := time.Now().UTC()
	if t.stopper != "" {
		status = TaskStopped
		errText = ""
	}
	t.Status, t.Error, t.EndedAt, t.cancel = status, errText, &now, nil
	return *t, true
}

func (c *mcpCalls) all() []*MCPTask {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]*MCPTask, 0, len(c.tasks))
	for _, t := range c.tasks {
		out = append(out, t)
	}
	return out
}

// ---- configuration ----

// Claude Code's variables of the MCP auto-background rule.
const (
	envMCPAutoBackgroundMS = "CLAUDE_CODE_MCP_AUTO_BACKGROUND_MS"
	envAutoBackgroundTasks = "CLAUDE_AUTO_BACKGROUND_TASKS"
	// envDisableMCPTasks: no MCP call moves to the background (Claude
	// Code 2.1.347, D347-06).
	envDisableMCPTasks  = "CLAUDE_CODE_DISABLE_MCP_TASKS"
	maxAutoBackgroundMS = 2147483647
)

// autoBackgroundDelay is after how long a running MCP call of the
// session moves to the background (0 = never). Claude Code 2.1.337's
// rule: never when background tasks are off
// (CLAUDE_CODE_DISABLE_BACKGROUND_TASKS); never in a session nobody
// watches (-p, the SDK) unless CLAUDE_AUTO_BACKGROUND_TASKS is set;
// CLAUDE_CODE_MCP_AUTO_BACKGROUND_MS when set (0 = off); else
// mcp.auto_background (2 minutes). CLAUDE_CODE_DISABLE_MCP_TASKS turns
// it off (2.1.347).
func (m *Module) autoBackgroundDelay(ctx context.Context, sessionID string) time.Duration {
	if sessionID == "" || m.app == nil {
		return m.cfg.MCP.AutoBackgroundDelay()
	}
	if m.app.BackgroundTasksDisabled(sessionID) {
		return 0
	}
	lookup := m.app.SessionEnvLookup(ctx, sessionID)
	if application.EnvTruthy(lookup, envDisableMCPTasks) {
		return 0
	}
	if m.app.Unattended(ctx, sessionID) && !application.EnvTruthy(lookup, envAutoBackgroundTasks) {
		return 0
	}
	if v, ok := lookup(envMCPAutoBackgroundMS); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return time.Duration(min(max(0, n), maxAutoBackgroundMS)) * time.Millisecond
		}
	}
	return m.cfg.MCP.AutoBackgroundDelay()
}

// backgroundDelayFor is the auto-background delay of a session's calls:
// none for a subagent other than a fork and for a print-mode session,
// whose calls stay in the foreground (Claude Code: the main
// conversation, and since 2.1.347 forks too, D347-06).
// CLAUDE_AUTO_BACKGROUND_TASKS lets a print-mode session's calls move
// too, as autoBackgroundDelay's rule for unattended sessions.
func (m *Module) backgroundDelayFor(ctx context.Context, sessionID string) time.Duration {
	delay := m.autoBackgroundDelay(ctx, sessionID)
	if delay <= 0 || sessionID == "" {
		return 0
	}
	if _, typ, sub := m.subagentOf(ctx, sessionID); sub && typ != agents.Fork {
		return 0
	}
	if headless, _, _ := m.headlessOf(ctx, sessionID); headless &&
		(m.app == nil || !application.EnvTruthy(m.app.SessionEnvLookup(ctx, sessionID), envAutoBackgroundTasks)) {
		return 0
	}
	return delay
}

// backgroundTimeout bounds a call that may move to the background.
func (m *Module) backgroundTimeout() time.Duration {
	d := m.cfg.MCP.BackgroundTimeout.D()
	if d <= 0 {
		d = config.DefaultMCPBackgroundTimeout
	}
	if ct := m.pool.CallTimeout(); ct > d {
		d = ct
	}
	return d
}

// ---- tool execution ----

// callResult turns a tools/call outcome into the tool result, with no
// folder for the binary blocks of the result (callResultIn).
func callResult(server, tool string, res mcp.CallResult, err error) tools.Result {
	return callResultIn(server, tool, "", res, err)
}

// Where a failed MCP call points (Result.Data "mcp_error_source";
// Claude Code 2.1.358's tool_result_meta.mcp_error_source, whose own
// description says: downstream_error when the server answered with an
// error, downstream_unreachable when no usable answer came (a time
// limit, a connection that failed: the call may have run), user_auth
// for the credential, other for the rest, the client's own refusals
// among them).
const (
	DataMCPErrorSource     = "mcp_error_source"
	mcpErrDownstream       = "downstream_error"
	mcpErrUnreachable      = "downstream_unreachable"
	mcpErrUserAuth         = "user_auth"
	mcpErrOther            = "other"
	DataMCPStructured      = "structured_content"
	DataMCPResourceLinks   = "resource_links"
	DataMCPMeta            = "mcp_meta"
	mcpMalformedStructured = "MCP server %q returned a malformed result that failed schema validation: Invalid result for tools/call: [\n  {\n    \"expected\": \"record\",\n    \"code\": \"invalid_type\",\n    \"path\": [\n      \"structuredContent\"\n    ],\n    \"message\": \"Invalid input: expected record, received %s\"\n  }\n]"
)

// jsonKind names a JSON value as Claude Code's validator does.
func jsonKind(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	switch {
	case s == "null":
		return "null"
	case s == "true" || s == "false":
		return "boolean"
	case strings.HasPrefix(s, "["):
		return "array"
	case strings.HasPrefix(s, `"`):
		return "string"
	case strings.HasPrefix(s, "{"):
		return "object"
	}
	return "number"
}

// callResultIn turns a tools/call outcome into the tool result. dir is
// the session's tool-results folder, where the binary blocks of the
// result are saved ("": they are described and not kept).
func callResultIn(server, tool, dir string, res mcp.CallResult, err error) tools.Result {
	data := map[string]any{"server": server, "tool": tool}
	if err != nil {
		// Claude Code's texts (captured): the server's own message for
		// a JSON-RPC error, "Connection closed" for a server that ended
		// under the call, and the idle limit's explanation.
		var rpc *mcp.RPCError
		var idle *mcp.IdleTimeoutError
		var late *mcp.CallTimeoutError
		out := fmt.Sprintf("MCP server %s: %v", server, err)
		switch {
		case errors.As(err, &idle):
			out = idle.Error()
		case errors.As(err, &late):
			out = late.Error()
		case errors.Is(err, mcp.ErrNotConnected):
			// Claude Code 2.1.354 (captured, captures/cc-2.1.354/
			// mcp-hook-reconnect), as are the next two.
			out = `MCP server "` + server + `" is not connected`
		case errors.Is(err, mcp.ErrSessionEnded) && errors.Is(err, mcp.ErrNotRun):
			out = `MCP server "` + server + `" session expired`
		case errors.Is(err, mcp.ErrSessionEnded):
			out = `MCP server "` + server + `" connection closed before the tool call was answered. The tool may have run: check whether it did before running it again.`
		case errors.As(err, &rpc):
			out = rpc.Message
		case needsSignIn(err):
			// Claude Code 2.1.351 (captured, D349-03).
			out = `MCP server "` + server + `" needs you to sign in again (run /mcp to re-authenticate)`
		default:
			if s := mcp.CallErrorText(err); s != "" {
				out = s
			}
		}
		// Not the tool's own failure: the server or the connection
		// answered (notLoadedFailed).
		data["call_failed"] = true
		source := mcpErrOther
		switch {
		case errors.As(err, &rpc):
			source = mcpErrDownstream
		case needsSignIn(err):
			source = mcpErrUserAuth
		case errors.As(err, &idle), errors.As(err, &late), errors.Is(err, mcp.ErrNotConnected), errors.Is(err, mcp.ErrSessionEnded), errors.Is(err, mcp.ErrClosed):
			source = mcpErrUnreachable
		}
		data[DataMCPErrorSource] = source
		return tools.Result{Output: out, IsError: true, Data: data}
	}
	if kind := jsonKind(res.StructuredContent); len(res.StructuredContent) > 0 && kind != "object" {
		// Claude Code 2.1.358 (live, probe md of round 7, a
		// structuredContent of null): its validator's text, an error.
		data["call_failed"], data[DataMCPErrorSource] = true, mcpErrDownstream
		return tools.Result{Output: fmt.Sprintf(mcpMalformedStructured, server, kind), IsError: true, Data: data}
	}
	if len(res.Meta) > 0 {
		data[DataMCPMeta] = res.Meta
	}
	if links := resourceLinks(res.Content); len(links) > 0 && !res.IsError {
		data[DataMCPResourceLinks] = links
	}
	if res.IsError {
		// The tool's own failure: its texts, one a line, and its
		// pictures after them (Claude Code 2.1.358, live, probes mc
		// and md of round 7: "bad one\nbad two"; [text, image, where
		// the image was saved]).
		data[DataMCPErrorSource] = mcpErrDownstream
		var texts []mcp.Content
		var parts []tools.Part
		for _, c := range res.Content {
			if c.Type == "image" {
				parts = append(parts, tools.Part{Type: tools.PartImage, MediaType: c.MimeType, Data: c.Data})
				continue
			}
			texts = append(texts, c)
		}
		result := tools.Result{Output: blockTexts(server, dir, texts), IsError: true, Data: data}
		if strings.TrimSpace(result.Output) == "" {
			result.Output = "Unknown error" // live, probe me: isError with no content
		}
		if len(parts) > 0 {
			result.Parts = append([]tools.Part{{Type: tools.PartText, Text: result.Output}}, parts...)
		}
		return result
	}
	if len(res.StructuredContent) > 0 {
		// The structured content is what the model reads, in place of
		// the blocks, without spaces whatever the server's own (Claude
		// Code 2.1.358, live, probes mc and md of round 7: {"n":7} for
		// {"n": 7} beside a text block "txt").
		out := string(res.StructuredContent)
		var compact bytes.Buffer
		if json.Compact(&compact, res.StructuredContent) == nil {
			out = compact.String()
		}
		data[DataMCPStructured] = json.RawMessage(out)
		return tools.Result{Output: out, Data: data}
	}
	parts := contentParts(server, dir, res.Content)
	var texts []string
	for _, p := range parts {
		if p.Type == tools.PartImage {
			texts = append(texts, fmt.Sprintf("[image %s, %d base64 bytes omitted]", p.MediaType, len(p.Data)))
			continue
		}
		texts = append(texts, p.Text)
	}
	return tools.Result{Output: strings.Join(texts, "\n"), Data: data, Parts: parts}
}

// resourceLinks are the links to resources among a result's blocks, as
// Claude Code 2.1.358's tool_use_result lists them (resourceLinks:
// uri, name, and title, description, mimeType when given; live, probes
// mc and md of round 7).
func resourceLinks(content []mcp.Content) []map[string]any {
	var links []map[string]any
	for _, c := range content {
		if c.Type != "resource_link" {
			continue
		}
		l := map[string]any{"uri": c.URI, "name": c.Name}
		for k, v := range map[string]string{"title": c.Title, "description": c.Description, "mimeType": c.MimeType} {
			if v != "" {
				l[k] = v
			}
		}
		links = append(links, l)
	}
	return links
}

// resultsDir is the session's tool-results folder ("" without one).
func (t *mcpTool) resultsDir(cc tools.CallContext) string {
	if cc.SessionID == "" {
		return ""
	}
	return t.m.app.ToolResultsDir(cc.SessionID)
}

// limited applies the MCP output limit (mcp_output.go) to a call's
// result; a large output is saved in the session's tool-results folder.
func (t *mcpTool) limited(cc tools.CallContext, res tools.Result) tools.Result {
	dir := t.resultsDir(cc)
	out := withMCPImages(limitMCPOutput(res, t.tool, t.server, dir, cc.CallID), res.Output, t.server, dir)
	if !res.IsError {
		// Clients show "Large MCP response (~Nk tokens)" over 10,000
		// estimated tokens (four characters each; Claude Code).
		if tokens := utf16Units(res.Output) / mcpCharsPerToken; tokens > mcpWarnTokens {
			if out.Data == nil {
				out.Data = map[string]any{}
			}
			out.Data["large_response_tokens"] = tokens
		}
	}
	return out
}

// spec is the pool call of one tool use: the model's call id, and one
// retry for a tool its server marks readOnlyHint or idempotentHint.
func (t *mcpTool) spec(cc tools.CallContext, input json.RawMessage, timeout time.Duration) mcp.CallSpec {
	a := t.tool.Annotations
	return mcp.CallSpec{
		Workspace: t.workspace, Server: t.server, Tool: t.tool.Name, Arguments: input,
		ToolUseID: cc.CallID, Timeout: timeout,
		Retry: a != nil && (a.ReadOnlyHint || a.IdempotentHint),
	}
}

type callOutcome struct {
	res mcp.CallResult
	err error
}

// execute runs one MCP tool call, moving it to the background when it
// outlives the auto-background delay.
func (t *mcpTool) execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	m := t.m
	cc, _ := tools.CallFrom(ctx)
	input = coerceMCPInput(t.tool.InputSchema, input)
	m.noteServerUsed(ctx, cc.SessionID, t.workspace, t.server)
	ref := m.calls.begin(t.workspace, t.server, t.tool.Name, cc)
	delay := m.backgroundDelayFor(ctx, cc.SessionID)
	if delay <= 0 && !m.movableForMessage(ctx, cc.SessionID) {
		defer m.calls.end(ref)
		res, err := m.callSignedIn(ctx, t, cc, ref, t.spec(cc, input, 0))
		if err != nil && ctx.Err() != nil {
			return tools.Result{}, ctx.Err()
		}
		return t.limited(cc, callResultIn(t.server, t.tool.Name, t.resultsDir(cc), res, err)), nil
	}

	// The call runs detached from the turn so it can outlive it; the turn
	// cancels it explicitly while it is still in the foreground.
	callCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	done := make(chan callOutcome, 1)
	started := time.Now()
	go func() {
		r, err := m.callSignedIn(callCtx, t, cc, ref, t.spec(cc, input, m.backgroundTimeout()))
		done <- callOutcome{r, err}
	}()
	timer := time.NewTimer(max(delay, time.Second))
	defer timer.Stop()
	if delay <= 0 {
		timer.Stop() // no auto-background: only a message sent now moves it
	}
	// In the foreground the call has its time limit (MCP_TOOL_TIMEOUT or
	// the server's "timeout"), as Claude Code's has; moved to the
	// background it runs on.
	limit := m.pool.CallTimeoutOf(t.workspace, t.server)
	overdue := time.NewTimer(max(limit, time.Second))
	defer overdue.Stop()
	for {
		select {
		case <-overdue.C:
			// A form that waits for a person holds the limit too.
			if m.calls.held(ref) {
				overdue.Reset(elicitHoldRetry)
				continue
			}
			cancel()
			go func() { <-done; m.calls.end(ref) }()
			return t.limited(cc, callResultIn(t.server, t.tool.Name, t.resultsDir(cc), mcp.CallResult{}, &mcp.CallTimeoutError{Server: t.server, Tool: t.tool.Name, After: limit})), nil
		case <-ref.move:
			if m.calls.held(ref) {
				continue
			}
			ref.forMessage = true
			return m.moveToBackground(ctx, t, ref, cc, started, cancel, done), nil
		case r := <-done:
			cancel()
			m.calls.end(ref)
			return t.limited(cc, callResultIn(t.server, t.tool.Name, t.resultsDir(cc), r.res, r.err)), nil
		case <-ctx.Done():
			cancel()
			go func() { <-done; m.calls.end(ref) }()
			return tools.Result{}, ctx.Err()
		case <-timer.C:
			// An elicitation waiting for a person holds the call in the
			// foreground (Claude Code's hasPendingElicitation).
			if m.calls.held(ref) {
				timer.Reset(elicitHoldRetry)
				continue
			}
			return m.moveToBackground(ctx, t, ref, cc, started, cancel, done), nil
		}
	}
}

// moveToBackground registers the running call as an MCP task and
// returns the tool result the model reads (Claude Code's wording).
func (m *Module) moveToBackground(ctx context.Context, t *mcpTool, ref *callRef, cc tools.CallContext, started time.Time, cancel context.CancelFunc, done chan callOutcome) tools.Result {
	now := time.Now().UTC()
	task := &MCPTask{
		ID: domain.NewID(taskIDPrefix), SessionID: cc.SessionID, TurnID: cc.TurnID, CallID: cc.CallID,
		Server: t.server, Tool: t.tool.Name, Description: t.server + "/" + t.tool.Name,
		Status: TaskRunning, StartedAt: started.UTC(), MovedAt: now, cancel: cancel,
	}
	m.calls.addTask(task)
	bg := context.WithoutCancel(ctx)
	if err := m.app.Events().Durable(bg, task.SessionID, EventMCPTaskStarted, map[string]any{
		"task_id": task.ID, "server": task.Server, "tool": task.Tool, "description": task.Description,
		"call_id": task.CallID, "turn_id": task.TurnID, "started_at": task.StartedAt.UnixNano(),
		"after_ms": now.Sub(task.StartedAt).Milliseconds(),
	}); err != nil {
		m.app.Logger().Warn("extensions: mcp.task_started not recorded", "task", task.ID, "err", err)
	}
	go func() {
		r := <-done
		cancel()
		m.calls.end(ref)
		m.endTask(task.ID, r, t.tool)
		// The server was kept for this call (idleSessionMCP).
		m.idleSessionMCP(bg, task.SessionID)
	}()
	if ref.forMessage {
		return movedForMessageResult(t, task)
	}
	secs := int(now.Sub(started).Round(time.Second) / time.Second)
	text := fmt.Sprintf("MCP tool %q is still running after %ds. It was moved to the background as task %s and keeps running; "+
		"you'll receive a notification with the result when it completes. You can keep working in the meantime. "+
		"To stop it, use %s with task_id %q. Note: it does not survive a restart of sxh-daemon.",
		task.Description, secs, task.ID, "TaskStop", task.ID)
	// A text block, as the result of a call that ended (2.1.358, live,
	// parity run oddend/mcp).
	return tools.Result{Output: text, Parts: []tools.Part{{Type: tools.PartText, Text: text}}, Data: map[string]any{
		"server": t.server, "tool": t.tool.Name, "mcp_task_id": task.ID, "moved_to_background": true,
	}}
}

// endTask records a task's end and tells the model.
func (m *Module) endTask(id string, r callOutcome, tool mcp.Tool) {
	status, errText := TaskCompleted, ""
	res := callResult("", "", r.res, nil)
	switch {
	case r.err != nil:
		status, errText = TaskFailed, r.err.Error()
	case r.res.IsError:
		status, errText = TaskFailed, "the tool reported an error"
	}
	task, ok := m.calls.finish(id, status, errText)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	payload := map[string]any{
		"task_id": task.ID, "server": task.Server, "tool": task.Tool, "description": task.Description,
		"status": task.Status, "duration_ms": task.EndedAt.Sub(task.StartedAt).Milliseconds(),
		"output_bytes": len(res.Output),
	}
	if task.Error != "" {
		payload["error"] = task.Error
	}
	if task.stopper != "" {
		payload["by"] = task.stopper
	}
	if m.app.ShuttingDown() {
		return
	}
	if err := m.app.Events().Durable(ctx, task.SessionID, EventMCPTaskEnded, payload); err != nil {
		m.app.Logger().Warn("extensions: mcp.task_ended not recorded", "task", task.ID, "err", err)
	}
	if task.stopper == "agent" {
		return // the model stopped it and already knows
	}
	if task.Status == TaskStopped {
		// The user stopped it: no turn starts; the model reads the
		// notice with the user's next message (Claude Code 2.1.353).
		if pm := application.ProcsOf(m.app); pm != nil {
			pm.AddNotice(ctx, task.SessionID, procs.NoticeStopped, stoppedTaskNotification(task).XML())
		}
		return
	}
	output := res.Output
	if !res.IsError && r.err == nil {
		output = limitMCPTaskResult(output, tool, task.Server, m.app.ToolResultsDir(task.SessionID))
	} else {
		output = mcpErrorText(output)
	}
	text := taskNotice(task, output, r.err)
	if _, err := m.app.EnqueueInput(ctx, task.SessionID, text, application.SourceSystem, map[string]string{
		metaTrigger: application.TriggerMCPTask, metaMCPTaskID: task.ID, metaMCPServer: task.Server,
	}); err != nil {
		m.app.Logger().Warn("extensions: MCP task notice not delivered", "task", task.ID, "err", err)
	}
}

// taskNotice is the automatic input that reports a task's end: Claude
// Code's <task-notification> (mcp_sendnow.go).
func taskNotice(t MCPTask, output string, callErr error) string {
	return taskNotification(t, output, callErr).XML()
}

func oneLineText(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > max {
		s = s[:max] + "…"
	}
	return s
}

// stopAllTasks cancels every running task (daemon shutdown).
func (m *Module) stopAllTasks() {
	for _, t := range m.calls.all() {
		m.calls.stop(t.ID, "shutdown")
	}
}

// ---- mcp.tasks / mcp.task_stop / TaskStop ----

// MCPTasks lists a session's MCP tasks (mcp.tasks).
func (m *Module) MCPTasks(ctx context.Context, sessionID string) (map[string]any, error) {
	if _, err := m.app.SessionGet(ctx, sessionID); err != nil {
		return nil, err
	}
	list := m.calls.sessionTasks(sessionID, false)
	if list == nil {
		list = []MCPTask{}
	}
	return map[string]any{"tasks": list}, nil
}

// ErrUnknownTask is returned for an unknown MCP task id.
var ErrUnknownTask = errors.New("unknown MCP task")

// MCPTaskStop stops a running MCP task of the session (mcp.task_stop).
// by is "user" for a client and "agent" for the model.
func (m *Module) MCPTaskStop(ctx context.Context, sessionID, taskID, by string) (map[string]any, error) {
	t, ok := m.calls.task(taskID)
	if !ok || t.SessionID != sessionID {
		return nil, invalid("%s: %s", ErrUnknownTask, taskID)
	}
	cp, stopped := m.calls.stop(taskID, by)
	cp.cancel = nil
	return map[string]any{"task": cp, "stopped": stopped}, nil
}

// stopTask is TaskStop for an MCP task of the session (an MCP call
// moved to the background), with Claude Code's result texts.
func (m *Module) stopTask(_ context.Context, sessionID, id string) (tools.Result, bool) {
	task, ok := m.calls.task(id)
	if !ok || task.SessionID != sessionID {
		return tools.Result{}, false
	}
	if _, stopped := m.calls.stop(id, "agent"); !stopped {
		return tools.Result{Output: builtin.TaskNotRunning(task.ID, string(task.Status)), IsError: true,
			Data: map[string]any{"mcp_task_id": task.ID, "status": task.Status}}, true
	}
	return tools.Result{Output: builtin.TaskStoppedWith(taskStoppedText(task), task.ID, builtin.TaskMCP, task.Description),
		Data: map[string]any{"mcp_task_id": task.ID, "status": TaskStopped}}, true
}

// ---- elicitation ----

// interactionsModule is the interactions module (nil when absent).
func (m *Module) interactionsModule() *interactions.Module {
	im, _ := m.app.Module(interactions.ModuleName).(*interactions.Module)
	return im
}

// onMCPRequest answers a server's elicitation/create.
func (m *Module) onMCPRequest(ctx context.Context, workspace, server, method string, params json.RawMessage) (any, error) {
	if method != mcp.MethodElicit {
		return nil, &mcp.RPCError{Code: -32601, Message: "Method not found"}
	}
	var p struct {
		Mode            string          `json:"mode"`
		Message         string          `json:"message"`
		RequestedSchema json.RawMessage `json:"requestedSchema"`
		URL             string          `json:"url"`
		ElicitationID   string          `json:"elicitationId"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &mcp.RPCError{Code: -32602, Message: "invalid elicitation request: " + err.Error()}
	}
	if p.Mode != "" && p.Mode != "form" && p.Mode != "url" {
		return nil, &mcp.RPCError{Code: -32602, Message: "Unsupported elicitation mode: " + p.Mode}
	}
	im := m.interactionsModule()
	ref, last, ok := m.calls.route(workspace, server)
	if im == nil || !ok {
		return map[string]any{"action": interactions.ActionCancel}, nil
	}
	req := interactions.ElicitRequest{Server: server, Message: p.Message, RequestedSchema: p.RequestedSchema}
	if p.Mode == "url" {
		req.Mode, req.URL, req.ElicitationID = "url", p.URL, p.ElicitationID
	}
	if ref != nil {
		m.calls.hold(ref, 1)
		defer m.calls.hold(ref, -1)
		// The question goes away with the call it belongs to.
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
		go func() {
			select {
			case <-ref.done:
				cancel()
			case <-ctx.Done():
			}
		}()
		req.SessionID, req.TurnID, req.CallID, req.Tool = ref.sessionID, ref.turnID, ref.callID, ref.tool
	} else {
		req.SessionID, req.Tool = last.sessionID, last.tool
	}
	// Elicitation hooks may answer for the user (Claude Code skips the
	// dialog then); ElicitationResult hooks may change the answer.
	if out, answered := m.elicitationHook(ctx, req, p.Mode); answered {
		return out, nil
	}
	out, err := im.Elicit(ctx, req)
	if err != nil {
		if interactions.IsInvalid(err) {
			return nil, &mcp.RPCError{Code: -32602, Message: err.Error()}
		}
		return nil, err
	}
	out = m.elicitationResultHook(ctx, req, p.Mode, out)
	if p.Mode == "url" && out["action"] == interactions.ActionAccept && p.ElicitationID != "" {
		// The server tells when the user is done at the URL
		// (notifications/elicitation/complete).
		m.calls.urlElicited(workspace, server, p.ElicitationID, req.SessionID)
	}
	return out, nil
}

// MethodElicitationComplete is the server's notice that a url-mode
// elicitation the user accepted is finished.
const MethodElicitationComplete = "notifications/elicitation/complete"

// EventElicitationComplete tells a session's clients that an MCP server
// confirmed the completion of a url-mode elicitation {server,
// elicitation_id} (ephemeral).
const EventElicitationComplete = "mcp.elicitation_complete"

// urlElicited remembers an accepted url-mode elicitation.
func (c *mcpCalls) urlElicited(workspace, server, id, sessionID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.urlWaits == nil {
		c.urlWaits = map[string]string{}
	}
	c.urlWaits[workspace+"\x00"+server+"\x00"+id] = sessionID
}

// urlCompleted forgets one and returns its session.
func (c *mcpCalls) urlCompleted(workspace, server, id string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	key := workspace + "\x00" + server + "\x00" + id
	sid, ok := c.urlWaits[key]
	delete(c.urlWaits, key)
	return sid, ok
}

// elicitationComplete handles notifications/elicitation/complete: the
// session's clients are told, and the Notification hooks of type
// elicitation_complete run.
func (m *Module) elicitationComplete(workspace, server string, params json.RawMessage) {
	var p struct {
		ElicitationID string `json:"elicitationId"`
	}
	if json.Unmarshal(params, &p) != nil || p.ElicitationID == "" {
		return
	}
	sid, ok := m.calls.urlCompleted(workspace, server, p.ElicitationID)
	if !ok || sid == "" {
		m.app.Logger().Debug("extensions: ignoring completion notification for unknown elicitation", "server", server, "elicitation", p.ElicitationID)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		m.app.Events().Ephemeral(ctx, sid, EventElicitationComplete, map[string]any{"server": server, "elicitation_id": p.ElicitationID})
		const kind = "elicitation_complete"
		snap := m.sessionView(ctx, sid)
		if snap == nil || snap.off || len(hooks.Select(snap.hooks, hooks.Notification, kind)) == 0 {
			return
		}
		m.run(ctx, snap, hookRun{log: sid, cannotBlock: "Notification hooks cannot block"},
			hooks.Notification, kind, snap.workspace, hooks.Payload{
				SessionID: sid, Message: notifyElicitationComplete(server), NotificationType: kind,
				MCPServerName: server, ElicitationID: p.ElicitationID,
			})
	}()
}

// ---- channels ----

// channelEnabled reports whether a server may push channel messages.
func (m *Module) channelEnabled(server string) bool {
	for _, n := range m.cfg.MCP.Channels {
		if n == server {
			return true
		}
	}
	return false
}

// onMCPNotification delivers channel messages (notifications/claude/
// channel) of a server listed in mcp.channels that declared the
// capability, as automatic inputs of the workspace's sessions.
func (m *Module) onMCPNotification(workspace, server, method string, params json.RawMessage) {
	if method == MethodElicitationComplete {
		m.elicitationComplete(workspace, server, params)
		return
	}
	if method == mcp.MethodEventsListChanged {
		m.eventsListChanged(workspace, server)
		return
	}
	if method == mcp.MethodChannelPermission {
		m.channelPermission(workspace, server, params)
		return
	}
	if server == application.IDEServerName && (method == "selection_changed" || method == "at_mentioned") {
		// The connected editor's selection (feature ide_selection).
		for _, sid := range m.sessionsOfKey(workspace) {
			m.app.IDENotification(sid, method, params)
		}
		return
	}
	if method != mcp.MethodChannel {
		return
	}
	daemonWide := m.channelEnabled(server)
	st, ok := m.pool.State(workspace, server)
	if !ok || !st.Server.HasChannel {
		m.app.Logger().Warn("extensions: channel message from a server without the claude/channel capability dropped", "server", server)
		return
	}
	var p struct {
		Content string            `json:"content"`
		Meta    map[string]string `json:"meta"`
	}
	if err := json.Unmarshal(params, &p); err != nil || strings.TrimSpace(p.Content) == "" {
		return
	}
	text := channelText(server, p.Content, p.Meta)
	var sessions []string
	for _, sid := range m.sessionsOfKey(workspace) {
		if daemonWide || m.sessionChannel(sid, server) {
			sessions = append(sessions, sid)
		}
	}
	if len(sessions) == 0 {
		return
	}
	go func() {
		for _, sid := range sessions {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			if _, err := m.app.EnqueueInput(ctx, sid, text, application.SourceSystem, map[string]string{
				metaTrigger: triggerMCPChan, metaMCPServer: server,
			}); err != nil {
				m.app.Logger().Warn("extensions: channel message not delivered", "server", server, "session", sid, "err", err)
			}
			cancel()
		}
	}()
}

// channelText renders a channel message as Claude Code does:
// <channel source="server" key="value">content</channel>. Meta keys that
// are not identifiers are dropped.
func channelText(server, content string, meta map[string]string) string {
	if len(content) > maxChannelText {
		cut := maxChannelText
		for cut > 0 && !utf8.RuneStart(content[cut]) {
			cut--
		}
		content = content[:cut]
	}
	keys := make([]string, 0, len(meta))
	for k := range meta {
		if validMetaKey(k) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var b strings.Builder
	fmt.Fprintf(&b, "<%s source=\"%s\"", channelTag, attrEscaper.Replace(server))
	for _, k := range keys {
		fmt.Fprintf(&b, " %s=\"%s\"", k, attrEscaper.Replace(meta[k]))
	}
	// The content cannot close the tag early.
	content = strings.ReplaceAll(content, "</"+channelTag, "&lt;/"+channelTag)
	fmt.Fprintf(&b, ">\n%s\n</%s>", content, channelTag)
	return b.String()
}

// attrEscaper escapes an XML attribute value.
var attrEscaper = strings.NewReplacer("&", "&amp;", `"`, "&quot;", "<", "&lt;", ">", "&gt;")

func validMetaKey(k string) bool {
	if k == "" {
		return false
	}
	for i, r := range k {
		switch {
		case r == '_', r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
		case i > 0 && r >= '0' && r <= '9':
		default:
			return false
		}
	}
	return true
}

// CallSessionMCPTool calls a tool of an MCP server the session sees
// (application.MCPToolCaller: the "mcp" web search backend). It returns
// the text content, the structured content and the tool's error flag.
func (m *Module) CallSessionMCPTool(ctx context.Context, sessionID, server, tool string, args json.RawMessage) ([]string, json.RawMessage, bool, error) {
	snap := m.sessionView(ctx, sessionID)
	if snap == nil || snap.off {
		return nil, nil, false, fmt.Errorf("extensions are off in this session")
	}
	if _, ok := snap.server(server); !ok {
		return nil, nil, false, fmt.Errorf("MCP server %q is not configured for this session (web.search.mcp.server)", server)
	}
	res, err := m.pool.CallTool(ctx, snap.key, server, tool, args)
	if err != nil {
		return nil, nil, false, err
	}
	var texts []string
	for _, c := range res.Content {
		if c.Type == "text" && c.Text != "" {
			texts = append(texts, c.Text)
		}
	}
	return texts, res.StructuredContent, res.IsError, nil
}

// The web module finds this module by name and calls MCP tools through it.
var _ application.MCPToolCaller = (*Module)(nil)
