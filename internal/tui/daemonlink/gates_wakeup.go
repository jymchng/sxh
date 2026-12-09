package daemonlink

// GateWakeupInterrupt: the daemon cancels a session's pending wake-ups
// on an interrupt (feature wakeup_interrupt | method
// schedule.wakeups.cancel), so Esc and Ctrl+C on an idle session can
// cancel them (BG-32).
const GateWakeupInterrupt Gate = "wakeup_interrupt"

// GateScheduleMove: schedule.move hands a schedule to another session
// with its id, so /clear carries a loop over with its jitter.
const GateScheduleMove Gate = "schedule_move"

func init() {
	RegisterGate(GateWakeupInterrupt, []string{"schedule.wakeups.cancel"})
	RegisterGate(GateScheduleMove, []string{"schedule.move"})
}
