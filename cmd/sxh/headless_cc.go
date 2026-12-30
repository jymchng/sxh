package main

import (
	"context"
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/claudemodel"
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/goals"
	"github.com/sxh-io/sxh/internal/handback"
	"github.com/sxh-io/sxh/internal/shellline"
	"github.com/sxh-io/sxh/internal/tui/anim"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"

	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/version"
	"github.com/sxh-io/sxh/pkg/client"
)

// Claude Code's SDK messages for `-p --output-format stream-json` and
// `json` (captured from Claude Code 2.1.339 in print mode; HEAD-04,
// HEAD-05, docs/cli.md "Output formats"):
//
//	{"type":"system","subtype":"hook_started"|"hook_response",…}   SessionStart and Setup hooks, before init
//	{"type":"system","subtype":"init",…}
//	{"type":"assistant","message":{…},"parent_tool_use_id":null,…}  one per content block
//	{"type":"user","message":{…tool_result…},"tool_use_result":…}
//	{"type":"system","subtype":"permission_denied"|"api_retry",…}
//	{"type":"system","subtype":"informational","tag":"hook_no_verdict",…}   a PreToolUse hook that did not check its call
//	{"type":"stream_event","event":{…}}                              --include-partial-messages
//	{"type":"result",…}
//
// sxh's own daemon events ({"type":"event"}) are written only with
// --include-sxh-events.

// ccOut turns the session's events into Claude Code's messages. One
// lives for a whole print run (every turn of --input-format stream-json).
type ccOut struct {
	// lastInterrupted: the last turn ended interrupted (the SDK
	// protocol's command_lifecycle "cancelled").
	lastInterrupted bool
	// lastFailed: the last turn failed (an API error printed as its
	// result). A stream-json input goes on with its next message.
	lastFailed bool
	// userUUID is the uuid of the stream-json user message whose turn
	// runs: Claude Code adds user_message_uuid and user_message_uuids
	// to its assistant and result messages (probe3).
	userUUID string
	// userUUIDs are the uuids of every user message the turn answers:
	// the one that started it, those that joined it at its start and
	// those it took in mid-turn (Claude Code's user_message_uuids).
	userUUIDs []string
	// startNamed: a message that started the turn has a uuid. Without
	// one Claude Code's result leaves out the diagnostics of the first
	// request (ccResultExtras).
	startNamed bool
	// uuidOnAssistant and uuidOnStart: the turn's first assistant line
	// and first message_start event have named the user message.
	uuidOnAssistant, uuidOnStart bool
	// requestings counts the status "requesting" lines written.
	requestings int
	// earlyRequest: the first model request of a turn the run has not
	// taken up yet (ccEvent).
	earlyRequest *ccEarlyRequest
	// adoptedTurn: the run's turn when the daemon started it from its
	// queue, until its first status "requesting" line is written;
	// requestedTurn: the turn whose first line was written without its
	// announcement (which is then not written again).
	adoptedTurn, requestedTurn string
	// sess is the session mirror of the last event (the Agent results
	// read its agents).
	sess *state.Session
	// cwdGone: the warning for a deleted working directory was written
	// (once, until the folder is back).
	cwdGone bool
	// tasks tracks the task messages written (headless_tasks.go).
	tasks    *ccTaskState
	sid      string
	model    string
	initDone bool
	// usage of the latest model response of the turn, and its stop
	// reason; responses maps a response id to its usage.
	lastUsage  map[string]any
	stopReason string
	// calls: the tool calls seen (call id → name and input), for the
	// denial records.
	calls map[string]ccCall
	// outputFiles: the output file of a background task by the call that
	// started it (its task_notification output_file).
	outputFiles map[string]string
	// fg: the Bash calls that run in the foreground (headless_fgtask.go).
	fg *fgTasks
	// promptTool: how the --permission-prompt-tool answered a call
	// ("allow", "deny", or "invalid" for an answer it could not read).
	promptTool map[string]string
	// hookN counts the hooks written, so that each has its own hook_id
	// (the events that announce them are not all numbered).
	hookN int
	// mainCalls: the ids of the main session's tool calls, in order
	// (the result's tool_calls).
	mainCalls []string
	// denials are the turn's permission_denials.
	denials []ccDenial
	// subDenials are the denied calls of subagents (ccChildDenied), for
	// the next result whichever turn it ends.
	subDenials []ccDenial
	// kids: the subagents whose sessions the run follows, and the
	// channel their events arrive on (headless_kids.go).
	kids   map[string]*ccKid
	agents map[string]*state.Subagent // agentOf
	state  *state.Session             // streamState
	bgSeen time.Time                  // the last event about background work (run)
	// beforeInit: the lines being written come before the init of the
	// turn that has begun (ccMonitor).
	beforeInit bool
	owed       *owedNotices // the notifications still to come (headless_owed.go)
	// bgEver: the run started background work (followIdle).
	bgEver bool
	// aliveAt is when the clock of the keep_alive lines last started
	// (headless_alive.go).
	aliveAt time.Time
	kidMsgs chan kidMsg
	// subAdded: how many of them the result built last took (they are
	// its last permission_denials).
	subAdded int
	denied   map[string]bool
	// pendingDenied: denied calls whose permission_denied line waits for
	// the call's error result.
	pendingDenied map[string]ccPendingDenial
	// collected holds the messages of a `json --verbose` run, which
	// prints them as one array at the end.
	collected []any
	// written are the items already written (a message.updated of an
	// item does not write it again).
	written map[string]bool
	// init builds the init message (nil once written).
	init func() any
	// noVerdict: the hooks whose hook_no_verdict line was written.
	noVerdict map[string]bool
	// hooksOpen: the hook_id of a hook whose hook_started was written
	// from hook.progress, by hookKey, until its hook.executed.
	hooksOpen map[string]string
	// runBefore is the session's usage when the print run began (the
	// result's modelUsage, cost and API time cover the whole run, as
	// Claude Code's process totals do); lastAfter the usage at the
	// previous result (model_usage_since_last_result); results counts
	// the results written (result_index).
	runBefore, lastAfter *client.SessionUsage
	results              int
	// earlier: the result texts of the json run's results so far
	// (earlier_results); structured: the run's latest structured output.
	earlier    []string
	structured json.RawMessage
	// The turn's timings (ttft_ms and the others): when it began, when
	// the daemon started its first model call and when the first
	// content arrived.
	turnStart, firstRequest, firstContent time.Time
	// chain: the daemon turns this turn of the run continues (a Stop
	// hook's block, a goal's continuation), oldest first. Claude Code
	// has one turn there, and its result's usage counts every request
	// of it (result).
	chain []string
	// firstUsage: the turn's first response's input tokens (cache
	// included) and cache reads.
	firstUsage *[2]int64
	// thinkStart and thinkEnd: the first and the last thinking delta
	// of the model call being answered (thinking_duration_ms).
	thinkStart, thinkEnd time.Time
	// thoughtTokens is the main thread's thinking estimate written so
	// far (system/thinking_tokens estimated_tokens).
	thoughtTokens int
	// stats are the run's subagent_stats.
	stats ccSubagentStats
	// subInfo: the subagent of an Agent call (by call id), for the
	// agent_id, subagent_type and task_description of its messages.
	subInfo map[string]ccSub
	// toolSet: the names of the session's tools when it started (nil:
	// not known), for tool_use_meta.
	toolSet map[string]bool
	// mcpTools: the tools of the session's MCP servers when it started,
	// by sxh's name for them, for tool_use_meta.
	mcpTools map[string]ccListedTool
	// compactingSince is when the automatic compaction in progress
	// began (zero: none): its "compacting" status line is written.
	compactingSince time.Time
	// compactingEnded is when the last one ended.
	compactingEnded time.Time
	// compactUsage is what the summary requests of the turn's
	// compactions used, and compactions how many of its automatic
	// compactions were stored: Claude Code 2.1.358's result leaves the
	// first out of `usage` (modelUsage has it) and counts a turn for
	// each of the second (live, parity run autocompact: kept, whole,
	// failed, blocked).
	compactUsage client.UsageTotals
	compactions  int64
	// droppedTokens adds up what the run's automatic compactions took
	// out (compact_boundary's cumulative_dropped_tokens).
	droppedTokens int64
	// toolReferences: the provider speaks the Anthropic API, which is
	// sent a ToolSearch result as tool_reference blocks.
	toolReferences bool
	// mode is the session's permission mode (tool_result_meta).
	mode string
	// stream is the message being streamed (--include-partial-messages).
	stream ccStream
	// nextStart is the message.started of the response whose first chunk
	// is next.
	nextStart *ccStart
	// contextUsage is /context's figures for its message (print mode).
	contextUsage map[string]any
	// toolResults counts the turn's main-thread tool results: Claude
	// Code's num_turns is one more (each result is a loop turn, parallel
	// calls included).
	toolResults int64
	// hookDeferred is the call a PreToolUse hook deferred (the result's
	// deferred_tool_use).
	hookDeferred map[string]any
	// stopProblem: the stop-hook-error notification was written.
	stopProblem bool
	// hookStopped is the terminal_reason of a run a hook ended with
	// continue: false ("hook_stopped", or "stop_hook_prevented" for a
	// Stop hook); stopOverridden: the Stop hooks blocked too often and
	// the run ended on their feedback (an empty result).
	hookStopped    string
	stopOverridden bool
	// goalTurns counts the continuations of the goal the run set (/goal):
	// each is one more of Claude Code's num_turns.
	goalTurns int64
	// report is each forwarded subagent's report message (its
	// task_notification's summary).
	report map[string]ccReport
	// lastEnded is the task of the last task_notification; origin the
	// result's origin for a notification turn.
	lastEnded string
	origin    map[string]any
	// deferred is the json result written when the run ends
	// (waitBackground).
	deferred *ccResult
	// held: stream-json results written later (holdResult): Claude Code
	// 2.1.351 holds a turn's result while a background agent runs and
	// writes it before the next result or at the end of the run.
	held       []ccResult
	holdResult bool
	// prompted: the foreground subagents whose prompt was written.
	prompted map[string]bool
	// perTurnEffort: the session's calls state their effort per turn
	// (model.list session per_turn_effort; init per_turn_effort_active).
	perTurnEffort bool
	// begun lists the ids of the turn's streamed responses (the
	// result's begun_message_ids with --include-partial-messages).
	begun []string
}

// ccSub names the subagent an Agent call started.
type ccSub struct{ agentID, typ, desc string }

func (c *ccOut) subs() map[string]ccSub {
	if c.subInfo == nil {
		c.subInfo = map[string]ccSub{}
	}
	return c.subInfo
}

// ccSubagentStats is Claude Code 2.1.339's subagent_stats of a result:
// the subagents of the print run so far.
type ccSubagentStats struct {
	Spawned             int            `json:"spawned"`
	Requested           ccRequested    `json:"requested"`
	StartedInBackground int            `json:"started_in_background"`
	MaxDepth            int            `json:"max_depth"`
	SpawnedBySubagents  int            `json:"spawned_by_subagents"`
	Completed           int            `json:"completed"`
	Failed              int            `json:"failed"`
	Killed              ccKilled       `json:"killed"`
	Refused             ccRefused      `json:"refused"`
	ByType              map[string]int `json:"by_type"`
	seen, ended         map[string]bool
}

type ccRequested struct {
	Background int `json:"background"`
	Foreground int `json:"foreground"`
	Unset      int `json:"unset"`
}

type ccKilled struct {
	Parent int `json:"parent"`
	User   int `json:"user"`
	System int `json:"system"`
}

type ccRefused struct {
	DepthLimit       int `json:"depth_limit"`
	ConcurrencyLimit int `json:"concurrency_limit"`
	Budget           int `json:"budget"`
}

// countSubagent adds a subagent's start or end to the run's stats.
func (c *ccOut) countSubagent(s *state.Session, e state.Event) {
	var p struct {
		ChildID string `json:"child_session_id"`
	}
	if e.Decode(&p) != nil || p.ChildID == "" {
		return
	}
	st := &c.stats
	if st.seen == nil {
		st.seen, st.ended, st.ByType = map[string]bool{}, map[string]bool{}, map[string]int{}
	}
	a := s.Agents().Get(p.ChildID)
	if a == nil {
		return
	}
	switch e.Type {
	case "subagent.started":
		if st.seen[a.ChildID] {
			return
		}
		st.seen[a.ChildID] = true
		st.Spawned++
		requested := "unset"
		if call := s.ToolCallItem(a.CallID); call != nil {
			_, _, args := call.ToolCall()
			var in struct {
				Background *bool `json:"run_in_background"`
			}
			if json.Unmarshal(args, &in) == nil && in.Background != nil {
				requested = map[bool]string{true: "background", false: "foreground"}[*in.Background]
			}
		}
		switch requested {
		case "background":
			st.Requested.Background++
		case "foreground":
			st.Requested.Foreground++
		default:
			st.Requested.Unset++
		}
		if a.Background {
			st.StartedInBackground++
		}
		depth := max(a.Depth, 1)
		st.MaxDepth = max(st.MaxDepth, depth)
		if depth > 1 {
			st.SpawnedBySubagents++
		}
		typ := a.Type
		if typ == "" {
			typ = "general-purpose"
		}
		st.ByType[typ]++
	case "subagent.completed":
		if !st.seen[a.ChildID] || st.ended[a.ChildID] {
			return
		}
		st.ended[a.ChildID] = true
		switch a.Status {
		case state.AgentCompleted:
			st.Completed++
		case state.AgentFailed:
			st.Failed++
		default:
			if a.StoppedBy == "user" {
				st.Killed.User++
			} else {
				st.Killed.Parent++
			}
		}
	}
}

// snapshot is a copy of the stats for one result.
func (st ccSubagentStats) snapshot() *ccSubagentStats {
	out := st
	out.ByType = map[string]int{}
	for k, v := range st.ByType {
		out.ByType[k] = v
	}
	out.seen, out.ended = nil, nil
	return &out
}

// hookKey names the hooks of one event of a turn (and tool).
func hookKey(event, turnID, tool string) string { return event + "\x00" + turnID + "\x00" + tool }

type ccPendingDenial struct{ tool, reason, hookAsk string }

type ccCall struct {
	name  string
	input json.RawMessage
	// missing: the call named a tool the session does not have (its
	// result is "No such tool available").
	missing bool
	// onlyReads: the daemon's word that a shell call only reads
	// (only_reads of the tool_call item). For the count of tool_calls
	// only; no permission decision reads it.
	onlyReads bool
}

// ccToolCalls is Claude Code 2.1.351's tool_calls of a result, written
// when the run refused a call (parity harness bash/denied and permtool,
// 2026-12-17): the main conversation's calls, refused and not, by kind.
type ccToolCalls struct {
	Refused    ccToolCallKinds `json:"refused"`
	NotRefused ccToolCallKinds `json:"not_refused"`
}

// ccToolCallKinds: read_only, calls of a tool that only reads; sent,
// calls handed to the host to run (sxh has none); may_change, every
// other call, whether it succeeded, failed or was cut short (a refused
// call that may have run counts here).
type ccToolCallKinds struct {
	ReadOnly  int `json:"read_only"`
	Sent      int `json:"sent"`
	MayChange int `json:"may_change"`
}

// readOnlyTools are the tools whose calls only read (Claude Code's
// isReadOnly; a shell command counts as may change).
var readOnlyTools = map[string]bool{
	"Read": true, "Glob": true, "Grep": true, "WebFetch": true, "WebSearch": true, "ToolSearch": true,
	"TaskGet": true, "TaskList": true, "TaskOutput": true, "ListAgents": true, "LSP": true,
	"ListMcpResourcesTool": true, "ReadMcpResourceTool": true, "NotebookRead": true,
}

// readOnlyBash reports a Bash call whose command only reads: Claude
// Code 2.1.358 counts it as read_only, run or refused (live, parity
// scenario oddkinds: `ls /etc` refused for its path is read_only,
// `echo $HOME` that ran is may_change). The daemon says so in the call's
// item (only_reads, feature tool_call_only_reads): the client does not
// read shell commands (ARCH-01). An older daemon says nothing and the
// call counts as may_change, the more careful of the two.
func readOnlyBash(call ccCall) bool {
	return call.name == "Bash" && call.onlyReads
}

// toolCallCounts is the result's tool_calls: nil when no call was refused.
func (c *ccOut) toolCallCounts() *ccToolCalls {
	if c == nil || len(c.denials) == 0 {
		return nil
	}
	var tc ccToolCalls
	for _, id := range c.mainCalls {
		k := &tc.NotRefused
		if c.denied[id] {
			k = &tc.Refused
		}
		// A call of a tool the session does not have counts as
		// may_change, whatever the tool (Claude Code 2.1.358, live,
		// oddsettings/deny-read and flag-wins: a denied Read, and
		// `ls` with Bash denied).
		if call := c.calls[id]; !call.missing && (readOnlyTools[call.name] || readOnlyBash(call)) {
			k.ReadOnly++
		} else {
			k.MayChange++
		}
	}
	return &tc
}

// ccDenial is one entry of the result's permission_denials.
type ccDenial struct {
	ToolName  string          `json:"tool_name"`
	ToolUseID string          `json:"tool_use_id"`
	ToolInput json.RawMessage `json:"tool_input"`
	// AutoModeUnchecked: auto mode refused the call without a safety
	// check (it was not judged unsafe): "no_check_in_session" when the
	// session has no classifier model, "no_verdict" when the check gave
	// no usable answer.
	AutoModeUnchecked string `json:"auto_mode_unchecked,omitempty"`
}

// warnCwdGone writes Claude Code 2.1.346's stream-json warning (live)
// when a turn starts and the session's working directory no longer
// exists: a system/informational message of level warning, before the
// turn's init. The session goes on; shell commands fail there.
func (r headlessRun) warnCwdGone(s *state.Session) {
	if r.cc == nil || r.format != formatStreamJSON {
		return
	}
	cwd := s.Cwd()
	if cwd == "" {
		cwd = s.Info().WorkspacePath
	}
	if cwd == "" {
		return
	}
	if _, err := os.Stat(cwd); !os.IsNotExist(err) {
		r.cc.cwdGone = false
		return
	}
	if r.cc.cwdGone {
		return
	}
	r.cc.cwdGone = true
	r.emit(map[string]any{"type": "system", "subtype": "informational", "level": "warning",
		"content": "The session's working directory " + cwd + " no longer exists; shell commands cannot start there and relative file paths that use it will fail until it is restored.",
		"uuid":    ccUUID(r.sid, "cwd-gone", ccTime(time.Now())), "session_id": r.sid, "written_at": ccTime(time.Now())})
}

// uncheckedError is Claude Code 2.1.337's error for a result whose
// permission_denials hold calls auto mode could not check (MO): "" when
// there are none or CLAUDE_CODE_DISABLE_UNCHECKED_ACTIONS_ERROR is set.
func uncheckedError(denials []ccDenial) string {
	if v, _ := envx.Lookup("CLAUDE_CODE_DISABLE_UNCHECKED_ACTIONS_ERROR"); v != "" {
		return ""
	}
	var order []string
	count := map[string]int{}
	noCheck := false
	for _, d := range denials {
		if d.AutoModeUnchecked == "" {
			continue
		}
		if count[d.ToolName] == 0 {
			order = append(order, d.ToolName)
		}
		count[d.ToolName]++
		noCheck = noCheck || d.AutoModeUnchecked == "no_check_in_session"
	}
	if len(order) == 0 {
		return ""
	}
	for i, name := range order {
		if n := count[name]; n > 1 {
			order[i] = fmt.Sprintf("%s (%d calls)", name, n)
		}
	}
	retry := "try again or "
	if noCheck {
		retry = ""
	}
	return "Auto mode could not check some actions sxh tried, so they did not run: " + strings.Join(order, ", ") + ". To run them, " + retry + "use another permission mode. [auto_mode_unchecked]"
}

func newCCOut(sid string) *ccOut {
	return &ccOut{sid: sid, calls: map[string]ccCall{}, denied: map[string]bool{}, written: map[string]bool{},
		pendingDenied: map[string]ccPendingDenial{}, outputFiles: map[string]string{}, promptTool: map[string]string{}, fg: newFgTasks()}
}

// ccUUID derives a stable UUID from an sxh id (item, event or turn id):
// Claude Code's messages carry a uuid each.
func ccUUID(parts ...string) string {
	h := sha1.Sum([]byte(strings.Join(parts, "\x00")))
	h[6] = (h[6] & 0x0f) | 0x50
	h[8] = (h[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", h[0:4], h[4:6], h[6:8], h[8:10], h[10:16])
}

// ccFallbackTrigger is the trigger of system/model_fallback for the
// daemon's fallback_reason: Claude Code 2.1.353 writes model_not_found
// for a model that is not available and last_resort for an error no
// retry mends (probes of 2026-12-20), overloaded after repeated
// overloads and server_error after an HTTP 500 (probes ms3/fb-ovl and
// ms4/fb-500 of 2026-12-21).
func ccFallbackTrigger(reason string) string {
	switch reason {
	case "permission_denied":
		return "model_not_found"
	case "":
		return "overloaded"
	}
	return reason
}

func ccTime(t time.Time) string {
	if t.IsZero() {
		t = time.Now()
	}
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

// newTurn resets the per-turn records; init builds the init message,
// written once per run, before the first message that is not a
// SessionStart or Setup hook line (Claude Code writes those first).
func (c *ccOut) newTurn(init func() any) {
	c.denials, c.lastUsage, c.stopReason = nil, nil, ""
	c.toolResults, c.goalTurns, c.begun, c.chain = 0, 0, nil, nil
	c.stopProblem, c.hookStopped, c.stopOverridden, c.hookDeferred = false, "", false, nil
	c.turnStart, c.firstRequest, c.firstContent, c.firstUsage = time.Now(), time.Time{}, time.Time{}, nil
	c.compactUsage, c.compactions = client.UsageTotals{}, 0
	c.thinkStart, c.thinkEnd, c.thoughtTokens = time.Time{}, time.Time{}, 0
	c.denied = map[string]bool{}
	c.pendingDenied = map[string]ccPendingDenial{}
	if !c.initDone {
		c.init = init
	}
}

// earlyHook reports a hook line Claude Code writes before init.
func earlyHook(v any) bool {
	m, ok := v.(map[string]any)
	if !ok {
		return false
	}
	st, _ := m["subtype"].(string)
	ev, _ := m["hook_event"].(string)
	if st == "status" && m["type"] == "system" && (m["status"] == "compacting" || m["compact_result"] != nil) {
		return true // /compact's status messages come before init
	}
	return (st == "hook_started" || st == "hook_progress" || st == "hook_response") && alwaysHookEvents[ev]
}

// emit writes one message of the stream (or keeps it for the array of a
// `json --verbose` run), the init message first.
func (r headlessRun) emit(v any) {
	c := r.cc
	if c == nil {
		return
	}
	if !r.writesMessages() {
		// Text and plain json write no message: the init message (nine
		// requests to the daemon) is not built (PERF-BOOT-07).
		return
	}
	if !c.initDone && c.init != nil && !earlyHook(v) && !c.beforeInit {
		c.initDone = true
		init := c.init()
		c.init = nil
		r.emit(init)
	}
	// Claude Code 2.1.358 (live, parity runs sdk/* and sdk353/*, and
	// probe uu of round 5: one turn of three responses with partial
	// messages): the user message is named by the result, by the turn's
	// first assistant line and by its first message_start stream event,
	// which also has an empty owed_rows. No other line names it.
	if m, ok := v.(map[string]any); ok && c.userUUID != "" {
		named := false
		switch m["type"] {
		case "result":
			named = true
			c.uuidOnAssistant, c.uuidOnStart = false, false
		case "assistant":
			named = !c.uuidOnAssistant
			c.uuidOnAssistant = true
		case "stream_event":
			if ev, _ := m["event"].(map[string]any); ev != nil && ev["type"] == "message_start" && !c.uuidOnStart {
				named, c.uuidOnStart = true, true
				m["owed_rows"] = []any{}
			}
		}
		if named {
			m["user_message_uuid"] = c.userUUID
			m["user_message_uuids"] = c.uuids()
		}
	}
	if m, ok := v.(map[string]any); ok && m["parent_tool_use_id"] == nil {
		if t, _ := m["type"].(string); t == "assistant" || t == "user" {
			id, _ := m["uuid"].(string)
			r.sdk.noteLine(id, t == "assistant")
		}
	}
	switch {
	case r.format == formatStreamJSON:
		r.writeLine(v)
	case r.format == formatJSON && r.verbose:
		c.collected = append(c.collected, v)
	}
}

// writesMessages reports an output that writes the stream's messages:
// stream-json, or json with --verbose (every message as one array).
func (r headlessRun) writesMessages() bool {
	return r.format == formatStreamJSON || r.format == formatJSON && r.verbose
}

// emitReplay writes a user message back (--replay-user-messages).
func (r headlessRun) emitReplay(msg map[string]any) {
	if r.cc != nil && r.cc.init == nil && !r.cc.initDone {
		r.writeLine(msg) // before any turn: no session state to describe yet
		return
	}
	r.emit(msg)
}

// initMessage builds system/init from the daemon's lists: the session's
// model, tools, MCP servers, commands, skills, agents, plugins and
// output style.
func (r headlessRun) initMessage(ctx context.Context, s *state.Session) map[string]any {
	sid := map[string]any{"session_id": r.sid}
	r.uiInvalidate(ctx)
	info := s.Info()
	cwd := s.Cwd()
	if cwd == "" {
		cwd = info.WorkspacePath
	}
	mode := s.PermissionMode()
	if mode == "" {
		mode = "default"
	}
	r.cc.mode = mode
	msg := map[string]any{
		"type": "system", "subtype": "init", "cwd": cwd, "session_id": r.sid,
		"tools": []string{}, "mcp_servers": []any{}, "model": s.Model(), "permissionMode": mode,
		"slash_commands": []string{}, "apiKeySource": "none", "claude_code_version": version.String(),
		"sxh_version": version.String(), "output_style": "default", "agents": []string{}, "skills": []string{},
		"plugins": []any{}, "uuid": ccUUID(r.sid, "init"),
	}
	var ml client.ModelList
	if r.link.Call(ctx, "model.list", sid, &ml) == nil && ml.Session != nil {
		if ml.Session.Model != "" {
			msg["model"] = ml.Session.Model
			r.cc.model = ml.Session.Model
		}
		msg["apiKeySource"] = apiKeySource(ml)
		r.cc.perTurnEffort = ml.Session.PerTurnEffort
		msg["served_by_anthropic"] = servedByAnthropic(ml)
		if r.cc != nil && ml.Session != nil {
			r.cc.toolReferences = anthropicKind(ml)
		}
	}
	var tools struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if r.link.Call(ctx, "tools.list", sid, &tools) == nil {
		names := make([]string, 0, len(tools.Tools))
		for _, t := range tools.Tools {
			names = append(names, t.Name)
		}
		msg["tools"] = ccToolNames(names)
		if r.cc != nil {
			r.cc.toolSet = map[string]bool{}
			for _, n := range names {
				r.cc.toolSet[n] = true
			}
			for _, n := range ccToolNames(names) {
				r.cc.toolSet[n] = true
			}
		}
	}
	var mcp struct {
		Servers []ccListedServer `json:"servers"`
	}
	if r.link.Call(ctx, "mcp.list", sid, &mcp) == nil {
		msg["mcp_servers"] = ccInitServers(mcp.Servers, r.sdk.isSDKServer)
		if r.cc != nil {
			r.cc.mcpTools = map[string]ccListedTool{}
			for _, sv := range mcp.Servers {
				for _, t := range sv.Tools {
					t.server = sv.Name
					r.cc.mcpTools[t.ToolName] = t
				}
			}
		}
	}
	if len(r.mcpSkipped) > 0 {
		msg["mcp_server_errors"] = r.mcpSkipped
	}
	var cmds struct {
		Commands []ccListedCommand `json:"commands"`
	}
	slash, skills := []string{}, []string{}
	if r.link.Call(ctx, "commands.list", sid, &cmds) == nil {
		slash, skills = ccSlashOrder(cmds.Commands)
	}
	msg["slash_commands"], msg["skills"] = slash, skills
	var defs struct {
		Definitions []struct {
			Name string `json:"name"`
		} `json:"definitions"`
	}
	if r.link.Call(ctx, "agent.definitions.list", sid, &defs) == nil {
		names := make([]string, 0, len(defs.Definitions))
		for _, d := range defs.Definitions {
			names = append(names, d.Name)
		}
		msg["agents"] = names
	}
	var plugins struct {
		Plugins []struct {
			Name        string `json:"name"`
			Dir         string `json:"dir"`
			Marketplace string `json:"marketplace"`
			Version     string `json:"version"`
			Status      string `json:"status"`
			Error       string `json:"error"`
		} `json:"plugins"`
		Problems []json.RawMessage `json:"problems"`
	}
	if r.link.Call(ctx, "plugin.list", sid, &plugins) == nil {
		// Claude Code 2.1.358 (live): the session's plugins with their
		// folder, "<name>@<marketplace>" ("@inline" for --plugin-dir) and
		// version, before the built-in ones.
		list := []any{}
		for _, p := range plugins.Plugins {
			if p.Status != "" && p.Status != "enabled" {
				continue
			}
			mk := p.Marketplace
			if mk == "" {
				mk = "inline"
			}
			e := map[string]any{"name": p.Name, "path": p.Dir, "source": p.Name + "@" + mk}
			if p.Version != "" {
				e["version"] = p.Version
			}
			list = append(list, e)
		}
		msg["plugins"] = append(list, r.initBuiltinPlugins(ctx, sid)...)
		if len(plugins.Problems) > 0 {
			msg["plugin_errors"] = plugins.Problems
		}
	}
	var styles struct {
		Current string `json:"current"`
		Asked   string `json:"current_asked"`
	}
	if r.link.Call(ctx, "output_style.list", sid, &styles) == nil && styles.Current != "" {
		msg["output_style"] = styles.Current
		if styles.Asked != "" {
			// Claude Code prints the name as the settings wrote it
			// ("terse" for the style "Terse"; 2.1.358, live, case in1).
			msg["output_style"] = styles.Asked
		}
	}
	r.initPlaces(ctx, msg, cwd)
	return msg
}

// uiInvalidate writes, before the init, the line Claude Code 2.1.358
// starts a run with when the settings turn every hook off
// (disableAllHooks): `{"type":"system","subtype":"ui_invalidate",
// "event":"ui.render",…}`, which tells a surface that draws through
// ui.render hooks to ask again (live, parity run oddhooks/disabled; no
// other run of the harness has the line).
func (r headlessRun) uiInvalidate(ctx context.Context) {
	if !r.caps.Features["hooks_state"] {
		return
	}
	var hooks struct {
		Disabled string `json:"disabled"`
	}
	if r.link.Call(ctx, "hooks.list", map[string]any{"session_id": r.sid}, &hooks) != nil || hooks.Disabled == "" {
		return
	}
	msg := map[string]any{"type": "system", "subtype": "ui_invalidate", "event": "ui.render",
		"uuid": ccUUID(r.sid, "ui-invalidate"), "session_id": r.sid, "written_at": ccTime(time.Now())}
	switch {
	case r.format == formatStreamJSON:
		r.writeLine(msg)
	case r.format == formatJSON && r.verbose:
		r.cc.collected = append(r.cc.collected, msg)
	}
}

// initPlaces adds the init keys Claude Code 2.1.339 writes about where
// the session works and what it reports to (captured 2026-12-09): the
// start folder, the added directories, the memory folder, the sandbox,
// the commands only an interactive terminal runs, and the fixed answers
// of a client that sends nothing to Anthropic (analytics and product
// feedback off, not served by Anthropic).
func (r headlessRun) initPlaces(ctx context.Context, msg map[string]any, cwd string) {
	sid := map[string]any{"session_id": r.sid}
	msg["original_cwd"] = cwd
	if r.workspace != "" {
		msg["original_cwd"] = r.workspace
	}
	var roots struct {
		Roots []string `json:"roots"`
	}
	msg["additional_directories"] = []string{}
	if r.link.Call(ctx, "workspace.roots", sid, &roots) == nil && roots.Roots != nil {
		msg["additional_directories"] = roots.Roots
	}
	var mem struct {
		Roots map[string]string `json:"roots"`
	}
	if r.link.Call(ctx, "memory.list", sid, &mem) == nil && mem.Roots["project"] != "" {
		msg["memory_paths"] = map[string]string{"auto": strings.TrimSuffix(mem.Roots["project"], "/") + "/"}
	}
	// Claude Code 2.1.351 (live): false where the sandbox is enabled
	// but cannot start.
	var sb sandboxStatus
	msg["sandbox_enabled"] = r.link.Call(ctx, "sandbox.status", sid, &sb) == nil && sb.Enabled && sb.Active
	terminal := []string{}
	if slash, ok := msg["slash_commands"].([]string); ok {
		for _, name := range []string{"doctor", "color", "focus", "reload-plugins"} {
			if containsString(slash, name) {
				terminal = append(terminal, name)
			}
		}
	}
	msg["terminal_slash_commands"] = terminal
	// sxh sends no analytics and no product feedback anywhere: true
	// even against Anthropic's own API (Claude Code 2.1.351 signed in
	// says false there, docs/cc-parity/captures/cc-2.1.351/races).
	msg["analytics_disabled"] = true
	msg["product_feedback_disabled"] = true
	if msg["served_by_anthropic"] == true {
		// Claude Code 2.1.351 against api.anthropic.com with an API key
		// leaves out original_cwd and additional_directories (parity
		// golden plain/api.stream-json; 2.1.339 the same). Signed in
		// to claude.ai it keeps them (captured 2026-12-18,
		// docs/cc-parity/captures/cc-2.1.351/races): sxh never signs in.
		delete(msg, "original_cwd")
		delete(msg, "additional_directories")
	} else {
		msg["served_by_anthropic"] = false
	}
	msg["view_mode"] = "default"
	// Claude Code 2.1.339's SDK keys. capabilities: Claude Code 2.1.351
	// lists the same 30 every time, signed in or not (captured
	// 2026-12-18), and each names a behaviour of its SDK control
	// protocol (control_request on stream-json input); sxh lists those
	// it honours as Claude Code does (sdkCapabilities, headless_sdk.go),
	// in every run, as Claude Code. Fast mode in print mode needs the
	// SDK's opt-in; per-turn effort is active when the
	// session's calls state it (model.list per_turn_effort); the ultrathink keyword
	// does not raise a print turn's effort; other sessions message this
	// one through sxh-daemon's socket.
	msg["capabilities"] = sdkCapabilities
	if r.cc != nil && r.cc.userUUID != "" {
		// The SDK host's message the turn answers (probe3).
		msg["user_message_uuids"] = r.cc.uuids()
	}
	fast, why := fastModeState(r.link, r.sid)
	setFastMode(msg, fast, why)
	msg["per_turn_effort_active"] = r.cc != nil && r.cc.perTurnEffort
	msg["ultrathink_available"] = false
	msg["ultrathink_typed_raises"] = false
	if r.socket != "" {
		msg["messaging_socket_path"] = r.socket
	}
	// The init of --output-format json --verbose (one array at the end)
	// has no written_at (Claude Code 2.1.358, live, oddcli/verbose-json).
	if r.format != formatJSON {
		msg["written_at"] = ccTime(time.Now())
	}
}

// apiKeySource is Claude Code's apiKeySource for the session's
// provider: the variable its key comes from (ANTHROPIC_API_KEY),
// apiKeyHelper, or none.
// servedByAnthropic reports a session whose model API is Anthropic's
// own (an anthropic provider at api.anthropic.com).
func servedByAnthropic(ml client.ModelList) bool {
	if ml.Session == nil {
		return false
	}
	for _, p := range ml.Providers {
		if p.Name == ml.Session.Provider && p.Type == "anthropic" {
			u, err := url.Parse(p.BaseURL)
			return p.BaseURL == "" || (err == nil && u.Hostname() == "api.anthropic.com")
		}
	}
	return false
}

func apiKeySource(ml client.ModelList) string {
	if ml.Session == nil {
		return "none"
	}
	for _, p := range ml.Providers {
		if p.Name != ml.Session.Provider {
			continue
		}
		switch {
		case p.Auth == "env" && p.AuthEnv != "":
			return p.AuthEnv
		case p.Auth == "helper":
			return "apiKeyHelper"
		case p.Auth == "stored":
			// Claude Code's name for the key of its /login, which
			// `sxh auth set` stands for.
			return "/login managed key"
		}
	}
	return "none"
}

// ccToolNames are the init message's tools: the Agent tool under the
// name Claude Code's SDK messages give it (Task), first, then the other
// built-in tools by name and the MCP tools after them, as Claude Code
// 2.1.351 lists them (captured).
func ccToolNames(list []string) []string {
	var names, mcp []string
	agent := false
	for _, name := range list {
		switch {
		case name == "Agent" || name == "Task":
			agent = true
		case strings.HasPrefix(name, "mcp__"):
			mcp = append(mcp, name)
		default:
			names = append(names, name)
		}
	}
	sort.Strings(names)
	if agent {
		names = append([]string{"Task"}, names...)
	}
	// The MCP tools in the order of their names without regard to case
	// (Claude Code 2.1.358, live, probes mc and md of round 7:
	// …__titled, …__UPPER, …__x; …___lead, …__a1_b2, …__blobres,
	// …__CamelCaseTool, …__dot_name).
	sort.SliceStable(mcp, func(i, j int) bool {
		a, b := strings.ToLower(mcp[i]), strings.ToLower(mcp[j])
		if a != b {
			return a < b
		}
		return mcp[i] > mcp[j]
	})
	return append(names, mcp...)
}

// ccInitBuiltins are the built-in plugins Claude Code 2.1.351's
// print-mode init lists signed in (captured 2026-12-18,
// docs/cc-parity/captures/cc-2.1.351/races: agents-md, telemetry,
// privacy, plugin-authoring, flag-gate, flag, verbs, and easel in one
// run of two), in its order, less those sxh does not have: telemetry
// (sxh sends none), privacy (owner decision 2026-12-10), the two
// feature-flag plugins (they keep Anthropic's server-side flags steady:
// sxh fetches none) and easel (Claude Code's chart tool, not built).
var ccInitBuiltins = []string{"cc-plugin-agents-md@builtin", "cc-plugin-plugin-authoring@builtin", "cc-plugin-verbs@builtin"}

// initBuiltinPlugins lists the built-in plugins of ccInitBuiltins the
// session's enabledPlugins setting does not switch off, as Claude Code's
// init entries ({name, path: "builtin", source: "<id>"}).
func (r headlessRun) initBuiltinPlugins(ctx context.Context, sid map[string]any) []any {
	var view struct {
		Settings []struct {
			Key   string          `json:"key"`
			Value json.RawMessage `json:"value"`
		} `json:"settings"`
	}
	enabled := map[string]any{}
	if r.link.Call(ctx, "settings.get", sid, &view) == nil {
		for _, s := range view.Settings {
			if s.Key == "enabledPlugins" {
				_ = json.Unmarshal(s.Value, &enabled)
			}
		}
	}
	out := []any{}
	for _, id := range ccInitBuiltins {
		if on, isBool := enabled[id].(bool); isBool && !on {
			continue // enabledPlugins switches it off
		}
		name, _, _ := strings.Cut(id, "@")
		out = append(out, map[string]any{"name": name, "path": "builtin", "source": id})
	}
	return out
}

// ccSkillOrder is the order of Claude Code 2.1.339's bundled skills in
// its init lists (captured); other skills follow in the daemon's order.
var ccSkillOrder = []string{"deep-research", "dataviz", "update-config", "verify", "debug", "code-review", "simplify", "batch",
	"fewer-permission-prompts", "doctor", "loop", "claude-api", "workflow-authoring", "run", "run-skill-generator", "plugin-authoring"}

// ccOrder sorts names by their place in order; names not in it keep
// their order after them.
func ccOrder(names, order []string) []string {
	out := make([]string, 0, len(names))
	for _, o := range order {
		if containsString(names, o) {
			out = append(out, o)
		}
	}
	for _, n := range names {
		if !containsString(order, n) {
			out = append(out, n)
		}
	}
	return out
}

func containsString(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// ccEvent writes the Claude Code messages one daemon event stands for.
func (r headlessRun) ccEvent(s *state.Session, e state.Event, turnID string) {
	if r.cc != nil {
		r.cc.sess = s
	}
	c := r.cc
	if c == nil {
		return
	}
	first := c.firstRequest.IsZero()
	c.timings(e, turnID)
	// Claude Code's status line before each model request's streamed
	// response (--include-partial-messages), with the uuids of the SDK
	// host's messages the request answers (2.1.351, captures
	// cc-2.1.351/sdkctl sdk3-rq3). The daemon announces each request
	// (model.requesting); an older daemon's first request is told from
	// the turn's start.
	announced := r.caps.Features["model_requesting"]
	iter, own := requestingOf(e, turnID)
	// A turn the daemon started from its queue (two messages sent while
	// a turn ran, parity runs sdk/join and sdk/requeue) made its first
	// request before the run began to read its events: that request's
	// announcement is not a stored event, so the line is written at the
	// first sign of the turn, as for a daemon that announces nothing.
	lateAdopt := announced && c.adoptedTurn != "" && c.adoptedTurn == turnID && first && !c.firstRequest.IsZero()
	if lateAdopt {
		c.adoptedTurn = ""
	}
	if announced && e.Type == "model.requesting" && own && iter <= 1 && c.requestedTurn == turnID && turnID != "" {
		c.requestedTurn = "" // its line is written already
	} else if (announced && e.Type == "model.requesting" && own) || lateAdopt ||
		(!announced && first && !c.firstRequest.IsZero() && c.firstContent.IsZero()) {
		if lateAdopt {
			iter, c.requestedTurn = 1, turnID
		} else if own && iter <= 1 {
			c.adoptedTurn = ""
		}
		if lateAdopt || e.Type != "model.requesting" || !r.sdkHoldRequest(e, iter) {
			r.sdk.requesting(iter)
			r.ccRequesting(e)
		}
	}
	// The first request of a turn that waited in the queue can be
	// announced before the run has taken that turn up (the daemon's live
	// events are not ordered against its stored ones): its status line
	// is written once the turn is the run's, before anything else of it
	// (Claude Code 2.1.358, live, parity runs sdk/join and sdk/requeue:
	// init, then system/status "requesting" with the uuids of the
	// messages the turn answers).
	if announced && r.partial && e.Type == "model.requesting" && !own {
		var p struct {
			TurnID    string `json:"turn_id"`
			Iteration int    `json:"iteration"`
		}
		if e.Decode(&p) == nil && p.TurnID != "" && p.Iteration <= 1 && (e.SessionID == "" || e.SessionID == r.sid) {
			c.earlyRequest = &ccEarlyRequest{turn: p.TurnID, e: e}
		}
	} else if er := c.earlyRequest; er != nil && er.turn == turnID && turnID != "" {
		c.earlyRequest = nil
		if c.requestedTurn != turnID {
			c.adoptedTurn = ""
			r.sdk.requesting(1)
			r.ccRequesting(er.e)
		}
	}
	switch e.Type {
	case "agent.started":
		var p struct {
			Model string `json:"model"`
		}
		if e.Decode(&p) == nil && p.Model != "" {
			c.model = p.Model
		}
	case "usage.recorded":
		var p struct {
			TurnID     string `json:"turn_id"`
			Input      int64  `json:"input_tokens"`
			Output     int64  `json:"output_tokens"`
			CacheRead  int64  `json:"cache_read_tokens"`
			CacheWrite int64  `json:"cache_write_tokens"`
			StopReason string `json:"stop_reason"`
			Model      string `json:"model"`
			ToolCalls  int    `json:"tool_calls"`
			Dropped    bool   `json:"dropped"`
			Purpose    string `json:"purpose"`
		}
		if e.Decode(&p) == nil && p.Purpose == "compaction" {
			// A summary request is not a response of the conversation.
			if turnID == "" || p.TurnID == turnID || slices.Contains(c.chain, p.TurnID) {
				c.compactUsage.Input += p.Input
				c.compactUsage.Output += p.Output
				c.compactUsage.CacheRead += p.CacheRead
				c.compactUsage.CacheWrite += p.CacheWrite
				c.compactUsage.Requests++
			}
			return
		}
		if e.Decode(&p) == nil && (turnID == "" || p.TurnID == turnID) {
			if c.firstUsage == nil {
				c.firstUsage = &[2]int64{p.Input + p.CacheRead + p.CacheWrite, p.CacheRead}
			}
			if r.partial && !p.Dropped {
				c.stream.calls = p.ToolCalls // their blocks follow (ccStreamCall)
			}
			r.ccStreamStop(e, p.StopReason, p.Output)
			c.lastUsage = map[string]any{"input_tokens": p.Input, "output_tokens": p.Output,
				"cache_read_input_tokens": p.CacheRead, "cache_creation_input_tokens": p.CacheWrite}
			if p.StopReason != "" {
				c.stopReason = p.StopReason
			}
			if p.Model != "" {
				c.model = p.Model
			}
		}
	case "message.created", "message.updated":
		if e.Item != nil && (turnID == "" || e.Item.TurnID == turnID) {
			r.ccItem(e.Item, nil)
		}
	case "message.started":
		// The response's message id and message_start usage (feature
		// message_started): the next message_start carries them.
		var p struct {
			TurnID    string         `json:"turn_id"`
			MessageID string         `json:"message_id"`
			Usage     map[string]any `json:"usage"`
		}
		if r.partial && e.Decode(&p) == nil && (turnID == "" || p.TurnID == turnID) {
			c.nextStart = &ccStart{id: p.MessageID, usage: p.Usage}
			// A response that began counts in begun_message_ids even
			// when none of its text streamed (a tool call; Claude Code
			// 2.1.351, parity scenario sdk/foldint).
			c.noteBegun(p.MessageID)
		}
	case "message.delta":
		if !r.partial {
			return
		}
		var p struct {
			ItemID string `json:"item_id"`
			Index  int    `json:"index"`
			Delta  string `json:"delta"`
		}
		if e.Decode(&p) == nil && p.Delta != "" {
			r.ccStreamDelta(s, e, p.ItemID, p.Delta)
		}
	case "permission.denied", "permission.expired", "permission.cancelled":
		var p struct {
			ApprovalID string `json:"approval_id"`
			CallID     string `json:"call_id"`
			Tool       string `json:"tool"`
			Note       string `json:"note"`
			ResolvedBy string `json:"resolved_by"`
		}
		if e.Decode(&p) != nil {
			return
		}
		if a := s.Approval(p.ApprovalID); a != nil {
			if p.CallID == "" {
				p.CallID = a.CallID
			}
			if p.Tool == "" {
				p.Tool = a.Tool
			}
		}
		if strings.HasPrefix(p.Note, "<tool_use_error>Error calling tool (") {
			// A --permission-prompt-tool call that failed: Claude Code
			// reports the call's error and records no denial.
			return
		}
		r.ccDenied(s, p.CallID, p.Tool, p.Note, e)
		if strings.HasPrefix(p.ResolvedBy, "tool:") || r.sdk.decidedBy(p.CallID) != "" {
			// Denied by the --permission-prompt-tool: Claude Code lists
			// the call in permission_denials but writes no
			// permission_denied message.
			delete(r.cc.pendingDenied, p.CallID)
			if r.cc.promptTool != nil && p.CallID != "" {
				r.cc.promptTool[p.CallID] = "deny"
				if strings.Contains(p.Note, "returned an invalid permission result") || strings.HasPrefix(p.Note, "Tool permission request failed: ") {
					r.cc.promptTool[p.CallID] = "invalid"
				}
			}
		}
	case "permission.approved":
		var p struct {
			ApprovalID string `json:"approval_id"`
			CallID     string `json:"call_id"`
			ResolvedBy string `json:"resolved_by"`
		}
		if e.Decode(&p) != nil || r.cc.promptTool == nil {
			return
		}
		if a := s.Approval(p.ApprovalID); a != nil && p.CallID == "" {
			p.CallID = a.CallID
		}
		if !strings.HasPrefix(p.ResolvedBy, "tool:") && r.sdk.decidedBy(p.CallID) == "" {
			return // a client's decision
		}
		if p.CallID != "" {
			r.cc.promptTool[p.CallID] = "allow"
		}
	case "permission.blocked":
		var p struct {
			CallID     string `json:"call_id"`
			Tool       string `json:"tool"`
			Reason     string `json:"reason"`
			Message    string `json:"message"`
			HookAsk    string `json:"hook_ask"`
			Classifier *struct {
				Unavailable bool   `json:"unavailable"`
				Model       string `json:"model"`
			} `json:"classifier"`
		}
		if e.Decode(&p) != nil {
			return
		}
		if p.Message == "" {
			p.Message = p.Reason
		}
		r.ccDenied(s, p.CallID, p.Tool, p.Message, e)
		if pd, ok := r.cc.pendingDenied[p.CallID]; ok && p.HookAsk != "" {
			pd.hookAsk, pd.reason = p.HookAsk, p.HookAsk
			r.cc.pendingDenied[p.CallID] = pd
		}
		if c := p.Classifier; c != nil && c.Unavailable && r.cc != nil {
			// Auto mode gave no verdict (docs/protocol/permissions.md:
			// classifier {unavailable: true}); without a model the
			// session has no check at all.
			kind := "no_verdict"
			if c.Model == "" {
				kind = "no_check_in_session"
			}
			for i := range r.cc.denials {
				if r.cc.denials[i].ToolUseID == p.CallID {
					r.cc.denials[i].AutoModeUnchecked = kind
				}
			}
		}
	case "model.fallback":
		// Claude Code's system/model_fallback (2.1.353 stream-json,
		// probes of 2026-12-20): {"type":"system","subtype":
		// "model_fallback","uuid","trigger":"model_not_found",
		// "original_model":"claude-opus-5-5","fallback_model":
		// "claude-opus-5","content":"Switched to Opus 5 because Opus
		// 5.5 is not available","session_id","written_at"}; trigger is
		// last_resort for an error no retry mends, and Claude Code's
		// own word for the others.
		var p struct {
			TurnID string `json:"turn_id"`
			From   struct {
				Model string `json:"model"`
			} `json:"from"`
			To struct {
				Model string `json:"model"`
			} `json:"to"`
			Reason string `json:"fallback_reason"`
			Notice string `json:"notice"`
			Named  string `json:"notice_named"`
		}
		if e.Decode(&p) != nil || p.TurnID != turnID || p.To.Model == "" {
			return
		}
		content := p.Named
		if content == "" {
			content = p.Notice
		}
		r.emit(map[string]any{"type": "system", "subtype": "model_fallback",
			"uuid":    ccUUID(r.sid, "model_fallback", turnID, p.From.Model, p.To.Model),
			"trigger": ccFallbackTrigger(p.Reason), "original_model": p.From.Model, "fallback_model": p.To.Model,
			"content": content, "session_id": r.sid, "written_at": ccTime(e.At())})
	case "tool.output":
		// The process of a command that runs in the foreground
		// (headless_fgtask.go).
		var p struct {
			CallID  string `json:"call_id"`
			Process string `json:"process_id"`
			Done    bool   `json:"done"`
		}
		if r.format == formatStreamJSON && e.Decode(&p) == nil && p.Process != "" && !p.Done {
			r.fgProcess(p.CallID, p.Process)
		}
	case "agent.progress":
		// A PreToolUse hook deferred a call: the run ends with it
		// (Claude Code 2.1.358, live, parity run oddhooks/pre-defer).
		var p struct {
			TurnID     string `json:"turn_id"`
			Phase      string `json:"phase"`
			Tool       string `json:"tool"`
			CallID     string `json:"call_id"`
			Background bool   `json:"background"` // a Bash call with run_in_background
		}
		if e.Decode(&p) != nil || turnID != "" && p.TurnID != turnID {
			return
		}
		if p.Phase == "tool_call" && p.Tool == "Bash" && r.format == formatStreamJSON {
			// The command begins to run: a long one gets its task lines
			// (headless_fgtask.go).
			r.fgBegin(p.CallID, p.Background)
			return
		}
		if p.Phase != "hook_deferred" {
			return
		}
		c.hookDeferred = map[string]any{"id": p.CallID, "name": p.Tool, "input": c.calls[p.CallID].input}
	case "session.compacting", "session.compaction_failed":
		// An automatic compaction of the turn: Claude Code's status
		// messages, "compacting" when it starts and how it ended
		// (2.1.358, live: compact_error too_few_groups, "summarization
		// produced empty response", exhausted, or the API error's
		// message). One made because the request was refused as too long
		// says the same (probes rf1 to rf5 of 2026-12-30).
		var p struct {
			TurnID    string `json:"turn_id"`
			Phase     string `json:"phase"`
			Automatic bool   `json:"automatic"`
			ErrorCode string `json:"error_code"`
			Stored    bool   `json:"stored"`
		}
		if e.Decode(&p) == nil && p.Stored && e.Sequence <= 0 {
			return // the stored event says it at its place
		}
		if e.Decode(&p) != nil || !p.Automatic || turnID != "" && p.TurnID != turnID {
			return
		}
		at := ccTime(e.At())
		compacting := func(key string) {
			r.emit(map[string]any{"type": "system", "subtype": "status", "status": "compacting", "compact_output_chars": 0,
				"session_id": r.sid, "uuid": ccUUID(r.sid, p.TurnID, key, at), "written_at": at})
		}
		failed := func(key string) {
			r.emit(map[string]any{"type": "system", "subtype": "status", "status": nil, "compact_result": "failed", "compact_error": p.ErrorCode,
				"session_id": r.sid, "uuid": ccUUID(r.sid, p.TurnID, key, at), "written_at": at})
		}
		switch {
		case p.Phase == "started":
			if c.compactingEnded.After(e.At()) {
				return // overtaken by its stored end, which wrote both lines
			}
			c.compactingSince = e.At()
			compacting("auto-compacting")
		case p.Phase == "failed" && p.ErrorCode != "" && (e.Sequence > 0 || !c.compactingSince.IsZero()):
			if c.compactingSince.IsZero() {
				compacting("auto-compacting")
			}
			c.compactingSince, c.compactingEnded = time.Time{}, e.At()
			failed("auto-failed")
		}
	case "session.context_window_raised":
		// Claude Code 2.1.358, live (parity run autocompact/raised).
		var p struct {
			From int64 `json:"from_window"`
			To   int64 `json:"to_window"`
		}
		if e.Decode(&p) != nil || p.To <= p.From {
			return
		}
		at := ccTime(e.At())
		r.emit(map[string]any{"type": "system", "subtype": "informational", "level": "notice", "tag": "auto_compact_window",
			"content": "Raised this conversation's auto-compact window from " + anim.FormatTokens(p.From) + " to " + anim.FormatTokens(p.To) + " tokens \u00b7 /context to see why",
			"uuid":    ccUUID(r.sid, "window-raised", at), "session_id": r.sid, "written_at": at})
	case "session.compacted":
		// The automatic compaction the status line announced is stored:
		// its result, the boundary and the message the model reads in
		// place of what was summarized (Claude Code 2.1.358, live).
		var p struct {
			TurnID       string `json:"turn_id"`
			ItemID       string `json:"item_id"`
			Automatic    bool   `json:"automatic"`
			TokensBefore int64  `json:"tokens_before"`
			TokensAfter  int64  `json:"tokens_after"`
			PreTokens    int64  `json:"pre_tokens"`
			PostTokens   int64  `json:"post_tokens"`
			ThroughSeq   int64  `json:"through_seq"`
		}
		if e.Decode(&p) != nil || !p.Automatic || c.compactingSince.IsZero() || turnID != "" && p.TurnID != turnID {
			return
		}
		since := c.compactingSince
		c.compactingSince, c.compactingEnded = time.Time{}, e.At()
		c.compactions++
		at := ccTime(e.At())
		r.emit(map[string]any{"type": "system", "subtype": "status", "status": nil, "compact_result": "success",
			"session_id": r.sid, "uuid": ccUUID(r.sid, p.TurnID, "auto-compacted", at), "written_at": at})
		var item *state.Item
		var parent string
		for _, it := range s.Items() {
			if it.ID == p.ItemID {
				item = it
				break
			}
			parent = it.ID
		}
		// Claude Code's own counts when the daemon has them (feature
		// "compacted_coarse_tokens"), else sxh's estimates.
		pre, post := p.TokensBefore, p.TokensAfter
		if p.PreTokens > 0 {
			pre, post = p.PreTokens, p.PostTokens
		}
		c.droppedTokens += max(pre-post, 0)
		meta := map[string]any{"trigger": "auto", "pre_tokens": pre, "post_tokens": post,
			"cumulative_dropped_tokens": c.droppedTokens, "duration_ms": e.At().Sub(since).Milliseconds()}
		if kept := keptLineUUIDs(s.Items(), item, p.ThroughSeq); len(kept) > 0 && item != nil {
			// The messages kept behind the summary, by the uuid of their
			// lines (Claude Code 2.1.358, live, parity run
			// autocompact/kept: the call, its result and the reminder
			// after it).
			anchor := ccUUID(item.ID)
			meta["preserved_segment"] = map[string]any{"head_uuid": kept[0], "anchor_uuid": anchor, "tail_uuid": kept[len(kept)-1]}
			meta["preserved_messages"] = map[string]any{"anchor_uuid": anchor, "uuids": kept, "all_uuids": kept}
		}
		boundary := map[string]any{"type": "system", "subtype": "compact_boundary", "session_id": r.sid,
			"uuid": ccUUID(r.sid, p.TurnID, "auto-boundary", at), "written_at": at, "compact_metadata": meta}
		if parent != "" {
			boundary["logical_parent_uuid"] = ccUUID(parent)
		}
		r.emit(boundary)
		if item != nil {
			var cc compactionContent
			_ = json.Unmarshal(item.Content, &cc)
			r.emit(map[string]any{"type": "user", "message": map[string]any{"role": "user",
				"content": []any{map[string]any{"type": "text", "text": cc.text()}}},
				"session_id": r.sid, "parent_tool_use_id": nil, "uuid": ccUUID(item.ID), "timestamp": ccTime(item.CreatedAt),
				"isSynthetic": true})
		}
	case "provider.retrying":
		if r.sdk.interrupting() {
			return // the request the interrupt cut off: no retry follows
		}
		var p struct {
			Attempt int    `json:"attempt"`
			Max     int    `json:"max_attempts"`
			DelayMs int64  `json:"delay_ms"`
			Kind    string `json:"kind"`
			Error   string `json:"error"`
			Status  int    `json:"status"`
		}
		if e.Decode(&p) != nil {
			return
		}
		// Claude Code counts retries (the first retry is attempt 1 of
		// max_retries 10); sxh-daemon counts attempts (the first retry
		// is attempt 2 of 11).
		msg := map[string]any{"type": "system", "subtype": "api_retry", "attempt": max(p.Attempt-1, 1), "max_retries": max(p.Max-1, 0),
			"retry_delay_ms": p.DelayMs, "error_status": nil, "error": ccRetryError(p.Kind),
			"uuid": ccUUID(r.sid, "retry", fmt.Sprint(p.Attempt), ccTime(e.At())), "session_id": r.sid, "written_at": ccTime(e.At())}
		if p.Status != 0 {
			msg["error_status"] = p.Status
		}
		r.emit(msg)
	case "hook.executed":
		r.ccHook(e)
	case "hook.progress":
		r.ccHookProgress(e)
	case goals.EventStopOverridden:
		r.ccStopOverridden(e)
	default:
		if e.Type == "subagent.started" || e.Type == "subagent.completed" {
			c.countSubagent(s, e)
		}
		r.ccTask(s, e)
	}
}

// timings notes when the turn's first model call began and when its
// first content arrived.
func (c *ccOut) timings(e state.Event, turnID string) {
	// A stored event carries the time it was made: the times of a turn
	// read from behind (a scheduled fire, a turn the queue carried) are
	// the turn's, not those of the reading.
	now := time.Now()
	if at := e.At(); e.Sequence > 0 && !at.IsZero() && at.Before(now) {
		now = at
	}
	switch e.Type {
	case "turn.started", "agent.started", "provider.retrying":
		if e.Type == "turn.started" && turnID != "" && !c.turnStart.IsZero() && now.Before(c.turnStart) {
			var p struct {
				TurnID string `json:"turn_id"`
			}
			if e.Decode(&p) == nil && p.TurnID == turnID {
				c.turnStart = now // it began before the run followed it
			}
		}
		if c.firstRequest.IsZero() {
			c.firstRequest = now
		}
	case "agent.thinking":
		var p struct {
			TurnID string `json:"turn_id"`
		}
		if e.Decode(&p) != nil || (turnID != "" && p.TurnID != turnID) {
			return
		}
		now := time.Now()
		if c.thinkStart.IsZero() {
			c.thinkStart = now
		}
		c.thinkEnd = now
	case "message.delta", "message.created":
		if !c.firstContent.IsZero() {
			return
		}
		if e.Type == "message.created" {
			if e.Item == nil || (turnID != "" && e.Item.TurnID != turnID) || e.Item.Type == state.ItemUser || e.Item.Type == state.ItemToolResult {
				return
			}
		}
		c.firstContent = now
		if c.firstRequest.IsZero() {
			c.firstRequest = c.firstContent
		}
	}
}

// uuids is the turn's user_message_uuids: every message it answers.
func (c *ccOut) uuids() []string {
	if len(c.userUUIDs) > 0 {
		return append([]string(nil), c.userUUIDs...)
	}
	if c.userUUID == "" {
		return nil
	}
	return []string{c.userUUID}
}

// noteBegun adds a response's message id to the turn's
// begun_message_ids, once.
func (c *ccOut) noteBegun(id string) {
	if id == "" {
		return
	}
	for _, have := range c.begun {
		if have == id {
			return
		}
	}
	c.begun = append(c.begun, id)
}

// ccEarlyRequest is a model.requesting event of a turn that is not the
// run's yet.
type ccEarlyRequest struct {
	turn string
	e    state.Event
}

// requestingOf reads a model.requesting event: its iteration, and
// whether it is of the turn's own conversation.
func requestingOf(e state.Event, turnID string) (int, bool) {
	if e.Type != "model.requesting" {
		return 0, false
	}
	var p struct {
		TurnID    string `json:"turn_id"`
		Iteration int    `json:"iteration"`
	}
	if e.Decode(&p) != nil || (turnID != "" && p.TurnID != turnID) {
		return 0, false
	}
	return p.Iteration, true
}

// ccRequesting writes system/status "requesting" (partial messages
// only), with the uuids of the SDK host's messages the request answers.
func (r headlessRun) ccRequesting(e state.Event) {
	c := r.cc
	if c == nil || !r.partial {
		return
	}
	c.requestings++
	msg := map[string]any{"type": "system", "subtype": "status", "status": "requesting", "session_id": r.sid,
		"uuid": ccUUID(r.sid, "requesting", fmt.Sprint(e.Sequence, "/", c.requestings))}
	if ids := c.uuids(); len(ids) > 0 {
		msg["user_message_uuids"] = ids
	}
	msg["written_at"] = ccTime(e.At())
	r.emit(msg)
}

// alwaysHookEvents are the hook events Claude Code streams without
// --include-hook-events.
var alwaysHookEvents = map[string]bool{"SessionStart": true, "Setup": true}

// ccHook writes hook_started and hook_response for one hook run (sxh's
// hook.executed arrives when the hook finished).
func (r headlessRun) ccHook(e state.Event) {
	var p struct {
		Event    string `json:"event"`
		Matcher  string `json:"matcher"`
		Command  string `json:"command"`
		ExitCode int    `json:"exit_code"`
		Blocked  bool   `json:"blocked"`
		TimedOut bool   `json:"timed_out"`
		Message  string `json:"message"`
		Stdout   string `json:"stdout"`
		Stderr   string `json:"stderr"`
		Tool     string `json:"tool"`
		TurnID   string `json:"turn_id"`
		CallID   string `json:"call_id"`
		Hook     string `json:"hook"`
		// NoVerdict: the hook did not check the call, which went on.
		NoVerdict bool `json:"no_verdict"`
		// Background: the hook ran in the background. Claude Code
		// 2.1.358 writes no informational line for what it says (live,
		// parity run oddhooks/pre-async-slow).
		Background bool `json:"background"`
		// Stopped: continue: false; SystemMessage: systemMessage.
		Stopped       bool   `json:"stopped"`
		SystemMessage string `json:"system_message"`
	}
	if e.Decode(&p) != nil || p.Event == "" {
		return
	}
	// Claude Code 2.1.358 (live, parity scenario oddhooks): what a hook
	// says, a run it ended, a Stop hook that failed.
	// What a SessionStart or Setup hook says is not written: the hook
	// ran before the conversation, and its hook_response carries the
	// answer (2.1.358, live, parity runs oddhooks/start-ctx and
	// setup-sys; the line would also put the init before the hook's
	// response).
	if p.SystemMessage != "" && !alwaysHookEvents[p.Event] && !p.Background {
		who := p.Event
		if p.Tool != "" {
			who += ":" + p.Tool
		}
		r.emit(map[string]any{"type": "system", "subtype": "informational", "content": who + " says: " + p.SystemMessage, "level": "notice",
			"uuid": ccUUID(r.sid, "hook-says", fmt.Sprint(e.Sequence)), "session_id": r.sid, "written_at": ccTime(time.Now())})
	}
	if p.Stopped {
		switch p.Event {
		case "Stop":
			r.cc.hookStopped = "stop_hook_prevented"
		case "PreToolUse", "PostToolUse", "PostToolBatch":
			r.cc.hookStopped = "hook_stopped"
		}
	}
	if p.Event == "Stop" && !p.Stopped && !p.Blocked && (p.ExitCode != 0 || p.TimedOut) {
		r.ccStopHookProblem() // a blocking one: with its feedback (ccStopFeedback)
	}
	if key := p.Matcher + "\x00" + p.Hook; p.NoVerdict && !r.cc.noVerdict[key] {
		// Once per hook of the session (Claude Code 2.1.354).
		if r.cc.noVerdict == nil {
			r.cc.noVerdict = map[string]bool{}
		}
		r.cc.noVerdict[key] = true
		text := "A hook gave no usable answer, so it didn't check this action."
		if p.TimedOut {
			text = "A hook didn't answer in time, so it didn't check this action."
		}
		r.emit(map[string]any{"type": "system", "subtype": "informational", "content": text, "level": "warning", "tag": "hook_no_verdict",
			"hook_no_verdict": map[string]any{"hook_event": p.Event, "tool_use_id": p.CallID, "timed_out": p.TimedOut},
			"uuid":            ccUUID(r.sid, "hook-no-verdict", fmt.Sprint(e.Sequence)), "session_id": r.sid, "written_at": ccTime(time.Now())})
	}
	if !r.hookEvents && !alwaysHookEvents[p.Event] {
		return
	}
	name := p.Event
	switch {
	case p.Tool != "":
		name += ":" + p.Tool
	case p.Matcher != "" && p.Matcher != "*":
		name += ":" + p.Matcher
	case p.Event == "SessionStart":
		name += ":" + r.startSource()
	case p.Event == "Setup" && r.setupTrigger != "":
		name += ":" + r.setupTrigger
	}
	key := hookKey(p.Event, p.TurnID, p.Tool)
	id, open := r.cc.hooksOpen[key]
	if open {
		// hook_started was written when the hook began (hook.progress).
		delete(r.cc.hooksOpen, key)
	} else {
		r.cc.hookN++
		id = ccUUID(r.sid, "hook", fmt.Sprint(e.Sequence), fmt.Sprint(r.cc.hookN), p.Event, p.Command)
		r.emit(map[string]any{"type": "system", "subtype": "hook_started", "hook_id": id, "hook_name": name, "hook_event": p.Event,
			"uuid": ccUUID(id, "started"), "session_id": r.sid, "written_at": ccTime(time.Now())})
	}
	outcome := "success"
	switch {
	case p.TimedOut:
		outcome = "cancelled"
	case p.ExitCode != 0 || p.Blocked:
		outcome = "error"
	}
	stderr := p.Stderr
	if stderr == "" && outcome != "success" {
		stderr = p.Message
	}
	r.emit(map[string]any{"type": "system", "subtype": "hook_response", "hook_id": id, "hook_name": name, "hook_event": p.Event,
		"output": p.Stdout + stderr, "stdout": p.Stdout, "stderr": stderr, "exit_code": p.ExitCode, "outcome": outcome,
		"uuid": ccUUID(id, "response"), "session_id": r.sid, "written_at": ccTime(time.Now())})
}

// ccHookProgress follows a hook while it runs (with
// --include-hook-events, or for SessionStart and Setup): the first
// hook.progress of a hook writes its hook_started; the hook's
// hook.executed then writes hook_response with the same hook_id.
func (r headlessRun) ccHookProgress(e state.Event) {
	var p struct {
		Event   string `json:"event"`
		State   string `json:"state"`
		Status  string `json:"status"`
		TurnID  string `json:"turn_id"`
		Tool    string `json:"tool"`
		Elapsed int64  `json:"elapsed_ms"`
	}
	if e.Decode(&p) != nil || p.Event == "" || p.State != "running" {
		return
	}
	if !r.hookEvents && !alwaysHookEvents[p.Event] {
		return
	}
	name := p.Event
	if p.Tool != "" {
		name += ":" + p.Tool
	} else if p.Event == "SessionStart" {
		name += ":" + r.startSource()
	}
	key := hookKey(p.Event, p.TurnID, p.Tool)
	id, open := r.cc.hooksOpen[key]
	if !open {
		r.cc.hookN++
		id = ccUUID(r.sid, "hook", fmt.Sprint(e.Sequence), fmt.Sprint(r.cc.hookN), p.Event, p.TurnID, p.Tool)
		if r.cc.hooksOpen == nil {
			r.cc.hooksOpen = map[string]string{}
		}
		r.cc.hooksOpen[key] = id
		r.emit(map[string]any{"type": "system", "subtype": "hook_started", "hook_id": id, "hook_name": name, "hook_event": p.Event,
			"uuid": ccUUID(id, "started"), "session_id": r.sid, "written_at": ccTime(time.Now())})
	}
	// No hook_progress: Claude Code's carries what the hook has written
	// so far, and it writes none for a hook that has written nothing
	// (2.1.358, live, parity runs oddhooks/payloads and start-matcher);
	// the daemon's hook.progress has the status text only.
}

// ccDenied records a call nobody allowed (a denied or expired prompt, a
// deny rule, the auto mode classifier) and writes permission_denied.
func (r headlessRun) ccDenied(s *state.Session, callID, tool, message string, e state.Event) {
	c := r.cc
	if callID == "" || c.denied[callID] {
		return
	}
	if tool == sandboxNetworkTool {
		// A host the sandbox's proxy refused: the Bash call ran, and
		// Claude Code 2.1.351 records no denial for it (live: no
		// permission_denied line, permission_denials empty; the result
		// carries the <sandbox_violations> block).
		return
	}
	c.denied[callID] = true
	call := c.calls[callID]
	if call.name == "" {
		if it := s.ToolCallItem(callID); it != nil {
			_, call.name, call.input = it.ToolCall()
		}
	}
	if call.name == "" {
		call.name = tool
	}
	if len(call.input) == 0 {
		call.input = json.RawMessage(`{}`)
	}
	c.denials = append(c.denials, ccDenial{ToolName: call.name, ToolUseID: callID, ToolInput: call.input})
	// The message is what the model reads: the call's error result,
	// which follows (ccItem writes the line before it).
	c.pendingDenied[callID] = ccPendingDenial{tool: call.name, reason: message}
}

// ccChildDenied records a subagent's denied call (childDenials) in the
// result's permission_denials and writes its permission_denied, with the
// subagent's agent_id, before the call's result (message is the result's
// text).
func (r headlessRun) ccChildDenied(cs *state.Session, child, callID string, d ccPendingDenial, message string) {
	c := r.cc
	if c.denied[callID] {
		return
	}
	c.denied[callID] = true
	name, input := d.tool, json.RawMessage(`{}`)
	if it := cs.ToolCallItem(callID); it != nil {
		if _, n, in := it.ToolCall(); n != "" {
			name, input = n, in
		}
	}
	if name == "Edit" && editInputComplete(input) {
		// Claude Code's normalized Edit input, as in the agent's
		// tool_use (2.1.358, live, oddrefuse/sub-pp).
		input = withDefault(input, "replace_all", false)
	}
	c.subDenials = append(c.subDenials, ccDenial{ToolName: name, ToolUseID: callID, ToolInput: input})
	if message == "" {
		message = d.reason
	}
	line := map[string]any{"type": "system", "subtype": "permission_denied", "tool_name": name, "tool_use_id": callID, "agent_id": child,
		"message": message, "uuid": ccUUID(r.sid, "denied", callID), "session_id": r.sid, "written_at": ccTime(time.Now())}
	if t := ccDeniedReasonType(message); t != "" {
		line["decision_reason_type"] = t
		if why := ccDeniedReason(message, t); why != "" {
			line["decision_reason"] = why
		}
	}
	if why := ccOutsideReason(message, d.reason, r.workspace); why != "" {
		line["decision_reason_type"], line["decision_reason"] = "workingDir", why
	}
	if why := ccWorktreeReason(name, message, d.reason); why != "" {
		line["decision_reason_type"], line["decision_reason"] = "safetyCheck", why
	}
	r.emit(line)
}

// ccFlushDenied writes permission_denied for a denied call: before its
// tool result (message is the result's text), or at the end of the turn
// for a call that got none.
func (r headlessRun) ccFlushDenied(callID, message string) {
	p, ok := r.cc.pendingDenied[callID]
	if !ok {
		return
	}
	delete(r.cc.pendingDenied, callID)
	if message == "" {
		message = p.reason
	}
	if hookErrorLead(message) != "" {
		// Claude Code 2.1.358 (live, parity runs oddhooks/pre-deny,
		// pre-exit2): a call a PreToolUse hook refused has no
		// permission_denied line; its tool_result_meta names the hook.
		return
	}
	// The hint about xargs after the part that needs approval is the
	// model's alone: the line has the sentence before it (Claude Code
	// 2.1.358, live, parity run oddguard/prefix).
	if lead, _, ok := strings.Cut(message, "\n\nPermission rules already allow "); ok && strings.HasPrefix(lead, "This Bash command contains multiple operations. ") {
		message = lead
	}
	line := map[string]any{"type": "system", "subtype": "permission_denied", "tool_name": p.tool, "tool_use_id": callID,
		"message": message, "uuid": ccUUID(r.sid, "denied", callID), "session_id": r.sid, "written_at": ccTime(time.Now())}
	if t := ccDeniedReasonType(message); t != "" {
		line["decision_reason_type"] = t
		if why := ccDeniedReason(message, t); why != "" {
			line["decision_reason"] = why
		}
	}
	if why := ccOutsideReason(message, p.reason, r.folder()); why != "" {
		line["decision_reason_type"], line["decision_reason"] = "workingDir", why
	}
	if why := ccWorktreeReason(p.tool, message, p.reason); why != "" {
		line["decision_reason_type"], line["decision_reason"] = "safetyCheck", why
	}
	if p.hookAsk != "" {
		// A PreToolUse hook's "ask" nobody could answer (live 2.1.358,
		// oddhooks/pre-ask).
		line["decision_reason_type"], line["decision_reason"] = "hook", p.hookAsk
	}
	r.emit(line)
}

// worktreePathRefusal reports the two refusals of an EnterWorktree
// `path` that Claude Code 2.1.358 makes in its permission check (live,
// 2026-12-30): they have a permission_denied line of type "other",
// though the results' permission_denials do not list them, and a
// tool_result_meta that says "invalid_input".
func worktreePathRefusal(out string) bool {
	switch toolUseErrorText(out) {
	case out:
		return false
	case "Cannot enter worktree: the current directory is not in a git repository.",
		"Cannot enter worktree: an agent can only switch to an existing one under .sxh-worktrees/ of this repository. Work there by full path instead.":
		return true
	}
	return false
}

// ccWorktreeDenied writes the permission_denied line of such a refusal;
// child is the subagent that made the call ("": the main conversation).
func (r headlessRun) ccWorktreeDenied(callID, child, message string) {
	line := map[string]any{"type": "system", "subtype": "permission_denied", "tool_name": "EnterWorktree", "tool_use_id": callID,
		"decision_reason_type": "other", "decision_reason": message,
		"message": message, "uuid": ccUUID(r.sid, "denied", callID), "session_id": r.sid, "written_at": ccTime(time.Now())}
	if child != "" {
		line["agent_id"] = child
	}
	r.emit(line)
}

// ccWorktreeReason is the decision_reason of a refused EnterWorktree
// call that would have asked, type "safetyCheck" (Claude Code 2.1.358,
// live, 2026-12-30): why the daemon asked, while the message is the
// question; "" for another refusal.
func ccWorktreeReason(tool, message, reason string) string {
	if tool != "EnterWorktree" || !strings.Contains(message, `Enter the worktree at "`) || !strings.Contains(reason, "permission-root relocation to ") {
		return ""
	}
	return reason
}

// hookNoStderr stands in for the stderr of a hook that wrote none.
const hookNoStderr = "No stderr output"

// hookErrorLead is the "<Event>:<Tool> hook error: " start of a
// refusal a hook made, "" for any other text.
func hookErrorLead(message string) string {
	i := strings.Index(message, " hook error: ")
	if i <= 0 || strings.ContainsAny(message[:i], " \n") || !strings.Contains(message[:i], ":") {
		return ""
	}
	return message[:i+len(" hook error: ")]
}

// ccDeniedReasonType is the decision_reason_type of a permission_denied
// line, "" where Claude Code 2.1.351 gives none (live, sandbox runs):
// "sandboxOverride" for a call that sets dangerouslyDisableSandbox,
// "other" for a command refused for a variable it expands (sbx9/both,
// sbx10/status).
func ccDeniedReasonType(message string) string {
	switch {
	case message == sandboxOverrideReason:
		return "sandboxOverride"
	case noSurfaceReason(message) != "":
		// Nobody is asked (2.1.358, live, parity scenario oddrefuse).
		return "asyncAgent"
	case dontAskRefusal(message):
		return "mode" // refused by dontAsk mode (live, sandbox/dis-dontask)
	case ccSafetyWarning(message) != "":
		// A removal that cannot be checked (2.1.358, live, parity run
		// oddguard).
		return "safetyCheck"
	case message == "Parse error", ccTargetReason(message) != "",
		strings.HasPrefix(message, "find with '") && strings.HasSuffix(message, " so a general rule for find doesn't cover it"):
		return "other" // same run
	case strings.HasSuffix(message, " can't be checked before it runs"), message == "This command requires approval",
		strings.HasPrefix(message, "Refusing to write ") && strings.Contains(message, " it is a symbolic link."):
		// 2.1.358 (live, full parity run of 2026-12-29: oddkinds,
		// oddbash, oddedit): a variable, a brace pattern, a group, quoted
		// text; the one-operation sentence; a write through a link.
		return "other"
	case strings.HasPrefix(message, "This Bash command contains multiple operations. "):
		return "subcommandResults"
	case strings.HasPrefix(message, "This command uses `&` to keep running in the background, "),
		strings.Contains(message, " requested permissions to edit ") && strings.HasSuffix(message, " which is a sensitive file."):
		return "safetyCheck"
	case strings.Contains(message, " resolves through a symlink to ") && strings.HasSuffix(message, ", which is outside the allowed working directories"):
		// A shell command's write through a link (2.1.358, live, parity
		// run oddwt/session).
		return "safetyCheck"
	}
	return ""
}

// noSurfaceLead starts the refusal of a call that would have asked
// where nothing asks: permissions.denyInsteadOfPrompting, with or
// without somebody who could answer (tools.NoPromptPrefix).
const noSurfaceLead = "Permission for this tool use was denied. It requires approval, and this session has no approval surface"

// childDeniedAdvice follows "Permission to use <Tool> has been denied."
// in the refusal a background subagent or teammate of a print run gets
// (tools.ChildDenied).
const childDeniedAdvice = "IMPORTANT: You *may* attempt to accomplish this action using other tools that might naturally be used to accomplish this goal, e.g. using head instead of cat. But you *should not* attempt to work around this denial in malicious ways, e.g. do not use your ability to run tests to execute non-test actions. You should only try to work around this restriction in reasonable ways that do not attempt to bypass the intent behind this denial. If you believe this capability is essential to complete the user's request, STOP and explain to the user what you were trying to do and why you need this permission. Let the user decide how to proceed."

// noSurfaceAdvice is the part of such a refusal that Claude Code
// 2.1.358's tool_result_meta gives as denial_words.advice: the lead of
// the setting's refusal, the advice of a child's; "" for another text
// (live, parity scenario oddrefuse).
func noSurfaceAdvice(message string) string {
	switch {
	case strings.HasPrefix(message, noSurfaceLead):
		return noSurfaceLead
	case strings.HasPrefix(message, "Permission to use ") && strings.HasSuffix(message, " has been denied. "+childDeniedAdvice):
		return childDeniedAdvice
	}
	return ""
}

// noSurfaceReason is the decision_reason of such a refusal, type
// "asyncAgent" (same runs); "" for another text.
func noSurfaceReason(message string) string {
	switch noSurfaceAdvice(message) {
	case noSurfaceLead:
		return "no approval surface in this session; permission request denied automatically"
	case childDeniedAdvice:
		return "Permission prompts are not available in this context"
	}
	return ""
}

// folder is the folder the session works in now: that of its launch
// until it enters a worktree (oddwt/session).
func (r headlessRun) folder() string {
	if r.cc != nil && r.cc.sess != nil {
		if ws := r.cc.sess.Info().WorkspacePath; ws != "" {
			return ws
		}
	}
	return r.workspace
}

// ccOutsideReason is the decision_reason of a refused read or write of a
// file outside the working folders, type "workingDir" (Claude Code
// 2.1.358, live, probe oddcount/main of round 7, in the default and
// acceptEdits modes; an agent's too, parity run oddprog); "" for another
// text. reason is why the daemon asked: an edit in the folder ws is
// refused in the same words because no mode or rule allows it, or
// because the file is a settings file.
func ccOutsideReason(message, reason, ws string) string {
	if message != reason {
		return ""
	}
	for _, verb := range []string{"read from ", "write to "} {
		p, ok := strings.CutPrefix(message, "sxh requested permissions to "+verb)
		p, _, cut := strings.Cut(p, ", but you haven't granted it yet.")
		if ok && cut && p != ws && !strings.HasPrefix(p, strings.TrimSuffix(ws, "/")+"/") {
			return "Path is outside allowed working directories"
		}
	}
	return ""
}

// ccDeniedReason is the decision_reason beside decision_reason_type t:
// the message itself for "other" and "safetyCheck" (a write through a
// link has its own words), none for the other types (Claude Code
// 2.1.358, same runs).
func ccDeniedReason(message, t string) string {
	switch {
	case t == "asyncAgent":
		return noSurfaceReason(message)
	case t != "other" && t != "safetyCheck":
		return ""
	case strings.HasPrefix(message, "Refusing to write "):
		return "Write target is a symbolic link"
	case ccSafetyWarning(message) != "":
		return ccSafetyWarning(message)
	case ccTargetReason(message) != "":
		return ccTargetReason(message)
	}
	return message
}

// ccSafetyWarning is the decision_reason of a refusal made for a
// removal that cannot be checked, "" for any other message: the
// warning line of its prompt, not the message (Claude Code 2.1.358,
// live, parity run oddguard; the daemon's texts are in
// internal/permissions/unreadable.go).
func ccSafetyWarning(message string) string {
	switch {
	case strings.HasPrefix(message, "Dangerous rm operation detected: the target is the output of a command substitution "):
		return "Dangerous rm operation on statically-unresolvable target: command substitution output"
	case strings.HasPrefix(message, "sxh can't be sure it read this command the way the shell will, so it can't rule out a dangerous removal. This requires explicit approval."):
		return "sxh can't be sure it read this command the way the shell will, so it can't rule out a dangerous removal. Read the command, and don't go ahead if you can't tell what it does."
	case strings.HasPrefix(message, "This command could not be checked for dangerous rm operations: "):
		return "Dangerous rm operation not ruled out — the shell may read this command differently than it was parsed"
	}
	// The removal of a critical path (OWN-139, live, 2026-12-30).
	for _, prog := range []string{"rm", "rmdir"} {
		rest, ok := strings.CutPrefix(message, "Dangerous "+prog+" operation detected: '")
		if !ok {
			continue
		}
		on := "Dangerous " + prog + " operation on "
		for _, k := range []struct{ says, warns string }{
			{"'\n\nThis command would remove a workspace directory (", "working directory or its ancestor: "},
			{"'\n\nThis command would remove a critical system directory. ", "critical path: "},
			{"'\n\nThis command's removal target cannot be statically resolved to a directory. ", "statically-unresolvable target: "},
		} {
			if p, _, ok := strings.Cut(rest, k.says); ok {
				return on + k.warns + p
			}
		}
		if arg, _, ok := strings.Cut(rest, "'\n\nsxh can't follow the directory changes in this command, "); ok {
			return on + "'" + arg + "': sxh can't follow the directory changes in this command, so it can't tell what that would remove"
		}
	}
	return ""
}

// ccTargetReason is the decision_reason beside "rm target contains
// command-substitution or untracked-variable output — …" (same run).
func ccTargetReason(message string) string {
	name, ok := strings.CutSuffix(message, " target contains command-substitution or untracked-variable output — the path is runtime-determined and cannot be validated")
	if !ok || name == "" || strings.ContainsAny(name, " \n") {
		return ""
	}
	return "The files " + name + " may change or delete aren't known until it runs"
}

// ccReadReason is the permission_decision reason_type of a read-only
// tool's call that ran: "mode" for a read the mode lets run, "rule" for
// one an allow rule names (Claude Code 2.1.351, live: a Read outside the
// working directory with --allowedTools Bash,Read; sxh said "mode").
// Bypass mode was not observed with a rule: it keeps "mode".
func ccReadReason(mode string, content json.RawMessage) string {
	var by struct {
		AllowedBy string `json:"allowed_by"`
	}
	_ = json.Unmarshal(content, &by)
	if by.AllowedBy == "rule" && mode != "bypassPermissions" {
		return "rule"
	}
	return "mode"
}

// dontAskRefusal reports whether message is the refusal of a call that
// dontAsk mode would have asked about ("Permission to use Bash has been
// denied because sxh is running in don't ask mode. IMPORTANT: …",
// permissions.DontAskDenied).
func dontAskRefusal(message string) bool {
	return strings.HasPrefix(message, "Permission to use ") && strings.Contains(message, " is running in don't ask mode. IMPORTANT: ")
}

// ccErrorMeta adds what Claude Code 2.1.358's tool_result_meta says of
// a call that failed (live, parity runs oddread, oddedit, oddsearch and
// oddtools):
//   - input_invalid and the remedy advice_to_claude for an input the
//     schema refuses (a tool whose schema was not loaded: the remedy
//     alone; Grep's own list of issues: input_invalid alone);
//   - file_refusal, the reason a file tool gave up, with the number of
//     matches for a repeated old_string;
//   - permission_decision for a call that was allowed, ran and failed
//     (a refusal made before the permission check has none).
func ccErrorMeta(meta map[string]any, name, out, mode string, content json.RawMessage) {
	text := toolUseErrorText(out)
	validation := strings.HasPrefix(out, "<tool_use_error>")
	refusal := func(reason string) map[string]any {
		r := map[string]any{"reason": reason}
		meta["file_refusal"] = r
		return r
	}
	switch {
	case strings.HasPrefix(text, "InputValidationError: "):
		if !strings.Contains(text, "This tool's schema was not sent to the API") {
			meta["input_invalid"] = true
		}
		if !strings.HasPrefix(text, "InputValidationError: [") {
			meta["remedy"] = map[string]any{"kind": "advice_to_claude"}
		}
		return
	case meta["call_ended"] != nil:
		return
	}
	switch name {
	case "Edit":
		switch {
		case strings.HasPrefix(text, "String to replace not found in file."):
			refusal("text_not_found")
		case strings.HasPrefix(text, "File does not exist."):
			refusal("file_not_found")
		case strings.HasPrefix(text, "No changes to make:"):
			refusal("no_change")
		case strings.HasPrefix(text, "Found ") && strings.Contains(text, " matches of the string to replace"):
			r := refusal("text_repeated")
			if n, err := strconv.Atoi(strings.Fields(text)[1]); err == nil {
				r["matches"] = n
			}
		case strings.HasPrefix(text, "File has not been read yet."):
			refusal("not_read")
		}
	case "Write", "NotebookEdit":
		if strings.HasPrefix(text, "File has not been read yet.") {
			refusal("not_read")
		}
	case "Read":
		switch {
		case strings.HasPrefix(text, "File does not exist."):
			refusal("file_not_found")
		case strings.HasPrefix(text, "EISDIR: "):
			refusal("is_folder")
		case strings.HasPrefix(text, "File content (") && strings.Contains(text, ") exceeds maximum allowed tokens ("),
			strings.HasPrefix(text, "The requested line range contains over "):
			// The lines asked for are over the token limit, or over
			// the size a range may have (live 2.1.358, parity runs
			// readbig and oddread2).
			refusal("part_too_large")
		case strings.HasPrefix(text, "File content (") && strings.Contains(text, ") exceeds maximum allowed size ("):
			// The file is over the size limit: its size in bytes.
			r := refusal("too_large")
			var c struct {
				Read struct {
					Bytes *int64 `json:"file_bytes"`
				} `json:"read"`
			}
			if json.Unmarshal(content, &c) == nil && c.Read.Bytes != nil {
				r["bytes"] = *c.Read.Bytes
			}
		}
	case "ExitWorktree":
		// Live 2.1.358, parity run oddwt.
		if strings.HasPrefix(text, "No-op: there is no active EnterWorktree session to exit.") {
			refusal("no_worktree")
		}
	case "Grep":
		if strings.HasPrefix(text, "Path does not exist: ") {
			refusal("path_not_found")
		}
	case "Glob":
		if strings.HasPrefix(text, "Directory does not exist: ") {
			refusal("folder_not_found")
		}
	}
	if validation || meta["permission_decision"] != nil {
		return
	}
	// An error without the tags comes from the tool's run, after the
	// permission check let it through.
	decision := ccAcceptDecision(mode, content)
	if readOnlyTool(name) && decision["source"] != "hook" {
		decision["reason_type"] = ccReadReason(mode, content)
	}
	if (name == "ToolSearch" || name == "SendMessage" || name == "Agent" || name == "Task") && !ccAllowedByRule(content) {
		delete(decision, "reason_type")
	}
	ccWorktreeDecision(name, decision, content)
	meta["permission_decision"] = decision
}

// ccAcceptDecision is the permission_decision of a Bash call that ran:
// by the mode outside the default one, else by a rule, or as its result
// data says (allowed_by).
func ccAcceptDecision(mode string, content json.RawMessage) map[string]any {
	reason := "rule"
	var by struct {
		AllowedBy string `json:"allowed_by"`
	}
	_ = json.Unmarshal(content, &by)
	if by.AllowedBy == "hook" {
		// A PreToolUse hook allowed the call (live 2.1.358, parity runs
		// oddhooks/pre-updated and pre-legacy-approve).
		return map[string]any{"decision": "accept", "source": "hook", "reason_type": "hook"}
	}
	switch {
	case by.AllowedBy == "sandbox":
		// sandbox.autoAllowBashIfSandboxed, in dontAsk mode too (live).
		reason = "other"
	case (mode == "acceptEdits" || mode == "dontAsk") && by.AllowedBy != "":
		// A rule, or a command read as harmless, not the mode (live
		// 2.1.358, parity run oddprog: a Skill, an MCP call and a
		// Monitor of an acceptEdits run).
		if by.AllowedBy != "rule" {
			reason = "subcommandResults"
		}
	case mode != "default" && mode != "":
		reason = "mode"
	case by.AllowedBy == "read_only", by.AllowedBy == "rule_parts":
		// Read-only commands, or a line of several commands each with
		// a rule of its own (live 2.1.358, parity run oddbg3).
		reason = "subcommandResults"
	}
	return map[string]any{"decision": "accept", "source": "config", "reason_type": reason}
}

// ccAllowedByRule reports whether an allow rule let the call of a
// result item run (feature tool_allowed_rule).
func ccAllowedByRule(content json.RawMessage) bool {
	var c struct {
		Rule string `json:"allowed_rule"`
	}
	_ = json.Unmarshal(content, &c)
	return c.Rule != ""
}

// ccBashDecision is the permission_decision of a Bash call that ran.
// Claude Code 2.1.358 in the default, acceptEdits and dontAsk modes
// (live, parity runs oddguard and oddbg3, and a probe of eight commands
// under exact, prefix and whole-tool rules in the three modes):
//   - "rule" when a rule on the whole tool allows it (Bash, Bash(*)), or
//     a rule that is the command itself (Bash(echo a) for `echo a`);
//   - "subcommandResults" for every other command that ran, which was
//     checked command by command: read-only commands, commands under a
//     rule on a command (Bash(echo *), Bash(echo:*), one command or
//     several), and what acceptEdits lets run without a rule.
//
// In plan mode every command that ran is "subcommandResults", under a
// rule on the whole tool too (same probe). A hook's allow, the
// sandbox's and the other modes (bypass, where "mode" was seen) keep
// ccAcceptDecision's answer.
func ccBashDecision(mode string, content, input json.RawMessage) map[string]any {
	d := ccAcceptDecision(mode, content)
	var c struct {
		By   string `json:"allowed_by"`
		Rule string `json:"allowed_rule"`
	}
	var in struct {
		Command string `json:"command"`
	}
	_ = json.Unmarshal(content, &c)
	_ = json.Unmarshal(input, &in)
	if d["source"] != "config" || c.By == "sandbox" {
		return d
	}
	switch mode {
	case "", "default", "acceptEdits", "dontAsk", "plan":
	case "auto":
		// Auto mode (same kind of probe): "mode" for what its fast
		// path lets run without a rule, and for a rule on the whole
		// tool, which it does not see; otherwise as the other modes.
		if c.By != "read_only" && c.By != "rule_parts" && (c.By != "rule" || !strings.Contains(c.Rule, "(") || strings.HasSuffix(c.Rule, "(*)")) {
			return d
		}
	default:
		return d
	}
	d["reason_type"] = "subcommandResults"
	if c.By == "rule" && mode != "plan" && ccWholeRule(c.Rule, in.Command) {
		d["reason_type"] = "rule"
	}
	return d
}

// ccWholeRule reports whether an allow rule, as written, allows a shell
// command as a whole: a rule on the tool ("Bash", "Bash(*)"; also a
// rule whose text is not known) or the command itself ("Bash(echo a)").
func ccWholeRule(rule, command string) bool {
	_, inner, ok := strings.Cut(rule, "(")
	if !ok {
		return true
	}
	inner = strings.TrimSuffix(inner, ")")
	if inner == "*" || inner == strings.TrimSpace(command) {
		return true
	}
	// The command before its redirection (`echo a > o.txt` under
	// Bash(echo a) in acceptEdits: live).
	words := strings.Fields(command)
	for i, w := range words {
		if strings.HasPrefix(strings.TrimLeft(w, "0123456789&"), ">") {
			return i > 0 && inner == strings.Join(words[:i], " ")
		}
	}
	return false
}

// ccItem writes one conversation item as Claude Code's message. parent
// is the tool_use id of the Agent call for a subagent's item (nil for
// the main thread).
func (r headlessRun) ccItem(it *state.Item, parent any) {
	c := r.cc
	if c == nil || c.written[it.ID] {
		return
	}
	base := func(typ string, message map[string]any) map[string]any {
		m := map[string]any{"type": typ, "message": message, "parent_tool_use_id": parent, "session_id": r.sid,
			"uuid": ccUUID(it.ID), "timestamp": ccTime(it.CreatedAt)}
		if p, ok := parent.(string); ok {
			if sub, ok := c.subInfo[p]; ok {
				m["agent_id"] = sub.agentID
				if sub.typ != "" {
					m["subagent_type"] = sub.typ
				}
				if sub.desc != "" {
					m["task_description"] = sub.desc
				}
			}
		}
		return m
	}
	assistant := func(id string, block map[string]any) map[string]any {
		usage := c.lastUsage
		if usage == nil || parent != nil {
			usage = map[string]any{"input_tokens": 0, "output_tokens": 0}
		}
		if id == "" {
			id = it.ID
		}
		// The provider's message and request ids (item_api_ids): Claude
		// Code's message.id and request_id.
		var api struct {
			MessageID  string           `json:"message_id"`
			RequestID  string           `json:"request_id"`
			StartUsage map[string]int64 `json:"start_usage"`
		}
		_ = json.Unmarshal(it.Content, &api)
		if api.MessageID != "" {
			id = api.MessageID
		}
		// Claude Code writes each assistant message, a subagent's too,
		// with the usage of its message_start, as streamed (2.1.351
		// parity runs: output_tokens 1; feature item_start_usage).
		if u := api.StartUsage; u != nil {
			usage = map[string]any{"input_tokens": u["input_tokens"], "output_tokens": u["output_tokens"],
				"cache_creation_input_tokens": u["cache_creation_input_tokens"], "cache_read_input_tokens": u["cache_read_input_tokens"]}
		}
		m := base("assistant", map[string]any{"id": id, "type": "message", "role": "assistant", "model": c.model,
			"content": []any{block}, "stop_reason": nil, "stop_sequence": nil, "usage": usage, "context_management": nil})
		if api.RequestID != "" {
			m["request_id"] = api.RequestID
		}
		return m
	}
	if it.Type == state.ItemAssistant || it.Type == state.ItemToolCall {
		r.ccThinking(it, parent, assistant)
	}
	switch it.Type {
	case state.ItemAssistant:
		text := it.Text()
		if strings.TrimSpace(text) == "" {
			return
		}
		c.written[it.ID] = true
		m := assistant("", map[string]any{"type": "text", "text": text})
		if model := imagesLeftOutFor(it); model != "" {
			m["images_left_out_for"] = model
		}
		r.emit(m)
		if parent == nil {
			r.ccStreamFlush(false)
		}
	case state.ItemReasoning:
		text := it.ReasoningText()
		if strings.TrimSpace(text) == "" {
			return
		}
		c.written[it.ID] = true
		r.emit(assistant("", map[string]any{"type": "thinking", "thinking": text, "signature": ""}))
		if parent == nil {
			r.ccStreamFlush(false)
		}
	case state.ItemToolCall:
		id, name, args := it.ToolCall()
		if len(args) == 0 {
			args = json.RawMessage(`{}`)
		}
		var resp struct {
			ResponseID string          `json:"response_id"`
			CalledAs   string          `json:"called_as"`
			CalledArgs json.RawMessage `json:"called_arguments"`
			OnlyReads  bool            `json:"only_reads"`
			Name       string          `json:"name"`
			Arguments  json.RawMessage `json:"arguments"`
		}
		_ = json.Unmarshal(it.Content, &resp)
		if resp.CalledAs == "" && resp.Name != "" && resp.Name != name {
			// A name sxh used up to 0.1.34, which the client's state
			// reads as today's (toolnames.Current): the stream shows
			// the call as the model made it (Claude Code 2.1.358 knows
			// no such name: web_fetch stays web_fetch; live, probe al
			// of round 7).
			resp.CalledAs, resp.CalledArgs = resp.Name, resp.Arguments
		}
		c.written[it.ID] = true
		if name == "Edit" && editInputComplete(args) {
			args = withDefault(args, "replace_all", false) // Claude Code's normalized Edit input
		}
		if name == "SendMessage" {
			args = ccSendInput(args)
		}
		if _, seen := c.calls[id]; !seen && parent == nil {
			c.mainCalls = append(c.mainCalls, id)
		}
		c.calls[id] = ccCall{name: name, input: args, onlyReads: resp.OnlyReads}
		block := toolUseAsCalled(id, name, args, resp.CalledAs, resp.CalledArgs)
		streamed := parent == nil && r.ccStreamCall(it.ID, resp.ResponseID, block)
		line := assistant(resp.ResponseID, block)
		called := name
		if resp.CalledAs != "" {
			called = resp.CalledAs
		}
		if c.toolSet == nil && !c.initDone && c.init != nil && r.writesMessages() {
			// The first line of the run: the init message, which is
			// where the session's tools are read, goes before it.
			c.initDone = true
			init := c.init()
			c.init = nil
			r.emit(init)
		}
		if m := ccToolUseMeta(id, called, c.toolSet, c.mcpTools); m != nil {
			line["tool_use_meta"] = []any{m}
		}
		r.emit(line)
		if parent == nil {
			if streamed {
				r.ccStreamCallEnd(it.ID)
			}
			r.ccStreamFlush(false)
			r.sdk.noteCall(id)
		}
	case state.ItemToolResult:
		id, out, isErr := it.ToolResult()
		c.written[it.ID] = true
		if parent == nil {
			r.fgEnd(id, isErr)
			r.ccFlushDenied(id, out)
			c.toolResults++
		}
		worktreeRefused := isErr && worktreePathRefusal(out)
		if worktreeRefused && parent == nil { // a subagent's: forwardItems
			r.ccWorktreeDenied(id, "", toolUseErrorText(out))
		}
		block := map[string]any{"type": "tool_result", "tool_use_id": id, "content": out}
		call := c.calls[id]
		if call.name == "Bash" && !isErr && strings.TrimSpace(out) == "" {
			// What the model is sent for a command that wrote nothing
			// (Claude Code 2.1.358, live, parity runs oddbg, oddbg5,
			// oddbg7: `python3 -c 1 &`; tool_use_result keeps stdout "").
			block["content"] = "(Bash completed with no output)"
		}
		if isErr && noSuchTool(out) {
			call.missing = true
			c.calls[id] = call
		}
		if (call.name == "Agent" || call.name == "Task") && !isErr {
			// The Agent result is a list of text blocks, as the model is
			// sent it (Claude Code 2.1.351, parity harness
			// agent.stream-json).
			block["content"] = []any{map[string]any{"type": "text", "text": out}}
		}
		result := any(out)
		meta := map[string]any{"id": id}
		var flags struct {
			Refused bool `json:"refused_response"`
		}
		_ = json.Unmarshal(it.Content, &flags)
		refused := flags.Refused
		switch {
		case refused:
			// A call of a response the model's safeguards stopped.
			block["is_error"] = true
			meta["non_execution_kind"] = "cancelled"
		case isErr && c.denied[id]:
			block["is_error"] = true
			result = "Error: " + out
			meta["non_execution_kind"] = "user-rejected"
			meta["permission_decision"] = map[string]any{"decision": "reject", "source": "config"}
			// Claude Code 2.1.351 (parity harness permtool): a refusal
			// of the --permission-prompt-tool is a permission-rule
			// non-execution, its source user_reject, or config with
			// reason_type other for an answer it could not read.
			if dontAskRefusal(out) {
				// Refused by dontAsk mode (Claude Code 2.1.351, live:
				// parity harness sandbox/dis-dontask).
				meta["non_execution_kind"] = "permission-rule"
				meta["refused_by"] = "dont_ask"
				if i := strings.Index(out, " IMPORTANT: "); i >= 0 {
					// What the refusal advises (live 2.1.358, parity
					// runs sandbox/dis-dontask and in-dontask).
					meta["denial_words"] = map[string]any{"advice": out[i+1:]}
				}
				meta["permission_decision"] = map[string]any{"decision": "reject", "source": "config", "reason_type": "mode"}
			}
			if advice := noSurfaceAdvice(out); advice != "" {
				// Nobody is asked: the setting, or a background child
				// of a print run (live 2.1.358, oddrefuse).
				meta["non_execution_kind"] = "permission-rule"
				meta["denial_words"] = map[string]any{"advice": advice}
				meta["permission_decision"] = map[string]any{"decision": "reject", "source": "config", "reason_type": "asyncAgent"}
			}
			if lead := hookErrorLead(out); lead != "" {
				// Refused by a hook (live 2.1.358, oddhooks/pre-deny).
				meta["non_execution_kind"] = "permission-rule"
				meta["refused_by"] = "hook"
				framing := map[string]any{"lead": lead}
				if strings.HasSuffix(out, "]: "+hookNoStderr) {
					// A hook that refused without a word: the text that
					// stands in for it (live 2.1.358,
					// oddhooks/pre-exit2-silent).
					framing["stand_in"] = hookNoStderr
				}
				meta["permission_decision"] = map[string]any{"decision": "reject", "source": "hook", "reason_type": "hook",
					"hook_framing": framing}
			}
			if strings.HasPrefix(out, "Refusing to write ") {
				// A write through a symbolic link, refused by the
				// permission check itself (live 2.1.358, oddedit).
				meta["non_execution_kind"] = "permission-rule"
				meta["permission_decision"] = map[string]any{"decision": "reject", "source": "config", "reason_type": "other"}
			}
			switch c.promptTool[id] {
			case "deny":
				meta["non_execution_kind"] = "permission-rule"
				meta["permission_decision"] = map[string]any{"decision": "reject", "source": "user_reject"}
			case "invalid":
				meta["non_execution_kind"] = "permission-rule"
				meta["permission_decision"] = map[string]any{"decision": "reject", "source": "config", "reason_type": "other"}
			}
		case isErr:
			block["is_error"] = true
			// Claude Code 2.1.351: the text without its <tool_use_error>
			// wrapper (parity harness todo.stream-json).
			result = ccErrorResult(toolUseErrorText(out))
			if s, _ := result.(string); strings.HasPrefix(s, "InputValidationError: [") {
				// The note for a tool whose schema was not loaded is for
				// the model alone (live 2.1.358, oddtools).
				if i := strings.Index(s, "\n]\n\nThis tool's schema was not sent to the API"); i >= 0 {
					result = s[:i+2]
				}
			}
			if issues := ccInputIssues(it.Content); issues != "" {
				// An input the schema refused: the validator's list of
				// issues, where the model reads sentences (Claude Code
				// 2.1.358, live, parity runs oddread, oddbash, oddsearch).
				result = issues
			}
			if worktreeRefused {
				meta["permission_decision"] = map[string]any{"decision": "reject", "source": "invalid_input"}
			}
			if strings.Contains(out, "not available") || strings.Contains(out, "No such tool") {
				meta["call_ended"] = "target_unavailable"
			}
			if call.name == "Bash" && strings.HasPrefix(out, "Exit code ") {
				// A command that ran and failed keeps the decision that
				// let it run (Claude Code 2.1.351, live: sandbox out).
				if d := ccBashDecision(c.mode, it.Content, call.input); d != nil {
					meta["permission_decision"] = d
				}
			}
			ccErrorMeta(meta, call.name, out, c.mode, it.Content)
			if strings.HasPrefix(call.name, "mcp__") {
				ccMCPError(block, meta, &result, it.Content)
			}
		default:
			if call.name == "Bash" || call.name == "Workflow" {
				block["is_error"] = false // Claude Code marks these results
			}
			result = ccToolUseResult(call.name, call.input, out)
			result = ccResultData(call.name, call.input, result, out, it.Content)
			if blocks := ccResultBlocks(call.name, call.input, result, out, c.toolReferences); blocks != nil {
				block["content"] = blocks
			}
			if call.name == "SendMessage" {
				result = ccSendResult(call.input, result, out)
			}
			if strings.HasPrefix(call.name, "mcp__") {
				block["content"], result = ccMCPResult(call.name, out, it.Content)
			}
			if call.name == "Workflow" {
				if res := ccWorkflowResult(out); res != nil {
					result = res
				}
			}
			if call.name == "Monitor" {
				if res := ccMonitorResult(out, it.Content); res != nil {
					result = res
				}
			}
			if call.name == "CronCreate" {
				if res := ccCronResult(it.Content); res != nil {
					result = res
				}
			}
			if res, ok := result.(map[string]any); ok && call.name == "Edit" {
				ccEditPatch(res, it.Content)
			}
			if call.name == "Grep" || call.name == "Glob" {
				if res := ccSearchResult(call.name, call.input, out, it.Content); res != nil {
					result = res
				}
			}
			if res, ok := result.(map[string]any); ok && call.name == "Write" && !strings.HasPrefix(out, "File created successfully") {
				// A Write over a file (Claude Code 2.1.358, live, parity
				// run oddedit): type "update", the file before and the
				// patch.
				res["type"] = "update"
				ccEditPatch(res, it.Content)
			}
			if res, ok := result.(map[string]any); ok && (call.name == "Agent" || call.name == "Task") {
				var a *state.Subagent
				if c.sess != nil {
					a = c.sess.Agents().ForCall(id)
				}
				ccAgentResult(res, a)
				ccAgentTotals(res, it.Content)
				if a != nil && res["status"] == "completed" {
					if path := c.taskState().worktree[a.ChildID]; path != "" {
						res["worktreePath"] = path
					}
				}
			}
			decision := ccAcceptDecision(c.mode, it.Content)
			if call.name == "Bash" {
				decision = ccBashDecision(c.mode, it.Content, call.input)
			}
			if readOnlyTool(call.name) && decision["source"] != "hook" {
				decision["reason_type"] = ccReadReason(c.mode, it.Content)
			}
			if (call.name == "Agent" || call.name == "Task" || call.name == "ToolSearch" || call.name == "SendMessage" || call.name == "MarkChapter") && !ccAllowedByRule(it.Content) {
				// Allowed by the tool itself, no rule or mode (ToolSearch
				// and SendMessage: live 2.1.358, parity run oddtools;
				// MarkChapter: oddcli2/chapters-on). With an allow rule
				// that names the tool the reason is the rule (live,
				// probe sm of round 7: --allowedTools SendMessage).
				delete(decision, "reason_type")
			}
			ccWorktreeDecision(call.name, decision, it.Content)
			if call.name == "CronCreate" && !ccAllowedByRule(it.Content) {
				// live 2.1.358, sdk/cron; "rule" with an allow rule
				// that names the tool (oddend/once).
				delete(decision, "reason_type")
			}
			if call.name == "AskUserQuestion" {
				// The user's answer is the decision (live 2.1.358,
				// sdk/question and sdk/unanswered).
				decision = map[string]any{"decision": "accept", "source": "user_temporary"}
				if parts := ccQuestionParts(out, result); parts != nil {
					meta["parts"] = parts
				}
			}
			if c.promptTool[id] == "allow" {
				// Allowed by the --permission-prompt-tool: Claude Code
				// 2.1.351 records a temporary user decision.
				decision = map[string]any{"decision": "accept", "source": "user_temporary"}
			}
			meta["permission_decision"] = decision
			if call.name == "Grep" || call.name == "Glob" {
				if parts := ccSearchParts(call.name, out); parts != nil {
					meta["parts"] = parts
				}
			}
			if call.name == "Agent" || call.name == "Task" {
				if parts := ccAgentParts(out); parts != nil {
					meta["parts"] = parts
				}
			}
			if call.name == "EnterWorktree" {
				if parts := ccWorktreeParts(out); parts != nil {
					meta["parts"] = parts
				}
			}
			if call.name == "Write" {
				// Claude Code 2.1.358 (live, parity run oddedit): whether
				// the Write made the file or replaced it.
				meta["write_kind"] = "update"
				if strings.HasPrefix(out, "File created successfully") {
					meta["write_kind"] = "create"
				}
			}
		}
		if call.name == "Bash" && !c.denied[id] && strings.HasSuffix(strings.TrimRight(out, "\n"), "</sandbox_violations>") {
			// Claude Code 2.1.351 (live): a result that carries the
			// sandbox's refusals names the remedy.
			meta["remedy"] = map[string]any{"kind": "sandbox_violation"}
		}
		if res, ok := result.(map[string]any); ok {
			for _, k := range []string{"backgroundOutputPath", "outputFile"} {
				if f, _ := res[k].(string); f != "" && c.outputFiles != nil {
					c.outputFiles[id] = f
				}
			}
		}
		if ccInputChanged(it.Content) {
			// A PreToolUse hook changed the input the call ran with
			// (live 2.1.358, oddhooks/pre-updated).
			meta["input_changed"] = true
		}
		msg := base("user", map[string]any{"role": "user", "content": []any{block}})
		// A subagent's result that worked has no tool_use_result
		// (Claude Code 2.1.358, live, parity runs oddagent/bg and fg: Read,
		// Glob, Grep, Bash, Write, Edit, TodoWrite); one that failed
		// has its error text (oddrefuse/sub-pp).
		p, _ := parent.(string)
		// A Skill's has it (oddprog), and a Bash command's without
		// output a short one (2.1.358, live: 113 of 113, and none of the
		// 106 with output).
		res, _ := result.(map[string]any)
		if _, ofAgent := c.subInfo[p]; !ofAgent || p == "" || isErr || call.name == "Skill" {
			msg["tool_use_result"] = result
		} else if _, bg := res["backgroundTaskId"]; call.name == "Bash" && !bg && res["stdout"] == "" && res["isImage"] == false {
			msg["tool_use_result"] = map[string]any{"stdout": "", "stderr": "", "interrupted": false}
		}
		if len(meta) > 1 {
			// An entry that would hold the call's id alone is not
			// written (Claude Code 2.1.358, full parity run of
			// 2026-12-29: none in 964 results, 21 results without the
			// field, each a plain error).
			msg["tool_result_meta"] = []any{meta}
		}
		if refused {
			msg["refusal_retry"] = true
		}
		r.emit(msg)
	case state.ItemUser:
		if parent == nil {
			return // the prompt itself: only --replay-user-messages writes it back
		}
		text := it.Text()
		if strings.TrimSpace(text) == "" {
			return
		}
		c.written[it.ID] = true
		r.emit(base("user", map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": text}}}))
	case state.ItemSystem, "context":
		if r.ccMediaNotice(it, parent) {
			c.written[it.ID] = true
			return
		}
		r.ccNoteItem(it, parent, base)
	}
}

// ccThinking writes the signed thinking of a response before its first
// item (whose content holds it as thinking_replay, feature
// item_thinking_replay), as Claude Code 2.1.351's stream-json does: on
// the main thread a system/thinking_tokens line with the estimate (four
// characters a token), then an assistant message with the thinking
// block, its thinking_duration_ms and thinking_display.
func (r headlessRun) ccThinking(it *state.Item, parent any, assistant func(string, map[string]any) map[string]any) {
	c := r.cc
	key := "thinking\x00" + it.ID
	if c.written[key] {
		return
	}
	var content struct {
		ThinkingReplay *struct {
			Blocks []json.RawMessage `json:"blocks"`
		} `json:"thinking_replay"`
		ResponseID string `json:"response_id"`
	}
	if json.Unmarshal(it.Content, &content) != nil || content.ThinkingReplay == nil {
		return
	}
	c.written[key] = true
	for _, raw := range content.ThinkingReplay.Blocks {
		var b struct {
			Type      string `json:"type"`
			Thinking  string `json:"thinking"`
			Signature string `json:"signature"`
		}
		if json.Unmarshal(raw, &b) != nil || b.Type != "thinking" || strings.TrimSpace(b.Thinking) == "" {
			continue
		}
		if parent == nil {
			delta := (len(b.Thinking) + 3) / 4
			c.thoughtTokens += delta
			r.emit(map[string]any{"type": "system", "subtype": "thinking_tokens", "estimated_tokens": c.thoughtTokens,
				"estimated_tokens_delta": delta, "session_id": r.sid, "uuid": ccUUID(it.ID, "thinking_tokens")})
		}
		id := ""
		if it.Type == state.ItemToolCall {
			id = content.ResponseID
		}
		m := assistant(id, map[string]any{"type": "thinking", "thinking": b.Thinking, "signature": b.Signature})
		m["uuid"] = ccUUID(it.ID, "thinking")
		dur := int64(0)
		if parent == nil && !c.thinkStart.IsZero() {
			dur = max(c.thinkEnd.Sub(c.thinkStart).Milliseconds(), 1)
		}
		m["thinking_duration_ms"] = dur
		m["thinking_display"] = "updates"
		r.emit(m)
	}
	if parent == nil {
		c.thinkStart, c.thinkEnd = time.Time{}, time.Time{}
	}
}

// ccLocal writes the synthetic assistant message of a local command
// (Claude Code's model "<synthetic>" message with local_command_source).
func (r headlessRun) ccLocal(name, args, text string) { r.ccLocalMsg(name, args, text, false) }

// ccLocalFailed is the synthetic message of a custom command or skill
// that could not build its prompt (Claude Code 2.1.346, live): the
// reason as <local-command-stderr>, and local_command_outcome {kind:
// "failed", shell_line_end: "failed"}.
func (r headlessRun) ccLocalFailed(name, args, text string) { r.ccLocalMsg(name, args, text, true) }

func (r headlessRun) ccLocalMsg(name, args, text string, failed bool) {
	tag, shown := "local-command-stdout", strings.TrimRight(text, "\n")
	if failed {
		tag, shown = "local-command-stderr", strings.TrimSpace(text)
	}
	id := ccUUID(r.sid, "local", name, args, ccTime(time.Now()))
	// Claude Code 2.1.339's synthetic message (captured): the content is
	// the output without its trailing newlines, the usage a zero one.
	msg := map[string]any{"type": "assistant", "message": map[string]any{"id": id, "type": "message", "role": "assistant",
		"model": "<synthetic>", "content": []any{map[string]any{"type": "text", "text": shown}}, "stop_reason": "end_turn",
		"stop_sequence": nil, "diagnostics": nil, "container": nil, "stop_details": nil,
		"usage": map[string]any{"input_tokens": 0, "output_tokens": 0, "cache_creation_input_tokens": 0,
			"cache_read_input_tokens": 0, "output_tokens_details": nil, "server_tool_use": map[string]any{"web_search_requests": 0, "web_fetch_requests": 0},
			"service_tier": nil, "cache_creation": map[string]any{"ephemeral_1h_input_tokens": 0, "ephemeral_5m_input_tokens": 0},
			"inference_geo": nil, "iterations": nil, "speed": nil, "fallback_credit": nil}, "context_management": nil},
		"parent_tool_use_id": nil, "local_command_source": "<" + tag + ">" + text + "</" + tag + ">",
		"session_id": r.sid, "uuid": ccUUID(id, "msg"), "timestamp": ccTime(time.Now())}
	if name != "" {
		msg["local_command_run"] = map[string]any{"command": name, "args": args}
	}
	if failed {
		msg["local_command_outcome"] = map[string]any{"kind": "failed", "shell_line_end": "failed"}
	}
	if r.cc != nil && r.cc.contextUsage != nil && name == "context" {
		msg["context_usage"] = r.cc.contextUsage
		r.cc.contextUsage = nil
	}
	r.emit(msg)
}

// ccResult is Claude Code's result message. Cost, API time and
// modelUsage cover this run only (the session.usage difference across
// the run, children included); usage and num_turns are the main loop's
// turn. total_cost_usd is left out when a model of the run has no price
// (ARCH-04: sxh ships no list prices).
type ccResult struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	IsError bool   `json:"is_error"`
	// UserMessageUUID(s): the uuid of the stream-json user message the
	// turn answers (Claude Code's SDK protocol, probe3); absent without.
	UserMessageUUID  string   `json:"user_message_uuid,omitempty"`
	UserMessageUUIDs []string `json:"user_message_uuids,omitempty"`
	// APIError is api_error_status: the HTTP status of a provider
	// failure, null for a model turn, absent for a local command (as
	// Claude Code 2.1.339 writes it).
	APIError      json.RawMessage `json:"api_error_status,omitempty"`
	DurationMS    int64           `json:"duration_ms"`
	DurationAPIMS int64           `json:"duration_api_ms"`
	NumTurns      int64           `json:"num_turns"`
	Result        *string         `json:"result,omitempty"`
	StopReason    *string         `json:"stop_reason"`
	// Deferred is the call a PreToolUse hook deferred.
	Deferred     map[string]any          `json:"deferred_tool_use,omitempty"`
	SessionID    string                  `json:"session_id"`
	TotalCostUSD *float64                `json:"total_cost_usd,omitempty"`
	Usage        headlessUsage           `json:"usage"`
	ModelUsage   map[string]ccModelUsage `json:"modelUsage"`
	Denials      []ccDenial              `json:"permission_denials"`
	// ToolCalls counts the run's tool calls, refused or not, when one
	// was refused (Claude Code 2.1.351).
	ToolCalls *ccToolCalls `json:"tool_calls,omitempty"`
	Terminal  string       `json:"terminal_reason,omitempty"`
	// Claude Code 2.1.339's fast mode keys: "off" with the reason print
	// mode gives, or "on".
	FastModeState          string `json:"fast_mode_state"`
	FastModeDisabledReason string `json:"fast_mode_disabled_reason,omitempty"`
	// SubagentStats counts the run's subagents.
	SubagentStats *ccSubagentStats `json:"subagent_stats,omitempty"`
	// The turn's timings in milliseconds from its start: the first model
	// call, the first streamed content (absent when none arrived).
	TTFTMS          *int64 `json:"ttft_ms,omitempty"`
	TTFTStreamMS    *int64 `json:"ttft_stream_ms,omitempty"`
	TimeToRequestMS *int64 `json:"time_to_request_ms,omitempty"`
	// The SDK host's diagnostics (stdin stream-json, probe3): the
	// input tokens of the turn's first model response (cache reads
	// included, and their part), and when its request went out (Unix
	// ms).
	FirstRequestInputTokens     *int64 `json:"first_request_input_tokens,omitempty"`
	FirstRequestCacheReadTokens *int64 `json:"first_request_cache_read_input_tokens,omitempty"`
	RequestSentWallMS           *int64 `json:"request_sent_wall_ms,omitempty"`
	FirstContentFrameMS         *int64 `json:"first_content_frame_ms,omitempty"`
	// ModelUsageSinceLast is modelUsage since the previous result of
	// the run.
	// (stream-json only: Claude Code's json result has none).
	ModelUsageSinceLast *map[string]ccModelUsage `json:"model_usage_since_last_result,omitempty"`
	// APIErrorKind is Claude Code's api_error of a turn a provider
	// failure ended (connection_failed, rate_limit, …).
	APIErrorKind string `json:"api_error,omitempty"`
	// APIErrorType is Claude Code's api_error_type: the response body's
	// error.type (authentication_error, invalid_request_error, …).
	APIErrorType string `json:"api_error_type,omitempty"`
	// Claude Code 2.1.339's counters of the print run: one result, no
	// queued turn, the responses the model's safeguards stopped (its
	// subagents' too), and when it was written.
	SafetyStops     int `json:"safety_stops"`
	QueuedTurnCount int `json:"queued_turn_count"`
	ResultIndex     int `json:"result_index"`
	// EarlierResults: the result texts of the run's earlier results, on
	// the one result `--output-format json` prints when background work
	// started another turn (Claude Code 2.1.353; absent without an
	// earlier result and in stream-json).
	EarlierResults []string `json:"earlier_results,omitempty"`
	WrittenAt      string   `json:"written_at,omitempty"`
	// Origin: what started a notification turn (Claude Code's
	// task-notification origin).
	Origin map[string]any `json:"origin,omitempty"`
	// BegunMessageIDs: the responses streamed. With
	// --include-partial-messages the key is always there, empty when
	// the turn was stopped before a response began (Claude Code
	// 2.1.353, parity run sdk353/rwunanswered); without, never.
	BegunMessageIDs *[]string `json:"begun_message_ids,omitempty"`
	// Errors: the reasons of an error result (Claude Code's errors list).
	Errors []string `json:"errors,omitempty"`
	// StructuredOutput is the input of the turn's successful
	// StructuredOutput call (--json-schema).
	StructuredOutput json.RawMessage `json:"structured_output,omitempty"`
	// PromptEnding: a hook ended the prompt before the model saw it
	// (Claude Code 2.1.354).
	PromptEnding map[string]any `json:"prompt_ending,omitempty"`
	// LocalCommand names the local command that answered (no model call).
	LocalCommand string `json:"local_command,omitempty"`
	UUID         string `json:"uuid"`
	// The daemon's turn (not written: Claude Code's result has no such
	// key), and the calls this run left waiting for another client
	// (--permission-prompts host, sxh's own).
	TurnID           string             `json:"-"`
	PendingApprovals []headlessApproval `json:"pending_approvals,omitempty"`
}

// ccModelUsage is one entry of modelUsage, with Claude Code's key names.
type ccModelUsage struct {
	InputTokens              int64    `json:"inputTokens"`
	OutputTokens             int64    `json:"outputTokens"`
	CacheReadInputTokens     int64    `json:"cacheReadInputTokens"`
	CacheCreationInputTokens int64    `json:"cacheCreationInputTokens"`
	WebSearchRequests        int64    `json:"webSearchRequests"`
	CostUSD                  *float64 `json:"costUSD,omitempty"`
	ContextWindow            int      `json:"contextWindow,omitempty"`
	MaxOutputTokens          int      `json:"maxOutputTokens,omitempty"`
	ThinkingTokens           int64    `json:"thinkingTokens"`
	CacheCreation5m          int64    `json:"cacheCreationEphemeral5mInputTokens"`
	CacheCreation1h          int64    `json:"cacheCreationEphemeral1hInputTokens"`
	CanonicalModel           string   `json:"canonicalModel,omitempty"`
	// CostBasis: priced | partly_priced | unpriced.
	CostBasis string `json:"costBasis"`
	// Provider is Claude Code's API provider: firstParty for an
	// anthropic provider, else the provider's name.
	Provider string `json:"provider,omitempty"`
}

// terminalReasons maps a result subtype to Claude Code's terminal_reason.
var terminalReasons = map[string]string{
	"success":                             "completed",
	"error_max_turns":                     "max_turns",
	"error_max_budget_usd":                "budget_exhausted",
	"error_interrupted":                   "aborted_streaming",
	"error_during_execution":              "model_error",
	"error_max_structured_output_retries": "structured_output_retry_exhausted",
	"error_approval_needed":               "approval_needed",
}

// finishCC writes the run's result in the structured formats: the
// result line of stream-json, the result object of json, or the array of
// every message with `json --verbose`.
func (r headlessRun) finishCC(res ccResult) {
	r.ccStreamFlush(true)
	if r.cc != nil && r.cc.userUUID != "" {
		res.UserMessageUUID, res.UserMessageUUIDs = r.cc.userUUID, r.cc.uuids()
	}
	if r.cc != nil {
		for _, id := range sortedKeys(r.cc.pendingDenied) {
			r.ccFlushDenied(id, "")
		}
	}
	if c := r.cc; c != nil && !c.initDone && c.init != nil && r.writesMessages() {
		c.initDone = true
		init := c.init()
		c.init = nil
		r.emit(init)
	}
	switch {
	case r.format == formatStreamJSON && r.cc != nil && r.cc.holdResult:
		r.cc.holdResult = false
		r.cc.held = append(r.cc.held, res)
	case r.format == formatStreamJSON:
		if r.cc != nil && len(r.cc.held) > 0 {
			// Claude Code 2.1.351 builds a held result when it writes it
			// (parity harness agent.stream-json): its modelUsage is the
			// run's so far and its model_usage_since_last_result takes in
			// the requests since, which leaves the next result's empty
			// ({}).
			for i := range r.cc.held {
				h := &r.cc.held[i]
				h.ModelUsage = res.ModelUsage
				// Its subagent_stats too: the agent it waited for
				// counts as completed (agent/slow-sub.stream-json).
				h.SubagentStats = res.SubagentStats
				// And safety_stops (print/refusal-subagent.txt).
				h.SafetyStops = res.SafetyStops
				if h.ModelUsageSinceLast != nil && res.ModelUsageSinceLast != nil {
					sum := addModelUsage(*h.ModelUsageSinceLast, *res.ModelUsageSinceLast)
					h.ModelUsageSinceLast = &sum
				}
			}
			// Its permission_denials too: the calls refused to the
			// background agent it waited for are the held result's, not
			// the next one's (2.1.358, live, parity runs oddrefuse/sub-pp
			// and mate-pp: 5 and 0).
			if n := min(r.cc.subAdded, len(res.Denials)); n > 0 {
				h := &r.cc.held[len(r.cc.held)-1]
				cut := len(res.Denials) - n
				h.Denials = append(h.Denials, res.Denials[cut:]...)
				res.Denials = res.Denials[:cut:cut]
			}
			r.cc.subAdded = 0
			empty := map[string]ccModelUsage{}
			res.ModelUsageSinceLast = &empty
		}
		r.flushHeld()
		r.sdk.noteUsage(map[string]any{"input_tokens": res.Usage.InputTokens, "output_tokens": res.Usage.OutputTokens,
			"cache_creation_input_tokens": res.Usage.CacheCreationInputTokens, "cache_read_input_tokens": res.Usage.CacheReadInputTokens})
		r.writeLine(res)
	case r.format == formatJSON && r.waitBackground && r.cc != nil:
		// The run may go on with a notification turn: Claude Code prints
		// the last result (with --verbose, every message) at the end.
		res.WrittenAt, res.ModelUsageSinceLast = "", nil
		if r.verbose {
			r.cc.collected = append(r.cc.collected, res)
		} else {
			// The one result printed stands for the whole run (Claude
			// Code 2.1.353, D353-02 and D353-25; probes of 2026-12-20):
			// earlier_results holds the result texts of the results
			// before it, and structured_output the run's latest one when
			// this turn gave none. With --verbose every result is
			// printed as it is, as in stream-json.
			if prev := r.cc.deferred; prev != nil {
				text := ""
				if prev.Result != nil {
					text = *prev.Result
				}
				r.cc.earlier = append(r.cc.earlier, text)
			}
			res.EarlierResults = append([]string(nil), r.cc.earlier...)
			if res.StructuredOutput == nil && !res.IsError {
				res.StructuredOutput = r.cc.structured
			}
		}
		r.cc.deferred = &res
	case r.format == formatJSON && r.verbose && r.cc != nil:
		r.writeLine(append(append([]any(nil), r.cc.collected...), res))
		r.cc.collected = nil
	case r.format == formatJSON:
		// Claude Code's json result has no written_at and no
		// model_usage_since_last_result.
		res.WrittenAt, res.ModelUsageSinceLast = "", nil
		r.writeLine(res)
	}
}

// sortedKeys returns a map's keys in order.
func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// warnUnknownModel prints print mode's line for a session model its
// provider's list does not name, as Claude Code 2.1.339 does on stderr
// (`Claude Code doesn't recognize the model "X", so it assumes a context
// window of 1m tokens. …`, captured), with the window sxh-daemon says it
// assumes. A list still being fetched says nothing.
func (r headlessRun) warnUnknownModel(ctx context.Context) {
	var ml client.ModelList
	if r.link.Call(ctx, "model.list", map[string]any{"session_id": r.sid}, &ml) != nil || ml.Session == nil {
		return
	}
	if msg := unknownModelLine(ml); msg != "" {
		// The sentence is for a reader: json and stream-json output
		// get the signal line alone (Claude Code 2.1.358, live:
		// --model gpt-4 in the three formats).
		// A model nobody named (the default, pinned to an id of the
		// user's gateway with ANTHROPIC_DEFAULT_OPUS_MODEL) has the
		// signal line alone in text output too (2.1.358, live, probe mp
		// of round 5).
		if r.format == formatText && ml.Session.Configured != "" {
			fmt.Fprintln(r.errw, msg)
		}
		// The signal line belongs to the model request (its
		// query_source): a run that makes none, such as the prompt
		// /model, prints the sentence alone (2.1.358, live, parity runs
		// slash/model-pinned and slash/model-unknown).
		if r.modelSignal != nil {
			*r.modelSignal = unrecognizedModelSignal(ml.Session.Model)
			return
		}
		fmt.Fprintln(r.errw, unrecognizedModelSignal(ml.Session.Model))
		return
	}
	if r.format == formatText {
		if msg := modelNotice(ml, time.Now()); msg != "" {
			fmt.Fprintln(r.errw, msg)
		}
	}
}

// modelRequested prints the unknown-model signal line warnUnknownModel
// kept, at the first model request of the run: the daemon's
// model.requesting, or the agent's start with a daemon that does not
// announce its requests.
func (r headlessRun) modelRequested(e state.Event) {
	if r.modelSignal == nil || *r.modelSignal == "" {
		return
	}
	if e.Type != "model.requesting" && (e.Type != "agent.started" || r.caps.Features["model_requesting"]) {
		return
	}
	fmt.Fprintln(r.errw, *r.modelSignal)
	*r.modelSignal = ""
}

// modelNotice is Claude Code 2.1.358's stderr line of a text -p run
// for a Claude model that is retired, soon to be, or replaced by the
// latest Opus ("" otherwise, and on a provider that does not speak the
// Anthropic API, whose models are its own). Live, one run a model id:
// docs/cc-parity/captures/cc-2.1.358/model-notices.
func modelNotice(ml client.ModelList, now time.Time) string {
	if ml.Session == nil || !anthropicKind(ml) {
		return ""
	}
	asked := ml.Session.Configured
	if asked == "" {
		asked = ml.Session.Model
	}
	if _, ok := claudemodel.LegacyRemap(asked); ok {
		if ml.Session.Model == asked {
			return "" // kept: the provider lists it, or the switch is set
		}
		return "⚠ " + asked + " is automatically remapped to " + ccprompt.ModelName(ml.Session.Model) +
			" (the latest Opus). Set CLAUDE_CODE_DISABLE_LEGACY_MODEL_REMAP=1 to keep the requested model."
	}
	return claudemodel.RetirementNotice(asked, now)
}

// anthropicKind reports a session whose provider speaks the Anthropic
// API.
func anthropicKind(ml client.ModelList) bool {
	for _, p := range ml.Providers {
		if p.Name == ml.Session.Provider {
			return p.Type == "anthropic"
		}
	}
	return false
}

// unrecognizedModelSignal is the line Claude Code 2.1.337 (a4e) writes
// to a print-mode stderr when it calls a model it does not recognize:
// `[claude-code:unrecognized_model] {"model":"X","query_source":"sdk"}`
// (live 2.1.337, source-notes/configuration-2.1.337.md).
func unrecognizedModelSignal(model string) string {
	b, _ := json.Marshal(struct {
		Model       string `json:"model"`
		QuerySource string `json:"query_source"`
	}{model, "sdk"})
	return "[sxh:unrecognized_model] " + string(b)
}

func unknownModelLine(ml client.ModelList) string {
	provider, model := ml.Session.Provider, ml.Session.Model
	if model == "" {
		return ""
	}
	if _, ok := ml.Find(provider, model); ok {
		return ""
	}
	listed, builtIn := false, false
	for _, m := range ml.Models {
		if m.Provider == provider {
			listed = true
		}
	}
	for _, p := range ml.Providers {
		if p.Name != provider {
			continue
		}
		if p.Discovery != nil && p.Discovery.State != "" && p.Discovery.State != "ready" {
			return ""
		}
		// A list that is not complete (no configured or discovered
		// models: only the default model) cannot say a model is
		// unknown. A provider that speaks the Anthropic API is then
		// asked Claude Code's own list of Claude model ids (2.1.358,
		// live: claude-opus-5-7, claude-2.1, gpt-4 and my-opus-proxy are
		// not recognized, claude-3-haiku-20240307 is). Any other kind of
		// provider serves models of its own: no line.
		if !p.Authoritative {
			if p.Type != "anthropic" || claudemodel.Recognized(model) {
				return ""
			}
			builtIn = true
		}
	}
	if !listed && !builtIn {
		return ""
	}
	// Claude Code 2.1.337 (unknown-model notice M, suggestion h): at
	// Anthropic's own API a near miss of a known model is answered
	// `Claude Code doesn't recognize the model "X". Did you mean "Y"?`;
	// otherwise `Claude Code doesn't recognize the model "X", so it
	// assumes a context window of 1m tokens. Update Claude Code, or see
	// <docs> to set the window.`
	if near := unknownModelSuggestion(ml, model); near != "" {
		return `sxh doesn't recognize the model "` + model + `". Did you mean "` + near + `"?`
	}
	if w := ml.Session.AssumedContextWindow; w > 0 {
		return `sxh doesn't recognize the model "` + model + `", so it assumes a context window of ` + ccTokenCount(w) + ` tokens. Update sxh, or see ` + modelWindowDocs + ` to set the window.`
	}
	// An older sxh-daemon does not say what it assumes.
	return `sxh doesn't recognize the model "` + model + `", so its context window is unknown. /model in an interactive session lists the models.`
}

// unknownModelSuggestion is Claude Code 2.1.337's h(): only for a
// session served by Anthropic's own API, `claude-<name>` when that is a
// listed model, else the listed id or alias nearest to the name (at
// most two edits, lengths at most two apart). An alias (a word without
// digits, such as opus) is offered only for a name without digits that
// starts with the same letter and is one edit away.
func unknownModelSuggestion(ml client.ModelList, model string) string {
	if !servedByAnthropic(ml) {
		return ""
	}
	name := strings.ToLower(strings.TrimSpace(model))
	if name == "" {
		return ""
	}
	var ids []string
	seen := map[string]bool{}
	for _, m := range ml.Models {
		if m.Provider != ml.Session.Provider {
			continue
		}
		for _, id := range append([]string{m.Model}, m.Aliases...) {
			if id = strings.ToLower(id); id != "" && !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	best, dist := "", 3
	if seen["claude-"+name] {
		best = "claude-" + name
	} else {
		for _, id := range ids {
			if d := len(id) - len(name); d > 2 || d < -2 {
				continue
			}
			if d := modelEditDistance(name, id); d < dist {
				best, dist = id, d
			}
		}
	}
	if best == "" || best == name {
		return ""
	}
	if !strings.ContainsAny(best, "0123456789") &&
		(strings.ContainsAny(name, "0123456789") || name[0] != best[0] || modelEditDistance(name, best) > 1) {
		return ""
	}
	return best
}

// modelEditDistance is the optimal string alignment distance.
func modelEditDistance(a, b string) int {
	d := make([][]int, len(a)+1)
	for i := range d {
		d[i] = make([]int, len(b)+1)
		d[i][0] = i
	}
	for j := range d[0] {
		d[0][j] = j
	}
	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			d[i][j] = min(d[i-1][j]+1, d[i][j-1]+1, d[i-1][j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				d[i][j] = min(d[i][j], d[i-2][j-2]+1)
			}
		}
	}
	return d[len(a)][len(b)]
}

// modelWindowDocs is where sxh's docs say how to give a model its
// context window (Claude Code links its model-config page).
const modelWindowDocs = "https://github.com/jymchng/sxh/blob/main/docs/configuration.md#a-whitelist-with-aliases"

// ccTokenCount is Claude Code's compact number (1m, 200k, 1.5k), as the
// TUI's ccTokens.
func ccTokenCount(n int64) string {
	if n < 1000 {
		return strconv.FormatInt(n, 10)
	}
	r := int64(1000)
	for _, unit := range "kmbt" {
		i := (n*10 + r/2) / r
		if i < 10000 {
			s := strconv.FormatInt(i/10, 10) + "." + strconv.FormatInt(i%10, 10) + string(unit)
			return strings.Replace(s, ".0", "", 1)
		}
		r *= 1000
	}
	return strconv.FormatInt(n, 10)
}

// promptSuggestion prints Claude Code's prompt_suggestion message after
// a turn: what the user might send next, asked from the model as a side
// query (the TUI's suggestion). Nothing is printed without an answer.
func (r headlessRun) promptSuggestion(ctx context.Context) {
	if !r.suggest {
		return
	}
	var res struct {
		Answer string `json:"answer"`
	}
	id := ccUUID(r.sid, "suggest", strconv.FormatInt(time.Now().UnixNano(), 36))
	if r.link.Call(ctx, "session.side_query", map[string]any{"session_id": r.sid, "query_id": id, "purpose": "prompt_suggestion"}, &res) != nil {
		return
	}
	if text := strings.TrimSpace(res.Answer); text != "" {
		r.writeLine(map[string]any{"type": "prompt_suggestion", "suggestion": text, "uuid": id, "session_id": r.sid})
	}
}

// editInputComplete reports an Edit input with its three required
// strings. One the schema refuses is echoed as the model wrote it,
// without the default of replace_all (Claude Code 2.1.358, live, parity
// run oddedit: {file_path, old_string} with no new_string).
func editInputComplete(args json.RawMessage) bool {
	var in struct {
		Path *string `json:"file_path"`
		Old  *string `json:"old_string"`
		New  *string `json:"new_string"`
	}
	return json.Unmarshal(args, &in) == nil && in.Path != nil && in.Old != nil && in.New != nil
}

// withDefault adds key = v to a JSON object that lacks it.
func withDefault(args json.RawMessage, key string, v any) json.RawMessage {
	var m map[string]any
	if json.Unmarshal(args, &m) != nil || m == nil {
		return args
	}
	if _, ok := m[key]; ok {
		return args
	}
	m[key] = v
	b, err := json.Marshal(m)
	if err != nil {
		return args
	}
	return b
}

// readOnlyTool names the tools the permission mode lets run without a
// rule (tool_result_meta reason_type "mode").
func readOnlyTool(name string) bool {
	switch name {
	case "Read", "Glob", "Grep", "LS", "ToolSearch", "TaskOutput", "ListAgents", "CronList":
		return true
	}
	return false
}

// ccToolUseResult is the tool_use_result of a successful call, in the
// shape Claude Code 2.1.339 gives its tools (captured): Bash's stdout
// object, Read's file object, Edit's and Write's patch objects, the
// Agent tool's launch or completion object. Other tools keep the text.
func ccToolUseResult(name string, input json.RawMessage, out string) any {
	var in map[string]any
	_ = json.Unmarshal(input, &in)
	str := func(k string) string { s, _ := in[k].(string); return s }
	path := str("file_path")
	if path == "" {
		path = str("path")
	}
	switch name {
	case "Skill":
		// Claude Code 2.1.358 (live, parity run oddprog; the hooks'
		// tool_response too, knowledge 05).
		if skill, ok := strings.CutPrefix(out, "Launching skill: "); ok {
			return map[string]any{"success": true, "commandName": skill}
		}
	case "Bash":
		res := map[string]any{"stdout": out, "stderr": "", "interrupted": false, "isImage": false, "noOutputExpected": false}
		// Claude Code 2.1.351 (live): the sandbox's refusals are the
		// command's stderr.
		if i := strings.LastIndex(out, "<sandbox_violations>\n"); i >= 0 && strings.HasSuffix(out, "</sandbox_violations>") && (i == 0 || out[i-1] == '\n') {
			res["stdout"], res["stderr"] = strings.TrimRight(out[:i], "\n"), out[i:]
		}
		// Started with run_in_background: Claude Code 2.1.351 writes no
		// stdout and names the task and its output file.
		if id, file, ok := backgroundStart(out); ok {
			res["stdout"], res["backgroundTaskId"], res["backgroundOutputPath"] = "", id, file
		}
		// Claude Code 2.1.358 (live, parity run oddbash): a command that
		// wrote nothing has an empty stdout (the model reads the
		// sentence); the note of a cd out of the workspace is stderr;
		// a command its timeout moved to the background has no stdout
		// and names the task, its output file and the timeout.
		if out == bashNoOutput {
			res["stdout"] = ""
		}
		if i := strings.LastIndex(out, cwdResetLead); i >= 0 && !strings.Contains(out[i+1:], "\n") {
			res["stdout"], res["stderr"] = out[:i], out[i:]
		}
		if id, file, ok := timedOutStart(out); ok {
			res["stdout"], res["backgroundTaskId"], res["backgroundOutputPath"] = "", id, file
			if ms, ok := in["timeout"].(float64); ok {
				res["timedOutAfterMs"] = int64(ms)
			}
		}
		// An output saved to a file (the model got a <persisted-output>
		// block): Claude Code 2.1.351 writes the start of the output as
		// stdout (its 30000-character Bash limit), the file and its size
		// (parity harness longoutput/bash).
		if file, ok := persistedFile(out); ok {
			if stdout, size, err := persistedStart(file, bashOutputChars); err == nil {
				res["stdout"], res["persistedOutputPath"], res["persistedOutputSize"] = stdout, file, size
			}
		}
		return res
	case "Read":
		content, start, n := numberedContent(out)
		return map[string]any{"type": "text", "file": map[string]any{"filePath": path, "content": content, "numLines": n,
			"startLine": start, "totalLines": start - 1 + n}}
	case "Edit":
		replaceAll, _ := in["replace_all"].(bool)
		return map[string]any{"filePath": path, "oldString": str("old_string"), "newString": str("new_string"),
			"structuredPatch": []any{}, "userModified": false, "replaceAll": replaceAll}
	case "Write":
		return map[string]any{"type": "create", "filePath": path, "content": str("content"), "structuredPatch": []any{},
			"originalFile": nil, "userModified": false}
	case "MarkChapter":
		// Claude Code 2.1.358 (live, parity run oddcli2/chapters-on).
		return map[string]any{}
	case "Agent", "Task":
		agentID := lineValue(out, "agentId: ")
		if i := strings.IndexByte(agentID, ' '); i > 0 {
			agentID = agentID[:i]
		}
		if strings.HasPrefix(out, "Remote agent launched") {
			// Claude Code's cloud dispatch result (remote_launched): here
			// an agent on a remote sxh daemon.
			return map[string]any{"status": "remote_launched", "taskId": firstWord(lineValue(out, "taskId: ")), "sessionUrl": firstWord(lineValue(out, "session_url: ")),
				"description": str("description"), "prompt": str("prompt"), "outputFile": firstWord(lineValue(out, "output_file: "))}
		}
		if strings.Contains(out, "Async agent launched") {
			return map[string]any{"isAsync": true, "status": "async_launched", "agentId": agentID, "description": str("description"),
				"prompt": str("prompt"), "outputFile": lineValue(out, "output_file: "), "canReadOutputFile": true, "canContinueAgent": true}
		}
		res := map[string]any{"status": "completed", "prompt": str("prompt"), "content": []any{map[string]any{"type": "text", "text": out}}}
		if p, ok := handback.Parse(out); ok {
			// Claude Code's content holds the harness's notes and the
			// report, each a text of its own.
			notes, advice, content := p.NoteTexts(), []string{}, []any{}
			texts := notes
			if p.Report != "" {
				texts = append(notes[:len(notes):len(notes)], p.Report)
			}
			for _, t := range texts {
				content = append(content, map[string]any{"type": "text", "text": t})
			}
			for _, n := range notes {
				if !handback.CutOff(n) {
					advice = append(advice, n)
				}
				if m := turnLimitNote.FindStringSubmatch(n); m != nil {
					turns, _ := strconv.Atoi(m[1])
					res["turnLimit"] = map[string]any{"turns": turns, "note": strings.TrimSuffix(n, "\n")}
				}
			}
			res["content"], res["canContinueAgent"] = content, true
			res["harnessNoteCount"], res["harnessTailCount"], res["adviceNotes"] = len(notes), 0, advice
			res["harnessSectionHash"] = handback.SectionHash(texts)
			if len(p.Tools) > 0 {
				res["toolsUsedLine"] = handback.ToolsNote(p.Tools)
			}
		}
		if agentID != "" {
			res["agentId"] = agentID
		}
		return res
	}
	return out
}

// ccToolUseMeta is the tool_use_meta entry of a call, nil for none
// (Claude Code 2.1.358, live, parity runs sdk/mcp, mcphang/search,
// oddtools and oddmcp): an MCP tool's call names the tool as shown, its
// server and the server's name for it; a call by a name no tool has
// carries the name as shown alone, when that is another spelling
// ("read": "Read", "web_fetch": "Web Fetch", "mcp__hang__anything":
// "Anything"). known nil: the session's tools are not known, nothing is
// written. listed: the tools of the MCP servers, by name.
func ccToolUseMeta(id, name string, known map[string]bool, listed map[string]ccListedTool) map[string]any {
	if known == nil {
		return nil
	}
	if rest, ok := strings.CutPrefix(name, "mcp__"); ok {
		server, tool, found := strings.Cut(rest, "__")
		if !found || tool == "" {
			return nil
		}
		m := map[string]any{"id": id, "display_name": ccShownName(name)}
		if known[name] {
			if t, ok := listed[name]; ok {
				server, tool = t.server, t.Name
				if t.AnnotationTitle != "" {
					m["display_name"] = t.AnnotationTitle
				}
			}
			m["server_display_name"], m["tool_name"] = server, tool
		}
		return m
	}
	if shown := ccShownName(name); !known[name] && shown != name {
		return map[string]any{"id": id, "display_name": shown}
	}
	return nil
}

// ccShownName is a tool's name as Claude Code 2.1.358 shows it in
// tool_use_meta (live, probes mc and md of round 7): what follows the
// last "__" of the name, each "_" a space, and a capital at the start
// of every run of ASCII letters and digits ("get_file_info": "Get File
// Info", "list-items": "List-Items", "readFile": "ReadFile", "a1_b2":
// "A1 B2", "_lead": " Lead", "mcp__odd__get__x": "X", "dot.name":
// "Dot.Name"). The title in a tool's annotations stands in its place
// (ccToolUseMeta).
func ccShownName(name string) string {
	// The last of the pieces "__" cuts the name into, from the left
	// ("mcp__odd___lead": "_lead").
	pieces := strings.Split(name, "__")
	name = pieces[len(pieces)-1]
	var b strings.Builder
	inWord := false
	for _, r := range strings.ReplaceAll(name, "_", " ") {
		word := r < utf8.RuneSelf && (unicode.IsLetter(r) || unicode.IsDigit(r))
		if word && !inWord {
			r = unicode.ToUpper(r)
		}
		inWord = word
		b.WriteRune(r)
	}
	return b.String()
}

// ccMCPBlocks is the content of an MCP tool's result as blocks: the
// item's parts (feature tool_result_media), nil without any.
func ccMCPBlocks(content json.RawMessage) []any {
	var c struct {
		Parts []struct {
			Type      string `json:"type"`
			Text      string `json:"text"`
			MediaType string `json:"media_type"`
			Data      string `json:"data"`
		} `json:"parts"`
	}
	_ = json.Unmarshal(content, &c)
	var blocks []any
	for _, p := range c.Parts {
		switch p.Type {
		case "text":
			blocks = append(blocks, map[string]any{"type": "text", "text": p.Text})
		case "image", "document":
			blocks = append(blocks, map[string]any{"type": p.Type, "source": map[string]any{"type": "base64", "media_type": p.MediaType, "data": p.Data}})
		}
	}
	return blocks
}

// ccMCPResult is the content and the tool_use_result of an MCP tool's
// result that worked (Claude Code 2.1.358, live, parity runs sdk/mcp
// and oddmcp): its blocks, in the message and as tool_use_result, an
// image as an image block; a structured content as its JSON text, with
// tool_use_result {content: that text, structuredContent}; a result
// that says nothing as the sentence the model reads, with an empty
// list; and tool_use_result {content: blocks, resourceLinks, _meta}
// when the result links to resources or carries a _meta.
func ccMCPResult(name, out string, content json.RawMessage) (any, any) {
	var c struct {
		Structured json.RawMessage `json:"structured_content"`
		Links      []any           `json:"resource_links"`
		Meta       map[string]any  `json:"mcp_meta"`
	}
	_ = json.Unmarshal(content, &c)
	wrap := func(body any) any {
		if len(c.Links) == 0 && len(c.Meta) == 0 {
			return body
		}
		res := map[string]any{"content": body}
		if len(c.Links) > 0 {
			res["resourceLinks"] = c.Links
		}
		if len(c.Meta) > 0 {
			res["_meta"] = c.Meta
		}
		return res
	}
	if len(c.Structured) > 0 {
		res := map[string]any{"content": out, "structuredContent": c.Structured}
		if len(c.Meta) > 0 {
			res["_meta"] = c.Meta
		}
		return out, res
	}
	blocks := ccMCPBlocks(content)
	switch {
	case len(blocks) > 0:
	case strings.TrimSpace(out) == "":
		return "(" + name + " completed with no output)", wrap([]any{})
	default:
		blocks = []any{map[string]any{"type": "text", "text": out}}
	}
	return blocks, wrap(blocks)
}

// ccMCPError completes the line of an MCP call that failed (Claude Code
// 2.1.358, live, parity run oddmcp): tool_result_meta says where the
// failure points (mcp_error_source), tool_use_result is the error
// without the note about a schema that was not loaded, and a failure
// with pictures is its blocks.
func ccMCPError(block, meta map[string]any, result *any, content json.RawMessage) {
	var c struct {
		Source string `json:"mcp_error_source"`
	}
	_ = json.Unmarshal(content, &c)
	if c.Source != "" {
		meta["mcp_error_source"] = c.Source
	}
	if s, ok := (*result).(string); ok {
		if i := strings.Index(s, "\n\nThis tool's input schema was not in your prompt when you called it. "); i >= 0 {
			*result = s[:i]
		}
	}
	if blocks := ccMCPBlocks(content); len(blocks) > 0 {
		block["content"] = blocks
	}
}

// ccResultBlocks is the content of a result Claude Code 2.1.358 writes
// as a list of blocks (live, parity runs oddtools and mcphang/search):
// a notebook's cells and SendMessage's outcome as one text block, and
// the tools a ToolSearch found as tool_reference blocks where the model
// is sent them so (an Anthropic API provider: references). nil: the
// text as it is.
func ccResultBlocks(name string, input json.RawMessage, result any, out string, references bool) []any {
	res, _ := result.(map[string]any)
	switch {
	case name == "Read" && res != nil && res["type"] == "notebook", name == "SendMessage":
		return []any{map[string]any{"type": "text", "text": out}}
	case name == "ToolSearch" && res != nil && references:
		matches, _ := res["matches"].([]any)
		if len(matches) == 0 {
			return nil
		}
		blocks := make([]any, 0, len(matches))
		for _, m := range matches {
			blocks = append(blocks, map[string]any{"type": "tool_reference", "tool_name": m})
		}
		return blocks
	}
	return nil
}

// ccMonitorResult is Monitor's tool_use_result (Claude Code 2.1.358,
// live, parity runs oddend/mon and montimed): the task's id, its time
// limit in milliseconds (0 without one) and whether it runs until it is
// stopped. nil: the text is not that of a started monitor.
func ccMonitorResult(out string, content json.RawMessage) map[string]any {
	rest, ok := strings.CutPrefix(out, "Monitor started (task ")
	id, _, more := strings.Cut(rest, ",")
	if !ok || !more {
		return nil
	}
	var c struct {
		Timeout int64 `json:"timeout_ms"`
	}
	_ = json.Unmarshal(content, &c)
	return map[string]any{"taskId": id, "timeoutMs": c.Timeout, "persistent": c.Timeout == 0}
}

// ccWorkflowResult is Workflow's tool_use_result (Claude Code 2.1.358,
// live, parity run oddend/wf): the lines of its text by name, and the
// workflow's name, which starts the script file's. nil: the text is not
// that of a launched workflow.
func ccWorkflowResult(out string) map[string]any {
	id, ok := strings.CutPrefix(out, "Workflow launched in background. Task ID: ")
	if !ok {
		return nil
	}
	id, rest, _ := strings.Cut(id, "\n")
	res := map[string]any{"status": "async_launched", "taskId": id, "taskType": "local_workflow"}
	for _, line := range strings.Split(rest, "\n") {
		for lead, key := range map[string]string{"Summary: ": "summary", "Transcript dir: ": "transcriptDir", "Script file: ": "scriptPath", "Run ID: ": "runId"} {
			if v, ok := strings.CutPrefix(line, lead); ok && res[key] == nil {
				res[key] = v
			}
		}
	}
	run, _ := res["runId"].(string)
	script, _ := res["scriptPath"].(string)
	if name, ok := strings.CutSuffix(filepath.Base(script), "-"+run+".js"); ok && run != "" {
		res["workflowName"] = name
	}
	return res
}

// ccCronResult is CronCreate's tool_use_result (Claude Code 2.1.358,
// live, parity run sdk/cron): the task's id, its schedule in words,
// when it fires next in milliseconds, and whether it repeats and is
// kept. nil: the result has no such data.
func ccCronResult(content json.RawMessage) map[string]any {
	var c struct {
		Data *struct {
			ID        string `json:"id"`
			Human     string `json:"human_schedule"`
			Recurring bool   `json:"recurring"`
			Durable   bool   `json:"durable"`
			Next      string `json:"next_run_at"`
		} `json:"data"`
	}
	if json.Unmarshal(content, &c) != nil || c.Data == nil || c.Data.ID == "" {
		return nil
	}
	res := map[string]any{"id": c.Data.ID, "humanSchedule": c.Data.Human, "recurring": c.Data.Recurring, "durable": c.Data.Durable}
	if t, err := time.Parse(time.RFC3339, c.Data.Next); err == nil {
		res["nextFireAt"] = t.UnixMilli()
	}
	return res
}

// ccQuestionParts is tool_result_meta's "parts" of an AskUserQuestion
// result (Claude Code 2.1.358, live, parity runs sdk/question and
// sdk/unanswered, and probes qa to qh of round 7): the kinds of text it
// is made of with their lengths in UTF-16 units. The lead is wording
// ("Your questions have been answered: ", 35, or "The user answered: ",
// 19); each answer is wording 1, question, wording 3, answer, wording 1
// (a question with a note and no answer: wording 1, question, wording
// 22, `"=(no option selected)`), then "other" for its preview
// (" selected preview:\n…") and "other" for its notes (" notes: …"),
// with wording 2 (", ") between two; the sentence after them is one
// wording (50 or 132), and the sentence naming the skipped questions
// another. "empty" for the sentence that nobody answered. nil for any
// other text (a text the answers do not rebuild is not taken apart).
func ccQuestionParts(out string, result any) []any {
	part := func(kind string, s string) map[string]any {
		return map[string]any{"kind": kind, "length": len(utf16.Encode([]rune(s)))}
	}
	const plain, plainTail = "Your questions have been answered: ", ". You can now continue with these answers in mind."
	const careful, carefulTail = "The user answered: ", ". Read the answers carefully \u2014 they may request clarification, changes, or that you not proceed \u2014 and follow what they actually say."
	const none = "The user did not answer the questions."
	if out == none {
		return []any{part("empty", out)}
	}
	lead, tail := plain, plainTail
	if strings.HasPrefix(out, careful) {
		lead, tail = careful, carefulTail
	} else if !strings.HasPrefix(out, plain) {
		return nil
	}
	res, _ := result.(map[string]any)
	answers, _ := res["answers"].(map[string]any)
	notes, _ := res["annotations"].(map[string]any)
	questions, _ := res["questions"].([]any)
	parts := []any{part("wording", lead)}
	rebuilt, n := lead, 0
	add := func(kind, s string) {
		parts = append(parts, part(kind, s))
		rebuilt += s
	}
	for _, q := range questions {
		qm, _ := q.(map[string]any)
		text, _ := qm["question"].(string)
		an, _ := notes[text].(map[string]any)
		answer, _ := answers[text].(string)
		note, _ := an["notes"].(string)
		preview, _ := an["preview"].(string)
		answered := answer != "" && answer != "[No preference]" && an["unanswered"] != "skipped"
		if !answered && note == "" {
			continue
		}
		if n++; n > 1 {
			add("wording", ", ")
		}
		add("wording", `"`)
		add("question", text)
		if answered {
			add("wording", `"="`)
			add("answer", answer)
			add("wording", `"`)
		} else {
			add("wording", `"=(no option selected)`)
		}
		if preview != "" && answered {
			add("other", " selected preview:\n"+preview)
		}
		if note != "" {
			add("other", " notes: "+note)
		}
	}
	rest, ok := strings.CutPrefix(out, rebuilt+tail)
	if !ok || n == 0 {
		return nil
	}
	parts = append(parts, part("wording", tail))
	if rest != "" {
		// " The user skipped question 2; a skip is not a yes."
		parts = append(parts, part("wording", rest))
	}
	return parts
}

// ccSendResult is SendMessage's tool_use_result: the outcome the model
// reads as JSON, as an object, with the line Claude Code shows for it
// (display; 2.1.358, live, parity run oddtools: a name nobody has).
func ccSendResult(input json.RawMessage, result any, out string) any {
	var o map[string]any
	if json.Unmarshal([]byte(out), &o) != nil || o == nil {
		return result
	}
	var in struct {
		To string `json:"to"`
	}
	_ = json.Unmarshal(input, &in)
	if ok, _ := o["success"].(bool); !ok {
		if msg, _ := o["message"].(string); strings.HasPrefix(msg, "No agent named '") {
			o["display"] = "Not sent \u2014 no agent named '" + strings.TrimPrefix(strings.TrimSpace(in.To), "@") + "' is reachable."
		}
	}
	return o
}

// ccSendInput is a SendMessage call's input as Claude Code 2.1.358
// echoes it (live, parity run oddtools and probe sm of round 7). A text
// also has type "message", recipient (the "to" given, empty or "*"
// too), recipient_kind and content. An object as the message (which the
// tool refuses) has its type as type, recipient, recipient_kind and its
// other fields beside them (request_id, approve). recipient_kind is
// "main" for "main", "agent" for an agent's id (a and sixteen
// hexadecimal digits) and "name" for any other. An input without a
// message, or one that has such a field already, is echoed as it is.
func ccSendInput(args json.RawMessage) json.RawMessage {
	var in map[string]json.RawMessage
	var to string
	if json.Unmarshal(args, &in) != nil || json.Unmarshal(in["to"], &to) != nil || in["message"] == nil {
		return args
	}
	if in["type"] != nil || in["recipient"] != nil || in["content"] != nil {
		return args
	}
	var text string
	var fields map[string]json.RawMessage
	switch {
	case json.Unmarshal(in["message"], &text) == nil:
		in["type"], in["content"] = json.RawMessage(`"message"`), in["message"]
	case json.Unmarshal(in["message"], &fields) == nil && fields["type"] != nil:
		for k, v := range fields {
			if _, taken := in[k]; !taken {
				in[k] = v
			}
		}
	default:
		return args
	}
	kind := "name"
	switch {
	case to == "main":
		kind = "main"
	case ccAgentID.MatchString(to):
		kind = "agent"
	}
	in["recipient"], in["recipient_kind"] = in["to"], json.RawMessage(strconv.Quote(kind))
	out, err := json.Marshal(in)
	if err != nil {
		return args
	}
	return out
}

// ccAgentID is the form of Claude Code's agent ids.
var ccAgentID = regexp.MustCompile(`^a[0-9a-f]{16}$`)

// exitMeanings are Claude Code's exitMeaning of an exit code 1 that is
// no failure, by its returnCodeInterpretation (2.1.358, live, parity
// runs oddedit2 and oddbash2).
var exitMeanings = map[string]string{
	"No matches found":                   "no_match",
	"Files differ":                       "files_differ",
	"Condition is false":                 "condition_false",
	"Some directories were inaccessible": "partly_inaccessible",
}

// ccResultData completes a successful call's tool_use_result from the
// result item's data (Claude Code 2.1.358, live, parity runs oddread,
// oddedit2, readbig and oddtools):
//   - tool_use_result, the result as an object, is written as it is (a
//     notebook's cells, ToolSearch's matches, SendMessage's outcome);
//   - a Read of text: the lines of the whole file (totalLines), the
//     text without the note of a file that is not UTF-8 text and why it
//     is none (notText), "" for an empty file and for an offset past
//     the end (numLines 0 at that offset), truncatedByTokenCap for a
//     whole-file read the token limit cut;
//   - a NotebookEdit: the cell before and after, the file before and
//     after;
//   - a Bash command: noOutputExpected, what an exit code 1 that is no
//     failure means (returnCodeInterpretation, exitMeaning), and
//     dangerouslyDisableSandbox when the call asked for it.
func ccResultData(name string, input json.RawMessage, result any, out string, content json.RawMessage) any {
	var c struct {
		Result json.RawMessage `json:"tool_use_result"`
		Read   *struct {
			Type       string `json:"type"`
			Lines      int    `json:"lines"`
			StartLine  int    `json:"start_line"`
			TotalLines int    `json:"total_lines"`
			NotText    string `json:"not_text"`
			Partial    bool   `json:"partial"`
			Text       string `json:"text"`
		} `json:"read"`
		Notebook map[string]any `json:"notebook"`
		ExitNote string         `json:"return_code_interpretation"`
	}
	if json.Unmarshal(content, &c) != nil {
		return result
	}
	if len(c.Result) > 0 && string(c.Result) != "null" {
		var v any
		if json.Unmarshal(c.Result, &v) == nil {
			return v
		}
	}
	res, _ := result.(map[string]any)
	switch {
	case name == "Bash" && res != nil:
		var in struct {
			Command   string `json:"command"`
			NoSandbox *bool  `json:"dangerouslyDisableSandbox"`
		}
		_ = json.Unmarshal(input, &in)
		res["noOutputExpected"] = shellline.NoOutputExpected(in.Command)
		if c.ExitNote != "" {
			res["returnCodeInterpretation"] = c.ExitNote
			if m := exitMeanings[c.ExitNote]; m != "" {
				res["exitMeaning"] = m
			}
		}
		if in.NoSandbox != nil {
			// As the call gave it, false too (oddbash2).
			res["dangerouslyDisableSandbox"] = *in.NoSandbox
		}
	case name == "Read" && res != nil && c.Read != nil && c.Read.Type == "text":
		file, _ := res["file"].(map[string]any)
		if file == nil {
			return result
		}
		text := out
		if c.Read.NotText != "" {
			if i := strings.LastIndex(text, "\n\n[This file "); i >= 0 {
				text = text[:i]
			}
			body, start, n := numberedContent(text)
			file["content"], file["startLine"], file["numLines"] = body, start, n
			file["notText"] = c.Read.NotText
			if c.Read.Text != "" {
				file["content"] = c.Read.Text // with its NUL bytes
			}
		}
		switch {
		case strings.HasPrefix(text, "<system-reminder>Warning: the file exists but the contents are empty."):
			file["content"] = ""
		case strings.HasPrefix(text, "<system-reminder>Warning: the file exists but is shorter than the provided offset"):
			file["content"], file["numLines"], file["startLine"] = "", 0, c.Read.StartLine
		}
		if c.Read.TotalLines > 0 {
			file["totalLines"] = c.Read.TotalLines
		}
		if c.Read.Partial {
			file["truncatedByTokenCap"] = true
		}
	case name == "NotebookEdit" && c.Notebook != nil:
		var in struct {
			Path   string `json:"notebook_path"`
			Legacy string `json:"path"`
		}
		_ = json.Unmarshal(input, &in)
		if in.Path == "" {
			in.Path = in.Legacy
		}
		nb := map[string]any{"error": "", "notebook_path": in.Path}
		for _, k := range []string{"new_source", "old_source", "old_cell_type", "cell_type", "language", "edit_mode", "cell_id", "original_file", "updated_file"} {
			if v, ok := c.Notebook[k]; ok {
				nb[k] = v
			}
		}
		return nb
	}
	return result
}

// Texts of a Bash result the stream's tool_use_result takes apart.
const (
	bashNoOutput = "(Bash completed with no output)"
	cwdResetLead = "\nShell cwd was reset to "
)

// timedOutStart reads the result of a command its timeout moved to the
// background, when nothing had been read from it: the task's id and
// its output file.
func timedOutStart(out string) (id, file string, ok bool) {
	const lead, mid, where = "Command did not complete within its ", " timeout and was moved to the background (ID: ", "). Output is being written to: "
	rest, found := strings.CutPrefix(out, lead)
	if !found {
		return "", "", false
	}
	i := strings.Index(rest, mid)
	if i <= 0 {
		return "", "", false
	}
	rest = rest[i+len(mid):]
	j := strings.Index(rest, where)
	if j <= 0 {
		return "", "", false
	}
	id, rest = rest[:j], rest[j+len(where):]
	e := strings.Index(rest, ". You will be notified")
	if e <= 0 {
		return "", "", false
	}
	return id, rest[:e], true
}

// backgroundStart reads the task id and output file of a Bash
// run_in_background start result (internal/tools/builtin
// backgroundStartText).
func backgroundStart(out string) (id, file string, ok bool) {
	const lead, mid = "Command running in background with ID: ", ". Output is being written to: "
	rest, found := strings.CutPrefix(out, lead)
	if !found {
		return "", "", false
	}
	i := strings.Index(rest, mid)
	if i <= 0 {
		return "", "", false
	}
	id, rest = rest[:i], rest[i+len(mid):]
	j := strings.Index(rest, ". You will be notified")
	if j <= 0 {
		return "", "", false
	}
	return id, rest[:j], true
}

// bashOutputChars is Claude Code's Bash output limit
// (BASH_MAX_OUTPUT_LENGTH's default): the stdout of a persisted
// output's tool_use_result is its first 30000 characters.
const bashOutputChars = 30000

// persistedFile is the file a <persisted-output> block names.
func persistedFile(out string) (string, bool) {
	const lead = "<persisted-output>\nOutput too large ("
	rest, ok := strings.CutPrefix(out, lead)
	if !ok {
		return "", false
	}
	_, rest, ok = strings.Cut(rest, "). Full output saved to: ")
	if !ok {
		return "", false
	}
	file, _, ok := strings.Cut(rest, "\n")
	return file, ok && file != ""
}

// persistedStart reads the first n characters (UTF-16 units, as
// JavaScript counts) of a saved output and the file's size.
func persistedStart(file string, n int) (string, int64, error) {
	f, err := os.Open(file)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", 0, err
	}
	b, err := io.ReadAll(io.LimitReader(f, int64(4*n)))
	if err != nil {
		return "", 0, err
	}
	s := strings.ToValidUTF8(string(b), "\uFFFD")
	units := 0
	for i, r := range s {
		w := 1
		if r >= 0x10000 {
			w = 2
		}
		if units+w > n {
			s = s[:i]
			break
		}
		units += w
	}
	return s, st.Size(), nil
}

// ccErrorResult is the tool_use_result of a failed call: its text
// behind "Error: ", as an error is printed. A failure of the call
// itself ("Error calling tool (Edit): EISDIR: …") and an input the
// schema refused ("InputValidationError: …") have no "Error: " (Claude
// Code 2.1.358, live, parity runs oddedit, oddedit2, oddsearch).
func ccErrorResult(text string) string {
	if strings.HasPrefix(text, "Error calling tool (") || strings.HasPrefix(text, "InputValidationError: ") {
		return text
	}
	return "Error: " + text
}

// ccInputChanged reports a result whose call ran with an input a
// PreToolUse hook changed (content input_changed, feature
// tool_input_changed).
func ccInputChanged(content json.RawMessage) bool {
	var c struct {
		Changed bool `json:"input_changed"`
	}
	_ = json.Unmarshal(content, &c)
	return c.Changed
}

// ccInputIssues is the validator's message of a result whose input
// the schema refused (content input_issues, feature tool_input_issues).
func ccInputIssues(content json.RawMessage) string {
	var c struct {
		Issues string `json:"input_issues"`
	}
	_ = json.Unmarshal(content, &c)
	return c.Issues
}

// toolUseErrorText is a failed call's text without the
// <tool_use_error> wrapper the model is sent.
func toolUseErrorText(out string) string {
	t := strings.TrimSpace(out)
	if inner, ok := strings.CutPrefix(t, "<tool_use_error>"); ok {
		if inner, ok = strings.CutSuffix(inner, "</tool_use_error>"); ok {
			return strings.TrimPrefix(inner, "Error: ")
		}
	}
	return out
}

// ccAgentResult adds what the session knows of the Agent call's child
// to its tool_use_result, with Claude Code 2.1.337's keys: agentType and
// resolvedModel on both shapes; on a completed one totalDurationMs,
// totalTokens, totalToolUseCount, usage and, for an agent isolated in a
// worktree, worktreeBranch.
func ccAgentResult(res map[string]any, a *state.Subagent) {
	if a == nil {
		return
	}
	// Claude Code 2.1.351's async_launched object has no agentType
	// (parity harness agent.stream-json).
	if a.Type != "" && res["status"] != "async_launched" {
		res["agentType"] = a.Type
	}
	if a.Model != "" {
		res["resolvedModel"] = a.Model
	}
	if res["status"] != "completed" {
		return
	}
	res["totalDurationMs"] = a.DurationMs
	res["totalToolUseCount"] = a.ToolUseCount
	if u := a.Usage; u != nil {
		res["totalTokens"] = a.TotalTokens()
		res["totalToolUseCount"] = max(u.ToolCalls, a.ToolUseCount)
		if a.LastUsage != nil {
			u = a.LastUsage // Claude Code's usage is the last request's
		}
		// The other keys as Claude Code 2.1.358 writes them for a
		// response that reports none of them (live, oddagent/fg).
		res["usage"] = map[string]any{"input_tokens": u.InputTokens, "output_tokens": u.OutputTokens,
			"cache_read_input_tokens": u.CacheReadTokens, "cache_creation_input_tokens": u.CacheWriteTokens,
			"server_tool_use": map[string]any{"web_search_requests": 0, "web_fetch_requests": 0}, "service_tier": "standard",
			"output_tokens_details": map[string]any{"thinking_tokens": 0},
			"cache_creation":        map[string]any{"ephemeral_1h_input_tokens": 0, "ephemeral_5m_input_tokens": 0},
			"inference_geo":         "", "iterations": []any{}, "speed": "standard", "fallback_credit": nil}
	} else if a.Tokens > 0 {
		res["totalTokens"] = a.Tokens
	}
	if a.WorktreeBranch != "" {
		res["worktreeBranch"] = a.WorktreeBranch
	}
}

// ccWorktreeDecision takes the reason_type off a call of EnterWorktree
// or ExitWorktree that the tool itself let run: no rule names it and the
// mode did not decide ("mode" stays in bypassPermissions; Claude Code
// 2.1.358, live, parity run oddwt and probes p_*).
func ccWorktreeDecision(name string, decision map[string]any, content json.RawMessage) {
	if (name == "EnterWorktree" || name == "ExitWorktree") && decision["reason_type"] == "rule" && !ccAllowedByRule(content) {
		delete(decision, "reason_type")
	}
}

// ccWorktreeParts is tool_result_meta's "parts" of an EnterWorktree that
// moved the session: which worktree, then what that means (Claude Code
// 2.1.358, live, parity run oddwt); an agent's is one part.
func ccWorktreeParts(out string) []map[string]any {
	if !strings.HasPrefix(out, "Created worktree at ") && !strings.HasPrefix(out, "Entered worktree at ") && !strings.HasPrefix(out, "Resumed worktree at ") {
		return nil
	}
	n := func(s string) int { return len(utf16.Encode([]rune(s))) }
	i := strings.Index(out, " The session is now working in the worktree.")
	if i < 0 {
		return []map[string]any{{"kind": "other", "length": n(out)}}
	}
	return []map[string]any{{"kind": "other", "length": n(out[:i])}, {"kind": "wording", "length": n(out[i:])}}
}

// ccAgentParts is tool_result_meta's "parts" of a finished agent's
// result (Claude Code 2.1.358, live, parity run oddagent/fg: note 84,
// wording 475, report 15, other 1, wording 192 for a 767 character
// result): the notes above the frame, the frame up to "The report
// follows:", the indented report, the line break after it and the
// trailer (agentId, usage). nil for a result without the frame.
func ccAgentParts(out string) []map[string]any {
	i := strings.Index(out, handback.Lead)
	if i < 0 || !strings.HasPrefix(out[i:], handback.Frame+"\n") {
		return nil
	}
	j := i + len(handback.Frame) + 1
	n := func(s string) int { return len(utf16.Encode([]rune(s))) }
	var parts []map[string]any
	add := func(kind, s string) {
		if s != "" {
			parts = append(parts, map[string]any{"kind": kind, "length": n(s)})
		}
	}
	// The note's part is there without a note too, 0 long (probe
	// oddcount of round 7).
	parts = append(parts, map[string]any{"kind": "note", "length": n(out[:i])})
	add("wording", out[i:j])
	k := strings.LastIndex(out[j:], "\nagentId: ")
	if k < 0 {
		add("report", out[j:])
		return parts
	}
	add("report", out[j:j+k])
	add("other", "\n")
	add("wording", out[j+k+1:])
	return parts
}

// ccAgentTotals adds the totals sxh-daemon wrote on the Agent call's
// tool_result item (docs/protocol/turns.md) to a completed
// tool_use_result, under Claude Code 2.1.337's keys: totalTokens,
// totalToolUseCount, totalDurationMs, resolvedModel, toolsUsed (when
// any), modelsUsed (when several) and toolStats {readCount, searchCount,
// bashCount, editFileCount, linesAdded, linesRemoved, otherToolCount}.
// They win over what the session's agent state gave: they are the
// run's own figures. toolStats is left out for a run that called no tool
// it counts (2.1.358, live, probe oddcount/no and ag of round 7).
func ccAgentTotals(res map[string]any, content json.RawMessage) {
	if res["status"] != "completed" {
		return
	}
	var c struct {
		TotalTokens  *int64          `json:"total_tokens"`
		ToolUseCount *int64          `json:"total_tool_use_count"`
		DurationMs   *int64          `json:"total_duration_ms"`
		Model        string          `json:"resolved_model"`
		ToolsUsed    []string        `json:"tools_used"`
		ModelsUsed   []string        `json:"models_used"`
		ToolStats    json.RawMessage `json:"tool_stats"`
	}
	if json.Unmarshal(content, &c) != nil {
		return
	}
	if c.TotalTokens != nil {
		res["totalTokens"] = *c.TotalTokens
	}
	if c.ToolUseCount != nil {
		res["totalToolUseCount"] = *c.ToolUseCount
	}
	if c.DurationMs != nil {
		res["totalDurationMs"] = *c.DurationMs
	}
	if c.Model != "" {
		res["resolvedModel"] = c.Model
	}
	if _, framed := res["harnessSectionHash"]; framed {
		// Claude Code 2.1.358 (live, oddagent/fg): the tools of the note
		// above the report ("Bash, Edit, Read, Write" for an agent that
		// also called Glob, Grep and TodoWrite), not every tool called.
		line, _ := res["toolsUsedLine"].(string)
		if noted := handback.NotedTools(line); len(noted) > 0 {
			res["toolsUsed"] = noted
		}
	} else if len(c.ToolsUsed) > 0 {
		res["toolsUsed"] = c.ToolsUsed
	}
	if len(c.ModelsUsed) > 1 {
		res["modelsUsed"] = c.ModelsUsed
	}
	stats := map[string]int64{}
	_ = json.Unmarshal(c.ToolStats, &stats)
	counted := false
	for _, n := range stats {
		counted = counted || n != 0
	}
	delete(res, "toolStats")
	if counted {
		out := map[string]any{}
		for _, k := range []string{"readCount", "searchCount", "bashCount", "editFileCount", "linesAdded", "linesRemoved", "otherToolCount"} {
			out[k] = stats[k]
		}
		res["toolStats"] = out
	}
}

// firstWord is s up to its first space.
func firstWord(s string) string {
	if i := strings.IndexByte(s, ' '); i > 0 {
		return s[:i]
	}
	return s
}

// lineValue is the rest of the first line of text that starts with
// prefix ("" when none does).
func lineValue(text, prefix string) string {
	for _, l := range strings.Split(text, "\n") {
		if v, ok := strings.CutPrefix(l, prefix); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// numberedContent turns Read's numbered lines ("1\talpha") back into
// the file's text, with the first line number and the line count.
func numberedContent(out string) (content string, start, n int) {
	lines := strings.Split(out, "\n")
	var b strings.Builder
	start = 1
	for i, l := range lines {
		num, text, ok := strings.Cut(l, "\t")
		v, err := strconv.Atoi(strings.TrimSpace(num))
		if !ok || err != nil {
			return out, 1, len(lines)
		}
		if i == 0 {
			start = v
		}
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(text)
	}
	return b.String(), start, len(lines)
}

// ccStart is a response's message.started: Claude Code's message_start
// carries its message id and usage.
type ccStart struct {
	id    string
	usage map[string]any
}

// ccStream is the open streamed message of --include-partial-messages.
type ccStream struct {
	id        string // api_message_id: the first item of the response
	block     string // the item of the open content block
	index     int    // its index
	started   bool
	startedAt time.Time
	// pending maps the items of ended content blocks to their indexes:
	// Claude Code writes a block's assistant message before its
	// content_block_stop, so the stop waits for the item.
	pending map[string]int
	// stopped: the response ended; message_delta and message_stop
	// follow the last content_block_stop.
	stopped    bool
	stopReason any
	output     int64
	at         state.Event
	// calls: the tool calls of the response whose items have not come
	// yet (usage.recorded tool_calls). Their blocks are written with
	// their items (ccStreamCall); message_delta and message_stop wait
	// for the last one.
	calls int
}

func (r headlessRun) streamEvent(e state.Event, event map[string]any, extra map[string]any) {
	c := r.cc
	msg := map[string]any{"type": "stream_event", "event": event, "session_id": r.sid, "parent_tool_use_id": nil,
		"uuid":           ccUUID(r.sid, "stream", c.stream.id, fmt.Sprint(e.Sequence), fmt.Sprint(event["type"]), fmt.Sprint(len(c.written))),
		"api_message_id": c.stream.id}
	for k, v := range extra {
		msg[k] = v
	}
	r.emit(msg)
}

// ccStreamBegin opens the streamed message of a response: message_start
// with the provider's message id and usage (id is used without them).
func (r headlessRun) ccStreamBegin(e state.Event, id string) {
	c := r.cc
	st := &c.stream
	{ // (one block: the message's own values)
		usage := map[string]any{"input_tokens": 0, "output_tokens": 0, "cache_creation_input_tokens": 0, "cache_read_input_tokens": 0}
		// The provider's message id and message_start usage, as Claude
		// Code writes them (api_message_id, begun_message_ids).
		if ns := c.nextStart; ns != nil {
			if ns.id != "" {
				id = ns.id
			}
			for k, v := range ns.usage {
				usage[k] = v
			}
			c.nextStart = nil
		}
		*st = ccStream{id: id, started: true, index: -1, pending: map[string]int{}, calls: st.calls,
			stopped: st.stopped, stopReason: st.stopReason, output: st.output, at: st.at}
		c.noteBegun(id)
		ttft := int64(0)
		if !c.turnStart.IsZero() {
			ttft = max(time.Since(c.turnStart).Milliseconds(), 0)
		}
		r.streamEvent(e, map[string]any{"type": "message_start", "message": map[string]any{"id": id, "type": "message",
			"role": "assistant", "model": c.model, "content": []any{}, "stop_reason": nil, "stop_sequence": nil,
			"usage": usage}},
			map[string]any{"ttft_ms": ttft, "thinking_display": "updates"})
	}
}

// ccStreamCall writes the stream events of a tool call's block before
// its assistant message: message_start when the response streamed
// nothing before (a response that is only calls), content_block_start
// with the call's id and name and an empty input, and one
// content_block_delta with the whole input as an input_json_delta.
// Claude Code 2.1.358 (live, parity runs sdk/foldint and sdk/requeue):
// message_start, content_block_start, content_block_delta, the
// assistant message, content_block_stop, message_delta, message_stop.
// It reports whether the block was written: only for a response whose
// usage.recorded told its calls (feature usage_tool_calls).
func (r headlessRun) ccStreamCall(itemID, responseID string, block map[string]any) bool {
	c := r.cc
	st := &c.stream
	if !r.partial || st.calls <= 0 {
		return false
	}
	e := st.at
	if !st.started {
		r.ccStreamBegin(e, firstOf(responseID, itemID))
	}
	if st.block != "" {
		st.pending[st.block] = st.index
		st.block = ""
		r.ccStreamFlush(false)
	}
	st.index++
	input, _ := json.Marshal(block["input"])
	r.streamEvent(e, map[string]any{"type": "content_block_start", "index": st.index,
		"content_block": map[string]any{"type": "tool_use", "id": block["id"], "name": block["name"], "input": map[string]any{}}}, nil)
	r.streamEvent(e, map[string]any{"type": "content_block_delta", "index": st.index,
		"delta": map[string]any{"type": "input_json_delta", "partial_json": string(input)}}, nil)
	return true
}

// ccStreamCallEnd closes a tool call's block once its assistant message
// is written; the last one lets the message end (ccStreamFlush).
func (r headlessRun) ccStreamCallEnd(itemID string) {
	st := &r.cc.stream
	st.pending[itemID] = st.index
	st.calls--
}

// ccStreamDelta writes Claude Code's stream events for one streamed
// chunk: message_start before a response's first chunk (with ttft_ms
// and thinking_display), content_block_start and content_block_stop
// around each item, then the delta.
func (r headlessRun) ccStreamDelta(s *state.Session, e state.Event, itemID, delta string) {
	c := r.cc
	st := &c.stream
	if st.started && st.stopped {
		r.ccStreamFlush(true) // the previous response, whose items never came
	}
	if !st.started {
		// The response's id: the assistant message's (its response_id),
		// else the item's.
		id := itemID
		if it := s.Item(itemID); it != nil {
			var resp struct {
				ResponseID string `json:"response_id"`
			}
			if json.Unmarshal(it.Content, &resp) == nil && resp.ResponseID != "" {
				id = resp.ResponseID
			}
		}
		*st = ccStream{} // nothing of a response whose calls never came
		r.ccStreamBegin(e, id)
	}
	thinking := false
	if it := s.Item(itemID); it != nil && it.Type == state.ItemReasoning {
		thinking = true
	}
	if st.block != itemID {
		if st.block != "" {
			st.pending[st.block] = st.index
			st.at = e
			r.ccStreamFlush(false)
		}
		st.block = itemID
		st.index++
		block := map[string]any{"type": "text", "text": ""}
		if thinking {
			block = map[string]any{"type": "thinking", "thinking": "", "signature": ""}
		}
		r.streamEvent(e, map[string]any{"type": "content_block_start", "index": st.index, "content_block": block}, nil)
	}
	d := map[string]any{"type": "text_delta", "text": delta}
	if thinking {
		d = map[string]any{"type": "thinking_delta", "thinking": delta}
	}
	r.streamEvent(e, map[string]any{"type": "content_block_delta", "index": st.index, "delta": d}, nil)
}

// ccStreamStop ends the streamed message when its response is recorded:
// content_block_stop, message_delta with the stop reason and the output
// tokens, message_stop.
func (r headlessRun) ccStreamStop(e state.Event, stopReason string, output int64) {
	c := r.cc
	if !r.partial || !c.stream.started && c.stream.calls <= 0 {
		return
	}
	st := &c.stream
	if st.block != "" {
		st.pending[st.block] = st.index
		st.block = ""
	}
	st.stopped, st.output, st.at = true, output, e
	if stopReason != "" {
		st.stopReason = stopReason
	}
	r.ccStreamFlush(false)
}

// ccStreamFlush writes the content_block_stop of each ended block whose
// assistant message is written, then, once the response ended and no
// block waits, message_delta and message_stop. force writes every
// waiting stop (a new response or the result is next).
func (r headlessRun) ccStreamFlush(force bool) {
	c := r.cc
	if c == nil {
		return
	}
	st := &c.stream
	if !r.partial || !st.started {
		return
	}
	if force && !st.stopped {
		if st.block != "" {
			st.pending[st.block] = st.index
			st.block = ""
		}
		st.stopped = true
	}
	ids := make([]string, 0, len(st.pending))
	for id := range st.pending {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return st.pending[ids[i]] < st.pending[ids[j]] })
	for _, id := range ids {
		if !c.written[id] && !force {
			break // in order: a later block waits for an earlier one
		}
		r.streamEvent(st.at, map[string]any{"type": "content_block_stop", "index": st.pending[id]}, nil)
		delete(st.pending, id)
	}
	if !st.stopped || len(st.pending) > 0 || st.calls > 0 && !force {
		return
	}
	r.streamEvent(st.at, map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": st.stopReason, "stop_sequence": nil},
		"usage": map[string]any{"output_tokens": st.output}}, nil)
	r.streamEvent(st.at, map[string]any{"type": "message_stop"}, nil)
	c.stream = ccStream{}
}

// ccRetryError is Claude Code's error category of an api_retry for
// sxh's provider error kind.
func ccRetryError(kind string) string {
	switch kind {
	case "server":
		return "server_error"
	case "auth":
		return "authentication_failed"
	case "bad_request":
		return "invalid_request"
	case "rate_limit", "overloaded":
		return kind
	}
	return "unknown"
}

// ccReport is a subagent's final report as forwarded.
type ccReport struct{ uuid, text string }

func (c *ccOut) reports() map[string]ccReport {
	if c.report == nil {
		c.report = map[string]ccReport{}
	}
	return c.report
}

// ccReport returns a forwarded subagent's report.
func (r headlessRun) ccReport(child string) (ccReport, bool) {
	if r.cc == nil {
		return ccReport{}, false
	}
	rep, ok := r.cc.reports()[child]
	return rep, ok
}

// flushHeld writes the stream-json results held while a background
// agent ran (ccOut.held).
func (r headlessRun) flushHeld() {
	c := r.cc
	if c == nil {
		return
	}
	for _, res := range c.held {
		r.writeLine(res)
	}
	c.held = nil
}

// flushDeferred writes the json output held for the end of the run.
func (r headlessRun) flushDeferred() {
	r.flushHeld()
	c := r.cc
	if c == nil || c.deferred == nil {
		return
	}
	if r.verbose {
		r.writeLine(c.collected)
		c.collected = nil
	} else {
		r.writeLine(*c.deferred)
	}
	c.deferred = nil
}

// ccEditPatch completes an Edit's tool_use_result as Claude Code 2.1.351
// writes it (parity harness files.stream-json): originalFile, the file
// before the edit, and structuredPatch, its hunks with up to 3 lines of
// context ({oldStart, oldLines, newStart, newLines, lines}). The file
// as it is now and the item's edit hunks (feature edit_hunks) give the
// file before; without them the fields stay as they are.
func ccEditPatch(res map[string]any, content json.RawMessage) {
	var c struct {
		Edit *struct {
			Path  string       `json:"path"`
			Hunks []ccEditHunk `json:"hunks"`
		} `json:"edit"`
		// OldNewline: whether the file ended in a newline before (a
		// Write; an Edit keeps the file's ending).
		// Unseen, Nearby: an Edit of a file the session had not seen,
		// and the lines its result lists (absent: none are listed).
		Change struct {
			OldNewline *bool   `json:"old_newline"`
			Unseen     bool    `json:"unseen"`
			Nearby     *string `json:"nearby"`
			// Original: the file's text before the change, and whether
			// the text after it ends with a newline (feature
			// tool_result_file_change; an older daemon sends neither,
			// and the file as it is now is patched back).
			Original   *string `json:"original"`
			NewNewline bool    `json:"new_newline"`
		} `json:"file_change"`
	}
	if json.Unmarshal(content, &c) != nil {
		return
	}
	if c.Change.Unseen {
		// Claude Code 2.1.358 (live, parity runs oddedit, oddedit2).
		res["contentNotInModelContext"] = true
		if c.Change.Nearby != nil {
			res["nearbyLines"] = *c.Change.Nearby
		}
	}
	if c.Change.Original != nil {
		var hunks []ccEditHunk
		if c.Edit != nil {
			hunks = c.Edit.Hunks
		}
		ccPatchFromOriginal(res, *c.Change.Original, c.Change.NewNewline, hunks)
		return
	}
	if c.Edit == nil || len(c.Edit.Hunks) == 0 {
		return
	}
	path, _ := res["filePath"].(string)
	if path == "" {
		path = c.Edit.Path
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	now := string(data)
	trailing := strings.HasSuffix(now, "\n")
	newLines := strings.Split(strings.TrimSuffix(now, "\n"), "\n")
	if now == "" {
		newLines = nil
	}
	// The file before: each hunk's new lines put back to its old ones,
	// from the last hunk up.
	oldLines := append([]string(nil), newLines...)
	for i := len(c.Edit.Hunks) - 1; i >= 0; i-- {
		h := c.Edit.Hunks[i]
		at := h.NewStart - 1
		if at < 0 || at+len(h.NewLines) > len(oldLines) {
			return
		}
		for k, l := range h.NewLines {
			if oldLines[at+k] != l {
				return // the file changed since
			}
		}
		oldLines = append(oldLines[:at], append(append([]string(nil), h.OldLines...), oldLines[at+len(h.NewLines):]...)...)
	}
	original := strings.Join(oldLines, "\n")
	trailingNow := trailing
	if c.Change.OldNewline != nil {
		trailing = *c.Change.OldNewline
	}
	// A last line with no newline is marked as diff does (Claude Code
	// 2.1.358, live, parity run oddedit: a Write over "no newline").
	const noNewlineMark = "\\ No newline at end of file"
	oldEnded := trailing
	if trailing && len(oldLines) > 0 {
		original += "\n"
	}
	res["originalFile"] = original
	if patch := ccRenderPatch(oldLines, len(newLines), oldEnded, trailingNow, c.Edit.Hunks); patch != nil {
		res["structuredPatch"] = patch
	}
}

// ccEditHunk is a hunk of a tool_result item's edit: 1-based starts,
// the lines taken out and the lines put in.
type ccEditHunk struct {
	OldStart int      `json:"old_start"`
	NewStart int      `json:"new_start"`
	OldLines []string `json:"old_lines"`
	NewLines []string `json:"new_lines"`
}

// ccPatchFromOriginal sets originalFile and structuredPatch from the
// file's text before the change, as Claude Code 2.1.358 writes them
// (live, parity runs oddedit and oddedit2): the text with "\r\n" read
// as "\n" and U+FEFF first for a file with a byte-order mark, which is
// then on the first line of both sides of the patch; a Write's patch
// takes the file's lines out and puts the content's in, and its content
// has the mark too; an Edit with an empty old_string puts new_string's
// lines into the empty file.
func ccPatchFromOriginal(res map[string]any, original string, newEnded bool, hunks []ccEditHunk) {
	const bom = "\ufeff"
	lines := func(text string) []string {
		if text == "" {
			return nil
		}
		return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	}
	text := strings.TrimPrefix(original, bom)
	marked := text != original
	oldLines := lines(text)
	res["originalFile"] = original
	if content, ok := res["content"].(string); ok && res["type"] == "update" {
		hunks = []ccEditHunk{{OldStart: 1, NewStart: 1, OldLines: oldLines, NewLines: lines(content)}}
		newEnded = strings.HasSuffix(content, "\n")
		if marked {
			res["content"] = bom + content
		}
	} else if len(hunks) == 0 {
		put, _ := res["newString"].(string)
		if text != "" || put == "" {
			return
		}
		hunks = []ccEditHunk{{OldStart: 1, NewStart: 1, NewLines: lines(put)}}
	}
	newCount := len(oldLines)
	for _, h := range hunks {
		if h.OldStart < 1 || h.OldStart-1+len(h.OldLines) > len(oldLines) {
			return // not this file's hunks
		}
		newCount += len(h.NewLines) - len(h.OldLines)
	}
	patch := ccRenderPatch(oldLines, newCount, text == "" || strings.HasSuffix(text, "\n"), newEnded, hunks)
	if patch == nil {
		return
	}
	if marked {
		for _, h := range patch {
			h := h.(map[string]any)
			if h["oldStart"] != 1 {
				continue
			}
			ls := h["lines"].([]string)
			if len(ls) == 0 {
				continue
			}
			first := ls[0]
			ls[0] = first[:1] + bom + first[1:]
			if first[0] != '-' {
				continue // the first line stays: one line for both sides
			}
			for k, l := range ls {
				if l[0] == '+' {
					ls[k] = "+" + bom + l[1:]
					break
				}
			}
		}
	}
	res["structuredPatch"] = patch
}

// ccRenderPatch is structuredPatch: the hunks with up to 3 lines of
// context from oldLines, the file's lines before. newCount is the
// number of lines after; oldEnded and trailingNow say whether the text
// before and after ends with a newline (a last line without one is
// marked as diff does).
func ccRenderPatch(oldLines []string, newCount int, oldEnded, trailingNow bool, hunks []ccEditHunk) []any {
	const noNewlineMark = "\\ No newline at end of file"
	const ctxLines = 3
	// A hunk: 0-based starts and ends (exclusive), context included.
	type span struct{ oldStart, oldEnd, newStart, newEnd int }
	var patch []any
	var cur *span
	var lines []string
	closeHunk := func() {
		if cur == nil {
			return
		}
		after := min(ctxLines, len(oldLines)-cur.oldEnd)
		for k := 0; k < after; k++ {
			lines = append(lines, " "+oldLines[cur.oldEnd+k])
		}
		cur.oldEnd += after
		cur.newEnd += after
		patch = append(patch, map[string]any{"oldStart": cur.oldStart + 1, "oldLines": cur.oldEnd - cur.oldStart,
			"newStart": cur.newStart + 1, "newLines": cur.newEnd - cur.newStart, "lines": lines})
		cur, lines = nil, nil
	}
	for _, h := range hunks {
		// The lines a hunk leaves as they were are context (Claude
		// Code's line diff: "-alpha line", "+beta line", " second line").
		for len(h.OldLines) > 0 && len(h.NewLines) > 0 && h.OldLines[0] == h.NewLines[0] {
			h.OldLines, h.NewLines = h.OldLines[1:], h.NewLines[1:]
			h.OldStart++
			h.NewStart++
		}
		for len(h.OldLines) > 0 && len(h.NewLines) > 0 && h.OldLines[len(h.OldLines)-1] == h.NewLines[len(h.NewLines)-1] {
			h.OldLines, h.NewLines = h.OldLines[:len(h.OldLines)-1], h.NewLines[:len(h.NewLines)-1]
		}
		o, n := h.OldStart-1, h.NewStart-1
		if cur != nil && o-cur.oldEnd > 2*ctxLines {
			closeHunk() // too far for the contexts to meet
		}
		if cur == nil {
			before := min(ctxLines, o)
			cur = &span{oldStart: o - before, oldEnd: o - before, newStart: n - before, newEnd: n - before}
		}
		for k := cur.oldEnd; k < o; k++ {
			lines = append(lines, " "+oldLines[k])
		}
		cur.newEnd += o - cur.oldEnd
		cur.oldEnd = o
		for k, l := range h.OldLines {
			lines = append(lines, "-"+l)
			if !oldEnded && cur.oldEnd+k == len(oldLines)-1 {
				lines = append(lines, noNewlineMark)
			}
		}
		for k, l := range h.NewLines {
			lines = append(lines, "+"+l)
			if !trailingNow && cur.newEnd+k == newCount-1 {
				lines = append(lines, noNewlineMark)
			}
		}
		cur.oldEnd += len(h.OldLines)
		cur.newEnd += len(h.NewLines)
	}
	closeHunk()
	return patch
}

// addModelUsage adds two modelUsage maps: the counts and costs add up,
// the model's limits and name are b's.
func addModelUsage(a, b map[string]ccModelUsage) map[string]ccModelUsage {
	out := make(map[string]ccModelUsage, len(a)+len(b))
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		u, ok := out[k]
		if !ok {
			out[k] = v
			continue
		}
		u.InputTokens += v.InputTokens
		u.OutputTokens += v.OutputTokens
		u.CacheReadInputTokens += v.CacheReadInputTokens
		u.CacheCreationInputTokens += v.CacheCreationInputTokens
		u.WebSearchRequests += v.WebSearchRequests
		u.ThinkingTokens += v.ThinkingTokens
		u.CacheCreation5m += v.CacheCreation5m
		u.CacheCreation1h += v.CacheCreation1h
		if v.CostUSD != nil {
			c := *v.CostUSD
			if u.CostUSD != nil {
				c += *u.CostUSD
			}
			u.CostUSD = &c
		}
		u.ContextWindow, u.MaxOutputTokens, u.CanonicalModel = v.ContextWindow, v.MaxOutputTokens, v.CanonicalModel
		u.CostBasis, u.Provider = v.CostBasis, v.Provider
		out[k] = u
	}
	return out
}

// ccListedServer is what the init's mcp_servers needs of an mcp.list
// entry.
type ccListedServer struct {
	Name   string         `json:"name"`
	Status string         `json:"status"`
	Scope  string         `json:"scope"`
	Plugin string         `json:"plugin"`
	Order  int            `json:"order"`
	Tools  []ccListedTool `json:"tools"`
}

// ccListedTool is what tool_use_meta needs of a server's tool: the
// server's name for it, sxh's, and the title in its annotations.
type ccListedTool struct {
	Name            string `json:"name"`
	ToolName        string `json:"tool_name"`
	AnnotationTitle string `json:"annotation_title"`
	server          string
}

// ccInitServers is the init's mcp_servers as Claude Code 2.1.358 prints
// it (live, capture cc-2.1.358/extensions-runtime, cases in1 and in3):
// by scope and then as written (mcp.list's order), a server that has not
// answered yet as "pending".
func ccInitServers(list []ccListedServer, sdk func(string) bool) []any {
	list = append([]ccListedServer(nil), list...)
	sort.SliceStable(list, func(i, j int) bool { return list[i].Order < list[j].Order })
	servers := make([]any, 0, len(list))
	for _, sv := range list {
		// A plugin's server is "plugin:<plugin>:<server>" (Claude
		// Code 2.1.358, live; its tools are mcp__plugin_<plugin>_<server>__*).
		if own, ok := strings.CutPrefix(sv.Name, "plugin_"+sv.Plugin+"_"); ok && sv.Plugin != "" {
			sv.Name = "plugin:" + sv.Plugin + ":" + own
		}
		if sv.Status == "connecting" || sv.Status == "idle" {
			sv.Status = "pending"
		}
		e := map[string]any{"name": sv.Name, "status": sv.Status}
		if sv.Scope != "" {
			e["source"] = sv.Scope
		}
		if sdk != nil && sdk(sv.Name) {
			e["source"] = "sdk" // a server the SDK host serves (mcp_message)
		}
		servers = append(servers, e)
	}
	return servers
}

// ccListedCommand is what the slash command order needs of a
// commands.list entry.
type ccListedCommand struct {
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Scope       string `json:"scope"`
	Source      string `json:"source"`
	Plugin      string `json:"plugin"`
	Unlisted    bool   `json:"unlisted"`
	Undescribed bool   `json:"undescribed"`
}

// ccSlashOrder is the init's slash_commands and skills in Claude Code
// 2.1.358's order (also initialize's commands; live, capture
// cc-2.1.358/extensions-runtime, cases sk2, sk3 and in1). slash_commands:
// the user's skills, the project's, the custom commands (each group by
// name, letter case aside), /compact, a plugin's commands and skills,
// the other front commands, the bundled skills, then the other built-in
// commands print mode runs. skills: the user's and the project's whose
// frontmatter has a description, the bundled workflow, the plugins', the
// bundled ones.
func ccSlashOrder(cmds []ccListedCommand) (slash, skills []string) {
	slash, skills = []string{}, []string{}
	var all, userSkills, projectSkills, otherSkills, pluginSkills, pluginCommands, workflows, bundled, custom []string
	undescribed := map[string]bool{}
	for _, c := range cmds {
		if c.Unlisted {
			continue // bare mode: runs as /name, listed nowhere
		}
		all = append(all, c.Name)
		// Claude Code lists its bundled workflow (/deep-research) among
		// the skills, and /init and /security-review among the built-in
		// commands (captured).
		bundledWorkflow := c.Source == "workflow" && c.Scope == "bundled"
		skill := (c.Kind == "skill" && !containsString(ccPrintCommands, c.Name)) || bundledWorkflow
		plugin := c.Plugin != "" || strings.HasPrefix(c.Source, "plugin:")
		switch {
		case bundledWorkflow:
			workflows = append(workflows, c.Name)
		case skill && plugin:
			pluginSkills = append(pluginSkills, c.Name)
		case skill && c.Scope == "user":
			userSkills = append(userSkills, c.Name)
		case skill && c.Scope == "bundled":
			bundled = append(bundled, c.Name)
		case skill && c.Scope == "project":
			projectSkills = append(projectSkills, c.Name)
		case skill:
			// Not seen in Claude Code (a skill an MCP server serves):
			// after the bundled ones, where sxh had them.
			otherSkills = append(otherSkills, c.Name)
		case plugin:
			pluginCommands = append(pluginCommands, c.Name)
		default:
			custom = append(custom, c.Name)
		}
		if skill && c.Undescribed {
			undescribed[c.Name] = true
		}
	}
	for _, l := range [][]string{userSkills, projectSkills, pluginSkills, pluginCommands, custom} {
		sort.SliceStable(l, func(i, j int) bool { return strings.ToLower(l[i]) < strings.ToLower(l[j]) })
	}
	bundled = ccOrder(append(workflows, bundled...), ccSkillOrder)
	builtin := printCommandNames(all...)
	var front, customs, rest []string
	for _, name := range ccFrontCommands {
		if containsString(bundled, name) || ccFrontBuiltin(name) {
			front = append(front, name)
		}
	}
	for _, name := range custom {
		if !containsString(builtin, name) && !containsString(front, name) {
			customs = append(customs, name)
		}
	}
	for _, name := range bundled {
		if !containsString(front, name) {
			rest = append(rest, name)
		}
	}
	own := append(append([]string{}, userSkills...), projectSkills...)
	slash = append(append(slash, own...), customs...)
	plugins := append(append([]string{}, pluginCommands...), pluginSkills...)
	if len(front) > 0 && front[0] == "compact" {
		slash = append(append(append(slash, "compact"), plugins...), front[1:]...)
	} else {
		slash = append(append(slash, plugins...), front...)
	}
	slash = append(append(append(slash, rest...), otherSkills...), builtin...)

	for _, name := range own {
		if !undescribed[name] {
			skills = append(skills, name)
		}
	}
	for _, name := range bundled {
		if containsString(workflows, name) {
			skills = append(skills, name)
		}
	}
	skills = append(skills, pluginSkills...)
	for _, name := range bundled {
		if !containsString(workflows, name) {
			skills = append(skills, name)
		}
	}
	skills = append(skills, otherSkills...)
	return slash, skills
}

// turnLimitNote is the note of a subagent that stopped at its maxTurns.
var turnLimitNote = regexp.MustCompile(`^NOTE: this agent stopped at its (\d+)-turn limit before finishing\.`)

// noSuchTool reports the result of a call that named a tool the
// session does not have.
func noSuchTool(out string) bool {
	return strings.HasPrefix(strings.TrimPrefix(out, "<tool_use_error>"), "Error: No such tool available: ")
}

// toolUseAsCalled is the tool_use block of the output: a call the model
// made by an older name of the tool is printed as it was made (Claude
// Code 2.1.358, live, parity run oddtools: KillShell {"shell_id":"x"}
// stays KillShell in the stream-json output).
func toolUseAsCalled(id, name string, args json.RawMessage, calledAs string, calledArgs json.RawMessage) map[string]any {
	if calledAs != "" {
		name = calledAs
		if len(calledArgs) > 0 {
			args = calledArgs
		}
	}
	return map[string]any{"type": "tool_use", "id": id, "name": name, "input": args}
}

// ccSearchParts is tool_result_meta's "parts" of a Grep or Glob result:
// the kinds of text the result is made of, in order, with their lengths
// in characters (Claude Code 2.1.358, live, parity run oddsearch):
//
//	Found 8 files\n<paths>      wording 13, wording 1, files n
//	<lines of matches>          hits n
//	<path:count lines>\n\nFound 8 total occurrences across 8 files.
//	                            counts n, wording 2, wording 6,
//	                            total_matches, wording 7, wording 11,
//	                            wording 8, total_files, wording 1,
//	                            wording 5, wording 1
//	No matches found, No files found      empty n
//	No entries at this offset. [Showing results with pagination = offset: 100]
//	                            past_end 25, wording, wording, wording 1
//	…\n\n[Showing results with pagination = limit: 2, offset: 2]
//	                            …, wording, wording 8, limit, (wording), wording 1
//
// nil for a text that is none of these (an error has no parts).
func ccSearchParts(tool, out string) []any {
	n := func(s string) int { return len([]rune(s)) }
	part := func(kind, text string) any { return map[string]any{"kind": kind, "length": n(text)} }
	var parts []any
	body := out
	// The pagination note at the end.
	var tail []any
	if i := strings.LastIndex(body, "[Showing results with pagination ="); i >= 0 && strings.HasSuffix(body, "]") {
		lead := i
		for _, sep := range []string{"\n\n", ". "} {
			if strings.HasSuffix(body[:i], sep) {
				lead = i - len(sep)
			}
		}
		head, rest := body[lead:i]+"[Showing results with pagination =", strings.TrimSuffix(body[i+len("[Showing results with pagination ="):], "]")
		tail = append(tail, part("wording", head))
		if l, after, ok := strings.Cut(strings.TrimPrefix(rest, " limit: "), ","); strings.HasPrefix(rest, " limit: ") {
			tail = append(tail, part("wording", " limit: "), part("limit", l))
			if ok {
				tail = append(tail, part("wording", ","+after))
			}
		} else if rest != "" {
			tail = append(tail, part("wording", rest))
		}
		tail = append(tail, part("wording", "]"))
		body = body[:lead]
	}
	switch {
	case body == "No matches found" || body == "No files found":
		parts = append(parts, part("empty", body))
	case body == "No entries at this offset":
		parts = append(parts, part("past_end", body))
	case tool == "Glob":
		parts = append(parts, part("files", body))
	case searchFoundRE.MatchString(body):
		head, rest, _ := strings.Cut(body, "\n")
		parts = append(parts, part("wording", head), part("wording", "\n"), part("files", rest))
	case searchCountRE.MatchString(body):
		m := searchCountRE.FindStringSubmatch(body)
		parts = append(parts, part("counts", m[1]), part("wording", "\n\n"), part("wording", "Found "), part("total_matches", m[2]),
			part("wording", " total "), part("wording", m[3]), part("wording", " across "), part("total_files", m[4]),
			part("wording", " "), part("wording", m[5]), part("wording", "."))
	case body != "" && !strings.HasPrefix(body, "Search failed") && !strings.HasPrefix(body, "<tool_use_error>"):
		parts = append(parts, part("hits", body))
	default:
		return nil
	}
	return append(parts, tail...)
}

var (
	searchFoundRE = regexp.MustCompile(`^Found \d+ files?\n`)
	searchCountRE = regexp.MustCompile(`(?s)^(.*)\n\nFound (\d+) total (occurrences?) across (\d+) (files?)\.$`)
)

// ccSearchResult is the tool_use_result of a Grep or Glob call that
// ran, as Claude Code 2.1.358 writes it (live, parity run oddsearch):
//
//	Grep, files: {mode, filenames, numFiles, totalFiles}
//	Grep, content: {mode, numFiles: 0, filenames: [], content, numLines, totalLines}
//	Grep, count: {mode, numFiles, filenames: [], content, numMatches}
//	  with appliedLimit and appliedOffset when the result was paged
//	Glob: {filenames, durationMs, numFiles, truncated, totalMatches, countIsComplete}
//
// The numbers are the tool's own (content); nil without them.
func ccSearchResult(tool string, input json.RawMessage, out string, content json.RawMessage) map[string]any {
	var outer struct {
		Search json.RawMessage `json:"search"`
	}
	if json.Unmarshal(content, &outer) != nil || len(outer.Search) == 0 {
		return nil
	}
	content = outer.Search
	var d struct {
		Mode       string `json:"mode"`
		NumLines   int    `json:"num_lines"`
		TotalLines int    `json:"total_lines"`
		NumMatches int    `json:"num_matches"`
		NumFiles   int    `json:"num_files"`
		TotalFiles int    `json:"total_files"`
		Count      *int   `json:"count"`
		Total      int    `json:"total"`
		Truncated  bool   `json:"truncated"`
		DurationMS int64  `json:"duration_ms"`
	}
	if json.Unmarshal(content, &d) != nil || d.Count == nil {
		return nil
	}
	var in struct {
		Offset    json.Number `json:"offset"`
		HeadLimit json.Number `json:"head_limit"`
	}
	_ = json.Unmarshal(input, &in)
	lines := func(s string) []string {
		if s == "" {
			return []string{}
		}
		return strings.Split(s, "\n")
	}
	body := out
	paged := map[string]any{}
	if i := strings.LastIndex(body, "[Showing results with pagination ="); i >= 0 && strings.HasSuffix(body, "]") {
		note := body[i:]
		body = strings.TrimSuffix(strings.TrimSuffix(body[:i], "\n\n"), ". ")
		if m := searchLimitRE.FindStringSubmatch(note); m != nil {
			n, _ := strconv.Atoi(m[1])
			paged["appliedLimit"] = n
		}
		if m := searchOffsetRE.FindStringSubmatch(note); m != nil {
			n, _ := strconv.Atoi(m[1])
			paged["appliedOffset"] = n
		}
	}
	empty := body == "No matches found" || body == "No files found" || body == "No entries at this offset"
	if empty {
		body = ""
	}
	var res map[string]any
	switch {
	case tool == "Glob":
		res = map[string]any{"filenames": lines(body), "durationMs": d.DurationMS, "numFiles": *d.Count, "truncated": d.Truncated,
			"totalMatches": d.Total, "countIsComplete": true}
	case d.Mode == "content":
		res = map[string]any{"mode": d.Mode, "numFiles": 0, "filenames": []string{}, "content": body, "numLines": d.NumLines, "totalLines": d.TotalLines}
	case d.Mode == "count":
		if m := searchCountRE.FindStringSubmatch(body); m != nil {
			body = m[1]
		}
		res = map[string]any{"mode": d.Mode, "numFiles": d.NumFiles, "filenames": []string{}, "content": body, "numMatches": d.NumMatches}
	case d.Mode == "files_with_matches":
		if searchFoundRE.MatchString(body) {
			_, body, _ = strings.Cut(body, "\n")
		}
		res = map[string]any{"mode": d.Mode, "filenames": lines(body), "numFiles": d.NumFiles, "totalFiles": d.TotalFiles}
	default:
		return nil
	}
	for k, v := range paged {
		res[k] = v
	}
	return res
}

var (
	searchLimitRE  = regexp.MustCompile(` limit: (\d+)`)
	searchOffsetRE = regexp.MustCompile(` offset: (\d+)`)
)

// keptLineUUIDs are the uuids of the lines of the items a compaction
// kept: those after throughSeq and before the compaction item comp, in
// order (a line has the uuid of its item, ccItem).
func keptLineUUIDs(items []*state.Item, comp *state.Item, throughSeq int64) []string {
	if comp == nil || throughSeq <= 0 {
		return nil
	}
	var out []string
	for _, it := range items {
		if it.Seq <= throughSeq || it.Seq >= comp.Seq || it.Seq == 0 || it.Missing {
			continue
		}
		switch it.Type {
		case state.ItemAssistant, state.ItemToolCall, state.ItemToolResult, state.ItemUser, "api_system":
			out = append(out, ccUUID(it.ID))
		}
	}
	return out
}
