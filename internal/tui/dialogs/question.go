package dialogs

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// QuestionAnswerIntent answers an ask_user_question interaction
// (interaction.answer {answers}). Each value is an option label, a list
// of labels (multi-select) or {"other": text}.
type QuestionAnswerIntent struct {
	InteractionID string
	Answers       map[string]any
}

// Question pane keys: Tab / Shift+Tab move between questions (Left/Right
// too, from the tabs context).
const (
	ActionQuestionNext keymap.Action = "question:next"
	ActionQuestionPrev keymap.Action = "question:prev"
)

func init() {
	keymap.RegisterAction(keymap.ActionInfo{Name: ActionQuestionNext, Description: "Next question"})
	keymap.RegisterAction(keymap.ActionInfo{Name: ActionQuestionPrev, Description: "Previous question"})
	keymap.RegisterBinding(keymap.Binding{Context: keymap.Question, Keys: "tab", Action: ActionQuestionNext})
	keymap.RegisterBinding(keymap.Binding{Context: keymap.Question, Keys: "shift+tab", Action: ActionQuestionPrev})
}

// QuestionOptions configure the question pane.
type QuestionOptions struct {
	ClientID  string
	CanAnswer bool   // controller role (questions need controller)
	Role      string // shown when the role cannot answer
}

// QuestionPane is the AskUserQuestion pane (design §2.4.3, captures
// tui/95 and cc/27; PLAN-06, PLAN-07).
type QuestionPane struct {
	id     string
	iid    string
	o      QuestionOptions
	qs     []state.Question
	tab    int // question index; len(qs) is the review tab
	cursor []int
	picked []map[int]bool
	other  []string
	done   []bool
	subCur int // review tab cursor: 0 submit, 1 cancel
	sent   bool
	notice string
}

// QuestionID is the dialog id for a question interaction.
func QuestionID(interactionID string) string { return "question:" + interactionID }

// NewQuestion builds the pane for a pending question interaction.
func NewQuestion(in *state.Interaction, o QuestionOptions) *QuestionPane {
	qs := in.Questions()
	p := &QuestionPane{id: QuestionID(in.ID), iid: in.ID, o: o, qs: qs,
		cursor: make([]int, len(qs)), picked: make([]map[int]bool, len(qs)),
		other: make([]string, len(qs)), done: make([]bool, len(qs))}
	for i := range qs {
		p.picked[i] = map[int]bool{}
	}
	return p
}

// review reports whether the pane has a review/submit tab: several
// questions, or a multi-select one.
func (p *QuestionPane) review() bool {
	if len(p.qs) > 1 {
		return true
	}
	for _, q := range p.qs {
		if q.MultiSelect {
			return true
		}
	}
	return false
}

func (p *QuestionPane) onReview() bool { return p.tab >= len(p.qs) }

// Failed re-enables input after a failed answer.
func (p *QuestionPane) Failed() { p.sent = false }

func (p *QuestionPane) ID() string           { return p.id }
func (p *QuestionPane) Placement() Placement { return Pane }
func (p *QuestionPane) Modal() bool          { return true }
func (p *QuestionPane) Contexts() []keymap.Context {
	return []keymap.Context{keymap.Question, keymap.Tabs, keymap.Select}
}

func (p *QuestionPane) disabled(env Env) bool {
	return p.sent || !p.o.CanAnswer || env.Session == nil || env.Session.Conn().State != state.ConnConnected
}

// rows of question i: options, "Type something.", "Chat about this".
func (p *QuestionPane) otherRow(i int) int { return len(p.qs[i].Options) }
func (p *QuestionPane) chatRow(i int) int  { return len(p.qs[i].Options) + 1 }

func (p *QuestionPane) move(d int) {
	p.notice = ""
	if p.onReview() {
		p.subCur = (p.subCur + d + 2) % 2
		return
	}
	n := p.chatRow(p.tab) + 1
	p.cursor[p.tab] = (p.cursor[p.tab] + d + n) % n
}

func (p *QuestionPane) switchTab(d int) {
	n := len(p.qs)
	if p.review() {
		n++
	}
	if n < 2 {
		return
	}
	p.tab = (p.tab + d + n) % n
	p.notice = ""
}

// typing reports whether a key is text for the "Type something." field.
func (p *QuestionPane) typing(a keymap.Action, key string) bool {
	if p.onReview() || p.cursor[p.tab] != p.otherRow(p.tab) {
		return false
	}
	switch a {
	case keymap.SelectChoose:
		return true
	case keymap.SelectPrev, keymap.SelectNext:
		return key != "up" && key != "down"
	case keymap.TabsPrev, keymap.TabsNext:
		return false
	}
	return false
}

// HandleAction implements Dialog.
func (p *QuestionPane) HandleAction(env Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if a == keymap.SelectCancel {
		if !p.onReview() && p.cursor[p.tab] == p.otherRow(p.tab) && p.other[p.tab] != "" {
			p.other[p.tab] = ""
			return true, nil
		}
		if !p.o.CanAnswer {
			return true, Close(p.id, "")
		}
		if p.disabled(env) {
			return true, nil
		}
		p.sent = true
		return true, intent(InteractionCancelIntent{InteractionID: p.iid, Kind: state.KindQuestion, Reason: "user declined to answer"})
	}
	if p.disabled(env) {
		return true, nil
	}
	if p.typing(a, key) {
		return false, nil
	}
	switch a {
	case keymap.SelectPrev:
		p.move(-1)
	case keymap.SelectNext:
		p.move(1)
	case ActionQuestionNext, keymap.TabsNext:
		p.switchTab(1)
	case ActionQuestionPrev, keymap.TabsPrev:
		p.switchTab(-1)
	case keymap.SelectChoose:
		var n int
		if _, err := fmt.Sscanf(key, "%d", &n); err != nil || n < 1 {
			return true, nil
		}
		if p.onReview() {
			if n > 2 {
				return true, nil
			}
			p.subCur = n - 1
			return true, p.accept()
		}
		if n-1 > p.chatRow(p.tab) {
			return true, nil
		}
		p.cursor[p.tab] = n - 1
		if n-1 == p.otherRow(p.tab) {
			return true, nil // focus the text field
		}
		return true, p.accept()
	case keymap.SelectAccept:
		return true, p.accept()
	default:
		return false, nil
	}
	return true, nil
}

// accept applies Enter on the focused row.
func (p *QuestionPane) accept() tea.Cmd {
	p.notice = ""
	if p.onReview() {
		if p.subCur == 1 {
			p.sent = true
			return intent(InteractionCancelIntent{InteractionID: p.iid, Kind: state.KindQuestion, Reason: "user declined to answer"})
		}
		for i := range p.qs {
			if !p.done[i] {
				p.notice = "Answer every question before submitting"
				p.tab = i
				return nil
			}
		}
		return p.submit()
	}
	i, q, row := p.tab, p.qs[p.tab], p.cursor[p.tab]
	switch {
	case row == p.chatRow(i):
		p.sent = true
		return intent(InteractionCancelIntent{InteractionID: p.iid, Kind: state.KindQuestion, Reason: "user wants to chat about this instead"})
	case row == p.otherRow(i):
		if strings.TrimSpace(p.other[i]) == "" {
			p.notice = "Type an answer first"
			return nil
		}
		p.picked[i] = map[int]bool{}
		p.done[i] = true
	case q.MultiSelect:
		p.picked[i][row] = !p.picked[i][row]
		if p.picked[i][row] {
			p.other[i] = ""
		}
		p.done[i] = len(p.picked[i]) > 0 && anyTrue(p.picked[i])
		return nil
	default:
		p.picked[i] = map[int]bool{row: true}
		p.other[i] = ""
		p.done[i] = true
	}
	if !p.review() {
		return p.submit()
	}
	p.switchTab(1)
	return nil
}

func anyTrue(m map[int]bool) bool {
	for _, v := range m {
		if v {
			return true
		}
	}
	return false
}

// answer returns question i's answer value.
func (p *QuestionPane) answer(i int) any {
	if s := strings.TrimSpace(p.other[i]); s != "" && !anyTrue(p.picked[i]) {
		return map[string]string{"other": s}
	}
	q := p.qs[i]
	if q.MultiSelect {
		var labels []string
		for j, o := range q.Options {
			if p.picked[i][j] {
				labels = append(labels, o.Label)
			}
		}
		return labels
	}
	for j, o := range q.Options {
		if p.picked[i][j] {
			return o.Label
		}
	}
	return nil
}

func (p *QuestionPane) submit() tea.Cmd {
	ans := map[string]any{}
	for i, q := range p.qs {
		ans[q.Question] = p.answer(i)
	}
	p.sent = true
	return intent(QuestionAnswerIntent{InteractionID: p.iid, Answers: ans})
}

// HandleKey implements Dialog: Space toggles a multi-select option; text
// goes to the "Type something." field.
func (p *QuestionPane) HandleKey(env Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	if p.disabled(env) || p.onReview() {
		return false, nil
	}
	i := p.tab
	onOther := p.cursor[i] == p.otherRow(i)
	switch msg.String() {
	case "space":
		if onOther {
			p.other[i] += " "
			return true, nil
		}
		if p.qs[i].MultiSelect && p.cursor[i] < len(p.qs[i].Options) {
			return true, p.accept()
		}
		return true, nil
	case "backspace":
		if onOther {
			if r := []rune(p.other[i]); len(r) > 0 {
				p.other[i] = string(r[:len(r)-1])
			}
		}
		return true, nil
	}
	if onOther && msg.Text != "" {
		p.other[i] += term.Sanitize(msg.Text, term.Inline)
		p.notice = ""
		return true, nil
	}
	return false, nil
}

// Paste adds pasted text to the free-text field.
func (p *QuestionPane) Paste(text string) bool {
	if p.onReview() || p.cursor[p.tab] != p.otherRow(p.tab) {
		return false
	}
	p.other[p.tab] += term.Sanitize(text, term.Inline)
	return true
}

// Sync closes the pane once the question is answered or declined.
func (p *QuestionPane) Sync(env Env, ch state.Change) tea.Cmd {
	if env.Session == nil {
		return nil
	}
	in := state.InteractionByID(env.Session, p.iid)
	if in == nil {
		return Close(p.id, "")
	}
	if in.Pending() {
		return nil
	}
	return Close(p.id, interactionToast(in, p.o.ClientID, "Question"))
}

// Height implements Dialog.
func (p *QuestionPane) Height(env Env, w int) int { return len(p.View(env, w, 1<<20)) }

// chips renders the header: `☐ Header` per question (checked when
// answered) and `✔ Submit` for the review tab, the current one in reverse.
func (p *QuestionPane) chips(env Env, w int) string {
	th, g := env.Theme, env.Glyphs
	var parts []string
	for i, q := range p.qs {
		mark := g.Box
		if p.done[i] {
			mark = g.Check
		}
		label := strings.TrimSpace(term.Sanitize(q.Header, term.Inline))
		if label == "" {
			label = fmt.Sprintf("Question %d", i+1)
		}
		parts = append(parts, p.chip(th, mark+" "+label, i == p.tab && len(p.qs) > 1))
	}
	if p.review() {
		parts = append(parts, p.chip(th, g.Check+" Submit", p.onReview()))
	}
	row := " " + strings.Join(parts, " ")
	if p.review() {
		row = " " + g.Left + " " + strings.Join(parts, " ") + " " + g.Right
	}
	return term.Truncate(row, w)
}

func (p *QuestionPane) chip(th *theme.Theme, s string, current bool) string {
	if current {
		return th.RenderMerged(" "+s+" ", theme.SelectionBg, theme.TextStrong)
	}
	return th.Render(theme.Suggestion, s)
}

// View implements Dialog.
func (p *QuestionPane) View(env Env, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	out := []string{p.chips(env, w), ""}
	var opts []string
	if p.onReview() {
		out = append(out, th.Render(theme.TextStrong, "Review your answers"), "")
		for i, q := range p.qs {
			out = append(out, term.WrapIndent(term.Sanitize(q.Question, term.Prose), w, " "+g.Bullet+" ", "   ")...)
			out = append(out, term.WrapIndent(p.answerText(i), w, "   "+g.Right+" ", "     ")...)
		}
		out = append(out, "", "Ready to submit your answers?", "")
		for j, l := range []string{"Submit answers", "Cancel"} {
			opts = append(opts, p.row(env, j, fmt.Sprintf("%d. ", j+1), l, j == p.subCur, w)...)
		}
	} else {
		q := p.qs[p.tab]
		out = append(out, term.Wrap(term.Sanitize(q.Question, term.Prose), w)...)
		out = append(out, "")
		for j, o := range q.Options {
			label := term.Sanitize(o.Label, term.Inline)
			if q.MultiSelect {
				box := "[ ] "
				if p.picked[p.tab][j] {
					box = "[" + g.Check + "] "
				}
				label = box + label
			} else if p.picked[p.tab][j] {
				label += " " + g.Check
			}
			opts = append(opts, p.row(env, j, fmt.Sprintf("%d. ", j+1), label, p.cursor[p.tab] == j, w)...)
			if d := strings.TrimSpace(term.Sanitize(o.Description, term.Inline)); d != "" {
				for _, l := range term.WrapIndent(d, w, "     ", "     ") {
					opts = append(opts, th.Render(theme.Subtle, l))
				}
			}
		}
		other := p.other[p.tab]
		focusedOther := p.cursor[p.tab] == p.otherRow(p.tab)
		label := "Type something."
		if other != "" {
			label = other
		}
		if focusedOther && !p.disabled(env) {
			label += "▏"
		}
		opts = append(opts, p.row(env, p.otherRow(p.tab), fmt.Sprintf("%d. ", p.otherRow(p.tab)+1), label, focusedOther, w)...)
		opts = append(opts, th.Render(theme.Rule, strings.Repeat(g.Rule, w)))
		opts = append(opts, p.row(env, p.chatRow(p.tab), fmt.Sprintf("%d. ", p.chatRow(p.tab)+1), "Chat about this", p.cursor[p.tab] == p.chatRow(p.tab), w)...)
	}
	if p.notice != "" {
		opts = append(opts, th.Render(theme.Warning, term.Truncate(p.notice, w)))
	}
	hint := "Enter to select · ↑/↓ to navigate · Esc to cancel"
	if p.review() {
		hint = "Enter to select · Tab/Arrow keys to navigate · Esc to cancel"
	}
	if q := p.qs; !p.onReview() && len(q) > 0 && q[p.tab].MultiSelect {
		hint = "Space to toggle · " + hint
	}
	switch {
	case !p.o.CanAnswer:
		hint = "Waiting for a controller · you are attached as " + nonEmptyStr(p.o.Role, "observer")
	case env.Session != nil && env.Session.Conn().State != state.ConnConnected:
		hint = "Answers are disabled while disconnected from sxh-daemon"
	case p.sent:
		hint = "Sending answer…"
	}
	f := Frame{RuleTok: theme.Rule, Margin: 0, Hint: term.Truncate(hint, w)}
	// Keep the options: the question text is cut first.
	if h > 0 {
		if room := h - f.Height(0) - len(opts); len(out) > room {
			out = out[:max(room, 1)]
		}
	}
	return f.Render(env, append(out, opts...), w, h)
}

// row renders one option row: `❯ 1. label` focused, `  1. label` not.
func (p *QuestionPane) row(env Env, i int, num, label string, focused bool, w int) []string {
	th, g := env.Theme, env.Glyphs
	marker := "  "
	inert := !p.o.CanAnswer
	if focused && !inert {
		marker = th.Render(theme.Suggestion, g.Prompt) + " "
	}
	indent := strings.Repeat(" ", 2+term.Width(num))
	lines := term.Wrap(label, max1(w-term.Width(indent)))
	var out []string
	for li, l := range lines {
		switch {
		case inert:
			l = th.Render(theme.Subtle, l)
		case focused:
			l = th.Render(theme.Suggestion, l)
		}
		if li == 0 {
			out = append(out, marker+th.Render(theme.Subtle, num)+l)
		} else {
			out = append(out, indent+l)
		}
	}
	return out
}

func (p *QuestionPane) answerText(i int) string {
	switch v := p.answer(i).(type) {
	case nil:
		return "(not answered)"
	case string:
		return term.Sanitize(v, term.Inline)
	case []string:
		if len(v) == 0 {
			return "(not answered)"
		}
		return term.Sanitize(strings.Join(v, ", "), term.Inline)
	case map[string]string:
		return term.Sanitize(v["other"], term.Inline)
	}
	return ""
}
