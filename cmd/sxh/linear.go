package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/app"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/linear"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

func newKey() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return "tui-" + hex.EncodeToString(b[:])
}

// runLinear is the append-only interactive path (design §6.1): one line
// per item, `y`/`n` for approvals, a prompt per input line, `/exit` quits.
func runLinear(ctx context.Context, link daemonlink.Link, sid string, role daemonlink.Role, caps term.Caps, in io.Reader, out io.Writer) int {
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, os.Interrupt)
	defer signal.Stop(sigs)
	return runLinearWith(ctx, link, sid, role, caps, in, out, sigs)
}

// linearExitWindow is how long after a Ctrl+C a second one exits
// (Claude Code's "Press Ctrl-C again to exit").
const linearExitWindow = 2 * time.Second

// runLinearWith is runLinear with the Ctrl+C presses given as a channel.
//
// Ctrl+C (D345-29, OWN-034; Claude Code's screen-reader mode: "Ctrl+C
// clears the text field in prompts"): linear mode reads whole lines from
// the terminal, which drops the half-typed line itself when Ctrl+C is
// pressed, so the first press only says so and keeps the session and its
// open prompt; a second press within linearExitWindow exits. A running
// turn is stopped with /interrupt, never by Ctrl+C: the press cannot
// tell a typed line from an empty one.
func runLinearWith(ctx context.Context, link daemonlink.Link, sid string, role daemonlink.Role, caps term.Caps, in io.Reader, out io.Writer, interrupts <-chan os.Signal) int {
	fmt.Fprintln(out, linear.Reason(caps.LinearReason))
	if role == "" {
		role = daemonlink.RoleApprover
	}
	snap, err := link.Attach(daemonlink.LoadMods(ctx), sid, role)
	if err != nil {
		fmt.Fprintln(out, "error: attach:", err)
		return exitError
	}
	s := state.New()
	s.Load(snap)
	p := linear.New(out)
	dcaps, _ := link.Capabilities(ctx)
	p.Grants = dcaps.Gate(daemonlink.GateGrantScopes)
	name := term.Sanitize(s.Info().Name, term.Inline)
	fmt.Fprintf(out, "session: %s (%s) · type a prompt and Enter · numbers answer questions and approvals · /diff reads the changes · /exit quits\n", name, sid)
	p.Sync(s)

	msgs := make(chan tea.Msg, 256)
	sctx, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		_ = link.Stream(sctx, sid, snap.Cursor, daemonlink.SenderFunc(func(m tea.Msg) {
			select {
			case msgs <- m:
			case <-sctx.Done():
			}
		}))
	}()
	lines := make(chan string)
	go func() {
		sc := bufio.NewScanner(in)
		sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	inputDone := false
	waiting := "" // last submitted turn, until it ends
	var lastInterrupt time.Time
	for {
		if waiting != "" {
			if t := s.Turn(waiting); t != nil && (state.IsTerminalTurn(t.Status) || t.Status == state.TurnInterrupted) {
				waiting = ""
			}
		}
		if inputDone && waiting == "" && s.ActiveTurn() == nil && len(s.PendingApprovals()) == 0 {
			break
		}
		select {
		case <-interrupts:
			now := time.Now()
			if !lastInterrupt.IsZero() && now.Sub(lastInterrupt) < linearExitWindow {
				fmt.Fprintln(out)
				printExitLine(out, exitInfo(s))
				return exitOK
			}
			lastInterrupt = now
			// The terminal echoed ^C on the typed line: start a new one.
			msg := "\nstatus: input cleared · press Ctrl+C again to exit"
			if s.ActiveTurn() != nil {
				msg += " · /interrupt stops the turn"
			}
			fmt.Fprintln(out, msg)
		case m := <-msgs:
			switch m := m.(type) {
			case daemonlink.EventsMsg:
				for _, e := range m.Events {
					s.Apply(e)
				}
				p.Sync(s)
			case daemonlink.ConnMsg:
				if m.State == state.ConnReconnecting {
					fmt.Fprintln(out, "warning: sxh-daemon connection lost · reconnecting")
				} else if m.State == state.ConnConnected {
					fmt.Fprintln(out, "status: connected")
				}
			}
		case line, ok := <-lines:
			if !ok {
				lines = nil
				inputDone = true
				continue
			}
			// A line entered between two Ctrl+C presses: they are not
			// "twice", so the next press clears again.
			lastInterrupt = time.Time{}
			if r, handled := p.Input(s, line); handled {
				if r != nil {
					if err := sendReply(ctx, link, dcaps, *r); err != nil {
						p.Rejected(s, err)
					}
				}
				continue
			}
			if strings.TrimSpace(line) == "/diff" {
				linearDiff(ctx, link, dcaps, sid, p, out)
				continue
			}
			quit, turnID := linearInput(ctx, link, s, sid, strings.TrimSpace(line), out)
			if quit {
				printExitLine(out, exitInfo(s))
				return exitOK
			}
			if turnID != "" {
				waiting = turnID
			}
		}
	}
	printExitLine(out, exitInfo(s))
	return exitOK
}

// linearInput handles one typed line that is not an answer to a prompt;
// it reports whether to quit and the id of a submitted turn.
func linearInput(ctx context.Context, link daemonlink.Link, s *state.Session, sid, line string, out io.Writer) (bool, string) {
	switch line {
	case "":
		return false, ""
	case "/exit", "/quit":
		return true, ""
	case "/interrupt":
		if t := s.ActiveTurn(); t != nil {
			_ = link.Cancel(ctx, sid, t.ID)
		}
		return false, ""
	}
	if t := s.ActiveTurn(); t != nil {
		fmt.Fprintln(out, "warning: a turn is running; wait for it or type /interrupt")
		return false, ""
	}
	t, err := link.Submit(ctx, sid, line, daemonlink.SubmitOptions{IdempotencyKey: newKey()})
	if err != nil {
		fmt.Fprintln(out, "error:", err)
		return false, ""
	}
	return false, t.ID
}

// linearDiff is /diff in linear mode: the uncommitted changes as a
// numbered list of files (linear.ShowDiff).
func linearDiff(ctx context.Context, link daemonlink.Link, caps daemonlink.Capabilities, sid string, p *linear.Printer, out io.Writer) {
	if !caps.Gate(daemonlink.GateGit) {
		fmt.Fprintln(out, "error: this sxh-daemon cannot show git changes (no "+string(daemonlink.GateGit)+")")
		return
	}
	var d linear.Diff
	if err := link.Call(ctx, "workspace.git_diff", map[string]any{"session_id": sid}, &d); err != nil {
		fmt.Fprintln(out, "error:", err)
		return
	}
	p.ShowDiff(d)
}

func exitInfo(s *state.Session) app.ExitInfo {
	return app.ExitInfo{SessionID: s.ID(), Name: s.Info().Name, Active: s.ActiveTurn() != nil || len(s.QueuedTurns()) > 0}
}

// sendReply sends the answer typed at a numbered prompt.
func sendReply(ctx context.Context, link daemonlink.Link, caps daemonlink.Capabilities, r linear.Reply) error {
	switch r.Kind {
	case linear.ReplyDecide:
		_, err := link.Decide(ctx, r.ID, daemonlink.Decision{Approve: r.Approve, Note: r.Note, Scope: r.Scope, Deny: r.Deny})
		return err
	case linear.ReplyAnswer, linear.ReplyCancel:
		if !caps.Gate(daemonlink.GateInteractions) {
			return fmt.Errorf("this sxh-daemon cannot take answers to questions (no %s)", daemonlink.GateInteractions)
		}
		if r.Kind == linear.ReplyCancel {
			return link.Call(ctx, "interaction.cancel", map[string]any{"interaction_id": r.ID, "reason": "declined in linear mode"}, nil)
		}
		return link.Call(ctx, "interaction.answer", map[string]any{"interaction_id": r.ID, "answer": r.Answer, "idempotency_key": newKey()}, nil)
	}
	return nil
}
