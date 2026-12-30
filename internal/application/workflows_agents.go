package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workflow"
	"github.com/sxh-io/sxh/internal/workspace"
)

// Session metadata of a workflow agent.
const (
	MetaWorkflowRunID  = "workflow_run_id"
	MetaWorkflowTaskID = "workflow_task_id"
	MetaWorkflowIndex  = "workflow_agent_index"
)

// wfAgentSpec is one agent() call to run as a child session.
type wfAgentSpec struct {
	ParentID, ParentTurnID, ParentCallID string
	RunID, TaskID                        string
	Req                                  workflow.AgentRequest
	// Blocks is the agent's first message: the relay frames, then the
	// computed task, one text block each.
	Blocks []string
}

// wfTrack follows a running workflow agent (tokens, tools) from the
// agent loop's hooks.
type wfTrack struct {
	mu        sync.Mutex
	tokens    int64
	calls     int
	tools     []string
	lastTool  string
	lastSumm  string
	onChange  func(tokens int64, calls int, tool, summary string)
	callsSeen map[string]bool
	// responding is called when the model begins to answer.
	responding func()
}

func (t *wfTrack) report() {
	t.mu.Lock()
	tok, calls, tool, summ, f := t.tokens, t.calls, t.lastTool, t.lastSumm, t.onChange
	t.mu.Unlock()
	if f != nil {
		f(tok, calls, tool, summ)
	}
}

// workflowAgentHooks keep the trackers of running workflow agents.
func (m *AgentsModule) workflowAgentHooks() *agent.Hooks {
	return &agent.Hooks{
		OnResponding: []func(context.Context, *agent.CallState){
			func(_ context.Context, cs *agent.CallState) {
				if t := m.wfTrackOf(cs.SessionID); t != nil && t.responding != nil {
					t.responding()
				}
			},
		},
		AfterModelCall: []func(context.Context, *agent.CallState, *agent.ModelResult){
			func(_ context.Context, cs *agent.CallState, res *agent.ModelResult) {
				t := m.wfTrackOf(cs.SessionID)
				if t == nil || res == nil || res.Usage == nil {
					return
				}
				u := res.Usage
				t.mu.Lock()
				// Claude Code's agent rows show the context of the last
				// call: its prompt (cached or not) and its output, the
				// output as the response's first event counts it (1 of
				// the stub's 10: live 2.1.358, parity run oddend/wf).
				out := u.OutputTokens
				if su := res.Message.StartUsage; su != nil {
					out = su.OutputTokens
				}
				t.tokens = u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens + out
				t.mu.Unlock()
				t.report()
			},
		},
		AfterToolCall: []func(context.Context, *agent.ToolCallInfo, *tools.Result){
			func(_ context.Context, call *agent.ToolCallInfo, _ *tools.Result) {
				t := m.wfTrackOf(call.SessionID)
				if t == nil {
					return
				}
				t.mu.Lock()
				if t.callsSeen == nil {
					t.callsSeen = map[string]bool{}
				}
				if !t.callsSeen[call.CallID] {
					t.callsSeen[call.CallID] = true
					t.calls++
					if !slices.Contains(t.tools, call.Name) {
						t.tools = append(t.tools, call.Name)
					}
					t.lastTool, t.lastSumm = call.Name, toolSummary(call.Input)
				}
				t.mu.Unlock()
				t.report()
			},
		},
	}
}

// toolSummary is Claude Code's D1o: the first telling string of a tool
// input, cut to 60 characters.
func toolSummary(input json.RawMessage) string {
	var v map[string]any
	if json.Unmarshal(input, &v) != nil {
		return ""
	}
	cut := func(s string) string { return workflow.LabelOf(s, 60) }
	if c, ok := v["code"].(string); ok && c != "" {
		if d, ok := v["description"].(string); ok && strings.TrimSpace(d) != "" {
			return cut(d)
		}
	}
	for _, k := range []string{"command", "file_path", "path", "pattern", "query", "prompt"} {
		if s, ok := v[k].(string); ok {
			return cut(s)
		}
	}
	return ""
}

func (m *AgentsModule) wfTrackOf(sessionID string) *wfTrack {
	m.wfMu.Lock()
	defer m.wfMu.Unlock()
	return m.wfTracks[sessionID]
}

// workflowModel sets the model of a workflow agent in cfg, which has the
// parent's: agent()'s, else the definition's. Under availableModels or
// deniedModels a choice that is not allowed is replaced as a subagent's
// is (childModel).
func (m *AgentsModule) workflowModel(ctx context.Context, parent *session.Session, cfg map[string]string, call, def string) {
	if m.s.modelRule(parent) != nil && (call != "" || !inheritsModel(def)) {
		if id, _ := m.childModel(ctx, parent, cfg, call, def); id != "" {
			cfg[ConfigModel] = id
		}
		return
	}
	switch {
	case call != "":
		cfg[ConfigModel] = call
	case def != "" && def != "inherit":
		cfg[ConfigModel] = def
	}
}

// runWorkflowAgent runs one workflow agent as a child session of the
// workflow's session and waits for it (Claude Code's Pn and its
// workflow-subagent definition).
func (m *AgentsModule) runWorkflowAgent(ctx context.Context, spec wfAgentSpec, ev workflow.AgentEvents) workflow.AgentOutcome {
	start := time.Now()
	req := spec.Req
	parent, err := m.s.SessionGet(ctx, spec.ParentID)
	if err != nil {
		return workflow.AgentOutcome{Err: fmt.Errorf("the workflow's session is gone: %v", err)}
	}
	set := m.SessionDefinitions(ctx, parent.ID, parent.WorkspacePath)
	schema := len(req.Schema) > 0
	if schema {
		if why := workflowSchemaProblem(req.Schema); why != "" {
			return workflow.AgentOutcome{Err: errors.New(why), ErrName: "TelemetrySafeError"}
		}
	}
	// An agent() without a prompt is sent "(no content)" and has no
	// label of its own (Claude Code 2.1.358, live,
	// tests/parity/told/auto-workflow-runs: agent('') completes).
	if strings.TrimSpace(req.Prompt) == "" {
		req.Prompt = builtin.EmptyPrompt
	}
	if strings.TrimSpace(req.Label) == "" {
		req.Label = workflow.SubagentType
	}
	def := agents.Definition{Name: workflow.SubagentType, SystemPrompt: workflow.SubagentPrompt,
		DisallowedTools: slices.Clone(workflow.SubagentDisallowedTools), Source: agents.SourceBuiltin}
	if schema {
		def.SystemPrompt = workflow.SubagentSchemaPrompt
	}
	if req.AgentType != "" {
		d, ok := set.Get(req.AgentType)
		if !ok {
			return workflow.AgentOutcome{Err: fmt.Errorf("agent({agentType}): agent type '%s' not found. Available agents: %s", req.AgentType, strings.Join(set.Names(), ", "))}
		}
		if d.Source == agents.SourceBuiltin {
			d = m.builtinAgent(ctx, parent, map[string]string{}, d)
		}
		note := workflow.TypedNote
		if schema {
			note = workflow.TypedSchemaNote
		}
		d.SystemPrompt += note
		d.DisallowedTools = append(slices.Clone(d.DisallowedTools), workflow.SubagentDisallowedTools...)
		if schema && len(d.Tools) > 0 && !slices.Contains(d.Tools, "*") {
			d.Tools = append(slices.Clone(d.Tools), StructuredOutputTool)
		}
		d.AppendPrompt = false
		def = d
	}
	def.DisallowedTools = append(def.DisallowedTools, req.DisallowedTools...)
	if len(req.BashCommandClamp) > 0 {
		def.DisallowedTools = append(def.DisallowedTools, "mcp__*")
	}

	cfg := map[string]string{}
	// The entrypoint, as for any subagent (agents.go): a workflow's agent
	// of a -p session is headless too. Its Bash text has no "You will be
	// notified when it exits" and its requests say thinking.display
	// "omitted" (Claude Code 2.1.358, live, parity run oddend/wf).
	for _, k := range []string{ConfigProvider, ConfigModel, ConfigEffort, ConfigEntrypoint} {
		if v := parent.Config[k]; v != "" {
			cfg[k] = v
		}
	}
	m.workflowModel(ctx, parent, cfg, req.Model, def.Model)
	if def.Effort != "" && m.s.knownEffort(def.Effort) {
		cfg[ConfigEffort] = def.Effort
	}
	if req.Effort != "" && m.s.knownEffort(req.Effort) {
		cfg[ConfigEffort] = req.Effort
	}
	// Workflow agents run in the parent's permission mode; bypass maps
	// to auto where this daemon has it (Claude Code's li()).
	mode := parent.Config[ConfigPermissionMode]
	if mode == "bypassPermissions" && slices.Contains(m.s.PermissionModes(), "auto") {
		mode = "auto"
	}
	if mode != "" {
		cfg[ConfigPermissionMode] = mode
	}
	cfg[ConfigSystemPrompt] = def.SystemPrompt
	cfg[ConfigAgentPrompt] = AgentPromptSubagent
	if len(def.Tools) > 0 {
		cfg[ConfigAgentTools] = strings.Join(def.Tools, ",")
	}
	cfg[ConfigAgentDisallowedTools] = strings.Join(def.DisallowedTools, ",")
	if schema {
		cfg[ConfigJSONSchema] = string(req.Schema)
	}
	model := cfg[ConfigModel]
	if model == "" {
		if ms, err := m.s.modelSettings(&session.Session{Config: cfg}); err == nil {
			model = ms.Model
		}
	}
	meta := map[string]string{"subagent_type": def.Name, "description": req.Label, MetaForeground: "1",
		MetaWorkflowRunID: spec.RunID, MetaWorkflowTaskID: spec.TaskID, MetaWorkflowIndex: strconv.Itoa(req.Index)}
	wsPath := parent.WorkspacePath
	if req.Isolation == "worktree" {
		psnap := m.s.sessionSettings(ctx, parent.ID, parent.WorkspacePath)
		path, wtMeta, err := isolationWorktree(ctx, parent.WorkspacePath, func(s workspace.WorktreeSpec) workspace.WorktreeSpec {
			return m.s.worktreeSpecFor(ctx, psnap, s)
		})
		if err != nil {
			return workflow.AgentOutcome{Err: err}
		}
		wsPath = path
		for k, v := range wtMeta {
			meta[k] = v
		}
	}
	if max := m.s.cfg.Agents.Depth(); m.depthOf(ctx, parent.ID)+1 > max {
		return workflow.AgentOutcome{Err: fmt.Errorf("Subagent depth limit reached (agents.max_depth is %d)", max)}
	}
	child, err := m.s.SessionCreateWith(ctx, CreateOptions{
		Name: req.Label, WorkspacePath: wsPath,
		Lineage: session.Lineage{Kind: session.KindSubagent, ParentSessionID: parent.ID,
			ParentTurnID: spec.ParentTurnID, ParentCallID: spec.ParentCallID},
		Config: cfg, Metadata: meta,
	})
	if err != nil {
		return workflow.AgentOutcome{Err: fmt.Errorf("could not create the agent's session: %v", err)}
	}
	track := &wfTrack{onChange: ev.Progress, responding: ev.Responding}
	m.wfMu.Lock()
	if m.wfTracks == nil {
		m.wfTracks = map[string]*wfTrack{}
	}
	m.wfTracks[child.ID] = track
	m.wfMu.Unlock()
	defer func() {
		m.wfMu.Lock()
		delete(m.wfTracks, child.ID)
		m.wfMu.Unlock()
	}()
	run := &sqlite.SubagentRun{
		ChildSessionID: child.ID, ParentSessionID: parent.ID, ParentTurnID: spec.ParentTurnID, ParentCallID: spec.ParentCallID,
		Description: req.Label, SubagentType: def.Name, Model: model, Background: false,
		Status: sqlite.RunRunning, Runs: 1, StartedAt: time.Now().UTC(),
	}
	if _, err := m.s.events.Commit(ctx, parent.ID, func(tx *sqlTx) error {
		return m.runs.InsertRunTx(ctx, tx, run)
	}, NewEvent(event.SubagentStarted, map[string]any{
		"child_session_id": child.ID, "call_id": spec.ParentCallID, "turn_id": spec.ParentTurnID,
		"description": req.Label, "subagent_type": def.Name, "background": false, "effort": cfg[ConfigEffort],
		"model": model, "depth": m.depthOf(ctx, child.ID), "run": 1, "source": SourceSubagent,
		"workflow_run_id": spec.RunID, "workflow_task_id": spec.TaskID,
	})); err != nil {
		return workflow.AgentOutcome{Err: fmt.Errorf("could not record the agent: %v", err)}
	}
	blocks := append(m.forwardedWords(ctx, parent, child.ID, wordsWorkflow, ""), spec.Blocks...)
	if roster := m.rosterReminder(ctx, parent.ID, child.ID); roster != "" {
		blocks = append(blocks, roster)
	}
	tr, err := m.s.TurnSubmitWith(ctx, SubmitOptions{
		SessionID: child.ID, Input: strings.Join(spec.Blocks, "\n\n"),
		Blocks: blocks, Source: SourceSubagent,
		Meta: map[string]string{MetaTrigger: "task_prompt", "parent_session_id": parent.ID, "parent_call_id": spec.ParentCallID},
	})
	if err != nil {
		m.finishOrphanRun(context.WithoutCancel(ctx), run, "could not start the subagent turn: "+err.Error())
		return workflow.AgentOutcome{Err: fmt.Errorf("could not start the agent: %v", err)}
	}
	ev.Started(child.ID, model)
	turns, ended, err := m.waitWorkflowAgent(ctx, child.ID, tr.ID)
	out := workflow.AgentOutcome{AgentID: child.ID, DurationMs: time.Since(start).Milliseconds()}
	track.mu.Lock()
	out.Tokens, out.ToolCalls, out.ToolsUsed = track.tokens, track.calls, slices.Clone(track.tools)
	track.mu.Unlock()
	if err != nil {
		out.Err = err
		return out
	}
	switch ended.Status {
	case turn.Completed:
		out.Text = ended.Result
		if schema {
			// The last output given: a turn a hook continued need not
			// give it again.
			for _, id := range turns {
				if v, ok := m.s.takeStructured(id); ok {
					b, _ := json.Marshal(v)
					out.Structured = b
				}
			}
			if out.Structured != nil && !slices.Contains(out.ToolsUsed, StructuredOutputTool) {
				out.ToolsUsed = append(out.ToolsUsed, StructuredOutputTool)
			}
		}
	case turn.Cancelled, turn.Interrupted:
		out.Skipped = true
	default:
		if e, ok := strings.CutPrefix(ended.Error, "Failed to provide valid structured output after "); ok && ended.Metadata[MetaErrorCode] == ErrCodeStructuredOutput {
			// Claude Code: the agent() call throws.
			n, last, _ := strings.Cut(e, " attempts")
			out.Err, out.ErrName = fmt.Errorf("agent({schema}): StructuredOutput retry cap (%s) exceeded — %s failed calls with no valid output%s", n, n, last), "TelemetrySafeError"
			return out
		}
		msg := nonEmptyStr(TurnErrorMessage(ended), ended.Error) // Claude Code's text of an API error
		if msg == "" {
			msg = "the agent failed"
		}
		out.APIError, out.Refused = msg, turnRefusal(ended) != nil
	}
	return out
}

// waitWorkflowAgent waits for a workflow agent's run to end, through the
// turns a blocking SubagentStop hook continues it with (Claude Code
// 2.1.354: agent() returns the last one's text), and finishes it; a
// cancelled ctx stops the agent. It returns the run's turns and how the
// last one ended.
func (m *AgentsModule) waitWorkflowAgent(ctx context.Context, childID, turnID string) ([]string, *turn.Turn, error) {
	turns := []string{turnID}
	ch := make(chan struct{}, 1)
	m.mu.Lock()
	m.waiters[childID] = append(m.waiters[childID], ch)
	m.mu.Unlock()
	defer m.removeWaiter(childID, ch)
	resume := m.s.workers.Yield(ctx)
	defer resume()
	poll := time.NewTicker(500 * time.Millisecond)
	defer poll.Stop()
	for {
		tr, err := m.s.repos.Turns.GetTx(context.WithoutCancel(ctx), m.s.db.SQL(), turnID)
		if err == nil && turnEnded(tr.Status) {
			m.finishRun(context.WithoutCancel(ctx), childID, turnID, false)
			run, rerr := m.runs.GetRunTx(context.WithoutCancel(ctx), m.s.db.SQL(), childID)
			switch {
			case rerr == nil && m.followedTo(turnID) != "":
				turnID = m.takeFollowed(turnID)
				turns = append(turns, turnID)
				continue
			case rerr == nil && run.Status == sqlite.RunRunning && m.continuedFrom(childID, turnID):
				// Continued; its next turn is not bound yet: wait for it.
			default:
				return turns, tr, nil
			}
		}
		select {
		case <-ctx.Done():
			if !m.s.ShuttingDown() {
				m.cascadeCancel(childID, turnID)
			}
			return turns, nil, fmt.Errorf("%s", workflow.ErrAborted)
		case <-ch:
		case <-poll.C:
		}
	}
}

// workflowSchemaProblem is Claude Code 2.1.358's refusal of an agent()
// schema the API would reject, before the subagent starts (live,
// tests/parity/told/auto-workflow-runs: {type: 'string'}); "" for a
// schema whose root is an object.
func workflowSchemaProblem(schema json.RawMessage) string {
	var root struct {
		Type any `json:"type"`
	}
	if json.Unmarshal(schema, &root) == nil && root.Type == "object" {
		return ""
	}
	return "agent({schema}) received an unusable JSON Schema — the API only accepts an object-rooted tool input schema, so every request would be rejected: the root schema must declare type: 'object' (the API rejects any other root type for a tool input schema); wrap arrays or primitives in an object property. The subagent was not started — fix the schema and call agent() again."
}
