package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"strings"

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
	fmt.Fprintln(out, linear.Reason(caps.LinearReason))
	if role == "" {
		role = daemonlink.RoleApprover
	}
	snap, err := link.Attach(ctx, sid, role)
	if err != nil {
		fmt.Fprintln(out, "error: attach:", err)
		return exitError
	}
	s := state.New()
	s.Load(snap)
	p := linear.New(out)
	name := term.Sanitize(s.Info().Name, term.Inline)
	fmt.Fprintf(out, "session: %s (%s) · type a prompt and Enter · y/n answers approvals · /exit quits\n", name, sid)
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
		case m := <-msgs:
			switch m := m.(type) {
			case daemonlink.EventsMsg:
				for _, e := range m.Events {
					s.Apply(e)
				}
				p.Sync(s)
			case daemonlink.ConnMsg:
				if m.State == state.ConnReconnecting {
					fmt.Fprintln(out, "warning: sxhd connection lost · reconnecting")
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

// linearInput handles one typed line; it reports whether to quit and the
// id of a submitted turn.
func linearInput(ctx context.Context, link daemonlink.Link, s *state.Session, sid, line string, out io.Writer) (bool, string) {
	if pend := s.PendingApprovals(); len(pend) > 0 && line != "" {
		a := pend[0]
		switch strings.ToLower(line) {
		case "y", "yes":
			if _, err := link.Decide(ctx, a.ID, daemonlink.Decision{Approve: true}); err != nil {
				fmt.Fprintln(out, "error:", err)
			}
			return false, ""
		case "n", "no":
			if _, err := link.Decide(ctx, a.ID, daemonlink.Decision{Approve: false, Note: "denied in linear mode"}); err != nil {
				fmt.Fprintln(out, "error:", err)
			}
			return false, ""
		}
	}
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

func exitInfo(s *state.Session) app.ExitInfo {
	return app.ExitInfo{SessionID: s.ID(), Name: s.Info().Name, Active: s.ActiveTurn() != nil || len(s.QueuedTurns()) > 0}
}
