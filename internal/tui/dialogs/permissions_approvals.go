package dialogs

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// PendingEntry is one request waiting for a human, in /approvals: an
// approval or an interaction, in the attached session or another one.
type PendingEntry struct {
	Approval    *state.Approval
	Interaction *state.Interaction
	SessionID   string
	SessionName string
	Agent       string // child agent type ("" for a top-level session)
	Current     bool   // belongs to the attached session
	CreatedAt   time.Time
}

// ApprovalsRefreshIntent asks the app to reload /approvals.
type ApprovalsRefreshIntent struct{}

// OpenPendingIntent asks the app to open the pane for an entry.
type OpenPendingIntent struct{ Entry PendingEntry }

// Approvals is the /approvals overlay (CMD-54, PERM-06): every pending
// approval and question the daemon reports, across sessions, oldest
// first. Enter opens the request's pane.
type Approvals struct {
	entries []PendingEntry
	loaded  bool
	err     string
	cursor  int
	sigRev  int64
}

// NewApprovals returns the overlay, loading.
func NewApprovals() *Approvals { return &Approvals{} }

// SetEntries installs the loaded list.
func (d *Approvals) SetEntries(es []PendingEntry) {
	d.entries, d.loaded, d.err = es, true, ""
	if d.cursor >= len(es) {
		d.cursor = max(len(es)-1, 0)
	}
}

// SetError shows a failed load.
func (d *Approvals) SetError(err string) { d.err, d.loaded = err, true }

func (d *Approvals) ID() string           { return "approvals" }
func (d *Approvals) Placement() Placement { return Pane }
func (d *Approvals) Modal() bool          { return true }
func (d *Approvals) Contexts() []keymap.Context {
	return []keymap.Context{keymap.Select}
}

// HandleAction implements Dialog.
func (d *Approvals) HandleAction(env Env, a keymap.Action, key string) (bool, tea.Cmd) {
	n := len(d.entries)
	switch a {
	case keymap.SelectCancel:
		return true, Close(d.ID(), "")
	case keymap.SelectPrev:
		if n > 0 {
			d.cursor = (d.cursor - 1 + n) % n
		}
	case keymap.SelectNext:
		if n > 0 {
			d.cursor = (d.cursor + 1) % n
		}
	case keymap.SelectAccept:
		if d.cursor < n {
			return true, intent(OpenPendingIntent{Entry: d.entries[d.cursor]})
		}
	}
	return true, nil
}

func (d *Approvals) HandleKey(Env, tea.KeyPressMsg) (bool, tea.Cmd) { return false, nil }

// Sync reloads when the attached session's requests changed.
func (d *Approvals) Sync(env Env, ch state.Change) tea.Cmd {
	if ch.Approvals && d.loaded {
		return intent(ApprovalsRefreshIntent{})
	}
	return nil
}

func (d *Approvals) Height(env Env, w int) int { return len(d.View(env, w, 1<<20)) }

// entryText is "<title> · <subject>".
func entryText(e PendingEntry) string {
	switch {
	case e.Approval != nil:
		a := e.Approval
		title := a.Title
		if title == "" {
			title = describe(a, a.Input).title
		}
		subj := strings.TrimSpace(a.Summary)
		if subj == "" {
			subj = a.Resource
		}
		if subj == "" {
			subj = a.Tool
		}
		return title + " · " + subj
	case e.Interaction != nil:
		in := e.Interaction
		if in.Kind == state.KindPlan {
			return "Plan approval · Ready to code?"
		}
		qs := in.Questions()
		if len(qs) > 0 {
			return "Question · " + qs[0].Question
		}
		return "Question"
	}
	return ""
}

// View implements Dialog.
func (d *Approvals) View(env Env, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	body := []string{"  " + th.Render(theme.TextStrong, "Pending approvals"), ""}
	var rows []string
	switch {
	case !d.loaded:
		body = append(body, "  "+th.Render(theme.Subtle, "Loading…"))
	case d.err != "":
		body = append(body, "  "+th.Render(theme.Error, term.Truncate(term.Sanitize(d.err, term.Inline), max1(w-2))))
	case len(d.entries) == 0:
		body = append(body, "  "+th.Render(theme.Subtle, "Nothing is waiting for a decision."))
	}
	for i, e := range d.entries {
		where := e.SessionName
		if where == "" {
			where = e.SessionID
		}
		if e.Current {
			where = "this session"
		}
		if e.Agent != "" {
			where += " · " + e.Agent + " agent"
		}
		meta := term.Sanitize(where, term.Inline)
		if !e.CreatedAt.IsZero() && env.Now.After(e.CreatedAt) {
			meta += " · " + anim.FormatElapsed(env.Now.Sub(e.CreatedAt).Truncate(time.Second)) + " ago"
		}
		text := term.Sanitize(entryText(e), term.Inline)
		marker := "    "
		if i == d.cursor {
			marker = "  " + th.Render(theme.Suggestion, g.Prompt) + " "
		}
		avail := max1(w - 4)
		metaW := term.Width(meta) + 2
		if metaW+8 > avail {
			rows = append(rows, marker+term.Truncate(text, avail))
			rows = append(rows, "    "+th.Render(theme.Subtle, term.Truncate(meta, avail)))
			continue
		}
		rows = append(rows, marker+term.PadRight(term.Truncate(text, avail-metaW), avail-metaW)+"  "+th.Render(theme.Subtle, meta))
	}
	hint := "Enter to open · ↑/↓ to navigate · Esc to close"
	f := Frame{RuleTok: theme.Rule, Margin: 2, Hint: hint}
	if h > 0 {
		if room := h - f.Height(len(body)); len(rows) > room && room > 0 {
			start := min(max(d.cursor-room+1, 0), len(rows)-room)
			rows = rows[start : start+room]
		}
	}
	return f.Render(env, append(body, rows...), w, h)
}
