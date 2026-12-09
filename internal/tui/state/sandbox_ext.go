package state

func init() {
	// A sandbox violation of the session: the app shows Claude Code's
	// "Sandbox blocked N operations" notice (app/sandbox_notice.go).
	Register("sandbox.violation", reduceNoop)
}
