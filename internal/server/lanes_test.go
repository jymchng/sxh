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
	"agent.definitions.list":             laneRead,
	"agent.foreground":                   laneOrdered,
	"agent.fork":                         laneOrdered,
	"agent.remote_finish":                laneConcurrent,
	"agent.remote_start":                 laneConcurrent,
	"agent.worktree":                     laneOrdered,
	"artifact.get":                       laneRead,
	"client.prefs.get":                   laneRead,
	"client.prefs.set":                   laneOrdered,
	"commands.builtin_prompt":            laneConcurrent,
	"commands.list":                      laneRead,
	"commands.render":                    laneConcurrent,
	"config.check":                       laneOrdered,
	"config.rows":                        laneOrdered,
	"conversation.get":                   laneRead,
	"conversation.history":               laneRead,
	"conversation.list":                  laneRead,
	"design.project.list":                laneRead,
	"events.latest":                      laneRead,
	"events.replay":                      laneRead,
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
	"instructions.list":                  laneRead,
	"interaction.answer":                 laneOrdered,
	"interaction.cancel":                 laneOrdered,
	"interaction.get":                    laneRead,
	"interaction.list":                   laneRead,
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
	"mcp.tasks":                          laneRead,
	"memory.delete":                      laneOrdered,
	"memory.get":                         laneRead,
	"memory.list":                        laneRead,
	"memory.put":                         laneOrdered,
	"memory.remember":                    laneOrdered,
	"model.list":                         laneRead,
	"mods.hot_reload_answer":             laneOrdered,
	"mods.list":                          laneRead,
	"mods.prompt_event":                  laneConcurrent,
	"mods.reload":                        laneConcurrent,
	"mods.render":                        laneConcurrent,
	"mods.reply":                         laneOrdered,
	"mods.test":                          laneConcurrent,
	"mods.ui_event":                      laneConcurrent,
	"monitor.get":                        laneRead,
	"monitor.list":                       laneRead,
	"monitor.stop":                       laneOrdered,
	"output_style.list":                  laneRead,
	"page.comment.add":                   laneOrdered,
	"page.comment.list":                  laneRead,
	"page.delete":                        laneOrdered,
	"page.get":                           laneRead,
	"page.list":                          laneRead,
	"permission.approve":                 laneOrdered,
	"permission.auto_mode.critique":      laneOrdered,
	"permission.auto_mode.reset":         laneOrdered,
	"permission.auto_mode.rules":         laneRead,
	"permission.auto_mode.setup.cancel":  laneOrdered,
	"permission.auto_mode.setup.propose": laneConcurrent,
	"permission.auto_mode.setup.status":  laneRead,
	"permission.auto_mode.setup.write":   laneOrdered,
	"permission.blocked.list":            laneRead,
	"permission.blocked.retry":           laneOrdered,
	"permission.deny":                    laneOrdered,
	"permission.get":                     laneRead,
	"permission.list":                    laneRead,
	"permission.rules.add":               laneOrdered,
	"permission.rules.list":              laneRead,
	"permission.rules.remove":            laneOrdered,
	"plan.get":                           laneOrdered,
	"plan.update":                        laneOrdered,
	"plugin.disable":                     laneOrdered,
	"plugin.enable":                      laneOrdered,
	"plugin.install":                     laneOrdered,
	"plugin.list":                        laneOrdered,
	"plugin.marketplace.add":             laneOrdered,
	"plugin.marketplace.list":            laneRead,
	"plugin.marketplace.remove":          laneOrdered,
	"plugin.marketplace.update":          laneOrdered,
	"plugin.uninstall":                   laneOrdered,
	"plugin.update":                      laneOrdered,
	"plugin.validate":                    laneOrdered,
	"process.get":                        laneRead,
	"process.list":                       laneRead,
	"process.logs":                       laneRead,
	"process.start":                      laneOrdered,
	"process.stop":                       laneOrdered,
	"profiles.delete":                    laneOrdered,
	"profiles.get":                       laneRead,
	"profiles.list":                      laneRead,
	"profiles.save":                      laneOrdered,
	"runtime.auth":                       laneOrdered,
	"runtime.capabilities":               laneRead,
	"runtime.health":                     laneRead,
	"runtime.heapdump":                   laneConcurrent,
	"runtime.keys":                       laneRead,
	"runtime.restart":                    laneOrdered,
	"runtime.shutdown":                   laneOrdered,
	"runtime.status":                     laneRead,
	"runtime.usage":                      laneRead,
	"sandbox.status":                     laneRead,
	"sandbox.update":                     laneOrdered,
	"sandbox.network.allow":              laneOrdered,
	"schedule.create":                    laneOrdered,
	"schedule.delete":                    laneOrdered,
	"schedule.get":                       laneRead,
	"schedule.list":                      laneRead,
	"schedule.move":                      laneOrdered,
	"schedule.update":                    laneOrdered,
	"schedule.wakeups.cancel":            laneOrdered,
	"session.add_dir":                    laneOrdered,
	"session.archive":                    laneOrdered,
	"session.attach":                     laneOrdered,
	"session.cancel_message":             laneOrdered,
	"session.changes":                    laneRead,
	"session.checkpoints":                laneRead,
	"session.child_env":                  laneOrdered,
	"session.code_mode":                  laneOrdered,
	"session.code_mode.scripts":          laneRead,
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
	"session.export":                     laneRead,
	"session.fast_mode":                  laneOrdered,
	"session.fork":                       laneOrdered,
	"session.generate_name":              laneOrdered,
	"session.get":                        laneRead,
	"session.goal.clear":                 laneOrdered,
	"session.goal.get":                   laneRead,
	"session.goal.set":                   laneOrdered,
	"session.open":                       laneOrdered,
	"session.list":                       laneRead,
	"session.messages":                   laneOrdered,
	"session.move":                       laneOrdered,
	"session.overview":                   laneRead,
	"session.peers":                      laneRead,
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
	"session.snapshot":                   laneRead,
	"session.tasks":                      laneOrdered,
	"session.terminate":                  laneOrdered,
	"session.todos":                      laneRead,
	"session.tree":                       laneRead,
	"session.unrewind":                   laneOrdered,
	"session.update":                     laneOrdered,
	"session.usage":                      laneRead,
	"settings.get":                       laneRead,
	"settings.update":                    laneOrdered,
	"shell.snapshot.refresh":             laneConcurrent,
	"shell.status":                       laneRead,
	"skills.list":                        laneOrdered,
	"skills.run":                         laneConcurrent,
	"storage.cleanup":                    laneOrdered,
	"storage.status":                     laneOrdered,
	"team.get":                           laneRead,
	"tool.background":                    laneOrdered,
	"tool.output_tail":                   laneRead,
	"tools.get":                          laneRead,
	"tools.list":                         laneOrdered,
	"turn.cancel":                        laneOrdered,
	"turn.get":                           laneRead,
	"turn.list":                          laneRead,
	"turn.queue.list":                    laneRead,
	"turn.queue.remove":                  laneOrdered,
	"turn.send_now":                      laneOrdered,
	"turn.steer":                         laneOrdered,
	"turn.submit":                        laneOrdered,
	"worker.cancel":                      laneOrdered,
	"worker.get":                         laneRead,
	"worker.list":                        laneRead,
	"workflow.agent.retry":               laneOrdered,
	"workflow.agent.skip":                laneOrdered,
	"workflow.get":                       laneRead,
	"workflow.list":                      laneRead,
	"workflow.named":                     laneRead,
	"workflow.pause":                     laneOrdered,
	"workflow.resume":                    laneOrdered,
	"workflow.save":                      laneOrdered,
	"workflow.stop":                      laneOrdered,
	"workspace.files":                    laneRead,
	"workspace.git_diff":                 laneOrdered,
	"workspace.git_status":               laneOrdered,
	"workspace.roots":                    laneRead,
	"workspace.trust.get":                laneRead,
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
