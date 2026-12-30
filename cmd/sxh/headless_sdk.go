package main

// Claude Code's SDK control protocol for `sxh -p --input-format
// stream-json --output-format stream-json` (owner decision 2026-12-18;
// spec: docs/cc-parity/knowledge/15-headless-and-sdk.md "SDK control
// protocol", probes: docs/cc-parity/captures/cc-2.1.351/sdkctl).
//
// The host writes control_request lines on stdin and gets a
// control_response for each; sxh writes its own control_request lines
// (can_use_tool, hook_callback, mcp_message) and reads the host's
// control_response. Every request is answered on top of sxh-daemon's
// existing methods: nothing here needs a new daemon method.

import (
	"bytes"
	tea "charm.land/bubbletea/v2"
	"context"
	"encoding/json"
	"fmt"
	"github.com/sxh-io/sxh/internal/claudemodel"
	"io"
	"math"
	"os"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs/usageview"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// sdkCapabilities are the capabilities of Claude Code 2.1.353's
// system/init that sxh honours as Claude Code does. The rest of its 33
// (docs/cc-parity/knowledge/15-headless-and-sdk.md) name behaviours of
// requests sxh does not serve, or of hosts it does not have (Remote
// Control, cloud sessions, voice, the desktop app's panes).
var sdkCapabilities = []string{
	"interrupt_receipt_v1",
	"interrupt_cancel_queued_v1",
	"interrupt_send_now_v1",
	"interrupt_requeue_taken_v1",
	"msg_lifecycle_v1",
	"ask_user_question_unanswered_v1",
	"lifecycle_wakeup_source_v1",
	"sdk_mcp_tools_list_changed",
	"sdk_mcp_manifests",
	"reload_plugins_refuse_if_busy_v1",
	"get_usage_detached_v1",
	"mcp_set_servers_starts_in_v1", // 2.1.353
	"rewind_replaces_restart_v1",
	"rewind_replaces_restart_v2",
	"rewind_refuse_if_open_elsewhere_v1", // 2.1.353
	"lifecycle_idle_v1",
	"rewind_if_unanswered_v1", // 2.1.353
}

// sdkInitCapabilities are those of the initialize response (Claude
// Code's list there is another one: probe1; 2.1.353's has the three new
// ones too).
var sdkInitCapabilities = []string{
	"reload_plugins_refuse_if_busy_v1",
	"get_usage_detached_v1",
	"mcp_set_servers_starts_in_v1",
	"rewind_replaces_restart_v1",
	"rewind_replaces_restart_v2",
	"rewind_refuse_if_open_elsewhere_v1",
	"rewind_if_unanswered_v1",
}

// lockedWriter writes each line in one piece: the control responses
// are written from the stdin reader while a turn writes its messages.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// sdkUser is a user message read from stdin and not yet started, or a
// turn the daemon started by itself that the run follows.
type sdkUser struct {
	msg  map[string]any
	uuid string
	line string
	// adopt is a turn the daemon started by itself (a scheduled task's
	// fire), followed as the run's next turn from the event cursor
	// after; wakeup is its lifecycle wakeup_source (Claude Code 2.1.351:
	// a fire gets a fresh command uuid and started/completed without
	// queued).
	adopt  string
	after  int64
	wakeup string
	// n numbers the message; text is its prompt; local: a slash command
	// (or an empty message), which runs here at its turn; held: the
	// daemon's queue did not take it.
	n      int
	text   string
	images []daemonlink.SubmitImage
	local  bool
	held   bool
	// turnID is the daemon's queued turn that carries the message while
	// a turn works (headless_sdk_fold.go); the run follows it from the
	// event cursor after.
	turnID string
	// begun: its started line is written (waitBehind).
	begun bool
	// requeueMS is requeue_if_interrupted_within_ms (0 without).
	requeueMS int
}

// sdkCtl serves the control protocol of one `sxh -p` run.
type sdkCtl struct {
	// behind: the first message of the queue waits in the daemon's queue
	// behind a turn the run has not followed yet (waitBehind).
	behind bool
	link   daemonlink.Link
	caps   daemonlink.Capabilities
	// maxTurns: --max-turns, sent with each prompt the control queues
	// (headlessRun.submitLimit).
	maxTurns float64
	sid      string
	out      io.Writer
	errw     io.Writer
	// stdio: --permission-prompt-tool stdio; the host answers the
	// permission prompts with can_use_tool.
	stdio bool
	// bypassLaunched: --dangerously-skip-permissions (or its allow
	// flag) was given, so bypassPermissions may be set.
	bypassLaunched bool
	// levels: proactivity levels are on (--proactivity, or the host's
	// initialize with proactivity: true); bare: a bare session, where
	// they never are (headless_sdk_proactivity.go).
	levels, bare bool
	// sdkMCP are the servers of type "sdk" of --mcp-config: the host
	// serves them (mcp_message).
	sdkMCP []string

	mu       sync.Mutex
	queue    []sdkUser
	wake     chan struct{}
	idleWake chan struct{}
	eof      bool
	rewound  map[string]bool // rewoundTask
	ended    bool            // end_session, or a fatal input error
	exitCode int
	turn     string // the running turn
	// cutPending: an interrupt came for a message whose turn had no id
	// yet; setTurn stops the turn.
	cutPending bool
	running    *sdkUser
	pending    map[string]chan sdkReply
	decided    map[string]string // call id -> "allow" | "deny" (can_use_tool)
	asked      map[string]bool   // approval ids sent as can_use_tool
	hooks      *sdkHooks
	// called: the main conversation's calls whose assistant line is
	// written (closed), or that a PreToolUse callback waits for (open).
	called map[string]chan struct{}
	mcp    *sdkMCPProxy
	served map[string]bool // SDK MCP servers registered with the daemon
	// The order of an SDK server's first messages (headless_sdk_init.go
	// serveSDKMCP): mcpInit names the servers whose initialize was
	// answered; mcpGate, while open (not nil, not closed), holds what
	// follows it back until the initialize response is written;
	// mcpReady is closed when the servers have connected (a message
	// starts after that).
	mcpInit  map[string]bool
	mcpGate  chan struct{}
	mcpReady chan struct{}
	// mcpSettling: closed when the servers have connected.
	mcpSettling chan struct{}
	// setSDK are the in-process (type sdk) servers mcp_set_servers named
	// that the host does not serve, in order: Claude Code adds them,
	// listed pending (2.1.353, capture cc-2.1.353/sdk-capabilities).
	setSDK []string
	// mcpListen are the open GET streams of the SDK servers (the
	// daemon's MCP client), which carry the host's notifications.
	mcpListen map[string][]chan []byte
	turns     map[string]string // user message uuid -> its turn
	started   bool              // a turn has started
	inited    bool
	start     time.Time
	base      string // the local endpoint of hooks and SDK MCP servers
	cutTurn   string // the turn an interrupt cancelled
	// lastSeq is the last session event a turn of the run saw: a turn
	// the daemon starts by itself is followed from there.
	lastSeq int64
	ours    map[string]bool // turns this run submitted
	history []sdkTurnLines  // the run's turns in order, with their lines
	// lastUsage is the usage of the last result (get_context_usage's
	// apiUsage: input, output, cache creation and cache read tokens).
	lastUsage map[string]any
	adopted   map[string]bool // turns the daemon started that the run followed
	// flags are the flag settings the host gave (--settings and
	// apply_flag_settings), which get_settings reports: sxh's own
	// launch flags also become flag settings, Claude Code's do not.
	flags map[string]any
	// The messages the daemon's queue carries (headless_sdk_fold.go):
	// submitMu orders the handing over against the turn loop taking the
	// next message; folded are the messages the running turn took in;
	// intWait is an interrupt whose answer waits for a put-back; noSlash
	// is --disable-slash-commands.
	submitMu sync.Mutex
	nextN    int
	folded   []sdkFold
	intWait  *sdkInterruptWait
	noSlash  bool
	// live: the running turn has not ended (a message that arrives
	// during the wait for background work runs at its turn, as before);
	// replay is --replay-user-messages.
	live   bool
	replay bool
	// reqIter is the last model request the running turn announced
	// (model.requesting's iteration).
	reqIter int
	// heldReq is a model request announced before the run read the
	// stored event of a message it takes (sdkHoldRequest).
	heldReq *sdkHeldRequest
}

// sdkReply is the host's control_response to one of sxh's requests.
type sdkReply struct {
	ok    bool
	resp  map[string]any
	error string
}

func newSDKCtl(r headlessRun, stdio, bypass bool, sdkMCP []string) *sdkCtl {
	return &sdkCtl{link: r.link, caps: r.caps, sid: r.sid, out: r.out, errw: r.errw, stdio: stdio,
		bypassLaunched: bypass, sdkMCP: sdkMCP, wake: make(chan struct{}, 1), idleWake: make(chan struct{}, 1),
		pending: map[string]chan sdkReply{}, decided: map[string]string{}, asked: map[string]bool{},
		served: map[string]bool{}, turns: map[string]string{}, ours: map[string]bool{}, adopted: map[string]bool{},
		start: time.Now(), noSlash: r.noSlash, maxTurns: r.submitLimit()}
}

func (c *sdkCtl) write(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	_, _ = c.out.Write(append(b, '\n'))
}

// success answers a request; resp nil leaves the response key out, as
// Claude Code does for the requests that return nothing.
func (c *sdkCtl) success(id string, resp any) { c.write(successLine(id, resp)) }

// successWith writes the answer and a system message that belongs to it
// in one piece: a host that sends its next request on reading the answer
// got that one's answer in between (parity run sdk/control on a busy
// machine).
func (c *sdkCtl) successWith(id string, resp any, subtype string, fields map[string]any) {
	a, err := json.Marshal(successLine(id, resp))
	b, err2 := json.Marshal(c.systemLine(subtype, fields))
	if err != nil || err2 != nil {
		return
	}
	_, _ = c.out.Write(append(append(append(a, '\n'), b...), '\n'))
}

func successLine(id string, resp any) map[string]any {
	r := map[string]any{"subtype": "success", "request_id": id}
	if resp != nil {
		r["response"] = resp
	}
	if m, ok := resp.(map[string]any); ok && m["capabilities"] != nil && m["commands"] != nil {
		// initialize: the prompts and dialogs already waiting for the
		// host (Claude Code lists them beside the answer; sxh asks
		// each again with can_use_tool, so none stays pending here).
		r["pending_permission_requests"] = []any{}
		r["pending_user_dialog_requests"] = []any{}
	}
	return map[string]any{"type": "control_response", "response": r}
}

// fail answers a request with an error; code "" leaves error_code out.
func (c *sdkCtl) fail(id, msg, code string) {
	r := map[string]any{"subtype": "error", "request_id": id, "error": msg}
	if code != "" {
		r["error_code"] = code
	}
	c.write(map[string]any{"type": "control_response", "response": r})
}

// system writes a system message with Claude Code's envelope.
func (c *sdkCtl) system(subtype string, fields map[string]any) {
	c.write(c.systemLine(subtype, fields))
}

func (c *sdkCtl) systemLine(subtype string, fields map[string]any) map[string]any {
	m := map[string]any{"type": "system", "subtype": subtype}
	for k, v := range fields {
		m[k] = v
	}
	m["uuid"] = uuid.NewString()
	m["session_id"] = c.sid
	m["written_at"] = ccTime(time.Now())
	return m
}

// lifecycle writes Claude Code's command_lifecycle message of a user
// message with a uuid (msg_lifecycle_v1: queued, started, completed,
// cancelled).
func (c *sdkCtl) lifecycle(cmdUUID, st string) { c.lifecycleWith(cmdUUID, st, nil) }

// lifecycleWith writes a command_lifecycle message with extra keys
// (idle on cancelled, wakeup_source on started), after state as in
// Claude Code's frames.
func (c *sdkCtl) lifecycleWith(cmdUUID, st string, extra map[string]any) {
	if cmdUUID == "" {
		return
	}
	m := map[string]any{"type": "command_lifecycle", "command_uuid": cmdUUID, "state": st}
	for k, v := range extra {
		m[k] = v
	}
	m["uuid"] = uuid.NewString()
	m["session_id"] = c.sid
	m["written_at"] = ccTime(time.Now())
	c.write(m)
}

// ---- input ----

// read reads stdin until it ends: control messages are served as they
// come, user messages are queued for the turn loop.
func (c *sdkCtl) read(ctx context.Context, in io.Reader, newScanner func(io.Reader) lineScanner) {
	sc := newScanner(in)
	defer func() {
		c.mu.Lock()
		c.eof = true
		c.mu.Unlock()
		c.cancelPending("Stream closed")
		c.signal()
	}()
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var msg map[string]any
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			fmt.Fprintln(c.errw, streamLineError(line))
			c.end(exitError)
			return
		}
		switch msg["type"] {
		case "control_request":
			req, ok := msg["request"].(map[string]any)
			if !ok {
				// Claude Code 2.1.351 (probe5): the run ends.
				fmt.Fprintln(c.errw, "Error: Missing request on control_request")
				c.end(exitError)
				return
			}
			id, _ := msg["request_id"].(string)
			if req["subtype"] == "mcp_set_servers" {
				// The servers' order as given (a JSON object's).
				req[setServersOrder] = jsonKeyOrder([]byte(line), "request", "servers")
			}
			go c.handle(ctx, id, req)
		case "control_response":
			c.deliver(msg)
		case "user":
			u := sdkUser{msg: msg, line: line, requeueMS: requeueOf(msg)}
			u.text, u.images = promptOf(msg["message"])
			u.uuid, _ = msg["uuid"].(string)
			u.local = !plainPrompt(u.text, c.noSlash)
			// Its queued line first: once the message is in the queue the
			// turn loop can take it and write its started line (seen the
			// other way round in parity run sdk/rewind).
			c.lifecycle(u.uuid, "queued")
			c.mu.Lock()
			c.nextN++
			u.n = c.nextN
			c.queue = append(c.queue, u)
			c.mu.Unlock()
			// Behind a running turn it waits in the daemon's queue,
			// where the turn can take it in (headless_sdk_fold.go).
			c.presubmit(ctx)
			c.signal()
		default:
			// keep_alive, control_cancel_request, update_environment_variables
			// and other host messages: nothing to answer.
		}
	}
}

// lineScanner is bufio.Scanner's reading half.
type lineScanner interface {
	Scan() bool
	Text() string
}

func (c *sdkCtl) signal() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
	select {
	case c.idleWake <- struct{}{}: // an idle run (headless_idle.go)
	default:
	}
}

func (c *sdkCtl) end(code int) {
	c.mu.Lock()
	if !c.ended {
		c.ended, c.exitCode = true, code
	}
	c.mu.Unlock()
	c.signal()
}

// next waits for the next user message. ok false: the input ended (or
// end_session); idle fires when wait does.
func (c *sdkCtl) next(wait <-chan time.Time) (u sdkUser, ok, idle bool) {
	for {
		// A message being handed to the daemon's queue is taken once
		// the daemon answered (presubmit).
		c.submitMu.Lock()
		c.mu.Lock()
		switch {
		case c.ended:
			c.mu.Unlock()
			c.submitMu.Unlock()
			return sdkUser{}, false, false
		case len(c.queue) > 0:
			u = c.queue[0]
			c.queue = c.queue[1:]
			c.behind = false
			if u.turnID != "" && u.after == 0 {
				u.after = c.lastSeq
			}
			c.running = &u
			c.mu.Unlock()
			c.submitMu.Unlock()
			return u, true, false
		case c.eof:
			c.mu.Unlock()
			c.submitMu.Unlock()
			return sdkUser{}, false, false
		}
		c.mu.Unlock()
		c.submitMu.Unlock()
		select {
		case <-c.wake:
		case <-wait:
			return sdkUser{}, false, true
		}
	}
}

// setTurn records the running turn (interrupt cancels it).
func (c *sdkCtl) setTurn(id string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	if id != c.turn {
		c.reqIter = 0
		c.heldReq = nil
	}
	c.turn = id
	c.live = id != ""
	if id != "" {
		c.behind = false
	}
	cut := false
	if id != "" {
		c.started = true
		c.ours[id] = true
		if c.cutPending {
			c.cutPending, c.cutTurn, cut = false, id, true
		}
	}
	if c.running != nil && c.running.uuid != "" && id != "" {
		if _, ok := c.turns[c.running.uuid]; !ok {
			c.turns[c.running.uuid] = id
			c.history = append(c.history, sdkTurnLines{user: c.running.uuid, turn: id, adopted: c.running.adopt != ""})
		}
	}
	c.mu.Unlock()
	if cut {
		_ = c.link.Cancel(context.Background(), c.sid, id)
	}
	if id != "" {
		// What arrived before the turn had its id waits in the daemon's
		// queue from now on.
		go c.presubmit(context.Background())
	}
}

// sdkTurnLines are the main-thread messages one turn of the run wrote,
// by uuid: what rewind_conversation names as kept and removed.
type sdkTurnLines struct {
	user      string // the user message's uuid (a fire's command uuid)
	turn      string
	adopted   bool     // a scheduled fire: no user message line
	lines     []string // the assistant and user lines after it, in order
	assistant []bool   // whether lines[i] is an assistant message
}

// noteUsage keeps the four token counts of a result's usage.
func (c *sdkCtl) noteUsage(u map[string]any) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.lastUsage = map[string]any{"input_tokens": u["input_tokens"], "output_tokens": u["output_tokens"],
		"cache_creation_input_tokens": u["cache_creation_input_tokens"], "cache_read_input_tokens": u["cache_read_input_tokens"]}
	c.mu.Unlock()
}

// noteLine records a main-thread message line of the running turn.
func (c *sdkCtl) noteLine(id string, assistant bool) {
	if c == nil || id == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if n := len(c.history); n > 0 && c.history[n-1].turn == c.turn && c.turn != "" {
		h := &c.history[n-1]
		h.lines = append(h.lines, id)
		h.assistant = append(h.assistant, assistant)
	}
}

// callLine is the channel that is closed when call id's assistant line
// has been written.
func (c *sdkCtl) callLine(id string) chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.called == nil {
		c.called = map[string]chan struct{}{}
	}
	ch := c.called[id]
	if ch == nil {
		ch = make(chan struct{})
		c.called[id] = ch
	}
	return ch
}

// noteCall says that the assistant line of a call of the main
// conversation has been written.
func (c *sdkCtl) noteCall(id string) {
	if c == nil || id == "" {
		return
	}
	ch := c.callLine(id)
	select {
	case <-ch:
	default:
		close(ch) // only the run's own loop closes it
	}
}

// callLineWait is how long a PreToolUse callback waits for its call's
// line: the line comes with the session's events, the callback on a
// connection of its own.
const callLineWait = 2 * time.Second

// awaitCall waits until call id's assistant line has been written, so
// that the host reads a call before it is asked about it (Claude Code
// 2.1.358, live, parity run sdk/hookfail).
func (c *sdkCtl) awaitCall(ctx context.Context, id string) {
	t := time.NewTimer(callLineWait)
	defer t.Stop()
	select {
	case <-c.callLine(id):
	case <-t.C:
	case <-ctx.Done():
	}
}

// done ends the running message: completed or cancelled. A cancelled
// one says idle when nothing waits to run after it (lifecycle_idle_v1:
// no turn is under way and nothing that would start one is queued).
func (c *sdkCtl) done(st string) {
	c.mu.Lock()
	u := c.running
	c.running, c.turn, c.cutPending = nil, "", false
	idle := len(c.queue) == 0 && !c.ended
	joined := c.folded
	c.folded = nil
	c.mu.Unlock()
	if u == nil {
		return
	}
	var extra map[string]any
	if st == "cancelled" && idle {
		extra = map[string]any{"idle": true}
	}
	if len(joined) == 0 {
		c.lifecycleWith(u.uuid, st, extra)
		return
	}
	// The prompts that started the turn together end in their order;
	// the last one says idle.
	c.lifecycle(u.uuid, st)
	for i, f := range joined {
		if i == len(joined)-1 {
			c.lifecycleWith(f.uuid, st, extra)
		} else {
			c.lifecycle(f.uuid, st)
		}
	}
}

// seen records the last session event a turn of the run saw.
func (c *sdkCtl) seen(seq int64) {
	if c == nil {
		return
	}
	c.mu.Lock()
	if seq > c.lastSeq {
		c.lastSeq = seq
	}
	c.mu.Unlock()
}

// adopting is the daemon's own turn the running entry follows, and the
// event cursor to follow it from ("" for a user message).
// scheduledFire reports that the running turn is one the daemon
// started by itself (a scheduled fire), not a message of the SDK host.
func (c *sdkCtl) scheduledFire() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.running != nil && c.running.adopt != ""
}

// carried reports that the running turn is a message the daemon's
// queue carried (headless_sdk_fold.go), on a daemon that says which
// prompts start a turn together.
func (c *sdkCtl) carried() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.running != nil && c.running.turnID != "" && c.caps.Features["queue_joined_named"]
}

func (c *sdkCtl) adopting() (string, int64) {
	if c == nil {
		return "", 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running == nil {
		return "", 0
	}
	if c.running.turnID != "" {
		return c.running.turnID, c.running.after // a message the daemon's queue carried
	}
	return c.running.adopt, c.running.after
}

// watchScheduled follows the turns the daemon starts by itself: a
// scheduled task's fire (CronCreate, ScheduleWakeup) becomes the run's
// next turn, as Claude Code 2.1.351 runs a fire in its -p session
// (parity scenario sdk/cron: command_lifecycle started with
// wakeup_source, then completed). It reads the session's events from
// where the run's first turn attached (turn.started with source
// "schedule").
func (c *sdkCtl) watchScheduled(ctx context.Context) {
	var from int64
	for from == 0 {
		select {
		case <-ctx.Done():
			return
		case <-time.After(100 * time.Millisecond):
		}
		c.mu.Lock()
		from = c.lastSeq
		c.mu.Unlock()
	}
	_ = c.link.Stream(ctx, c.sid, from, daemonlink.SenderFunc(func(m tea.Msg) {
		ev, ok := m.(daemonlink.EventsMsg)
		if !ok {
			return
		}
		for _, e := range ev.Events {
			if e.Type != "turn.started" {
				continue
			}
			var p struct {
				TurnID string `json:"turn_id"`
				Source string `json:"source"`
			}
			if e.Decode(&p) != nil || p.Source != "schedule" || p.TurnID == "" {
				continue
			}
			c.adoptScheduled(ctx, p.TurnID, e.Sequence-1)
		}
	}))
}

// adoptScheduled queues a scheduled fire's turn as the run's next turn,
// followed from the event cursor after.
func (c *sdkCtl) adoptScheduled(ctx context.Context, id string, after int64) {
	c.mu.Lock()
	known := c.ours[id] || c.adopted[id] || c.ended
	if !known {
		c.adopted[id] = true
	}
	c.mu.Unlock()
	if known {
		return
	}
	var tr state.Turn
	_ = c.link.Call(ctx, "turn.get", map[string]any{"session_id": c.sid, "turn_id": id}, &tr)
	c.mu.Lock()
	c.queue = append(c.queue, sdkUser{adopt: id, after: after, uuid: uuid.NewString(), wakeup: wakeupSource(tr)})
	c.mu.Unlock()
	c.signal()
}

// wakeupSource is the lifecycle wakeup_source of a scheduled turn
// (Claude Code 2.1.351, the UserPromptSubmit hook's source):
// loop_wakeup for a ScheduleWakeup (dynamic /loop) wake-up,
// schedule_wakeup for any other scheduled fire.
func wakeupSource(t state.Turn) string {
	if t.Metadata["trigger"] == "ScheduleWakeup" {
		return "loop_wakeup"
	}
	return "schedule_wakeup"
}

// userUUID is the uuid of the message whose turn runs ("" without).
func (c *sdkCtl) userUUID() string {
	if c == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running == nil || c.running.adopt != "" {
		return "" // a scheduled fire's turn names no user message
	}
	return c.running.uuid
}

// ---- sxh's own requests to the host ----

// request sends a control_request to the host and waits for its
// control_response (or the end of the input).
func (c *sdkCtl) request(ctx context.Context, req map[string]any, flush bool) sdkReply {
	id := uuid.NewString()
	ch := make(chan sdkReply, 1)
	c.mu.Lock()
	if c.eof {
		c.mu.Unlock()
		return sdkReply{error: "Stream closed"}
	}
	c.pending[id] = ch
	c.mu.Unlock()
	m := map[string]any{"type": "control_request", "request_id": id, "request": req}
	if flush {
		m["flush"] = true
	}
	c.write(m)
	select {
	case r := <-ch:
		return r
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return sdkReply{error: "The operation was aborted."}
	}
}

func (c *sdkCtl) deliver(msg map[string]any) {
	resp, _ := msg["response"].(map[string]any)
	id, _ := resp["request_id"].(string)
	c.mu.Lock()
	ch := c.pending[id]
	delete(c.pending, id)
	c.mu.Unlock()
	if ch == nil {
		return
	}
	r := sdkReply{ok: resp["subtype"] == "success"}
	r.resp, _ = resp["response"].(map[string]any)
	r.error, _ = resp["error"].(string)
	ch <- r
}

func (c *sdkCtl) cancelPending(why string) {
	c.mu.Lock()
	p := c.pending
	c.pending = map[string]chan sdkReply{}
	c.mu.Unlock()
	for _, ch := range p {
		ch <- sdkReply{error: why}
	}
}

// ---- requests from the host ----

func (c *sdkCtl) handle(ctx context.Context, id string, req map[string]any) {
	sub, _ := req["subtype"].(string)
	switch sub {
	case "initialize":
		c.initialize(ctx, id, req)
	case "interrupt":
		c.interrupt(ctx, id, req)
	case "set_permission_mode":
		c.setPermissionMode(ctx, id, req)
	case "set_proactivity_level":
		c.setProactivityLevel(ctx, id, req)
	case "set_model":
		c.setModel(ctx, id, req)
	case "set_max_thinking_tokens":
		c.setMaxThinking(ctx, id, req)
	case "mcp_status":
		c.mcpStatus(ctx, id)
	case "mcp_message":
		// A message for one of the session's SDK servers from the host
		// (a server notification): Claude Code answers with nothing.
		c.mcpNotify(req)
		c.success(id, nil)
	case "mcp_reconnect":
		c.mcpServerCall(ctx, id, req, "mcp.restart", nil)
	case "mcp_toggle":
		enabled, _ := req["enabled"].(bool)
		c.mcpServerCall(ctx, id, req, "mcp.set_enabled", map[string]any{"enabled": enabled})
	case "mcp_set_servers":
		c.mcpSetServers(ctx, id, req)
	case "mcp_authenticate":
		c.mcpServerCall(ctx, id, req, "mcp.authenticate", nil)
	case "get_usage":
		c.getUsage(ctx, id)
	case "get_context_usage":
		c.getContextUsage(ctx, id)
	case "get_settings":
		c.getSettings(ctx, id)
	case "apply_flag_settings":
		c.applyFlagSettings(ctx, id, req)
	case "reload_plugins":
		c.reloadPlugins(ctx, id, req)
	case "reload_skills":
		c.reloadSkills(ctx, id)
	case "cancel_async_message":
		c.cancelAsync(id, req)
	case "stop_task":
		c.stopTask(ctx, id, req)
	case "get_task_output":
		c.taskOutput(ctx, id, req)
	case "rewind_files":
		c.rewindFiles(ctx, id, req)
	case "rewind_conversation":
		c.rewindConversation(ctx, id, req)
	case "generate_session_title":
		c.sessionTitle(ctx, id, req)
	case "side_question":
		c.sideQuestion(ctx, id, req)
	case "remote_control":
		// sxh has no Remote Control: turning it off is already done.
		if on, _ := req["enabled"].(bool); on {
			c.fail(id, "Remote Control is not available in sxh", "")
			return
		}
		c.success(id, nil)
	case "channel_enable":
		c.channelEnable(ctx, id, req)
	case "seed_read_state":
		c.success(id, nil)
	case "end_session":
		c.endSession(ctx, id)
	default:
		c.fail(id, "Unsupported control request subtype: "+sub, "unsupported_request")
	}
}

// attach makes this client an approver of the session (the turn loop
// attaches per turn; the control requests also come between turns).
func (c *sdkCtl) attach(ctx context.Context) error {
	return daemonlink.AttachOnly(ctx, c.link, c.sid, daemonlink.RoleApprover)
}

func (c *sdkCtl) sessionInfo(ctx context.Context) state.SessionInfo {
	info, _ := c.link.Session(ctx, c.sid)
	return info
}

// ---- interrupt ----

func (c *sdkCtl) interrupt(ctx context.Context, id string, req map[string]any) {
	cancelQueued, _ := req["cancel_queued"].(bool)
	if sendNow, _ := req["send_now"].(bool); sendNow && !cancelQueued {
		c.sendNow(ctx, id, req)
		return
	}
	c.submitMu.Lock()
	c.mu.Lock()
	turn := c.turn
	var still, cancelled []string
	var dropped []sdkUser
	var back *sdkFold
	if cancelQueued {
		for _, u := range c.queue {
			if u.uuid != "" {
				cancelled = append(cancelled, u.uuid)
			}
		}
		dropped, c.queue = c.queue, nil
	} else {
		for _, u := range c.queue {
			if u.uuid != "" {
				still = append(still, u.uuid)
			}
		}
		// A message the turn just took in, sent with
		// requeue_if_interrupted_within_ms, goes back to the queue
		// (interrupt_requeue_taken_v1); with cancel_queued it stays
		// with the stopped turn.
		if turn != "" && c.caps.Features["cancel_put_back"] && (c.intWait == nil || c.intWait.done) {
			if f := c.putBackCandidate(time.Now()); f != nil {
				cp := *f
				back = &cp
				f.requeueMS = 0 // at most once
				c.intWait = &sdkInterruptWait{id: id, uuid: cp.uuid, still: still}
			}
		}
	}
	if turn != "" {
		c.cutTurn = turn
	} else if c.running != nil {
		// The message has started but its turn has no id yet: the
		// interrupt stops the turn as soon as it has one (setTurn).
		// Without this the interrupt was answered and the turn ran on.
		c.cutPending = true
	}
	wait := c.intWait
	c.mu.Unlock()
	c.submitMu.Unlock()
	c.cancelQueuedTurns(ctx, dropped)
	if back != nil {
		// The daemon decides (turn.cancel put_back): the turn's event
		// stream answers with turn.queued_put_back, or the turn ends
		// without it (sdkEvent, endFolds).
		err := c.link.Call(context.WithoutCancel(ctx), "turn.cancel", map[string]any{"session_id": c.sid, "turn_id": turn, "put_back": back.queued}, nil)
		if err != nil {
			_ = c.link.Cancel(context.WithoutCancel(ctx), c.sid, turn)
		}
		go func() {
			if err == nil {
				time.Sleep(10 * time.Second) // a turn that never reports its end
			}
			c.mu.Lock()
			late := !wait.done
			wait.done = true
			c.mu.Unlock()
			if late {
				c.success(id, map[string]any{"still_queued": orEmpty(still)})
			}
		}()
		return
	}
	// The answer is written before the turn is stopped: the turn's end
	// is reported by the event stream, on another goroutine, and its
	// lines (the taken message's cancelled, the result) come after the
	// answer in Claude Code (captures cc-2.1.351/sdkctl sdk3-foldint).
	// Answering after turn.cancel returned let them come first when
	// the machine was busy.
	resp := map[string]any{"still_queued": orEmpty(still)}
	if cancelQueued {
		resp["cancelled"] = orEmpty(cancelled)
	}
	c.success(id, resp)
	for _, u := range cancelled {
		c.lifecycle(u, "cancelled")
	}
	if turn != "" {
		_ = c.link.Cancel(context.WithoutCancel(ctx), c.sid, turn)
	}
}

// sendNow is interrupt {send_now: true} (interrupt_send_now_v1): a
// client's Send now on a waiting message, not a Stop. Claude Code
// 2.1.351 (parity scenario sdk/sendnow): with no user message waiting
// (or message_uuid naming none that waits) nothing is done and the
// answer is send_now "nothing_waiting"; with one waiting behind a
// running turn the turn is aborted as a plain interrupt does (the
// interruption is recorded, the result is error_during_execution) and
// the waiting messages run next ("stopped"); with no turn under way the
// message runs when its place comes ("delivering"). Nothing queued is
// cancelled. still_queued lists the waiting messages as for a plain
// interrupt.
func (c *sdkCtl) sendNow(ctx context.Context, id string, req map[string]any) {
	named, _ := req["message_uuid"].(string)
	c.mu.Lock()
	turn := c.turn
	var still []string
	waiting := false
	for _, u := range c.queue {
		if u.uuid != "" {
			still = append(still, u.uuid)
		}
		if u.adopt == "" && (named == "" || u.uuid == named) {
			waiting = true
		}
	}
	outcome := "nothing_waiting"
	switch {
	case !waiting:
	case turn == "":
		outcome = "delivering"
	default:
		outcome = "stopped"
		c.cutTurn = turn
	}
	c.mu.Unlock()
	if outcome == "stopped" {
		_ = c.link.Cancel(context.WithoutCancel(ctx), c.sid, turn)
	}
	c.success(id, map[string]any{"still_queued": orEmpty(still), "send_now": outcome})
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// cancelAsync drops a queued user message (cancel_async_message).
func (c *sdkCtl) cancelAsync(id string, req map[string]any) {
	target, ok := req["message_uuid"].(string)
	if !ok {
		c.fail(id, "cancel_async_message: message_uuid must be a string", "")
		return
	}
	c.submitMu.Lock()
	c.mu.Lock()
	found := false
	var dropped []sdkUser
	for i, u := range c.queue {
		if u.uuid == target {
			c.queue = append(c.queue[:i:i], c.queue[i+1:]...)
			dropped = append(dropped, u)
			found = true
			break
		}
	}
	c.mu.Unlock()
	c.submitMu.Unlock()
	c.cancelQueuedTurns(context.Background(), dropped)
	c.success(id, map[string]any{"cancelled": found})
	if found {
		c.lifecycle(target, "cancelled")
	}
}

// endSession answers and ends the run (probe4: the process exits).
func (c *sdkCtl) endSession(ctx context.Context, id string) {
	c.mu.Lock()
	turn := c.turn
	c.mu.Unlock()
	c.dropQueued(ctx)
	if turn != "" {
		_ = c.link.Cancel(context.WithoutCancel(ctx), c.sid, turn)
	}
	c.success(id, nil)
	c.end(exitOK)
	go func() {
		// The turn loop ends the run when the running turn ends; a run
		// waiting on the daemon ends here.
		time.Sleep(2 * time.Second)
		os.Exit(exitOK)
	}()
}

// ---- permission mode and model ----

var sdkModes = []string{"acceptEdits", "auto", "bypassPermissions", "default", "dontAsk", "plan"}

func (c *sdkCtl) setPermissionMode(ctx context.Context, id string, req map[string]any) {
	mode, _ := req["mode"].(string)
	if !containsString(sdkModes, mode) {
		c.fail(id, "Cannot set permission mode: must be one of "+strings.Join(sdkModes, ", "), "invalid_mode")
		return
	}
	if mode == "bypassPermissions" && !c.bypassLaunched {
		c.fail(id, "Cannot set permission mode to bypassPermissions because the session was not launched with --dangerously-skip-permissions", "bypass_not_launched")
		return
	}
	if err := c.attach(ctx); err != nil {
		c.fail(id, err.Error(), "")
		return
	}
	if _, err := c.link.Configure(ctx, c.sid, map[string]any{"permission_mode": mode}); err != nil {
		c.fail(id, err.Error(), "")
		return
	}
	c.successWith(id, map[string]any{"mode": mode}, "status", map[string]any{"status": nil, "permissionMode": mode})
}

func (c *sdkCtl) setModel(ctx context.Context, id string, req map[string]any) {
	model, _ := req["model"].(string)
	if err := c.attach(ctx); err != nil {
		c.fail(id, err.Error(), "")
		return
	}
	value := model
	if model == "default" {
		value = "" // the daemon's default model
	}
	if _, err := c.link.Configure(ctx, c.sid, map[string]any{"model": value}); err != nil {
		c.fail(id, err.Error(), "")
		return
	}
	if value == "" {
		// Claude Code answers the model "default" resolves to (probe4).
		var ml struct {
			Session *struct {
				Model string `json:"model"`
			} `json:"session"`
		}
		if c.link.Call(ctx, "model.list", map[string]any{"session_id": c.sid}, &ml) == nil && ml.Session != nil {
			model = ml.Session.Model
		}
	}
	c.success(id, map[string]any{"model": model})
}

// setMaxThinking: 0 turns extended thinking off, a number on, null
// back to the settings (sxh's thinking switch, Claude Code's Alt+T;
// the budget itself has no counterpart).
func (c *sdkCtl) setMaxThinking(ctx context.Context, id string, req map[string]any) {
	if c.caps.Features["thinking_toggle"] {
		if err := c.attach(ctx); err == nil {
			// null: back to the settings ("" follows them); 0: off.
			v := ""
			if n, ok := req["max_thinking_tokens"].(float64); ok {
				v = "on"
				if n == 0 {
					v = "off"
				}
			}
			_, _ = c.link.Configure(ctx, c.sid, map[string]any{"thinking": v})
		}
	}
	c.success(id, nil)
}

// ---- usage and settings ----

func (c *sdkCtl) getUsage(ctx context.Context, id string) {
	var u struct {
		Totals struct {
			CostMicroUSD *int64 `json:"cost_micro_usd"`
			APIMS        int64  `json:"api_ms"`
		} `json:"totals"`
		LinesAdded   *int64 `json:"lines_added"`
		LinesRemoved *int64 `json:"lines_removed"`
	}
	_ = c.link.Call(ctx, "session.usage", map[string]any{"session_id": c.sid, "include_children": true}, &u)
	cost := 0.0
	if u.Totals.CostMicroUSD != nil {
		cost = float64(*u.Totals.CostMicroUSD) / 1e6
	}
	deref := func(p *int64) int64 {
		if p == nil {
			return 0
		}
		return *p
	}
	r := headlessRun{link: c.link, sid: c.sid}
	usage := modelUsageSince(r.usageSnap(ctx), nil, r.modelFacts(ctx))
	c.success(id, map[string]any{
		"session": map[string]any{"total_cost_usd": cost, "total_api_duration_ms": u.Totals.APIMS,
			"total_duration_ms": time.Since(c.start).Milliseconds(), "total_lines_added": deref(u.LinesAdded),
			"total_lines_removed": deref(u.LinesRemoved), "model_usage": usage},
		// sxh uses API keys: no subscription and no plan limits.
		"subscription_type": nil, "rate_limits_available": false, "rate_limits": nil, "behaviors": nil,
	})
}

// sdkContext is session.context with the conversation's split and the
// commands' listing (feature context_messages).
type sdkContext struct {
	usageview.Context
	MessageBreakdown *struct {
		ToolCall        int64 `json:"tool_call_tokens"`
		ToolResult      int64 `json:"tool_result_tokens"`
		Attachment      int64 `json:"attachment_tokens"`
		Assistant       int64 `json:"assistant_message_tokens"`
		User            int64 `json:"user_message_tokens"`
		Redirected      int64 `json:"redirected_context_tokens"`
		Unattributed    int64 `json:"unattributed_tokens"`
		ToolCallsByType []struct {
			Name   string `json:"name"`
			Call   int64  `json:"call_tokens"`
			Result int64  `json:"result_tokens"`
		} `json:"tool_calls_by_type"`
		AttachmentsByType []struct {
			Name   string `json:"name"`
			Tokens int64  `json:"tokens"`
		} `json:"attachments_by_type"`
	} `json:"message_breakdown"`
	SlashCommands *struct {
		Total    int   `json:"total_commands"`
		Included int   `json:"included_commands"`
		Tokens   int64 `json:"tokens"`
	} `json:"slash_commands"`
}

func (c *sdkCtl) getContextUsage(ctx context.Context, id string) {
	var res sdkContext
	// Counted as Claude Code counts /context (count_tokens per part,
	// feature context_count_tokens), else estimated.
	if err := c.link.Call(ctx, "session.context", map[string]any{"session_id": c.sid, "count": true}, &res); err != nil {
		if err := c.link.Call(ctx, "session.context", map[string]any{"session_id": c.sid}, &res); err != nil {
			c.fail(id, err.Error(), "")
			return
		}
	}
	out := ccContextUsage(res.Context)
	ccContextLists(out, res)
	c.mu.Lock()
	if c.lastUsage != nil {
		out["apiUsage"] = c.lastUsage
	}
	c.mu.Unlock()
	c.success(id, out)
}

// ccContextLists adds get_context_usage's slashCommands and
// messageBreakdown (Claude Code 2.1.351, captures sdkctl sdk2-ctx):
// the commands the model can run and the conversation split by kind.
func ccContextLists(out map[string]any, res sdkContext) {
	if sc := res.SlashCommands; sc != nil {
		out["slashCommands"] = map[string]any{"totalCommands": sc.Total, "includedCommands": sc.Included, "tokens": sc.Tokens}
	}
	mb := res.MessageBreakdown
	if mb == nil {
		return
	}
	calls := []any{}
	for _, t := range mb.ToolCallsByType {
		calls = append(calls, map[string]any{"name": t.Name, "callTokens": t.Call, "resultTokens": t.Result})
	}
	atts := []any{}
	for _, a := range mb.AttachmentsByType {
		atts = append(atts, map[string]any{"name": a.Name, "tokens": a.Tokens})
	}
	out["messageBreakdown"] = map[string]any{"toolCallTokens": mb.ToolCall, "toolResultTokens": mb.ToolResult,
		"attachmentTokens": mb.Attachment, "assistantMessageTokens": mb.Assistant, "userMessageTokens": mb.User,
		"redirectedContextTokens": mb.Redirected, "unattributedTokens": mb.Unattributed,
		"toolCallsByType": calls, "attachmentsByType": atts}
}

// ccCategory is a /context category's id and Claude Code 2.1.351
// theme color in get_context_usage (probe1 and the 2026-12-18 probe
// with a CLAUDE.md, a custom agent and an SDK MCP server, captures
// sdkctl). The colors of MCP tools, MCP server instructions and the
// compact buffer were not observed: they follow the TUI's /context
// (internal/tui/dialogs/usageview).
var ccCategory = map[string][2]string{
	"System prompt":           {"system_prompt", "promptBorder"},
	"System tools":            {"system_tools", "inactive"},
	"MCP tools":               {"mcp_tools", "orange_FOR_SUBAGENTS_ONLY"},
	"MCP server instructions": {"mcp_instructions", "green_FOR_SUBAGENTS_ONLY"},
	"MCP tools (deferred)":    {"mcp_tools_deferred", "inactive"},
	"System tools (deferred)": {"system_tools_deferred", "inactive"},
	"Custom agents":           {"custom_agents", "permission"},
	"Memory files":            {"memory_files", "claude"},
	"Skills":                  {"skills", "warning"},
	"Messages":                {"messages", "purple_FOR_SUBAGENTS_ONLY"},
	"Autocompact buffer":      {"autocompact_buffer", "inactive"},
	"Compact buffer":          {"compact_buffer", "inactive"},
	"Free space":              {"free_space", "promptBorder"},
}

// ccContextUsage turns session.context into Claude Code's
// get_context_usage answer: the /context categories (id, name, tokens,
// color, kind), the grid of squares (gridRows), the totals and the
// lists behind them.
func ccContextUsage(res usageview.Context) map[string]any {
	win := res.Window()
	cats := usageview.Categories(res)
	var used int64
	list := []any{}
	for _, x := range cats {
		meta := ccCategory[x.Name]
		e := map[string]any{"id": meta[0], "name": x.Name, "tokens": x.Tokens, "color": meta[1]}
		if x.Kind == "deferred" {
			e["isDeferred"] = true
		}
		e["kind"] = x.Kind
		list = append(list, e)
		if x.Kind == "used" {
			used += x.Tokens
		}
	}
	pct := int64(0)
	if win > 0 {
		pct = int64(math.Round(float64(used) * 100 / float64(win)))
	}
	mcpTools := []any{}
	for _, t := range res.MCPTools {
		mcpTools = append(mcpTools, map[string]any{"name": t.Name, "serverName": t.Server, "tokens": t.Tokens, "isLoaded": t.Loaded})
	}
	agents := []any{}
	for _, a := range res.Agents {
		agents = append(agents, map[string]any{"agentType": a.Name, "source": a.Source, "tokens": a.Tokens})
	}
	skills := []any{}
	var skillTokens int64
	for _, sk := range res.Skills {
		src := sk.Source
		if src == "bundled" {
			src = "built-in" // Claude Code's name of its bundled skills
		}
		skills = append(skills, map[string]any{"name": sk.Name, "source": src, "tokens": sk.Tokens})
		skillTokens += sk.Tokens
	}
	// The report window: Claude Code's 400k auto window of a
	// million-token model is its "experiment" source (autoWindow).
	source := "auto"
	if a := res.AutoCompactAutoWindow; a > 0 && a < res.ContextWindow && win == a {
		source = "experiment"
	}
	out := map[string]any{"categories": list, "totalTokens": used, "maxTokens": win, "rawMaxTokens": win,
		"autocompactSource": source, "percentage": pct, "gridRows": ccGridRows(cats, win), "model": res.Model,
		"memoryFiles": []any{}, "mcpTools": mcpTools, "mcpInstructions": []any{}, "agents": agents,
		"skills":               map[string]any{"totalSkills": len(skills), "includedSkills": len(skills), "tokens": skillTokens, "skillFrontmatter": skills},
		"isAutoCompactEnabled": res.AutoCompact, "apiUsage": nil}
	if source == "experiment" {
		out["autoWindow"] = win
	}
	if res.ToolSearch {
		out["toolSearch"] = map[string]any{"enabled": true, "mode": "tst", "reason": "tst_enabled"}
	}
	if res.AutoCompact && res.Threshold > 0 {
		out["autoCompactThreshold"] = res.Threshold
	}
	return out
}

// ccGridRows is get_context_usage's gridRows: Claude Code's /context
// squares (10×10, 20×10 from a million tokens), each used category
// with at least one, its last one partly full at the square its exact
// share ends in, free space after them and the buffer last; every
// square names its category, the category's tokens and share.
func ccGridRows(cats []usageview.Category, win int64) [][]map[string]any {
	if win <= 0 {
		return [][]map[string]any{}
	}
	cols, rows := 10, 10
	if win >= 1_000_000 {
		cols = 20
	}
	total := cols * rows
	square := func(x usageview.Category, full float64) map[string]any {
		return map[string]any{"color": ccCategory[x.Name][1], "isFilled": true, "categoryName": x.Name, "tokens": x.Tokens,
			"percentage": int64(math.Round(float64(x.Tokens) * 100 / float64(win))), "squareFullness": full}
	}
	fill := func(x usageview.Category) []map[string]any {
		exact := float64(x.Tokens) / float64(win) * float64(total)
		n := int(math.Round(exact))
		if x.Kind != "free" {
			n = max(n, 1)
		}
		whole := int(math.Floor(exact))
		var out []map[string]any
		for i := 0; i < n; i++ {
			f := 1.0
			if i == whole && exact > float64(whole) {
				f = math.Round((exact-float64(whole))*1e4) / 1e4
			}
			out = append(out, square(x, f))
		}
		return out
	}
	var cells []map[string]any
	var buf, free *usageview.Category
	for i, x := range cats {
		switch x.Kind {
		case "used":
			for _, sq := range fill(x) {
				if len(cells) < total {
					cells = append(cells, sq)
				}
			}
		case "buffer":
			buf = &cats[i]
		case "free":
			free = &cats[i]
		}
	}
	var tail []map[string]any
	if buf != nil {
		tail = fill(*buf)
	}
	for len(cells) < total-len(tail) {
		if free == nil {
			free = &usageview.Category{Name: "Free space", Kind: "free"}
		}
		cells = append(cells, square(*free, 1))
	}
	for _, sq := range tail {
		if len(cells) < total {
			cells = append(cells, sq)
		}
	}
	out := [][]map[string]any{}
	for r := 0; r < rows; r++ {
		out = append(out, cells[r*cols:(r+1)*cols])
	}
	return out
}

func (c *sdkCtl) getSettings(ctx context.Context, id string) {
	info := c.sessionInfo(ctx)
	// The settings files in force (settings.get's scopes), lowest
	// precedence first as Claude Code 2.1.351 lists them: userSettings,
	// projectSettings, localSettings, then flagSettings, then the
	// managed policySettings; effective merges them (objects key by key,
	// lists joined without repeats).
	var sg struct {
		Scopes []struct {
			Scope  string `json:"scope"`
			Path   string `json:"path"`
			Exists bool   `json:"exists"`
			Loaded bool   `json:"loaded"`
		} `json:"scopes"`
	}
	files := map[string]map[string]any{}
	if c.link.Call(ctx, "settings.get", map[string]any{"session_id": c.sid}, &sg) == nil {
		for _, sc := range sg.Scopes {
			if !sc.Exists || !sc.Loaded || sc.Path == "" {
				continue
			}
			b, err := os.ReadFile(sc.Path)
			var m map[string]any
			if err != nil || json.Unmarshal(b, &m) != nil || len(m) == 0 {
				continue
			}
			files[sc.Scope] = m
		}
	}
	effective := map[string]any{}
	sources := []any{}
	add := func(source string, m map[string]any) {
		if len(m) == 0 {
			return
		}
		sources = append(sources, map[string]any{"source": source, "settings": m})
		mergeSettings(effective, m)
	}
	add("userSettings", files["user"])
	add("projectSettings", files["project"])
	add("localSettings", files["local"])
	c.mu.Lock()
	flag := map[string]any{}
	for k, v := range c.flags {
		flag[k] = v
	}
	c.mu.Unlock()
	add("flagSettings", flag)
	add("policySettings", files["managed"])
	model := info.Config["model"]
	var ml struct {
		Session *struct {
			Model  string `json:"model"`
			Effort string `json:"effort"`
		} `json:"session"`
		Models []struct {
			Model          string   `json:"model"`
			Resolved       string   `json:"resolved"`
			SupportsEffort bool     `json:"supports_effort"`
			EffortLevels   []string `json:"effort_levels"`
		} `json:"models"`
	}
	var effort any
	ultra := false
	if c.link.Call(ctx, "model.list", map[string]any{"session_id": c.sid}, &ml) == nil && ml.Session != nil {
		model = ml.Session.Model
		if ml.Session.Effort != "" {
			effort = ml.Session.Effort
		}
		// Claude Code's ultracodeAvailable: dynamic workflows are on and
		// the model has the xhigh effort level (as the TUI's effort
		// picker decides its Ultracode row).
		for _, m := range ml.Models {
			if claudemodel.Canonical(m.Model) != claudemodel.Canonical(model) && claudemodel.Canonical(m.Resolved) != claudemodel.Canonical(model) {
				continue
			}
			if effort == nil && (m.SupportsEffort || len(m.EffortLevels) > 0) {
				// None set: the level the model's requests carry
				// (Claude Code 2.1.351: medium for the 5.5 models).
				effort = claudemodel.DefaultEffort(model)
			}
			if slices.Contains(m.EffortLevels, "xhigh") {
				ultra = c.caps.Gate("ultracode_toggle") && c.caps.Gate("workflows")
			}
		}
	}
	c.success(id, map[string]any{"effective": effective, "sources": sources, "served_settings_state": "ineligible",
		"applied": map[string]any{"model": model, "effort": effort, "advisor": nil,
			"ultracode": ultra && info.Config["ultracode"] == "true", "ultracodeRequested": info.Config["ultracode"] == "true",
			"ultracodeAvailable": ultra, "ultrathinkAvailable": false,
			"outsideFileToolReadsBlocked": false, "outsideFileToolWritesBlocked": false,
			"outsideBlocksCountLaunchFoldersOnly": false, "launchEnvLeftOwnFilesInPlace": false,
			"apiProvider": "firstParty"}})
}

// mergeSettings merges a settings source into the effective settings
// as Claude Code's get_settings shows them: objects key by key, lists
// joined without repeats, any other value replaced.
func mergeSettings(dst, src map[string]any) {
	for k, v := range src {
		switch sv := v.(type) {
		case map[string]any:
			dm, ok := dst[k].(map[string]any)
			if !ok {
				dm = map[string]any{}
			}
			mergeSettings(dm, sv)
			dst[k] = dm
		case []any:
			dl, _ := dst[k].([]any)
			out := append([]any(nil), dl...)
			for _, x := range sv {
				dup := false
				for _, y := range out {
					if reflect.DeepEqual(x, y) {
						dup = true
						break
					}
				}
				if !dup {
					out = append(out, x)
				}
			}
			dst[k] = out
		default:
			dst[k] = v
		}
	}
}

// applyFlagSettings merges the object into the session's flag settings
// (--settings), as Claude Code's flagSettings source.
func (c *sdkCtl) applyFlagSettings(ctx context.Context, id string, req map[string]any) {
	add, ok := req["settings"].(map[string]any)
	if !ok {
		c.fail(id, "apply_flag_settings: settings must be an object", "")
		return
	}
	if err := c.mergeFlagSettings(ctx, func(m map[string]any) {
		for k, v := range add {
			if v == nil {
				delete(m, k)
				continue
			}
			m[k] = v
		}
	}); err != nil {
		c.fail(id, err.Error(), "")
		return
	}
	c.mu.Lock()
	if c.flags == nil {
		c.flags = map[string]any{}
	}
	for k, v := range add {
		if v == nil {
			delete(c.flags, k)
			continue
		}
		c.flags[k] = v
	}
	c.mu.Unlock()
	c.success(id, nil)
}

// mergeFlagSettings changes the session's flag settings object.
func (c *sdkCtl) mergeFlagSettings(ctx context.Context, change func(map[string]any)) error {
	if err := c.attach(ctx); err != nil {
		return err
	}
	cur := map[string]any{}
	if raw := c.sessionInfo(ctx).Config["settings"]; raw != "" {
		_ = json.Unmarshal([]byte(raw), &cur)
		if cur == nil {
			cur = map[string]any{}
		}
	}
	change(cur)
	b, err := json.Marshal(cur)
	if err != nil {
		return err
	}
	_, err = c.link.Configure(ctx, c.sid, map[string]any{"settings": json.RawMessage(b)})
	return err
}

// ---- MCP ----

type sdkMCPServer struct {
	Name      string          `json:"name"`
	Status    string          `json:"status"`
	Scope     string          `json:"scope"`
	Transport string          `json:"transport"`
	Error     string          `json:"error"`
	Enabled   *bool           `json:"enabled"`
	Config    json.RawMessage `json:"config"`
	Tools     []struct {
		Name         string `json:"name"`
		ToolName     string `json:"tool_name"`
		Description  string `json:"description"`
		ReadOnlyHint bool   `json:"read_only_hint"`
	} `json:"tools"`
	ServerName    string `json:"server_name"`
	ServerVersion string `json:"server_version"`
}

func (c *sdkCtl) mcpList(ctx context.Context) []sdkMCPServer {
	var res struct {
		Servers []sdkMCPServer `json:"servers"`
	}
	_ = c.link.Call(ctx, "mcp.list", map[string]any{"session_id": c.sid}, &res)
	return res.Servers
}

// mcpStatus answers Claude Code's mcp_status: {mcpServers: [{name,
// status, error?, config?, scope}]}.
func (c *sdkCtl) mcpStatus(ctx context.Context, id string) {
	c.success(id, map[string]any{"mcpServers": c.ccMCPServers(ctx)})
}

// ccMCPServers is mcp_status's list as Claude Code 2.1.351 writes it
// (live, probe5 and the parity scenario sdk/mcp): name, status,
// serverInfo and tools once connected, error, config, transport, scope
// and source. The host's own SDK servers have transport and source
// "sdk", scope "dynamic" and no config, and are listed only once the
// first turn started (Claude Code connects them then).
func (c *sdkCtl) ccMCPServers(ctx context.Context) []any {
	out := []any{}
	c.mu.Lock()
	started := c.started
	c.mu.Unlock()
	var dynamic map[string]json.RawMessage
	for _, s := range c.mcpList(ctx) {
		if s.Scope == "plugin" && s.Transport == "sdk" {
			continue // a mod's tools: not an MCP server of Claude Code's
		}
		sdk := c.isSDKServer(s.Name)
		if sdk && !started {
			continue
		}
		status := ccMCPStatus(s)
		e := map[string]any{"name": s.Name, "status": status}
		if status == "connected" && s.ServerName != "" {
			e["serverInfo"] = map[string]any{"name": s.ServerName, "version": s.ServerVersion}
		}
		if s.Error != "" {
			e["error"] = s.Error
		}
		scope, source, transport := s.Scope, s.Scope, s.Transport
		if sdk {
			scope, source, transport = "dynamic", "sdk", "sdk"
		} else if len(s.Config) > 0 {
			e["config"] = s.Config
		} else if cfg, ok := c.dynamicMCPConfig(ctx, &dynamic)[s.Name]; ok && s.Scope == "dynamic" {
			// A server the host set (mcp_set_servers): its entry as
			// given (Claude Code 2.1.353, parity run sdk353/mcpbg).
			e["config"] = cfg
		}
		if transport != "" {
			e["transport"] = transport
		}
		if scope != "" {
			e["scope"] = scope
			e["source"] = source
		}
		if status == "connected" {
			tools := []any{}
			for _, t := range s.Tools {
				ann := map[string]any{}
				if t.ReadOnlyHint {
					ann["readOnly"] = true
				}
				tools = append(tools, map[string]any{"name": t.Name, "annotations": ann})
			}
			e["tools"] = tools
		}
		out = append(out, e)
	}
	c.mu.Lock()
	setSDK := append([]string(nil), c.setSDK...)
	c.mu.Unlock()
	for _, name := range setSDK {
		out = append(out, map[string]any{"name": name, "status": "pending", "transport": "sdk", "scope": "dynamic", "source": "sdk"})
	}
	return out
}

func ccMCPStatus(s sdkMCPServer) string {
	if s.Enabled != nil && !*s.Enabled {
		return "disabled"
	}
	switch s.Status {
	case "connected", "failed", "pending", "needs-auth", "disabled":
		return s.Status
	case "error":
		return "failed"
	case "needs_auth":
		return "needs-auth"
	case "starting", "connecting":
		return "pending"
	}
	return s.Status
}

func (c *sdkCtl) isSDKServer(name string) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.served[name]
}

// mcpServerCall runs an mcp.* method on one named server; an unknown
// server is Claude Code's "Server not found: <name>".
func (c *sdkCtl) mcpServerCall(ctx context.Context, id string, req map[string]any, method string, extra map[string]any) {
	name, _ := req["serverName"].(string)
	found := false
	for _, s := range c.mcpList(ctx) {
		if s.Name == name {
			found = true
		}
	}
	if !found {
		c.fail(id, "Server not found: "+name, "")
		return
	}
	if err := c.attach(ctx); err != nil {
		c.fail(id, err.Error(), "")
		return
	}
	params := map[string]any{"session_id": c.sid, "name": name}
	for k, v := range extra {
		params[k] = v
	}
	if err := c.link.Call(ctx, method, params, nil); err != nil {
		c.fail(id, err.Error(), "")
		return
	}
	c.success(id, nil)
}

// dynamicMCPConfig is the session's dynamic servers by name, each as it
// was given; read once per answer (cache).
func (c *sdkCtl) dynamicMCPConfig(ctx context.Context, cache *map[string]json.RawMessage) map[string]json.RawMessage {
	if *cache != nil {
		return *cache
	}
	var doc struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	if raw := c.sessionInfo(ctx).Config["mcp_config"]; raw != "" {
		_ = json.Unmarshal([]byte(raw), &doc)
	}
	if doc.MCPServers == nil {
		doc.MCPServers = map[string]json.RawMessage{}
	}
	*cache = doc.MCPServers
	return *cache
}

// setServersOrder is the key of mcp_set_servers' request that holds the
// servers' names in the order given (jsonKeyOrder).
const setServersOrder = "\x00order"

// jsonKeyOrder is the order of the keys of the object at path in raw.
func jsonKeyOrder(raw []byte, path ...string) []string {
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return nil
	}
	if len(path) > 0 {
		return jsonKeyOrder(obj[path[0]], path[1:]...)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil
	}
	var keys []string
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return keys
		}
		k, _ := t.(string)
		keys = append(keys, k)
		var skip json.RawMessage
		if dec.Decode(&skip) != nil {
			return keys
		}
	}
	return keys
}

// orderedNames are the keys of m in the order given, then the others
// sorted.
func orderedNames[V any](m map[string]V, order []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, k := range order {
		if _, ok := m[k]; ok && !seen[k] {
			out = append(out, k)
			seen[k] = true
		}
	}
	var rest []string
	for k := range m {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	return append(out, rest...)
}

// orderedConfig writes {"mcpServers": …} with the servers in order.
func orderedConfig(servers map[string]any, order []string) string {
	var b strings.Builder
	b.WriteString(`{"mcpServers":{`)
	for i, name := range orderedNames(servers, order) {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(name)
		b.Write(k)
		b.WriteByte(':')
		b.Write(mustJSON(servers[name]))
	}
	b.WriteString(`}}`)
	return b.String()
}

// mcpSetServers replaces the session's dynamic servers (--mcp-config's
// scope) with the given ones: {added, removed, errors}. Claude Code
// 2.1.353 lists the in-process (type sdk) servers first, then the others
// in the order given (added) or set (removed); an sdk server the host
// does not serve is added all the same, and stays pending.
func (c *sdkCtl) mcpSetServers(ctx context.Context, id string, req map[string]any) {
	servers, _ := req["servers"].(map[string]any)
	if servers == nil {
		servers = map[string]any{}
	}
	given, _ := req[setServersOrder].([]string)
	given = orderedNames(servers, given)
	if err := c.attach(ctx); err != nil {
		c.fail(id, err.Error(), "")
		return
	}
	before := map[string]bool{}
	cur := map[string]any{}
	var curOrder []string
	if raw := c.sessionInfo(ctx).Config["mcp_config"]; raw != "" {
		var doc struct {
			MCPServers map[string]any `json:"mcpServers"`
		}
		if json.Unmarshal([]byte(raw), &doc) == nil && doc.MCPServers != nil {
			cur = doc.MCPServers
			curOrder = jsonKeyOrder([]byte(raw), "mcpServers")
		}
	}
	for name := range cur {
		if !c.isSDKServer(name) {
			before[name] = true
		}
	}
	next := map[string]any{}
	for name, v := range cur {
		if c.isSDKServer(name) {
			next[name] = v // the host's SDK servers stay
		}
	}
	added, removed := []string{}, []string{}
	errs := map[string]any{}
	c.mu.Lock()
	prevSDK := c.setSDK
	c.mu.Unlock()
	var nextSDK []string
	for _, name := range given {
		v := servers[name]
		if m, ok := v.(map[string]any); ok && m["type"] == "sdk" {
			if !c.isSDKServer(name) {
				nextSDK = append(nextSDK, name)
				if !containsString(prevSDK, name) {
					added = append(added, name)
				}
			}
			continue
		}
	}
	for _, name := range prevSDK {
		if !containsString(nextSDK, name) {
			removed = append(removed, name)
		}
	}
	var nextOrder []string
	for _, name := range given {
		v := servers[name]
		if m, ok := v.(map[string]any); ok && m["type"] == "sdk" {
			continue
		}
		if skip, bad := checkMCPEntry(name, mustJSON(v)); bad {
			errs[name] = skip.Message
			continue
		}
		next[name] = v
		nextOrder = append(nextOrder, name)
		if !before[name] {
			added = append(added, name)
		}
	}
	for _, name := range orderedNames(before, curOrder) {
		if _, ok := next[name]; !ok {
			removed = append(removed, name)
		}
	}
	if _, err := c.link.Configure(ctx, c.sid, map[string]any{"mcp_config": orderedConfig(next, append(curOrder, nextOrder...))}); err != nil {
		c.fail(id, err.Error(), "")
		return
	}
	c.mu.Lock()
	c.setSDK = nextSDK
	c.mu.Unlock()
	if bg, _ := req["connect_in_background"].(bool); bg {
		// mcp_set_servers_starts_in_v1 (Claude Code 2.1.353, probe
		// sdk353/mcpbg): with connect_in_background true (the boolean;
		// another value is ignored) the answer does not wait for the
		// servers. Its pending names the servers the request started
		// and any other it names that is still connecting; the key is
		// there, also when empty, only on such a request. mcp_status
		// tells how each ends.
		pending := []string{}
		for _, name := range added {
			if !containsString(nextSDK, name) {
				pending = append(pending, name) // never an in-process server
			}
		}
		for _, sv := range c.mcpList(ctx) {
			if _, named := servers[sv.Name]; named && !containsString(pending, sv.Name) && mcpConnecting(sv.Status) {
				pending = append(pending, sv.Name)
			}
		}
		c.success(id, map[string]any{"added": added, "removed": removed, "errors": errs, "pending": pending})
		return
	}
	// Claude Code reports the connection errors of the added servers.
	deadline := time.Now().Add(5 * time.Second)
	waitFor := []string{}
	for _, name := range added {
		if !containsString(nextSDK, name) {
			waitFor = append(waitFor, name)
		}
	}
	for len(waitFor) > 0 && time.Now().Before(deadline) {
		seen := 0
		settled := true
		for _, s := range c.mcpList(ctx) {
			if !containsString(waitFor, s.Name) {
				continue
			}
			seen++
			if mcpConnecting(s.Status) {
				settled = false
			}
		}
		if seen < len(waitFor) {
			settled = false
		}
		if settled {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	for _, s := range c.mcpList(ctx) {
		if containsString(added, s.Name) && s.Error != "" {
			errs[s.Name] = s.Error
		}
	}
	c.success(id, map[string]any{"added": added, "removed": removed, "errors": errs})
}

// mcpConnecting reports a server status that has not ended yet.
func mcpConnecting(status string) bool {
	return status == "pending" || status == "starting" || status == "connecting" || status == ""
}

func mustJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

// ---- plugins, skills, tasks ----

func (c *sdkCtl) reloadPlugins(ctx context.Context, id string, req map[string]any) {
	if refuse, _ := req["refuse_if_busy"].(bool); refuse {
		c.mu.Lock()
		busy := c.turn != "" || c.running != nil
		c.mu.Unlock()
		if busy {
			c.fail(id, "reload_plugins: a turn is running", "busy")
			return
		}
	}
	if err := c.attach(ctx); err != nil {
		c.fail(id, err.Error(), "")
		return
	}
	var res struct {
		Problems []json.RawMessage `json:"problems"`
	}
	if err := c.link.Call(ctx, "extensions.reload", map[string]any{"session_id": c.sid}, &res); err != nil {
		c.fail(id, err.Error(), "")
		return
	}
	init := c.initializeBody(ctx)
	c.success(id, map[string]any{"commands": init["commands"], "agents": init["agents"], "plugins": c.plugins(ctx),
		"mcpServers": c.ccMCPServers(ctx), "error_count": len(res.Problems)})
}

func (c *sdkCtl) plugins(ctx context.Context) []any {
	r := headlessRun{link: c.link, sid: c.sid}
	list := r.initBuiltinPlugins(ctx, map[string]any{"session_id": c.sid})
	var plugins struct {
		Plugins []struct {
			Name   string `json:"name"`
			Path   string `json:"path"`
			Source string `json:"source"`
			Status string `json:"status"`
		} `json:"plugins"`
	}
	if c.link.Call(ctx, "plugin.list", map[string]any{"session_id": c.sid}, &plugins) == nil {
		for _, p := range plugins.Plugins {
			if p.Status != "" && p.Status != "enabled" {
				continue
			}
			list = append(list, map[string]any{"name": p.Name, "path": p.Path, "source": p.Source})
		}
	}
	out := make([]any, 0, len(list))
	for _, p := range list {
		out = append(out, p)
	}
	return out
}

func (c *sdkCtl) reloadSkills(ctx context.Context, id string) {
	if err := c.attach(ctx); err == nil {
		_ = c.link.Call(ctx, "extensions.reload", map[string]any{"session_id": c.sid}, nil)
	}
	var res struct {
		Skills []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
		} `json:"skills"`
	}
	if err := c.link.Call(ctx, "skills.list", map[string]any{"session_id": c.sid}, &res); err != nil {
		c.fail(id, err.Error(), "")
		return
	}
	skills := []any{}
	for _, s := range res.Skills {
		skills = append(skills, map[string]any{"name": s.Name, "description": s.Description})
	}
	c.success(id, map[string]any{"skills": skills})
}

// stopTask stops a background task: a command, a monitor or an agent
// (Claude Code answers {} also for an id it does not know: probe4).
func (c *sdkCtl) stopTask(ctx context.Context, id string, req map[string]any) {
	task, ok := req["task_id"].(string)
	if !ok {
		c.fail(id, "stop_task: task_id must be a string", "")
		return
	}
	if err := c.attach(ctx); err == nil {
		if c.link.Call(ctx, "process.stop", map[string]any{"process_id": task}, nil) != nil {
			_ = c.link.Call(ctx, "session.terminate", map[string]any{"session_id": task}, nil)
		}
	}
	c.success(id, map[string]any{})
}

func (c *sdkCtl) taskOutput(ctx context.Context, id string, req map[string]any) {
	task, ok := req["task_id"].(string)
	if !ok {
		c.fail(id, "get_task_output: task_id must be a string", "")
		return
	}
	var p struct {
		SessionID string `json:"session_id"`
		Status    string `json:"status"`
	}
	var logs struct {
		Chunk string `json:"chunk"`
	}
	if c.link.Call(ctx, "process.get", map[string]any{"process_id": task}, &p) != nil || p.SessionID != c.sid ||
		c.link.Call(ctx, "process.logs", map[string]any{"process_id": task}, &logs) != nil {
		c.fail(id, "get_task_output: no shell or Monitor task with that task_id in this session", "")
		return
	}
	c.success(id, map[string]any{"task_id": task, "output": logs.Chunk, "status": strings.ToLower(p.Status)})
}

// ---- rewind, title, side question ----

// rewindFiles: Claude Code restores files only with file checkpointing
// turned on (enableFileCheckpointing, an SDK option); sxh's -p does
// not take it, so the answer is Claude Code's refusal (probe4).
func (c *sdkCtl) rewindFiles(_ context.Context, id string, _ map[string]any) {
	c.success(id, map[string]any{"canRewind": false, "error": "File rewinding is not enabled."})
}

func (c *sdkCtl) rewindConversation(ctx context.Context, id string, req map[string]any) {
	target, ok := req["target_message_uuid"].(string)
	if !ok {
		c.fail(id, "rewind_conversation: target_message_uuid must be a string", "")
		return
	}
	restart, _ := req["replaces_restart"].(bool)
	// The two keys of 2.1.353 count only as the boolean true (probes
	// sdk353: "yes" is ignored).
	ifUnanswered, _ := req["if_unanswered"].(bool)
	refuseOpen, _ := req["refuse_if_open_elsewhere"].(bool)
	refuse := func(text, reason string) {
		c.success(id, map[string]any{"rewound": false, "prefillText": nil, "precedingAssistantUuid": nil,
			"error": text, "reason": reason})
	}
	c.mu.Lock()
	busy := c.turn != "" || c.running != nil
	c.mu.Unlock()
	if busy {
		// Claude Code refuses while a turn runs, whatever the target
		// and the keys (probe sdk353/rwslow).
		refuse("turn running", "turn_running")
		return
	}
	turn := c.turnOfUUID(target)
	if turn == "" {
		refuse("target not found", "target_not_found")
		return
	}
	switch last, answered := c.rewindTarget(target); {
	case ifUnanswered && (!last || answered):
		// rewind_if_unanswered_v1: only the conversation's last user
		// message is cut, and only while nothing answered it (a turn
		// stopped before its first assistant message). A message with
		// an answer, or with messages after it, stays (probes
		// sdk353/rwans, rwunans2, rwtool).
		refuse("more than an unanswered message would be cut", "would_cut_more")
		return
	case !last:
		// Claude Code cuts at the last user message only (probe
		// sdk353/rwold: an earlier one is a stale target).
		refuse("stale target", "stale_target")
		return
	}
	if err := c.attach(ctx); err != nil {
		c.fail(id, err.Error(), "")
		return
	}
	if refuseOpen && c.openElsewhere(ctx) {
		// rewind_refuse_if_open_elsewhere_v1: another client has the
		// session open, and would keep showing the messages the cut
		// removes.
		refuse("open elsewhere", "open_elsewhere")
		return
	}
	var res struct {
		Prompt string `json:"prompt"`
	}
	if err := c.link.Call(ctx, "session.rewind", map[string]any{"session_id": c.sid, "to_turn_id": turn,
		"mode": "conversation", "position": "before"}, &res); err != nil {
		c.success(id, map[string]any{"rewound": false, "prefillText": nil, "precedingAssistantUuid": nil,
			"error": err.Error(), "reason": "failed"})
		return
	}
	kept, removed := c.cutHistory(target)
	if restart {
		// rewind_replaces_restart_v2: the background commands the
		// removed messages started end (parity scenario sdk/rewind:
		// Claude Code kills the removed turn's run_in_background Bash
		// with replaces_restart, and keeps it running without).
		c.stopProcessesOf(context.WithoutCancel(ctx), removed)
	}
	var prefill any
	if res.Prompt != "" {
		prefill = res.Prompt
	}
	out := map[string]any{"rewound": true, "targetMessageUuid": target, "prefillText": prefill, "precedingAssistantUuid": nil}
	var removedUsers, firstRemoved, lastKept []string
	for _, h := range removed {
		if !h.adopted {
			removedUsers = append(removedUsers, h.user)
		}
	}
	if len(removed) > 0 {
		firstRemoved = removed[0].uuids()
		if ifUnanswered {
			// The unanswered message and the line of its stop: all
			// of them are user messages (probe sdk353/rwslow).
			removedUsers = firstRemoved
		}
	}
	if len(kept) > 0 {
		last := kept[len(kept)-1]
		lastKept = last.uuids()
		for i := len(kept) - 1; i >= 0 && out["precedingAssistantUuid"] == nil; i-- {
			for j := len(kept[i].lines) - 1; j >= 0; j-- {
				if kept[i].assistant[j] {
					out["precedingAssistantUuid"] = kept[i].lines[j]
					break
				}
			}
		}
	}
	out["removedUserMessageUuids"] = orEmpty(removedUsers)
	out["firstRemovedUuids"] = orEmpty(firstRemoved)
	out["lastKeptUuids"] = orEmpty(lastKept)
	c.success(id, out)
}

// rewindTarget tells whether the user message is the run's last one,
// and whether an assistant message answered it.
func (c *sdkCtl) rewindTarget(target string) (last, answered bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, h := range c.history {
		if h.user != target {
			continue
		}
		for _, a := range h.assistant {
			answered = answered || a
		}
		return i == len(c.history)-1, answered
	}
	return true, false
}

// openElsewhere reports another client attached to the session (the
// daemon's session.overview counts the connected ones; this run is one
// of them).
func (c *sdkCtl) openElsewhere(ctx context.Context) bool {
	var r struct {
		Sessions []struct {
			ID      string `json:"session_id"`
			Clients int    `json:"attached_clients"`
		} `json:"sessions"`
	}
	if c.link.Call(ctx, "session.overview", map[string]any{"include_archived": true}, &r) != nil {
		return false
	}
	for _, s := range r.Sessions {
		if s.ID == c.sid {
			return s.Clients > 1
		}
	}
	return false
}

// uuids are a turn's message uuids: its user message, then its lines.
func (h sdkTurnLines) uuids() []string {
	var out []string
	if !h.adopted {
		out = append(out, h.user)
	}
	return append(out, h.lines...)
}

// cutHistory splits the run's turns at the one target started, keeping
// those before it, and forgets the removed ones.
func (c *sdkCtl) cutHistory(target string) (kept, removed []sdkTurnLines) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, h := range c.history {
		if h.user == target {
			kept = append([]sdkTurnLines(nil), c.history[:i]...)
			removed = append([]sdkTurnLines(nil), c.history[i:]...)
			c.history = c.history[:i:i]
			for _, r := range removed {
				delete(c.turns, r.user)
			}
			return kept, removed
		}
	}
	return c.history, nil
}

// stopProcessesOf stops the running background processes the removed
// turns started.
func (c *sdkCtl) stopProcessesOf(ctx context.Context, removed []sdkTurnLines) {
	if len(removed) == 0 {
		return
	}
	turns := map[string]bool{}
	for _, h := range removed {
		turns[h.turn] = true
	}
	type process struct {
		ID        string    `json:"id"`
		TurnID    string    `json:"turn_id"`
		CallID    string    `json:"call_id"`
		Name      string    `json:"name"`
		Command   string    `json:"command"`
		LogPath   string    `json:"log_path"`
		RuntimeMS int64     `json:"runtime_ms"`
		StartedAt time.Time `json:"started_at"`
	}
	var list struct {
		Processes []process `json:"processes"`
	}
	if c.link.Call(ctx, "process.list", map[string]any{"session_id": c.sid, "status": "running"}, &list) != nil {
		return
	}
	var stopped, left []process
	for _, p := range list.Processes {
		if !turns[p.TurnID] {
			left = append(left, p)
			continue
		}
		rec := p
		c.rewoundTask(p.ID, true) // before its end is read (headless_idle.go)
		if c.link.Call(ctx, "process.stop", map[string]any{"process_id": p.ID, "notice": false}, &rec) != nil {
			c.rewoundTask(p.ID, false)
			left = append(left, p)
			continue
		}
		stopped = append(stopped, rec)
	}
	// The lines of each command that ended, written here: no turn of
	// the run reads the session's events now. Claude Code 2.1.358 (live,
	// parity run sdk/rewind) writes, before the request's response,
	// task_updated (status killed), task_notification (status stopped,
	// the summary the command's description) and
	// background_tasks_changed with the tasks left.
	for i, p := range stopped {
		now := time.Now()
		line := func(subtype string, fields map[string]any) {
			m := map[string]any{"type": "system", "subtype": subtype, "session_id": c.sid,
				"uuid": ccUUID(c.sid, "rewind", subtype, p.ID), "written_at": ccTime(now)}
			for k, v := range fields {
				m[k] = v
			}
			c.write(m)
		}
		line("task_updated", map[string]any{"task_id": p.ID, "run_id": p.ID,
			"patch": map[string]any{"status": "killed", "end_time": now.UnixMilli()}})
		n := map[string]any{"task_id": p.ID, "run_id": p.ID, "status": "stopped", "output_file": p.LogPath,
			"summary": firstOf(p.Name, p.Command), "duration_ms": p.RuntimeMS}
		if p.CallID != "" {
			n["tool_use_id"] = p.CallID
		}
		line("task_notification", n)
		tasks := []map[string]any{}
		for _, q := range append(append([]process(nil), left...), stopped[i+1:]...) {
			tasks = append(tasks, map[string]any{"task_id": q.ID, "run_id": q.ID, "task_type": "local_bash",
				"description": firstOf(q.Name, q.Command), "start_time": q.StartedAt.UnixMilli()})
		}
		line("background_tasks_changed", map[string]any{"tasks": tasks})
	}
}

// turnOfUUID finds the turn a user message with that uuid started.
func (c *sdkCtl) turnOfUUID(u string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.turns[u]
}

// sessionTitle names the session from its conversation (Claude Code
// answers {title: null} when there is none: probe4).
func (c *sdkCtl) sessionTitle(ctx context.Context, id string, _ map[string]any) {
	var res struct {
		Name string `json:"name"`
	}
	if err := c.link.Call(ctx, "session.generate_name", map[string]any{"session_id": c.sid}, &res); err != nil || res.Name == "" {
		c.success(id, map[string]any{"title": nil})
		return
	}
	c.success(id, map[string]any{"title": res.Name})
}

func (c *sdkCtl) sideQuestion(ctx context.Context, id string, req map[string]any) {
	q, _ := req["question"].(string)
	c.system("control_request_progress", map[string]any{"request_id": id, "status": "started"})
	var res struct {
		Answer string `json:"answer"`
		Text   string `json:"text"`
	}
	if err := c.link.Call(ctx, "session.side_query", map[string]any{"session_id": c.sid, "question": q}, &res); err != nil {
		c.fail(id, err.Error(), "")
		return
	}
	a := res.Answer
	if a == "" {
		a = res.Text
	}
	c.success(id, map[string]any{"response": a, "synthetic": false})
}

// promptToolStdio is --permission-prompt-tool stdio: the SDK host
// answers the permission prompts (can_use_tool).
const promptToolStdio = "stdio"

// sdkMCPNames are the --mcp-config servers of type "sdk" (left out of
// the daemon's config: the host serves them once initialize names
// them in sdkMcpServers).
func sdkMCPNames(skipped []mcpSkip) []string {
	var out []string
	for _, s := range skipped {
		if strings.Contains(s.Message, `declares type "sdk"`) {
			out = append(out, s.Name)
		}
	}
	return out
}

// interrupting reports that the running turn was interrupted.
func (c *sdkCtl) interrupting() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.turn != "" && c.cutTurn == c.turn
}

// channelEnable turns on a connected MCP server's channel (Claude
// Code's --channels for one server).
func (c *sdkCtl) channelEnable(ctx context.Context, id string, req map[string]any) {
	name, _ := req["serverName"].(string)
	connected := false
	for _, s := range c.mcpList(ctx) {
		if s.Name == name && s.Status == "connected" {
			connected = true
		}
	}
	if !connected {
		c.fail(id, "server "+name+" is not connected", "")
		return
	}
	if err := c.attach(ctx); err != nil {
		c.fail(id, err.Error(), "")
		return
	}
	cur := c.sessionInfo(ctx).Config["mcp_channels"]
	list := strings.FieldsFunc(cur, func(r rune) bool { return r == ',' || r == '\n' })
	if !containsString(list, "server:"+name) {
		list = append(list, "server:"+name)
	}
	if _, err := c.link.Configure(ctx, c.sid, map[string]any{"mcp_channels": strings.Join(list, ",")}); err != nil {
		c.fail(id, err.Error(), "")
		return
	}
	c.success(id, nil)
}

// streamLineError is Claude Code 2.1.351's error for a stream-json
// input line that is not JSON (parity sdk runs): the line itself is not
// repeated, only its length.
func streamLineError(line string) string {
	return fmt.Sprintf("Error parsing streaming input line (type=unknown, %d chars): SyntaxError", utf8.RuneCountInString(line))
}
