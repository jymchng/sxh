// Package linear is the append-only output path (design §6.1): screen
// readers, TERM=dumb, pipes and --linear. It projects the same
// state.Session the fullscreen app uses into labelled lines, each written
// exactly once: no cursor addressing, no rewrites, no colour, no spinner.
//
// The driver (reading input lines, deciding approvals, submitting) lives
// in cmd/sxh-tui, because only app and cmd may talk to the daemon.
package linear

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// Printer writes new state as labelled lines.
type Printer struct {
	w        io.Writer
	printed  map[string]bool // item ids, "status:<turn>:<status>", "approval:<id>:<state>"
	results  map[string]bool // tool results printed under their call
	SkipPast bool            // when set by Prime, history is not reprinted

	// Grants offers the approval's grant scopes as extra numbered
	// choices (the daemon advertises permission_grants).
	Grants bool

	ask  *asking // the prompt being answered
	mode string  // last announced permission mode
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
)

// New returns a Printer writing to w.
func New(w io.Writer) *Printer {
	return &Printer{w: w, printed: map[string]bool{}, results: map[string]bool{}}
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
	for _, it := range s.Items() {
		switch it.Type {
		case state.ItemToolResult:
			cid, out, isErr := it.ToolResult()
			if p.results[cid] {
				continue
			}
			p.results[cid] = true
			p.printed[it.ID] = true
			p.toolResult(s, cid, out, isErr)
			continue
		}
		if p.printed[it.ID] {
			continue
		}
		p.printed[it.ID] = true
		switch it.Type {
		case state.ItemUser:
			p.line("you:", it.Text())
		case state.ItemAssistant:
			if t := strings.TrimSpace(it.Text()); t != "" {
				p.line("assistant:", t)
			}
		case state.ItemReasoning:
			if t := strings.TrimSpace(it.ReasoningText()); t != "" {
				p.line("thinking:", firstLine(t))
			}
		case state.ItemToolCall:
			_, name, args := it.ToolCall()
			p.line("tool:", ToolTitle(name, args))
		case state.ItemSystem:
			p.line("system:", it.Text())
		default:
			if it.Missing {
				p.line("warning:", "content unavailable")
			}
		}
	}
	for _, a := range s.PendingApprovals() {
		key := "approval:" + a.ID + ":" + a.State
		if p.printed[key] {
			continue
		}
		p.printed[key] = true
		subject := a.Tool
		if a.CallID != "" {
			if call := s.ToolCallItem(a.CallID); call != nil {
				_, name, args := call.ToolCall()
				subject = ToolTitle(name, args)
			}
		}
		p.line("Permission Required:", subject+" · type y to approve, n to deny")
	}
	for _, t := range s.Turns() {
		key := "status:" + t.ID + ":" + t.Status
		if p.printed[key] {
			continue
		}
		p.printed[key] = true
		if msg := statusLine(t); msg != "" {
			bell := ""
			if t.Status == state.TurnCompleted {
				bell = "\a"
			}
			p.lineRaw("status:", msg, bell)
		}
	}
}

func (p *Printer) toolResult(s *state.Session, callID, out string, isErr bool) {
	out = strings.TrimSpace(term.Sanitize(out, term.ToolOutput))
	if isErr {
		p.line("tool error:", firstLine(out))
		return
	}
	n := strings.Count(out, "\n") + 1
	if out == "" {
		p.line("result:", "(no output)")
		return
	}
	summary := firstLine(out)
	if n > 1 {
		summary += fmt.Sprintf(" (+%d lines)", n-1)
	}
	p.line("result:", summary)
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
