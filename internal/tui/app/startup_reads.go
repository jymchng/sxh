package app

import (
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// StartupReads lists the reads the attach hooks of a new Model make for
// its session (PERF-BOOT-10, -13): the launch asks them with its
// session.open (as reads, answered by notifications after the open's
// answer, so the first frame never waits for them) and the hooks' calls
// then take those answers. Each entry has the method and params the
// hook sends (the session as daemonlink.SessionPlaceholder) and the
// hook's gate; a read listed here that the hooks do not make costs the
// daemon a read and nothing else, and a hook call missing here goes to
// the daemon (TestTUIRPCCountGuard counts both).
//
// The order is the order of their weight on the screen: the footer and
// the menus first.
//
// mods.list is not one of them: the mods' state changes only through
// ephemeral events, which the event stream does not replay from the
// snapshot's cursor, and the attach that loads the mods runs their
// session.start (which may open a pane) right before the stream is
// subscribed. A list read by the open would miss what happened between
// it and the subscription, so mods_state.go reads it once the stream is
// live (modsStream).
func StartupReads(caps daemonlink.Capabilities, role daemonlink.Role, withPrefs bool) []daemonlink.OpenCall {
	sid := daemonlink.SessionPlaceholder
	gate := func(g daemonlink.Gate) bool { return caps.Gate(g) }
	var out []daemonlink.OpenCall
	add := func(on bool, method string, params map[string]any) {
		if on {
			out = append(out, daemonlink.OpenCall{Method: method, Params: params})
		}
	}
	bySession := map[string]any{"session_id": sid}
	// The settings problems (settings_errors.go), values only
	// (PERF-BOOT-06). With a preferences store the launch reads the
	// preferences with the session as one of its steps and hands them
	// over (Options.PrefsFresh): the problems come with them and the
	// hooks ask for nothing (OWN-121; two reads before).
	if gate(daemonlink.GateSettings) && !withPrefs {
		out = append(out, daemonlink.OpenCall{Method: "settings.get", Params: bySession, View: "values"})
	}
	add(gate(daemonlink.GateModelSwitch), "model.list", bySession)                                                                   // cmd_model.go
	add(gate(daemonlink.GateContext), "session.context", bySession)                                                                  // cmd_contextwarn.go
	add(gate(daemonlink.GateCommands), "commands.list", bySession)                                                                   // customcmds.go
	add(gate(daemonlink.GateMemoryIndexOver), "memory.list", bySession)                                                              // memory_over.go
	add(gate(daemonlink.GateAgentDefinitions), "agent.definitions.list", bySession)                                                  // mentions.go
	add(gate(daemonlink.GateTodos), "session.todos", bySession)                                                                      // todos.go
	add(gate(daemonlink.GateInteractions), "interaction.list", map[string]any{"session_id": sid, "state": state.InteractionPending}) // interactions.go
	add(gate(GateWorkflows), "workflow.list", bySession)                                                                             // workflows.go
	add(gate(daemonlink.GateArtifactPages), "page.list", bySession)                                                                  // cmd_artifacts.go
	add(gate(daemonlink.GateProcesses), "process.list", bySession)                                                                   // cmd_tasks.go seedBackground
	add(gate(daemonlink.GateMonitors), "monitor.list", bySession)
	add(gate(daemonlink.GateSchedules), "schedule.list", bySession)
	add(gate(daemonlink.GateGoals), "session.goal.get", bySession)
	add(gate(daemonlink.GateSessionTree), "session.tree", bySession)
	// The durable rows read back on every attach (model_fallback.go,
	// cmd_skills.go).
	replay := func(types ...string) map[string]any {
		return map[string]any{"session_id": sid, "after": 0, "limit": fallbackPage, "types": types}
	}
	add(gate("model_fallback"), "events.replay", replay("model.fallback"))
	add(gate(gateCompactionRows), "events.replay", replay(compactionRowEvents...)) // compaction_rows.go
	add(gate(featureAnnouncedRows), "events.replay", replay(eventAgentsAnnounced, eventSkillsAnnounced))
	add(gate(GateSandbox), "sandbox.status", bySession) // cmd_sandbox.go (the slowest: last)
	return out
}

// StartupSteps lists the start-up calls of the attach hooks that are no
// reads (they change something on the daemon: session.tasks tracks the
// list, session.messages expires due messages), so they run in order
// as the open's last steps; an error is the hook's answer.
func StartupSteps(caps daemonlink.Capabilities) []daemonlink.OpenCall {
	sid := daemonlink.SessionPlaceholder
	var out []daemonlink.OpenCall
	if caps.Gate(daemonlink.GatePush) { // push.go: the first presence report
		out = append(out, daemonlink.OpenCall{Method: "session.presence", Params: map[string]any{"session_id": sid}, Optional: true})
	}
	if caps.Gate(daemonlink.GateTasks) { // tasklist.go
		out = append(out, daemonlink.OpenCall{Method: "session.tasks", Params: map[string]any{"session_id": sid}, Optional: true})
	}
	if caps.Gate(daemonlink.GateSessionMessages) { // msg_inbox.go
		out = append(out, daemonlink.OpenCall{Method: "session.messages", Params: map[string]any{"session_id": sid, "state": "pending", "limit": 50}, Optional: true})
	}
	return out
}
