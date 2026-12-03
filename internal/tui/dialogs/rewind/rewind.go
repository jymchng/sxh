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

// UnrestorableSummaries lists what cannot be undone ("execute_shell: go
// test ./..."), accepting objects {tool, summary} or plain strings.
func (c Checkpoint) UnrestorableSummaries() []string {
	return Summaries(c.Unrestorable)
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

// Picker lists the checkpoints.
type Picker struct {
	points []Checkpoint
	cur    int
	offset int
}

// New builds the picker with the cursor on the newest checkpoint.
func New(points []Checkpoint) *Picker {
	return &Picker{points: points, cur: max(len(points)-1, 0)}
}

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
		p.cur = min(p.cur+1, max(len(p.points)-1, 0))
	case keymap.SelectAccept:
		if len(p.points) == 0 {
			return true, dialogs.Close(ID, "")
		}
		c := Chosen{Index: p.cur, Point: p.points[p.cur]}
		return true, tea.Batch(dialogs.Close(ID, ""), func() tea.Msg { return c })
	case keymap.SelectCancel, keymap.AppEscape:
		return true, dialogs.Close(ID, "Rewind cancelled")
	}
	return true, nil
}

func (p *Picker) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	return true, nil
}

func (p *Picker) Sync(env dialogs.Env, ch state.Change) tea.Cmd { return nil }

const hint = "Enter to choose · Esc to cancel"

func (p *Picker) head(env dialogs.Env, w int) []string {
	out := []string{kit.Title(env, "Rewind")}
	out = append(out, kit.Para(env, "Restore the code and/or conversation to the point before…", w, 2, theme.Subtle)...)
	return append(out, "")
}

func (p *Picker) Height(env dialogs.Env, w int) int {
	n := max(2*len(p.points), 1)
	return dialogs.Frame{Hint: hint}.Height(len(p.head(env, w)) + n)
}

// detail is a checkpoint's second line.
func detail(c Checkpoint) string {
	var parts []string
	switch n := len(c.FilesChanged); n {
	case 0:
		parts = append(parts, "No code changes")
	case 1:
		parts = append(parts, kit.Clean(c.FilesChanged[0])+" changed")
	default:
		parts = append(parts, fmt.Sprintf("%d files changed", n))
	}
	if u := c.UnrestorableSummaries(); len(u) > 0 {
		parts = append(parts, fmt.Sprintf("%d side effect(s) can't be undone", len(u)))
	}
	if st := strings.ToLower(c.Status); st != "" && st != "completed" {
		parts = append(parts, st)
	}
	return strings.Join(parts, " · ")
}

func (p *Picker) View(env dialogs.Env, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	f := dialogs.Frame{RuleTok: theme.Rule, Margin: 2, Hint: hint}
	body := p.head(env, w)
	room := h - f.Height(len(body))
	if len(p.points) == 0 {
		body = append(body, "  "+kit.Dim(env, "Nothing to rewind yet: no prompts or file changes in this session."))
		return f.Render(env, body, w, h)
	}
	rows := len(p.points)
	more := false
	if 2*rows > room {
		more = room >= 4
		if more {
			rows = max((room-2)/2, 1)
		} else {
			rows = max(room/2, 1)
		}
	}
	p.offset = kit.Window(len(p.points), p.cur, p.offset, rows)
	if p.offset > 0 && more {
		body = append(body, kit.More(env, true, p.offset, 4))
	}
	end := min(p.offset+rows, len(p.points))
	for i := p.offset; i < end; i++ {
		c := p.points[i]
		title := term.Truncate(c.Prompt(), max(w-6, 4))
		marker := "  "
		if i == p.cur {
			marker = th.Render(theme.Suggestion, g.Prompt) + " "
			title = th.Render(theme.Suggestion, title)
		}
		body = append(body, "  "+marker+title)
		body = append(body, "    "+kit.Dim(env, term.Truncate(detail(c), max(w-6, 4))))
	}
	if rest := len(p.points) - end; rest > 0 && more {
		body = append(body, kit.More(env, false, rest, 4))
	}
	return f.Render(env, body, w, h)
}
