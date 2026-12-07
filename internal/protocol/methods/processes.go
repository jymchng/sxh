package methods

// Background processes and monitors (docs/protocol/processes.md).
const (
	ProcessStart = "process.start"
	ProcessList  = "process.list"
	ProcessGet   = "process.get"
	ProcessLogs  = "process.logs"
	ProcessStop  = "process.stop"
	// ToolBackground promotes a running execute_shell call to a managed
	// background process (Ctrl+B).
	ToolBackground = "tool.background"

	MonitorList = "monitor.list"
	MonitorGet  = "monitor.get"
	MonitorStop = "monitor.stop"
)

// Schedules and goals (docs/protocol/schedules.md).
const (
	ScheduleCreate = "schedule.create"
	ScheduleList   = "schedule.list"
	ScheduleGet    = "schedule.get"
	ScheduleUpdate = "schedule.update"
	ScheduleDelete = "schedule.delete"
	// ScheduleWakeupsCancel cancels a session's pending wake-ups (the
	// user's interrupt of an idle session).
	ScheduleWakeupsCancel = "schedule.wakeups.cancel"

	SessionGoalSet   = "session.goal.set"
	SessionGoalGet   = "session.goal.get"
	SessionGoalClear = "session.goal.clear"
)
