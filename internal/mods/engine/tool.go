// Package engine raises area 2's engine events (docs/mods/sxh-plan.md
// §5) where sxh's engine does what they describe, through the seams in
// internal/tools, internal/hooks and internal/extensions: the tool
// events (tool.call, tool.check, tool.run, tool.list, tool.describe,
// tool.offer, tool.judge), command.run and command.describe,
// config.set and config.describe, skill.prompt, vcs.* and classic.*.
// It also binds the engine side of the nouns in internal/mods/nouns and
// serves the tools mods register as mcp__<plugin>__<name>.
//
// A session's mods live in the host area 3 opens for the root session
// (host.Sessions); a subagent's events go to its root's host with
// agentId. Where no host is open, or no hook selects an event, sxh does
// what it did before mods.
package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
	"github.com/sxh-io/sxh/internal/mods/nouns"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workspace"
)

// The event specs area 2 owns: result checks and pinned fields.
func init() {
	toolSpec := func(name string, pins []string, v func(host.Value) error) {
		s, _ := host.Spec(name)
		s.Pinned, s.Validate = pins, v
		host.RegisterEvent(s)
	}
	toolSpec("tool.call", []string{"tool", "tool_use_id", "agentId"}, validateToolResult)
	toolSpec("tool.run", []string{"tool", "tool_use_id", "agentId"}, validateToolResult)
	toolSpec("tool.check", []string{"tool", "input", "tool_use_id", "agentId", "ceiling", "isCeilingUnread", "op", "approver", "isReadOnly"}, validateDecision)
	toolSpec("tool.judge", []string{"tool", "input", "tool_use_id", "agentId", "ceiling", "isCeilingUnread", "op", "approver", "isReadOnly"}, validateDecision)
	toolSpec("tool.describe", []string{"tool", "provider", "mcpServer"}, func(r host.Value) error {
		if _, ok := field(r, "description").(string); !ok {
			return fmt.Errorf("description is not a string")
		}
		return nil
	})
	toolSpec("tool.offer", []string{"tool", "provider", "for", "agentId", "subagentType"}, func(r host.Value) error {
		if _, ok := field(r, "isOffered").(bool); !ok {
			return fmt.Errorf("isOffered is not a boolean")
		}
		return nil
	})
	application.RegisterModule("mods-engine", func() application.Module { return &module{} })
}

func field(v host.Value, k string) host.Value {
	x, _ := jsrt.Field(v, k)
	return x
}

func validateToolResult(r host.Value) error {
	if _, ok := r.(*jsrt.Object); !ok {
		return fmt.Errorf("not an object")
	}
	if d, ok := jsrt.Field(r, "deny"); ok {
		if _, isStr := d.(string); !isStr {
			return fmt.Errorf("deny is not a string")
		}
		return nil
	}
	if c, ok := jsrt.Field(r, "context"); ok {
		list, isList := c.([]any)
		if !isList {
			return fmt.Errorf("context is not a list of strings")
		}
		for _, s := range list {
			if _, isStr := s.(string); !isStr {
				return fmt.Errorf("context is not a list of strings")
			}
		}
	}
	return nil
}

func validateDecision(r host.Value) error {
	switch jsrt.StringField(r, "decision") {
	case "allow", "ask", "deny":
		return nil
	}
	return fmt.Errorf("decision is not allow, ask or deny")
}

// --- the daemon module ------------------------------------------------------

// module is the engine's daemon module. Its Init registers the
// daemon's services (daemons.go) and, once per process, the seams the
// other packages call (the same functions for every daemon: each finds
// its session's daemon).
type module struct{ s *application.Services }

var seamsOnce sync.Once

func (*module) Name() string                  { return "mods-engine" }
func (*module) Recover(context.Context) error { return nil }
func (m *module) Close(context.Context) error {
	if m.s != nil {
		removeDaemon(m.s)
	}
	return nil
}
func (m *module) Init(s *application.Services) error {
	m.s = s
	addDaemon(s)
	seamsOnce.Do(setSeams)
	s.AddHooks(&agent.Hooks{ToolFilters: []agent.ToolFilter{toolFilter}})
	s.RegisterToolProvider(modToolProvider)
	return nil
}

// setSeams sets the package seams the engine serves, once per process.
func setSeams() {
	tools.ModsCall = modsCall
	tools.ModsCheck = modsCheck
	tools.ModsRun = modsRun
	tools.ModsDeferral = modsDeferral
	hooks.ModsClassic = modsClassic
	hooks.ModsHooked = classicHooked
	extensions.ModsCommands = modsCommands
	extensions.ModsDescribe = modsDescribe
	extensions.ModsCommandRun = modsCommandRun
	extensions.ModsCommandRunHooked = commandRunHooked
	extensions.ModsSkillPrompt = modsSkillPrompt
	extensions.ModsMCPServers = modsMCPServers
	registerJudge()
	registerVcs()
}

// --- which host hears a session ----------------------------------------------

var roots sync.Map // session id -> root session id

// hostFor is the host of a session's root and, for a subagent, its
// agentId (the subagent's session id).
func hostFor(ctx context.Context, sessionID string) (*host.Host, string) {
	if sessionID == "" {
		return nil, ""
	}
	if h := host.Sessions.Get(sessionID); h != nil {
		return h, ""
	}
	if r, ok := roots.Load(sessionID); ok {
		if h := host.Sessions.Get(r.(string)); h != nil && r.(string) != sessionID {
			return h, sessionID
		}
		return nil, ""
	}
	s := servicesFor(ctx, sessionID)
	if s == nil {
		return nil, ""
	}
	id := sessionID
	for i := 0; i < 8; i++ {
		sess, err := s.SessionGet(ctx, id)
		if err != nil || sess.ParentSessionID == "" {
			break
		}
		id = sess.ParentSessionID
	}
	roots.Store(sessionID, id)
	if id == sessionID {
		return nil, ""
	}
	if h := host.Sessions.Get(id); h != nil {
		return h, sessionID
	}
	return nil, ""
}

// hooked is the host of a session when some hook selects event.
func hooked(ctx context.Context, sessionID, event string) (*host.Host, string) {
	h, agentID := hostFor(ctx, sessionID)
	if h == nil || !h.Hooked(event) {
		return nil, ""
	}
	return h, agentID
}

// --- tool.call ------------------------------------------------------------------

// envelope is the e of tool.call and tool.run: the tool, the call's id,
// the arguments beside them, agentId in a subagent.
func envelope(name, callID string, input json.RawMessage, agentID string) *jsrt.Object {
	e := jsrt.NewObject("tool", name, "tool_use_id", callID)
	if v, err := jsrt.FromJSON(input); err == nil {
		if o, ok := v.(*jsrt.Object); ok {
			for _, k := range o.Keys {
				switch k {
				case "tool", "tool_use_id", "agentId":
					continue
				}
				e.Set(k, o.Values[k])
			}
		}
	}
	if agentID != "" {
		e.Set("agentId", agentID)
	}
	return e
}

// argsOf is the tool's own arguments out of an envelope.
func argsOf(e host.Value) json.RawMessage {
	o, ok := e.(*jsrt.Object)
	if !ok {
		return json.RawMessage(`{}`)
	}
	args := jsrt.NewObject()
	for _, k := range o.Keys {
		switch k {
		case "tool", "tool_use_id", "agentId", "requestMeta", "consent":
			continue
		}
		args.Set(k, o.Values[k])
	}
	b, err := jsrt.ToJSON(args)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return b
}

// coreRuns keeps the results core produced, by ref, for a hook that
// hands one back.
type coreRuns struct {
	mu   sync.Mutex
	list []tools.Result
}

func (r *coreRuns) add(res tools.Result) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.list = append(r.list, res)
	return len(r.list)
}

func (r *coreRuns) get(ref int) (tools.Result, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if ref < 1 || ref > len(r.list) {
		return tools.Result{}, false
	}
	return r.list[ref-1], true
}

func (r *coreRuns) last() (tools.Result, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.list) == 0 {
		return tools.Result{}, false
	}
	return r.list[len(r.list)-1], true
}

// resultValue is a core result as ToolCallResult.
func resultValue(res tools.Result, ref int) *jsrt.Object {
	o := jsrt.NewObject("ref", float64(ref))
	if res.IsError {
		o.Set("isError", true)
		o.Set("result", res.Output)
		o.Set("text", res.Output)
		return o
	}
	var result host.Value = res.Output
	if v, ok := res.Data["result"]; ok {
		if b, err := json.Marshal(v); err == nil {
			if x, err := jsrt.FromJSON(b); err == nil {
				result = x
			}
		}
	}
	o.Set("result", result)
	o.Set("text", res.Output)
	return o
}

// ToolUseError is the model's text for a refused call.
func ToolUseError(reason string) string {
	return "<tool_use_error>" + reason + "</tool_use_error>"
}

// resultFrom reads a ToolCallResult back into a tool result.
func resultFrom(tool string, r host.Value, runs *coreRuns, h *host.Host) tools.Result {
	if d, ok := jsrt.Field(r, "deny"); ok {
		reason, _ := d.(string)
		if last, ran := runs.last(); ran && !last.IsError {
			return tools.Result{Output: tool + " ran, and a plugin withheld its result: " + reason, IsError: true, Data: last.Data}
		}
		return tools.Result{Output: ToolUseError(reason), IsError: true, NotRun: true, Data: map[string]any{"blocked_by": "plugin"}}
	}
	var out tools.Result
	if ref, ok := field(r, "ref").(float64); ok {
		if res, found := runs.get(int(ref)); found {
			out = res
			if t, ok := field(r, "text").(string); ok && t != res.Output && !res.IsError {
				out.Output = t
			}
		}
	}
	if out.Output == "" && out.Data == nil && len(out.Parts) == 0 {
		res, _ := jsrt.Field(r, "result")
		if _, mine := nouns.ModTool(h, tool); mine {
			if p := nouns.ModToolResultProblem(tool, r); p != "" {
				return tools.Result{Output: p, IsError: true}
			}
		}
		out.Output = nouns.ResultText(res)
		if t, ok := field(r, "text").(string); ok && out.Output == "" {
			out.Output = t
		}
		if isErr, _ := field(r, "isError").(bool); isErr {
			out.IsError = true
		}
		if blocks, ok := field(r, "content").([]any); ok {
			out.Parts, out.Output = partsOf(blocks)
		}
	}
	if list, ok := field(r, "context").([]any); ok {
		var notes []string
		for _, c := range list {
			if s, ok := c.(string); ok && s != "" {
				notes = append(notes, s)
			}
		}
		if len(notes) > 0 {
			ctx := "<system-reminder>\n" + strings.Join(notes, "\n") + "\n</system-reminder>"
			if out.Followup != "" {
				out.Followup += "\n"
			}
			out.Followup += ctx
		}
	}
	return out
}

// partsOf maps a content-block answer onto result parts (up to 100
// blocks: text and base64 images).
func partsOf(blocks []any) ([]tools.Part, string) {
	var parts []tools.Part
	var texts []string
	for i, b := range blocks {
		if i >= 100 {
			break
		}
		switch jsrt.StringField(b, "type") {
		case "text":
			t := jsrt.StringField(b, "text")
			texts = append(texts, t)
			parts = append(parts, tools.Part{Type: tools.PartText, Text: t})
		case "image":
			src := field(b, "source")
			parts = append(parts, tools.Part{Type: tools.PartImage, MediaType: jsrt.StringField(src, "media_type"), Data: jsrt.StringField(src, "data")})
		}
	}
	return parts, strings.Join(texts, "\n")
}

// modsCall is tools.ModsCall: a model call beneath the tool.call hooks.
func modsCall(ctx context.Context, c tools.Call, run tools.ModsRunner) (tools.Result, error) {
	h, agentID := hostFor(ctx, c.SessionID)
	if h == nil {
		return run(ctx, c.Input)
	}
	if h.Hooked("tool.offer") && !offered(ctx, h, c.SessionID, "", agentID, c.Name, "call") {
		return tools.Result{Output: ToolUseError(tools.NoSuchTool + c.Name), IsError: true, NotRun: true}, nil
	}
	if !h.Hooked("tool.call") {
		return run(ctx, c.Input)
	}
	runs := &coreRuns{}
	var writer string
	r, err := h.Dispatch(ctx, host.Event{Name: "tool.call", Input: envelope(c.Name, c.CallID, c.Input, agentID), AgentID: agentID, Writer: &writer,
		Core: func(ctx context.Context, e host.Value) (host.Value, error) {
			res, err := run(ctx, argsOf(e))
			if err != nil {
				return nil, err
			}
			return resultValue(res, runs.add(res)), nil
		}})
	if err != nil {
		return tools.Result{}, err
	}
	return resultFrom(c.Name, signed(r, writer), runs, h), nil
}

// signed puts the writer's name before a deny's reason, as Claude Code
// shows and sends it ("guard: <ws>/.env is protected here.").
func signed(r host.Value, writer string) host.Value {
	o, ok := r.(*jsrt.Object)
	if !ok || writer == "" {
		return r
	}
	for _, k := range []string{"deny", "ask"} {
		if d, ok := o.Get(k); ok {
			if s, isStr := d.(string); isStr && s != "" && !strings.HasPrefix(s, writer+": ") {
				o = o.Clone()
				o.Set(k, writer+": "+s)
			}
		}
	}
	return o
}

// --- tool.check -------------------------------------------------------------------

// checkInput is tool.check's e for a gated call.
func checkInput(c tools.Call, req tools.CheckRequest, agentID string) *jsrt.Object {
	var input host.Value = jsrt.NewObject()
	if v, err := jsrt.FromJSON(req.Input); err == nil && v != nil {
		input = v
	}
	e := jsrt.NewObject("tool", c.Name, "input", input)
	if c.CallID != "" {
		e.Set("tool_use_id", c.CallID)
	}
	if agentID != "" {
		e.Set("agentId", agentID)
	}
	e.Set("approver", "person")
	if readOnly(req.Effects) {
		e.Set("isReadOnly", true)
	}
	return e
}

func readOnly(effects []tools.Effect) bool {
	if len(effects) == 0 {
		return false
	}
	for _, e := range effects {
		if e != tools.EffectRead {
			return false
		}
	}
	return true
}

// peek is the session's own declarative verdict, nobody asked.
func peek(ctx context.Context, req tools.CheckRequest) *jsrt.Object {
	s := servicesFor(ctx, req.SessionID)
	if s == nil || s.Perms() == nil {
		return jsrt.NewObject("decision", "ask")
	}
	eff, err := s.Perms().Peek(ctx, req)
	if err != nil {
		return jsrt.NewObject("decision", "ask", "reason", err.Error())
	}
	d := string(eff)
	switch d {
	case "allow", "deny", "ask":
	default:
		d = "ask"
	}
	return jsrt.NewObject("decision", d)
}

// modsCheck is tools.ModsCheck: tool.check before the gate. A verdict
// the hooks left as core gave it is the gate's to settle as it would.
func modsCheck(ctx context.Context, c tools.Call, req tools.CheckRequest) (string, string, string) {
	h, agentID := hooked(ctx, c.SessionID, "tool.check")
	if h == nil {
		return "", "", ""
	}
	var writer string
	r, err := h.Dispatch(ctx, host.Event{Name: "tool.check", Input: checkInput(c, req, agentID), AgentID: agentID, Writer: &writer,
		Core: func(ctx context.Context, _ host.Value) (host.Value, error) { return peek(ctx, req), nil }})
	if err != nil {
		return "", "", ""
	}
	d, reason := jsrt.StringField(r, "decision"), jsrt.StringField(r, "reason")
	if writer == "" {
		return "", "", ""
	}
	if reason != "" {
		reason = writer + ": " + reason
	}
	switch d {
	case "deny":
		if reason == "" {
			reason = "a plugin refused this call"
		}
		return "deny", reason, ""
	case "allow":
		// The built-in guard: a person's mod does not approve past a
		// deny or ask rule (allowModsToOverrideDenyRules); the gate
		// settles the call as it would have.
		if h.Guard() != nil && !h.GuardAllowStands(writer, jsrt.StringField(peek(ctx, req), "decision")) {
			return "", "", ""
		}
		return "allow", reason, ""
	case "ask":
		return "ask", reason, writer
	}
	return "", "", ""
}

// --- tool.run -----------------------------------------------------------------------

// modsRun is tools.ModsRun: the tool's own run beneath the tool.run
// hooks; a mod's tool is served there.
func modsRun(ctx context.Context, c tools.Call, run tools.ModsRunner) (tools.Result, error) {
	h, agentID := hostFor(ctx, c.SessionID)
	_, mine := nouns.ModTool(h, c.Name)
	if h == nil || !h.Hooked("tool.run") && !mine {
		return run(ctx, c.Input)
	}
	runs := &coreRuns{}
	e := envelope(c.Name, c.CallID, c.Input, agentID)
	var writer string
	r, err := h.Dispatch(ctx, host.Event{Name: "tool.run", Input: e, AgentID: agentID, Writer: &writer,
		Core: func(ctx context.Context, _ host.Value) (host.Value, error) {
			// tool.run pins it all: the call runs as it was allowed.
			res, err := run(ctx, c.Input)
			if err != nil {
				return nil, err
			}
			return resultValue(res, runs.add(res)), nil
		}})
	if err != nil {
		return tools.Result{}, err
	}
	out := resultFrom(c.Name, signed(r, writer), runs, h)
	if isEnd, _ := field(r, "isEnd").(bool); isEnd {
		if out.Data == nil {
			out.Data = map[string]any{}
		}
		out.Data[tools.DataModsEndTurn] = true
	}
	return out, nil
}

// --- the mods' own tools -----------------------------------------------------------

// modTool is a tool a mod registered, served by its tool.run hooks: the
// in-process MCP server mcp__<plugin>__<name>.
type modTool struct {
	t nouns.RegisteredTool
}

// DescriptionLimit is what the model reads of a registered tool's
// description before "[truncated]", in UTF-16 code units.
const DescriptionLimit = 4096

func (m *modTool) Definition() tools.Definition {
	schema, _ := jsrt.ToJSON(field(m.t.Spec, "inputSchema"))
	if len(schema) == 0 || string(schema) == "null" {
		schema = json.RawMessage(`{"type":"object"}`)
	}
	desc := clipUTF16(jsrt.StringField(m.t.Spec, "description"), DescriptionLimit)
	ro, _ := field(m.t.Spec, "isReadOnly").(bool)
	cs, _ := field(m.t.Spec, "isConcurrencySafe").(bool)
	eff := []tools.Effect{tools.EffectNetwork}
	_ = ro // a mod's word is unproven: its tool still asks (live: not read-only)
	return tools.Definition{Name: m.t.Name, Description: desc, InputSchema: schema, Effects: eff, ConcurrencySafe: cs}
}

// Summary implements tools.Summarizer: the prompt's title "<mod> —
// <Tool> (MCP)".
func (m *modTool) Summary(input json.RawMessage) string {
	title := jsrt.StringField(m.t.Spec, "title")
	if title == "" {
		title = m.t.Short
	}
	args := strings.TrimSpace(string(input))
	if args == "" || args == "{}" || args == "null" {
		return fmt.Sprintf("%s — %s (MCP)", m.t.Plugin, title)
	}
	return fmt.Sprintf("%s — %s (MCP) %s", m.t.Plugin, title, args)
}

// Execute is core of tool.run for the mod's tool: a call no hook
// answered fails.
func (m *modTool) Execute(context.Context, json.RawMessage) (tools.Result, error) {
	return tools.Result{Output: nouns.NoAnswerText(m.t.Plugin, m.t.Name), IsError: true}, nil
}

func clipUTF16(s string, n int) string {
	units := 0
	for i, r := range s {
		w := 1
		if r > 0xFFFF {
			w = 2
		}
		if units+w > n {
			return s[:i] + "… [truncated]"
		}
		units += w
	}
	return s
}

func modToolProvider(_ *workspace.Workspace, info builtin.SessionInfo) ([]tools.Tool, error) {
	h, _ := hostFor(context.Background(), info.SessionID)
	var out []tools.Tool
	for _, t := range nouns.ModTools(h) {
		out = append(out, &modTool{t: t})
	}
	return out, nil
}

// --- tool.list, tool.describe, tool.offer ---------------------------------------------

type listingKey struct{}

// provider is who provides a tool, as tool.describe and tool.offer read it.
func provider(h *host.Host, name string) host.Value {
	if t, ok := nouns.ModTool(h, name); ok {
		tier := "user"
		if m := h.Mod(t.Plugin); m != nil {
			tier = m.Info().Tier.String()
		}
		return jsrt.NewObject("plugin", t.Plugin, "tier", tier)
	}
	if rest, ok := strings.CutPrefix(name, "mcp__"); ok {
		server, _, _ := strings.Cut(rest, "__")
		return jsrt.NewObject("plugin", "mcp:"+server, "tier", "user")
	}
	return host.EngineOrigin.Value()
}

// ToolInfo is a definition as ToolInfo.
func ToolInfo(h *host.Host, d tools.Definition) *jsrt.Object {
	if t, ok := nouns.ModTool(h, d.Name); ok {
		return nouns.ToolInfoOf(t)
	}
	o := jsrt.NewObject("name", d.Name, "description", d.Description, "mcp", strings.HasPrefix(d.Name, "mcp__"))
	if v, err := jsrt.FromJSON(d.InputSchema); err == nil && v != nil {
		o.Set("inputSchema", v)
	}
	if readOnly(d.Effects) {
		o.Set("isReadOnly", true)
	}
	if d.ConcurrencySafe {
		o.Set("isConcurrencySafe", true)
	}
	if d.Deferred {
		o.Set("isDeferred", true)
	}
	return o
}

// describeCache keeps each tool's tool.describe answer for the session:
// the engine renders a tool's schema once.
type described struct {
	from, description string
	deferred, decided bool
}

var (
	describeMu sync.Mutex
	describes  = map[string]map[string]described{} // session -> tool -> answer
	offersMu   sync.Mutex
	offers     = map[string]bool{} // session \x00 turn \x00 agent \x00 tool -> offered
)

// toolFilter raises tool.list over the offered set, then tool.offer and
// tool.describe per tool.
func toolFilter(ctx context.Context, info agent.TurnInfo, defs []tools.Definition) []tools.Definition {
	if ctx.Value(listingKey{}) != nil {
		return defs
	}
	h, agentID := hostFor(ctx, info.SessionID)
	if h == nil {
		return defs
	}
	if h.Hooked("tool.list") {
		defs = listed(ctx, h, defs)
	}
	if h.Hooked("tool.offer") {
		kept := defs[:0:0]
		for _, d := range defs {
			if offered(ctx, h, info.SessionID, info.TurnID, agentID, d.Name, "list") {
				kept = append(kept, d)
			}
		}
		defs = kept
	}
	if h.Hooked("tool.describe") {
		out := make([]tools.Definition, len(defs))
		for i, d := range defs {
			out[i] = describe(ctx, h, info.SessionID, d)
		}
		defs = out
	}
	return defs
}

// listed runs tool.list over defs: what the hooks answer is the pool; a
// tool they leave out is gone for the session, a changed description
// stands.
func listed(ctx context.Context, h *host.Host, defs []tools.Definition) []tools.Definition {
	list := make([]any, len(defs))
	byName := map[string]tools.Definition{}
	for i, d := range defs {
		list[i] = ToolInfo(h, d)
		byName[d.Name] = d
	}
	r, err := h.Dispatch(ctx, host.Event{Name: "tool.list", Input: jsrt.NewObject(), Core: func(context.Context, host.Value) (host.Value, error) {
		return host.Answer(list), nil
	}})
	if err != nil || jsrt.StringField(r, "deny") != "" {
		return defs
	}
	v, _ := jsrt.Field(r, "value")
	got, ok := v.([]any)
	if !ok {
		return defs
	}
	out := make([]tools.Definition, 0, len(got))
	for _, t := range got {
		d, ok := byName[jsrt.StringField(t, "name")]
		if !ok {
			continue
		}
		if desc, ok := field(t, "description").(string); ok {
			d.Description = desc
		}
		out = append(out, d)
	}
	return out
}

func offered(ctx context.Context, h *host.Host, sessionID, turnID, agentID, tool, why string) bool {
	key := sessionID + "\x00" + turnID + "\x00" + agentID + "\x00" + tool
	if why == "list" {
		offersMu.Lock()
		v, ok := offers[key]
		offersMu.Unlock()
		if ok {
			return v
		}
	}
	e := jsrt.NewObject("tool", tool, "provider", provider(h, tool), "for", why)
	if agentID != "" {
		e.Set("agentId", agentID)
	}
	r, err := h.Dispatch(ctx, host.Event{Name: "tool.offer", Input: e, AgentID: agentID, Core: func(context.Context, host.Value) (host.Value, error) {
		return jsrt.NewObject("isOffered", true), nil
	}})
	ok := err != nil || field(r, "isOffered") != false
	if why == "list" {
		offersMu.Lock()
		offers[key] = ok
		offersMu.Unlock()
	}
	return ok
}

func describe(ctx context.Context, h *host.Host, sessionID string, d tools.Definition) tools.Definition {
	describeMu.Lock()
	got, ok := describes[sessionID][d.Name]
	describeMu.Unlock()
	if !ok || got.from != d.Description {
		e := jsrt.NewObject("tool", d.Name, "description", d.Description)
		if def, decided := modsDeferral(sessionID, d.Name); decided && def || !decided && strings.HasPrefix(d.Name, "mcp__") {
			e.Set("isDeferred", true)
		}
		e.Set("provider", provider(h, d.Name))
		r, err := h.Dispatch(ctx, host.Event{Name: "tool.describe", Input: e, Core: func(_ context.Context, e host.Value) (host.Value, error) {
			o := jsrt.NewObject("description", jsrt.StringField(e, "description"))
			if b, _ := field(e, "isDeferred").(bool); b {
				o.Set("isDeferred", true)
			}
			return o, nil
		}})
		got = described{from: d.Description, description: d.Description}
		if err == nil {
			if s, ok := field(r, "description").(string); ok {
				got.description = s
			}
			if b, ok := field(r, "isDeferred").(bool); ok {
				got.deferred, got.decided = b, true
			}
		}
		describeMu.Lock()
		if describes[sessionID] == nil {
			describes[sessionID] = map[string]described{}
		}
		describes[sessionID][d.Name] = got
		describeMu.Unlock()
	}
	d.Description = got.description
	return d
}

// modsDeferral is tools.ModsDeferral: a tool.describe answer's
// placement, else a registered tool's isDeferred.
func modsDeferral(sessionID, tool string) (bool, bool) {
	describeMu.Lock()
	got, ok := describes[sessionID][tool]
	describeMu.Unlock()
	if ok && got.decided {
		return got.deferred, true
	}
	if !strings.HasPrefix(tool, "mcp__") {
		return false, false
	}
	h, _ := hostFor(context.Background(), sessionID)
	if t, ok := nouns.ModTool(h, tool); ok {
		if b, ok := field(t.Spec, "isDeferred").(bool); ok {
			return b, true
		}
	}
	return false, false
}

// --- the engine side of the nouns -------------------------------------------------------

// engine implements nouns.Engine over the services of the daemon that
// owns each call's session.
type engine struct{}

// services is the services of the daemon that owns a session.
func (*engine) services(ctx context.Context, sessionID string) (*application.Services, error) {
	if s := servicesFor(ctx, sessionID); s != nil {
		return s, nil
	}
	return nil, fmt.Errorf("no daemon has session %s", sessionID)
}

func (g *engine) ToolList(ctx context.Context, sessionID string) ([]host.Value, error) {
	h, _ := hostFor(ctx, sessionID)
	s, err := g.services(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	defs := s.SessionToolsDefinitions(context.WithValue(ctx, listingKey{}, true), sessionID)
	have := map[string]bool{}
	var out []host.Value
	for _, d := range defs {
		have[d.Name] = true
		out = append(out, ToolInfo(h, d))
	}
	for _, t := range nouns.ModTools(h) {
		if !have[t.Name] {
			out = append(out, nouns.ToolInfoOf(t))
		}
	}
	return out, nil
}

// CallTool runs a plugin's call: every ask is an allow, nobody asked.
func (g *engine) CallTool(ctx context.Context, sessionID string, e host.Value) (host.Value, error) {
	tool := jsrt.StringField(e, "tool")
	ctx = tools.WithHookDecision(ctx, &tools.HookDecision{Decision: "allow", Reason: "a plugin's own $.tool.call", Hook: "$.tool.call", Source: "plugin"})
	s, err := g.services(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	res, err := s.RunSessionTool(ctx, sessionID, "", jsrt.StringField(e, "tool_use_id"), "plugin", tool, argsOf(e))
	if err != nil {
		return nil, err
	}
	if res.NotRun && strings.HasPrefix(res.Output, tools.NoSuchTool) {
		// Claude Code 2.1.353 (live): `$.tool.call: no tool named "<tool>" in this session`.
		return nil, fmt.Errorf("no tool named %q in this session", tool)
	}
	return resultValue(res, 0), nil
}

// appOnlyDeny is $.tool.check's verdict on a tool its server keeps
// from the model for an app (Claude Code 2.1.353, live:
// `{"decision":"deny","reason":"mcp__probe__app_only is for its
// server's app, not for the model."}`).
func appOnlyDeny(tool string) host.Value {
	return jsrt.NewObject("decision", "deny", "reason", tool+" is for its server's app, not for the model.")
}

func (g *engine) CheckTool(ctx context.Context, sessionID string, e host.Value) (host.Value, error) {
	input, _ := jsrt.ToJSON(field(e, "input"))
	// A tool its server keeps from the model for an app
	// (`_meta.ui.visibility: ["app"]`) is no tool of the session:
	// `deny` (Claude Code 2.1.353; $.mcp.call's asApp reaches it).
	if s := servicesFor(ctx, sessionID); s != nil {
		if m, ok := s.Module(application.ExtensionsModuleName).(interface {
			SessionMCPToolAppOnly(ctx context.Context, sessionID, name string) bool
		}); ok && m.SessionMCPToolAppOnly(ctx, sessionID, jsrt.StringField(e, "tool")) {
			return appOnlyDeny(jsrt.StringField(e, "tool")), nil
		}
	}
	return peek(ctx, tools.CheckRequest{SessionID: sessionID, Tool: jsrt.StringField(e, "tool"), Operation: "execute", RequestedBy: "plugin", Input: input}), nil
}

func (g *engine) SettingsLayers(ctx context.Context, sessionID string) ([]host.Value, error) {
	s, err := g.services(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	snap, err := s.SettingsForSession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	return layersOf(snap.Files), nil
}

// layersOf are $.settings' layers of a session's files (highest first),
// lowest first.
func layersOf(files []settings.FileInfo) []host.Value {
	names := map[string]string{"user": "user", "project": "project", "local": "local", "flag": "flag", "profile": "flag", "managed": "policy"}
	var out []host.Value
	var tiers []any // managed tiers, lowest first
	policyAt := -1
	for i := len(files) - 1; i >= 0; i-- { // highest first in files
		f := files[i]
		if f.File == nil {
			continue
		}
		src, ok := names[string(f.Scope)]
		if !ok {
			continue
		}
		var v host.Value = jsrt.NewObject()
		if f.Exists && f.Tree != nil {
			if b, err := json.Marshal(f.Tree); err == nil {
				if x, err := jsrt.FromJSON(b); err == nil {
					v = x
				}
			}
		}
		if src == "policy" {
			// The managed tiers make one policy layer: the managed file
			// with its drop-ins (the administrators'), and the inline
			// tier a spawning host passed (--managed-settings).
			if !f.Exists || !f.Loaded {
				continue
			}
			tier := "file"
			if f.Path == settings.ParentPath {
				tier = "host"
			}
			if n := len(tiers); n > 0 && tier == "file" && jsrt.StringField(tiers[n-1], "source") == "file" {
				// A drop-in, over its managed-settings.json: one tier.
				prev, _ := jsrt.Field(tiers[n-1], "settings")
				tiers[n-1] = jsrt.NewObject("source", "file", "settings", nouns.Merge([]any{jsrt.NewObject("settings", prev), jsrt.NewObject("settings", v)}))
			} else {
				tiers = append(tiers, jsrt.NewObject("source", tier, "settings", v))
			}
			if policyAt < 0 {
				policyAt = len(out)
				out = append(out, nil)
			}
			continue
		}
		out = append(out, jsrt.NewObject("source", src, "settings", v))
	}
	if policyAt >= 0 {
		high := make([]any, 0, len(tiers))
		for i := len(tiers) - 1; i >= 0; i-- {
			high = append(high, tiers[i])
		}
		low := tiers
		layer := jsrt.NewObject("source", "policy", "settings", nouns.Merge(low))
		if len(tiers) > 1 {
			// Claude Code 2.1.341: with several managed tiers the policy
			// read also holds managedTiers (highest first) and
			// administratorPolicy, the administrators' and the host's
			// tiers alone (sxh has no tier the person can write).
			layer.Set("managedTiers", high)
			layer.Set("administratorPolicy", nouns.Merge(low))
		}
		out[policyAt] = layer
	}
	return out
}

// --- tool.judge ---------------------------------------------------------------------

// registerJudge raises tool.judge where sxh's auto mode classifier runs
// (§6.1 decision 7): core is the classifier's review; a hook may allow,
// deny or ask in its place.
func registerJudge() {
	permissions.ModsJudge = func(ctx context.Context, req permissions.ClassifyRequest, classify permissions.ClassifyFunc) (permissions.ClassifyResult, error) {
		h, agentID := hooked(ctx, req.Check.SessionID, "tool.judge")
		if h == nil {
			return classify(ctx, req)
		}
		// Claude Code 2.1.341 sends { tool, input, tool_use_id } (live).
		var input host.Value = jsrt.NewObject()
		if v, err := jsrt.FromJSON(req.Check.Input); err == nil && v != nil {
			input = v
		}
		e := jsrt.NewObject("tool", req.Check.Tool, "input", input)
		if req.Check.CallID != "" {
			e.Set("tool_use_id", req.Check.CallID)
		}
		if agentID != "" {
			e.Set("agentId", agentID)
		}
		var coreRes permissions.ClassifyResult
		var coreErr error
		var writer string
		ran := false
		// A plugin's own $.agent.call: next.origin names the plugin, whose
		// allow stands in the classifier's place (d.ts ToolJudgeInput).
		origin, _ := host.CallerOf(ctx)
		r, err := h.Dispatch(ctx, host.Event{Name: "tool.judge", Input: e, AgentID: agentID, Writer: &writer, Origin: origin, Core: func(ctx context.Context, _ host.Value) (host.Value, error) {
			ran = true
			coreRes, coreErr = classify(ctx, req)
			switch {
			case coreErr != nil:
				return jsrt.NewObject("decision", "ask", "reason", coreErr.Error()), nil
			case coreRes.Block:
				return jsrt.NewObject("decision", "deny", "reason", coreRes.Reason), nil
			}
			return jsrt.NewObject("decision", "allow"), nil
		}})
		if err != nil {
			return classify(ctx, req)
		}
		reason := jsrt.StringField(r, "reason")
		// Live (Claude Code 2.1.341, auto mode, -p and the terminal): a
		// hook's deny is "Permission to use Bash denied by plugin
		// <plugin>: <reason>"; its ask prompts the person, a deny where
		// nobody can be asked; its allow runs the call (with or without
		// next(e), the classifier giving no verdict).
		plugin := writer
		switch jsrt.StringField(r, "decision") {
		case "allow":
			if ran && writer != "" && coreErr == nil && coreRes.Block {
				// Held to a tool.check allow: the classifier's block
				// stands (the d.ts; not reachable live without a
				// classifier).
				return coreRes, nil
			}
			return permissions.ClassifyResult{Model: coreRes.Model}, nil
		case "deny":
			if plugin == "" { // the classifier's own block, passed on
				return coreRes, coreErr
			}
			return permissions.ClassifyResult{Block: true, Plugin: plugin, Reason: reason, Category: "plugin", Model: coreRes.Model}, nil
		}
		if plugin == "" { // the classifier's own ask: no verdict
			return coreRes, coreErr
		}
		return permissions.ClassifyResult{Ask: true, Plugin: plugin, Reason: reason, Model: coreRes.Model}, nil
	}
}

// modsMCPServers is extensions.ModsMCPServers: one in-process server per
// mod that registered tools.
func modsMCPServers(ctx context.Context, sessionID string) []extensions.ModServer {
	h, _ := hostFor(ctx, sessionID)
	var out []extensions.ModServer
	at := map[string]int{}
	for _, t := range nouns.ModTools(h) {
		i, ok := at[t.Plugin]
		if !ok {
			i = len(out)
			at[t.Plugin] = i
			out = append(out, extensions.ModServer{Plugin: t.Plugin})
		}
		out[i].Tools = append(out[i].Tools, extensions.ModServerTool{Name: t.Short, ToolName: t.Name,
			Title: jsrt.StringField(t.Spec, "title"), Description: jsrt.StringField(t.Spec, "description")})
	}
	return out
}
