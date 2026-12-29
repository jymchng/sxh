// Package rewind is the checkpoint picker of /rewind, /checkpoint, /undo
// and Esc Esc (SESS-07, CMD-15; capture claude-code/18): the turns from
// session.checkpoints (prompts and file changes only), newest at the
// bottom with the cursor on it. Enter returns a Chosen intent; the app
// opens the action menu (restore code and/or conversation, summarise
// from or up to here, never mind).
package rewind

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// ID is the picker's dialog id.
const ID = "rewind"

// Checkpoint is one session.checkpoints row (BE-B).
type Checkpoint struct {
	TurnID       string            `json:"turn_id"`
	Input        string            `json:"input"`
	InputPreview string            `json:"input_preview"`
	Source       string            `json:"source"`
	Status       string            `json:"status"`
	HasPrompt    bool              `json:"has_prompt"`
	FirstSeq     int64             `json:"first_seq"`
	LastSeq      int64             `json:"last_seq"`
	FilesChanged []string          `json:"files_changed"`
	Unrestorable []json.RawMessage `json:"unrestorable"`
	CreatedAt    time.Time         `json:"created_at"`
	// PermissionMode is the mode the prompt ran in ("" from a daemon that
	// does not say).
	PermissionMode string `json:"permission_mode"`
	// Restore is what restoring the code to this point would change now
	// (nil from a daemon that does not measure it).
	Restore *RestoreStats `json:"restore"`
	// ItemID is set on the row of a local command kept as a user
	// message (/export, /effort, /clear): the item to go back to. Such
	// a row is not a turn; TurnID names the next prompt's turn, if any.
	ItemID string `json:"-"`
	// PreviousSession is set on the first row after a /clear of this
	// run: the session that was left, which Enter opens again.
	PreviousSession string `json:"-"`
}

// Command builds the row of a local command record: line is the command
// as typed ("/export x.txt"), next the prompt after it (nil when it is
// the last), whose turn and code changes are the row's.
func Command(itemID, line string, seq int64, at time.Time, next *Checkpoint) Checkpoint {
	c := Checkpoint{ItemID: itemID, Input: line, InputPreview: line, Source: "user", HasPrompt: true,
		FirstSeq: seq, LastSeq: seq, CreatedAt: at, Restore: &RestoreStats{}}
	if next != nil {
		c.TurnID, c.Restore = next.TurnID, next.Restore
		if next.Restore == nil {
			c.FilesChanged = next.FilesChanged
		}
	}
	return c
}

// Previous is the row Claude Code 2.1.358 puts first after a /clear:
// `/resume <id> (previous session)`, with nothing under it.
func Previous(sessionID string) Checkpoint {
	return Checkpoint{PreviousSession: sessionID, Input: "/resume " + sessionID + " (previous session)", HasPrompt: true}
}

// Merge puts the command rows among the prompts, in the conversation's
// order.
func Merge(points, commands []Checkpoint) []Checkpoint {
	out := append(append([]Checkpoint{}, points...), commands...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].FirstSeq < out[j].FirstSeq })
	return out
}

// RestoreStats are session.checkpoints' restore counts: the files that
// differ now from the checkpoint, the lines added and removed since, the
// changed paths without a pre-image, and whether a read failed.
type RestoreStats struct {
	Files        []string `json:"files"`
	Added        int      `json:"added"`
	Removed      int      `json:"removed"`
	Unrestorable int      `json:"unrestorable"`
	Unknown      bool     `json:"unknown"`
}

// Counts is Claude Code's ` +A -R` after a file count or before `in
// <file>` (a zero side is left out; "" when both are zero).
func (r *RestoreStats) Counts() string {
	out := ""
	if r != nil && r.Added > 0 {
		out += " +" + strconv.Itoa(r.Added)
	}
	if r != nil && r.Removed > 0 {
		out += " -" + strconv.Itoa(r.Removed)
	}
	return out
}

// codeNote is the code part of a checkpoint's row, as Claude Code
// writes it: `No code changes`, `<file> +A -R`, `N files changed +A -R`,
// with `, can't restore N more` for changed paths that have no
// pre-image, or `Code changes unknown` when the files could not be
// compared.
func (r *RestoreStats) codeNote() string {
	note := ""
	switch n := len(r.Files); {
	case n == 0 && (r.Unknown || r.Unrestorable > 0):
		return "Code changes unknown"
	case n == 0:
		return "No code changes"
	case n == 1:
		note = kit.Clean(filepath.Base(r.Files[0])) + r.Counts()
	default:
		note = fmt.Sprintf("%d files changed", n) + r.Counts()
	}
	if r.Unrestorable > 0 {
		note += fmt.Sprintf(", can't restore %d more", r.Unrestorable)
	}
	return note
}

// Prompt is the checkpoint's prompt for display (one line).
func (c Checkpoint) Prompt() string {
	p := c.InputPreview
	if p == "" {
		p = c.Input
	}
	if p = kit.FirstLine(p); p == "" {
		return "(no prompt)"
	}
	return p
}

// UnrestorableSummaries lists what cannot be undone ("Bash: go
// test ./..."), accepting objects {tool, summary} or plain strings.
func (c Checkpoint) UnrestorableSummaries() []string {
	return Summaries(c.Unrestorable)
}

// NoBackupPaths are the checkpoint's changed files without a pre-image
// (session.checkpoints "unrestorable" names them as strings): their
// backup failed when they were changed.
func (c Checkpoint) NoBackupPaths() []string {
	var out []string
	for _, r := range c.Unrestorable {
		var s string
		if json.Unmarshal(r, &s) == nil && s != "" {
			out = append(out, s)
		}
	}
	return out
}

// UnrestorableEffects are the checkpoint's other entries (side effects
// such as commands, as {"tool","summary"}).
func (c Checkpoint) UnrestorableEffects() []json.RawMessage {
	var out []json.RawMessage
	for _, r := range c.Unrestorable {
		var s string
		if json.Unmarshal(r, &s) != nil {
			out = append(out, r)
		}
	}
	return out
}

// Summaries formats not_restorable / unrestorable entries.
func Summaries(raw []json.RawMessage) []string {
	var out []string
	for _, r := range raw {
		var s string
		if json.Unmarshal(r, &s) == nil {
			out = append(out, kit.Clean(s))
			continue
		}
		var o struct {
			Tool    string `json:"tool"`
			Summary string `json:"summary"`
		}
		if json.Unmarshal(r, &o) == nil {
			v := o.Tool
			if o.Summary != "" {
				if v != "" {
					v += ": "
				}
				v += o.Summary
			}
			out = append(out, kit.Clean(v))
		}
	}
	return out
}

// Chosen is the picked checkpoint (index into the list).
type Chosen struct {
	Index int
	Point Checkpoint
}

// Picker lists the checkpoints and, last, where the conversation is now.
type Picker struct {
	points []Checkpoint
	cur    int // len(points): "(current)"
	offset int
	// ConversationOnly: file checkpoints are off, so only the
	// conversation can go back.
	ConversationOnly bool
}

// New builds the picker with the cursor on "(current)".
func New(points []Checkpoint) *Picker {
	return &Picker{points: points, cur: len(points)}
}

// Select moves the cursor to point i.
func (p *Picker) Select(i int) { p.cur = min(max(i, 0), len(p.points)) }

func (p *Picker) ID() string                   { return ID }
func (p *Picker) Placement() dialogs.Placement { return dialogs.Pane }
func (p *Picker) Modal() bool                  { return true }
func (p *Picker) Contexts() []keymap.Context {
	return []keymap.Context{keymap.MessageSelector, keymap.Select}
}

func (p *Picker) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	switch a {
	case keymap.SelectPrev:
		p.cur = max(p.cur-1, 0)
	case keymap.SelectNext:
		p.cur = min(p.cur+1, len(p.points))
	case keymap.SelectAccept:
		if p.cur >= len(p.points) { // nothing to go back to, or "(current)"
			return true, dialogs.Close(ID, "")
		}
		c := Chosen{Index: p.cur, Point: p.points[p.cur]}
		return true, tea.Batch(dialogs.Close(ID, ""), func() tea.Msg { return c })
	case keymap.SelectCancel, keymap.AppEscape:
		return true, dialogs.Close(ID, "")
	}
	return true, nil
}

func (p *Picker) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	return true, nil
}

// ClosesOnTyping: Claude Code 2.1.349 (D349-14) closes the rewind menu on
// typed text ("j" and "k" too), which goes into the prompt instead of
// being lost or moving the selection.
func (p *Picker) ClosesOnTyping(tea.KeyPressMsg) (string, bool) { return "", true }

func (p *Picker) Sync(env dialogs.Env, ch state.Change) tea.Cmd { return nil }

// The rows of Claude Code 2.1.354 (live, captures cc-2.1.354/rewind-mode):
// a blank row under the title, under the line and after each prompt,
// `(current)` last, and the keys under it.
const (
	hint      = "\u2191/\u2193 to navigate \u00b7 enter to continue \u00b7 esc to cancel"
	hintEmpty = "esc to cancel"
)

func (p *Picker) frame() dialogs.Frame {
	f := dialogs.Frame{RuleTok: theme.Rule, Margin: 2, Hint: hint}
	if len(p.points) == 0 {
		f.Hint = hintEmpty
	}
	return f
}

func (p *Picker) head(env dialogs.Env, w int) []string {
	out := []string{kit.Title(env, "Rewind"), ""}
	if len(p.points) == 0 {
		return out
	}
	lead := "Restore the code and/or conversation to the point before\u2026"
	if p.ConversationOnly {
		lead = "Restore the conversation to the point before\u2026"
	}
	return append(append(out, kit.Para(env, lead, w, 2, theme.Text)...), "")
}

// listRows are the rows of the whole list: three a prompt, one for
// "(current)".
func (p *Picker) listRows() int { return 3*len(p.points) + 1 }

func (p *Picker) Height(env dialogs.Env, w int) int {
	return p.frame().Height(len(p.head(env, w)) + p.listRows())
}

// detail is a checkpoint's second line.
func detail(c Checkpoint) string {
	if c.PreviousSession != "" {
		return ""
	}
	var parts []string
	switch n := len(c.FilesChanged); {
	case c.Restore != nil:
		parts = append(parts, c.Restore.codeNote())
	case n == 0:
		parts = append(parts, "No code changes")
	case n == 1:
		parts = append(parts, kit.Clean(filepath.Base(c.FilesChanged[0])))
	default:
		parts = append(parts, fmt.Sprintf("%d files changed", n))
	}
	if u := Summaries(c.UnrestorableEffects()); len(u) > 0 {
		parts = append(parts, fmt.Sprintf("%d side effect(s) can't be undone", len(u)))
	}
	// A cancelled prompt has no word for it: Claude Code 2.1.358 (live,
	// Esc before any output, then Esc Esc) reads `No code changes`; sxh
	// read `No code changes · cancelled`.
	if st := strings.ToLower(c.Status); st != "" && st != "completed" && st != "cancelled" {
		parts = append(parts, st)
	}
	return strings.Join(parts, " · ")
}

func (p *Picker) View(env dialogs.Env, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	f := p.frame()
	body := p.head(env, w)
	room := h - f.Height(len(body))
	if len(p.points) == 0 {
		body = append(body, "  "+kit.Dim(env, "Nothing to rewind to yet."))
		return f.Render(env, body, w, h)
	}
	n := len(p.points) + 1
	rows := n
	if p.listRows() > room {
		rows = max((room-1)/3, 1) // with an "\u2191 N more" or a "\u2193 N more" row
	}
	off := kit.Window(n, p.cur, p.offset, rows)
	if off > 0 && off+rows < n && 3*rows+2 > room && rows > 1 { // with both
		rows--
		off = kit.Window(n, p.cur, p.offset, rows)
	}
	p.offset = off
	if p.offset > 0 {
		body = append(body, kit.More(env, true, p.offset, 4))
	}
	end := min(p.offset+rows, n)
	for i := p.offset; i < end; i++ {
		marker := "  "
		if i == p.cur {
			marker = th.Render(theme.Suggestion, g.Prompt) + " "
		}
		if i == len(p.points) {
			sp := theme.Spec{Italic: true}
			if i == p.cur {
				sp = th.Spec(theme.Suggestion).Merge(sp)
			}
			body = append(body, "  "+marker+sp.Style().Styled("(current)"))
			break
		}
		c := p.points[i]
		title := term.Truncate(c.Prompt(), max(w-6, 4))
		if i == p.cur {
			title = th.Render(theme.Suggestion, title)
		}
		body = append(body, "  "+marker+title, "    "+kit.Dim(env, term.Truncate(detail(c), max(w-6, 4))), "")
	}
	if rest := n - end; rest > 0 {
		body = append(body, kit.More(env, false, rest, 4))
	}
	return f.Render(env, body, w, h)
}
