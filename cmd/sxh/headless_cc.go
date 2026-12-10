package main

import (
	"context"
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/version"
	"github.com/sxh-io/sxh/pkg/client"
)

// Claude Code's SDK messages for `-p --output-format stream-json` and
// `json` (captured from Claude Code 2.1.339 in print mode; HEAD-04,
// HEAD-05, docs/cli.md "Output formats"):
//
//	{"type":"system","subtype":"hook_started"|"hook_response",…}   SessionStart and Setup hooks, before init
//	{"type":"system","subtype":"init",…}
//	{"type":"assistant","message":{…},"parent_tool_use_id":null,…}  one per content block
//	{"type":"user","message":{…tool_result…},"tool_use_result":…}
//	{"type":"system","subtype":"permission_denied"|"api_retry",…}
//	{"type":"stream_event","event":{…}}                              --include-partial-messages
//	{"type":"result",…}
//
// sxh's own daemon events ({"type":"event"}) are written only with
// --include-sxh-events.

// ccOut turns the session's events into Claude Code's messages. One
// lives for a whole print run (every turn of --input-format stream-json).
type ccOut struct {
	// tasks tracks the task messages written (headless_tasks.go).
	tasks    *ccTaskState
	sid      string
	model    string
	initDone bool
	// usage of the latest model response of the turn, and its stop
	// reason; responses maps a response id to its usage.
	lastUsage  map[string]any
	stopReason string
	// calls: the tool calls seen (call id → name and input), for the
	// denial records.
	calls map[string]ccCall
	// denials are the turn's permission_denials.
	denials []ccDenial
	denied  map[string]bool
	// pendingDenied: denied calls whose permission_denied line waits for
	// the call's error result.
	pendingDenied map[string]ccPendingDenial
	// collected holds the messages of a `json --verbose` run, which
	// prints them as one array at the end.
	collected []any
	// written are the items already written (a message.updated of an
	// item does not write it again).
	written map[string]bool
	// init builds the init message (nil once written).
	init func() any
	// hooksOpen: the hook_id of a hook whose hook_started was written
	// from hook.progress, by hookKey, until its hook.executed.
	hooksOpen map[string]string
}

// hookKey names the hooks of one event of a turn (and tool).
func hookKey(event, turnID, tool string) string { return event + "\x00" + turnID + "\x00" + tool }

type ccPendingDenial struct{ tool, reason string }

type ccCall struct {
	name  string
	input json.RawMessage
}

// ccDenial is one entry of the result's permission_denials.
type ccDenial struct {
	ToolName  string          `json:"tool_name"`
	ToolUseID string          `json:"tool_use_id"`
	ToolInput json.RawMessage `json:"tool_input"`
}

func newCCOut(sid string) *ccOut {
	return &ccOut{sid: sid, calls: map[string]ccCall{}, denied: map[string]bool{}, written: map[string]bool{},
		pendingDenied: map[string]ccPendingDenial{}}
}

// ccUUID derives a stable UUID from an sxh id (item, event or turn id):
// Claude Code's messages carry a uuid each.
func ccUUID(parts ...string) string {
	h := sha1.Sum([]byte(strings.Join(parts, "\x00")))
	h[6] = (h[6] & 0x0f) | 0x50
	h[8] = (h[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", h[0:4], h[4:6], h[6:8], h[8:10], h[10:16])
}

func ccTime(t time.Time) string {
	if t.IsZero() {
		t = time.Now()
	}
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

// newTurn resets the per-turn records; init builds the init message,
// written once per run, before the first message that is not a
// SessionStart or Setup hook line (Claude Code writes those first).
func (c *ccOut) newTurn(init func() any) {
	c.denials, c.lastUsage, c.stopReason = nil, nil, ""
	c.denied = map[string]bool{}
	c.pendingDenied = map[string]ccPendingDenial{}
	if !c.initDone {
		c.init = init
	}
}

// earlyHook reports a hook line Claude Code writes before init.
func earlyHook(v any) bool {
	m, ok := v.(map[string]any)
	if !ok {
		return false
	}
	st, _ := m["subtype"].(string)
	ev, _ := m["hook_event"].(string)
	return (st == "hook_started" || st == "hook_progress" || st == "hook_response") && alwaysHookEvents[ev]
}

// emit writes one message of the stream (or keeps it for the array of a
// `json --verbose` run), the init message first.
func (r headlessRun) emit(v any) {
	c := r.cc
	if c == nil {
		return
	}
	if !c.initDone && c.init != nil && !earlyHook(v) {
		c.initDone = true
		init := c.init()
		c.init = nil
		r.emit(init)
	}
	switch {
	case r.format == formatStreamJSON:
		r.writeLine(v)
	case r.format == formatJSON && r.verbose:
		c.collected = append(c.collected, v)
	}
}

// emitReplay writes a user message back (--replay-user-messages).
func (r headlessRun) emitReplay(msg map[string]any) {
	if r.cc != nil && r.cc.init == nil && !r.cc.initDone {
		r.writeLine(msg) // before any turn: no session state to describe yet
		return
	}
	r.emit(msg)
}

// initMessage builds system/init from the daemon's lists: the session's
// model, tools, MCP servers, commands, skills, agents, plugins and
// output style.
func (r headlessRun) initMessage(ctx context.Context, s *state.Session) map[string]any {
	sid := map[string]any{"session_id": r.sid}
	info := s.Info()
	cwd := s.Cwd()
	if cwd == "" {
		cwd = info.WorkspacePath
	}
	mode := s.PermissionMode()
	if mode == "" {
		mode = "default"
	}
	msg := map[string]any{
		"type": "system", "subtype": "init", "cwd": cwd, "session_id": r.sid,
		"tools": []string{}, "mcp_servers": []any{}, "model": s.Model(), "permissionMode": mode,
		"slash_commands": []string{}, "apiKeySource": "none", "claude_code_version": version.String(),
		"sxh_version": version.String(), "output_style": "default", "agents": []string{}, "skills": []string{},
		"plugins": []any{}, "uuid": ccUUID(r.sid, "init"),
	}
	var ml client.ModelList
	if r.link.Call(ctx, "model.list", sid, &ml) == nil && ml.Session != nil {
		if ml.Session.Model != "" {
			msg["model"] = ml.Session.Model
			r.cc.model = ml.Session.Model
		}
	}
	var tools struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if r.link.Call(ctx, "tools.list", sid, &tools) == nil {
		names := make([]string, 0, len(tools.Tools))
		for _, t := range tools.Tools {
			names = append(names, t.Name)
		}
		msg["tools"] = names
	}
	var mcp struct {
		Servers []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
			Scope  string `json:"scope"`
		} `json:"servers"`
	}
	if r.link.Call(ctx, "mcp.list", sid, &mcp) == nil {
		servers := make([]any, 0, len(mcp.Servers))
		for _, sv := range mcp.Servers {
			e := map[string]any{"name": sv.Name, "status": sv.Status}
			if sv.Scope != "" {
				e["source"] = sv.Scope
			}
			servers = append(servers, e)
		}
		msg["mcp_servers"] = servers
	}
	var cmds struct {
		Commands []struct {
			Name     string `json:"name"`
			Kind     string `json:"kind"`
			Unlisted bool   `json:"unlisted"`
		} `json:"commands"`
	}
	slash, skills := []string{}, []string{}
	if r.link.Call(ctx, "commands.list", sid, &cmds) == nil {
		for _, c := range cmds.Commands {
			if c.Unlisted {
				continue // bare mode: runs as /name, listed nowhere
			}
			slash = append(slash, c.Name)
			if c.Kind == "skill" {
				skills = append(skills, c.Name)
			}
		}
	}
	// The local commands print mode runs itself (printCommands).
	for _, name := range printCommandNames() {
		if !containsString(slash, name) {
			slash = append(slash, name)
		}
	}
	msg["slash_commands"], msg["skills"] = slash, skills
	var defs struct {
		Definitions []struct {
			Name string `json:"name"`
		} `json:"definitions"`
	}
	if r.link.Call(ctx, "agent.definitions.list", sid, &defs) == nil {
		names := make([]string, 0, len(defs.Definitions))
		for _, d := range defs.Definitions {
			names = append(names, d.Name)
		}
		msg["agents"] = names
	}
	var plugins struct {
		Plugins []struct {
			Name   string `json:"name"`
			Path   string `json:"path"`
			Source string `json:"source"`
			Status string `json:"status"`
			Error  string `json:"error"`
		} `json:"plugins"`
		Problems []json.RawMessage `json:"problems"`
	}
	if r.link.Call(ctx, "plugin.list", sid, &plugins) == nil {
		list := make([]any, 0, len(plugins.Plugins))
		for _, p := range plugins.Plugins {
			if p.Status != "" && p.Status != "enabled" {
				continue
			}
			list = append(list, map[string]any{"name": p.Name, "path": p.Path, "source": p.Source})
		}
		msg["plugins"] = list
		if len(plugins.Problems) > 0 {
			msg["plugin_errors"] = plugins.Problems
		}
	}
	var styles struct {
		Current string `json:"current"`
	}
	if r.link.Call(ctx, "output_style.list", sid, &styles) == nil && styles.Current != "" {
		msg["output_style"] = styles.Current
	}
	r.initPlaces(ctx, msg, cwd)
	return msg
}

// initPlaces adds the init keys Claude Code 2.1.339 writes about where
// the session works and what it reports to (captured 2026-12-09): the
// start folder, the added directories, the memory folder, the sandbox,
// the commands only an interactive terminal runs, and the fixed answers
// of a client that sends nothing to Anthropic (analytics and product
// feedback off, not served by Anthropic).
func (r headlessRun) initPlaces(ctx context.Context, msg map[string]any, cwd string) {
	sid := map[string]any{"session_id": r.sid}
	msg["original_cwd"] = cwd
	if r.workspace != "" {
		msg["original_cwd"] = r.workspace
	}
	var roots struct {
		Roots []string `json:"roots"`
	}
	msg["additional_directories"] = []string{}
	if r.link.Call(ctx, "workspace.roots", sid, &roots) == nil && roots.Roots != nil {
		msg["additional_directories"] = roots.Roots
	}
	var mem struct {
		Roots map[string]string `json:"roots"`
	}
	if r.link.Call(ctx, "memory.list", sid, &mem) == nil && mem.Roots["project"] != "" {
		msg["memory_paths"] = map[string]string{"auto": strings.TrimSuffix(mem.Roots["project"], "/") + "/"}
	}
	var sb struct {
		Enabled bool `json:"enabled"`
	}
	msg["sandbox_enabled"] = r.link.Call(ctx, "sandbox.status", sid, &sb) == nil && sb.Enabled
	terminal := []string{}
	if slash, ok := msg["slash_commands"].([]string); ok {
		for _, name := range []string{"doctor", "color", "focus", "reload-plugins"} {
			if containsString(slash, name) {
				terminal = append(terminal, name)
			}
		}
	}
	msg["terminal_slash_commands"] = terminal
	msg["analytics_disabled"] = true
	msg["product_feedback_disabled"] = true
	msg["served_by_anthropic"] = false
	msg["view_mode"] = "default"
	msg["written_at"] = ccTime(time.Now())
}

func containsString(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// ccEvent writes the Claude Code messages one daemon event stands for.
func (r headlessRun) ccEvent(s *state.Session, e state.Event, turnID string) {
	c := r.cc
	if c == nil {
		return
	}
	switch e.Type {
	case "agent.started":
		var p struct {
			Model string `json:"model"`
		}
		if e.Decode(&p) == nil && p.Model != "" {
			c.model = p.Model
		}
	case "usage.recorded":
		var p struct {
			TurnID     string `json:"turn_id"`
			Input      int64  `json:"input_tokens"`
			Output     int64  `json:"output_tokens"`
			CacheRead  int64  `json:"cache_read_tokens"`
			CacheWrite int64  `json:"cache_write_tokens"`
			StopReason string `json:"stop_reason"`
			Model      string `json:"model"`
		}
		if e.Decode(&p) == nil && (turnID == "" || p.TurnID == turnID) {
			c.lastUsage = map[string]any{"input_tokens": p.Input, "output_tokens": p.Output,
				"cache_read_input_tokens": p.CacheRead, "cache_creation_input_tokens": p.CacheWrite}
			if p.StopReason != "" {
				c.stopReason = p.StopReason
			}
			if p.Model != "" {
				c.model = p.Model
			}
		}
	case "message.created", "message.updated":
		if e.Item != nil && (turnID == "" || e.Item.TurnID == turnID) {
			r.ccItem(e.Item, nil)
		}
	case "message.delta":
		if !r.partial {
			return
		}
		var p struct {
			ItemID string `json:"item_id"`
			Index  int    `json:"index"`
			Delta  string `json:"delta"`
		}
		if e.Decode(&p) == nil && p.Delta != "" {
			r.emit(map[string]any{"type": "stream_event", "event": map[string]any{"type": "content_block_delta", "index": p.Index,
				"delta": map[string]any{"type": "text_delta", "text": p.Delta}},
				"session_id": r.sid, "parent_tool_use_id": nil, "uuid": ccUUID(r.sid, p.ItemID, fmt.Sprint(e.Sequence), p.Delta, ccTime(e.At()))})
		}
	case "permission.denied", "permission.expired", "permission.cancelled":
		var p struct {
			ApprovalID string `json:"approval_id"`
			CallID     string `json:"call_id"`
			Tool       string `json:"tool"`
			Note       string `json:"note"`
		}
		if e.Decode(&p) != nil {
			return
		}
		if a := s.Approval(p.ApprovalID); a != nil {
			if p.CallID == "" {
				p.CallID = a.CallID
			}
			if p.Tool == "" {
				p.Tool = a.Tool
			}
		}
		r.ccDenied(s, p.CallID, p.Tool, p.Note, e)
	case "permission.blocked":
		var p struct {
			CallID  string `json:"call_id"`
			Tool    string `json:"tool"`
			Reason  string `json:"reason"`
			Message string `json:"message"`
		}
		if e.Decode(&p) != nil {
			return
		}
		if p.Message == "" {
			p.Message = p.Reason
		}
		r.ccDenied(s, p.CallID, p.Tool, p.Message, e)
	case "provider.retrying":
		var p struct {
			Attempt int    `json:"attempt"`
			Max     int    `json:"max_attempts"`
			DelayMs int64  `json:"delay_ms"`
			Kind    string `json:"kind"`
			Error   string `json:"error"`
			Status  int    `json:"status"`
		}
		if e.Decode(&p) != nil {
			return
		}
		// Claude Code numbers the retries from 1 and states the retry
		// limit (the event counts attempts, the first call included);
		// a 5xx is "server_error" (parity harness, 2026-12-09).
		kind := p.Kind
		if kind == "server" {
			kind = "server_error"
		}
		msg := map[string]any{"type": "system", "subtype": "api_retry", "attempt": max(p.Attempt-1, 1), "max_retries": max(p.Max-1, 0),
			"retry_delay_ms": p.DelayMs, "error_status": nil, "error": kind,
			"uuid": ccUUID(r.sid, "retry", fmt.Sprint(p.Attempt), ccTime(e.At())), "session_id": r.sid}
		if p.Status != 0 {
			msg["error_status"] = p.Status
		}
		if p.Kind == "" {
			msg["error"] = p.Error
		}
		r.emit(msg)
	case "hook.executed":
		r.ccHook(e)
	case "hook.progress":
		r.ccHookProgress(e)
	default:
		r.ccTask(s, e)
	}
}

// alwaysHookEvents are the hook events Claude Code streams without
// --include-hook-events.
var alwaysHookEvents = map[string]bool{"SessionStart": true, "Setup": true}

// ccHook writes hook_started and hook_response for one hook run (sxh's
// hook.executed arrives when the hook finished).
func (r headlessRun) ccHook(e state.Event) {
	var p struct {
		Event    string `json:"event"`
		Matcher  string `json:"matcher"`
		Command  string `json:"command"`
		ExitCode int    `json:"exit_code"`
		Blocked  bool   `json:"blocked"`
		TimedOut bool   `json:"timed_out"`
		Message  string `json:"message"`
		Stdout   string `json:"stdout"`
		Stderr   string `json:"stderr"`
		Tool     string `json:"tool"`
		TurnID   string `json:"turn_id"`
	}
	if e.Decode(&p) != nil || p.Event == "" {
		return
	}
	if !r.hookEvents && !alwaysHookEvents[p.Event] {
		return
	}
	name := p.Event
	switch {
	case p.Tool != "":
		name += ":" + p.Tool
	case p.Matcher != "" && p.Matcher != "*":
		name += ":" + p.Matcher
	case p.Event == "SessionStart":
		name += ":" + r.startSource()
	}
	key := hookKey(p.Event, p.TurnID, p.Tool)
	id, open := r.cc.hooksOpen[key]
	if open {
		// hook_started was written when the hook began (hook.progress).
		delete(r.cc.hooksOpen, key)
	} else {
		id = ccUUID(r.sid, "hook", fmt.Sprint(e.Sequence), p.Event, p.Command)
		r.emit(map[string]any{"type": "system", "subtype": "hook_started", "hook_id": id, "hook_name": name, "hook_event": p.Event,
			"uuid": ccUUID(id, "started"), "session_id": r.sid})
	}
	outcome := "success"
	switch {
	case p.TimedOut:
		outcome = "cancelled"
	case p.ExitCode != 0 || p.Blocked:
		outcome = "error"
	}
	stderr := p.Stderr
	if stderr == "" && outcome != "success" {
		stderr = p.Message
	}
	r.emit(map[string]any{"type": "system", "subtype": "hook_response", "hook_id": id, "hook_name": name, "hook_event": p.Event,
		"output": p.Stdout + stderr, "stdout": p.Stdout, "stderr": stderr, "exit_code": p.ExitCode, "outcome": outcome,
		"uuid": ccUUID(id, "response"), "session_id": r.sid})
}

// ccHookProgress follows a hook while it runs (with
// --include-hook-events, or for SessionStart and Setup): the first
// hook.progress of a hook writes its hook_started, every one a
// hook_progress with the hook's status text as output; the hook's
// hook.executed then writes hook_response with the same hook_id.
func (r headlessRun) ccHookProgress(e state.Event) {
	var p struct {
		Event   string `json:"event"`
		State   string `json:"state"`
		Status  string `json:"status"`
		TurnID  string `json:"turn_id"`
		Tool    string `json:"tool"`
		Elapsed int64  `json:"elapsed_ms"`
	}
	if e.Decode(&p) != nil || p.Event == "" || p.State != "running" {
		return
	}
	if !r.hookEvents && !alwaysHookEvents[p.Event] {
		return
	}
	name := p.Event
	if p.Tool != "" {
		name += ":" + p.Tool
	} else if p.Event == "SessionStart" {
		name += ":" + r.startSource()
	}
	key := hookKey(p.Event, p.TurnID, p.Tool)
	id, open := r.cc.hooksOpen[key]
	if !open {
		id = ccUUID(r.sid, "hook", fmt.Sprint(e.Sequence), p.Event, p.TurnID, p.Tool)
		if r.cc.hooksOpen == nil {
			r.cc.hooksOpen = map[string]string{}
		}
		r.cc.hooksOpen[key] = id
		r.emit(map[string]any{"type": "system", "subtype": "hook_started", "hook_id": id, "hook_name": name, "hook_event": p.Event,
			"uuid": ccUUID(id, "started"), "session_id": r.sid})
	}
	r.emit(map[string]any{"type": "system", "subtype": "hook_progress", "hook_id": id, "hook_name": name, "hook_event": p.Event,
		"stdout": "", "stderr": "", "output": p.Status, "uuid": ccUUID(id, fmt.Sprint(e.Sequence), fmt.Sprint(p.Elapsed)), "session_id": r.sid})
}

// ccDenied records a call nobody allowed (a denied or expired prompt, a
// deny rule, the auto mode classifier) and writes permission_denied.
func (r headlessRun) ccDenied(s *state.Session, callID, tool, message string, e state.Event) {
	c := r.cc
	if callID == "" || c.denied[callID] {
		return
	}
	c.denied[callID] = true
	call := c.calls[callID]
	if call.name == "" {
		if it := s.ToolCallItem(callID); it != nil {
			_, call.name, call.input = it.ToolCall()
		}
	}
	if call.name == "" {
		call.name = tool
	}
	if len(call.input) == 0 {
		call.input = json.RawMessage(`{}`)
	}
	c.denials = append(c.denials, ccDenial{ToolName: call.name, ToolUseID: callID, ToolInput: call.input})
	// The message is what the model reads: the call's error result,
	// which follows (ccItem writes the line before it).
	c.pendingDenied[callID] = ccPendingDenial{tool: call.name, reason: message}
}

// ccFlushDenied writes permission_denied for a denied call: before its
// tool result (message is the result's text), or at the end of the turn
// for a call that got none.
func (r headlessRun) ccFlushDenied(callID, message string) {
	p, ok := r.cc.pendingDenied[callID]
	if !ok {
		return
	}
	delete(r.cc.pendingDenied, callID)
	if message == "" {
		message = p.reason
	}
	r.emit(map[string]any{"type": "system", "subtype": "permission_denied", "tool_name": p.tool, "tool_use_id": callID,
		"message": message, "uuid": ccUUID(r.sid, "denied", callID), "session_id": r.sid})
}

// ccItem writes one conversation item as Claude Code's message. parent
// is the tool_use id of the Agent call for a subagent's item (nil for
// the main thread).
func (r headlessRun) ccItem(it *state.Item, parent any) {
	c := r.cc
	if c == nil || c.written[it.ID] {
		return
	}
	base := func(typ string, message map[string]any) map[string]any {
		return map[string]any{"type": typ, "message": message, "parent_tool_use_id": parent, "session_id": r.sid,
			"uuid": ccUUID(it.ID), "timestamp": ccTime(it.CreatedAt)}
	}
	assistant := func(id string, block map[string]any) map[string]any {
		usage := c.lastUsage
		if usage == nil || parent != nil {
			usage = map[string]any{"input_tokens": 0, "output_tokens": 0}
		}
		if id == "" {
			id = it.ID
		}
		return base("assistant", map[string]any{"id": id, "type": "message", "role": "assistant", "model": c.model,
			"content": []any{block}, "stop_reason": nil, "stop_sequence": nil, "usage": usage, "context_management": nil})
	}
	switch it.Type {
	case state.ItemAssistant:
		text := it.Text()
		if strings.TrimSpace(text) == "" {
			return
		}
		c.written[it.ID] = true
		r.emit(assistant("", map[string]any{"type": "text", "text": text}))
	case state.ItemReasoning:
		text := it.ReasoningText()
		if strings.TrimSpace(text) == "" {
			return
		}
		c.written[it.ID] = true
		r.emit(assistant("", map[string]any{"type": "thinking", "thinking": text, "signature": ""}))
	case state.ItemToolCall:
		id, name, args := it.ToolCall()
		if len(args) == 0 {
			args = json.RawMessage(`{}`)
		}
		var resp struct {
			ResponseID string `json:"response_id"`
		}
		_ = json.Unmarshal(it.Content, &resp)
		c.written[it.ID] = true
		if parent == nil {
			c.calls[id] = ccCall{name: name, input: args}
		}
		r.emit(assistant(resp.ResponseID, map[string]any{"type": "tool_use", "id": id, "name": name, "input": args}))
	case state.ItemToolResult:
		id, out, isErr := it.ToolResult()
		c.written[it.ID] = true
		if parent == nil {
			r.ccFlushDenied(id, out)
		}
		block := map[string]any{"type": "tool_result", "tool_use_id": id, "content": out}
		result := any(out)
		if isErr {
			block["is_error"] = true
			result = "Error: " + out
		}
		msg := base("user", map[string]any{"role": "user", "content": []any{block}})
		msg["tool_use_result"] = result
		r.emit(msg)
	case state.ItemUser:
		if parent == nil {
			return // the prompt itself: only --replay-user-messages writes it back
		}
		text := it.Text()
		if strings.TrimSpace(text) == "" {
			return
		}
		c.written[it.ID] = true
		r.emit(base("user", map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": text}}}))
	}
}

// ccLocal writes the synthetic assistant message of a local command
// (Claude Code's model "<synthetic>" message with local_command_source).
func (r headlessRun) ccLocal(name, args, text string) {
	id := ccUUID(r.sid, "local", name, args, ccTime(time.Now()))
	msg := map[string]any{"type": "assistant", "message": map[string]any{"id": id, "type": "message", "role": "assistant",
		"model": "<synthetic>", "content": []any{map[string]any{"type": "text", "text": text}}, "stop_reason": "end_turn",
		"stop_sequence": nil, "usage": map[string]any{"input_tokens": 0, "output_tokens": 0, "cache_creation_input_tokens": 0,
			"cache_read_input_tokens": 0}, "context_management": nil},
		"parent_tool_use_id": nil, "local_command_source": "<local-command-stdout>" + text + "</local-command-stdout>",
		"session_id": r.sid, "uuid": ccUUID(id, "msg"), "timestamp": ccTime(time.Now())}
	if name != "" {
		msg["local_command_run"] = map[string]any{"command": name, "args": args}
	}
	r.emit(msg)
}

// ccResult is Claude Code's result message. Cost, API time and
// modelUsage cover this run only (the session.usage difference across
// the run, children included); usage and num_turns are the main loop's
// turn. total_cost_usd is left out when a model of the run has no price
// (ARCH-04: sxh ships no list prices).
type ccResult struct {
	Type          string                  `json:"type"`
	Subtype       string                  `json:"subtype"`
	IsError       bool                    `json:"is_error"`
	APIError      *int                    `json:"api_error_status"`
	DurationMS    int64                   `json:"duration_ms"`
	DurationAPIMS int64                   `json:"duration_api_ms"`
	NumTurns      int64                   `json:"num_turns"`
	Result        *string                 `json:"result,omitempty"`
	StopReason    *string                 `json:"stop_reason"`
	SessionID     string                  `json:"session_id"`
	TotalCostUSD  *float64                `json:"total_cost_usd,omitempty"`
	Usage         headlessUsage           `json:"usage"`
	ModelUsage    map[string]ccModelUsage `json:"modelUsage"`
	Denials       []ccDenial              `json:"permission_denials"`
	Terminal      string                  `json:"terminal_reason,omitempty"`
	// APIErrorKind is Claude Code's api_error of a turn a provider
	// failure ended (connection_failed, rate_limit, …).
	APIErrorKind string `json:"api_error,omitempty"`
	// APIErrorType is Claude Code's api_error_type: the response body's
	// error.type (authentication_error, invalid_request_error, …).
	APIErrorType string `json:"api_error_type,omitempty"`
	// Claude Code 2.1.339's counters of the print run: one result, no
	// queued turn, no safety stop (sxh has none), and when it was written.
	SafetyStops     int    `json:"safety_stops"`
	QueuedTurnCount int    `json:"queued_turn_count"`
	ResultIndex     int    `json:"result_index"`
	WrittenAt       string `json:"written_at,omitempty"`
	// Errors: the reasons of an error result (Claude Code's errors list).
	Errors []string `json:"errors,omitempty"`
	// StructuredOutput is the input of the turn's successful
	// StructuredOutput call (--json-schema).
	StructuredOutput json.RawMessage `json:"structured_output,omitempty"`
	// LocalCommand names the local command that answered (no model call).
	LocalCommand string `json:"local_command,omitempty"`
	UUID         string `json:"uuid"`
	// sxh's own fields: the daemon's turn, and the calls this run left
	// waiting for another client (--permission-prompts host).
	TurnID           string             `json:"turn_id,omitempty"`
	PendingApprovals []headlessApproval `json:"pending_approvals,omitempty"`
}

// ccModelUsage is one entry of modelUsage, with Claude Code's key names.
type ccModelUsage struct {
	InputTokens              int64    `json:"inputTokens"`
	OutputTokens             int64    `json:"outputTokens"`
	CacheReadInputTokens     int64    `json:"cacheReadInputTokens"`
	CacheCreationInputTokens int64    `json:"cacheCreationInputTokens"`
	WebSearchRequests        int64    `json:"webSearchRequests"`
	CostUSD                  *float64 `json:"costUSD,omitempty"`
	ContextWindow            int      `json:"contextWindow,omitempty"`
	// CostBasis: priced | partly_priced | unpriced.
	CostBasis string `json:"costBasis"`
	Provider  string `json:"provider,omitempty"`
}

// terminalReasons maps a result subtype to Claude Code's terminal_reason.
var terminalReasons = map[string]string{
	"success":                             "completed",
	"error_max_turns":                     "max_turns",
	"error_max_budget_usd":                "budget_exhausted",
	"error_interrupted":                   "aborted_streaming",
	"error_during_execution":              "model_error",
	"error_max_structured_output_retries": "structured_output_retry_exhausted",
	"error_approval_needed":               "approval_needed",
}

// finishCC writes the run's result in the structured formats: the
// result line of stream-json, the result object of json, or the array of
// every message with `json --verbose`.
func (r headlessRun) finishCC(res ccResult) {
	if r.cc != nil {
		for _, id := range sortedKeys(r.cc.pendingDenied) {
			r.ccFlushDenied(id, "")
		}
	}
	if c := r.cc; c != nil && !c.initDone && c.init != nil && (r.format == formatStreamJSON || r.verbose) {
		c.initDone = true
		init := c.init()
		c.init = nil
		r.emit(init)
	}
	switch {
	case r.format == formatStreamJSON:
		r.writeLine(res)
	case r.format == formatJSON && r.verbose && r.cc != nil:
		r.writeLine(append(append([]any(nil), r.cc.collected...), res))
		r.cc.collected = nil
	case r.format == formatJSON:
		r.writeLine(res)
	}
}

// sortedKeys returns a map's keys in order.
func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// warnUnknownModel prints print mode's line for a session model its
// provider's list does not name, as Claude Code 2.1.339 does on stderr
// (`Claude Code doesn't recognize the model "X", so it assumes a context
// window of 1m tokens. …`, captured). sxh assumes no window, so the
// line says that. A list still being fetched says nothing.
func (r headlessRun) warnUnknownModel(ctx context.Context) {
	var ml client.ModelList
	if r.link.Call(ctx, "model.list", map[string]any{"session_id": r.sid}, &ml) != nil || ml.Session == nil {
		return
	}
	if msg := unknownModelLine(ml); msg != "" {
		fmt.Fprintln(r.errw, msg)
	}
}

func unknownModelLine(ml client.ModelList) string {
	provider, model := ml.Session.Provider, ml.Session.Model
	if model == "" {
		return ""
	}
	if _, ok := ml.Find(provider, model); ok {
		return ""
	}
	listed := false
	for _, m := range ml.Models {
		if m.Provider == provider {
			listed = true
		}
	}
	for _, p := range ml.Providers {
		if p.Name != provider {
			continue
		}
		if p.Discovery != nil && p.Discovery.State != "" && p.Discovery.State != "ready" {
			return ""
		}
		// A list that is not complete (no configured or discovered
		// models: only the default model) cannot say a model is unknown.
		if !p.Authoritative {
			return ""
		}
	}
	if !listed {
		return ""
	}
	return `sxh doesn't recognize the model "` + model + `", so its context window is unknown. /model in an interactive session lists the models.`
}

// promptSuggestion prints Claude Code's prompt_suggestion message after
// a turn: what the user might send next, asked from the model as a side
// query (the TUI's suggestion). Nothing is printed without an answer.
func (r headlessRun) promptSuggestion(ctx context.Context) {
	if !r.suggest {
		return
	}
	var res struct {
		Answer string `json:"answer"`
	}
	id := ccUUID(r.sid, "suggest", strconv.FormatInt(time.Now().UnixNano(), 36))
	if r.link.Call(ctx, "session.side_query", map[string]any{"session_id": r.sid, "query_id": id, "purpose": "prompt_suggestion"}, &res) != nil {
		return
	}
	if text := strings.TrimSpace(res.Answer); text != "" {
		r.writeLine(map[string]any{"type": "prompt_suggestion", "suggestion": text, "uuid": id, "session_id": r.sid})
	}
}
