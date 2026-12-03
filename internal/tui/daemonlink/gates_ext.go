package daemonlink

// Feature strings of the extensions area (BE-D2,
// docs/protocol/extensions.md) that differ from the gate names: sxh-daemon
// advertises commands.list and commands.render as `custom_commands`.
func init() {
	RegisterGate(GateCommands, nil, "custom_commands")
}
