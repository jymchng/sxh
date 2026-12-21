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

// linearDriver is the state of one linear-mode run: the attached
// session, its mirror and printer, and the slash command running
// (linear_cmds.go).
type linearDriver struct {
	ctx   context.Context
	link  daemonlink.Link
	dcaps daemonlink.Capabilities
	role  daemonlink.Role
	tcaps term.Caps
	out   io.Writer
	in    io.Reader // the lines typed (an inputPauser on a terminal)

	sid string
	s   *state.Session
	p   *linear.Printer

	msgs       chan tea.Msg
	stopStream context.CancelFunc

	// done receives work that finished off the loop (a slash command run
	// in its own goroutine); the loop applies it.
	done chan func()
	// busy is the slash command running ("" none); lines typed meanwhile
	// that answer no prompt wait in queued.
	busy   string
	queued []string
	// dlg is the terminal UI dialog open in linear mode (linear_cmds.go).
	dlg *linearDialog
	// compacts are the /compact turns run here: turn id → arguments.
	compacts map[string]string
	// waiting is the last submitted turn, until it ends.
	waiting string
	quit    bool
}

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
	in = linearInput(in)
	if pi, ok := in.(inputPauser); ok {
		defer pi.Close()
	}
	d := &linearDriver{ctx: ctx, link: link, role: role, tcaps: caps, out: out, in: in,
		msgs: make(chan tea.Msg, 256), done: make(chan func(), 16), compacts: map[string]string{}}
	// As Claude Code's classic renderer at resume: the newest items, from
	// the last compaction (PRD-05 §6; linear.Printer.PrimeResume).
	snap, err := daemonlink.AttachTail(daemonlink.LoadMods(ctx), link, sid, role, 0)
	if err != nil {
		fmt.Fprintln(out, "error: attach:", err)
		return exitError
	}
	d.p = linear.New(out)
	d.dcaps, _ = link.Capabilities(ctx)
	d.p.Grants = d.dcaps.Gate(daemonlink.GateGrantScopes)
	d.load(sid, snap)
	name := term.Sanitize(d.s.Info().Name, term.Inline)
	fmt.Fprintf(out, "session: %s (%s) · type a prompt and Enter · numbers answer questions and approvals · / lists the commands · /exit quits\n", name, sid)
	d.p.PrimeResume(d.s)
	d.p.Sync(d.s)
	defer func() { d.stopStream(); d.closeDialog() }()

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
	var lastInterrupt time.Time
	for {
		if d.waiting != "" {
			if t := d.s.Turn(d.waiting); t != nil && (state.IsTerminalTurn(t.Status) || t.Status == state.TurnInterrupted) {
				d.waiting = ""
			}
		}
		if d.busy == "" && len(d.queued) > 0 && !d.p.Pending() {
			line := d.queued[0]
			d.queued = d.queued[1:]
			d.input(line)
			if d.quit {
				break
			}
			continue
		}
		if inputDone && d.busy == "" && d.waiting == "" && d.s.ActiveTurn() == nil && len(d.s.PendingApprovals()) == 0 && len(d.queued) == 0 {
			break
		}
		select {
		case <-interrupts:
			now := time.Now()
			if !lastInterrupt.IsZero() && now.Sub(lastInterrupt) < linearExitWindow {
				fmt.Fprintln(out)
				printExitLine(out, exitInfo(d.s))
				return exitOK
			}
			lastInterrupt = now
			// The terminal echoed ^C on the typed line: start a new one.
			msg := "\nstatus: input cleared · press Ctrl+C again to exit"
			if d.s.ActiveTurn() != nil {
				msg += " · /interrupt stops the turn"
			}
			fmt.Fprintln(out, msg)
		case fn := <-d.done:
			fn()
		case m := <-d.msgs:
			switch m := m.(type) {
			case daemonlink.EventsMsg:
				if m.SessionID != "" && m.SessionID != d.sid {
					continue // the session left by /clear or /resume
				}
				for _, e := range m.Events {
					d.s.Apply(e)
				}
				d.p.Sync(d.s)
				d.compactsEnded()
			case daemonlink.ConnMsg:
				if m.SessionID != "" && m.SessionID != d.sid {
					continue
				}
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
			d.input(line)
		}
		if d.quit {
			break
		}
	}
	printExitLine(out, exitInfo(d.s))
	return exitOK
}

// load makes sid the attached session: its mirror from snap and its
// event stream.
func (d *linearDriver) load(sid string, snap state.Snapshot) {
	if d.stopStream != nil {
		d.stopStream()
	}
	d.sid = sid
	d.s = state.New()
	d.s.Load(snap)
	d.waiting = ""
	sctx, stop := context.WithCancel(d.ctx)
	d.stopStream = stop
	msgs := d.msgs
	go func() {
		_ = d.link.Stream(sctx, sid, snap.Cursor, daemonlink.SenderFunc(func(m tea.Msg) {
			select {
			case msgs <- m:
			case <-sctx.Done():
			}
		}))
	}()
}

// input handles one typed line.
func (d *linearDriver) input(line string) {
	if d.dlg != nil && !d.p.Pending() && d.busy == "" {
		if !strings.HasPrefix(strings.TrimSpace(line), "/") {
			d.dialogInput(line)
			return
		}
		d.closeDialog() // a command: the dialog is left
		d.p.Notice("dialog closed")
	}
	if r, handled := d.p.Input(d.s, line); handled {
		if r != nil {
			d.reply(*r)
		}
		return
	}
	line = strings.TrimSpace(line)
	if d.busy != "" {
		if line != "" {
			d.queued = append(d.queued, line)
		}
		return
	}
	if strings.HasPrefix(line, "/") && d.command(line) {
		return
	}
	d.prompt(line)
}

// reply sends the answer typed at a numbered prompt.
func (d *linearDriver) reply(r linear.Reply) {
	if err := sendReply(d.ctx, d.link, d.dcaps, r); err != nil {
		d.p.Rejected(d.s, err)
	}
}

// prompt submits a typed line as a turn.
func (d *linearDriver) prompt(line string) {
	if line == "" {
		return
	}
	if t := d.s.ActiveTurn(); t != nil {
		fmt.Fprintln(d.out, "warning: a turn is running; wait for it or type /interrupt")
		return
	}
	t, err := d.link.Submit(d.ctx, d.sid, line, daemonlink.SubmitOptions{IdempotencyKey: newKey()})
	if err != nil {
		fmt.Fprintln(d.out, "error:", err)
		return
	}
	d.waiting = t.ID
}

// linearDiff is /diff in linear mode: the uncommitted changes as a
// numbered list of files (linear.ShowDiff). With several repositories
// in the session (Claude Code 2.1.352's tabs; feature
// workspace_git_repos) the list names them and "r<number>" reads
// another one; a start folder that is not in a repository but holds
// some shows the first.
func linearDiff(ctx context.Context, link daemonlink.Link, caps daemonlink.Capabilities, sid string, p *linear.Printer, out io.Writer) {
	if !caps.Gate(daemonlink.GateGit) {
		fmt.Fprintln(out, "error: this sxh-daemon cannot show git changes (no "+string(daemonlink.GateGit)+")")
		return
	}
	var read func(repo string)
	read = func(repo string) {
		params := map[string]any{"session_id": sid}
		if caps.Gate(daemonlink.GateGitRepos) {
			params["repos"] = true
			if repo != "" {
				params["repo"] = repo
			}
		}
		var d linear.Diff
		if err := link.Call(ctx, "workspace.git_diff", params, &d); err != nil {
			fmt.Fprintln(out, "error:", err)
			return
		}
		if !d.IsRepo && repo == "" && len(d.Repos) > 0 {
			read(d.Repos[0].Path)
			return
		}
		if d.Repo == "" && len(d.Repos) > 0 {
			d.Repo = d.Repos[0].Path
		}
		p.ShowDiff(d)
	}
	p.DiffRepo = read
	read("")
}

func exitInfo(s *state.Session) app.ExitInfo {
	return app.ExitInfo{SessionID: s.ID(), Name: s.Info().Name, Active: s.ActiveTurn() != nil || len(s.QueuedTurns()) > 0}
}

// sendReply sends the answer typed at a numbered prompt.
func sendReply(ctx context.Context, link daemonlink.Link, caps daemonlink.Capabilities, r linear.Reply) error {
	switch r.Kind {
	case linear.ReplyDecide:
		_, err := link.Decide(ctx, r.ID, daemonlink.Decision{Approve: r.Approve, Note: r.Note, Scope: r.Scope, Deny: r.Deny})
		if err == nil && r.CancelTurn && r.SessionID != "" && r.TurnID != "" {
			// A plain "No" stops the turn (Claude Code; the fullscreen
			// dialog does the same).
			_ = link.Cancel(ctx, r.SessionID, r.TurnID)
		}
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
