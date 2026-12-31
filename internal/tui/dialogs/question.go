package dialogs

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/layout"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// QuestionAnswerIntent answers an AskUserQuestion interaction
// (interaction.answer {answers, annotations}). Each answer is an option
// label, a list of labels (multi-select) or {"other": text}; an
// annotation is {"preview": …, "notes": …} (Claude Code's annotations).
type QuestionAnswerIntent struct {
	InteractionID string
	Answers       map[string]any
	Annotations   map[string]any
	// AFKTimeoutMs is set when the pane continued by itself after that
	// long without input (question_afk.go): Answers is then what was
	// selected so far.
	AFKTimeoutMs int64
	// Images are the images pasted into the "Type something else"
	// fields (question_images.go), in question order.
	Images []QuestionImage
	// Partial: a question was left unanswered (Claude Code 2.1.358,
	// live: the model is told only what was answered).
	Partial bool
}

// Question pane keys: Tab / Shift+Tab move between questions (Left/Right
// too, from the tabs context).
const (
	ActionQuestionNext keymap.Action = "question:next"
	ActionQuestionPrev keymap.Action = "question:prev"
	ActionQuestionEdit keymap.Action = "question:externalEditor"
)

func init() {
	keymap.RegisterAction(keymap.ActionInfo{Name: ActionQuestionNext, Description: "Next question"})
	keymap.RegisterAction(keymap.ActionInfo{Name: ActionQuestionPrev, Description: "Previous question"})
	keymap.RegisterBinding(keymap.Binding{Context: keymap.Question, Keys: "tab", Action: ActionQuestionNext})
	keymap.RegisterBinding(keymap.Binding{Context: keymap.Question, Keys: "shift+tab", Action: ActionQuestionPrev})
	keymap.RegisterAction(keymap.ActionInfo{Name: ActionQuestionEdit, Description: "Edit the typed answer in $EDITOR"})
	keymap.RegisterBinding(keymap.Binding{Context: keymap.Question, Keys: "ctrl+g", Action: ActionQuestionEdit})
}

// QuestionEditIntent asks the app to open the "Type something." answer
// in $VISUAL/$EDITOR (ctrl+g, as Claude Code's chat:externalEditor on
// that row); the app hands the saved text back with SetOther.
type QuestionEditIntent struct {
	InteractionID string
	Question      int
	Text          string
}

// QuestionOptions configure the question pane.
type QuestionOptions struct {
	ClientID  string
	CanAnswer bool   // controller role (questions need controller)
	Role      string // shown when the role cannot answer
	Editor    string // editor name for "ctrl+g to edit in <editor>" ("" hides it)
	// AFKTimeout is Claude Code's askUserQuestionTimeout: the idle time
	// after which the pane continues by itself with the answers selected
	// so far (0 = never, the default). AFKCountdown is how long before
	// that the countdown shows (0 = DefaultAFKCountdown). Opened is when
	// the pane opened: the idle time starts there. See question_afk.go.
	AFKTimeout, AFKCountdown time.Duration
	Opened                   time.Time
	// Images: the daemon takes images with the answer (feature
	// question_images); Ctrl+V then pastes into "Type something else".
	Images bool
}

// QuestionPane is the AskUserQuestion pane (design §2.4.3, captures
// tui/95 and cc/27; PLAN-06, PLAN-07).
type QuestionPane struct {
	// smallOff is the first option a low screen shows (optionLines).
	smallOff int
	caretState
	id     string
	iid    string
	o      QuestionOptions
	qs     []state.Question
	tab    int // question index; len(qs) is the review tab
	cursor []int
	picked []map[int]bool
	other  []string
	ocur   []int // caret (rune index) in other[i]
	// otherOn: the box of a multi-select question's typed answer is
	// ticked. back is the row Left returns to from Next/Submit.
	otherOn []bool
	back    []int
	done    []bool
	notes   []string // notes on question i (previews only: "n" to add)
	ncur    []int    // caret in notes[i]
	noting  bool     // the notes field of the current question has focus
	subCur  int      // review tab cursor: 0 submit, 1 cancel
	sent    bool
	notice  string
	// title and ext: Claude Code's extended questions (TOOL-78): a
	// heading, text and number questions, and questions left unanswered
	// (skipped) on submit.
	title string
	ext   bool
	// htmlPreviews: the payload's preview_format is "html".
	htmlPreviews bool
	// idleFrom is when the user last did something (the idle timer of
	// question_afk.go counts from it); afkFired: the timer ran out and
	// the pane answered by itself.
	idleFrom time.Time
	afkFired bool
	// imgs are the images pasted per question; imgSel: the focused
	// field's chips have the keys, imgIdx the selected one
	// (question_images.go).
	imgs   [][]QuestionImage
	imgSel bool
	imgIdx int
}

// QuestionID is the dialog id for a question interaction.
func QuestionID(interactionID string) string { return "question:" + interactionID }

// NewQuestion builds the pane for a pending question interaction.
func NewQuestion(in *state.Interaction, o QuestionOptions) *QuestionPane {
	qs := in.Questions()
	p := &QuestionPane{id: QuestionID(in.ID), iid: in.ID, o: o, qs: qs,
		cursor: make([]int, len(qs)), picked: make([]map[int]bool, len(qs)),
		other: make([]string, len(qs)), ocur: make([]int, len(qs)), done: make([]bool, len(qs)),
		otherOn: make([]bool, len(qs)), back: make([]int, len(qs)),
		notes: make([]string, len(qs)), ncur: make([]int, len(qs))}
	p.title, p.idleFrom = in.QuestionTitle(), o.Opened
	p.htmlPreviews = in.QuestionPreviewFormat() == "html"
	p.ext = p.title != ""
	for i, q := range qs {
		p.picked[i] = map[int]bool{}
		if q.Kind != "" {
			p.ext = true
		}
		if q.Kind == "number" && q.DefaultValue != nil {
			p.other[i] = fmtFloat(*q.DefaultValue)
			p.ocur[i] = len([]rune(p.other[i]))
		}
	}
	return p
}

func fmtFloat(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// typed reports whether question i takes a typed answer (kind text or
// number): its only rows are the field and "Chat about this".
func (p *QuestionPane) typed(i int) bool {
	k := p.qs[i].Kind
	return k == "text" || k == "number"
}

// numberError checks the typed answer of a number question ("" = ok).
func (p *QuestionPane) numberError(i int) string {
	q := p.qs[i]
	if q.Kind != "number" {
		return ""
	}
	t := strings.TrimSpace(p.other[i])
	n, err := strconv.ParseFloat(t, 64)
	if err != nil || !numberRE.MatchString(t) || (q.Min != nil && n < *q.Min) || (q.Max != nil && n > *q.Max) {
		return "Enter a number " + p.rangeText(i)
	}
	return ""
}

var numberRE = regexp.MustCompile(`^-?\d+(\.\d+)?$`)

// rangeText is "from 1 to 10 slides" for a number question.
func (p *QuestionPane) rangeText(i int) string {
	q := p.qs[i]
	if q.Min == nil || q.Max == nil {
		return ""
	}
	r := "from " + fmtFloat(*q.Min) + " to " + fmtFloat(*q.Max)
	if q.Unit != "" {
		r += " " + q.Unit
	}
	return r
}

// review reports whether the pane has a review/submit tab: several
// questions, or a multi-select one.
func (p *QuestionPane) review() bool {
	// Claude Code 2.1.339: a single question has no Submit tab, also a
	// multi-select one (its last row is Submit).
	return len(p.qs) > 1 || p.ext
}

func (p *QuestionPane) onReview() bool { return p.tab >= len(p.qs) }

// previews reports whether question i shows previews: a single-select
// question with at least one option preview (Claude Code supports them
// only there).
func (p *QuestionPane) previews(i int) bool {
	if i < 0 || i >= len(p.qs) || p.qs[i].MultiSelect {
		return false
	}
	for _, o := range p.qs[i].Options {
		if o.Preview != "" {
			return true
		}
	}
	return false
}

// previewMode reports whether the current tab is a question with
// previews.
func (p *QuestionPane) previewMode() bool { return !p.onReview() && p.previews(p.tab) }

// Failed re-enables input after a failed answer.
func (p *QuestionPane) Failed() { p.sent = false }

func (p *QuestionPane) ID() string           { return p.id }
func (p *QuestionPane) Placement() Placement { return Pane }
func (p *QuestionPane) Modal() bool          { return true }
func (p *QuestionPane) Contexts() []keymap.Context {
	if p.imagesSelected() {
		return []keymap.Context{keymap.Attachments, keymap.Question, keymap.Tabs, keymap.Select}
	}
	return []keymap.Context{keymap.Question, keymap.Tabs, keymap.Select}
}

func (p *QuestionPane) disabled(env Env) bool {
	return p.sent || !p.o.CanAnswer || env.Session == nil || env.Session.Conn().State != state.ConnConnected
}

// rows of question i, as Claude Code 2.1.339: the options, "Type
// something else" and, for a multi-select question, the row that
// confirms the choice (Next, or Submit when there is one question).
func (p *QuestionPane) otherRow(i int) int { return len(p.qs[i].Options) }

// lastRow is the last row of question i.
func (p *QuestionPane) lastRow(i int) int {
	if p.qs[i].MultiSelect {
		return len(p.qs[i].Options) + 1
	}
	return len(p.qs[i].Options)
}

// onConfirm reports whether a multi-select question's Next/Submit row
// has the focus.
func (p *QuestionPane) onConfirm() bool {
	return !p.onReview() && p.qs[p.tab].MultiSelect && p.cursor[p.tab] == p.lastRow(p.tab)
}

// move is ↑ and ↓ (Claude Code 2.1.358, live): ↓ stops at the last row,
// ↑ goes from the first one to "Type something else"; the review page
// goes round.
func (p *QuestionPane) move(d int) {
	p.notice = ""
	p.noting = false
	if p.onReview() {
		p.subCur = (p.subCur + d + 2) % 2
		return
	}
	i := p.tab
	switch c := p.cursor[i] + d; {
	case c < 0:
		p.cursor[i] = p.otherRow(i)
	case c > p.lastRow(i):
	default:
		p.focusRow(c)
	}
}

// focusRow moves to row r of the current question; the row left for
// Next/Submit is kept for the way back.
func (p *QuestionPane) focusRow(r int) {
	i := p.tab
	if p.qs[i].MultiSelect && r == p.lastRow(i) && p.cursor[i] != r {
		p.back[i] = p.cursor[i]
	}
	p.cursor[i] = r
}

// switchTab moves to the next or previous question or the review page,
// not past either end. A question is entered at its chosen option, or
// the first (Claude Code 2.1.358, live).
func (p *QuestionPane) switchTab(d int) {
	n := len(p.qs)
	if p.review() {
		n++
	}
	t := p.tab + d
	if p.onReview() && d < 0 {
		t = len(p.qs) - 1
	}
	if t < 0 || t >= n {
		return
	}
	p.tab = t
	p.notice = ""
	p.noting = false
	if t == len(p.qs) {
		p.subCur = 0
		return
	}
	p.cursor[t] = 0
	if !p.qs[t].MultiSelect {
		for r := range p.qs[t].Options {
			if p.picked[t][r] {
				p.cursor[t] = r
			}
		}
	}
}

// tabKey is Tab and → (d 1), Shift+Tab and ← (d -1) as Claude Code
// 2.1.358 takes them (live, gen-oddscreen.py scrask3 and scrask6). In a
// set they change the question from an option row; on "Type something
// else" they do nothing, or go to Next in a multi-select question; from
// Next they go back. One multi-select question alone has Tab and → for
// Submit, and Shift+Tab for the row above.
func (p *QuestionPane) tabKey(d int, arrow bool) {
	if p.onReview() || p.previewMode() || p.typed(p.tab) {
		p.switchTab(d)
		return
	}
	i := p.tab
	alone := !p.review()
	switch {
	case p.onConfirm():
		if d < 0 {
			p.cursor[i] = p.back[i]
		}
	case p.onOther() && !p.qs[i].MultiSelect:
	case p.onOther() || alone && p.qs[i].MultiSelect:
		if d > 0 {
			p.focusRow(p.lastRow(i))
		} else if !arrow {
			p.move(-1)
		}
	default:
		p.switchTab(d)
	}
}

// onOther reports whether the "Type something." row has the focus.
func (p *QuestionPane) onOther() bool {
	return !p.onReview() && p.cursor[p.tab] == p.otherRow(p.tab)
}

// typing reports whether a key is text or caret movement for the
// focused "Type something." field (Claude Code: the row is a text input,
// so digits, j/k and ←/→ edit it; ↑/↓, Tab, Enter and Esc still act).
func (p *QuestionPane) typing(a keymap.Action, key string) bool {
	if !p.onOther() && !p.noting {
		// A letter on an option row starts the typed answer (Claude Code
		// 2.1.358, live: j and k too).
		return p.typesOnOption() && (a == keymap.SelectPrev || a == keymap.SelectNext) && len([]rune(key)) == 1
	}
	switch a {
	case keymap.SelectChoose:
		return true
	case keymap.SelectPrev, keymap.SelectNext:
		return len([]rune(key)) == 1 // j, k (ctrl+p/ctrl+n still move)
	case keymap.TabsPrev, keymap.TabsNext:
		return true // ←/→ move the caret
	}
	return false
}

// typesOnOption reports whether text typed now goes to "Type something
// else" although an option has the focus.
func (p *QuestionPane) typesOnOption() bool {
	return !p.onReview() && !p.previewMode() && p.cursor[p.tab] < len(p.qs[p.tab].Options)
}

// cancel declines the question set (Esc).
func (p *QuestionPane) cancel(env Env) tea.Cmd {
	if !p.o.CanAnswer {
		return Close(p.id, "")
	}
	if p.disabled(env) {
		return nil
	}
	p.sent = true
	return intent(InteractionCancelIntent{InteractionID: p.iid, Kind: state.KindQuestion, Reason: "user declined to answer"})
}

// HandleAction implements Dialog.
func (p *QuestionPane) HandleAction(env Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if p.noting && (a == keymap.SelectCancel || a == keymap.SelectAccept) {
		// Claude Code's notes input: Enter or Esc leaves it, keeping the
		// text.
		p.noting = false
		return true, nil
	}
	if a == keymap.SelectCancel {
		// Claude Code: Esc declines at once, even with text typed.
		return true, p.cancel(env)
	}
	if p.disabled(env) {
		return true, nil
	}
	if handled, cmd := p.imageAction(a, key); handled {
		return true, cmd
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
		p.tabKey(1, a == keymap.TabsNext)
	case ActionQuestionPrev, keymap.TabsPrev:
		p.tabKey(-1, a == keymap.TabsPrev)
	case ActionQuestionEdit:
		if !p.onOther() || p.o.Editor == "" {
			return true, nil
		}
		return true, intent(QuestionEditIntent{InteractionID: p.iid, Question: p.tab, Text: p.other[p.tab]})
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
			return true, p.accept(env)
		}
		if n-1 > p.otherRow(p.tab) {
			return true, nil // the Next/Submit row has no number
		}
		if p.qs[p.tab].MultiSelect {
			// The number ticks the box, the focus stays (2.1.358, live).
			p.toggle(p.tab, n-1)
			return true, nil
		}
		p.cursor[p.tab] = n - 1
		if n-1 == p.otherRow(p.tab) && strings.TrimSpace(p.other[p.tab]) == "" {
			// Claude Code: the number of an empty "Type something." row
			// focuses it; with text typed it answers with that text.
			p.ocur[p.tab] = len([]rune(p.other[p.tab]))
			return true, nil
		}
		return true, p.accept(env)
	case keymap.SelectAccept:
		return true, p.accept(env)
	default:
		return false, nil
	}
	return true, nil
}

// accept applies Enter on the focused row.
func (p *QuestionPane) accept(env Env) tea.Cmd {
	p.notice = ""
	if p.onReview() {
		if p.subCur == 1 {
			p.sent = true
			return intent(InteractionCancelIntent{InteractionID: p.iid, Kind: state.KindQuestion, Reason: "user declined to answer"})
		}
		// Claude Code 2.1.339 submits what was answered: a question
		// left open reads "Not answered" and is skipped.
		return p.submit()
	}
	i, q, row := p.tab, p.qs[p.tab], p.cursor[p.tab]
	switch {
	case q.MultiSelect && row == p.lastRow(i):
		// Next / Submit: the boxes ticked so far are the answer. With
		// none, a question alone goes to the review page (2.1.358, live).
		if !p.review() {
			if !p.done[i] {
				p.tab, p.subCur = len(p.qs), 0
				return nil
			}
			return p.submit()
		}
		p.switchTab(1)
		return nil
	case row == p.otherRow(i) && q.MultiSelect:
		p.focusRow(p.lastRow(i))
		return nil
	case row == p.otherRow(i):
		if strings.TrimSpace(p.other[i]) == "" {
			if p.ext {
				p.done[i] = false
				p.switchTab(1) // leave it unanswered
			}
			return nil
		}
		if msg := p.numberError(i); msg != "" {
			p.notice = msg
			return nil
		}
		p.picked[i] = map[int]bool{}
		p.done[i] = true
	case q.MultiSelect:
		p.toggle(i, row)
		return nil
	default:
		// Text typed before stays, as a note on the option (2.1.358,
		// live: "Note: …" on the review page).
		p.picked[i] = map[int]bool{row: true}
		p.done[i] = true
	}
	if !p.review() {
		return p.submit()
	}
	p.switchTab(1)
	return nil
}

// toggle ticks or unticks box r of a multi-select question.
func (p *QuestionPane) toggle(i, r int) {
	if r == p.otherRow(i) {
		p.otherOn[i] = !p.otherOn[i]
	} else {
		p.picked[i][r] = !p.picked[i][r]
	}
	p.multiDone(i)
}

func (p *QuestionPane) multiDone(i int) {
	p.done[i] = anyTrue(p.picked[i]) || p.typedAnswer(i) != ""
}

// typedAnswer is the typed text that is (part of) question i's answer.
func (p *QuestionPane) typedAnswer(i int) string {
	if p.qs[i].MultiSelect && !p.otherOn[i] || !p.qs[i].MultiSelect && anyTrue(p.picked[i]) {
		return ""
	}
	return strings.TrimSpace(p.other[i])
}

// edited follows a change of question i's typed text: it ticks the box
// of a multi-select question, an emptied one unticks it.
func (p *QuestionPane) edited() {
	if i := p.tab; !p.noting && p.qs[i].MultiSelect {
		p.otherOn[i] = p.other[i] != ""
		p.multiDone(i)
	}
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
	var labels []string
	for j, o := range p.qs[i].Options {
		if p.picked[i][j] {
			labels = append(labels, o.Label)
		}
	}
	typed := p.typedAnswer(i)
	switch {
	case typed != "" && len(labels) > 0:
		return map[string]any{"labels": labels, "other": typed}
	case typed != "":
		return map[string]string{"other": typed}
	case p.qs[i].MultiSelect:
		return labels
	case len(labels) > 0:
		return labels[0]
	}
	return nil
}

func (p *QuestionPane) submit() tea.Cmd {
	ans := map[string]any{}
	var notes map[string]any
	partial := false
	for i, q := range p.qs {
		if !p.done[i] {
			if !p.ext {
				partial = true
				continue
			}
			// An extended question left unanswered is skipped.
			if notes == nil {
				notes = map[string]any{}
			}
			notes[q.Question] = map[string]string{"unanswered": "skipped"}
			continue
		}
		ans[q.Question] = p.answer(i)
		if a := p.annotation(i); a != nil {
			if notes == nil {
				notes = map[string]any{}
			}
			notes[q.Question] = a
		}
	}
	p.sent, p.noting = true, false
	return intent(QuestionAnswerIntent{InteractionID: p.iid, Answers: ans, Annotations: notes, Images: p.allImages(), Partial: partial})
}

// note is the note on question i's answer: the notes field of a question
// with previews, else the text typed before an option was chosen.
func (p *QuestionPane) note(i int) string {
	if n := strings.TrimSpace(p.notes[i]); n != "" {
		return n
	}
	if !p.qs[i].MultiSelect && anyTrue(p.picked[i]) {
		return strings.TrimSpace(p.other[i])
	}
	return ""
}

// annotation is Claude Code's annotation of question i: the preview of
// the chosen option and the user's notes (nil when there is neither).
func (p *QuestionPane) annotation(i int) map[string]string {
	a := map[string]string{}
	if p.previews(i) {
		for j, o := range p.qs[i].Options {
			if p.picked[i][j] && o.Preview != "" {
				a["preview"] = o.Preview
			}
		}
	}
	if n := p.note(i); n != "" {
		a["notes"] = n
	}
	if len(a) == 0 {
		return nil
	}
	return a
}

// HandleKey implements Dialog: Space toggles a multi-select option; on
// the "Type something." row keys edit the text at the caret.
func (p *QuestionPane) HandleKey(env Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	if p.disabled(env) || p.onReview() {
		return false, nil
	}
	i := p.tab
	if p.onOther() && !p.noting && p.imageKey(msg) {
		return true, nil
	}
	if p.noting || p.onOther() {
		return p.editKey(msg), nil
	}
	if msg.String() == "n" && p.previewMode() && p.cursor[i] < len(p.qs[i].Options) {
		// Claude Code: "n" opens the notes field under the preview.
		p.noting, p.notice = true, ""
		p.ncur[i] = len([]rune(p.notes[i]))
		return true, nil
	}
	if msg.String() == "space" && p.qs[i].MultiSelect && p.cursor[i] < len(p.qs[i].Options) {
		return true, p.accept(env)
	}
	if msg.Text != "" && msg.String() != "space" && p.typesOnOption() {
		p.cursor[i] = p.otherRow(i)
		p.ocur[i] = len([]rune(p.other[i]))
		return p.editKey(msg), nil
	}
	return msg.String() == "space", nil
}

// editKey applies one key to the focused "Type something." field: text
// is inserted at the caret; ←/→, Home/End (Ctrl+A/E), Alt+←/→ move it;
// Backspace, Delete, Ctrl+W (Alt+Backspace), Ctrl+U and Ctrl+K delete.
func (p *QuestionPane) editKey(msg tea.KeyPressMsg) bool {
	text, cur := p.field()
	rs := []rune(*text)
	c := max(0, min(*cur, len(rs)))
	set := func(r []rune, at int) {
		*text, *cur = string(r), at
		p.notice = ""
		p.edited()
	}
	switch msg.String() {
	case "left", "ctrl+b":
		*cur = max(c-1, 0)
	case "right", "ctrl+f":
		*cur = min(c+1, len(rs))
	case "home", "ctrl+a":
		*cur = 0
	case "end", "ctrl+e":
		*cur = len(rs)
	case "alt+left", "alt+b", "ctrl+left":
		*cur = wordLeft(rs, c)
	case "alt+right", "alt+f", "ctrl+right":
		*cur = wordRight(rs, c)
	case "backspace", "ctrl+h":
		if c > 0 {
			set(append(rs[:c-1:c-1], rs[c:]...), c-1)
		}
	case "delete", "ctrl+d":
		if c < len(rs) {
			set(append(rs[:c:c], rs[c+1:]...), c)
		}
	case "ctrl+w", "alt+backspace":
		w := wordLeft(rs, c)
		set(append(rs[:w:w], rs[c:]...), w)
	case "ctrl+u":
		set(rs[c:], 0)
	case "ctrl+k":
		set(rs[:c], c)
	case "space":
		p.insert(" ")
	default:
		if msg.Text == "" {
			return false
		}
		p.insert(msg.Text)
	}
	return true
}

// field is the text being edited and its caret: the notes of the
// current question while they have focus, else its "Type something."
// text.
func (p *QuestionPane) field() (*string, *int) {
	if p.noting {
		return &p.notes[p.tab], &p.ncur[p.tab]
	}
	return &p.other[p.tab], &p.ocur[p.tab]
}

// insert puts text at the caret of the field being edited.
func (p *QuestionPane) insert(text string) {
	field, cur := p.field()
	var add []rune
	if p.noting {
		add = []rune(term.Sanitize(text, term.Inline))
	} else {
		// Pasted lines stay lines (Claude Code 2.1.349: each on its own
		// row under the label, and the answer keeps them).
		text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
		lines := strings.Split(text, "\n")
		for k, l := range lines {
			lines[k] = term.Sanitize(l, term.Inline)
		}
		add = []rune(strings.Join(lines, "\n"))
	}
	rs := []rune(*field)
	limit := maxNotesRunes
	if !p.noting {
		limit = 1 << 30
	}
	if room := limit - len(rs); len(add) > room {
		add = add[:max(room, 0)]
	}
	c := max(0, min(*cur, len(rs)))
	out := append(append(append([]rune{}, rs[:c]...), add...), rs[c:]...)
	*field, *cur = string(out), c+len(add)
	p.notice = ""
	p.edited()
}

// maxNotesRunes bounds the notes on a question (the daemon takes 8192
// bytes; a rune is at most 4).
const maxNotesRunes = 2048

func wordLeft(rs []rune, c int) int {
	for c > 0 && rs[c-1] == ' ' {
		c--
	}
	for c > 0 && rs[c-1] != ' ' {
		c--
	}
	return c
}

func wordRight(rs []rune, c int) int {
	for c < len(rs) && rs[c] == ' ' {
		c++
	}
	for c < len(rs) && rs[c] != ' ' {
		c++
	}
	return c
}

// SetOther replaces question q's "Type something." text (the external
// editor's result) and focuses that row with the caret at the end.
func (p *QuestionPane) SetOther(q int, text string) {
	if q < 0 || q >= len(p.qs) || p.sent {
		return
	}
	text = strings.TrimRight(term.Sanitize(strings.ReplaceAll(text, "\n", " "), term.Inline), " ")
	p.tab, p.cursor[q] = q, p.otherRow(q)
	p.other[q], p.ocur[q] = text, len([]rune(text))
	p.edited()
}

// Paste adds pasted text to the free-text field. As in Claude Code (the
// row takes paste from the other rows), a paste on an option row moves
// the focus to "Type something." first.
func (p *QuestionPane) Paste(text string) bool {
	if p.onReview() || p.sent {
		return false
	}
	if !p.onOther() && !p.noting {
		p.cursor[p.tab] = p.otherRow(p.tab)
		p.ocur[p.tab] = len([]rune(p.other[p.tab]))
	}
	p.insert(text)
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
func (p *QuestionPane) Height(env Env, w int) int {
	return len(p.View(env, w, 1<<20))
}

// KeepRows: a question that does not fit may take every row of the
// screen (Claude Code 2.1.346, live: 80x10 and 80x8).
func (p *QuestionPane) KeepRows() int { return 0 }

// optionView is how a question's options show on a screen of rows rows.
type optionView int

const (
	optionsAll    optionView = iota // every option
	optionsFew                      // a few, "↓" on the last, "+N more options" below
	optionsWindow                   // whole options between "↑ N more" and "↓ N more"
)

// optionsFor picks the view of n options whose heights are given and how
// many show, as Claude Code 2.1.358 does (measured live on screens of 8
// to 60 rows, gen-oddscreen.py scrask3 and scrask5):
//
//   - at most (rows-8)/2 options show, or rows-8 of a multi-select
//     question without descriptions, whether or not more would fit;
//   - when those need more than rows-3 rows, a window of (rows-10)/tallest
//     options is drawn instead;
//   - when even one option and its two counts need more, one option shows.
func optionsFor(heights []int, multi, described bool, rows int) (optionView, int) {
	n := len(heights)
	few := (rows - 8) / 2
	if multi && !described {
		few = rows - 8
	}
	few = min(max(few, 1), n)
	byHeight := append([]int(nil), heights...)
	sort.Sort(sort.Reverse(sort.IntSlice(byHeight)))
	need, tallest := 0, byHeight[0]
	for _, x := range byHeight[:few] {
		need += x
	}
	if multi {
		need++ // Next / Submit
	}
	switch {
	case need <= rows-3 && few == n:
		return optionsAll, n
	case need <= rows-3:
		return optionsFew, few
	case tallest+2 <= rows-3:
		return optionsWindow, min(max((rows-10)/tallest, 1), n)
	}
	return optionsFew, 1
}

// optionLines draws the options' rows: blocks are the rows of each
// option, confirm those of Next/Submit. more is the "+N more options"
// that goes under them.
func (p *QuestionPane) optionLines(env Env, blocks [][]string, confirm []string, described bool) (lines []string, more string) {
	th, g := env.Theme, env.Glyphs
	n := len(blocks)
	heights := make([]int, n)
	tallest := 0
	for i, b := range blocks {
		heights[i] = len(b)
		tallest = max(tallest, len(b))
	}
	rows := env.Rows
	if rows <= 0 {
		rows = 1 << 20
	}
	view, k := optionsFor(heights, len(confirm) > 0, described, rows)
	cur := min(p.cursor[p.tab], n-1)
	// ↓ moves the window as far as it must, ↑ keeps one option above
	// the focus in sight.
	off := min(max(p.smallOff, 0), n-k)
	switch {
	case k == 1:
		off = cur
	case cur >= off+k:
		off = cur - k + 1
	case cur <= off:
		off = max(cur-1, 0)
	}
	p.smallOff = off
	switch view {
	case optionsWindow:
		if off > 0 {
			lines = append(lines, "  "+th.Render(theme.Subtle, fmt.Sprintf("%s %d more", g.Up, off)))
		}
		for _, b := range blocks[off : off+k] {
			lines = append(lines, b...)
		}
		if off+k < n {
			lines = append(lines, "  "+th.Render(theme.Subtle, fmt.Sprintf("%s %d more", g.Down, n-off-k)))
		}
		for len(lines) < k*tallest+2 {
			lines = append(lines, "")
		}
	default:
		for i := off; i < off+k; i++ {
			b := blocks[i]
			mark := ""
			switch {
			case i == p.cursor[p.tab]:
			case i == off && off > 0:
				mark = g.Up
			case i == off+k-1 && i < n-1:
				mark = g.Down
			}
			if rest, ok := strings.CutPrefix(b[0], "  "); ok && mark != "" {
				b = append([]string{th.Render(theme.Subtle, mark) + " " + rest}, b[1:]...)
			}
			lines = append(lines, b...)
		}
		switch hidden := n - k; {
		case hidden == 1:
			more = "+1 more option"
		case hidden > 1:
			more = fmt.Sprintf("+%d more options", hidden)
		}
	}
	return append(lines, confirm...), more
}

// render puts the pane's rows in h rows: a pane that is taller loses its
// top rows, which are counted (` ↑ N more lines`) in the row above the
// keys, before the options left out (Claude Code 2.1.346 and 2.1.358,
// live: captures cc-2.1.346/ask-small and cc-2.1.358/question-dialog).
func (p *QuestionPane) render(env Env, f Frame, body []string, more string, full, h int) []string {
	th := env.Theme
	pad := strings.Repeat(" ", questionMargin)
	lines := []string{f.rule(env, full)}
	for _, l := range body {
		if l != "" {
			l = pad + l
		}
		lines = append(lines, l)
	}
	hint := f.hintRows(env, full)
	note := ""
	if more != "" {
		note = pad + th.Render(theme.Subtle, more)
	}
	if cut := min(len(lines)+1+len(hint)-h, len(lines)); h > 0 && cut > 0 {
		lines = lines[cut:]
		text := fmt.Sprintf("%s %d more lines", env.Glyphs.Up, cut)
		if cut == 1 {
			text = env.Glyphs.Up + " 1 more line"
		}
		if more != "" {
			text += " " + env.Glyphs.Sep + " " + more
		}
		note = " " + th.Render(theme.Warning, text)
	}
	lines = append(append(lines, note), hint...)
	if h > 0 && len(lines) > h {
		lines = lines[len(lines)-h:]
	}
	return layout.Fit(lines, full, -1)
}

// fitHint drops the keys that move from the front of a key row wider
// than room (Claude Code 2.1.358, live at 60 and 44 columns: first
// "↑/↓ to navigate", then "←/→ to switch"). What is left wraps.
func fitHint(hint string, room int) string {
	for _, part := range []string{"↑/↓ to navigate · ", "←/→ to switch · "} {
		if term.Width(hint) > room {
			hint = strings.TrimPrefix(hint, part)
		}
	}
	return hint
}

// questionRows is the question's text in w cells. One of several rows,
// wrapped or with line breaks of its own, stands behind a dim bar
// (Claude Code 2.1.358, live).
func (p *QuestionPane) questionRows(env Env, text string, w int) []string {
	text = term.Sanitize(text, term.Prose)
	if rows := term.Wrap(text, w); len(rows) == 1 {
		return rows
	}
	return barRows(env, text, w)
}

// barRows wraps text in w cells behind a dim `│`.
func barRows(env Env, text string, w int) []string {
	bar := env.Theme.Render(theme.Subtle, env.Glyphs.BoxV) + " "
	rows := term.Wrap(text, max1(w-2))
	for i, l := range rows {
		rows[i] = bar + l
	}
	return rows
}

// header renders the dialog's first row as Claude Code 2.1.339 does:
// `Ask · Header` for one question, and tabs when there are several,
// `Ask  Colour ✔   Size   Submit`: the title bold, the current tab bold
// on reverse video, ` ✔` after an answered question's header.
func (p *QuestionPane) header(env Env, w int) string {
	th, g := env.Theme, env.Glyphs
	bold := theme.Spec{Bold: true}
	label := func(i int) string {
		l := strings.TrimSpace(term.Sanitize(p.qs[i].Header, term.Inline))
		if l == "" {
			l = fmt.Sprintf("Question %d", i+1)
		}
		return l
	}
	if !p.review() {
		return term.Truncate(bold.Render("Ask")+th.Render(theme.Subtle, " "+g.Sep+" ")+label(0), w)
	}
	var b strings.Builder
	b.WriteString(bold.Render("Ask") + " ")
	tab := func(l string, current bool) {
		if current {
			b.WriteString(theme.Spec{Bold: true, Reverse: true}.Render(" " + l + " "))
		} else {
			b.WriteString(" " + l + " ")
		}
		b.WriteString(" ")
	}
	for i := range p.qs {
		l := label(i)
		if p.done[i] {
			l += " " + g.Check
		}
		tab(l, i == p.tab)
	}
	tab("Submit", p.onReview())
	return term.Truncate(strings.TrimRight(b.String(), " "), w)
}

// questionMargin is the dialog's left margin (Claude Code 2.1.339).
const questionMargin = 2

// View implements Dialog. The review page takes the rows of the question
// before it, the last ones blank, so that the pane does not jump (Claude
// Code 2.1.358, live).
func (p *QuestionPane) View(env Env, full, h int) []string {
	lines := p.view(env, full, h)
	if p.onReview() && len(p.qs) > 0 {
		sub := p.smallOff
		p.tab--
		n := len(p.view(env, full, h))
		p.tab, p.smallOff = len(p.qs), sub
		for len(lines) < n {
			lines = append(lines, "")
		}
	}
	return lines
}

func (p *QuestionPane) view(env Env, full, h int) []string {
	th, g := env.Theme, env.Glyphs
	w := max1(full - questionMargin)
	// The idle countdown has its own row under the hint.
	afk, timed := p.afkRow(env, full)
	if timed && h > 1 {
		h--
	}
	out := []string{p.header(env, w), ""}
	if t := strings.TrimSpace(term.Sanitize(p.title, term.Inline)); t != "" {
		out = append([]string{th.Render(theme.TextStrong, term.Truncate(t, w))}, out...)
	}
	var opts []string
	// The rows of a plain question, for the small-window form: where
	// each option's lines start in opts.
	var starts []int
	described := false
	windowed := false
	if p.onReview() {
		// `Header:  answer` rows, the labels padded to one column.
		labels := make([]string, len(p.qs))
		lw := 0
		for i, q := range p.qs {
			labels[i] = strings.TrimSpace(term.Sanitize(q.Header, term.Inline))
			if labels[i] == "" {
				labels[i] = fmt.Sprintf("Question %d", i+1)
			}
			labels[i] += ":"
			lw = max(lw, term.Width(labels[i]))
		}
		lw = min(lw, max1(w/2))
		for i := range p.qs {
			l := term.Truncate(labels[i], lw)
			lead := theme.Spec{Bold: true}.Render(l) + strings.Repeat(" ", lw-term.Width(l)+2)
			pad := strings.Repeat(" ", lw+2)
			ans := p.answerText(i)
			if ans == "" {
				out = append(out, lead+th.Render(theme.Subtle, "Not answered"))
			} else {
				for k, al := range term.Wrap(ans, max1(w-lw-2)) {
					if k == 0 {
						out = append(out, lead+al)
					} else {
						out = append(out, pad+al)
					}
				}
			}
			if n := p.note(i); n != "" {
				for _, l := range term.WrapIndent("Note: "+term.Sanitize(n, term.Inline), w, pad, pad) {
					out = append(out, th.Render(theme.Subtle, l))
				}
			}
		}
		out = append(out, "")
		for j, l := range []string{"Submit answers", "Cancel"} {
			opts = append(opts, p.row(env, j, fmt.Sprintf("%d. ", j+1), l, j == p.subCur, w)...)
		}
	} else if p.previewMode() {
		q := p.qs[p.tab]
		out = append(out, p.questionRows(env, q.Question, max1(w-questionMargin))...)
		out = append(out, "")
		budget := 0 // rows for the options, preview and notes
		if h > 0 {
			budget = h - (Frame{Hint: "-"}).Height(0) - 1 // the header stays
		}
		opts = p.previewView(env, w, budget)
	} else {
		q := p.qs[p.tab]
		// Claude Code keeps two cells free on the right too (live, 40
		// columns: `Which approach should we take for` / `the
		// migration?`).
		w = max1(w - questionMargin)
		out = append(out, p.questionRows(env, q.Question, w)...)
		if d := strings.TrimSpace(term.Sanitize(q.Description, term.Inline)); d != "" {
			for _, l := range term.Wrap(d, w) {
				out = append(out, th.Render(theme.Subtle, l))
			}
		}
		windowed = true
		for j, o := range q.Options {
			starts = append(starts, len(opts))
			label := term.Sanitize(o.Label, term.Inline)
			num, dpad := fmt.Sprintf("%d. ", j+1), "     "
			focused := p.cursor[p.tab] == j
			if q.MultiSelect {
				// `1. [ ] Red`: the box is not part of the label, a
				// ticked one is green.
				box := "[ ] "
				if p.picked[p.tab][j] {
					box = th.Render(theme.Success, "["+g.Check+"]") + " "
				}
				opts = append(opts, p.rowBox(env, num, box, label, focused, w)...)
				dpad = "         "
			} else {
				if p.picked[p.tab][j] {
					label += " " + g.Check
				}
				opts = append(opts, p.row(env, j, num, label, focused, w)...)
			}
			if d := strings.TrimSpace(term.Sanitize(o.Description, term.Inline)); d != "" {
				described = true
				for _, l := range term.WrapIndent(d, w, dpad, dpad) {
					opts = append(opts, th.Render(theme.Subtle, l))
				}
			}
		}
		starts = append(starts, len(opts))
		opts = append(opts, p.otherRowView(env, w)...)
		if q.MultiSelect {
			starts = append(starts, len(opts))
			// The row that confirms the boxes: Next, or Submit when
			// this is the only question.
			label, lead := "Next", "       "
			if !p.review() {
				label = "Submit"
			}
			sp := theme.Spec{Bold: true}
			if p.onConfirm() && p.o.CanAnswer {
				lead = th.Render(theme.Suggestion, g.Prompt) + "      "
				sp = sp.Merge(th.Spec(theme.Suggestion))
			}
			opts = append(opts, lead[:len(lead)-2]+sp.Render(label))
		}
	}
	if p.notice != "" {
		opts = append(opts, th.Render(theme.Warning, term.Truncate(p.notice, w)))
	}
	// Claude Code 2.1.339's hints.
	act := "enter to select"
	switch {
	case p.onReview():
	case p.onOther():
		act = "enter to submit"
		if p.qs[p.tab].MultiSelect {
			act = "enter to confirm"
		}
		if p.o.Editor != "" {
			// The external editor, while the row has the focus.
			act += " · ctrl+g to edit in " + p.o.Editor
		}
	case p.onConfirm():
		act = "enter to confirm"
	case p.qs[p.tab].MultiSelect:
		act = "space to toggle"
	}
	switch {
	case p.onReview() && !p.review():
		act = "← to go back · " + act
	case p.review() && (p.onReview() || !p.onOther() && !p.onConfirm()):
		act = "←/→ to switch · " + act
	}
	hint := "↑/↓ to navigate · " + act + " · esc to cancel"
	if p.previewMode() {
		// Claude Code's preview layout adds "n to add notes".
		hint = strings.TrimSuffix(hint, " · esc to cancel") + " · n to add notes · esc to cancel"
		if p.noting {
			hint = "enter or esc to finish the notes"
		}
	}
	switch {
	case !p.o.CanAnswer:
		hint = "Waiting for a controller · you are attached as " + nonEmptyStr(p.o.Role, "observer")
	case env.Session != nil && env.Session.Conn().State != state.ConnConnected:
		hint = "Answers are disabled while disconnected from sxh-daemon"
	case p.sent:
		hint = "Sending answer…"
	}
	hint = fitHint(hint, full-2*questionMargin)
	f := Frame{RuleTok: theme.Rule, Margin: questionMargin, Hint: hint, Prompt: true}
	if windowed {
		confirm := len(opts)
		if p.notice != "" {
			confirm-- // the notice stays with the last rows
		}
		if p.qs[p.tab].MultiSelect {
			confirm = starts[len(starts)-1]
			starts = starts[:len(starts)-1]
		}
		blocks := make([][]string, len(starts))
		for i, st := range starts {
			end := confirm
			if i+1 < len(starts) {
				end = starts[i+1]
			}
			blocks[i] = opts[st:end]
		}
		list, more := p.optionLines(env, blocks, opts[confirm:], described)
		lines := p.render(env, f, append(out, list...), more, full, h)
		if timed {
			lines = append(lines, afk)
		}
		return lines
	}
	// Keep the options: the question text is cut first.
	if h > 0 {
		if room := h - f.Height(0) - len(opts); len(out) > room {
			out = out[:max(room, 1)]
		}
	}
	body := append(out, opts...)
	pad := strings.Repeat(" ", questionMargin)
	for i, l := range body {
		if l != "" {
			body[i] = pad + l
		}
	}
	lines := f.Render(env, body, full, h)
	if timed {
		lines = append(lines, afk)
	}
	return lines
}

// otherRowView renders the "Type something." row as Claude Code's
// select input (2.1.336, live capture 2026-12-05): `❯ 3. ` then, when
// empty, the placeholder with its first character as the caret (inverse,
// normal colour) and the rest dim; else the text in the normal colour,
// word-wrapped under the label column, with the caret drawn as an inverse
// cell (a blank one at the end). The terminal cursor stays hidden.
// Unfocused, an answered text ends in a green ✔.
func (p *QuestionPane) otherRowText(env Env, w int) (lines []string) {
	th, g := env.Theme, env.Glyphs
	i := p.tab
	q := p.qs[i]
	focused := p.onOther()
	inert := !p.o.CanAnswer
	marker := "  "
	if focused && !inert {
		marker = th.Render(theme.Suggestion, g.Prompt) + " "
	}
	num := fmt.Sprintf("%d. ", p.otherRow(i)+1)
	iw := 2 + term.Width(num)
	lead := marker + th.Render(theme.Subtle, num)
	if q.MultiSelect {
		// `3. [ ] Type something else`: ticked once text is typed.
		box := "[ ] "
		if p.otherOn[i] {
			box = th.Render(theme.Success, "["+g.Check+"]") + " "
		}
		lead += box
		iw += 4
	}
	avail := max1(w - iw)
	caret := focused && !p.disabled(env)
	inv := th.Spec(theme.Text)
	inv.Reverse = true
	rs := []rune(p.other[i])
	if len(rs) == 0 {
		ph := []rune(term.Truncate("Type something else", avail))
		switch {
		case q.Kind == "text" && q.Placeholder != "":
			ph = []rune(term.Truncate(term.Sanitize(q.Placeholder, term.Inline), avail))
		case q.Kind == "number":
			ph = []rune(term.Truncate(strings.TrimSpace("Enter a number "+p.rangeText(i)), avail))
		}
		if caret {
			line := lead + inv.Render(string(ph[0])) + th.Render(theme.Subtle, string(ph[1:]))
			p.caretLine, p.caretCol = line, iw // question_cursor.go
			return []string{line}
		}
		return []string{lead + th.Render(theme.Subtle, string(ph))}
	}
	// The focused field wraps one cell earlier, for its caret, and keeps
	// the spaces at a wrap (Claude Code 2.1.358, live at 44 columns).
	rows := wrapTyped(rs, avail, false)
	if focused {
		rows = wrapTyped(rs, max1(avail-1), true)
	}
	c := max(0, min(p.ocur[i], len(rs)))
	crow, ccol := caretAt(rs, rows, c)
	if ccol >= avail { // past a full row: the caret starts the next one
		if crow == len(rows)-1 {
			rows = append(rows, [2]int{len(rs), len(rs)})
		}
		crow, ccol = crow+1, 0
	}
	pad := strings.Repeat(" ", iw)
	for k, r := range rows {
		text := string(rs[r[0]:r[1]])
		if inert {
			text = th.Render(theme.Subtle, text)
		}
		if caret && k == crow {
			// The caret cell: the character under it, or a blank past the
			// row's text (the end, or the space a wrap leaves out).
			at := r[0] + runeAtCol(rs[r[0]:r[1]], ccol)
			cell, rest := " ", ""
			if at < r[1] {
				cell, rest = string(rs[at]), string(rs[at+1:r[1]])
			}
			text = string(rs[r[0]:at]) + inv.Render(cell) + rest
		}
		if k == 0 {
			lines = append(lines, lead+text)
		} else {
			lines = append(lines, pad+text)
		}
		if caret && k == crow {
			p.caretLine, p.caretCol = lines[len(lines)-1], iw+ccol // question_cursor.go
		}
	}
	if !focused && p.done[i] && !q.MultiSelect && !anyTrue(p.picked[i]) {
		last := len(lines) - 1
		if term.Width(lines[last])+2 <= w {
			lines[last] += " " + th.Render(theme.Success, g.Check)
		}
	}
	return lines
}

// runeAtCol is the index in rs of the rune at display column col
// (len(rs) past the end).
func runeAtCol(rs []rune, col int) int {
	w := 0
	for i, r := range rs {
		if w >= col {
			return i
		}
		w += term.Width(string(r))
	}
	return len(rs)
}

// wrapTyped wraps typed text into rows of at most cols cells as Claude
// Code does (wrap-ansi's hard wrap): between words, a word longer than a
// row inside it, from where it stands unless the next row saves one.
// keep counts the spaces at a wrap, as the focused field does: a space
// that finds its row full goes to the next one, where it is not drawn.
func wrapTyped(rs []rune, cols int, keep bool) [][2]int {
	var rows [][2]int
	for from := 0; ; {
		end := from
		for end < len(rs) && rs[end] != '\n' {
			end++
		}
		start, width, first := from, 0, true
		flush := func(at int) {
			a, b := start, at
			if !first && a < b && rs[a] == ' ' {
				a++
			}
			for !keep && b > a && rs[b-1] == ' ' {
				b--
			}
			rows = append(rows, [2]int{a, b})
			start, width, first = at, 0, false
		}
		for at := from; at < end; {
			if rs[at] == ' ' {
				if keep && width >= cols {
					flush(at)
				}
				if !keep && width == 0 {
					start = at + 1
				} else {
					width++
				}
				at++
				continue
			}
			to, w := at, 0
			for to < end && rs[to] != ' ' {
				w += term.Width(string(rs[to]))
				to++
			}
			switch {
			case w > cols:
				if width > 0 && (w-1)/cols < 1+max(w-(cols-width)-1, 0)/cols {
					flush(at)
				}
				for ; at < to; at++ {
					cw := term.Width(string(rs[at]))
					if width > 0 && width+cw > cols {
						flush(at)
					}
					width += cw
				}
			case width > 0 && width+w > cols:
				flush(at)
				width = w
			default:
				width += w
			}
			at = to
		}
		flush(end)
		if end == len(rs) {
			return rows
		}
		from = end + 1
	}
}

// caretAt locates rune index c in rows: (row, display column).
func caretAt(rs []rune, rows [][2]int, c int) (int, int) {
	for k, r := range rows {
		last := k == len(rows)-1
		if c >= r[0] && (c < r[1] || c == r[1] && (last || rows[k+1][0] > r[1])) {
			return k, term.Width(string(rs[r[0]:c]))
		}
		if !last && c > r[1] && c < rows[k+1][0] {
			return k + 1, 0
		}
	}
	return len(rows) - 1, term.Width(string(rs[rows[len(rows)-1][0]:]))
}

// row renders one option row: `❯ 1. label` focused, `  1. label` not.
func (p *QuestionPane) row(env Env, i int, num, label string, focused bool, w int) []string {
	return p.rowBox(env, num, "", label, focused, w)
}

// rowBox is row with a multi-select box (four cells, already styled)
// between the number and the label.
func (p *QuestionPane) rowBox(env Env, num, box, label string, focused bool, w int) []string {
	th, g := env.Theme, env.Glyphs
	marker := "  "
	inert := !p.o.CanAnswer
	if focused && !inert {
		marker = th.Render(theme.Suggestion, g.Prompt) + " "
	}
	indent := strings.Repeat(" ", 2+term.Width(num)+term.Width(box))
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
			out = append(out, marker+th.Render(theme.Subtle, num)+box+l)
		} else {
			out = append(out, indent+l)
		}
	}
	return out
}

func (p *QuestionPane) answerText(i int) string {
	if !p.done[i] {
		return ""
	}
	switch v := p.answer(i).(type) {
	case nil:
		return ""
	case string:
		return term.Sanitize(v, term.Inline)
	case []string:
		if len(v) == 0 {
			return ""
		}
		return term.Sanitize(strings.Join(v, ", "), term.Inline)
	case map[string]string:
		return term.Sanitize(v["other"], term.Inline)
	}
	return ""
}

// Preview layout (Claude Code 2.1.336's AskUserQuestion with option
// previews): a 30-column option list on the left and the focused
// option's preview in a monospace box on the right; on a terminal too
// narrow for both, the box goes under the list. A notes line follows
// ("press n to add notes").
const (
	previewListWidth = 30
	previewGap       = 2
	previewMinBox    = 38 // narrower than this, the box is stacked
	previewMaxLines  = 24 // preview lines shown before "… N more lines"
)

// previewView renders the option list, the preview box and the notes
// line of the current question in budget rows (0: no limit): the box is
// shortened first, and a stacked box is left out when no preview line
// fits.
func (p *QuestionPane) previewView(env Env, w, budget int) []string {
	th := env.Theme
	i := p.tab
	q := p.qs[i]
	listW := previewListWidth
	boxW := w - listW - previewGap
	stacked := boxW < previewMinBox
	if stacked {
		listW, boxW = w, w
	}
	var list []string
	for j, o := range q.Options {
		label := term.Sanitize(o.Label, term.Inline)
		if p.picked[i][j] {
			label += " " + env.Glyphs.Check
		}
		list = append(list, p.row(env, j, fmt.Sprintf("%d. ", j+1), label, p.cursor[i] == j, listW)...)
		if d := strings.TrimSpace(term.Sanitize(o.Description, term.Inline)); d != "" {
			for _, l := range term.WrapIndent(d, listW, "     ", "     ") {
				list = append(list, th.Render(theme.Subtle, l))
			}
		}
	}
	list = append(list, p.otherRowView(env, listW)...)
	preview := ""
	if c := p.cursor[i]; c < len(q.Options) {
		preview = q.Options[c].Preview
		if p.htmlPreviews && preview != "" {
			// An HTML preview (tools.ask_user_question.preview_format) is
			// shown as its text.
			preview = htmlText(preview)
		}
	}
	body := previewMaxLines
	if budget > 0 {
		if stacked {
			body = min(body, budget-len(list)-1-2-2)
		} else {
			body = min(body, max(len(list), budget-2)-2)
		}
	}
	var out []string
	if stacked {
		out = list
		if body >= 1 {
			out = append(append(out, ""), previewBox(env, preview, boxW, body)...)
		}
	} else {
		box := previewBox(env, preview, boxW, max(body, 1))
		for k := 0; k < max(len(list), len(box)); k++ {
			left, right := "", ""
			if k < len(list) {
				left = list[k]
			}
			if k < len(box) {
				right = box[k]
			}
			out = append(out, strings.TrimRight(term.PadRight(left, listW)+strings.Repeat(" ", previewGap)+right, " "))
		}
	}
	return append(append(out, ""), p.notesLine(env, w)...)
}

// previewBox draws preview text in a rounded box w cells wide, one
// source line per row (cut at the box, not wrapped, as a mockup keeps
// its columns), at most maxBody rows inside.
func previewBox(env Env, preview string, w, maxBody int) []string {
	th, g := env.Theme, env.Glyphs
	inner := max1(w - 4)
	var body []string
	if strings.TrimSpace(preview) == "" {
		body = []string{th.Render(theme.Subtle, term.Truncate("No preview available", inner))}
	} else {
		lines := strings.Split(strings.TrimRight(term.Sanitize(preview, term.ToolOutput), "\n"), "\n")
		if maxBody < 1 {
			maxBody = 1
		}
		if len(lines) > maxBody {
			more := len(lines) - (maxBody - 1)
			lines = append(lines[:maxBody-1:maxBody-1], th.Render(theme.Subtle, fmt.Sprintf("%s %d more lines", g.Ellipsis, more)))
		}
		for _, l := range lines {
			body = append(body, term.Truncate(strings.TrimRight(l, " "), inner))
		}
	}
	rule := func(l, r string) string {
		return th.Render(theme.Rule, l+strings.Repeat(g.BoxH, max1(w-2))+r)
	}
	out := []string{rule(g.RoundTL, g.RoundTR)}
	bar := th.Render(theme.Rule, g.BoxV)
	for _, l := range body {
		out = append(out, bar+" "+term.PadRight(l, inner)+" "+bar)
	}
	return append(out, rule(g.RoundBL, g.RoundBR))
}

// notesLine renders "Notes: …" for the current question: the notes, or
// "press n to add notes" dim; while the field has focus, the text with
// its caret (the placeholder "Add notes on this design…" when empty).
func (p *QuestionPane) notesLine(env Env, w int) []string {
	th := env.Theme
	i := p.tab
	label := "Notes: "
	avail := max1(w - term.Width(label))
	rs := []rune(p.notes[i])
	if !p.noting {
		if len(rs) == 0 {
			return []string{th.Render(theme.Subtle, term.Truncate(label+"press n to add notes", w))}
		}
		return []string{th.Render(theme.Subtle, label) + term.Truncate(string(rs), avail)}
	}
	inv := th.Spec(theme.Text)
	inv.Reverse = true
	lead := th.Render(theme.Suggestion, label)
	if len(rs) == 0 {
		ph := []rune(term.Truncate("Add notes on this design…", avail))
		return []string{lead + inv.Render(string(ph[0])) + th.Render(theme.Subtle, string(ph[1:]))}
	}
	c := max(0, min(p.ncur[i], len(rs)))
	// Keep the caret in view: show the end of a long text.
	start := 0
	for term.Width(string(rs[start:c]))+1 > avail && start < c {
		start++
	}
	view := rs[start:]
	at := c - start
	cell, rest := " ", ""
	if at < len(view) {
		cell, rest = string(view[at]), string(view[at+1:])
	}
	line := string(view[:at]) + inv.Render(cell) + rest
	return []string{lead + term.Truncate(line, avail)}
}
