package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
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
	prompt := strings.Join(o.args, " ")
	if prompt == "" && !isatty.IsTerminal(os.Stdin.Fd()) {
		b, _ := io.ReadAll(os.Stdin)
		prompt = string(b)
	}
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		fmt.Fprintln(os.Stderr, "sxh: -p needs a prompt (argument or stdin)")
		return exitError
	}
	if !validOutputFormat(o.outputFormat) {
		fmt.Fprintf(os.Stderr, "sxh: --output-format %s: want text, json or stream-json\n", o.outputFormat)
		return exitError
	}
	if o.resume.set && o.resume.val == "" {
		fmt.Fprintln(os.Stderr, "sxh: -p with --resume needs a session id")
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
	if code := applySessionFlags(ctx, link, caps, sid, o); code != 0 {
		return code
	}
	if code := applySettingsFlags(ctx, link, caps, sid, o, os.Stderr); code != 0 {
		return code
	}
	r := headlessRun{link: link, sid: sid, out: os.Stdout, errw: os.Stderr, format: o.outputFormat}
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigs)
	return r.run(ctx, prompt, sigs)
}

type headlessRun struct {
	link   daemonlink.Link
	sid    string
	out    io.Writer
	errw   io.Writer
	format string // text (""), json or stream-json
}

func (r headlessRun) run(ctx context.Context, prompt string, sigs <-chan os.Signal) int {
	snap, err := r.link.Attach(ctx, r.sid, daemonlink.RoleController)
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
			if len(pending) > 0 {
				fmt.Fprintf(r.errw, "sxh: approval needed: %s\napprove it with: sxh --resume %s\n", term.Sanitize(pending[0].Subject, term.Inline), r.sid)
				finish("error_approval_needed", pending)
				return exitNeedsApprov
			}
			t := s.Turn(turn.ID)
			if t == nil || !(state.IsTerminalTurn(t.Status) || t.Status == state.TurnInterrupted) {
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
