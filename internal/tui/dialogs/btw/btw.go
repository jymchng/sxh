// Package btw is the /btw side-question overlay (CMD-26; capture cc/17):
// a panel above the composer with the question and the streamed answer
// from session.side_query. The answer is not part of the conversation.
// The composer stays usable: the panel takes the c, f and Esc keys only
// while the draft is empty and hands every other key back to the app.
package btw

import (
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// ID is the dialog id.
const ID = "btw"

// Key context and actions.
const (
	Context  keymap.Context = "btw"
	ActCopy  keymap.Action  = "btw:copy"
	ActFork  keymap.Action  = "btw:fork"
	ActClose keymap.Action  = "btw:close"
)

func init() {
	keymap.RegisterContext(Context, keymap.Global)
	keymap.RegisterAction(keymap.ActionInfo{Name: ActCopy, Description: "Copy the side answer"})
	keymap.RegisterAction(keymap.ActionInfo{Name: ActFork, Description: "Fork the session with the side question"})
	keymap.RegisterBinding(keymap.Binding{Context: Context, Keys: "c", Action: ActCopy})
	keymap.RegisterBinding(keymap.Binding{Context: Context, Keys: "f", Action: ActFork})
	keymap.RegisterBinding(keymap.Binding{Context: Context, Keys: "esc", Action: ActClose})
}

// Intents for the app.
type (
	// Copy asks the app to copy the answer.
	Copy struct{ Text string }
	// Fork asks the app to fork the session and ask the question there.
	Fork struct{ Question string }
	// Closed reports that the panel closed (cancel a running query).
	Closed struct{ QueryID string }
	// Forward hands a key back to the app (composer or app action).
	Forward struct{ Key tea.KeyPressMsg }
)

// Panel is the side-question overlay.
type Panel struct {
	QueryID  string
	Question string
	Answer   string
	Done     bool
	Err      string
	Model    string
	CanFork  bool
	// DraftEmpty is set by the app before each key: the panel takes its
	// keys only when the composer is empty.
	DraftEmpty bool
}

// New opens a panel for a question.
func New(queryID, question string, canFork bool) *Panel {
	return &Panel{QueryID: queryID, Question: question, CanFork: canFork, DraftEmpty: true}
}

func (p *Panel) ID() string                   { return ID }
func (p *Panel) Placement() dialogs.Placement { return dialogs.Panel }
func (p *Panel) Modal() bool                  { return p.DraftEmpty }
func (p *Panel) Contexts() []keymap.Context   { return []keymap.Context{Context} }

// Delta appends streamed answer text.
func (p *Panel) Delta(s string) {
	if !p.Done {
		p.Answer += s
	}
}

// Finish stores the final answer (or the error).
func (p *Panel) Finish(answer, model, errText string) {
	p.Done = true
	if answer != "" {
		p.Answer = answer
	}
	p.Model, p.Err = model, errText
}

func (p *Panel) close() tea.Cmd {
	q := p.QueryID
	if p.Done {
		q = ""
	}
	return tea.Batch(dialogs.Close(ID, ""), func() tea.Msg { return Closed{QueryID: q} })
}

func (p *Panel) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	switch a {
	case ActClose, keymap.AppEscape:
		return true, p.close()
	case ActCopy:
		if p.Done && p.Err == "" && p.Answer != "" {
			t := p.Answer
			return true, func() tea.Msg { return Copy{Text: t} }
		}
		return true, nil
	case ActFork:
		if p.CanFork {
			q := p.Question
			return true, tea.Batch(p.close(), func() tea.Msg { return Fork{Question: q} })
		}
		return true, nil
	}
	return false, nil
}

func (p *Panel) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	return true, func() tea.Msg { return Forward{Key: msg} }
}

func (p *Panel) Sync(env dialogs.Env, ch state.Change) tea.Cmd { return nil }

func (p *Panel) hint() string {
	var parts []string
	if p.Done && p.Err == "" {
		parts = append(parts, "c to copy")
	}
	if p.CanFork {
		parts = append(parts, "f to fork")
	}
	return strings.Join(append(parts, "Esc to close"), " · ")
}

func (p *Panel) Height(env dialogs.Env, w int) int {
	h, a := p.lines(env, w)
	return dialogs.Frame{Hint: p.hint()}.Height(len(h) + len(a))
}

// lines returns the question block and the answer block.
func (p *Panel) lines(env dialogs.Env, w int) (head, answer []string) {
	for _, l := range term.WrapIndent(term.Sanitize("/btw "+p.Question, term.Inline), w, "  ", "  ") {
		head = append(head, env.Theme.Render(theme.Subtle, l))
	}
	head = append(head, "")
	switch {
	case p.Err != "":
		for _, l := range term.WrapIndent(term.Sanitize(p.Err, term.Prose), w, "  ", "  ") {
			answer = append(answer, env.Theme.Render(theme.Error, l))
		}
	case p.Answer == "":
		answer = append(answer, "  "+env.Theme.Render(theme.Subtle, "Answering"+env.Glyphs.Ellipsis))
	default:
		for _, para := range strings.Split(strings.TrimRight(p.Answer, "\n"), "\n") {
			answer = append(answer, term.WrapIndent(term.Sanitize(para, term.Prose), w, "  ", "  ")...)
		}
		if !p.Done {
			answer = append(answer, "  "+env.Theme.Render(theme.Subtle, env.Glyphs.Ellipsis))
		}
	}
	return head, answer
}

func (p *Panel) View(env dialogs.Env, w, h int) []string {
	f := dialogs.Frame{RuleTok: theme.Rule, Margin: 2, Hint: p.hint()}
	head, answer := p.lines(env, w)
	room := max(h-f.Height(0), 1)
	// On a short screen the answer wins over the question.
	if len(head)+len(answer) > room && room < len(head)+3 {
		head = nil
	}
	room -= len(head)
	if room < 1 {
		room, head = max(h-f.Height(0), 1), nil
	}
	if len(answer) > room {
		switch {
		case p.Done && room == 1:
			answer = answer[:1]
		case p.Done:
			// Keep the start of a finished answer; c copies all of it.
			n := len(answer) - room + 1
			more := "  " + env.Theme.Render(theme.Subtle, "… +"+strconv.Itoa(n)+" lines")
			answer = append(answer[:room-1:room-1], more)
		default:
			answer = answer[len(answer)-room:]
		}
	}
	return f.Render(env, append(head, answer...), w, h)
}
