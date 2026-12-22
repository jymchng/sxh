package daemonlink

// Gates of the memory, instruction, output-style and workspace-root
// surfaces (BE-D1, docs/protocol/memory.md and docs/protocol/workspace.md).
// The backend advertises the features `instructions`, `memory`,
// `output_styles` and `workspace_roots`; the finer TUI gates below open
// on those too, so a daemon that lists features but not methods still
// enables the commands.
const (
	// GateMemoryView: the /memory pane, which shows instruction files,
	// memory files or both.
	GateMemoryView Gate = "memory_view"
	// GateMemoryIndexOver: memory.list says which load limit a MEMORY.md
	// is over.
	GateMemoryIndexOver Gate = "memory_index_over"
)

func init() {
	RegisterGate(GateMemoryView, []string{"instructions.list", "memory.list"}, "instructions", "memory")
	RegisterGate(GateMemoryIndexOver, nil, "memory_index_over")
	RegisterGate(GateInitPrompt, nil, "instructions")
	RegisterGate(GateRemember, nil, "memory")
	RegisterGate(GateRoots, []string{"session.remove_dir"})
}
