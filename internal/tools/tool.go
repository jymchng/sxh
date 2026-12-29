package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"sync"
	"time"
)

// Definition describes a tool for the model and the protocol.
type Definition struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
	// Effects classifies the tool's side effects (see Effect). Every
	// built-in declares at least one.
	Effects []Effect `json:"effects,omitempty"`
	// ResourceKey names the input field that identifies what the call
	// touches (approval resource, rule matching): "path" for file tools,
	// "command" for Bash. Empty defaults to "path". Alternatives
	// are separated by "|" (ResourceOf takes the first one set).
	ResourceKey string `json:"resource_key,omitempty"`
	// Deferred marks a tool deferred behind ToolSearch that was loaded
	// into this request (Claude Code's shouldDefer tools): an MCP tool so
	// marked does not take the global cache scope away (CACHE-18). Set
	// per request by the tool search filter; never by a tool.
	Deferred bool `json:"-"`
	// ConcurrencySafe marks a tool whose calls change nothing: the calls
	// of one model response that stand next to each other and are all
	// ConcurrencySafe run at the same time (Claude Code runs the calls
	// of an MCP tool with readOnlyHint in parallel; captured from
	// 2.1.339).
	ConcurrencySafe bool `json:"-"`
	// Instant marks a tool that only answers: its call does no work and
	// waits for nothing (MarkChapter). At the start of a model response
	// its result is recorded before the next call of that response, as
	// Claude Code writes it (agent.Loop.immediateCalls).
	Instant bool `json:"-"`
}

// Result is the structured outcome of one tool execution.
type Result struct {
	Output   string         `json:"output"`   // model-facing text
	Data     map[string]any `json:"data"`     // structured details
	IsError  bool           `json:"is_error"` // surfaced as an error result to the model
	Duration time.Duration  `json:"-"`
	// Ran is the time the tool itself ran: Duration without the checks
	// before it, the wait for a person's answer to a permission prompt
	// included. Zero when the tool did not run.
	Ran time.Duration `json:"-"`
	// Parts, when set, is the model-facing content of the result in
	// order: text, images and documents (Read on an image, a PDF or
	// a notebook with image outputs). Output is then its text, for
	// clients and logs. Claude Code returns such results as tool_result
	// content blocks.
	Parts []Part `json:"parts,omitempty"`
	// Followup is model-facing text that follows the results of the
	// response, in the same message (Claude Code's meta user message
	// after a tool result, such as a skill's instructions).
	Followup string `json:"followup,omitempty"`
	// SystemNote is model-facing text sent after the results of the
	// response as a mid-conversation system message (Claude Code's
	// api_system attachment after a tool result, such as Read's
	// "[Truncated: PARTIAL view — …]" banner).
	SystemNote string `json:"system_note,omitempty"`
	// NotRun: the tool never ran (unknown tool, invalid input, a
	// permission denial). Claude Code fires no PostToolUse or
	// PostToolUseFailure hook for such a call.
	NotRun bool `json:"-"`
	// Real is the symlink-free path of the file a file tool read or
	// wrote (workspace.Location.Real: the file the call really touched),
	// for the daemon's own after-call hooks, so they need not ask the
	// file system again where the call's path leads (PERF-GUARD-09: a
	// write replaces the file's folder entry, which drops that answer
	// from the workspace fact cache). In process only; "" when the tool
	// does not say.
	Real string `json:"-"`
}

// Part kinds (Part.Type).
const (
	PartText     = "text"
	PartImage    = "image"    // MediaType image/png|jpeg|gif|webp, Data base64
	PartDocument = "document" // MediaType application/pdf, Data base64
)

// UnusableImageText stands in the place of an image the model does not
// get, because it is damaged or cannot be made to fit (Claude Code
// 2.1.354, D354-64).
func UnusableImageText(problem string) string {
	return "[Image could not be processed: " + problem + "]"
}

// Part is one block of a tool result's content.
type Part struct {
	Type      string `json:"type"`
	Text      string `json:"text,omitempty"`
	MediaType string `json:"media_type,omitempty"`
	Data      string `json:"data,omitempty"` // base64
}

// PartsText joins the text parts of a result's content (one newline
// between parts), the text a client shows.
func PartsText(parts []Part) string {
	var out string
	for _, p := range parts {
		if p.Type != PartText {
			continue
		}
		if out != "" {
			out += "\n"
		}
		out += p.Text
	}
	return out
}

// Tool is one executable capability. Execute must honour ctx cancellation
// and return promptly; long-running work belongs in workers.
type Tool interface {
	Definition() Definition
	Execute(ctx context.Context, input json.RawMessage) (Result, error)
}

// ErrNotFound is returned for unknown tool names.
var ErrNotFound = fmt.Errorf("tools: not found")

// ErrDuplicate is returned when registering a duplicate tool name.
var ErrDuplicate = fmt.Errorf("tools: duplicate tool name")

// Registry holds tools by unique name.
type Registry struct {
	mu      sync.RWMutex
	tools   map[string]Tool
	aliases map[string]Alias
	sources []Source
}

// Source is a registered tool that also brings the tools that appear
// while the registry is in use: an MCP server that adds a tool with
// tools/list_changed under a call of the turn (Claude Code 2.1.358 runs
// a call of such a tool in the same turn). Get and List give its
// LateTools after the registered ones; a registered name is never
// replaced. LateTools is called often and must be cheap.
type Source interface {
	LateTools() []Tool
}

// late finds a tool of the sources by name. The caller holds r.mu.
func (r *Registry) late(name string) (Tool, bool) {
	for _, s := range r.sources {
		for _, t := range s.LateTools() {
			if t.Definition().Name == name {
				return t, true
			}
		}
	}
	return nil, false
}

// Alias is another name a tool answers to: Claude Code's name of an sxh
// tool (Read for Read, TaskStop for TaskStop), so that a text
// written in Claude Code's words ("stop it with TaskStop", "use Read on
// that file path") names a tool the model can call. An alias is not
// listed to the model and never shadows a registered tool; a call by an
// alias runs (and is gated and audited as) its target, with its input
// mapped by Input (nil = unchanged).
type Alias struct {
	Target string
	Input  func(json.RawMessage) json.RawMessage
}

// NewRegistry creates an empty registry.
func NewRegistry() *Registry {
	return &Registry{tools: map[string]Tool{}, aliases: map[string]Alias{}}
}

// RegisterAlias makes name another name of the tool a.Target. A name
// already registered as a tool is refused.
func (r *Registry) RegisterAlias(name string, a Alias) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if name == "" || a.Target == "" {
		return fmt.Errorf("tools: alias and target are required")
	}
	if _, ok := r.tools[name]; ok {
		return fmt.Errorf("%w: %s", ErrDuplicate, name)
	}
	r.aliases[name] = a
	return nil
}

// Resolve maps a called name and input onto the registered tool's: an
// alias gives its target and its mapped input; any other name is
// returned as it is.
func (r *Registry) Resolve(name string, input json.RawMessage) (string, json.RawMessage) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if _, ok := r.tools[name]; ok {
		return name, input
	}
	a, ok := r.aliases[name]
	if !ok {
		return name, input
	}
	if _, ok := r.tools[a.Target]; !ok {
		return name, input
	}
	if a.Input != nil {
		input = a.Input(input)
	}
	return a.Target, input
}

// Register adds a tool; duplicate names are rejected.
func (r *Registry) Register(t Tool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	def := t.Definition()
	if def.Name == "" {
		return fmt.Errorf("tools: tool name is required")
	}
	if _, ok := r.tools[def.Name]; ok {
		return fmt.Errorf("%w: %s", ErrDuplicate, def.Name)
	}
	r.tools[def.Name] = t
	if s, ok := t.(Source); ok {
		r.sources = append(r.sources, s)
	}
	return nil
}

// Unregister removes a tool (returns false when absent).
func (r *Registry) Unregister(name string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.tools[name]
	delete(r.tools, name)
	return ok
}

// Get returns a tool by name.
func (r *Registry) Get(name string) (Tool, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.tools[name]
	if !ok {
		if a, isAlias := r.aliases[name]; isAlias {
			t, ok = r.tools[a.Target]
		}
	}
	if !ok {
		t, ok = r.late(name)
	}
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, name)
	}
	return t, nil
}

// List returns all definitions sorted by name.
func (r *Registry) List() []Definition {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Definition, 0, len(r.tools))
	for _, t := range r.tools {
		out = append(out, t.Definition())
	}
	seen := map[string]bool{}
	for _, s := range r.sources {
		for _, t := range s.LateTools() {
			d := t.Definition()
			if _, ok := r.tools[d.Name]; !ok && !seen[d.Name] {
				seen[d.Name] = true
				out = append(out, d)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Names lists registered tool names sorted.
func (r *Registry) Names() []string {
	defs := r.List()
	out := make([]string, 0, len(defs))
	for _, d := range defs {
		out = append(out, d.Name)
	}
	return out
}
