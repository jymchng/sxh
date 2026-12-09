package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/mattn/go-isatty"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/linear"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/pkg/client"
)

// headless runs `sxh -p "<prompt>"` (D15): submit, wait for the turn,
// print the reply, exit with 0 ok / 1 error / 5 not found / 10 turn failed
// / 11 approval needed / 130 interrupted. Approvals are left pending in
// the daemon so another client can decide them.
func headless(ctx context.Context, link daemonlink.Link, caps daemonlink.Capabilities, o *options, workspace string) int {
	streamIn := o.inputFormat == formatStreamJSON
	prompt := strings.Join(o.args, " ")
	if prompt == "" && !streamIn && !isatty.IsTerminal(os.Stdin.Fd()) {
		b, _ := io.ReadAll(os.Stdin)
		prompt = string(b)
	}
	prompt = strings.TrimSpace(prompt)
	if msg := resumeOptionsError(o); msg != "" {
		fmt.Fprintln(os.Stderr, msg)
		return exitError
	}
	noPromptOK := o.rewindFiles != "" || o.initOnly || (o.replyOnResume && (o.resume.set || o.cont))
	if prompt == "" && !streamIn && !noPromptOK {
		fmt.Fprintln(os.Stderr, "Error: Input must be provided either through stdin or as a prompt argument when using --print")
		return exitError
	}
	if !validOutputFormat(o.outputFormat) {
		fmt.Fprintf(os.Stderr, "sxh: --output-format %s: want text, json or stream-json\n", o.outputFormat)
		return exitError
	}
	if o.fromPR.set {
		id, err := fromPR(ctx, link, workspace, o.fromPR.val, false, nil, nil)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return exitError
		}
		o.resume = optValue{set: true, val: id}
	}
	if o.resume.set && o.resume.val == "" {
		fmt.Fprintln(os.Stderr, "Error: --resume requires a valid session ID or session title when used with --print. Usage: sxh -p --resume <session-id|title>")
		return exitError
	}
	sel := selection{cont: o.cont, resume: o.resume.set, id: o.resume.val, name: o.name, workspace: workspace,
		worktree: o.worktree.set, worktreeName: o.worktree.val, gate: caps.Gate,
		untrustedOK: true} // -p shows no trust dialog (LAUNCH-07)
	sid, code, err := selectSession(ctx, link, sel, nil, os.Stderr)
	if untrusted(err) {
		workspaceTrust(ctx, link, caps, workspace, term.Caps{}, false, true, os.Stderr)
		return exitError
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "sxh:", err)
		return code
	}
	// The settings first: --managed-settings and --settings can
	// restrict the model --model names.
	if code := applySettingsFlags(ctx, link, caps, sid, o, os.Stderr); code != 0 {
		return code
	}
	if code := applySessionFlags(ctx, link, caps, sid, o); code != 0 {
		return code
	}
	if o.initOnly {
		return exitOK // --init-only: the Setup and SessionStart hooks ran
	}
	if code, done := applyResumeAt(ctx, link, caps, sid, o, os.Stdout, os.Stderr); done || code != 0 {
		return code
	}
	if prompt == "" && !streamIn && o.replyOnResume {
		if prompt = replyPrompt(ctx, link, sid); prompt == "" {
			return exitOK // nothing waits for a reply
		}
	}
	r := headlessRun{link: link, sid: sid, out: os.Stdout, errw: os.Stderr, format: o.outputFormat,
		maxTurns: o.maxTurns, maxBudget: o.maxBudget, denyPrompts: o.permPrompts == "none",
		partial: o.includePartial, hookEvents: o.includeHooks, forwardSub: o.forwardSub, schema: o.jsonSchema != "", promptTool: o.promptTool != ""}
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigs)
	if streamIn {
		code = r.runStream(ctx, os.Stdin, prompt, o.replayUser, sigs)
	} else {
		code = r.run(ctx, prompt, sigs)
	}
	if o.noPersist && !o.cont && !o.resume.set {
		// --no-session-persistence: the session is not kept, so it
		// cannot be resumed (Claude Code's print-mode flag).
		discardSession(ctx, link, sid)
	}
	return code
}

type headlessRun struct {
	link   daemonlink.Link
	sid    string
	out    io.Writer
	errw   io.Writer
	format string // text (""), json or stream-json

	// maxTurns stops the turn after that many model calls (--max-turns;
	// 0 = no limit); maxBudget after that cost in USD (--max-budget-usd;
	// 0 = none). denyPrompts denies every approval the turn asks for
	// (--permission-prompts none) instead of leaving it to another client.
	maxTurns    int
	maxBudget   float64
	denyPrompts bool
	// partial and hookEvents add message.delta and hook.* events to
	// stream-json (--include-partial-messages, --include-hook-events).
	partial, hookEvents bool
	// forwardSub writes the text and thinking of the turn's subagents to
	// stream-json, each line with the parent_tool_use_id of the call that
	// started the subagent (--forward-subagent-text).
	forwardSub bool
	// schema: --json-schema was given; a successful run without
	// structured output ends with error_max_structured_output_retries.
	schema bool
	// promptTool: an MCP tool answers the permission prompts
	// (--permission-prompt-tool), so pending approvals are waited for.
	promptTool bool
}

// forwardSubagent writes the messages of a subagent once it completed
// (subagent.completed reaches the parent before the parent goes on):
// its user, assistant and reasoning items, as Claude Code's stream-json
// messages, each with the parent_tool_use_id of the call that started
// it. calls maps the subagent sessions to their call ids
// (subagent.started).
func (r headlessRun) forwardSubagent(ctx context.Context, e state.Event, calls map[string]string) {
	var p struct {
		Child  string `json:"child_session_id"`
		CallID string `json:"call_id"`
	}
	if e.Decode(&p) != nil || p.Child == "" {
		return
	}
	if e.Type == "subagent.started" {
		calls[p.Child] = p.CallID
		return
	}
	if p.CallID == "" {
		p.CallID = calls[p.Child]
	}
	snap, err := r.link.Attach(ctx, p.Child, daemonlink.RoleObserver)
	if err != nil {
		return
	}
	defer r.link.Detach(context.Background(), p.Child)
	cs := state.New()
	cs.Load(snap)
	for _, it := range cs.Items() {
		r.writeForwarded(p.CallID, it)
	}
}

// writeForwarded writes a subagent's text and thinking as Claude Code's
// stream-json messages: its user, assistant and reasoning items, each
// with the parent_tool_use_id of the call that started the subagent.
func (r headlessRun) writeForwarded(callID string, it *state.Item) {
	{
		text := strings.TrimSpace(it.Text())
		if text == "" {
			return
		}
		role, block := "assistant", map[string]any{"type": "text", "text": text}
		switch it.Type {
		case state.ItemAssistant:
		case state.ItemReasoning:
			block = map[string]any{"type": "thinking", "thinking": text}
		case state.ItemUser:
			role = "user"
		default:
			return
		}
		r.writeLine(map[string]any{"type": role, "message": map[string]any{"role": role, "content": []any{block}},
			"parent_tool_use_id": callID, "session_id": r.sid})
	}
}

// limitHit checks a usage.recorded event of the turn against --max-turns
// and --max-budget-usd. It returns the result subtype and Claude Code's
// message when a limit stops the turn.
func (r headlessRun) limitHit(e state.Event, turnID string, calls *int, cost *float64) (subtype, msg string) {
	if e.Type != "usage.recorded" {
		return "", ""
	}
	var u struct {
		TurnID       string  `json:"turn_id"`
		StopReason   string  `json:"stop_reason"`
		CostMicroUSD float64 `json:"cost_micro_usd"`
	}
	if e.Decode(&u) != nil || u.TurnID != turnID {
		return "", ""
	}
	*calls++
	*cost += u.CostMicroUSD / 1e6
	if r.maxBudget > 0 && *cost >= r.maxBudget {
		return "error_max_budget_usd", fmt.Sprintf("Error: Exceeded USD budget (%s)", strconv.FormatFloat(r.maxBudget, 'f', -1, 64))
	}
	// Another model call follows a tool use; the limit stops it.
	if r.maxTurns > 0 && *calls >= r.maxTurns && u.StopReason == "tool_use" {
		return "error_max_turns", fmt.Sprintf("Error: Reached max turns (%d)", r.maxTurns)
	}
	return "", ""
}

func (r headlessRun) run(ctx context.Context, prompt string, sigs <-chan os.Signal) int {
	role := daemonlink.RoleController
	if r.denyPrompts {
		role = daemonlink.RoleApprover // it answers the prompts itself
	}
	snap, err := r.link.Attach(ctx, r.sid, role)
	if err != nil {
		fmt.Fprintln(r.errw, "sxh: attach:", err)
		return exitError
	}
	defer r.link.Detach(context.Background(), r.sid)
	s := state.New()
	s.Load(snap)
	msgs := make(chan tea.Msg, 256)
	sctx, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		_ = r.link.Stream(sctx, r.sid, snap.Cursor, daemonlink.SenderFunc(func(m tea.Msg) {
			select {
			case msgs <- m:
			case <-sctx.Done():
			}
		}))
	}()
	structured := r.format == formatJSON || r.format == formatStreamJSON
	if mode, ok := fastCommand(prompt); ok {
		return r.fastMode(ctx, mode, structured)
	}
	start := time.Now()
	var before *client.SessionUsage
	if structured {
		before = r.usageSnap(ctx)
	}
	turn, err := r.link.Submit(ctx, r.sid, prompt, daemonlink.SubmitOptions{IdempotencyKey: newKey()})
	if err != nil {
		fmt.Fprintln(r.errw, "sxh: submit:", err)
		return exitError
	}
	if r.format == formatStreamJSON {
		r.streamInit(turn.ID)
	}
	finish := func(subtype string, pending []headlessApproval) {
		if structured {
			res := r.result(context.Background(), s, turn.ID, subtype, start, before)
			res.PendingApprovals = pending
			r.writeLine(res)
		}
		if note := backgroundNote(s, r.sid); note != "" {
			fmt.Fprintln(r.errw, note)
		}
	}
	calls, cost := 0, 0.0
	denied := map[string]bool{}
	subCalls := map[string]string{}
	running := map[string]bool{} // forwarded subagents not yet completed
	for {
		select {
		case <-sigs:
			_ = r.link.Cancel(context.Background(), r.sid, turn.ID)
			fmt.Fprintln(r.errw, "sxh: interrupted")
			finish("error_interrupted", nil)
			return exitInterrupted
		case m := <-msgs:
			ev, ok := m.(daemonlink.EventsMsg)
			if !ok {
				continue
			}
			for _, e := range ev.Events {
				s.Apply(e)
				if r.forwardSub && r.format == formatStreamJSON && (e.Type == "subagent.started" || e.Type == "subagent.completed") {
					var p struct {
						Child string `json:"child_session_id"`
					}
					if e.Decode(&p) == nil && p.Child != "" {
						running[p.Child] = e.Type == "subagent.started"
					}
					r.forwardSubagent(ctx, e, subCalls)
				}
				if sub, msg := r.limitHit(e, turn.ID, &calls, &cost); sub != "" {
					_ = r.link.Cancel(context.Background(), r.sid, turn.ID)
					fmt.Fprintln(r.errw, msg)
					finish(sub, nil)
					return exitError
				}
			}
			if r.format == formatStreamJSON {
				r.streamEvents(ev.Events)
			}
			var pending []headlessApproval
			for _, a := range s.PendingApprovals() {
				if a.TurnID != turn.ID {
					continue
				}
				subject := a.Tool
				if call := s.ToolCallItem(a.CallID); call != nil {
					_, name, args := call.ToolCall()
					subject = linear.ToolTitle(name, args)
				}
				pending = append(pending, headlessApproval{ApprovalID: a.ID, Tool: a.Tool, Subject: subject})
			}
			if len(pending) > 0 && r.promptTool {
				continue // the permission prompt tool answers them
			}
			if len(pending) > 0 && r.denyPrompts {
				// Nobody answers: anything that would prompt is denied.
				for _, a := range pending {
					if denied[a.ApprovalID] {
						continue
					}
					denied[a.ApprovalID] = true
					if _, err := r.link.Decide(ctx, a.ApprovalID, daemonlink.Decision{Note: "denied: nobody answers permission prompts (--permission-prompts none)"}); err != nil {
						fmt.Fprintln(r.errw, "sxh: deny:", err)
					}
				}
				continue
			}
			if len(pending) > 0 {
				fmt.Fprintf(r.errw, "sxh: approval needed: %s\napprove it with: sxh --resume %s\n", term.Sanitize(pending[0].Subject, term.Inline), r.sid)
				finish("error_approval_needed", pending)
				return exitNeedsApprov
			}
			t := s.Turn(turn.ID)
			if t == nil || !(state.IsTerminalTurn(t.Status) || t.Status == state.TurnInterrupted) {
				continue
			}
			if t.Status == state.TurnCompleted && anyTrue(running) {
				// --forward-subagent-text: the subagents run in the
				// background; their text is written when they complete,
				// before the result.
				continue
			}
			if !structured {
				r.printReply(s, turn.ID)
			}
			switch t.Status {
			case state.TurnCompleted:
				finish("success", nil)
				return exitOK
			case state.TurnFailed:
				if t.Error != "" {
					fmt.Fprintln(r.errw, "sxh: turn failed:", term.Sanitize(t.Error, term.Inline))
				}
				finish("error_during_execution", nil)
				return exitTurnFailed
			default:
				finish("error_interrupted", nil)
				return exitInterrupted
			}
		}
	}
}

// printReply prints the turn's assistant messages.
func (r headlessRun) printReply(s *state.Session, turnID string) {
	var parts []string
	for _, it := range s.Items() {
		if it.TurnID == turnID && it.Type == state.ItemAssistant {
			if t := strings.TrimSpace(it.Text()); t != "" {
				parts = append(parts, term.Sanitize(t, term.Prose))
			}
		}
	}
	if len(parts) > 0 {
		fmt.Fprintln(r.out, strings.Join(parts, "\n\n"))
	}
}

// runStream runs --input-format stream-json: every line of in is a
// message, and each user message is a turn, in order (a prompt argument
// goes first). With --replay-user-messages each user message is written
// back on stdout, with the session id, before its turn.
func (r headlessRun) runStream(ctx context.Context, in io.Reader, first string, replay bool, sigs <-chan os.Signal) int {
	code := exitOK
	if first != "" {
		if code = r.run(ctx, first, sigs); code != exitOK {
			return code
		}
	}
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var msg map[string]any
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			fmt.Fprintf(r.errw, "Error parsing streaming input line: %s\n", line)
			return exitError
		}
		if msg["type"] != "user" {
			continue // control messages of Claude Code's SDK host: none in sxh
		}
		text := userText(msg["message"])
		if replay {
			msg["session_id"] = r.sid
			r.writeLine(msg)
		}
		if text == "" {
			continue
		}
		if code = r.run(ctx, text, sigs); code != exitOK {
			return code
		}
	}
	return code
}

// userText is the text of a stream-json user message: its content, a
// string or a list of blocks whose text blocks are joined.
func userText(m any) string {
	mm, _ := m.(map[string]any)
	switch c := mm["content"].(type) {
	case string:
		return strings.TrimSpace(c)
	case []any:
		var parts []string
		for _, b := range c {
			if bm, ok := b.(map[string]any); ok && bm["type"] == "text" {
				if t, _ := bm["text"].(string); t != "" {
					parts = append(parts, t)
				}
			}
		}
		return strings.TrimSpace(strings.Join(parts, "\n"))
	}
	return ""
}

// fastCommand recognises "/fast [on|off]", which Claude Code runs in
// print mode as a local command (supportsNonInteractive).
func fastCommand(prompt string) (mode string, ok bool) {
	f := strings.Fields(prompt)
	if len(f) == 0 || f[0] != "/fast" || len(f) > 2 {
		return "", false
	}
	if len(f) == 2 {
		mode = strings.ToLower(f[1])
	}
	return mode, true
}

// fastMode runs /fast in print mode: session.fast_mode, the choice kept
// to the session (Claude Code does not save it in print mode).
func (r headlessRun) fastMode(ctx context.Context, mode string, structured bool) int {
	var res struct {
		Changed bool   `json:"changed"`
		Text    string `json:"text"`
	}
	if err := r.link.Call(ctx, "session.fast_mode", map[string]any{"session_id": r.sid, "mode": mode}, &res); err != nil {
		fmt.Fprintln(r.errw, "sxh: /fast:", err)
		return exitError
	}
	text := res.Text
	if res.Changed {
		text += " (this session only)"
	}
	if structured {
		r.writeLine(headlessResult{Type: "result", Subtype: "success", Result: text, SessionID: r.sid, ModelUsage: map[string]headlessModelUs{}})
		return 0
	}
	fmt.Fprintln(r.out, text)
	return 0
}

// anyTrue reports whether a set has a true entry.
func anyTrue(m map[string]bool) bool {
	for _, v := range m {
		if v {
			return true
		}
	}
	return false
}
