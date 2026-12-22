package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// Mid-turn delivery of queued prompts (COMP-31; composer-keys.md §9,
// docs/protocol/turns.md "Mid-turn delivery"). The daemon hands the
// session's queued prompts to the running turn after its next tool batch
// (turn.queued_delivered): the queued turn ends, so the "Queued" row goes
// away, and its text lands in the transcript as a user message of the
// running turn, where it was taken. Nothing here has to move the prompt.
//
// Like Claude Code, a prompt a slash command produced (/plan <task>,
// /init, custom commands and skills) waits for the end of the turn: it is
// submitted with delivery "turn_end". Typed prompts are delivered
// mid-turn; `!` input never enters the turn queue.

type midTurnState struct {
	fromCommand bool // the prompt being submitted comes from a slash command
	// shown, when set, is what the notice of the next mid-turn result
	// says instead of its record (a record's code spans are not shown
	// as such on Claude Code's notifications row); "" shows nothing.
	shown *string
	// resultFor is the dialog that was on top when the last mid-turn
	// result was shown: its closing then adds no "dismissed" notice.
	resultFor string
	// localSteps counts the daemon calls still in flight for a queued
	// command the drain ran (trackLocal); the next entry waits for them.
	localSteps int
	// now holds the lines of the custom commands send now is rendering
	// ("/name args"): their prompts are delivered into the running turn.
	now map[string]bool
	// nowHeld: other slash commands stay queued behind the commands
	// being sent now (turn.send_now {held} with their delivery).
	nowHeld bool
}

func midTurnUI(m *Model) *midTurnState { return feature[midTurnState](m, "midturn") }

func init() {
	RegisterSubmitOptionsHook(func(m *Model, _ string, o *daemonlink.SubmitOptions) {
		if midTurnUI(m).fromCommand && m.gate(string(daemonlink.GateQueueMidTurn)) {
			o.Delivery = "turn_end"
		}
	})
}

// sendCommandPrompt submits a prompt a slash command produced: like
// sendPrompt, but a queued one waits for the end of the running turn.
func (m *Model) sendCommandPrompt(text string) tea.Cmd {
	st := midTurnUI(m)
	if st.now[text] {
		// Sent now (Ctrl+X Ctrl+S): delivered into the running turn.
		delete(st.now, text)
		if m.s.ActiveTurn() != nil && m.o.Role.CanSubmit() {
			return m.submitNow(nil, []string{text}, text, st.nowHeld && len(st.now) == 0, false)
		}
	}
	st.fromCommand = true
	defer func() { st.fromCommand = false }()
	return m.sendPrompt(text, false)
}

// Slash commands and `!` input typed while a turn runs (Claude Code
// 2.1.336; docs/cc-parity/midturn-queue.md). Claude Code runs a command
// at once only when it is "immediate" (its dialogs and settings: /model,
// /status, /goal, ...); any other command, custom commands and skills
// included, and `!` shell input are queued: they show in the queue as
// `❯ /name args` or `! command` and run when the turn has ended, in the
// order they were typed. They never reach the running turn (a prompt
// queued after them still does, at the next tool round). They wait in
// this client's own queue (Model.queue), not the daemon's.

// inputKind is the kind of an entry of the client's own queue.
type inputKind int

const (
	inputPrompt  inputKind = iota // a prompt (the daemon had no queue, or was unreachable)
	inputCommand                  // a slash command line, "/name args"
	inputShell                    // a "!" command (text without the "!")
)

// localInput is an entry of the client's own queue.
type localInput struct {
	text string
	kind inputKind
	// prior: the daemon's queued prompts when this was queued; a prompt
	// not among them was queued after it.
	prior map[string]bool
	// ide is the editor selection a prompt was typed with (nil: none).
	ide *daemonlink.IDESelection
}

// behindTurns notes the daemon's prompts q is queued behind.
func (m *Model) behindTurns(q localInput) localInput {
	q.prior = map[string]bool{}
	for _, t := range m.s.QueuedUserTurns() {
		q.prior[t.ID] = true
	}
	return q
}

// queuePrompt puts a prompt into the client's own queue, with the editor
// selection shown now: one made later belongs to the next prompt
// (D354-95).
func (m *Model) queuePrompt(text string) {
	q := m.behindTurns(promptInput(text))
	q.ide = m.ideTake()
	m.queue = append(m.queue, q)
}

func promptInput(text string) localInput { return localInput{text: text} }

// draft is the entry as the composer shows it when it is taken back.
func (q localInput) draft() string {
	if q.kind == inputShell {
		return "!" + q.text
	}
	return q.text
}

// localPrompts lists the prompts of the client's queue (what send now
// may send; commands and `!` input are never sent into a turn).
func (m *Model) localPrompts() (ps []localInput) {
	for _, q := range m.queue {
		if q.kind == inputPrompt {
			ps = append(ps, q)
		}
	}
	return ps
}

// dropLocalPrompts removes the prompts from the client's queue and keeps
// its commands.
func (m *Model) dropLocalPrompts() {
	keep := m.queue[:0:0]
	for _, q := range m.queue {
		if q.kind != inputPrompt {
			keep = append(keep, q)
		}
	}
	m.queue = keep
}

// midTurnCommands are the commands that run at once while a turn runs:
// Claude Code 2.1.341's `immediate` commands as its fullscreen renderer
// (sxh's only one) has them, mapped onto sxh's names (nil: always; else
// when it returns true for the arguments), checked live command by
// command (docs/cc-parity/knowledge/14-tui.md, "Slash commands typed
// mid-turn"). The sxh-only commands
// that act on the running turn, its queue or other sessions run at once
// too. Every other command, every custom command, every skill and every
// unknown name waits for the turn's end.
var midTurnCommands = map[string]func(args string) bool{
	// Claude Code 2.1.341, live: runs at once.
	"autocompact": nil, "btw": nil, "color": nil, "effort": nil, "exit": nil, "fast": nil,
	"feedback": nil, "bug": nil, "focus": nil, "goal": nil, "hooks": nil, "mcp": nil,
	"model": nil, "permissions": nil, "plugin": nil, "rename": nil, "skills": nil,
	"status": nil, "tasks": nil, "usage": nil, "workflows": nil,
	"add-dir": nil, "config": nil, "theme": nil,
	// immediate in the bundle (2.1.341 `immediate:!0`); sxh has them.
	"artifacts": nil, "skill-doctor": nil,
	// help and background without arguments (bundle 2.1.336; live:
	// both ran at once without); sandbox unless installing (bundle).
	// /diff is queued since 2.1.341 (live, in and out of a git
	// repository), as are /vim and /output-style.
	"help": noArgs, "background": noArgs,
	"sandbox": func(args string) bool { return strings.TrimSpace(args) != "install" },
	// sxh only: they act on the running turn, the queue, the approvals,
	// background agents, other sessions or the view.
	"remove-dir": hasArgs,
	"interrupt":  nil, "steer": nil, "unqueue": nil, "approvals": nil, "stop-agents": nil,
	"agents": nil, "todos": nil, "hub": nil, "back": nil, "msg": nil, "profile": nil,
}

func noArgs(args string) bool { return strings.TrimSpace(args) == "" }

func hasArgs(args string) bool { return strings.TrimSpace(args) != "" }

// runsMidTurn reports whether command c with args runs while a turn runs.
func runsMidTurn(c *commands.Command, args string) bool {
	f, ok := midTurnCommands[c.Name]
	return ok && (f == nil || f(args))
}

// queueWhileBusy queues a command line or `!` input that must wait for
// the running turn to end, and reports whether it did.
func (m *Model) queueWhileBusy(q localInput) bool {
	if (!m.busy() && !m.shellHolding()) || !m.o.Role.CanSubmit() {
		return false
	}
	m.queue = append(m.queue, m.behindTurns(q))
	return true
}

// commandLine is "/name args".
func commandLine(name, args string) string {
	if args = strings.TrimSpace(args); args != "" {
		return "/" + name + " " + args
	}
	return "/" + name
}

// runLocal runs an entry of the client's queue once the session is idle.
func (m *Model) runLocal(q localInput) tea.Cmd {
	switch q.kind {
	case inputShell:
		return m.runShell(q.text)
	case inputCommand:
		typed, args, _ := strings.Cut(strings.TrimPrefix(q.text, "/"), " ")
		name, args := strings.ToLower(typed), strings.TrimSpace(args)
		if m.isCustom(name) {
			// A custom command or skill: rendered now, sent as a turn.
			return m.trackLocal(m.renderCustom(name, args))
		}
		if c, ok := commands.Lookup(name); !ok || !m.commandEnabled(c) {
			// A name typed while a turn ran that is no command: Claude
			// Code 2.1.341 queues it and says so when its turn comes
			// (`∷ Unknown command: /stop. Did you mean /loop?`).
			return m.unknownCommand(composer.Submission{Command: typed, Args: args})
		}
		return m.trackLocal(m.runCommand(name, args))
	}
	defer m.ideSending(q.ide)()
	return m.doSubmit(q.text, false)
}

// A command or `!` entry left in the local queue runs once the TUI is
// idle again: after the turn, after the entry before it (a pane it opened
// has closed, its shell command has returned). Turn changes drain the
// queue too (applyEvents); this hook covers the steps that change no
// turn.
func init() {
	RegisterUpdateHook(func(m *Model, _ tea.Msg) tea.Cmd {
		if len(m.queue) == 0 || m.queue[0].kind == inputPrompt || m.dlg.Len() > 0 || midTurnUI(m).localSteps > 0 {
			return nil
		}
		if st := feature[shellRuns](m, "shell"); len(st.runs) > 0 || m.shellPending() {
			return nil
		}
		return m.drainQueue()
	})
}

// localStepMsg carries the message of a command a queued command started
// (trackLocal).
type localStepMsg struct{ inner tea.Msg }

// trackLocal follows the asynchronous steps of a queued command (most
// commands call the daemon first and open their pane when it answers, as
// /context does) so the next queued entry waits for them: Claude Code
// runs queued commands one after the other. Daemon-call continuations
// (callMsg) and batches are followed; any other message ends the chain.
func (m *Model) trackLocal(cmd tea.Cmd) tea.Cmd {
	if cmd == nil {
		return nil
	}
	midTurnUI(m).localSteps++
	return func() tea.Msg { return localStepMsg{inner: cmd()} }
}

func init() {
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(localStepMsg); !ok {
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd {
			st := midTurnUI(m)
			st.localSteps = max(st.localSteps-1, 0)
			switch in := msg.(localStepMsg).inner.(type) {
			case nil:
				return nil
			case callMsg:
				return m.trackLocal(in.then(m))
			case tea.BatchMsg:
				cmds := make([]tea.Cmd, 0, len(in))
				for _, c := range in {
					cmds = append(cmds, m.trackLocal(c))
				}
				return tea.Batch(cmds...)
			default:
				return func() tea.Msg { return in }
			}
		}
	})
}
