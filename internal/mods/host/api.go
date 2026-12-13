// Package host is the daemon's mod host: one goja runtime per mod, each
// on its own goroutine with its own event loop, one Host per root
// session; the chain of hooks (tiers, matchers, globs, next, .catch,
// budgets); the `$` object built from registered nouns; and the core
// nouns state, store, clock and plugin.
//
// The other areas implement nouns (Noun) and raise events (Dispatcher)
// against the interfaces in this file; docs/mods/interfaces.md
// documents them.
package host

import (
	"context"
	"time"

	"github.com/dop251/goja"

	"github.com/sxh-io/sxh/internal/jsrt"
)

// Value is plain data crossing between environments, in jsrt's exported
// form: nil (null), jsrt.Undefined{}, bool, float64, string, []any,
// *jsrt.Object (key order kept). Inputs may also be map[string]any or
// json.RawMessage; results are always the exported form. Values handed
// to a mod are frozen copies; nothing a mod holds aliases Go data.
type Value = any

// Tier is a mod's seat in the chain, outermost first.
type Tier int

// The tiers, outermost first. Core is the engine.
const (
	TierPrepend Tier = iota
	TierUser
	TierAppend
	TierBuiltin
	TierCore
)

var tierNames = [...]string{"prepend", "user", "append", "builtin", "core"}

func (t Tier) String() string {
	if t < 0 || int(t) >= len(tierNames) {
		return "user"
	}
	return tierNames[t]
}

// ParseTier reads a tier name.
func ParseTier(s string) (Tier, bool) {
	for i, n := range tierNames {
		if n == s {
			return Tier(i), true
		}
	}
	return TierUser, false
}

// Organization reports whether the tier is an organization's (prepend,
// append): a person's hooks do not hear calls such a mod makes.
func (t Tier) Organization() bool { return t == TierPrepend || t == TierAppend }

// Origin is who raised a dispatch: next.origin. The engine's own events
// have Plugin "engine" and Tier core (EngineOrigin).
type Origin struct {
	Plugin     string
	Tier       Tier
	PluginID   string
	AgentID    string
	ToolUseID  string
	IsByPerson bool
}

// EngineOrigin is the origin of the engine's own actions.
var EngineOrigin = Origin{Plugin: "engine", Tier: TierCore}

// Value renders the origin as next.origin reads it.
func (o Origin) Value() *jsrt.Object {
	v := jsrt.NewObject("plugin", o.Plugin, "tier", o.Tier.String())
	if o.PluginID != "" {
		v.Set("pluginId", o.PluginID)
	}
	if o.AgentID != "" {
		v.Set("agentId", o.AgentID)
	}
	if o.ToolUseID != "" {
		v.Set("tool_use_id", o.ToolUseID)
	}
	if o.IsByPerson {
		v.Set("isByPerson", true)
	}
	return v
}

// Event is one dispatch the daemon (or a mod's `$` call) raises.
type Event struct {
	// Name is the event's name ("tool.call", "fs.read", "classic.Stop").
	Name string
	// Input is e. It is copied before any hook sees it.
	Input Value
	// Origin is next.origin; zero means EngineOrigin.
	Origin Origin
	// Core is the engine's behaviour beneath every hook: what the last
	// next(e) runs, with e as the hooks above passed it. Nil answers
	// Default (or, for an op event, rejects "no implementation for
	// <name>").
	Core func(ctx context.Context, e Value) (Value, error)
	// CoreStream is Core for a streaming event.
	CoreStream func(ctx context.Context, e Value) (Stream, error)
	// AgentID is the subagent the event belongs to ("" for the root
	// session); it is set on e as agentId where the event carries one.
	AgentID string
	// OnStateRead, when set, hears each $.state value a hook of this
	// dispatch reads (ui.render subscribes the drawing to it).
	OnStateRead func(ref StateRef)
	// Writer, when set, receives the plugin whose hook wrote the result:
	// the outermost hook whose answer differs from what its next(e)
	// resolved to ("" while core's answer stands). The engine names it
	// beside a deny ("guard: …") as Claude Code does.
	Writer *string
	// SkipPlugin skips every hook of that mod (ui.resolve: a plugin's
	// own hooks do not resolve its own table).
	SkipPlugin string
	// Exclude skips the hooks of one mod (the re-entry rule: a mod's `$`
	// call is not heard by the hook that made it). Set by the host.
	exclude *hookRef
}

// Stream is a streaming dispatch's output: chunks, then the result.
type Stream interface {
	// Next returns the next chunk; at the end it returns the result with
	// done true. An error ends the stream.
	Next(ctx context.Context) (chunk Value, done bool, err error)
	// Close abandons the stream.
	Close()
}

// Dispatcher raises events through a session's chain of hooks. The mod
// host implements it; the daemon calls it at every place an engine event
// happens (area 2 and 3 seams), with Core doing what the engine did
// before mods.
type Dispatcher interface {
	// Dispatch runs the chain for ev and resolves to its result: the
	// hooks' answer, or Core's. An error is Core's error, or a refusal the
	// chain produced (a `$` call denied).
	Dispatch(ctx context.Context, ev Event) (Value, error)
	// DispatchStream runs a streaming event's chain.
	DispatchStream(ctx context.Context, ev Event) (Stream, error)
	// Hooked reports whether any loaded hook selects the event: callers
	// skip building e when nothing listens.
	Hooked(event string) bool
}

// EventSpec describes an event to the chain. Every event name of Claude
// Code 2.1.339 is registered with defaults (events.go); the area that
// owns an event refines its spec with RegisterEvent.
type EventSpec struct {
	Name string
	// Kind: engine, op or classic.
	Kind EventKind
	// Streaming events take async generator hooks.
	Streaming bool
	// Pinned fields of e are put back when a hook passes a changed copy
	// to next ("fields an event pins are put back").
	Pinned []string
	// Budget is a hook's own-time budget per dispatch; 0 means
	// DefaultBudget, negative none (engine.create).
	Budget time.Duration
	// CallCap bounds the time a hook's `$` calls may hold it, in all
	// (ui.render, tool.list: 30 s; plugin.register: 10 s); 0 none.
	CallCap time.Duration
	// WallClock cuts the whole chain (session.end: 1.5 s); 0 none.
	WallClock time.Duration
	// Validate checks a hook's result; its error text is the reason in
	// "returned the wrong shape (<reason>)". Nil accepts any object.
	Validate func(result Value) error
	// ValidateWith, when set, is Validate with the dispatch's e as given
	// (ui.render: the site's rules, worded "a tree <component>
	// refuses: ..."). It takes the place of Validate.
	ValidateWith func(e, result Value) error
	// ByNameOnly: globs do not select it (tool.run, ui.key).
	ByNameOnly bool
	// Telemetry: `*` does not select it for an installed plugin.
	Telemetry bool
	// DefaultPlugin: a hook whose matcher has no `plugin` key hears only
	// its own plugin's (ui.press, ui.input, ui.select, ui.focus, and
	// ui.render of a plugin's own sites).
	DefaultPlugin bool
	// Default is the result when Core is nil.
	Default func(e Value) Value
}

// EventKind classifies an event.
type EventKind int

// Event kinds.
const (
	EngineEvent EventKind = iota
	OpEvent
	ClassicEvent
	NounEvent
)

// Budgets of Claude Code 2.1.339 (the no-JIT build).
const (
	DefaultBudget = 40 * time.Second
	CatchGrace    = 15 * time.Second
	LingerAfter   = 5 * time.Second
	// ToolBudget is tool.call, tool.check, tool.judge, tool.run and
	// classic.PreToolUse.
	ToolBudget = 20 * time.Minute
	// RenderCallCap is ui.render and tool.list's `$` calls, in all.
	RenderCallCap = 30 * time.Second
	// RegisterCallCap is plugin.register's `$` calls, in all.
	RegisterCallCap = 10 * time.Second
	// SessionEndBound is session.end's one wall-clock bound.
	SessionEndBound = 1500 * time.Millisecond
	// NounCallMin is the least a call on a plugin's own noun waits.
	NounCallMin = 10 * time.Second
)

// Noun is a namespace of `$` (fs, ui, tool, ...). Areas 2 to 5 register
// theirs with RegisterNoun at init; the host builds each mod's `$` from
// the registered nouns, minus those an engine.create hook withholds.
type Noun interface {
	// Name is the namespace on `$` ("fs").
	Name() string
	// Methods are its members.
	Methods() []Method
}

// MethodKind says how a member appears in the mod.
type MethodKind int

// Method kinds.
const (
	// Async methods return a Promise (most of `$`).
	Async MethodKind = iota
	// Sync methods return their value at once ($.ui.resolve).
	Sync
	// StreamMethod returns an async iterable ($.http.stream,
	// $.process.spawn's pieces).
	StreamMethod
	// Property is a value read without a call ($.plugin.name).
	Property
)

// Method is one member of a noun.
type Method struct {
	// Name is the member ("read").
	Name string
	Kind MethodKind
	// Event is the op event the call raises through the other mods'
	// hooks ("fs.read"); "" raises none and Call runs directly. Use
	// EventSame for "<noun>.<name>".
	Event string
	// Input builds e from the call's arguments; nil takes the first
	// argument (or {} when there is none).
	Input func(c *Call) (Value, error)
	// Call is the engine's implementation (core of the op event): it
	// answers the value the promise resolves to; an error rejects it
	// with "<plugin>: $.<noun>.<method>: <message>" (Refusal errors are
	// shown as written).
	Call func(c *Call) (Value, error)
	// Stream is Call for a StreamMethod.
	Stream func(c *Call) (Stream, error)
	// OwnTime: the call's wait counts toward the calling hook's budget
	// ($.clock.sleep); every other call stops the hook's clock.
	OwnTime bool
	// Wrap, when set, is JavaScript source of a function
	// `(call, $, plugin) => member` run once per mod: it builds the
	// member from `call`, a function that performs the Go method with
	// the given arguments and returns its promise (or value). Use it to
	// adapt callbacks or to add sync sugar in the mod's environment.
	Wrap string
	// InTests keeps Call under `sxh plugin test` for a method with no
	// event of its own whose Call only raises events through the host
	// ($.ui.ask raises tool.call, $.ui.render ui.render): the test's
	// stubs then answer those events.
	InTests bool
	// InOrder: the mod's calls of InOrder methods take effect one after
	// another in the order it made them (op event and Call), though the
	// mod does not await them ($.ui.toast, status, log: "in logging
	// order"). A call waits for the one before it to settle.
	InOrder bool
	// native, when set, wraps the member in the mod with Go: it gets the
	// member as built (the call that raises the event) and answers the
	// member the mod calls ($.wasm.compile, whose answer is an object of
	// the mod's own environment).
	native func(m *Mod, member goja.Value) goja.Value
}

// EventSame in Method.Event names the event "<noun>.<method>".
const EventSame = "="

// Call is one call of a noun member by a mod.
type Call struct {
	// Ctx ends when the call is abandoned (the calling dispatch settled,
	// the mod unloaded, the session ended).
	Ctx context.Context
	// Mod is the calling mod.
	Mod ModInfo
	// Args are the JavaScript arguments as plain data; a function
	// argument is a *FuncRef.
	Args []Value
	// Input is e as the hooks passed it to core (Method.Input's value,
	// possibly rewritten); nil for a method with no event.
	Input Value
	// Origin is the caller as next.origin reads it.
	Origin Origin
	// Dispatch is the event (and hook) whose handling made the call;
	// zero outside any hook (a timer callback, register()).
	Dispatch DispatchInfo
	// Session is the host's session.
	Session SessionInfo

	mod         *Mod
	onStateRead func(StateRef)
	exclude     *hook
}

// ModInfo describes a loaded mod.
type ModInfo struct {
	Name       string
	Root       string
	Tier       Tier
	Provenance string // "<name>@inline", "<name>@<marketplace>", "<name>@builtin"
	Version    string
	ID         string // the id plugin.register gave this load
}

// DispatchInfo names the dispatch a call was made in.
type DispatchInfo struct {
	Event string
	// AgentID and ToolUseID come from the event the hook was handling.
	AgentID   string
	ToolUseID string
}

// SessionInfo describes the host's session to nouns.
type SessionInfo struct {
	ID            string
	Cwd           string
	Surface       string // "terminal", or "" when headless
	IsInteractive bool
	ConfigDir     string // the config home (store files live under it)
}

// FuncRef is a function argument kept in the calling mod's environment.
// Invoke runs it there; Release lets it go.
type FuncRef struct {
	ID  int64
	mod *Mod
}

// Invoke calls the function in its mod with plain-data arguments and
// waits for its (awaited) result.
func (f *FuncRef) Invoke(ctx context.Context, args ...Value) (Value, error) {
	if f == nil || f.mod == nil {
		return nil, errNoFunc
	}
	return f.mod.invokeRef(ctx, f.ID, args)
}

// Release drops the function from its mod's table.
func (f *FuncRef) Release() {
	if f != nil && f.mod != nil {
		f.mod.releaseRef(f.ID)
	}
}

// Native is a value a noun hands a mod that stands there as a JS value
// built in the mod's runtime ($.ui.resolve's element constructors).
// NativeJS is the source of a function `(call) => value`, run once per
// mod and Native; call(...args) runs NativeCall synchronously on the
// mod's loop (bounded by NativeTimeout), its arguments exported and its
// answer imported. Exported again, the value is the same Native. A
// Native is a map key: it must be comparable.
type Native interface {
	NativeJS() string
	NativeCall(ctx context.Context, args []Value) (Value, error)
}

// NativeTimeout bounds one synchronous NativeCall.
const NativeTimeout = 5 * time.Second

// Refusal is an error shown as written (a `{ deny }` reason, a policy
// refusal), not prefixed by the plugin and member.
type Refusal struct{ Reason string }

func (r *Refusal) Error() string { return r.Reason }

// Failed is a call's own failure worded in full by the noun
// ("$.http.fetch(<url>) failed: ECONNREFUSED: …"): the promise rejects
// with Text as written, without the "<plugin>: $.<member>: " prefix.
type Failed struct{ Text string }

func (f *Failed) Error() string { return f.Text }

// Deny is a `{ deny: reason }` answer from Core of an op event.
func Deny(reason string) Value { return jsrt.NewObject("deny", reason) }

// Answer is a `{ value }` answer.
func Answer(v Value) Value { return jsrt.NewObject("value", v) }

// Notices are the lines the host shows: the dim `∷` transcript rows,
// the debug log, stderr in -p. The daemon sets a Sink per Host.
type Sink interface {
	// Notice is a transcript system row ("<plugin>: <text>"), durable.
	Notice(plugin, text string)
	// Debug is a debug-log line.
	Debug(text string)
	// Stderr is a line for a headless run's stderr (-p load failures).
	Stderr(text string)
}

// callerKey marks a context made for a plugin's own call into the
// engine ($.agent.call).
type callerKey struct{}

// WithCaller marks ctx as a plugin's own call: an event the engine
// raises beneath it (tool.judge) names the plugin as next.origin.
func WithCaller(ctx context.Context, o Origin) context.Context {
	return context.WithValue(ctx, callerKey{}, o)
}

// CallerOf is the plugin whose own call ctx carries (WithCaller).
func CallerOf(ctx context.Context) (Origin, bool) {
	o, ok := ctx.Value(callerKey{}).(Origin)
	return o, ok
}
