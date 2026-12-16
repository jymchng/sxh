package state

import "strings"

// Live generations (stale fetched answers). The app reads some state with
// a list request (process.list, session.tree, workflow.list, ...) whose
// answer replaces what the mirror holds, while events change the same
// state. Since requests run on parallel read lanes (phase 1), the daemon
// may compute an answer before an event that Update applies first; the
// answer is then older than the mirror. Each area counts the events that
// change it: a caller notes LiveGen before the request and, when it
// moved by the answer's arrival, drops the answer and asks again (the
// new request starts after the event, so it holds the event's state).

// Live areas.
const (
	LiveProcesses = "processes"
	LiveMonitors  = "monitors"
	LiveSchedules = "schedules"
	LiveGoal      = "goal"
	LiveTree      = "tree"
	LiveWorkflows = "workflows"
)

// liveArea names the area an event type changes ("" none). The frequent
// ephemeral progress events (subagent.progress, .summary, .shells,
// workflow.progress) are left out: they carry live fields that the next
// one sets again, and counting them would ask again for as long as a
// child streams.
func liveArea(typ string) string {
	switch typ {
	case "subagent.progress", "subagent.summary", "subagent.shells", "workflow.progress":
		return ""
	}
	switch {
	case strings.HasPrefix(typ, "process."):
		if typ == "process.output" {
			return "" // the output tail, which the list does not carry
		}
		return LiveProcesses
	case strings.HasPrefix(typ, "monitor."):
		return LiveMonitors
	case strings.HasPrefix(typ, "schedule."):
		return LiveSchedules
	case strings.HasPrefix(typ, "goal."), typ == "usage.recorded":
		return LiveGoal
	case strings.HasPrefix(typ, "subagent."), typ == "message.sent":
		return LiveTree
	case strings.HasPrefix(typ, "workflow."):
		return LiveWorkflows
	}
	return ""
}

// LiveGen is the number of events applied so far that change an area.
func (s *Session) LiveGen(area string) int64 { return s.live[area] }

func (s *Session) bumpLive(typ string) {
	if a := liveArea(typ); a != "" {
		if s.live == nil {
			s.live = map[string]int64{}
		}
		s.live[a]++
	}
}
