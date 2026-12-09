package daemonlink

// Input gates (wave 2 group B): features of sxh-daemon the composer
// and its keys use (docs/protocol/turns.md, docs/protocol/models.md).
const (
	// GateThinkingToggle: session.configure thinking (on|off), Claude
	// Code's Alt+T (feature thinking_toggle).
	GateThinkingToggle Gate = "thinking_toggle"
)

func init() {
	RegisterGate(GateThinkingToggle, nil)
}
