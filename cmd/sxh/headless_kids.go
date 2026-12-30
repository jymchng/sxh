package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// A subagent's lines as they happen (Claude Code 2.1.358, live, parity
// scenario oddagent): stream-json writes each call of an agent when the
// agent makes it, with a task_progress line that says what the call
// does, not once the agent has finished. The run follows the agent's
// session for that: its stored events, in their order. The lines of the
// parent session and of the agent are two streams, and which of two
// lines of different streams comes first is the machine's timing, in
// Claude Code as here; what is fixed is that the agent's lines follow
// its task_started and precede its task_updated and task_notification
// (the parent's subagent.started starts the watch, and its
// subagent.completed reads the agent's session once more, whole).

// ccKid is a subagent whose session the run follows.
type ccKid struct {
	child, parent string
	cs            *state.Session
	stop          context.CancelFunc
	denied        map[string]ccPendingDenial
	// calls: the agent's tool calls written so far (task_progress's
	// tool_uses).
	calls int
}

// agentOf is the subagent child as s knows it, completed with what an
// earlier run of the same input stream knew: a run starts from a
// snapshot of the session, which does not tell everything the events
// before it told (the agent's type, its description, its call, how many
// tools it used).
func (r headlessRun) agentOf(s *state.Session, child string) *state.Subagent {
	a := s.Agents().Get(child)
	if r.cc == nil {
		return a
	}
	old := r.cc.agents[child]
	if a == nil {
		return old
	}
	cp := *a
	if old != nil {
		if cp.Type == "" {
			cp.Type = old.Type
		}
		if cp.Description == "" {
			cp.Description = old.Description
		}
		if cp.CallID == "" {
			cp.CallID = old.CallID
		}
		if cp.StartedAt.IsZero() {
			cp.StartedAt = old.StartedAt
		}
		cp.Background = cp.Background || old.Background
		cp.ToolUseCount = max(cp.ToolUseCount, old.ToolUseCount)
		cp.Tokens = max(cp.Tokens, old.Tokens)
	}
	if r.cc.agents == nil {
		r.cc.agents = map[string]*state.Subagent{}
	}
	r.cc.agents[child] = &cp
	return &cp
}

// kidMsg is a batch of a followed subagent's events.
type kidMsg struct {
	child  string
	events []state.Event
}

// kidEvents is the channel the followed subagents' events arrive on;
// nil (never ready) when the run writes no stream-json lines.
func (r headlessRun) kidEvents() chan kidMsg {
	if r.cc == nil || r.format != formatStreamJSON {
		return nil
	}
	if r.cc.kidMsgs == nil {
		r.cc.kidMsgs = make(chan kidMsg, 256)
	}
	return r.cc.kidMsgs
}

// watchChild starts following a subagent's session (subagent.started)
// and writes what it holds already. ctx is the run's: the watch outlives
// the turn that started the agent.
func (r headlessRun) watchChild(ctx context.Context, s *state.Session, child, parent string) {
	ch := r.kidEvents()
	if ch == nil || child == "" || parent == "" {
		return
	}
	c := r.cc
	if c.kids == nil {
		c.kids = map[string]*ccKid{}
	}
	if c.kids[child] != nil {
		return
	}
	snap, err := r.link.Attach(ctx, child, daemonlink.RoleObserver)
	if err != nil {
		return // its lines are written when it has finished (forwardChild)
	}
	kctx, stop := context.WithCancel(context.WithoutCancel(ctx))
	k := &ccKid{child: child, parent: parent, cs: state.New(), stop: stop, denied: r.childDenials(ctx, child)}
	if k.denied == nil {
		k.denied = map[string]ccPendingDenial{}
	}
	k.cs.Load(snap)
	c.kids[child] = k
	go func() {
		_ = r.link.Stream(kctx, child, snap.Cursor, daemonlink.SenderFunc(func(m tea.Msg) {
			ev, ok := m.(daemonlink.EventsMsg)
			if !ok || len(ev.Events) == 0 {
				return
			}
			select {
			case ch <- kidMsg{child: child, events: ev.Events}:
			case <-kctx.Done():
			}
		}))
	}()
	r.forwardItems(k.cs, k, r.agentOf(s, child), false)
}

// childEvents applies a batch of a followed subagent's events and writes
// the lines of its new items.
func (r headlessRun) childEvents(s *state.Session, m kidMsg) {
	k := r.cc.kids[m.child]
	if k == nil {
		return // it has finished: its session was read whole
	}
	for _, e := range m.events {
		k.cs.Apply(e)
		switch e.Type {
		case "permission.blocked":
			if id, d := blockedCall(e.Payload); id != "" {
				k.denied[id] = d
			}
		case "monitor.started", "monitor.ended":
			// A subagent's monitor is a task of the run too (Claude
			// Code 2.1.358, live, oddprog): its lines are written where
			// the agent's are, before the call's result.
			r.forwardItems(k.cs, k, r.agentOf(s, m.child), false)
			r.ccMonitor(s, e, m.child)
		}
	}
	r.forwardItems(k.cs, k, r.agentOf(s, m.child), false)
}

// kidLateWait is how long the end of a subagent waits for the events of
// its monitors that the watch has not delivered yet.
var kidLateWait = 2 * time.Second

// childMonitors reads what a finished subagent's session tells of its
// monitors: their lines are written from events, which the session's
// snapshot does not have. The daemon stops a foreground agent's monitors
// before it records the agent's end, but the two sessions are two
// streams, and on a slow machine the agent's end can be read first
// (parity run oddprog: the monitor's end was then never written, where
// Claude Code writes it before the agent's). It waits for the watch to
// deliver them, in their place among the agent's lines, and returns
// those that still have not come.
func (r headlessRun) childMonitors(ctx context.Context, s *state.Session, child string) []state.Event {
	if r.cc == nil || r.format != formatStreamJSON {
		return nil
	}
	var page struct {
		Events []events.Envelope `json:"events"`
	}
	if err := r.link.Call(ctx, "events.replay", map[string]any{"session_id": child, "after": 0, "types": []string{"monitor.started", "monitor.ended"}}, &page); err != nil {
		return nil
	}
	missing := func() []state.Event {
		ts := r.cc.taskState()
		var out []state.Event
		for _, env := range page.Events {
			var p struct {
				ID string `json:"monitor_id"`
			}
			e := state.Event{Envelope: env}
			if e.Decode(&p) != nil || p.ID == "" || ts.ended[p.ID] || e.Type == "monitor.started" && ts.started[p.ID] {
				continue
			}
			out = append(out, e)
		}
		return out
	}
	late := missing()
	if len(late) == 0 || r.cc.kids[child] == nil {
		return late
	}
	timeout := time.NewTimer(kidLateWait)
	defer timeout.Stop()
	for len(late) > 0 {
		select {
		case m := <-r.kidEvents():
			r.childEvents(s, m) // another agent's too, as ever
			late = missing()
		case <-timeout.C:
			return late
		case <-ctx.Done():
			return late
		}
	}
	return nil
}

// unwatchChild ends the watch of a subagent that has finished and
// returns it (nil for one that was not followed).
func (r headlessRun) unwatchChild(child string) *ccKid {
	if r.cc == nil || r.cc.kids[child] == nil {
		return nil
	}
	k := r.cc.kids[child]
	k.stop()
	delete(r.cc.kids, child)
	return k
}

// blockedCall reads a permission.blocked payload: the call nobody
// allowed and what the model was told.
func blockedCall(payload json.RawMessage) (string, ccPendingDenial) {
	var p struct {
		CallID  string `json:"call_id"`
		Tool    string `json:"tool"`
		Reason  string `json:"reason"`
		Message string `json:"message"`
	}
	if json.Unmarshal(payload, &p) != nil || p.CallID == "" || p.Tool == "" {
		return "", ccPendingDenial{}
	}
	if p.Message == "" {
		p.Message = p.Reason
	}
	return p.CallID, ccPendingDenial{tool: p.Tool, reason: p.Message}
}

// ccCallProgress writes the task_progress of a subagent's tool call
// (Claude Code 2.1.358, live, oddagent): what the call does, the tool, how
// many calls the agent has made and how long it has run.
func (r headlessRun) ccCallProgress(a *state.Subagent, k *ccKid, it *state.Item) {
	ts := r.cc.taskState()
	if a == nil || !ts.started[a.ChildID] || ts.ended[a.ChildID] {
		return
	}
	_, name, args := it.ToolCall()
	desc := callActivity(name, args, k.cs.Info().WorkspacePath)
	if desc == "" {
		desc = a.Description
	}
	at := state.Event{}
	at.OccurredAt = it.CreatedAt
	at.Sequence = it.Seq
	ts.progress[a.ChildID] = "" // the summary's line is its own
	r.emit(r.taskMsg("task_progress", a.ChildID, at, map[string]any{
		"tool_use_id": a.CallID, "description": desc, "subagent_type": a.Type,
		"usage": map[string]any{"total_tokens": callTokens(it, args), "tool_uses": k.calls,
			"duration_ms": max(it.CreatedAt.Sub(a.StartedAt).Milliseconds(), 0)},
		"last_tool_name": name,
	}))
}

// callActivity is what a tool call does, as Claude Code 2.1.358's
// task_progress says it (live, parity runs oddagent, oddrefuse and
// oddprog), "" for a tool without such a text (the line then has the
// agent's description: Skill, an MCP tool, ToolSearch, TodoWrite, the
// task tools, SendMessage, LSP, CronCreate, a tool that does not exist,
// and a call without the value its text is made of):
//
//   - Bash: "Running <description>", else "Running <command>";
//   - Read, Write, Edit: "Reading", "Writing", "Editing <file>";
//     NotebookEdit: "Editing notebook <file>";
//   - Glob: "Finding <pattern>"; Grep: "Searching for <pattern>";
//     WebSearch: "Searching for <query>"; WebFetch: "Fetching <url>";
//   - Monitor: "Monitoring: <description>";
//   - Agent: the call's description.
//
// A file in the working folder is named by its path from there
// ("sub/deep/new.txt"), any other by the path as the call gave it
// ("<ws>/../outside.txt", not made shorter). A command, a pattern, a
// query and a URL of more than 50 characters are cut to 49 and "…";
// descriptions and files are not cut. Nothing is trimmed: a command
// keeps its line breaks and its spaces.
func callActivity(name string, args json.RawMessage, cwd string) string {
	var in struct {
		Command     string `json:"command"`
		Description string `json:"description"`
		Path        string `json:"file_path"`
		Notebook    string `json:"notebook_path"`
		Pattern     string `json:"pattern"`
		Query       string `json:"query"`
		URL         string `json:"url"`
	}
	_ = json.Unmarshal(args, &in)
	with := func(verb, arg string) string {
		if arg == "" {
			return ""
		}
		return verb + arg
	}
	cut := func(s string) string {
		if r := []rune(s); len(r) > activityWidth {
			return string(r[:activityWidth-1]) + "…"
		}
		return s
	}
	file := func(p string) string {
		if rel, err := filepath.Rel(cwd, p); cwd != "" && p != "" && err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return rel
		}
		return p
	}
	switch name {
	case "Bash":
		if in.Description != "" {
			return "Running " + in.Description
		}
		return with("Running ", cut(in.Command))
	case "Read":
		return with("Reading ", file(in.Path))
	case "Write":
		return with("Writing ", file(in.Path))
	case "Edit":
		return with("Editing ", file(in.Path))
	case "NotebookEdit":
		return with("Editing notebook ", file(in.Notebook))
	case "Glob":
		return with("Finding ", cut(in.Pattern))
	case "Grep":
		return with("Searching for ", cut(in.Pattern))
	case "WebSearch":
		return with("Searching for ", cut(in.Query))
	case "WebFetch":
		return with("Fetching ", cut(in.URL))
	case "Monitor":
		return with("Monitoring: ", in.Description)
	case "Agent", "Task":
		return in.Description
	}
	return ""
}

// activityWidth is the longest command, pattern, query or URL a
// task_progress shows whole.
const activityWidth = 50

// callTokens is task_progress's usage.total_tokens at a tool call:
// Claude Code 2.1.358 (live, oddagent: responses with a usage of 100, 200
// and 300 input tokens) gives the input side of the response's usage as
// its message_start reported it, plus a quarter of the length of the
// call's input as the model sent it, rounded down. The response's own
// output_tokens come later and are not in it.
func callTokens(it *state.Item, args json.RawMessage) int64 {
	var c struct {
		StartUsage map[string]int64 `json:"start_usage"`
	}
	_ = json.Unmarshal(it.Content, &c)
	n := c.StartUsage["input_tokens"] + c.StartUsage["cache_creation_input_tokens"] + c.StartUsage["cache_read_input_tokens"]
	return n + int64(len(args)/4)
}
