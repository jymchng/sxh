// Package linear is the append-only output path (design §6.1): screen
// readers, TERM=dumb, pipes and --linear. It projects the same
// state.Session the fullscreen app uses into labelled lines, each written
// exactly once: no cursor addressing, no rewrites, no colour, no spinner.
//
// The driver (reading input lines, deciding approvals, submitting) lives
// in cmd/sxh, because only app and cmd may talk to the daemon.
package linear

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/mattn/go-isatty"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// Printer writes new state as labelled lines.
type Printer struct {
	w        io.Writer
	sessID   string          // the session the prompts are answered in (Input)
	printed  map[string]bool // item ids, "status:<turn>:<status>", "approval:<id>:<state>"
	results  map[string]bool // tool results printed under their call
	SkipPast bool            // when set by Prime, history is not reprinted

	// Grants offers the approval's grant scopes as extra numbered
	// choices (the daemon advertises permission_grants).
	Grants bool

	ask  *asking // the prompt being answered
	diff *Diff   // the open /diff list (diff.go)
	// DiffRepo reads another repository of the session into the /diff
	// list (set by the caller; diff.go).
	DiffRepo func(path string)
	mode     string // last announced permission mode
	typed    string // the line being answered (quoted when it is refused)

	// Marks writes OSC 133 semantic prompt marks around each turn
	// (A11Y-03): C when a turn starts its output, D;<status> when it
	// ends, then A and B: ready for the next prompt. Terminals and screen
	// readers use them to jump between turns. On by default when the
	// output is a terminal; never into a pipe or a file.
	Marks bool
}

// Item types the daemon adds for interactions and other workstreams
// (internal/domain/conversation/item.go).
const (
	itemQuestion   = "question"
	itemPlan       = "plan"
	itemUserShell  = "user_shell"
	itemTodoList   = "todo_list"
	itemCompaction = "compaction"
	itemInbound    = "inbound_message"
	itemSubagent   = "subagent"
	itemSteer      = "steer"
	itemContext    = "context"
	itemLocalCmd   = "local_command"
)

// New returns a Printer writing to w.
func New(w io.Writer) *Printer {
	return &Printer{w: w, printed: map[string]bool{}, results: map[string]bool{}, Marks: isTerminal(w)}
}

// isTerminal reports whether w is a terminal device.
func isTerminal(w io.Writer) bool {
	f, ok := w.(interface{ Fd() uintptr })
	return ok && (isatty.IsTerminal(f.Fd()) || isatty.IsCygwinTerminal(f.Fd()))
}

// OSC 133 marks (FinalTerm semantic prompts).
const (
	markPromptStart = "\x1b]133;A\a"
	markInputStart  = "\x1b]133;B\a"
	markOutputStart = "\x1b]133;C\a"
)

func markEnd(code int) string { return "\x1b]133;D;" + strconv.Itoa(code) + "\a" }

// isEnd reports whether a turn status ends the turn (gets a D mark).
func isEnd(status string) bool {
	switch status {
	case state.TurnCompleted, state.TurnFailed, state.TurnCancelled, state.TurnInterrupted:
		return true
	}
	return false
}

// mark writes the marks of a turn status change.
func (p *Printer) mark(status string) {
	if !p.Marks {
		return
	}
	switch status {
	case state.TurnRunning:
		fmt.Fprint(p.w, markOutputStart)
	case state.TurnCompleted:
		fmt.Fprint(p.w, markEnd(0)+markPromptStart+markInputStart)
	case state.TurnFailed:
		fmt.Fprint(p.w, markEnd(1)+markPromptStart+markInputStart)
	case state.TurnCancelled, state.TurnInterrupted:
		fmt.Fprint(p.w, markEnd(130)+markPromptStart+markInputStart)
	}
}

// Reason formats the activation line: "[Screen Reader Mode: on via pipe]".
func Reason(why string) string { return "[Screen Reader Mode: on via " + why + "]" }

// Prime marks everything already in s as printed (attach to an existing
// session without replaying it), except pending approvals.
func (p *Printer) Prime(s *state.Session) {
	for _, it := range s.Items() {
		p.printed[it.ID] = true
		if it.Type == state.ItemToolResult {
			cid, _, _ := it.ToolResult()
			p.results[cid] = true
		}
	}
	for _, t := range s.Turns() {
		p.printed["status:"+t.ID+":"+t.Status] = true
	}
	for _, it := range s.Items() {
		if it.Type == itemQuestion || it.Type == itemPlan {
			if in := decodeInteraction(it); in.State != "PENDING" {
				p.printed["outcome:"+it.ID] = true
			}
		}
	}
	p.mode = s.PermissionMode()
}

// PrimeResume is what a resume prints (PRD-05 §6, owner open question,
// decided as Claude Code): Claude Code's classic renderer, which writes
// to the terminal's scrollback, starts the history at the last
// compaction (2.1.337 sE: messages before the last compact boundary are
// dropped, `ho`) and shows at most the newest 200 messages (`xm`, LC=200);
// the attach loads that tail (daemonlink.AttachTail). The items before
// the session's last compaction item, and the turns that only they
// belong to, are marked printed; the rest prints with Sync.
func (p *Printer) PrimeResume(s *state.Session) {
	items := s.Items()
	k := -1
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Type == itemCompaction {
			k = i
			break
		}
	}
	if k <= 0 {
		return
	}
	kept := map[string]bool{}
	for _, it := range items[k:] {
		kept[it.TurnID] = true
	}
	for _, it := range items[:k] {
		p.printed[it.ID] = true
		if it.Type == state.ItemToolResult {
			cid, _, _ := it.ToolResult()
			p.results[cid] = true
		}
		if it.Type == itemQuestion || it.Type == itemPlan {
			p.printed["outcome:"+it.ID] = true
		}
	}
	at := items[k].CreatedAt
	for _, t := range s.Turns() {
		if !kept[t.ID] && (t.CreatedAt.Before(at) || seenBefore(items[:k], t.ID)) && isEnd(t.Status) {
			p.printed["status:"+t.ID+":"+t.Status] = true
			p.printed["status:"+t.ID+":"+state.TurnRunning] = true
		}
	}
}

// seenBefore reports a turn with an item in items.
func seenBefore(items []*state.Item, turnID string) bool {
	for _, it := range items {
		if it.TurnID == turnID {
			return true
		}
	}
	return false
}

func (p *Printer) line(label, text string) { p.lineRaw(label, text, "") }

// lineRaw writes a sanitised labelled line followed by a raw suffix (the
// BEL that announces a finished turn).
func (p *Printer) lineRaw(label, text, raw string) {
	text = term.Sanitize(text, term.Prose)
	if label != "" {
		text = label + " " + text
	}
	fmt.Fprintln(p.w, strings.TrimRight(text, "\n")+raw)
}

// Sync prints everything new in s since the last call.
func (p *Printer) Sync(s *state.Session) {
	p.syncMode(s)
	for _, it := range s.Items() {
		switch it.Type {
		case state.ItemToolResult:
			cid, out, isErr := it.ToolResult()
			if p.results[cid] {
				continue
			}
			p.results[cid] = true
			p.printed[it.ID] = true
			if call := s.ToolCallItem(cid); call != nil {
				if _, name, _ := call.ToolCall(); interactionTool(name) {
					continue
				}
			}
			p.toolResult(s, cid, out, isErr)
			continue
		case itemQuestion, itemPlan:
			if p.printed[it.ID] { // updated: answered, declined, expired
				p.interactionOutcome(it, decodeInteraction(it))
				continue
			}
		}
		if p.printed[it.ID] {
			continue
		}
		p.printed[it.ID] = true
		p.item(s, it)
	}
	p.syncPrompt(s)
	for _, t := range s.Turns() {
		key := "status:" + t.ID + ":" + t.Status
		if p.printed[key] {
			continue
		}
		p.printed[key] = true
		// C (output start) once per turn, also when the turn ran and
		// ended between two syncs and "running" was never seen.
		started := "status:" + t.ID + ":" + state.TurnRunning
		if t.Status == state.TurnRunning || (!p.printed[started] && isEnd(t.Status)) {
			p.printed[started] = true
			p.mark(state.TurnRunning)
		}
		if msg := statusLine(t); msg != "" {
			bell := ""
			if t.Status == state.TurnCompleted {
				bell = "\a"
			}
			p.lineRaw("status:", msg, bell)
		}
		if t.Status != state.TurnRunning {
			p.mark(t.Status)
		}
	}
}

// syncMode announces permission mode changes: "[plan mode on]".
func (p *Printer) syncMode(s *state.Session) {
	m := s.PermissionMode()
	if m == p.mode {
		return
	}
	prev := p.mode
	p.mode = m
	if prev == "" && (m == "" || m == "default") {
		return // the default needs no announcement at start
	}
	p.line("", modeAnnouncement(m, prev))
}

func modeAnnouncement(mode, prev string) string {
	switch mode {
	case "plan":
		return "[plan mode on]"
	case "acceptEdits":
		return "[accept edits on]"
	case "bypassPermissions":
		return "[bypass permissions on]" // the footer's indicators, Claude Code's words
	case "auto":
		return "[auto mode on]"
	case "dontAsk":
		return "[don't ask on]"
	case "", "default":
		if prev == "plan" {
			return "[plan mode off]"
		}
		return "[default permissions]"
	}
	return "[" + term.Sanitize(mode, term.Inline) + " mode on]"
}

func (p *Printer) toolResult(s *state.Session, callID, out string, isErr bool) {
	out = strings.TrimSpace(term.Sanitize(out, term.ToolOutput))
	if isErr {
		p.line("tool error:", firstLine(out))
		return
	}
	p.line("result:", summarise(out))
}

func statusLine(t *state.Turn) string {
	switch t.Status {
	case state.TurnRunning:
		return "running"
	case state.TurnWaitingForApproval:
		return "waiting for approval"
	case state.TurnQueued:
		return "queued"
	case state.TurnCompleted:
		if t.StartedAt != nil && t.CompletedAt != nil {
			return "done in " + anim.FormatElapsed(t.CompletedAt.Sub(*t.StartedAt).Round(time.Second))
		}
		return "done"
	case state.TurnFailed:
		if t.Error != "" {
			return "failed: " + t.Error
		}
		return "failed"
	case state.TurnCancelled, state.TurnInterrupted:
		if t.Metadata["prompt_hook"] != "" {
			return "done" // the hook's notice was read
		}
		return "interrupted"
	}
	return ""
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// ToolTitle formats a call as `Bash(ls -la)` (shared naming with the
// transcript's tool renderers).
func ToolTitle(name string, args []byte) string {
	title, arg := toolDisplay(name, args)
	if arg == "" {
		return title
	}
	return title + "(" + term.Sanitize(arg, term.Inline) + ")"
}
