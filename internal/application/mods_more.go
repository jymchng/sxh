package application

// $.session.append, $.agent.call and $.agent.register: the engine side
// (internal/mods/nouns), as Claude Code 2.1.341 does them (checked live:
// a plugin's user row reaches the model as "<system-reminder>\nNote from
// the <plugin> plugin, not from the user:\n<text>\n</system-reminder>"
// before the next prompt; a registered type is announced as "New agent
// types are now available for the Agent tool:\n- <plugin>:<name>:
// <description> (Tools: All tools)").

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/mods/events"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// SubtypeModRow marks the system item of a plugin's named or notice row
// ($.session.append {type: "system"}).
const SubtypeModRow = "mod_row"

// modNote is a plugin's user row waiting for the next request of its
// loop.
type modNote struct {
	plugin, text, uuid string
}

var (
	modNotesMu sync.Mutex
	modNotes   = map[string][]modNote{} // session (the loop's) -> notes
)

// ModsAppend keeps a plugin's row: a user row waits for the next
// request of its loop (the agent's session, or the main one); a system
// row is stored at once as a notice.
func (s *Services) ModsAppend(ctx context.Context, sessionID string, row events.AppendRow) (string, error) {
	target := sessionID
	if row.AgentID != "" {
		target = row.AgentID
	}
	if _, err := s.SessionGet(ctx, target); err != nil {
		return "", fmt.Errorf("refused: no agent %s in this session", row.AgentID)
	}
	if row.Type == "user" {
		if len(row.Texts) == 0 { // a named row with no block: joins at once
			return row.UUID, s.appendModRow(ctx, target, row)
		}
		modNotesMu.Lock()
		for _, t := range row.Texts {
			modNotes[target] = append(modNotes[target], modNote{plugin: row.Plugin, text: t, uuid: row.UUID})
		}
		modNotesMu.Unlock()
		return row.UUID, nil
	}
	return row.UUID, s.appendModRow(ctx, target, row)
}

// appendModRow stores a plugin's notice row.
func (s *Services) appendModRow(ctx context.Context, sessionID string, row events.AppendRow) error {
	text := strings.Join(row.Texts, "\n")
	content := map[string]any{"text": text, "level": "glyph_notice", "subtype": SubtypeModRow, "plugin": row.Plugin, "uuid": row.UUID}
	if row.Name != "" {
		content["name"] = row.Name
	}
	if row.HasData {
		content["data"] = row.Data
	}
	return s.AppendHookRow(ctx, sessionID, "", content)
}

// takeModNotes are a loop's waiting user rows, each as "Note from the
// <plugin> plugin, not from the user:\n<text>".
func takeModNotes(sessionID string) []string {
	modNotesMu.Lock()
	notes := modNotes[sessionID]
	delete(modNotes, sessionID)
	modNotesMu.Unlock()
	var out []string
	for _, n := range notes {
		text := strings.TrimSpace(n.text)
		text = strings.TrimSuffix(strings.TrimPrefix(text, "<system-reminder>"), "</system-reminder>")
		out = append(out, "Note from the "+n.plugin+" plugin, not from the user:\n"+strings.Trim(text, "\n"))
	}
	return out
}

// NoticeModNotes is the notice kind of the plugin rows that arrive while
// a turn runs: Claude Code 2.1.341 sends them in the next request of the
// turn as a system message right after the tool results (live).
const NoticeModNotes = "mod_notes"

// modNotesNotice is the mid-turn delivery of plugin rows.
func (m *modsModule) modNotesNotice(_ context.Context, info agent.TurnInfo, _ string) (string, string, error) {
	notes := takeModNotes(info.SessionID)
	if len(notes) == 0 {
		return "", "", nil
	}
	return strings.Join(notes, "\n\n"), fmt.Sprintf("%s#%d", info.TurnID, modNotesSeq.Add(1)), nil
}

var modNotesSeq atomic.Int64

// withModNotes puts a loop's waiting plugin notes first in a starting
// prompt's reads.
func withModNotes(sessionID string, read *mentionRead) *mentionRead {
	notes := takeModNotes(sessionID)
	if len(notes) == 0 {
		return read
	}
	if read == nil {
		read = &mentionRead{}
	}
	for i := range read.images {
		read.images[i].At += len(notes)
	}
	for i, n := range notes {
		notes[i] = reminder(n) // before the prompt, in the user turn
	}
	read.texts = append(notes, read.texts...)
	return read
}

// modRowMessage reads a plugin's notice row back for $.session.messages.
func modRowMessage(it *conversation.Item) (events.Message, bool) {
	if it.Type != conversation.System {
		return events.Message{}, false
	}
	var c map[string]any
	if json.Unmarshal(it.Content, &c) != nil || c["subtype"] != SubtypeModRow {
		return events.Message{}, false
	}
	m := events.Message{Role: "system", UUID: it.ID}
	m.Text, _ = c["text"].(string)
	m.Name, _ = c["name"].(string)
	if id, _ := c["uuid"].(string); id != "" {
		m.UUID = id
	}
	m.Data = c["data"]
	return m, true
}

// --- $.agent.call -------------------------------------------------------------

// ModsAgentCall runs a tool as an agent's own call: the agent's session
// (the main one when agentID is ""), its tools, rules, hooks and dialog.
func (s *Services) ModsAgentCall(ctx context.Context, sessionID, agentID, tool, callID string, input any) (events.CallResult, error) {
	target := sessionID
	if agentID != "" {
		sess, err := s.SessionGet(ctx, agentID)
		if err != nil || s.modsRootOf(ctx, agentID) != s.modsRootOf(ctx, sessionID) {
			return events.CallResult{Deny: "no agent " + agentID + " this session can run from"}, nil
		}
		target = sess.ID
	}
	raw, err := json.Marshal(input)
	if err != nil || string(raw) == "null" {
		raw = []byte("{}")
	}
	sess, err := s.SessionGet(ctx, target)
	if err != nil {
		return events.CallResult{}, err
	}
	res, err := s.RunSessionTool(ctx, target, sess.CurrentTurnID, callID, "agent", tool, raw)
	if err != nil {
		if ctx.Err() != nil {
			return events.CallResult{Deny: "the call was cut"}, nil
		}
		return events.CallResult{}, err
	}
	if res.NotRun {
		return events.CallResult{Deny: res.Output}, nil
	}
	out := events.CallResult{Text: res.Output, IsError: res.IsError}
	if v, ok := res.Data["result"]; ok {
		out.Result = v
	}
	return out, nil
}

// --- $.agent.register -----------------------------------------------------------

// regAgent is one registered agent type.
type regAgent struct {
	def    agents.Definition
	seq    int
	plugin string
}

// BareAgentNames are the agent names Claude Code ships and leaves to a
// plugin: the first plugin that registers one, written as a literal,
// gets it without the "<plugin>:" prefix. Claude Code 2.1.341 leaves
// none (live: Explore, Plan, general-purpose, claude, statusline-setup,
// claude-code-guide, fork, verification, web-fetch and others written
// as literals all came back as "<plugin>:<name>"), so the set is empty;
// a build that leaves names adds them here.
var BareAgentNames = map[string]bool{}

var (
	regAgentsMu  sync.Mutex
	regAgents    = map[string]map[string]regAgent{} // root session -> name -> type
	regAgentsSeq int
)

// ModsAgentRegister defines a plugin's agent type for the session, from
// the next turn on, named <plugin>:<name>.
func (s *Services) ModsAgentRegister(ctx context.Context, sessionID, plugin string, spec map[string]any) (string, func(), error) {
	short, _ := spec["name"].(string)
	if short == "" || strings.ContainsAny(short, ": \t\n") {
		return "", nil, fmt.Errorf("the spec's name %q is not an agent name", short)
	}
	root := s.modsRootOf(ctx, sessionID)
	name := plugin + ":" + short
	if BareAgentNames[short] {
		regAgentsMu.Lock()
		if cur, ok := regAgents[root][short]; !ok || cur.plugin == plugin {
			name = short // the first plugin to register it keeps it
		}
		regAgentsMu.Unlock()
	}
	body := map[string]any{}
	for k, v := range spec {
		if k != "name" {
			body[k] = v
		}
	}
	raw, _ := json.Marshal(map[string]any{short: body})
	defs, err := agents.ParseJSONAgents(raw)
	if err != nil {
		return "", nil, err
	}
	if len(defs) != 1 {
		return "", nil, fmt.Errorf("the spec does not define one agent")
	}
	def := defs[0]
	def.Name, def.Source = name, agents.SourceRegistered
	regAgentsMu.Lock()
	regAgentsSeq++
	seq := regAgentsSeq
	if regAgents[root] == nil {
		regAgents[root] = map[string]regAgent{}
	}
	regAgents[root][name] = regAgent{def: def, seq: seq, plugin: plugin}
	regAgentsMu.Unlock()
	dispose := func() {
		regAgentsMu.Lock()
		defer regAgentsMu.Unlock()
		// Nothing goes once the name was registered again.
		if cur, ok := regAgents[root][name]; ok && cur.seq == seq {
			delete(regAgents[root], name)
		}
	}
	return name, dispose, nil
}

// registeredAgents is the SessionAgentProvider of the plugins' types.
func (m *modsModule) registeredAgents(ctx context.Context, sessionID, _ string) []agents.Definition {
	root := m.s.modsRootOf(ctx, sessionID)
	regAgentsMu.Lock()
	defer regAgentsMu.Unlock()
	var out []agents.Definition
	for _, r := range regAgents[root] {
		out = append(out, r.def)
	}
	return out
}

// dropRegistered forgets a root session's registered types (its mods
// ended).
func dropRegistered(root string) {
	regAgentsMu.Lock()
	delete(regAgents, root)
	regAgentsMu.Unlock()
	modNotesMu.Lock()
	delete(modNotes, root)
	modNotesMu.Unlock()
}

// ModsLoadPlan reads $.session.load's rows against the session's
// conversation: the rows with a handle must be its opening messages, in
// order (Claude Code binds them as they are); a row with no handle is a
// user text, sent as the plugin's note.
func (s *Services) ModsLoadPlan(ctx context.Context, sessionID string, rows []map[string]any) (events.LoadPlan, error) {
	msgs, lasts, err := s.modsMessages(ctx, sessionID, "")
	if err != nil {
		return events.LoadPlan{}, err
	}
	var plan events.LoadPlan
	if len(msgs) > 0 {
		plan.First = msgs[0].UUID
	}
	next := 0
	for i, r := range rows {
		handle, _ := r["handle"].(string)
		if handle == "" {
			role, _ := r["role"].(string)
			text, _ := r["text"].(string)
			if role != "user" || strings.TrimSpace(text) == "" {
				return events.LoadPlan{}, fmt.Errorf("refused: row %d has no handle and is not a user text", i)
			}
			plan.Notes = append(plan.Notes, text)
			continue
		}
		if next >= len(msgs) || msgs[next].UUID != handle {
			return events.LoadPlan{}, fmt.Errorf("refused: row %d's handle is not the conversation's next message (rows with handles open the conversation, in order)", i)
		}
		plan.AtItem = lasts[next]
		next++
	}
	return plan, nil
}

// ModsBranch copies the session's conversation through atItem into a
// new session (session.fork {at_item_id}) and returns its id.
func (s *Services) ModsBranch(ctx context.Context, sessionID, atItem string) (string, error) {
	f := s.sessionBrancherFn()
	if f == nil {
		return "", fmt.Errorf("refused: this daemon branches no conversation")
	}
	return f(ctx, sessionID, atItem)
}
