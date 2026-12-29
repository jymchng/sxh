package state

// MetaStartedFrom is the session metadata key that says where a session
// was started; StartedFromAgents is the agents view's dispatch input.
const (
	MetaStartedFrom   = "started_from"
	StartedFromAgents = "agents_view"
)

// HeaderMark is what the header names before the folder: "@sxh" for a
// session the agents view started, "" for any other.
func HeaderMark(s SessionInfo) string {
	if s.Metadata[MetaStartedFrom] == StartedFromAgents {
		return "@sxh"
	}
	return ""
}
