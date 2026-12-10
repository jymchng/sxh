package nouns

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
)

// Engine is the daemon's side of the engine-backed nouns: a daemon
// module binds one (Bind). Values are plain data in the shapes of
// claude-code.d.ts (ToolInfo, ToolCallResult, CommandInfo, ConfigRow,
// SettingsLayer). Without one, these calls answer what a session with
// no engine can: the mods' own tools and commands, and refusals.
type Engine interface {
	// ToolList is the session's tool pool as the model sees it, before
	// the tool.list hooks (ToolInfo each).
	ToolList(ctx context.Context, sessionID string) ([]host.Value, error)
	// CallTool runs one call as $.tool.call does beneath its tool.call
	// hooks: PreToolUse, the permission check (every ask an allow), then
	// tool.run and the tool. e is the tool.call input.
	CallTool(ctx context.Context, sessionID string, e host.Value) (host.Value, error)
	// CheckTool is the session's own verdict for a call (ToolCheckResult),
	// nothing run and nobody asked.
	CheckTool(ctx context.Context, sessionID string, e host.Value) (host.Value, error)
	// Commands are the session's slash commands (CommandInfo), the mods'
	// left out.
	Commands(ctx context.Context, sessionID string) ([]host.Value, error)
	// IsBuiltinCommand reports a built-in command's name or alias.
	IsBuiltinCommand(name string) bool
	// RunCommand runs a command that is not a mod's (core of command.run).
	RunCommand(ctx context.Context, sessionID string, e host.Value) (host.Value, error)
	// ConfigRows are the /config rows (ConfigRow), before config.describe.
	ConfigRows(ctx context.Context, sessionID string) ([]host.Value, error)
	// SetConfig writes one row for plugin's $.config.set; a refusal is a
	// *host.Refusal.
	SetConfig(ctx context.Context, sessionID, plugin, key string, value host.Value) error
	// SettingsLayers are the settings sources, lowest precedence first:
	// [{ source, settings }].
	SettingsLayers(ctx context.Context, sessionID string) ([]host.Value, error)
}

var bound atomic.Pointer[engineBox]

type engineBox struct{ e Engine }

// BindEngine sets the daemon's engine (nil unbinds).
func BindEngine(e Engine) {
	if e == nil {
		bound.Store(nil)
		return
	}
	bound.Store(&engineBox{e: e})
}

// engineOf is the bound engine, nil when none.
func engineOf() Engine {
	if b := bound.Load(); b != nil {
		return b.e
	}
	return nil
}

var errNoEngine = errors.New("this session has no engine to answer it")

// --- the mods' own tools and commands ------------------------------------------

// RegisteredTool is a tool a mod declared with $.tool.register.
type RegisteredTool struct {
	Name   string // mcp__<plugin>__<name>
	Short  string // <name>
	Plugin string
	ModID  string
	Spec   *jsrt.Object // the ToolSpec as registered (inputSchema defaulted)
}

// RegisteredCommand is a command a mod declared with $.command.register.
type RegisteredCommand struct {
	Name   string
	Plugin string
	ModID  string
	Spec   *jsrt.Object
}

type registry struct {
	mu       sync.Mutex
	tools    map[string]*RegisteredTool
	commands map[string]*RegisteredCommand
	seq      uint64
	onChange []func()
}

var registries sync.Map // *host.Host -> *registry

func registryOf(h *host.Host) *registry {
	v, _ := registries.LoadOrStore(h, &registry{tools: map[string]*RegisteredTool{}, commands: map[string]*RegisteredCommand{}})
	return v.(*registry)
}

// live reports whether the load that registered something is still the
// loaded one: a reload or an unload drops what the earlier load declared.
func live(h *host.Host, plugin, id string) bool {
	m := h.Mod(plugin)
	return m != nil && (id == "" || m.Info().ID == id)
}

// ModTools lists the tools the session's mods registered, by name.
func ModTools(h *host.Host) []RegisteredTool {
	if h == nil {
		return nil
	}
	r := registryOf(h)
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []RegisteredTool
	for _, t := range r.tools {
		if live(h, t.Plugin, t.ModID) {
			out = append(out, *t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// ModTool returns one registered tool by its full name.
func ModTool(h *host.Host, name string) (RegisteredTool, bool) {
	for _, t := range ModTools(h) {
		if t.Name == name {
			return t, true
		}
	}
	return RegisteredTool{}, false
}

// ModCommands lists the commands the session's mods registered.
func ModCommands(h *host.Host) []RegisteredCommand {
	if h == nil {
		return nil
	}
	r := registryOf(h)
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []RegisteredCommand
	for _, c := range r.commands {
		if live(h, c.Plugin, c.ModID) {
			out = append(out, *c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// ModCommand returns one registered command by name or alias.
func ModCommand(h *host.Host, name string) (RegisteredCommand, bool) {
	for _, c := range ModCommands(h) {
		if c.Name == name {
			return c, true
		}
		if al, ok := c.Spec.Get("aliases"); ok {
			if list, ok := al.([]any); ok {
				for _, a := range list {
					if a == name {
						return c, true
					}
				}
			}
		}
	}
	return RegisteredCommand{}, false
}

// OnRegistryChange hears every register and dispose of a session's host
// (the daemon refreshes the tool list and the typeahead).
var OnRegistryChange func(h *host.Host)

func changed(h *host.Host) {
	if f := OnRegistryChange; f != nil && h != nil {
		f(h)
	}
}

// DropRegistry forgets a closed host's registrations.
func DropRegistry(h *host.Host) { registries.Delete(h) }

// --- $.tool -----------------------------------------------------------------------

func init() {
	host.RegisterNoun(host.NounFunc{N: "tool", M: []host.Method{
		{Name: "list", Event: host.EventSame, Input: noArgs, Call: toolList},
		{Name: "call", Call: toolCall},
		{Name: "check", Call: toolCheck},
		{Name: "register", Event: host.EventSame, Input: toolRegisterInput, Call: toolRegister, Wrap: disposeWrap},
	}})
}

// disposeWrap adds dispose() to a register answer; dispose raises no
// event (its call is answered in the member's Input, before any).
const disposeWrap = `(call) => function register(spec) {
  return call(spec).then((r) => {
    const token = r.__token;
    const out = Object.assign({}, r);
    delete out.__token;
    out.dispose = () => call({ __sxhDispose: token }).then(() => undefined, (err) => {
      if (String(err && err.message).endsWith('__sxh_disposed')) return undefined;
      throw err;
    });
    return Object.freeze(out);
  });
}`

const disposedMark = "__sxh_disposed"

func newToken() string {
	var b [9]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func sessionOf(c *host.Call) string { return c.Session.ID }

func toolList(c *host.Call) (host.Value, error) {
	var out []any
	if e := engineOf(); e != nil {
		list, err := e.ToolList(c.Ctx, sessionOf(c))
		if err != nil {
			return nil, err
		}
		for _, t := range list {
			out = append(out, t)
		}
		return out, nil
	}
	for _, t := range ModTools(c.Host()) {
		out = append(out, ToolInfoOf(t))
	}
	if out == nil {
		out = []any{}
	}
	return out, nil
}

// ToolInfoOf is a registered tool as ToolInfo.
func ToolInfoOf(t RegisteredTool) *jsrt.Object {
	o := jsrt.NewObject("name", t.Name, "description", jsrt.StringField(t.Spec, "description"), "mcp", true,
		"registeredBy", jsrt.NewObject("plugin", t.Plugin, "tier", "user"))
	for _, k := range []string{"inputSchema", "isReadOnly", "isConcurrencySafe", "isDestructive", "runsCode", "isDeferred", "searchHint", "whenToUse", "title"} {
		if v, ok := t.Spec.Get(k); ok {
			o.Set(k, v)
		}
	}
	return o
}

// toolCall is $.tool.call: the engine event tool.call under a
// tool_use_id of its own; it resolves with the chain's answer, a
// { deny } included.
func toolCall(c *host.Call) (host.Value, error) {
	a, ok := c.Arg(0).(*jsrt.Object)
	if !ok || jsrt.StringField(a, "tool") == "" {
		return nil, errors.New("takes { tool, ...arguments }")
	}
	e := a.Clone()
	e.Delete("tool_use_id")
	e.Delete("agentId")
	e.Delete("consent")
	tool := jsrt.StringField(e, "tool")
	id := "toolu_mod_" + newToken()
	// tool first, then the call's id, then the arguments.
	in := jsrt.NewObject("tool", tool, "tool_use_id", id)
	for _, k := range e.Keys {
		if k != "tool" {
			in.Set(k, e.Values[k])
		}
	}
	h := c.Host()
	if t, mine := ModTool(h, tool); mine && t.Plugin != c.Mod.Name && c.Mod.Tier.Organization() {
		return host.Deny("an organization's mod can't call a tool a person's mod registered"), nil
	}
	return c.Raise(host.Event{Name: "tool.call", Input: in, Core: func(ctx context.Context, e host.Value) (host.Value, error) {
		eng := engineOf()
		if eng == nil {
			if _, mine := ModTool(h, tool); mine {
				return RunModTool(ctx, h, e, c.Origin)
			}
			return nil, fmt.Errorf("no tool is named %s in this session", tool)
		}
		return eng.CallTool(ctx, sessionOf(c), e)
	}})
}

// toolCheck is $.tool.check: the engine event tool.check as a query.
func toolCheck(c *host.Call) (host.Value, error) {
	a := c.Arg(0)
	tool := jsrt.StringField(a, "tool")
	if tool == "" {
		return nil, errors.New("takes { tool, input }")
	}
	input, ok := jsrt.Field(a, "input")
	if !ok {
		input = jsrt.NewObject()
	}
	e := jsrt.NewObject("tool", tool, "input", input)
	return c.Raise(host.Event{Name: "tool.check", Input: e, Core: func(ctx context.Context, e host.Value) (host.Value, error) {
		eng := engineOf()
		if eng == nil {
			return jsrt.NewObject("decision", "ask"), nil
		}
		return eng.CheckTool(ctx, sessionOf(c), e)
	}})
}

var toolNameRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func toolRegisterInput(c *host.Call) (host.Value, error) {
	a, ok := c.Arg(0).(*jsrt.Object)
	if !ok {
		return nil, errors.New("takes { name, description, inputSchema }")
	}
	if tok := jsrt.StringField(a, "__sxhDispose"); tok != "" {
		disposeTool(c, tok)
		return nil, errors.New(disposedMark)
	}
	name := jsrt.StringField(a, "name")
	if !toolNameRE.MatchString(name) {
		return nil, fmt.Errorf("%q is no tool name: 1 to 64 letters, digits, _ and -", name)
	}
	if _, ok := jsrt.Field(a, "description"); !ok {
		return nil, errors.New("takes a description, what the model reads")
	}
	e := a.Clone()
	if _, ok := e.Get("inputSchema"); !ok {
		e.Set("inputSchema", jsrt.NewObject("type", "object"))
	}
	if v, _ := e.Get("inputSchema"); jsrt.StringField(v, "type") != "object" {
		return nil, errors.New("inputSchema is a JSON schema of type object")
	}
	return e, nil
}

// FullToolName is the name the model sees: mcp__<plugin>__<name>.
func FullToolName(plugin, name string) string {
	return "mcp__" + sanitize(plugin) + "__" + name
}

func sanitize(s string) string {
	b := []byte(s)
	for i, c := range b {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			b[i] = '_'
		}
	}
	return string(b)
}

func toolRegister(c *host.Call) (host.Value, error) {
	h := c.Host()
	spec, _ := c.Input.(*jsrt.Object)
	if spec == nil {
		return nil, errors.New("takes { name, description, inputSchema }")
	}
	name := jsrt.StringField(spec, "name")
	full := FullToolName(c.Mod.Name, name)
	tok := newToken()
	if h != nil {
		r := registryOf(h)
		r.mu.Lock()
		r.tools[full] = &RegisteredTool{Name: full, Short: name, Plugin: c.Mod.Name, ModID: c.Mod.ID, Spec: spec.Clone()}
		r.tools[full].Spec.Set("__token", tok)
		r.mu.Unlock()
		changed(h)
	}
	return jsrt.NewObject("tool", full, "__token", tok), nil
}

func disposeTool(c *host.Call, tok string) {
	h := c.Host()
	if h == nil {
		return
	}
	r := registryOf(h)
	r.mu.Lock()
	gone := false
	for k, t := range r.tools {
		if jsrt.StringField(t.Spec, "__token") == tok && t.ModID == c.Mod.ID {
			delete(r.tools, k)
			gone = true
		}
	}
	r.mu.Unlock()
	if gone {
		changed(h)
	}
}

// --- serving a mod's tool -------------------------------------------------------

// NoAnswerText is what the model reads for a mod tool's call no hook
// answered (Claude Code 2.1.339's words).
func NoAnswerText(plugin, tool string) string {
	return fmt.Sprintf("%s registered the tool %s but no hook answered this call: add on(\"tool.run\", { tool: \"%s\" }, ($, e) => ({ result: ... })) to the plugin.", plugin, tool, tool)
}

// RunModTool is core of tool.run for a mod's tool: the call fails, as
// one no hook answered.
func RunModTool(_ context.Context, h *host.Host, e host.Value, _ host.Origin) (host.Value, error) {
	tool := jsrt.StringField(e, "tool")
	t, ok := ModTool(h, tool)
	if !ok {
		return jsrt.NewObject("isError", true, "result", jsrt.Undefined{}, "text", "Error: No such tool available: "+tool), nil
	}
	text := NoAnswerText(t.Plugin, tool)
	return jsrt.NewObject("isError", true, "result", text, "text", text), nil
}

// ModToolResultProblem checks a hook's answer for a mod's own tool: its
// result is a string, a content-block array, or absent (Claude Code's
// output shape, M2). It returns Claude Code's refusal text, "" when the
// answer fits.
func ModToolResultProblem(tool string, r host.Value) string {
	res, ok := jsrt.Field(r, "result")
	if !ok {
		return ""
	}
	switch x := res.(type) {
	case string, jsrt.Undefined, nil:
		return ""
	case []any:
		bad := false
		for _, b := range x {
			if _, isObj := b.(*jsrt.Object); !isObj || jsrt.StringField(b, "type") == "" {
				bad = true
			}
		}
		if !bad {
			return ""
		}
	}
	return "tool.run step resolved " + tool + " with a result that does not match its output shape: " + unionIssues(res)
}

// unionIssues is zod's invalid_union report for a value that is neither
// a string, an array of content blocks nor undefined.
func unionIssues(v host.Value) string {
	got := jsTypeOf(v)
	return `[
  {
    "code": "invalid_union",
    "errors": [
      [
        {
          "expected": "string",
          "code": "invalid_type",
          "path": [],
          "message": "Invalid input: expected string, received ` + got + `"
        }
      ],
      [
        {
          "expected": "array",
          "code": "invalid_type",
          "path": [],
          "message": "Invalid input: expected array, received ` + got + `"
        }
      ],
      [
        {
          "expected": "undefined",
          "code": "invalid_type",
          "path": [],
          "message": "Invalid input: expected undefined, received ` + got + `"
        }
      ]
    ],
    "path": [
      "result"
    ],
    "message": "Invalid input"
  }
]`
}

func jsTypeOf(v host.Value) string {
	switch v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case float64:
		return "number"
	case string:
		return "string"
	case []any:
		return "array"
	}
	return "object"
}

// ResultText is a tool result's text as the model reads it: a string, or
// the text blocks of a content array joined.
func ResultText(res host.Value) string {
	switch x := res.(type) {
	case string:
		return x
	case []any:
		var parts []string
		for _, b := range x {
			if jsrt.StringField(b, "type") == "text" {
				parts = append(parts, jsrt.StringField(b, "text"))
			}
		}
		return strings.Join(parts, "\n")
	case jsrt.Undefined, nil:
		return ""
	}
	b, _ := jsrt.ToJSON(res)
	return string(b)
}
