package events

import (
	"fmt"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
)

func init() {
	keep := func(name string, s host.EventSpec) {
		old, _ := host.Spec(name)
		s.Name, s.Budget, s.WallClock, s.CallCap = name, old.Budget, old.WallClock, old.CallCap
		host.RegisterEvent(s)
	}
	keep("session.start", host.EventSpec{Pinned: []string{"surface", "isInteractive"}, Validate: ev3Strings("cwd")})
	keep("session.end", host.EventSpec{Pinned: []string{"reason", "sessionId", "resume"}, Validate: ev3Strings("sessionId")})
	keep("session.state", host.EventSpec{Pinned: []string{"status", "waitingFor"}, Validate: ev3Strings("status")})
	keep("session.stop", host.EventSpec{Pinned: []string{"source", "via"}, Validate: ev3Bools("isTurnRunning")})
	keep("session.attach", host.EventSpec{Pinned: []string{"surface", "clientId", "viewport"}, Validate: ev3Strings("clientId")})
	keep("session.detach", host.EventSpec{Pinned: []string{"surface", "clientId", "reason"}, Validate: ev3Strings("clientId")})
	keep("session.receive", host.EventSpec{Pinned: []string{"origin", "event", "agentId"}, Validate: validateReceive})
	keep("session.send", host.EventSpec{Pinned: []string{"origin", "agentId"}, Validate: validateSend})
	keep("session.measure", host.EventSpec{Pinned: []string{"context", "rateLimits", "cost", "promptCache"}, Validate: validateChanged})
	keep("session.compact", host.EventSpec{Pinned: []string{"trigger", "agentId"}})
	keep("session.load", host.EventSpec{Validate: validateLoad})
	keep("session.append", host.EventSpec{Pinned: []string{"door", "origin", "uuid", "agentId"}})
}

func ev3Bools(keys ...string) func(host.Value) error {
	return func(r host.Value) error {
		for _, k := range keys {
			v, ok := jsrt.Field(r, k)
			if !ok {
				return fmt.Errorf("%s is missing", k)
			}
			if _, b := v.(bool); !b {
				return fmt.Errorf("%s is not a boolean", k)
			}
		}
		return nil
	}
}

func validateReceive(r host.Value) error {
	if c, ok := jsrt.Field(r, "consumed"); ok {
		if _, s := c.(string); !s {
			return fmt.Errorf("consumed is not a string")
		}
		return nil
	}
	return ev3Strings("text")(r)
}

func validateSend(r host.Value) error {
	v, ok := jsrt.Field(r, "isDelivered")
	if !ok {
		return fmt.Errorf("isDelivered is missing")
	}
	b, isBool := v.(bool)
	if !isBool {
		return fmt.Errorf("isDelivered is not a boolean")
	}
	if !b {
		return ev3Strings("reason")(r)
	}
	return nil
}

func validateChanged(r host.Value) error {
	v, ok := jsrt.Field(r, "changed")
	if !ok {
		return fmt.Errorf("changed is missing")
	}
	if _, l := v.([]any); !l {
		return fmt.Errorf("changed is not an array")
	}
	return nil
}

func validateLoad(r host.Value) error {
	if s, ok := jsrt.Field(r, "skip"); ok {
		if _, str := s.(string); !str {
			return fmt.Errorf("skip is not a string")
		}
		return nil
	}
	return ev3Strings("id")(r)
}

// SessionState is session.state's e: {status, waitingFor?}.
func SessionState(status, waitingFor string) *jsrt.Object {
	e := jsrt.NewObject("status", status)
	if waitingFor != "" {
		e.Set("waitingFor", waitingFor)
	}
	return e
}

// SessionStop is session.stop's e: {isTurnRunning, source?, via?}.
func SessionStop(running bool, source, via string) *jsrt.Object {
	e := jsrt.NewObject("isTurnRunning", running)
	if source != "" {
		e.Set("source", source)
	}
	if via != "" {
		e.Set("via", via)
	}
	return e
}

// SessionAttach is session.attach's e: {surface, clientId}.
func SessionAttach(surface, clientID string) *jsrt.Object {
	return jsrt.NewObject("surface", surface, "clientId", clientID)
}

// SessionDetach is session.detach's e: {surface, clientId, reason}.
func SessionDetach(surface, clientID, reason string) *jsrt.Object {
	return jsrt.NewObject("surface", surface, "clientId", clientID, "reason", reason)
}

// SessionReceive is session.receive's e: {origin: {kind}, text,
// agentId?}.
func SessionReceive(kind, text, agentID string) *jsrt.Object {
	return withAgent(jsrt.NewObject("origin", jsrt.NewObject("kind", kind), "text", text), agentID)
}

// Received reads session.receive's answer: the text to queue, or
// consumed (nothing is queued).
func Received(r host.Value) (text string, consumed bool) {
	if _, ok := jsrt.Field(r, "consumed"); ok {
		return "", true
	}
	return jsrt.StringField(r, "text"), false
}

// SessionSend is session.send's e: {to, text, origin, agentId?}.
func SessionSend(to, text string, origin *jsrt.Object, agentID string) *jsrt.Object {
	if origin == nil {
		origin = jsrt.NewObject("kind", "model")
	}
	return withAgent(jsrt.NewObject("to", to, "text", text, "origin", origin), agentID)
}

// Message is one transcript message as $.session.messages() and the
// session events read it (SessionMessage).
type Message struct {
	Role        string // user, assistant
	Text        string
	ToolUses    []ToolUse
	ToolResults []ToolResult
	UUID        string
	Name        string
	Data        any
	// Handle is the engine's token on a message it hands a
	// session.compact hook, so a list handed back maps to its own
	// messages; "" on any other read and on a message a hook built.
	Handle string
}

// ToolUse summarizes a tool call (ToolUseSummary).
type ToolUse struct {
	ID, Name string
	Input    any
}

// ToolResult summarizes a tool result (ToolResultSummary).
type ToolResult struct {
	ToolUseID, Text string
	IsError         bool
}

// Value renders the message.
func (m Message) Value() *jsrt.Object {
	uses := make([]any, 0, len(m.ToolUses))
	for _, u := range m.ToolUses {
		uses = append(uses, jsrt.NewObject("id", u.ID, "name", u.Name, "input", u.Input))
	}
	o := jsrt.NewObject("role", m.Role, "text", m.Text, "toolUses", uses)
	if len(m.ToolResults) > 0 {
		res := make([]any, 0, len(m.ToolResults))
		for _, r := range m.ToolResults {
			x := jsrt.NewObject("tool_use_id", r.ToolUseID, "text", r.Text)
			if r.IsError {
				x.Set("isError", true)
			}
			res = append(res, x)
		}
		o.Set("toolResults", res)
	}
	if m.UUID != "" {
		o.Set("uuid", m.UUID)
	}
	if m.Name != "" {
		o.Set("name", m.Name)
	}
	if m.Data != nil {
		o.Set("data", m.Data)
	}
	if m.Handle != "" {
		o.Set("handle", m.Handle)
	}
	return o
}

// ReadMessages reads a list of SessionMessage values a hook handed up
// (or passed to next): role, text, toolUses, toolResults and the
// engine's handle. Entries that are not objects are left out.
func ReadMessages(v any) []Message {
	list, _ := v.([]any)
	out := make([]Message, 0, len(list))
	for _, x := range list {
		switch x.(type) {
		case *jsrt.Object, map[string]any:
		default:
			continue
		}
		m := Message{Role: jsrt.StringField(x, "role"), Text: jsrt.StringField(x, "text"), Handle: jsrt.StringField(x, "handle")}
		if m.Role != "assistant" {
			m.Role = "user"
		}
		uses, _ := jsrt.Field(x, "toolUses")
		for _, u := range asList(uses) {
			in, _ := jsrt.Field(u, "input")
			m.ToolUses = append(m.ToolUses, ToolUse{ID: jsrt.StringField(u, "id"), Name: jsrt.StringField(u, "name"), Input: in})
		}
		results, _ := jsrt.Field(x, "toolResults")
		for _, r := range asList(results) {
			isErr, _ := jsrt.Field(r, "isError")
			b, _ := isErr.(bool)
			m.ToolResults = append(m.ToolResults, ToolResult{ToolUseID: jsrt.StringField(r, "tool_use_id"), Text: jsrt.StringField(r, "text"), IsError: b})
		}
		out = append(out, m)
	}
	return out
}

func asList(v any) []any {
	l, _ := v.([]any)
	return l
}

// Messages renders a transcript.
func Messages(list []Message) []any {
	out := make([]any, 0, len(list))
	for _, m := range list {
		out = append(out, m.Value())
	}
	return out
}

// SessionCompact is session.compact's e: {trigger, agentId?,
// instructions?, messages}.
func SessionCompact(trigger, agentID, instructions string, msgs []Message) *jsrt.Object {
	e := withAgent(jsrt.NewObject("trigger", trigger), agentID)
	if instructions != "" {
		e.Set("instructions", instructions)
	}
	e.Set("messages", Messages(msgs))
	return e
}

// CompactMessages reads the messages of session.compact's answer
// (SessionCompacted.messages: what the transcript becomes); ok is false
// when the answer has none.
func CompactMessages(r host.Value) ([]Message, bool) {
	v, ok := jsrt.Field(r, "messages")
	if !ok {
		return nil, false
	}
	if _, isList := v.([]any); !isList {
		return nil, false
	}
	return ReadMessages(v), true
}

// CompactAnswer reads session.compact's answer: a skip reason, or the
// summary text a hook made itself.
func CompactAnswer(r host.Value) (skip, summary string) {
	if s := jsrt.StringField(r, "skip"); s != "" {
		return s, ""
	}
	return "", jsrt.StringField(r, "summary")
}

// SessionMeasure is session.measure's e.
func SessionMeasure(used, window int64, cost float64, changed []string) *jsrt.Object {
	ctx := jsrt.NewObject("used", float64(used), "window", float64(window))
	if window > 0 {
		ctx.Set("percent", float64(used)*100/float64(window))
	}
	e := jsrt.NewObject("context", ctx, "rateLimits", []any{})
	if cost > 0 {
		e.Set("cost", jsrt.NewObject("usd", cost))
	}
	e.Set("changed", ev3List(changed))
	return e
}

// SessionChangedCore is the core answer {changed} of session.measure.
func SessionChangedCore(e host.Value) host.Value {
	c, _ := jsrt.Field(e, "changed")
	return jsrt.NewObject("changed", c)
}

// AppendRow is a plugin's $.session.append row.
type AppendRow struct {
	Plugin  string
	Type    string // user, system
	Name    string // <plugin>.<row>, or ""
	Texts   []string
	Data    any
	HasData bool
	AgentID string
	UUID    string
}

// CallResult is what $.agent.call answers: the tool's text and result,
// or why it was refused.
type CallResult struct {
	Text    string
	Result  any
	IsError bool
	Deny    string
	Context []string
}

// Value is the call's answer as a plugin reads it.
func (r CallResult) Value() *jsrt.Object {
	if r.Deny != "" {
		return jsrt.NewObject("deny", r.Deny)
	}
	o := jsrt.NewObject("result", r.Result, "text", r.Text)
	if r.Result == nil {
		o.Set("result", r.Text)
	}
	if r.IsError {
		o.Set("isError", true)
	}
	if len(r.Context) > 0 {
		list := make([]any, len(r.Context))
		for i, c := range r.Context {
			list[i] = c
		}
		o.Set("context", list)
	}
	return o
}

// AppendMessage is the row as session.append's e and answer carry it.
func AppendMessage(row AppendRow) *jsrt.Object {
	content := make([]any, len(row.Texts))
	for i, t := range row.Texts {
		content[i] = jsrt.NewObject("type", "text", "text", t)
	}
	m := jsrt.NewObject("type", row.Type)
	if row.Name != "" {
		m.Set("name", row.Name)
	}
	if row.Type == "user" {
		m.Set("role", "user")
		m.Set("isMeta", true)
	}
	m.Set("content", content)
	if row.HasData {
		m.Set("data", row.Data)
	}
	return m
}

// LoadPlan is what $.session.load does with rows: the item a rewind or
// branch keeps the conversation through ("" when no row has a handle:
// the cut is before First, the conversation's first message), and the
// rows with no handle, user texts that join as the plugin's notes.
type LoadPlan struct {
	AtItem, First string
	Notes         []string
}
