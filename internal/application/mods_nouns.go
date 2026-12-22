package application

// The engine side of area 3's nouns ($.session, $.turn, $.prompt,
// $.model, $.agent, $.mcp): internal/mods/nouns.Backend, bound per
// root session by internal/mods/wire.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/mods/events"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

// MetaModsSubmitted marks a submission a plugin's $.prompt.submit made:
// its prompt.submit hooks already ran.
const MetaModsSubmitted = "mods_submitted"

// ModsFacts answers $.session's getters.
func (s *Services) ModsFacts(ctx context.Context, sessionID string) (events.Facts, error) {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return events.Facts{}, err
	}
	_, model := s.ModelSelection(sess)
	f := events.Facts{ID: sess.ID, Cwd: SessionCwd(sess), Root: sess.WorkspacePath, Model: model,
		StartedAt: sess.CreatedAt.UnixMilli(), ConfigRoot: s.modsUserDir()}
	if sess.Config[ConfigEntrypoint] != EntrypointHeadless {
		f.Surfaces = []string{"terminal"}
	} else {
		f.Surfaces = []string{}
	}
	if items, err := s.ConversationList(ctx, sessionID, 0, 0); err == nil {
		for _, it := range items {
			if it.Type == conversation.UserMessage {
				f.Turns++
			}
		}
	}
	if f.Cwd != "" {
		if out, err := exec.CommandContext(ctx, "git", "-C", f.Cwd, "rev-parse", "--show-toplevel").Output(); err == nil {
			f.RepoRoot = strings.TrimSpace(string(out))
			if out, err := exec.CommandContext(ctx, "git", "-C", f.Cwd, "remote", "get-url", "origin").Output(); err == nil {
				f.RepoRemote = strings.TrimSpace(string(out))
			}
		}
	}
	if s.cfg != nil && s.cfg.DataDir != "" {
		f.TranscriptPath = filepath.Join(s.cfg.DataDir, "sessions", sess.ID)
	}
	return f, nil
}

// ModsMessages answers $.session.messages: the transcript of the
// session (or of a subagent, by its agent id = its session id), one
// message per user or assistant message, tool calls and results folded
// in.
func (s *Services) ModsMessages(ctx context.Context, sessionID, agentID string) ([]events.Message, error) {
	out, _, err := s.modsMessages(ctx, sessionID, agentID)
	return out, err
}

// modsMessages is ModsMessages with each message's last item id (where
// a branch or rewind through it cuts).
func (s *Services) modsMessages(ctx context.Context, sessionID, agentID string) ([]events.Message, []string, error) {
	id := sessionID
	if agentID != "" {
		id = agentID
	}
	items, err := s.ConversationList(ctx, id, 0, 0)
	if err != nil {
		return nil, nil, err
	}
	out, ids := modsMessagesOf(items, false)
	lasts := make([]string, len(ids))
	for i, l := range ids {
		if len(l) > 0 {
			lasts[i] = l[len(l)-1]
		}
	}
	return out, lasts, nil
}

// itemCompaction is the history module's compaction item type.
const itemCompaction conversation.ItemType = "compaction"

// modsMessagesOf groups conversation items into the transcript's
// messages (SessionMessage), with the ids of the items each message is
// made of. summaries: an earlier compaction's summary is a user message
// of its own (the transcript a session.compact hook sees).
func modsMessagesOf(items []*conversation.Item, summaries bool) ([]events.Message, [][]string) {
	var out []events.Message
	var ids [][]string
	last := func(role string) *events.Message {
		if n := len(out); n > 0 && out[n-1].Role == role {
			return &out[n-1]
		}
		out = append(out, events.Message{Role: role})
		return &out[len(out)-1]
	}
	mark := func(itemID string) {
		for len(ids) < len(out) {
			ids = append(ids, nil)
		}
		if len(out) > 0 {
			ids[len(out)-1] = append(ids[len(out)-1], itemID)
		}
	}
	for _, it := range items {
		var c map[string]any
		_ = json.Unmarshal(it.Content, &c)
		text, _ := c["text"].(string)
		if m, ok := modRowMessage(it); ok {
			out = append(out, m)
			mark(it.ID)
			continue
		}
		switch it.Type {
		case itemCompaction:
			if summaries {
				sum, _ := c["summary"].(string)
				out = append(out, events.Message{Role: "user", Text: sum, UUID: it.ID})
			}
		case conversation.UserMessage:
			out = append(out, events.Message{Role: "user", Text: text, UUID: it.ID})
		case conversation.AssistantMessage:
			m := last("assistant")
			m.Text += text
			if m.UUID == "" {
				m.UUID = it.ID
			}
		case conversation.ToolCall:
			m := last("assistant")
			if m.UUID == "" {
				m.UUID = it.ID
			}
			var in any
			if raw, ok := c["arguments"]; ok {
				in = raw
			}
			id, _ := c["call_id"].(string)
			name, _ := c["name"].(string)
			m.ToolUses = append(m.ToolUses, events.ToolUse{ID: id, Name: name, Input: in})
		case conversation.ToolResult:
			m := last("user")
			if m.UUID == "" {
				m.UUID = it.ID
			}
			id, _ := c["call_id"].(string)
			isErr, _ := c["is_error"].(bool)
			out := ""
			switch o := c["output"].(type) {
			case string:
				out = o
			default:
				b, _ := json.Marshal(o)
				out = string(b)
			}
			m.ToolResults = append(m.ToolResults, events.ToolResult{ToolUseID: id, Text: out, IsError: isErr})
		}
		mark(it.ID) // other items (reasoning, context) belong to the message before them
	}
	for len(ids) < len(out) {
		ids = append(ids, nil)
	}
	for i := range out {
		if out[i].ToolUses == nil {
			out[i].ToolUses = []events.ToolUse{}
		}
	}
	return out, ids
}

// ModsAbort answers $.turn.abort: the running turn is cancelled, its
// tools stopped, with no interruption marker.
func (s *Services) ModsAbort(ctx context.Context, sessionID, turnID string) error {
	_, err := s.TurnCancel(ctx, sessionID, turnID)
	return err
}

// ModsSubmit enters a plugin's $.prompt.submit: its turn starts, or it
// queues behind the running one.
func (s *Services) ModsSubmit(ctx context.Context, sessionID, plugin, text string, asUser bool, context []string) error {
	meta := map[string]string{MetaModsOrigin: plugin, MetaModsSubmitted: "1"}
	if len(context) > 0 {
		raw, _ := json.Marshal(context)
		meta[MetaModsContext] = string(raw)
	}
	source := SourceSystem
	if asUser {
		source = SourceUser
	}
	_, err := s.EnqueueInput(ctx, sessionID, text, source, meta)
	return err
}

// ModsComplete answers $.model.complete, $.model.stream ($onText takes
// each text delta), $.model.fork and $.model.classify: one completion
// through the session's own provider.
func (s *Services) ModsComplete(ctx context.Context, sessionID string, req events.CompleteRequest, onText func(string)) (events.CompleteResult, error) {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return events.CompleteResult{}, err
	}
	provName, model := s.ModelSelection(sess)
	ownProv, own := provName, model
	if req.Model != "" {
		if p, m := s.resolveModelRef(ctx, model, req.Model); m != "" {
			provName, model = p, m
		} else {
			model = req.Model
		}
		if id := s.canonicalModel(ctx, provName, model); s.helperModel(sess, id, own) != id {
			provName, model = ownProv, own // deniedModels blocks it
		}
	}
	prov, err := s.Providers().Get(provName)
	if err != nil {
		return events.CompleteResult{}, err
	}
	pr := providers.Request{Model: model, System: req.System, MaxTokens: req.MaxTokens, Effort: req.Effort}
	if pr.MaxTokens <= 0 {
		pr.MaxTokens = 4096
	}
	if req.Fork {
		hist, err := s.ModsMessages(ctx, sessionID, req.FromAgentID)
		if err != nil {
			return events.CompleteResult{}, err
		}
		if len(hist) == 0 {
			return events.CompleteResult{Reason: "nothing-to-fork"}, nil
		}
		if pr.System == "" {
			if r, _ := s.modRoot(ctx, sessionID, false); r != nil {
				r.mu.Lock()
				pr.System = r.lastSystem
				r.mu.Unlock()
			}
		}
		for _, m := range hist {
			if m.Text != "" {
				pr.Messages = append(pr.Messages, textMessage(m.Role, m.Text))
			}
		}
	}
	for _, m := range req.Messages {
		pr.Messages = append(pr.Messages, textMessage(m.Role, m.Text))
	}
	if req.Prompt != "" {
		pr.Messages = append(pr.Messages, textMessage("user", req.Prompt))
	}
	pr.Messages = mergeRoles(pr.Messages)
	st, err := prov.CreateResponse(ctx, pr)
	if err != nil {
		return apiFailure(err), nil
	}
	defer st.Close()
	var text strings.Builder
	res := events.CompleteResult{Model: model}
	for {
		ev, err := st.Next(ctx)
		if err != nil {
			if errors.Is(err, providers.ErrStreamClosed) {
				break
			}
			return apiFailure(err), nil
		}
		switch ev.Kind {
		case providers.EventDelta:
			text.WriteString(ev.Delta)
			if onText != nil && ev.Delta != "" {
				onText(ev.Delta)
			}
		case providers.EventMessageComplete:
			if ev.Usage != nil {
				res.Usage = modsUsageOf(ev.Usage, model)
			}
			if ev.Message != nil && text.Len() == 0 {
				text.WriteString(ev.Message.Text())
			}
		case providers.EventError:
			return apiFailure(ev.Err), nil
		}
	}
	res.Answered, res.Text = true, text.String()
	return res, nil
}

func textMessage(role, text string) providers.Message {
	r := providers.RoleUser
	if role == "assistant" {
		r = providers.RoleAssistant
	}
	return providers.Message{Role: r, Blocks: []providers.ContentBlock{providers.TextBlock{Text: text}}}
}

// mergeRoles joins consecutive messages of one role (the API wants them
// alternating).
func mergeRoles(in []providers.Message) []providers.Message {
	var out []providers.Message
	for _, m := range in {
		if n := len(out); n > 0 && out[n-1].Role == m.Role {
			out[n-1].Blocks = append(out[n-1].Blocks, m.Blocks...)
			continue
		}
		out = append(out, m)
	}
	return out
}

func apiFailure(err error) events.CompleteResult {
	r := events.CompleteResult{Reason: "api-error"}
	if err != nil {
		r.Message = err.Error()
	}
	if pe, ok := providers.AsError(err); ok {
		r.Status = pe.StatusCode
	}
	return r
}

// ModsAgents answers $.agent.list: the session's subagents.
func (s *Services) ModsAgents(ctx context.Context, sessionID string) ([]events.AgentInfo, error) {
	var out []events.AgentInfo
	var walk func(parent string, depth int) error
	walk = func(parent string, depth int) error {
		if depth > 16 {
			return nil
		}
		kids, err := s.SessionListFiltered(ctx, SessionFilter{ParentSessionID: parent, Kind: string(session.KindSubagent)})
		if err != nil {
			return err
		}
		for i := len(kids) - 1; i >= 0; i-- {
			k := kids[i]
			a := events.AgentInfo{ID: k.ID, Description: k.Metadata["description"], Type: k.Metadata["subagent_type"], Status: agentStatus(k), Name: k.Name}
			if a.Type == "" {
				a.Type = "general-purpose"
			}
			if parent != sessionID {
				a.ParentID = parent
			}
			out = append(out, a)
			if err := walk(k.ID, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	return out, walk(sessionID, 0)
}

func agentStatus(k *session.Session) string {
	switch k.Status {
	case session.Active:
		return "running"
	case session.Archived:
		return "completed"
	}
	return "idle"
}

// ModsAgentLimits answers $.agent.limits.
func (s *Services) ModsAgentLimits(context.Context, string) (concurrent, depth int, background bool) {
	if s.cfg == nil {
		return config.DefaultAgentsMaxParallel, 3, true
	}
	return s.cfg.Agents.Parallel(), s.cfg.Agents.Depth(), true
}

// ModsMCPCaller is implemented by the extensions module: a mod's
// $.mcp.call on the session's own connection, the result as a mod reads
// it (Claude Code 2.1.353: whole when no hook may redact it, and with
// asApp a tool its server keeps from the model). handled is false when
// the server or the tool is not among the session's connected ones.
type ModsMCPCaller interface {
	CallSessionMCPToolWhole(ctx context.Context, sessionID, server, tool string, args json.RawMessage, asApp, hooked bool) (result map[string]any, handled bool, err error)
}

// ModsMCPCall answers $.mcp.call: the server's tool runs with the
// engine's own connection. The extensions module answers for a
// connected server's tool; the session's mcp__<server>__<tool> tool
// answers for the rest (a tool a mod registered).
func (s *Services) ModsMCPCall(ctx context.Context, sessionID, server, tool string, args any, opts events.MCPCallOptions) (any, error) {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	name := "mcp__" + server + "__" + tool
	cctx := tools.WithCall(ctx, tools.CallContext{SessionID: sessionID, TurnID: sess.CurrentTurnID, CallID: "mcp_mod_call", Tool: name})
	if caller, ok := s.Module(ExtensionsModuleName).(ModsMCPCaller); ok {
		out, handled, err := caller.CallSessionMCPToolWhole(cctx, sessionID, server, tool, raw, opts.AsApp, opts.Hooked)
		if err != nil {
			return nil, err
		}
		if handled {
			return out, nil
		}
	}
	reg, _, err := s.sessionExecutor(sess, sess.CurrentTurnID)
	if err != nil {
		return nil, err
	}
	t, err := reg.Get(name)
	if err != nil {
		// Claude Code 2.1.353 (live): `<plugin>: $.mcp.call: no connected
		// MCP tool "<tool>" on a server named "<server>"`, for an unknown
		// server, an unknown tool and an app's tool without asApp alike.
		return nil, fmt.Errorf("no connected MCP tool %q on a server named %q", tool, server)
	}
	res, err := t.Execute(cctx, raw)
	if err != nil {
		return nil, err
	}
	content := []any{map[string]any{"type": "text", "text": res.Output}}
	if len(res.Parts) > 0 {
		content = content[:0]
		for _, p := range res.Parts {
			if p.Type == tools.PartImage {
				content = append(content, map[string]any{"type": "image", "mimeType": p.MediaType, "data": p.Data})
			} else {
				content = append(content, map[string]any{"type": "text", "text": p.Text})
			}
		}
	}
	return map[string]any{"content": content, "isError": res.IsError}, nil
}

// ModsMCPConnect answers $.mcp.connect: whether the server is connected
// (sxh connects a session's servers as it starts).
func (s *Services) ModsMCPConnect(ctx context.Context, sessionID, server string) (any, error) {
	defs := s.SessionToolsDefinitions(ctx, sessionID)
	prefix := "mcp__" + server + "__"
	for _, d := range defs {
		if strings.HasPrefix(d.Name, prefix) {
			return map[string]any{"isConnected": true, "server": server}, nil
		}
	}
	return map[string]any{"isConnected": false, "reason": "not-configured"}, nil
}

// ModsSend answers $.session.send: a plain-text message to another
// session, queued there as a peer message.
func (s *Services) ModsSend(ctx context.Context, sessionID, to, text string) (bool, string, error) {
	if _, err := s.SessionGet(ctx, to); err != nil {
		return false, "no session or agent named " + to, nil
	}
	if _, err := s.EnqueueInput(ctx, to, text, SourceMessage, map[string]string{"from_session": sessionID}); err != nil {
		return false, err.Error(), nil
	}
	return true, "", nil
}

// ModsSystem answers what the main loop last sent as its system prompt.
func (s *Services) ModsSystem(ctx context.Context, sessionID string) (model, system string) {
	r, _ := s.modRoot(ctx, sessionID, false)
	if r == nil {
		return "", ""
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastModel, r.lastSystem
}

// ModsSpawn answers $.agent.spawn: a subagent of the session.
func (s *Services) ModsSpawn(ctx context.Context, sessionID string, sp events.Spawn) (agentID, report string, err error) {
	cctx := tools.WithCall(ctx, tools.CallContext{SessionID: sessionID, CallID: "toolu_mod_spawn", Tool: "Agent"})
	res, err := s.RunSubagent(cctx, builtin.TaskRequest{Description: sp.Description, Prompt: sp.Prompt, SubagentType: sp.SubagentType,
		Model: sp.Model, Background: sp.Background})
	if err != nil {
		return "", "", err
	}
	if res.IsError {
		return "", "", errors.New(res.Output)
	}
	agentID, _ = res.Data["child_session_id"].(string)
	if !sp.Background {
		report = res.Output
	}
	return agentID, report, nil
}

// ModsCompact answers $.session.compact when no compaction module is
// linked (internal/mods/wire supplies the history module's).
func (s *Services) ModsCompact(context.Context, string, string) error {
	return errors.New("compaction is not available in this daemon")
}
