package app

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/hub"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// TUI-5: background work, subagents, the agent hub and messaging.

// tui5Features are the BE-E1 and BE-E2 feature strings.
var tui5Features = []string{
	"processes", "process_logs", "tool_background", "monitors", "schedules", "goals",
	"subagents", "background_agents", "agent_definitions", "session_tree", "session_overview",
	"messaging", "turn_steer", "turn_queue", "permission_grants",
	// The hub's new sessions default to a git worktree (HUB-10).
	"session_background",
}

var tui5Methods = []string{"session.peers", "session.archive", "session.delete", "agent.cancel", "turn.steer", "session.configure"}

// tui5Fixture is a fixture whose daemon advertises the given features
// (all TUI-5 features when none are given).
func tui5Fixture(t *testing.T, features ...string) *fixture {
	t.Helper()
	f := newFixture(t, daemonlink.RoleApprover)
	methods := tui5Methods
	if features == nil {
		features = tui5Features
	} else if len(features) == 1 && features[0] == "none" {
		features, methods = nil, nil
	}
	base := []string{"durable_events", "ephemeral_events", "replay", "replay_to_live", "multi_client", "approvals", "tools"}
	f.m.o.Caps = daemonlink.CapabilitiesFrom("0.1.0", methods, append(base, features...))
	f.link.Caps = f.m.o.Caps
	return f
}

// router answers FakeLink.Call by method.
type router map[string]func(params map[string]any) (any, error)

func (f *fixture) route(r router) { f.link.CallFn = r.callFn() }

// callFn answers FakeLink.Call from the router, JSON-converting the
// handler's value into the caller's result.
func (r router) callFn() func(method string, params, result any) error {
	return func(method string, params, result any) error {
		h, ok := r[method]
		if !ok {
			return &daemonlink.RPCError{Method: method, Code: daemonlink.CodeMethodNotFound, Message: "method not found: " + method}
		}
		p, _ := params.(map[string]any)
		v, err := h(p)
		if err != nil || result == nil || v == nil {
			return err
		}
		raw, err := json.Marshal(v)
		if err != nil {
			return err
		}
		return json.Unmarshal(raw, result)
	}
}

func okv(v any) func(map[string]any) (any, error) {
	return func(map[string]any) (any, error) { return v, nil }
}

func (f *fixture) lastCall(method string) map[string]any {
	f.t.Helper()
	cs := f.link.CallsTo(method)
	if len(cs) == 0 {
		f.t.Fatalf("no %s call; calls: %+v", method, f.link.Calls())
	}
	p, _ := cs[len(cs)-1].Args[0].(map[string]any)
	return p
}

func (f *fixture) has(want ...string) {
	f.t.Helper()
	s := f.screen()
	for _, w := range want {
		if !strings.Contains(s, w) {
			f.t.Fatalf("screen lacks %q:\n%s", w, s)
		}
	}
}

func (f *fixture) lacks(text string) {
	f.t.Helper()
	if s := f.screen(); strings.Contains(s, text) {
		f.t.Fatalf("screen shows %q:\n%s", text, s)
	}
}

// startTurn starts turn id with a user prompt.
func startTurn(f *fixture, id, text string, seq int64) {
	start := f.clock.Now()
	st := f.ev("turn.started", map[string]any{"turn_id": id})
	st.Turn = &state.Turn{ID: id, SessionID: "ses-1", Input: text, Status: state.TurnRunning, StartedAt: &start, CreatedAt: start}
	user := f.ev("message.created", map[string]any{"item_id": id + "-u", "turn_id": id, "type": state.ItemUser})
	user.Item = item(id+"-u", id, state.ItemUser, seq, map[string]any{"text": text})
	f.emit(st, user)
}

func toolCall(f *fixture, turn, itemID, callID, name string, args map[string]any, seq int64) {
	call := f.ev("message.created", map[string]any{"item_id": itemID, "turn_id": turn, "type": state.ItemToolCall})
	call.Item = item(itemID, turn, state.ItemToolCall, seq, map[string]any{"call_id": callID, "name": name, "arguments": args})
	f.emit(call)
}

func toolResult(f *fixture, turn, itemID, callID, out string, data map[string]any, seq int64) {
	res := f.ev("message.created", map[string]any{"item_id": itemID, "turn_id": turn, "type": state.ItemToolResult})
	content := map[string]any{"call_id": callID, "output": map[string]any{"output": out, "is_error": false}}
	if data != nil {
		content["data"] = data
	}
	res.Item = item(itemID, turn, state.ItemToolResult, seq, content)
	f.emit(res)
}

func completeTurn(f *fixture, id string) {
	end := f.clock.Now()
	ev := f.ev("turn.completed", map[string]any{"turn_id": id})
	start := end.Add(-12 * time.Second)
	ev.Turn = &state.Turn{ID: id, SessionID: "ses-1", Status: state.TurnCompleted, StartedAt: &start, CompletedAt: &end, CreatedAt: start}
	f.emit(ev)
}

// noticeTurn is a turn the daemon started by itself.
func noticeTurn(f *fixture, id, text string, meta map[string]string, seq int64) {
	start := f.clock.Now()
	st := f.ev("turn.started", map[string]any{"turn_id": id})
	st.Turn = &state.Turn{ID: id, SessionID: "ses-1", Input: text, Status: state.TurnRunning, StartedAt: &start, CreatedAt: start, Metadata: meta}
	user := f.ev("message.created", map[string]any{"item_id": id + "-u", "turn_id": id, "type": state.ItemUser})
	user.Item = item(id+"-u", id, state.ItemUser, seq, map[string]any{"text": text})
	f.emit(st, user)
}

// backgroundShell: a turn that started `make slow` in the background and
// a monitor on a ticker.
func backgroundShell(f *fixture) {
	startTurn(f, "turn-1", "Run make slow in the background and watch the ticker", 1)
	toolCall(f, "turn-1", "it-2", "c1", "Bash", map[string]any{"command": "make slow", "run_in_background": true}, 2)
	f.emit(f.ev("process.started", map[string]any{"process_id": "prc_1", "session_id": "ses-1", "command": "make slow", "call_id": "c1", "started_by": "agent", "pid": 4242}))
	toolResult(f, "turn-1", "it-3", "c1", "started process prc_1", map[string]any{"process_id": "prc_1", "backgrounded": true}, 3)
	f.emit(f.ev("monitor.started", map[string]any{"monitor_id": "mon_1", "session_id": "ses-1", "process_id": "prc_2", "description": "ticker events", "command": "bash tools/ticker.sh 40 6"}))
	f.emit(f.ev("process.started", map[string]any{"process_id": "prc_2", "session_id": "ses-1", "command": "bash tools/ticker.sh 40 6", "started_by": "monitor"}))
	f.emit(f.eph("process.output", map[string]any{"process_id": "prc_1", "offset": 0, "chunk": "building…\nstep 1 of 3\n"}))
	f.advance(14 * time.Second)
	completeTurn(f, "turn-1")
}

// subagents: a turn that started one background and one foreground child.
func subagents(f *fixture) {
	startTurn(f, "turn-1", "Use two Explore agents to inspect long.txt and list functions", 1)
	toolCall(f, "turn-1", "it-2", "c1", "Agent", map[string]any{"description": "Inspect long file boundaries", "subagent_type": "Explore", "run_in_background": true, "prompt": "count the lines in long.txt"}, 2)
	f.emit(f.ev("subagent.started", map[string]any{"child_session_id": "ses-c1", "call_id": "c1", "turn_id": "turn-1", "description": "Inspect long file boundaries", "subagent_type": "Explore", "background": true, "model": "gpt-6-luna", "depth": 1, "run": 1}))
	toolResult(f, "turn-1", "it-3", "c1", "started", map[string]any{"child_session_id": "ses-c1", "status": "running", "background": true}, 3)
	toolCall(f, "turn-1", "it-4", "c2", "Agent", map[string]any{"description": "List project functions", "subagent_type": "Explore"}, 4)
	f.emit(f.ev("subagent.started", map[string]any{"child_session_id": "ses-c2", "call_id": "c2", "turn_id": "turn-1", "description": "List project functions", "subagent_type": "Explore", "background": false, "depth": 1, "run": 1}))
	f.emit(f.eph("subagent.progress", map[string]any{"child_session_id": "ses-c2", "activity": "Searching calc.py for def", "tool": "Grep", "tokens": 1800, "last_tool_info": "Searching for 2 patterns, reading 3 files…"}))
	f.emit(f.eph("subagent.progress", map[string]any{"child_session_id": "ses-c1", "activity": "Reading long.txt", "tool": "Read"}))
	f.advance(9 * time.Second)
}

func tui5Golden(t *testing.T, name string, setup func(f *fixture)) {
	t.Helper()
	for _, sz := range goldenSizes {
		t.Run(fmt.Sprintf("%dx%d", sz[0], sz[1]), func(t *testing.T) {
			f := tui5Fixture(t)
			f.send(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
			setup(f)
			f.checkFrame()
			golden(t, fmt.Sprintf("tui5_%s_%dx%d.plain", name, sz[0], sz[1]), f.screen()+"\n")
		})
	}
}

// ---- goldens ----

func TestTUI5GoldenBackgroundShell(t *testing.T) {
	tui5Golden(t, "bg-shell", backgroundShell)
}

func TestTUI5GoldenTasksPane(t *testing.T) {
	tui5Golden(t, "tasks", func(f *fixture) {
		backgroundShell(f)
		subagents(f)
		f.typeText("/tasks")
		f.key("enter")
	})
}

func TestTUI5GoldenTaskDetail(t *testing.T) {
	tui5Golden(t, "task-detail", func(f *fixture) {
		log := "building…\nstep 1 of 3\n"
		f.route(router{"process.logs": okv(map[string]any{"process_id": "prc_1", "chunk": log, "offset": 0, "next_offset": len(log), "end": len(log)})})
		backgroundShell(f)
		f.typeText("/tasks")
		f.key("enter")
		f.key("enter")
	})
}

func TestTUI5GoldenSubagents(t *testing.T) {
	tui5Golden(t, "subagents", subagents)
}

func TestTUI5GoldenNotices(t *testing.T) {
	tui5Golden(t, "notices", func(f *fixture) {
		backgroundShell(f)
		noticeTurn(f, "turn-2", "[monitor mon_1 \"ticker events\"] 3 new stdout lines:\ntick 1 of 5\ntick 2 of 5\ntick 3 of 5\n\n(This is an automatic monitor event, not a message from the user.)",
			map[string]string{"source": "monitor", "trigger": "monitor_event", "monitor_id": "mon_1"}, 4)
		completeTurn(f, "turn-2")
		f.emit(f.ev("process.exited", map[string]any{"process_id": "prc_1", "reason": "exited", "exit_code": 0, "duration_ms": 20000}))
		noticeTurn(f, "turn-3", "[background process prc_1 \"make slow\"] exited with code 0 after 20s.\n(This is an automatic notice, not a message from the user.)",
			map[string]string{"source": "system", "trigger": "process_exit", "process_id": "prc_1"}, 5)
		completeTurn(f, "turn-3")
		f.m.s.Background().NoteUserStop("mon_1")
		f.emit(f.ev("monitor.ended", map[string]any{"monitor_id": "mon_1", "reason": "stopped", "state": "stopped"}))
		inb := f.ev("message.created", map[string]any{"item_id": "it-9", "turn_id": "turn-3", "type": state.ItemInbound})
		inb.Item = item("it-9", "turn-3", state.ItemInbound, 6, map[string]any{"message_id": "msg_1", "from_label": "Explore", "relation": "child", "text": "long.txt has 400 lines; first and last lines are numbered."})
		f.emit(inb)
	})
}

func TestTUI5GoldenHub(t *testing.T) {
	tui5Golden(t, "hub", func(f *fixture) {
		f.route(router{"session.overview": okv(map[string]any{"sessions": hubEntries()})})
		f.m.openHub(false)
		f.advance(0)
	})
}

func TestTUI5GoldenHubEmpty(t *testing.T) {
	tui5Golden(t, "hub-empty", func(f *fixture) {
		f.route(router{"session.overview": okv(map[string]any{"sessions": []any{}})})
		f.m.openHub(true)
		f.advance(0)
	})
}

func TestTUI5GoldenHubPeek(t *testing.T) {
	tui5Golden(t, "hub-peek", func(f *fixture) {
		f.route(router{"session.overview": okv(map[string]any{"sessions": hubEntries()})})
		f.link.AttachFn = func(id string, role daemonlink.Role) (state.Snapshot, error) {
			return peekSnapshot(id), nil
		}
		f.m.openHub(false)
		f.advance(0)
		f.key("home") // refactor parser, waiting for an approval
		f.key("space")
	})
}

// The dispatch input grows a row per line (Ctrl+J, Alt+Enter) and the
// list gives way.
func TestTUI5GoldenHubMultiline(t *testing.T) {
	tui5Golden(t, "hub-multiline", func(f *fixture) {
		f.route(router{"session.overview": okv(map[string]any{"sessions": hubEntries()})})
		f.m.openHub(false)
		f.advance(0)
		f.typeText("Fix the flaky parser test:")
		f.key("ctrl+j")
		f.typeText("- run it 50 times with -count")
		f.key("alt+enter")
		f.typeText("- keep the fix minimal")
	})
}

// The peek reply takes several lines inside the panel.
func TestTUI5GoldenHubPeekReply(t *testing.T) {
	tui5Golden(t, "hub-peek-reply", func(f *fixture) {
		f.route(router{"session.overview": okv(map[string]any{"sessions": hubEntries()})})
		f.link.AttachFn = func(id string, role daemonlink.Role) (state.Snapshot, error) {
			return peekSnapshot(id), nil
		}
		f.m.openHub(false)
		f.advance(0)
		f.key("end") // calc-mod, idle
		f.key("space")
		f.typeText("Now add a test for division by zero")
		f.key("ctrl+j")
		f.typeText("and run the suite.")
	})
}

// hubRemoval is the hub with two working rows and the routes Ctrl+X
// needs; gone drops sessions from the next overviews.
func hubRemoval(f *fixture) (gone func(ids ...string)) {
	all := append(hubEntries(), map[string]any{"session_id": "ses-6", "name": "lint pass", "status": "running", "turn_id": "t-6",
		"activity": "Running golangci-lint", "last_activity_at": fixedNow.Format(time.RFC3339), // updated last: first under Working
		"created_at": fixedNow.Add(-9 * time.Minute).Format(time.RFC3339)})
	serve := func(skip ...string) {
		var rows []map[string]any
		for _, e := range all {
			if !slices.Contains(skip, e["session_id"].(string)) {
				rows = append(rows, e)
			}
		}
		f.route(router{"session.overview": okv(map[string]any{"sessions": rows}),
			"session.archive": okv(map[string]any{"status": "ARCHIVED"}),
			"session.delete":  okv(map[string]any{"deleted": true})})
	}
	serve()
	f.m.openHub(false)
	f.advance(0)
	return serve
}

// HUB-23: Ctrl+X once stops the row and arms it where it is (Claude
// Code: `stopped · ctrl+x again to remove`, footer `ctrl+x to confirm`).
func TestTUI5GoldenHubArmed(t *testing.T) {
	tui5Golden(t, "hub-armed", func(f *fixture) {
		hubRemoval(f)
		f.selectRow("ses-6")
		f.key("ctrl+x")
	})
}

// HUB-23: the last row of a group is removed (Ctrl+X twice): the row
// now at its place is selected, here the next group's header, which then
// offers no `ctrl+x to remove all` (Claude Code 2.1.337).
func TestTUI5GoldenHubRemovedLastOfGroup(t *testing.T) {
	tui5Golden(t, "hub-removed-group-end", func(f *fixture) {
		gone := hubRemoval(f)
		f.key("home")
		f.key("ctrl+down")
		f.key("ctrl+down") // Completed
		f.key("up")        // the last working row
		id := f.hub().Selected()
		f.key("ctrl+x")
		f.key("ctrl+x")
		gone(id)
		f.advance(0)
	})
}

// HUB-23: the only row of a group is removed: its header leaves too and
// the first row of the next group is selected.
func TestTUI5GoldenHubRemovedOnlyRow(t *testing.T) {
	tui5Golden(t, "hub-removed-only-row", func(f *fixture) {
		gone := hubRemoval(f)
		f.selectRow("ses-2")
		f.key("ctrl+x")
		f.key("ctrl+x")
		gone("ses-2")
		f.advance(0)
	})
}

// HUB-23: the last row of the list is removed: the row above is selected.
func TestTUI5GoldenHubRemovedLastRow(t *testing.T) {
	tui5Golden(t, "hub-removed-last-row", func(f *fixture) {
		gone := hubRemoval(f)
		f.key("end")
		f.key("ctrl+x")
		f.key("ctrl+x")
		gone("ses-4")
		f.advance(0)
	})
}

// HUB-24: Ctrl+F turns the input into the name filter.
func TestTUI5GoldenHubFind(t *testing.T) {
	tui5Golden(t, "hub-find", func(f *fixture) {
		hubRemoval(f)
		f.key("ctrl+f")
		f.typeText("pa")
	})
}

// HUB-24: the `?` grid on a working row and on a group header.
func TestTUI5GoldenHubShortcuts(t *testing.T) {
	tui5Golden(t, "hub-shortcuts", func(f *fixture) {
		hubRemoval(f)
		f.selectRow("ses-6")
		f.key("?")
	})
	tui5Golden(t, "hub-shortcuts-header", func(f *fixture) {
		hubRemoval(f)
		f.key("home")
		f.key("ctrl+down")
		f.key("?")
	})
}

func TestTUI5GoldenChildView(t *testing.T) {
	tui5Golden(t, "child-view", func(f *fixture) {
		subagents(f)
		f.link.AttachFn = func(id string, role daemonlink.Role) (state.Snapshot, error) {
			return childSnapshot(id), nil
		}
		f.run(f.m.viewChild("ses-c1"), 0)
	})
}

// The agent panel focused from main: ↓ selects `main`, ↓ again the first
// agent, whose hint takes the footer row (Claude Code 2.1.337).
func TestTUI5GoldenPanelFocus(t *testing.T) {
	tui5Golden(t, "panel-focus", func(f *fixture) {
		subagents(f)
		f.key("down")
		f.key("down")
	})
}

// A background shell beside the agents: the pill counts the background
// agent too, and ↓ selects the pill first (`enter to view tasks`).
func TestTUI5GoldenPanelPill(t *testing.T) {
	tui5Golden(t, "panel-pill", func(f *fixture) {
		subagents(f)
		f.emit(f.ev("process.started", map[string]any{"process_id": "prc_9", "session_id": "ses-1", "command": "make watch", "started_by": "agent", "pid": 4243}))
		completeTurn(f, "turn-1")
		f.key("down")
	})
}

// A stopped agent keeps its row for 30 s: `stopped · <elapsed>`, and x
// clears it.
func TestTUI5GoldenPanelStopped(t *testing.T) {
	tui5Golden(t, "panel-stopped", func(f *fixture) {
		subagents(f)
		f.emit(f.ev("subagent.completed", map[string]any{"child_session_id": "ses-c1", "status": "cancelled", "duration_ms": 9000}))
		f.advance(2 * time.Second)
		f.key("down")
		f.key("down")
	})
}

// A child opened from the panel: the panel stays with `◯ main` and the
// siblings, the viewed row `❯ ●`, and the viewed-row hint.
func TestTUI5GoldenPanelChildViewed(t *testing.T) {
	tui5Golden(t, "panel-child-viewed", func(f *fixture) {
		subagents(f)
		f.route(agentsRouter())
		f.link.AttachFn = func(id string, role daemonlink.Role) (state.Snapshot, error) { return childSnapshot(id), nil }
		f.key("down")
		f.key("down")
		f.key("enter")
	})
}

// ↑ to `main` in a child's view: `↑/↓ to select · enter to view`.
func TestTUI5GoldenPanelMainSelected(t *testing.T) {
	tui5Golden(t, "panel-main-selected", func(f *fixture) {
		subagents(f)
		f.route(agentsRouter())
		f.link.AttachFn = func(id string, role daemonlink.Role) (state.Snapshot, error) { return childSnapshot(id), nil }
		f.key("down")
		f.key("down")
		f.key("enter")
		f.key("up")
	})
}

func TestTUI5GoldenChildApproval(t *testing.T) {
	tui5Golden(t, "child-approval", func(f *fixture) {
		childApproval(f)
	})
}

func TestTUI5GoldenGoal(t *testing.T) {
	tui5Golden(t, "goal", func(f *fixture) {
		// Daemon order: goal.set, the turn and its usage, the evaluator
		// verdict with its own usage, goal.achieved. Tokens = 800+150
		// (turn) + 200+20 (evaluator); the line counts output only: 170.
		f.emit(f.ev("goal.set", map[string]any{"condition": "the file notes.txt exists in the current directory"}))
		startTurn(f, "turn-1", "create notes.txt", 1)
		f.emit(f.ev("usage.recorded", map[string]any{"turn_id": "turn-1", "input_tokens": 800, "output_tokens": 150}))
		completeTurn(f, "turn-1")
		f.emit(f.ev("goal.evaluated", map[string]any{"turn_id": "turn-1", "condition": "the file notes.txt exists in the current directory", "met": true,
			"reason": "notes.txt is listed", "iteration": 0, "usage": map[string]any{"input_tokens": 200, "output_tokens": 20}}))
		f.emit(f.ev("goal.achieved", map[string]any{"turn_id": "turn-1", "condition": "the file notes.txt exists in the current directory", "turns": 1, "duration_ms": 61000}))
		f.typeText("/goal")
		f.key("enter")
	})
}

func TestTUI5GoldenPeers(t *testing.T) {
	tui5Golden(t, "peers", func(f *fixture) {
		f.route(router{"session.peers": okv(map[string]any{
			"self":     map[string]any{"session_id": "ses-1", "name": "calc-mod"},
			"children": []any{map[string]any{"session_id": "ses-c1", "name": "explore-1", "relation": "child", "status": "running", "queued_messages": 1}},
			"peers":    []any{map[string]any{"session_id": "ses-9", "name": "docs-site", "relation": "peer", "status": "ACTIVE"}},
		})})
		f.typeText("/peers")
		f.key("enter")
	})
}

// ---- fixtures for the hub and children ----

func hubEntries() []map[string]any {
	ago := func(d time.Duration) string { return fixedNow.Add(-d).Format(time.RFC3339) }
	return []map[string]any{
		{"session_id": "ses-1", "name": "calc-mod", "status": "idle", "last_activity_at": ago(2 * time.Minute), "created_at": ago(time.Hour)},
		{"session_id": "ses-2", "name": "refactor parser", "status": "needs_input", "needs_input": true, "pending_approvals": 1, "turn_id": "t-2",
			"activity": "approve Bash: go test ./parser/...", "last_activity_at": ago(41 * time.Second), "created_at": ago(20 * time.Minute)},
		{"session_id": "ses-3", "name": "docs sweep", "status": "running", "turn_id": "t-3", "activity": "Editing docs/protocol.md",
			"children": 2, "children_running": 1, "last_activity_at": ago(time.Second), "created_at": ago(5 * time.Minute)},
		{"session_id": "ses-4", "name": "flaky test hunt", "status": "failed", "activity": "provider error: rate limited",
			"last_activity_at": ago(3 * time.Hour), "updated_at": ago(3 * time.Hour), "created_at": ago(4 * time.Hour)},
		{"session_id": "ses-5", "name": "explore child", "kind": "subagent", "status": "running"},
	}
}

func peekSnapshot(id string) state.Snapshot {
	raw := map[string]any{"command": "go test ./parser/..."}
	snap := state.Snapshot{Session: state.SessionInfo{ID: id, Name: "refactor parser", Status: "ACTIVE"}, Cursor: 9}
	snap.Items = []state.Item{*item("p1", "t-2", state.ItemUser, 1, map[string]any{"text": "split the parser into lexer and parser files"}),
		*item("p2", "t-2", state.ItemAssistant, 2, map[string]any{"text": "Split done. Running the parser tests now."})}
	if id != "ses-2" { // only ses-2 waits for an approval
		snap.Turns = []state.Turn{{ID: "t-2", SessionID: id, Status: state.TurnRunning}}
		return snap
	}
	snap.Turns = []state.Turn{{ID: "t-2", SessionID: id, Status: state.TurnWaitingForApproval}}
	in, _ := jsonRaw(raw)
	snap.Approvals = []state.Approval{{ID: "ap-9", SessionID: id, TurnID: "t-2", Tool: "Bash", State: state.ApprovalPending, Input: in,
		CreatedAt: fixedNow.Add(-41 * time.Second), ExpiresAt: fixedNow.Add(9 * time.Minute), Scopes: []string{"once", "session"}}}
	return snap
}

func childSnapshot(id string) state.Snapshot {
	name := "Inspect long file boundaries" // sxhd names a child after its description
	if id == "ses-c2" {
		name = "List project functions"
	}
	return state.Snapshot{Session: state.SessionInfo{ID: id, Name: name, Status: "ACTIVE"}, Cursor: 4,
		Items: []state.Item{*item("k1", "kt", state.ItemUser, 1, map[string]any{"text": "count the lines in long.txt and report the first and last line"}),
			*item("k2", "kt", state.ItemAssistant, 2, map[string]any{"text": "400 lines. First: line number 1. Last: line number 400."})},
		Turns: []state.Turn{{ID: "kt", SessionID: id, Status: state.TurnCompleted}}}
}

func childApproval(f *fixture) {
	subagents(f)
	in, _ := jsonRaw(map[string]any{"command": "wc -l long.txt"})
	f.link.ApprovalFn = func(id string) (state.Approval, error) {
		return state.Approval{ID: id, SessionID: "ses-c2", TurnID: "kt2", Tool: "Bash", State: state.ApprovalPending, Input: in,
			ExpiresAt: fixedNow.Add(10 * time.Minute)}, nil
	}
	f.emit(f.ev("subagent.attention", map[string]any{"child_session_id": "ses-c2", "kind": "approval", "state": "requested", "approval_id": "ap-c", "tool": "Bash", "summary": "wc -l long.txt"}))
}

// treeOf answers session.tree like sxh-daemon: rooted at the session asked
// for (root's own tree for ses-1, a leaf for any other session).
func treeOf(root map[string]any) func(map[string]any) (any, error) {
	return func(p map[string]any) (any, error) {
		if id, _ := p["session_id"].(string); id != "" && id != root["session_id"] {
			return map[string]any{"root": map[string]any{"session_id": id, "kind": "subagent"}}, nil
		}
		return map[string]any{"root": root}, nil
	}
}

func agentsRouter() router {
	return router{
		"session.tree": treeOf(map[string]any{"session_id": "ses-1", "children": []any{
			map[string]any{"session_id": "ses-c1", "kind": "subagent", "status": "running", "subagent_type": "Explore", "description": "Inspect long file boundaries", "created_at": fixedNow.Add(-9 * time.Second), "background": true},
			map[string]any{"session_id": "ses-c2", "kind": "subagent", "status": "running", "subagent_type": "Explore", "description": "List project functions", "pending_approvals": 1, "usage": map[string]any{"input_tokens": 1500, "output_tokens": 300}},
		}}),
		"agent.definitions.list": okv(map[string]any{"definitions": []any{
			map[string]any{"name": "Explore", "description": "Read-only search agent for broad sweeps", "source": "builtin"},
			map[string]any{"name": "reviewer", "description": "Reviews diffs for bugs", "source": "project", "model": "gpt-6-luna"},
		}, "diagnostics": []any{map[string]any{"path": ".sxh/agents/bad.md", "message": "missing description"}}}),
	}
}

// ---- behaviour ----

func TestTUI5FooterPillsAndFocus(t *testing.T) {
	f := tui5Fixture(t)
	f.route(router{"process.stop": okv(map[string]any{"id": "prc_1", "status": "killed"})})
	backgroundShell(f)
	// Claude Code names shells and monitors: `1 shell, 1 monitor`.
	// The background call folds (Claude Code 2.1.341: `Ran 1 shell command`).
	f.has("1 shell, 1 monitor", "↓ to manage", "Ran 1 shell command")
	f.key("down")
	if fc := f.m.focus(); fc == nil || fc.Pill != hub.PillTasks {
		t.Fatalf("focus = %+v", fc)
	}
	f.has("enter to view tasks")
	// ↑ from the pill returns to the composer.
	f.key("up")
	if f.m.focus() != nil {
		t.Fatal("up from the pill kept the focus")
	}
	f.has("↓ to manage")
	// With nothing under the pill, ↓ on it opens the tasks pane.
	f.key("down")
	f.key("down")
	if _, ok := f.m.dlg.Get(dialogs.TasksID).(*dialogs.Tasks); !ok || f.m.focus() != nil {
		t.Fatal("down on a lone pill did not open /tasks")
	}
	f.key("esc")
	f.key("down")
	f.key("enter")
	if _, ok := f.m.dlg.Get(dialogs.TasksID).(*dialogs.Tasks); !ok {
		t.Fatal("enter on the tasks pill did not open /tasks")
	}
	f.has("Background", "2 background tasks", "make slow", "ticker events", "Earlier in this session (0)")
	f.key("x")
	if p := f.lastCall("process.stop"); p["process_id"] != "prc_1" {
		t.Fatalf("process.stop %+v", p)
	}
	f.key("esc")
	f.lacks("Earlier in this session")
	// Focus, then typing returns to the composer.
	f.key("down")
	f.typeText("h")
	if f.m.focus() != nil || f.m.comp.Value() != "h" {
		t.Fatalf("typing did not return to the composer: %q", f.m.comp.Value())
	}
}

func TestTUI5TasksDetailLogsAndMonitorStop(t *testing.T) {
	f := tui5Fixture(t)
	f.route(router{
		"process.logs": func(p map[string]any) (any, error) {
			if p["tail_lines"] != nil {
				return map[string]any{"chunk": "line 900\nline 901\n", "offset": 9000, "next_offset": 9018, "end": 9018}, nil
			}
			return map[string]any{"chunk": "line 899\n", "offset": 8991, "next_offset": 9000, "end": 9018}, nil
		},
		"monitor.stop": okv(map[string]any{"id": "mon_1", "state": "stopped"}),
	})
	backgroundShell(f)
	f.typeText("/tasks")
	f.key("enter")
	f.key("enter")
	f.has("make slow", "shell", "Status:", "running", "Command:", "line 901", "Showing")
	if p := f.lastCall("process.logs"); p["process_id"] != "prc_1" || p["tail_lines"] != 200 {
		t.Fatalf("logs %+v", p)
	}
	// Scrolling past the page asks for the bytes before it.
	for i := 0; i < 3; i++ {
		f.key("pgup")
	}
	if p := f.lastCall("process.logs"); p["offset"] == nil {
		t.Fatalf("no paging request: %+v", p)
	}
	f.key("left")
	f.key("down")
	f.key("x")
	if p := f.lastCall("monitor.stop"); p["monitor_id"] != "mon_1" {
		t.Fatalf("monitor.stop %+v", p)
	}
	if !f.m.s.Background().UserStopped("mon_1") {
		t.Fatal("user stop not noted")
	}
}

func TestTUI5TasksLogsGateClosed(t *testing.T) {
	f := tui5Fixture(t, "processes", "monitors")
	backgroundShell(f)
	f.typeText("/tasks")
	f.key("enter")
	f.key("enter")
	f.has("output needs daemon process logs")
	if len(f.link.CallsTo("process.logs")) != 0 {
		t.Fatal("process.logs called with the gate closed")
	}
}

func TestTUI5CommandsClosedGates(t *testing.T) {
	f := tui5Fixture(t, "none")
	// The slash menu leaves the commands out (Claude Code does not list
	// the commands it turned off); a typed command line says why it
	// cannot run and calls nothing.
	for _, c := range []string{"/tasks", "/goal", "/peers", "/msg", "/stop-agents", "/subtask"} {
		f.typeText(c)
		f.lacks("needs")
		f.m.comp.SetValue("")
		f.typeText(c + " x y")
		f.key("enter")
		f.has(c[1:], "needs")
		f.m.comp.SetValue("")
	}
	if len(f.link.Calls()) > 0 {
		for _, c := range f.link.Calls() {
			if strings.Contains(c.Method, ".") && c.Method != "session.attach" {
				t.Fatalf("RPC %s with every gate closed", c.Method)
			}
		}
	}
}

func TestTUI5SeedOnAttach(t *testing.T) {
	f := tui5Fixture(t)
	f.route(router{
		"process.list":     okv(map[string]any{"processes": []any{map[string]any{"id": "prc_7", "command": "npm run dev", "status": "running", "started_at": fixedNow}}}),
		"monitor.list":     okv(map[string]any{"monitors": []any{}}),
		"schedule.list":    okv(map[string]any{"schedules": []any{}}),
		"session.goal.get": okv(map[string]any{"goal": nil}),
		"session.tree":     okv(map[string]any{"root": map[string]any{"session_id": "ses-1"}}),
	})
	f.run(f.m.Init(), 0)
	f.has("1 shell")
	for _, m := range []string{"process.list", "monitor.list", "schedule.list", "session.goal.get", "session.tree"} {
		if p := f.lastCall(m); p["session_id"] != "ses-1" {
			t.Fatalf("%s %+v", m, p)
		}
	}
}

func TestTUI5CtrlBPromotesShell(t *testing.T) {
	f := tui5Fixture(t)
	f.route(router{"tool.background": okv(map[string]any{"id": "prc_3", "status": "running", "promoted": true})})
	runningShell(f)
	f.key("ctrl+b")
	if p := f.lastCall("tool.background"); p["call_id"] != "c9" || p["session_id"] != "ses-1" {
		t.Fatalf("tool.background %+v", p)
	}
	// In tmux the prefix needs a second press.
	g := tui5Fixture(t)
	g.route(router{"tool.background": okv(map[string]any{"id": "prc_3"})})
	g.m.o.Term.InTmux = true
	runningShell(g)
	g.key("ctrl+b")
	if len(g.link.CallsTo("tool.background")) != 0 {
		t.Fatal("one ctrl+b in tmux promoted")
	}
	g.has("ctrl+b again")
	g.key("ctrl+b")
	if len(g.link.CallsTo("tool.background")) != 1 {
		t.Fatal("second ctrl+b did not promote")
	}
	// Gate closed.
	h := tui5Fixture(t, "processes")
	runningShell(h)
	h.key("ctrl+b")
	h.has("Backgrounding needs daemon support (tool_background)")
}

func runningShell(f *fixture) {
	startTurn(f, "turn-1", "run the slow build", 1)
	toolCall(f, "turn-1", "it-2", "c9", "Bash", map[string]any{"command": "make slow"}, 2)
	f.emit(f.ev("tool.execution.started", map[string]any{"call_id": "c9", "tool": "Bash", "turn_id": "turn-1"}))
}

func TestTUI5StopAllAgents(t *testing.T) {
	f := tui5Fixture(t)
	f.route(router{"agent.cancel": okv(map[string]any{"cancelled": true}), "session.tree": okv(map[string]any{"root": map[string]any{"session_id": "ses-1"}})})
	subagents(f)
	f.key("ctrl+x")
	f.key("ctrl+k")
	if len(f.link.CallsTo("agent.cancel")) != 0 {
		t.Fatal("one ctrl+x ctrl+k stopped agents")
	}
	f.has("Press ctrl+x ctrl+k again to stop background agents")
	// KEY-07: Claude Code's window is 3 s; the turn keeps running.
	f.advance(2900 * time.Millisecond)
	f.key("ctrl+x")
	f.key("ctrl+k")
	if n := len(f.link.CallsTo("agent.cancel")); n != 2 {
		t.Fatalf("agent.cancel calls = %d", n)
	}
	if n := len(f.link.CallsTo("turn.cancel")); n != 0 {
		t.Fatalf("stopping the agents interrupted the turn (%d)", n)
	}
	// After the window a press only arms again.
	h := tui5Fixture(t)
	h.route(router{"agent.cancel": okv(map[string]any{"cancelled": true}), "session.tree": okv(map[string]any{"root": map[string]any{"session_id": "ses-1"}})})
	subagents(h)
	h.key("ctrl+x")
	h.key("ctrl+k")
	h.advance(3100 * time.Millisecond)
	h.key("ctrl+x")
	h.key("ctrl+k")
	if n := len(h.link.CallsTo("agent.cancel")); n != 0 {
		t.Fatalf("a press after 3 s stopped agents (%d)", n)
	}
	g := tui5Fixture(t)
	g.route(router{"agent.cancel": okv(map[string]any{"cancelled": true}), "session.tree": okv(map[string]any{"root": map[string]any{"session_id": "ses-1"}})})
	subagents(g)
	g.typeText("/stop-agents")
	g.key("enter")
	if n := len(g.link.CallsTo("agent.cancel")); n != 2 {
		t.Fatalf("/stop-agents cancel calls = %d", n)
	}
}

func TestTUI5AgentPanelSelectAndStop(t *testing.T) {
	f := tui5Fixture(t)
	f.route(router{"agent.cancel": okv(map[string]any{"cancelled": true}), "session.tree": okv(map[string]any{"root": map[string]any{"session_id": "ses-1"}})})
	f.send(tea.WindowSizeMsg{Width: 100, Height: 30})
	subagents(f)
	// Running subagents raise no `← N agents` (Claude Code counts other
	// sessions there): the panel lists them and `↓ to manage` leads in.
	f.has("↓ to manage", "● main", "Explore", "Explore  Inspect long file boundaries", "Explore  List project functions")
	f.lacks("← 2 agents")
	// ↓ from the composer selects `main` (Claude Code 2.1.337), and the
	// hint takes the footer row.
	f.key("down")
	if fc := f.m.focus(); fc == nil || fc.Pill != hub.PillAgents || fc.Row != 0 {
		t.Fatalf("focus = %+v", fc)
	}
	f.has("  "+hub.HintMainShown+"\n", "❯ ● main")
	f.lacks("esc to interrupt")
	f.lacks("· ↓ to manage")
	f.key("down")
	f.has(hub.HintChild+" · "+hub.HintStopAll, "❯ ◯ Explore")
	f.key("down")
	f.key("down") // the last row: ↓ stays
	if fc := f.m.focus(); fc == nil || fc.Row != 2 {
		t.Fatalf("focus = %+v", fc)
	}
	f.key("x")
	if p := f.lastCall("agent.cancel"); p["session_id"] != "ses-c2" {
		t.Fatalf("agent.cancel %+v", p)
	}
	// ↑ ↑ reaches main: the hint for the row already shown.
	f.key("up")
	f.key("up")
	if fc := f.m.focus(); fc == nil || fc.Row != 0 {
		t.Fatalf("focus = %+v", fc)
	}
	f.has(hub.HintMainShown)
	f.lacks(hub.HintChild)
	f.key("esc")
	if f.m.focus() != nil {
		t.Fatal("esc did not leave the footer")
	}
	f.has("esc to interrupt", "↓ to manage")
	// ↑ from main leaves the panel too.
	f.key("down")
	f.key("up")
	if f.m.focus() != nil {
		t.Fatal("up from main did not return to the composer")
	}
	// A stopped agent keeps its row: `stopped · <elapsed>`, `x to clear`
	// clears it and the selection moves up.
	f.emit(f.ev("subagent.completed", map[string]any{"child_session_id": "ses-c2", "status": "cancelled", "duration_ms": 9000}))
	f.key("down")
	f.key("down")
	f.key("down")
	f.has("stopped · 9s", hub.HintChildDone)
	f.lacks(hub.HintStopAll)
	f.key("x")
	if fc := f.m.focus(); fc == nil || fc.Row != 1 {
		t.Fatalf("focus after clearing = %+v", fc)
	}
	f.lacks("stopped · 9s")
	f.has("Explore  Inspect long file boundaries")
}

// TestTUI5PanelPillWalk: with a background shell the pill counts the
// background agents (`N background tasks`), ↓ walks the pill, `main`,
// the agents, and ↑ walks back through the pill to the composer (Claude
// Code captures run3-01 … run3-06).
func TestTUI5PanelPillWalk(t *testing.T) {
	f := tui5Fixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	subagents(f)
	f.emit(f.ev("process.started", map[string]any{"process_id": "prc_9", "session_id": "ses-1", "command": "make watch", "started_by": "agent", "pid": 4243}))
	// One shell and one background agent (the other runs in the
	// foreground): 2 background tasks.
	f.has("2 background tasks · esc to interrupt · ↓ to manage")
	f.lacks("(shift+tab to cycle)")
	want := []struct {
		key, pill string
		row       int
		has       string
	}{
		{"down", hub.PillTasks, 0, "enter to view tasks"},
		{"down", hub.PillAgents, 0, hub.HintMainShown},
		{"down", hub.PillAgents, 1, hub.HintChild},
		{"up", hub.PillAgents, 0, hub.HintMainShown},
		{"up", hub.PillTasks, 0, "enter to view tasks"},
	}
	for i, w := range want {
		f.key(w.key)
		if fc := f.m.focus(); fc == nil || fc.Pill != w.pill || fc.Row != w.row {
			t.Fatalf("step %d (%s): focus = %+v", i, w.key, fc)
		}
		f.has(w.has)
	}
	f.key("up")
	if f.m.focus() != nil {
		t.Fatal("up from the pill kept the focus")
	}
}

// TestTUI5SubagentsHint: a background agent that completes leaves the
// panel at once and the footer reads `/tasks to see subagents` for 30 s
// (Claude Code captures run3-07-one-finish-1 and -4).
func TestTUI5SubagentsHint(t *testing.T) {
	f := tui5Fixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	subagents(f)
	f.lacks("/tasks to see subagents")
	f.emit(f.ev("subagent.completed", map[string]any{"child_session_id": "ses-c1", "status": "completed", "duration_ms": 9000}))
	f.has("/tasks to see subagents · esc to interrupt · ↓ to manage", "Explore  List project functions")
	f.lacks("Explore  Inspect long file boundaries")
	f.advance(29 * time.Second)
	f.has("/tasks to see subagents")
	f.advance(2 * time.Second)
	f.lacks("/tasks to see subagents")
}

// TestTUI5PanelStaysInChildView: Enter on an agent row views it and the
// focus stays in the panel, which keeps `main` and every sibling with the
// viewed row marked; Enter on main returns; ↑ from main and Esc give the
// focus back to the composer (AGENT-07, AGENT-08, cc live 2026-12-03).
func TestTUI5PanelStaysInChildView(t *testing.T) {
	f := tui5Fixture(t)
	f.route(agentsRouter())
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	subagents(f)
	f.link.AttachFn = func(id string, role daemonlink.Role) (state.Snapshot, error) {
		if id == "ses-1" {
			return f.link.Snap, nil
		}
		return childSnapshot(id), nil
	}
	f.key("down") // main
	f.key("down") // the first agent
	f.key("enter")
	if f.m.s.ID() != "ses-c1" || childView(f.m) == nil {
		t.Fatalf("enter did not view the child: %s", f.m.s.ID())
	}
	fc := f.m.focus()
	if fc == nil || fc.Pill != hub.PillAgents || fc.Row != 1 {
		t.Fatalf("focus after enter = %+v", fc)
	}
	f.has("400 lines", "◯ main", "Explore  List project functions", hub.HintViewed)
	if !strings.Contains(f.screen(), "❯ ● Explore") {
		t.Fatalf("the viewed, selected row is not `❯ ●`:\n%s", f.screen())
	}
	// ↓ Enter views the sibling; the panel and the focus stay.
	f.key("down")
	f.has(hub.HintChild)
	f.key("enter")
	if f.m.s.ID() != "ses-c2" {
		t.Fatalf("enter on the sibling viewed %s", f.m.s.ID())
	}
	if fc := f.m.focus(); fc == nil || fc.Row != 2 {
		t.Fatalf("focus after the second enter = %+v", fc)
	}
	f.has("◯ main", "Explore  Inspect long file boundaries")
	// ↑ ↑ to main: `↑/↓ to select · enter to view`; Enter returns.
	f.key("up")
	f.key("up")
	f.has(hub.HintMain)
	f.key("enter")
	if f.m.s.ID() != "ses-1" || childView(f.m) != nil {
		t.Fatalf("enter on main did not return: %s", f.m.s.ID())
	}
	if fc := f.m.focus(); fc == nil || fc.Row != 0 {
		t.Fatalf("focus after returning = %+v", fc)
	}
	f.has("● main", hub.HintMainShown)
	f.key("up")
	if f.m.focus() != nil {
		t.Fatal("up from main kept the focus")
	}
	// Esc in the panel gives the focus back without changing the view.
	f.key("down") // main
	f.key("down") // ses-c1
	f.key("enter")
	f.key("esc")
	if f.m.focus() != nil || f.m.s.ID() != "ses-c1" {
		t.Fatalf("esc in the panel: focus %+v, viewing %s", f.m.focus(), f.m.s.ID())
	}
	f.has("◯ main") // the panel stays while the child is viewed
	// x on a sibling from a child's view stops it as controller on the
	// root (agents.md §3), attached for the call.
	f.key("down") // main
	f.key("down") // ses-c1, viewed
	f.key("down") // ses-c2
	f.key("x")
	if p := f.lastCall("agent.cancel"); p == nil || p["session_id"] != "ses-c2" {
		t.Fatalf("agent.cancel %+v", p)
	}
}

// TestTUI5SwitchLeavesChildView: opening another session (the hub,
// /resume) from a child's view leaves the child view: no stale header,
// and the panel lists the shown session's agents.
func TestTUI5SwitchLeavesChildView(t *testing.T) {
	f := tui5Fixture(t)
	f.route(agentsRouter())
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	subagents(f)
	f.link.AttachFn = func(id string, role daemonlink.Role) (state.Snapshot, error) {
		snap := childSnapshot(id)
		if id == "ses-other" {
			snap.Session.Name = "other-session"
		}
		return snap, nil
	}
	f.run(f.m.viewChild("ses-c1"), 0)
	if childView(f.m) == nil {
		t.Fatal("not in the child view")
	}
	f.run(f.m.attachFromHub("ses-other"), 0)
	if f.m.s.ID() != "ses-other" || childView(f.m) != nil {
		t.Fatalf("viewing %s, child view %+v", f.m.s.ID(), childView(f.m))
	}
	f.lacks("Message @Explore")
	f.lacks("◯ main")
}

// TestTUI5PanelKeepsViewedFinishedChild: a viewed child that finishes
// stays in the panel with its timer frozen; others leave at once.
func TestTUI5PanelKeepsViewedFinishedChild(t *testing.T) {
	f := tui5Fixture(t)
	tree := func(c1 string) router {
		return router{"session.tree": treeOf(map[string]any{"session_id": "ses-1", "children": []any{
			map[string]any{"session_id": "ses-c1", "kind": "subagent", "status": c1, "subagent_type": "Explore", "description": "Inspect long file boundaries",
				"created_at": fixedNow.Add(-9 * time.Second), "updated_at": fixedNow.Add(-1 * time.Second), "background": true},
			map[string]any{"session_id": "ses-c2", "kind": "subagent", "status": "completed", "subagent_type": "Explore", "description": "List project functions",
				"updated_at": fixedNow.Add(-1 * time.Second)},
		}})}
	}
	f.route(tree("running"))
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	subagents(f)
	f.link.AttachFn = func(id string, role daemonlink.Role) (state.Snapshot, error) { return childSnapshot(id), nil }
	f.run(f.m.viewChild("ses-c1"), 0)
	f.route(tree("completed"))
	f.advance(2 * time.Second) // the root tree poll
	f.has("400 lines")
	f.lacks("List project functions")
	if !strings.Contains(f.screen(), "● Explore") {
		t.Fatalf("the viewed finished child left the panel:\n%s", f.screen())
	}
	frozen := f.screen()
	f.advance(5 * time.Second)
	if strings.Count(f.screen(), "8s") != strings.Count(frozen, "8s") {
		t.Fatalf("the finished child's timer moved:\n%s\n---\n%s", frozen, f.screen())
	}
}

// TestTUI5EscStopsRunningChild: in a child's view Esc interrupts the
// child's running turn; the footer reads `esc to stop` (Claude Code), not
// `esc to interrupt`, and no line says "Viewing".
func TestTUI5EscStopsRunningChild(t *testing.T) {
	f := tui5Fixture(t)
	f.route(router{"session.tree": okv(map[string]any{"root": map[string]any{"session_id": "ses-1"}})})
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	subagents(f)
	f.link.AttachFn = func(id string, role daemonlink.Role) (state.Snapshot, error) {
		snap := childSnapshot(id)
		snap.Turns = []state.Turn{{ID: "kt", SessionID: id, Status: state.TurnRunning}}
		return snap, nil
	}
	f.run(f.m.viewChild("ses-c1"), 0)
	f.has("esc to stop")
	f.lacks("esc to interrupt")
	f.lacks("Viewing")
	f.key("esc")
	if f.m.s.ID() != "ses-c1" {
		t.Fatalf("esc left a running child: %s", f.m.s.ID())
	}
	if c := f.link.CallsTo("turn.cancel"); len(c) != 1 || c[0].Args[0] != "ses-c1" {
		t.Fatalf("esc did not interrupt the running child: %+v", c)
	}
}

// TestTUI5ChildViewInputAndReturn: typing in a child's view is user
// input to the child (turn.submit on the child session, AGENT-08,
// MSG-17). As in Claude Code there is no "Viewing" line and Esc never
// leaves the view (on an idle child it does nothing); /back returns to
// the parent with its draft.
func TestTUI5ChildViewInputAndReturn(t *testing.T) {
	f := tui5Fixture(t)
	f.route(router{"session.tree": okv(map[string]any{"root": map[string]any{"session_id": "ses-1"}})})
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	subagents(f)
	f.typeText("draft for main")
	f.link.Snap.Cursor = 1000 // the daemon is ahead of the parked mirror
	f.link.AttachFn = func(id string, role daemonlink.Role) (state.Snapshot, error) { return childSnapshot(id), nil }
	f.run(f.m.viewChild("ses-c1"), 0)
	if f.m.s.ID() != "ses-c1" || childView(f.m) == nil {
		t.Fatalf("not viewing the child: %s", f.m.s.ID())
	}
	f.has("400 lines", "Message @Explore")
	for _, gone := range []string{"Viewing", "subagent of", "esc to return", "esc to stop"} {
		f.lacks(gone)
	}
	f.typeText("also report the line count of short.txt")
	f.key("enter")
	sub := f.link.CallsTo("turn.submit")
	if len(sub) != 1 || sub[0].Args[0] != "ses-c1" || sub[0].Args[1] != "also report the line count of short.txt" {
		t.Fatalf("turn.submit %+v", sub)
	}
	if len(f.link.CallsTo("session.send_message")) != 0 {
		t.Fatal("user input to a child became an agent message")
	}
	f.typeText("half")
	f.key("esc")
	if f.m.s.ID() != "ses-c1" {
		t.Fatal("esc with text in the composer left the child's view")
	}
	// Esc on a child that does not run returns to main (Claude Code
	// 2.1.337 RKe, live 2.1.346 esc-ctrlc-table f2), with its draft.
	f.m.comp.SetValue("")
	f.key("esc")
	if f.m.s.ID() != "ses-1" || childView(f.m) != nil {
		t.Fatalf("esc on an idle child did not return to main: %s", f.m.s.ID())
	}
	if f.m.comp.Value() != "draft for main" {
		t.Fatalf("parent draft lost on esc: %q", f.m.comp.Value())
	}
	f.run(f.m.viewChild("ses-c1"), 0)
	if f.m.s.ID() != "ses-c1" || childView(f.m) == nil {
		t.Fatalf("not viewing the child again: %s", f.m.s.ID())
	}
	// /back (not advertised) returns with the parent's draft.
	f.typeText("/back")
	f.key("enter")
	if f.m.s.ID() != "ses-1" || childView(f.m) != nil {
		t.Fatalf("/back did not return: %s\n%s", f.m.s.ID(), f.screen())
	}
	if f.m.comp.Value() != "draft for main" {
		t.Fatalf("parent draft lost: %q", f.m.comp.Value())
	}
	f.has("Inspect long file boundaries")
	f.run(f.m.viewChild("ses-c1"), 0)
	if v := f.m.comp.Value(); v != "" {
		t.Fatalf("the parent's draft followed into the child: %q", v)
	}
}

func TestTUI5MessageRefused(t *testing.T) {
	f := tui5Fixture(t)
	f.route(router{
		"session.peers": okv(map[string]any{"peers": []any{map[string]any{"session_id": "ses-9", "name": "docs-site"}}}),
		"session.send_message": func(map[string]any) (any, error) {
			return nil, &daemonlink.RPCError{Method: "session.send_message", Code: -32002, Message: "refused", Data: map[string]any{"reason": "queue_full"}}
		},
	})
	f.typeText("/msg docs-site please rebuild")
	f.key("enter")
	if p := f.lastCall("session.send_message"); p["to_session_id"] != "ses-9" {
		t.Fatalf("SendMessage %+v", p)
	}
	f.has("message refused: its message queue is full")
}

// TestTUI5ChildApprovalUsesTUI3Pane: a child's approval surfaces in the
// parent through TUI-3's path (subagent.attention, permission pane
// attributed to the agent, decided after attaching to the child).
func TestTUI5ChildApprovalUsesTUI3Pane(t *testing.T) {
	f := tui5Fixture(t)
	f.route(router{"permission.deny": okv(map[string]any{"id": "ap-c", "state": "DENIED"})})
	childApproval(f)
	f.has("from the Explore agent", "wc -l long.txt", "Waiting for approval: wc -l long.txt")
	f.key("2") // No
	p := f.lastCall("permission.deny")
	if p["approval_id"] != "ap-c" {
		t.Fatalf("deny %+v", p)
	}
	if a := f.link.CallsTo("session.attach"); len(a) == 0 || a[len(a)-1].Args[0] != "ses-c2" {
		t.Fatalf("not attached to the child: %+v", a)
	}
	if len(f.link.CallsTo("turn.cancel")) != 0 {
		t.Fatal("the parent's turn was cancelled")
	}
}

func TestTUI5GoalCommands(t *testing.T) {
	f := tui5Fixture(t)
	f.route(router{
		"session.goal.set":   okv(map[string]any{"condition": "tests pass"}),
		"session.goal.clear": okv(map[string]any{"cleared": true}),
	})
	f.typeText("/goal tests pass")
	f.key("enter")
	if p := f.lastCall("session.goal.set"); p["condition"] != "tests pass" {
		t.Fatalf("goal.set %+v", p)
	}
	f.typeText("/goal clear")
	f.key("enter")
	f.lastCall("session.goal.clear")
	f.typeText("/goal")
	f.key("enter")
	f.has("Goal", "No goal set")
}

func jsonRaw(v any) ([]byte, error) {
	return mustMarshal(v), nil
}

func mustMarshal(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

// TestTUI5DaemonRestart: after a restart sxh-daemon marks running processes
// lost, ends monitors with reason lost, dequeues automatic turns and
// hands the agent held notices with the next user turn (BE-E1).
func TestTUI5DaemonRestart(t *testing.T) {
	f := tui5Fixture(t)
	backgroundShell(f)
	f.emit(f.ev("process.exited", map[string]any{"process_id": "prc_1", "reason": "lost", "detail": "daemon restart"}),
		f.ev("monitor.ended", map[string]any{"monitor_id": "mon_1", "reason": "lost", "state": "failed"}),
		f.ev("process.exited", map[string]any{"process_id": "prc_2", "reason": "lost"}))
	// The call folds like any shell call (Claude Code 2.1.341, CMD-112);
	// the tasks dialog tells how the process ended.
	f.has("Ran 1 shell command")
	f.lacks("background task")
	f.lacks("still running")
	// A queued monitor turn the restart dequeued shows nothing.
	q := f.ev("turn.cancelled", map[string]any{"turn_id": "turn-q", "error": "dequeued"})
	q.Turn = &state.Turn{ID: "turn-q", SessionID: "ses-1", Status: state.TurnCancelled, Input: "[monitor mon_1 \"ticker events\"] 2 new stdout lines",
		Metadata: map[string]string{"source": "monitor", "trigger": "monitor_event"}}
	f.emit(q)
	f.lacks("[monitor mon_1")
	// The next user turn carries the held notices as one context item.
	startTurn(f, "turn-2", "what happened?", 10)
	held := "[sxh notices held since your last turn]\n[background process prc_1 \"make slow\"] was lost when sxh-daemon restarted.\n\n[monitor mon_1 \"ticker events\"] ended: sxh-daemon restarted."
	ctx := f.ev("message.created", map[string]any{"item_id": "it-h", "turn_id": "turn-2", "type": hub.ItemContext})
	ctx.Item = item("it-h", "turn-2", hub.ItemContext, 11, map[string]any{"text": held, "source": "turn_start_hook"})
	f.emit(ctx)
	f.has("sxh told the agent about 2 events since the last turn (ctrl+o to expand)")
	f.lacks("[sxh notices held")
	f.typeText("/tasks")
	f.key("enter")
	f.has("No tasks currently running", "Earlier in this session (2)")
	f.key("enter")
	f.has("interrupted")
}

func TestTUI5ShutdownStops(t *testing.T) {
	f := tui5Fixture(t)
	backgroundShell(f)
	f.emit(f.ev("process.exited", map[string]any{"process_id": "prc_1", "reason": "killed", "detail": "daemon_shutdown", "signal": "SIGTERM"}),
		f.ev("monitor.ended", map[string]any{"monitor_id": "mon_1", "reason": "daemon_shutdown", "state": "failed"}))
	f.has("Ran 1 shell command")
	f.lacks("still running")
	f.typeText("/tasks")
	f.key("enter")
	f.has("Earlier in this session (2)")
	f.key("enter")
	f.has("stopped · sxh-daemon shut down")
}

// Ctrl+B with no foreground shell but a foreground subagent moves the
// agent to the background (BG-06, AGENT-02: agent.background).
func TestTUI5CtrlBBackgroundsForegroundAgent(t *testing.T) {
	f := tui5Fixture(t, append(append([]string(nil), tui5Features...), "agent_background")...)
	f.route(router{"agent.background": okv(map[string]any{"session_id": "ses-c2", "moved": true, "background": true, "status": "running"})})
	subagents(f)
	f.key("ctrl+b")
	if p := f.lastCall("agent.background"); p["session_id"] != "ses-c2" {
		t.Fatalf("agent.background %+v", p)
	}
	f.has("Agent moved to the background")
	f.emit(f.ev("subagent.backgrounded", map[string]any{"child_session_id": "ses-c2", "call_id": "c2"}))
	if a := f.m.s.Agents().Get("ses-c2"); a == nil || !a.Background {
		t.Fatalf("child not marked background: %+v", a)
	}
	// Gate closed: the key names the missing capability.
	g := tui5Fixture(t)
	subagents(g)
	g.key("ctrl+b")
	g.has("needs daemon support (agent_background)")
}

// AGENT-07 `f` in the tasks dialog: a running background child is opened
// and brought to the foreground (agent.foreground); a foreground child is
// only opened.
func TestTUI5TasksFForegroundsBackgroundAgent(t *testing.T) {
	f := tui5Fixture(t, append(append([]string(nil), tui5Features...), "agent_foreground")...)
	f.route(router{
		"agent.foreground": okv(map[string]any{"session_id": "ses-c1", "moved": true, "background": false, "status": "running"}),
		"session.tree":     okv(map[string]any{"root": map[string]any{"session_id": "ses-1"}}),
	})
	subagents(f)
	f.typeText("/tasks")
	f.key("enter")
	selected := func() string {
		for _, l := range strings.Split(f.screen(), "\n") {
			if strings.Contains(l, "❯") && !strings.Contains(l, "Use two Explore") {
				return l
			}
		}
		return ""
	}
	for i := 0; i < 4 && !strings.Contains(selected(), "Inspect long"); i++ {
		f.key("down")
	}
	if !strings.Contains(selected(), "Inspect long") {
		t.Fatalf("background child not selectable:\n%s", f.screen())
	}
	f.key("f")
	if p := f.lastCall("agent.foreground"); p["session_id"] != "ses-c1" {
		t.Fatalf("agent.foreground %+v", p)
	}
}

// The background-tasks pill shows while a turn runs, right after the
// mode and before the hints, with `↓ to manage` last (Claude Code
// 2.1.336: `⏵⏵ auto mode on · 33 background tasks · esc to interrupt ·
// ↓ to manage`). Narrow rows keep the pill and cut the hints with "…"
// from the end of the row, as Claude Code does (COMP-40; the pill used
// to be the first segment dropped, so `⏵⏵ bypass permissions on ·
// esc to interrupt` showed with a shell running). BG-02.
func TestTUI5FooterShellsPillMidTurn(t *testing.T) {
	cases := []struct {
		w    int
		want string
	}{
		{120, "  ⏵⏵ auto mode on · 1 shell · esc to interrupt · ↓ to manage"},
		{100, "  ⏵⏵ auto mode on · 1 shell · esc to interrupt · ↓ to manage"},
		{80, "  ⏵⏵ auto mode on · 1 shell · esc to interrupt · ↓ to manage"},
		{60, "  ⏵⏵ auto mode on · 1 shell · esc to interrupt · ↓ to man…"},
		{50, "  ⏵⏵ auto mode on · 1 shell · esc to interrupt …"},
		{40, "  ⏵⏵ auto mode on · 1 shell · esc to …"},
	}
	for _, c := range cases {
		t.Run(fmt.Sprint(c.w), func(t *testing.T) {
			f := tui5Fixture(t)
			f.send(tea.WindowSizeMsg{Width: c.w, Height: 24})
			f.emit(f.ev("session.config_changed", map[string]any{"changed": map[string]any{"permission_mode": "auto"}, "by": "cli"}))
			startTurn(f, "turn-1", "Run make slow in the background", 1)
			toolCall(f, "turn-1", "it-2", "c1", "Bash", map[string]any{"command": "make slow", "run_in_background": true}, 2)
			f.emit(f.ev("process.started", map[string]any{"process_id": "prc_1", "session_id": "ses-1", "command": "make slow", "call_id": "c1", "started_by": "agent", "pid": 4242}))
			toolResult(f, "turn-1", "it-3", "c1", "started process prc_1", map[string]any{"process_id": "prc_1", "backgrounded": true}, 3)
			f.advance(3 * time.Second)
			if got := strings.TrimRight(lastLine(f.screen()), " "); got != c.want {
				t.Fatalf("footer at %d:\n got %q\nwant %q", c.w, got, c.want)
			}
			if c.w != 80 {
				return
			}
			// Down focuses the pill; its hint becomes `enter to view tasks`.
			f.key("down")
			if got := strings.TrimRight(lastLine(f.screen()), " "); got != "  ⏵⏵ auto mode on · 1 shell · esc to interrupt · enter to view tasks" {
				t.Fatalf("focused footer %q", got)
			}
			// Idle: no `? for shortcuts` beside the pill.
			f.key("esc")
			completeTurn(f, "turn-1")
			if got := strings.TrimRight(lastLine(f.screen()), " "); got != "  ⏵⏵ auto mode on · 1 shell · ↓ to manage" {
				t.Fatalf("idle footer %q", got)
			}
		})
	}
}

// TestTUI5FooterWithPanelAsClaudeCode: the footer row beside the agent
// panel, state by state, as the Claude Code 2.1.337 captures show it
// (docs/cc-parity/agent-panel.md §3; the captures run in auto mode, the
// test in accept-edits mode): subagents alone raise no pill and no
// `← N agents`, only `↓ to manage`; a pill drops the cycle hint; the
// hints are cut with an ellipsis and the pill is never shortened.
func TestTUI5FooterWithPanelAsClaudeCode(t *testing.T) {
	const mode = "  ⏵⏵ accept edits on"
	shell := func(f *fixture) {
		f.emit(f.ev("process.started", map[string]any{"process_id": "prc_9", "session_id": "ses-1", "command": "make watch", "started_by": "agent", "pid": 4243}))
	}
	done := func(f *fixture) {
		f.emit(f.ev("subagent.completed", map[string]any{"child_session_id": "ses-c1", "status": "completed", "duration_ms": 9000}))
	}
	view := func(f *fixture) {
		f.route(agentsRouter())
		f.link.AttachFn = func(id string, role daemonlink.Role) (state.Snapshot, error) {
			snap := childSnapshot(id)
			snap.Session.Config = map[string]string{"permission_mode": "acceptEdits"}
			snap.Turns = []state.Turn{{ID: "kt", SessionID: id, Status: state.TurnRunning}}
			return snap, nil
		}
		f.run(f.m.viewChild("ses-c2"), 0)
	}
	for _, tc := range []struct {
		name  string
		w     int
		setup func(f *fixture)
		want  string
	}{
		// run1-b: a turn with subagents.
		{"turn", 120, nil, mode + " (shift+tab to cycle) · esc to interrupt · ↓ to manage"},
		// run1-c: the turn ended, a background agent still runs.
		{"idle", 120, func(f *fixture) { completeTurn(f, "turn-1") }, mode + " (shift+tab to cycle) · ↓ to manage"},
		// run2-06-up: a background agent completed.
		{"completed", 120, done, mode + " (shift+tab to cycle) · /tasks to see subagents · esc to interrupt · ↓ to manage"},
		// run3-06-up, run3-launch-8: a shell beside the agents.
		{"pill", 120, shell, mode + " · 2 background tasks · esc to interrupt · ↓ to manage"},
		// run3-07-one-finish-1: the pill loses the completed agent.
		{"pill completed", 120, func(f *fixture) { shell(f); done(f); completeTurn(f, "turn-1") }, mode + " · 1 shell · /tasks to see subagents · ↓ to manage"},
		// run3-08-main-w50, -w40: the hint is cut, then dropped.
		{"pill w50", 50, func(f *fixture) { shell(f); completeTurn(f, "turn-1") }, mode + " · 2 background tasks · ↓ t…"},
		{"pill w44", 44, func(f *fixture) { shell(f); completeTurn(f, "turn-1") }, mode + " · 2 background tasks"},
		// run3-13-down: a subagent's shell counts in the pill (Claude
		// Code lists it under Shells, `running · general-purpose
		// subagent`): the foreground command of the second agent and the
		// first, background agent.
		{"agent shell", 120, func(f *fixture) {
			f.emit(f.eph("subagent.progress", map[string]any{"child_session_id": "ses-c2", "activity": "running Bash", "tool": "Bash", "phase": "tool_call"}))
		}, mode + " · 2 background tasks · esc to interrupt · ↓ to manage"},
		// The command ended: no task without a panel row, no pill.
		{"agent shell ended", 120, func(f *fixture) {
			f.emit(f.eph("subagent.progress", map[string]any{"child_session_id": "ses-c2", "activity": "running Bash", "tool": "Bash", "phase": "tool_call"}))
			f.emit(f.eph("subagent.progress", map[string]any{"child_session_id": "ses-c2", "activity": "thinking", "phase": "thinking"}))
		}, mode + " (shift+tab to cycle) · esc to interrupt · ↓ to manage"},
		// Background shells of a subagent (subagent.shells).
		{"agent background shells", 120, func(f *fixture) {
			f.emit(f.eph("subagent.shells", map[string]any{"child_session_id": "ses-c1", "shells": 2}))
		}, mode + " · 3 background tasks · esc to interrupt · ↓ to manage"},
		// run3-12-draft-in-view: a draft hides the hints, not the pill.
		{"pill draft", 120, func(f *fixture) { shell(f); completeTurn(f, "turn-1"); f.typeText("hi") }, mode + " · 2 background tasks"},
		// run2-17-esc: the view of a running agent.
		{"agent view", 120, view, mode + " (shift+tab to cycle) · esc to stop · ↓ to manage"},
		// run3-11-esc-view-finished: an agent's view keeps main's pill.
		{"agent view pill", 120, func(f *fixture) { shell(f); view(f) }, mode + " · 2 background tasks · esc to stop · ↓ to manage"},
		// run2-18-view-w63, -w50: cut inside the hints.
		{"agent view w63", 63, view, mode + " (shift+tab to cycle) · esc to stop · ↓ …"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := footerFixture(t)
			f.send(tea.WindowSizeMsg{Width: tc.w, Height: 40})
			f.configChanged("acceptEdits")
			subagents(f)
			if tc.setup != nil {
				tc.setup(f)
			}
			f.checkFrame()
			if got := footerRow(f); got != tc.want {
				t.Fatalf("footer row:\n got %q\nwant %q\n%s", got, tc.want, f.screen())
			}
			if !strings.Contains(f.screen(), "\n\n  ● main") && !strings.Contains(f.screen(), "\n\n  ◯ main") {
				t.Fatalf("no blank row between the footer and the panel:\n%s", f.screen())
			}
		})
	}
}

// TestTUI5TasksListsSubagentShells: the tasks dialog lists a subagent's
// shells under Shells with `running · <type> subagent`, as Claude Code
// 2.1.337 (capture run3-15-tasks-dialog): its background shells
// (subagent.shells) and the command it runs in the foreground
// (subagent.progress). x on the foreground command moves it to the
// background in the child (tool.background) and stops it; x on a
// background one stops the process.
func TestTUI5TasksListsSubagentShells(t *testing.T) {
	f := tui5Fixture(t)
	f.route(router{
		"tool.background": okv(map[string]any{"id": "prc_fg", "status": "running", "promoted": true}),
		"process.stop":    okv(map[string]any{"id": "prc_x"}),
		"session.tree":    okv(map[string]any{"root": map[string]any{"session_id": "ses-1"}}),
	})
	subagents(f)
	f.emit(f.eph("subagent.progress", map[string]any{"child_session_id": "ses-c2", "activity": "running Bash", "tool": "Bash",
		"phase": "tool_call", "command": "./slow.sh 200 three", "call_id": "k7"}))
	f.emit(f.eph("subagent.shells", map[string]any{"child_session_id": "ses-c1", "shells": 1,
		"processes": []map[string]any{{"id": "prc_c1", "command": "sleep 300", "name": "Long wait", "started_at": "2026-12-07T08:00:00Z"}}}))
	f.typeText("/tasks")
	f.key("enter")
	scr := f.screen()
	for _, want := range []string{"Shells", "Background agents", "Long wait", "./slow.sh 200 three", "running · Explore subagent", "4 background tasks"} {
		if !strings.Contains(scr, want) {
			t.Fatalf("tasks dialog without %q:\n%s", want, scr)
		}
	}
	selected := func() string {
		for _, l := range strings.Split(f.screen(), "\n") {
			if strings.Contains(l, "❯") && !strings.Contains(l, "Use two Explore") {
				return l
			}
		}
		return ""
	}
	for i := 0; i < 6 && !strings.Contains(selected(), "./slow.sh"); i++ {
		f.key("down")
	}
	if !strings.Contains(selected(), "./slow.sh 200 three") {
		t.Fatalf("the subagent's command is not selectable:\n%s", f.screen())
	}
	f.key("x")
	if p := f.lastCall("tool.background"); p["session_id"] != "ses-c2" || p["call_id"] != "k7" {
		t.Fatalf("tool.background %+v", p)
	}
	if p := f.lastCall("process.stop"); p["process_id"] != "prc_fg" {
		t.Fatalf("process.stop %+v", p)
	}
	for i := 0; i < 6 && !strings.Contains(selected(), "Long wait"); i++ {
		f.key("up")
	}
	f.key("x")
	if p := f.lastCall("process.stop"); p["process_id"] != "prc_c1" {
		t.Fatalf("process.stop %+v\n%s", p, f.screen())
	}
}

// The permission prompt names the stop key while background agents run
// (Claude Code: "ctrl+x ctrl+k twice to stop background agents"): the
// key acts under the prompt, which stays open.
func TestStopAllAgentsUnderAPermissionPrompt(t *testing.T) {
	f := tui5Fixture(t)
	f.route(router{"agent.cancel": okv(map[string]any{"cancelled": true}), "session.tree": okv(map[string]any{"root": map[string]any{"session_id": "ses-1"}})})
	subagents(f)
	startTurn(f, "turn-9", "list the files", 50)
	toolCall(f, "turn-9", "it-90", "c90", "Bash", map[string]any{"command": "ls"}, 51)
	f.emit(f.ev("permission.requested", map[string]any{"approval_id": "ap-9", "turn_id": "turn-9", "call_id": "c90", "tool": "Bash", "state": "PENDING"}))
	if !strings.HasPrefix(f.topID(), "permission:") {
		t.Fatalf("no permission prompt on top: %q", f.topID())
	}
	f.has("twice to stop background agents")
	for range 2 {
		f.key("ctrl+x")
		f.key("ctrl+k")
	}
	if n := len(f.link.CallsTo("agent.cancel")); n != 2 {
		t.Fatalf("agent.cancel calls under the prompt = %d", n)
	}
	if !strings.HasPrefix(f.topID(), "permission:") || len(f.link.CallsTo("permission.decide")) != 0 {
		t.Fatalf("the prompt was answered or closed: top %q", f.topID())
	}
}

// An agent stopped from its detail (Claude Code 2.1.358, live, captures
// cc-2.1.358/terminal-5 stop-*): the detail names the prompt of the
// Agent call and the model by its display name; `x` stops the agent
// and closes the dialog; the panel row keeps the description with
// `stopped · <time>` and the footer reads `↓ to resume subagent`.
func TestTUI5AgentStoppedFromItsDetail(t *testing.T) {
	f := tui5Fixture(t)
	f.route(router{
		"agent.cancel": okv(map[string]any{"cancelled": true}),
		"session.tree": okv(map[string]any{"root": map[string]any{"session_id": "ses-1"}}),
	})
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	startTurn(f, "turn-1", "zin go", 1)
	toolCall(f, "turn-1", "it-2", "c1", "Agent", map[string]any{"description": "Slow helper", "prompt": "zinkid slow one"}, 2)
	f.emit(f.ev("subagent.started", map[string]any{"child_session_id": "ses-c1", "call_id": "c1", "turn_id": "turn-1", "description": "Slow helper", "subagent_type": "general-purpose", "background": true, "model": "claude-opus-5-6", "depth": 1, "run": 1}))
	toolResult(f, "turn-1", "it-3", "c1", "started", map[string]any{"child_session_id": "ses-c1", "status": "running", "background": true}, 3)
	f.emit(f.eph("subagent.progress", map[string]any{"child_session_id": "ses-c1", "activity": "running", "phase": "running"}))
	completeTurn(f, "turn-1")
	f.advance(12 * time.Second)
	if scr := f.screen(); !strings.Contains(scr, "  ◯ general-purpose  Slow helper ") || strings.Contains(scr, "general-purpose  running") {
		t.Fatalf("the row names the description:\n%s", scr)
	}
	f.typeText("/tasks")
	f.key("enter")
	scr := f.screen()
	for _, want := range []string{"  Slow helper\n  general-purpose · 12s · Opus 5.6\n\n  Prompt\n  zinkid slow one\n", "  ← to go back · x to stop · f to foreground · enter/space to close · esc to close"} {
		if !strings.Contains(scr, want) {
			t.Fatalf("detail, missing %q:\n%s", want, scr)
		}
	}
	f.key("x")
	if p := f.lastCall("agent.cancel"); p == nil {
		t.Fatalf("x did not stop the agent")
	}
	if f.m.dlg.Get(dialogs.TasksID) != nil {
		t.Fatalf("x left the dialog open:\n%s", f.screen())
	}
	f.emit(f.ev("subagent.completed", map[string]any{"child_session_id": "ses-c1", "status": "cancelled"}))
	scr = f.screen()
	if !strings.Contains(scr, " · ↓ to resume subagent\n") || !strings.Contains(scr, "  ◯ general-purpose  Slow helper ") || !strings.Contains(scr, "stopped · 12s") {
		t.Fatalf("after the stop:\n%s", scr)
	}
}

// A dynamic workflow's row in the panel below the prompt (Claude Code
// 2.1.358, live, captures cc-2.1.358/terminal-5 panel-*): one row with
// a progress bar in place of its agents' rows, kept when the run is
// over until its panel was opened or x cleared it; alone it has no
// `main` row above it.
func TestTUI5WorkflowPanelRow(t *testing.T) {
	f := tui5Fixture(t)
	f.route(router{
		"workflow.list": okv(map[string]any{"workflows": []any{}}),
		"session.tree":  okv(map[string]any{"root": map[string]any{"session_id": "ses-1"}}),
	})
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	startTurn(f, "turn-1", "ztu go", 1)
	toolCall(f, "turn-1", "it-2", "c1", "Agent", map[string]any{"description": "Slow helper", "prompt": "p"}, 2)
	f.emit(f.ev("subagent.started", map[string]any{"child_session_id": "ses-c1", "call_id": "c1", "turn_id": "turn-1", "description": "Slow helper", "subagent_type": "general-purpose", "background": true, "depth": 1, "run": 1}))
	toolResult(f, "turn-1", "it-3", "c1", "started", map[string]any{"child_session_id": "ses-c1", "status": "running", "background": true}, 3)
	toolCall(f, "turn-1", "it-4", "c2", "Workflow", map[string]any{"script": "x"}, 4)
	started := f.clock.Now()
	f.emit(f.ev("workflow.started", map[string]any{"task_id": "w1", "run_id": "wf_1", "call_id": "c2", "name": "ztuwf", "description": "a terminal workflow", "started_at": started}))
	f.emit(f.ev("workflow.progress", map[string]any{"task_id": "w1", "row": map[string]any{"type": "workflow_agent", "index": 1, "label": "first", "agent_id": "ag-1", "state": "progress"}}))
	toolResult(f, "turn-1", "it-5", "c2", "Workflow launched", nil, 5)
	completeTurn(f, "turn-1")
	f.advance(8 * time.Second)
	scr := f.screen() + "\n"
	if !strings.Contains(scr, "\n  ● main\n  ◯ general-purpose  Slow helper ") || !strings.Contains(scr, "\n  ◯ ztuwf            ▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱  0/1 · 8s\n") || strings.Contains(scr, "workflow-subagent") {
		t.Fatalf("running:\n%s", scr)
	}
	for i := 0; i < 4; i++ {
		f.key("down")
	}
	if scr := f.screen() + "\n"; !strings.Contains(scr, "\n❯ ◯ ztuwf            ▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱  0/1 · 8s\n") || !strings.Contains(scr, "  enter to view · x to stop\n") {
		t.Fatalf("selected:\n%s", scr)
	}
	f.key("esc")
	// Over: the agent's row is gone, the workflow's stays, without main.
	f.emit(f.ev("subagent.completed", map[string]any{"child_session_id": "ses-c1", "status": "completed"}))
	f.advance(93 * time.Second)
	f.emit(f.ev("workflow.progress", map[string]any{"task_id": "w1", "row": map[string]any{"type": "workflow_agent", "index": 1, "label": "first", "agent_id": "ag-1", "state": "done", "tokens": 101}}))
	f.emit(f.ev("workflow.ended", map[string]any{"task_id": "w1", "status": "completed", "agent_count": 1, "tokens": 101, "duration_ms": 101000}))
	f.advance(60 * time.Second)
	const done = "◯ ztuwf  ▰▰▰▰▰▰▰▰▰▰▰▰▰▰▰▰▰▰▰▰  1/1 · 1m41s · ↓ 101 tokens\n"
	scr = f.screen() + "\n"
	if !strings.Contains(scr, "\n  "+done) || strings.Contains(scr, "● main") || strings.Contains(scr, "· ↓ to manage\n") {
		t.Fatalf("over:\n%s", scr)
	}
	f.key("down")
	if scr := f.screen() + "\n"; !strings.Contains(scr, "\n❯ "+done) || !strings.Contains(scr, "  enter to view · x to clear\n") {
		t.Fatalf("over, selected:\n%s", scr)
	}
	f.key("enter")
	if scr := f.screen() + "\n"; !strings.Contains(scr, "1/1 agent · 1m41s · done") {
		t.Fatalf("enter opens the run's panel:\n%s", scr)
	}
	f.key("esc")
	if scr := f.screen() + "\n"; strings.Contains(scr, "ztuwf  ▰") {
		t.Fatalf("the row stays after its panel was opened:\n%s", scr)
	}
}
