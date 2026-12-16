package server_test

import (
	"testing"

	"github.com/sxh-io/sxh/internal/server"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
)

// Lane declarations of every route (PERF-GUARD-05, PRD-02
// docs/perf/prd-02-wire.md). Each route is declared here with the lane
// a streaming connection runs it on:
//
//   - ordered: in order on the connection's reader (every mutating
//     route; the default of a RouteSpec);
//   - read: read-only, on its own goroutine beside the ordered lane
//     (RouteSpec.ReadOnly, internal/server/lanes.go);
//   - concurrent: a long call on its own goroutine
//     (RouteSpec.Concurrent).
//
// A new route fails TestRouteLanesDeclared until it is added here:
// decide whether it only reads (then it may be "read", after checking
// that no client depends on its answer coming before a later request's)
// or must stay "ordered". Phase 1 (PERF-WIRE-10) replaces this table by
// a lane on every RouteSpec.
const (
	laneOrdered    = server.LaneOrdered
	laneRead       = server.LaneRead
	laneConcurrent = server.LaneConcurrent
)

var routeLanes = map[string]server.Lane{
	"agent.autofix_pr":                   laneConcurrent,
	"agent.background":                   laneOrdered,
	"agent.cancel":                       laneOrdered,
	"agent.cancel_all":                   laneOrdered,
	"agent.definitions.list":             laneOrdered,
	"agent.foreground":                   laneOrdered,
	"agent.fork":                         laneOrdered,
	"agent.remote_finish":                laneConcurrent,
	"agent.remote_start":                 laneConcurrent,
	"agent.worktree":                     laneOrdered,
	"artifact.get":                       laneOrdered,
	"client.prefs.get":                   laneOrdered,
	"client.prefs.set":                   laneOrdered,
	"commands.builtin_prompt":            laneConcurrent,
	"commands.list":                      laneRead,
	"commands.render":                    laneConcurrent,
	"config.check":                       laneOrdered,
	"config.rows":                        laneOrdered,
	"conversation.get":                   laneOrdered,
	"conversation.history":               laneRead,
	"conversation.list":                  laneRead,
	"design.project.list":                laneOrdered,
	"events.latest":                      laneOrdered,
	"events.replay":                      laneOrdered,
	"events.subscribe":                   laneOrdered,
	"events.subscribe_all":               laneOrdered,
	"events.unsubscribe":                 laneOrdered,
	"events.unsubscribe_all":             laneOrdered,
	"extensions.preview":                 laneOrdered,
	"extensions.reload":                  laneOrdered,
	"hooks.list":                         laneOrdered,
	"hooks.notify":                       laneOrdered,
	"hooks.run_setup":                    laneOrdered,
	"input.image.upload":                 laneOrdered,
	"instructions.init_prompt":           laneOrdered,
	"instructions.list":                  laneOrdered,
	"interaction.answer":                 laneOrdered,
	"interaction.cancel":                 laneOrdered,
	"interaction.get":                    laneOrdered,
	"interaction.list":                   laneOrdered,
	"mcp.approve":                        laneOrdered,
	"mcp.authenticate":                   laneOrdered,
	"mcp.clear_auth":                     laneOrdered,
	"mcp.complete_auth":                  laneOrdered,
	"mcp.list":                           laneOrdered,
	"mcp.read_resource":                  laneOrdered,
	"mcp.reset_project_choices":          laneOrdered,
	"mcp.resources":                      laneOrdered,
	"mcp.restart":                        laneOrdered,
	"mcp.set_enabled":                    laneOrdered,
	"mcp.task_stop":                      laneOrdered,
	"mcp.tasks":                          laneOrdered,
	"memory.delete":                      laneOrdered,
	"memory.get":                         laneOrdered,
	"memory.list":                        laneOrdered,
	"memory.put":                         laneOrdered,
	"memory.remember":                    laneOrdered,
	"model.list":                         laneRead,
	"mods.hot_reload_answer":             laneOrdered,
	"mods.list":                          laneOrdered,
	"mods.prompt_event":                  laneConcurrent,
	"mods.reload":                        laneConcurrent,
	"mods.render":                        laneConcurrent,
	"mods.reply":                         laneOrdered,
	"mods.test":                          laneConcurrent,
	"mods.ui_event":                      laneConcurrent,
	"monitor.get":                        laneOrdered,
	"monitor.list":                       laneOrdered,
	"monitor.stop":                       laneOrdered,
	"output_style.list":                  laneOrdered,
	"page.comment.add":                   laneOrdered,
	"page.comment.list":                  laneOrdered,
	"page.delete":                        laneOrdered,
	"page.get":                           laneOrdered,
	"page.list":                          laneOrdered,
	"permission.approve":                 laneOrdered,
	"permission.auto_mode.critique":      laneOrdered,
	"permission.auto_mode.reset":         laneOrdered,
	"permission.auto_mode.rules":         laneOrdered,
	"permission.auto_mode.setup.cancel":  laneOrdered,
	"permission.auto_mode.setup.propose": laneConcurrent,
	"permission.auto_mode.setup.status":  laneOrdered,
	"permission.auto_mode.setup.write":   laneOrdered,
	"permission.blocked.list":            laneOrdered,
	"permission.blocked.retry":           laneOrdered,
	"permission.deny":                    laneOrdered,
	"permission.get":                     laneOrdered,
	"permission.list":                    laneOrdered,
	"permission.rules.add":               laneOrdered,
	"permission.rules.list":              laneOrdered,
	"permission.rules.remove":            laneOrdered,
	"plan.get":                           laneOrdered,
	"plan.update":                        laneOrdered,
	"plugin.disable":                     laneOrdered,
	"plugin.enable":                      laneOrdered,
	"plugin.install":                     laneOrdered,
	"plugin.list":                        laneOrdered,
	"plugin.marketplace.add":             laneOrdered,
	"plugin.marketplace.list":            laneOrdered,
	"plugin.marketplace.remove":          laneOrdered,
	"plugin.marketplace.update":          laneOrdered,
	"plugin.uninstall":                   laneOrdered,
	"plugin.update":                      laneOrdered,
	"plugin.validate":                    laneOrdered,
	"process.get":                        laneOrdered,
	"process.list":                       laneOrdered,
	"process.logs":                       laneOrdered,
	"process.start":                      laneOrdered,
	"process.stop":                       laneOrdered,
	"profiles.delete":                    laneOrdered,
	"profiles.get":                       laneOrdered,
	"profiles.list":                      laneOrdered,
	"profiles.save":                      laneOrdered,
	"runtime.auth":                       laneOrdered,
	"runtime.capabilities":               laneOrdered,
	"runtime.health":                     laneRead,
	"runtime.heapdump":                   laneConcurrent,
	"runtime.keys":                       laneOrdered,
	"runtime.restart":                    laneOrdered,
	"runtime.shutdown":                   laneOrdered,
	"runtime.status":                     laneOrdered,
	"runtime.usage":                      laneOrdered,
	"sandbox.status":                     laneOrdered,
	"sandbox.update":                     laneOrdered,
	"schedule.create":                    laneOrdered,
	"schedule.delete":                    laneOrdered,
	"schedule.get":                       laneOrdered,
	"schedule.list":                      laneOrdered,
	"schedule.move":                      laneOrdered,
	"schedule.update":                    laneOrdered,
	"schedule.wakeups.cancel":            laneOrdered,
	"session.add_dir":                    laneOrdered,
	"session.archive":                    laneOrdered,
	"session.attach":                     laneOrdered,
	"session.cancel_message":             laneOrdered,
	"session.changes":                    laneOrdered,
	"session.checkpoints":                laneOrdered,
	"session.child_env":                  laneOrdered,
	"session.code_mode":                  laneOrdered,
	"session.code_mode.scripts":          laneOrdered,
	"session.code_mode.stop":             laneOrdered,
	"session.compact":                    laneOrdered,
	"session.configure":                  laneOrdered,
	"session.context":                    laneRead,
	"session.create":                     laneOrdered,
	"session.create_worktree":            laneOrdered,
	"session.cwd.set":                    laneOrdered,
	"session.delete":                     laneOrdered,
	"session.detach":                     laneOrdered,
	"session.env.set":                    laneOrdered,
	"session.export":                     laneOrdered,
	"session.fast_mode":                  laneOrdered,
	"session.fork":                       laneOrdered,
	"session.generate_name":              laneOrdered,
	"session.get":                        laneOrdered,
	"session.goal.clear":                 laneOrdered,
	"session.goal.get":                   laneOrdered,
	"session.goal.set":                   laneOrdered,
	"session.list":                       laneOrdered,
	"session.messages":                   laneOrdered,
	"session.move":                       laneOrdered,
	"session.overview":                   laneRead,
	"session.peers":                      laneOrdered,
	"session.presence":                   laneOrdered,
	"session.record_local_command":       laneOrdered,
	"session.remove_dir":                 laneOrdered,
	"session.rewind":                     laneOrdered,
	"session.send_message":               laneOrdered,
	"session.shell":                      laneConcurrent,
	"session.shell_background":           laneOrdered,
	"session.shell_cancel":               laneOrdered,
	"session.shell_input":                laneOrdered,
	"session.shell_output":               laneConcurrent,
	"session.side_query":                 laneConcurrent,
	"session.side_query.cancel":          laneOrdered,
	"session.snapshot":                   laneOrdered,
	"session.tasks":                      laneOrdered,
	"session.terminate":                  laneOrdered,
	"session.todos":                      laneOrdered,
	"session.tree":                       laneOrdered,
	"session.unrewind":                   laneOrdered,
	"session.update":                     laneOrdered,
	"session.usage":                      laneOrdered,
	"settings.get":                       laneRead,
	"settings.update":                    laneOrdered,
	"shell.snapshot.refresh":             laneConcurrent,
	"shell.status":                       laneOrdered,
	"skills.list":                        laneOrdered,
	"skills.run":                         laneConcurrent,
	"storage.cleanup":                    laneOrdered,
	"storage.status":                     laneOrdered,
	"team.get":                           laneOrdered,
	"tool.background":                    laneOrdered,
	"tool.output_tail":                   laneOrdered,
	"tools.get":                          laneOrdered,
	"tools.list":                         laneOrdered,
	"turn.cancel":                        laneOrdered,
	"turn.get":                           laneOrdered,
	"turn.list":                          laneOrdered,
	"turn.queue.list":                    laneOrdered,
	"turn.queue.remove":                  laneOrdered,
	"turn.send_now":                      laneOrdered,
	"turn.steer":                         laneOrdered,
	"turn.submit":                        laneOrdered,
	"worker.cancel":                      laneOrdered,
	"worker.get":                         laneOrdered,
	"worker.list":                        laneOrdered,
	"workflow.agent.retry":               laneOrdered,
	"workflow.agent.skip":                laneOrdered,
	"workflow.get":                       laneOrdered,
	"workflow.list":                      laneOrdered,
	"workflow.named":                     laneOrdered,
	"workflow.pause":                     laneOrdered,
	"workflow.resume":                    laneOrdered,
	"workflow.save":                      laneOrdered,
	"workflow.stop":                      laneOrdered,
	"workspace.files":                    laneRead,
	"workspace.git_diff":                 laneOrdered,
	"workspace.git_status":               laneOrdered,
	"workspace.roots":                    laneOrdered,
	"workspace.trust.get":                laneOrdered,
	"workspace.trust.set":                laneOrdered,
}

func TestRouteLanesDeclared(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	seen := map[string]bool{}
	for _, m := range d.Server.Methods() {
		seen[m] = true
		spec, _ := d.Server.Spec(m)
		want, ok := routeLanes[m]
		if !ok {
			t.Errorf("route %s (lane %s) has no lane declaration in routeLanes (internal/server/lanes_test.go)", m, spec.Lane())
			continue
		}
		if got := spec.Lane(); got != want {
			t.Errorf("route %s runs on the %s lane, declared %s", m, got, want)
		}
	}
	for m := range routeLanes {
		if !seen[m] {
			t.Errorf("routeLanes declares %s, which no module registers: remove it", m)
		}
	}
}
