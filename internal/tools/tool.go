// Package tools implements the extensible tool registry: named tools with
// typed JSON inputs, structured outputs, execution timeouts, cancellation,
// error normalisation, permission gating and audit hooks. Built-in tools
// (filesystem, shell, git) enforce workspace boundaries via
// internal/workspace.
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
	// "command" for execute_shell. Empty defaults to "path".
	ResourceKey string `json:"resource_key,omitempty"`
}

// Result is the structured outcome of one tool execution.
type Result struct {
	Output   string         `json:"output"`   // model-facing text
	Data     map[string]any `json:"data"`     // structured details
	IsError  bool           `json:"is_error"` // surfaced as an error result to the model
	Duration time.Duration  `json:"-"`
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
	mu    sync.RWMutex
	tools map[string]Tool
}

// NewRegistry creates an empty registry.
func NewRegistry() *Registry {
	return &Registry{tools: map[string]Tool{}}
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
