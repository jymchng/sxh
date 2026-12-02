package builtin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/sxh-io/sxh/internal/memory"
	"github.com/sxh-io/sxh/internal/tools"
)

// MemoryNotify is told which memory files a successful tool call changed
// (the application turns it into memory.updated events).
type MemoryNotify func(ctx context.Context, changes []memory.Change)

// memoryTool is the model-facing memory tool. It can only reach the
// daemon-managed memory directories of its store (internal/memory
// validates every path), never the workspace, so it needs no approval.
type memoryTool struct {
	store  *memory.Store
	notify MemoryNotify
}

// NewMemory builds the memory tool over a store.
func NewMemory(store *memory.Store, notify MemoryNotify) tools.Tool {
	return &memoryTool{store: store, notify: notify}
}

const memoryDescription = `Read and write your persistent memory: plain text files under /memories that survive this conversation.

/memories/user/ holds notes about the user that apply to every project; /memories/project/ holds notes about this project. Keep a MEMORY.md index in each directory (one line per file); its content is shown to you at the start of every conversation.

Commands:
- view: show a directory listing (path "/memories", "/memories/project", ...) or a file with line numbers; optional view_range [start_line, end_line] (end -1 = to the end).
- create: create a new file at path with file_text. Fails when the file exists.
- str_replace: replace the single occurrence of old_str in the file at path with new_str.
- insert: insert insert_text after line insert_line (0 = at the top) of the file at path.
- delete: delete the file or directory at path.
- rename: move old_path to new_path. Fails when the destination exists.

Paths must stay under /memories/user/ or /memories/project/. Do not store secrets or credentials.`

var memorySchema = json.RawMessage(`{"type":"object","properties":{` +
	`"command":{"type":"string","enum":["view","create","str_replace","insert","delete","rename"]},` +
	`"path":{"type":"string","description":"Path under /memories (all commands except rename)"},` +
	`"view_range":{"type":"array","items":{"type":"integer"},"description":"view: [start_line, end_line]"},` +
	`"file_text":{"type":"string","description":"create: the file content"},` +
	`"old_str":{"type":"string","description":"str_replace: text to replace (must occur exactly once)"},` +
	`"new_str":{"type":"string","description":"str_replace: replacement text"},` +
	`"insert_line":{"type":"integer","description":"insert: line number to insert after (0 = top)"},` +
	`"insert_text":{"type":"string","description":"insert: the text to insert"},` +
	`"old_path":{"type":"string","description":"rename: current path"},` +
	`"new_path":{"type":"string","description":"rename: new path"}` +
	`},"required":["command"],"additionalProperties":false}`)

func (t *memoryTool) Definition() tools.Definition {
	return tools.Definition{
		Name:        "memory",
		Description: memoryDescription,
		InputSchema: memorySchema,
		// The tool changes daemon-owned state only, never the workspace,
		// so it is offered and allowed in every permission mode.
		Effects: []tools.Effect{tools.EffectRead},
	}
}

func (t *memoryTool) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var c memory.Command
	if err := json.Unmarshal(input, &c); err != nil {
		return tools.Result{Output: "Error: invalid memory input: " + err.Error(), IsError: true}, nil
	}
	if t.store == nil {
		return tools.Result{Output: "Error: memory is not available in this session", IsError: true}, nil
	}
	out, changes, err := t.store.Exec(c)
	if err != nil {
		if !isMemoryUserError(err) {
			return tools.Result{}, fmt.Errorf("memory %s: %w", c.Command, err)
		}
		return tools.Result{Output: memory.ModelError(err), IsError: true, Data: map[string]any{"command": c.Command}}, nil
	}
	if len(changes) > 0 && t.notify != nil {
		t.notify(ctx, changes)
	}
	data := map[string]any{"command": c.Command}
	if len(changes) > 0 {
		data["changes"] = changes
	}
	return tools.Result{Output: out, Data: data}, nil
}

// isMemoryUserError reports whether err is a rejection the model can act
// on (as opposed to an I/O failure of the store).
func isMemoryUserError(err error) bool {
	for _, target := range []error{
		memory.ErrInvalidPath, memory.ErrNotFound, memory.ErrExists,
		memory.ErrTooLarge, memory.ErrIsDirectory, memory.ErrUnknown,
	} {
		if errors.Is(err, target) {
			return true
		}
	}
	return false
}

// Summary renders the call for progress lines.
func (t *memoryTool) Summary(input json.RawMessage) string {
	var c memory.Command
	if json.Unmarshal(input, &c) != nil {
		return "memory"
	}
	switch c.Command {
	case "rename":
		return "memory rename " + c.OldPath + " -> " + c.NewPath
	}
	return "memory " + c.Command + " " + c.Path
}
