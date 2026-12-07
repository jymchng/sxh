package event

// Background processes, monitors, schedules and goals (BE-E1). Payloads
// are documented in docs/protocol/processes.md and
// docs/protocol/schedules.md. ProcessOutput (ephemeral) is declared with
// the core ephemeral types.
const (
	ProcessStarted = "process.started"
	ProcessExited  = "process.exited"

	MonitorStarted = "monitor.started"
	MonitorEvent   = "monitor.event"
	MonitorEnded   = "monitor.ended"

	ScheduleCreated = "schedule.created"
	ScheduleUpdated = "schedule.updated"
	ScheduleDeleted = "schedule.deleted"
	ScheduleFired   = "schedule.fired"
	ScheduleEnded   = "schedule.ended"

	GoalSet       = "goal.set"
	GoalEvaluated = "goal.evaluated"
	GoalAchieved  = "goal.achieved"
	GoalCleared   = "goal.cleared"
	GoalPaused    = "goal.paused"
	GoalResumed   = "goal.resumed"

	// ScheduleWakeupsCancelled (ephemeral) says that an interrupt of the
	// session cancelled its pending wake-ups. Payload: {session_id,
	// cancelled, schedule_ids?, turn_ids?, reason: "interrupt"}.
	ScheduleWakeupsCancelled = "schedule.wakeups_cancelled"
)

func init() { RegisterEphemeral(ScheduleWakeupsCancelled) }
