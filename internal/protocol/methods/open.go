package methods

// Start-up in one request (PERF-BOOT-10, docs/protocol.md "session.open").
const (
	// SessionOpen runs a launch's ordered steps (create or resume,
	// attach, configuration, snapshot) and its start-up reads in one
	// request.
	SessionOpen = "session.open"
	// NotifySessionOpenRead carries one start-up read of a session.open
	// to the connection that sent it.
	NotifySessionOpenRead = "session.open.read"
)
