package linear

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// Prompts in linear mode are numbered menus (design §6.1): the user types
// a number and Enter (or y/n for a permission prompt). One prompt is
// shown at a time, oldest first: pending approvals, then pending
// questions and plans.

// Reply is what a typed line asks the driver to send to the daemon.
type Reply struct {
	Kind string // ReplyDecide | ReplyAnswer | ReplyCancel
	ID   string // approval or interaction id

	// ReplyDecide.
	Approve bool
	Scope   string // grant scope ("" = once)
	Note    string
	Deny    string // deny option of the approval ("" = the plain refusal)
	// CancelTurn: a plain "No" without a note stops the turn, as in
	// Claude Code ("Interrupted · What should Claude do instead?");
	// SessionID and TurnID name it.
	CancelTurn bool
	SessionID  string
	TurnID     string

	// ReplyAnswer: the interaction.answer "answer" object.
	Answer map[string]any
}

// Reply kinds.
const (
	ReplyDecide = "decide" // permission.decide
	ReplyAnswer = "answer" // interaction.answer
	ReplyCancel = "cancel" // interaction.cancel
)

// interaction is a question or plan item's content.
type interaction struct {
	ID        string     `json:"interaction_id"`
	Kind      string     `json:"kind"`
	State     string     `json:"state"`
	Questions []question `json:"questions"`
	Plan      string     `json:"plan"`
	PlanPath  string     `json:"plan_path"`
	// AutoMode: the plan may be approved into the auto mode.
	AutoMode bool            `json:"auto_mode"`
	Answer   json.RawMessage `json:"answer"`
	Note     string          `json:"note"`
}

type question struct {
	Question    string `json:"question"`
	Header      string `json:"header"`
	MultiSelect bool   `json:"multi_select"`
	Options     []struct {
		Label       string `json:"label"`
		Description string `json:"description"`
	} `json:"options"`
}

func decodeInteraction(it *state.Item) interaction {
	var in interaction
	_ = json.Unmarshal(it.Content, &in)
	if in.Kind == "" {
		in.Kind = it.Type
	}
	return in
}

// asking is the prompt currently shown.
type asking struct {
	key      string // "approval:<id>" or "interaction:<id>"
	approval *state.Approval
	in       interaction
	scopes   []string       // approval: grant scopes offered as options 2..
	labels   []string       // approval: the daemon's label of each scope ("" = none)
	q        int            // question: index of the question being asked
	answers  map[string]any // question: collected answers
	other    bool           // the next line is free text for the current question
	feedback bool           // plan: the next line is rejection feedback
	elicit   *elicitation   // an MCP input request (elicit.go)
	noteFor  int            // approval: the option whose note the next line is (D348-05)
}

// current returns the oldest pending prompt in s, or nil.
func (p *Printer) current(s *state.Session) *asking {
	if pend := s.PendingApprovals(); len(pend) > 0 {
		a := pend[0]
		key := "approval:" + a.ID
		if p.ask != nil && p.ask.key == key {
			return p.ask
		}
		ask := &asking{key: key, approval: a}
		if a.OutsideReadsChoice() {
			return ask
		}
		if p.Grants {
			// The daemon's answers, in its words (Claude Code's "Yes,
			// and don't ask again for: npm run *"); an older daemon
			// lists scopes only.
			for _, g := range a.GrantOptions {
				if g.Scope != "" && g.Scope != "once" {
					ask.scopes = append(ask.scopes, g.Scope)
					ask.labels = append(ask.labels, term.Sanitize(g.Label, term.Inline))
				}
			}
			for _, sc := range a.Scopes {
				if len(a.GrantOptions) == 0 && sc != "" && sc != "once" {
					ask.scopes = append(ask.scopes, sc)
					ask.labels = append(ask.labels, "")
				}
			}
		}
		return ask
	}
	for _, it := range s.Items() {
		if it.Type != itemQuestion && it.Type != itemPlan {
			continue
		}
		in := decodeInteraction(it)
		if in.State != "PENDING" || in.ID == "" {
			continue
		}
		key := "interaction:" + in.ID
		if p.ask != nil && p.ask.key == key {
			return p.ask
		}
		return &asking{key: key, in: in, answers: map[string]any{}}
	}
	if in := pendingElicitation(s); in != nil {
		key := "interaction:" + in.ID
		if p.ask != nil && p.ask.key == key {
			return p.ask
		}
		return &asking{key: key, in: interaction{ID: in.ID, Kind: state.KindElicitation}, elicit: newElicitation(in)}
	}
	return nil
}

// syncPrompt prints the current prompt when it changes.
func (p *Printer) syncPrompt(s *state.Session) {
	ask := p.current(s)
	if ask == nil {
		p.ask = nil
		return
	}
	if p.ask != nil && p.ask.key == ask.key {
		return
	}
	p.ask = ask
	p.printPrompt(s)
}

// Pending reports whether a prompt is waiting for a typed answer.
func (p *Printer) Pending() bool { return p.ask != nil }

func (p *Printer) printPrompt(s *state.Session) {
	ask := p.ask
	switch {
	case ask.elicit != nil:
		p.printElicitation()
	case ask.approval != nil:
		a := ask.approval
		subject := a.Tool
		if a.CallID != "" {
			if call := s.ToolCallItem(a.CallID); call != nil {
				_, name, args := call.ToolCall()
				subject = ToolTitle(name, args)
			}
		}
		if subject == "" {
			subject = a.Summary
		}
		if a.OutsideReadsChoice() {
			// Auto mode's one-time choice, in Claude Code 2.1.337's words.
			p.line("Permission Required:", "Read outside the working directories: "+subject)
			if a.Reason != "" {
				p.line("", "  "+term.Sanitize(a.Reason, term.Inline))
			}
			p.line("", "  Allow this read outside the working directories?")
			p.menu(outsideReadsMenu(a))
			p.line("", "Type 1-4 and Enter (y allows this read, n refuses it).")
			return
		}
		p.line("Permission Required:", subject)
		if a.Summary != "" && a.Summary != subject {
			p.line("", "  "+firstLine(a.Summary))
		}
		if a.About != nil && a.About.DefaultNo && a.Reason != "" {
			// The warning a person must see before a Yes (a sign-in URL
			// Claude submitted).
			p.line("", "  "+term.Sanitize(a.Reason, term.Inline))
		}
		opts := []string{"Yes"}
		for i, sc := range ask.scopes {
			if i < len(ask.labels) && ask.labels[i] != "" {
				opts = append(opts, ask.labels[i])
				continue
			}
			opts = append(opts, "Yes, and don't ask again "+scopeLabel(sc, a.Tool))
		}
		opts = append(opts, "No")
		p.menu(opts)
		p.line("", fmt.Sprintf("Type 1-%d and Enter (y or n also work). To add a note, type 1 or %d, then Tab.", len(opts), len(opts)))
	case ask.in.Kind == itemPlan && strings.TrimSpace(ask.in.Plan) == "":
		// Claude Code's prompt when no plan was written.
		p.line("plan:", "Exit plan mode? sxh wants to exit plan mode")
		p.menu([]string{"Yes, and switch to default (ask each time) for this session", "No"})
		p.line("", "Type 1-2 and Enter.")
	case ask.in.Kind == itemPlan:
		p.line("plan:", "Ready to code? Here is the plan:")
		for _, l := range strings.Split(strings.TrimRight(term.Sanitize(ask.in.Plan, term.Prose), "\n"), "\n") {
			p.line("", "  "+l)
		}
		// Claude Code 2.1.337's options: with auto mode available the
		// first resumes it.
		first := "Yes, auto-accept edits"
		if ask.in.AutoMode {
			first = "Yes, and use auto mode"
		}
		p.menu([]string{first, "Yes, manually approve edits", "No, keep planning"})
		p.line("", "Type 1-3 and Enter. After 3 you can say what to change.")
	default:
		p.printQuestion()
	}
}

func (p *Printer) printQuestion() {
	ask := p.ask
	if ask.q >= len(ask.in.Questions) {
		return
	}
	q := ask.in.Questions[ask.q]
	label := "Question:"
	if n := len(ask.in.Questions); n > 1 {
		label = fmt.Sprintf("Question %d of %d:", ask.q+1, n)
	}
	text := q.Question
	if q.Header != "" {
		text = q.Header + ": " + text
	}
	p.line(label, text)
	opts := make([]string, 0, len(q.Options)+1)
	for _, o := range q.Options {
		s := o.Label
		if o.Description != "" {
			s += " - " + o.Description
		}
		opts = append(opts, s)
	}
	opts = append(opts, "Type something else")
	p.menu(opts)
	how := fmt.Sprintf("Type 1-%d and Enter, or type your own answer. 0 declines.", len(opts))
	if q.MultiSelect {
		how = fmt.Sprintf("Type one or more of 1-%d separated by commas, or your own answer. 0 declines.", len(opts))
	}
	p.line("", how)
}

func (p *Printer) menu(opts []string) {
	for i, o := range opts {
		p.line("", fmt.Sprintf("  %d. %s", i+1, o))
	}
}

func scopeLabel(scope, tool string) string {
	noun := tool
	switch tool {
	case "Bash":
		noun = "this command"
	case "Edit", "Write":
		noun = "file edits"
	}
	switch scope {
	case "session":
		return "for " + noun + " this session"
	case "workspace", "project":
		return "for " + noun + " in this workspace"
	}
	return "(" + scope + ")"
}

// Input interprets a typed line against the current prompt. handled is
// false when no prompt is waiting or the line is a command ("/exit",
// "/interrupt"), which the driver handles. A handled line with a nil
// reply was consumed (an invalid choice, or one step of a multi-question
// prompt) and nothing is sent.
func (p *Printer) Input(s *state.Session, line string) (r *Reply, handled bool) {
	p.syncPrompt(s)
	p.sessID = s.ID()
	ask := p.ask
	raw := line
	line = strings.TrimSpace(line)
	p.typed = line
	if ask != nil && ask.approval != nil && !ask.approval.OutsideReadsChoice() && !strings.HasPrefix(line, "/") {
		if ask.noteFor > 0 {
			return p.inputNote(raw), true
		}
		if strings.Contains(raw, "\t") {
			return p.inputNoteTab(raw), true
		}
	}
	if ask == nil && p.diff != nil && !strings.HasPrefix(line, "/") {
		return nil, p.inputDiff(line)
	}
	if ask == nil || strings.HasPrefix(line, "/") {
		return nil, false
	}
	if ask.elicit != nil {
		return p.inputElicitation(line), true // an empty line keeps a default or skips a field
	}
	if line == "" {
		if n := p.choices(); n > 0 {
			p.nothingChosen(n)
		}
		return nil, true
	}
	switch {
	case ask.approval != nil:
		return p.inputApproval(line), true
	case ask.in.Kind == itemPlan:
		return p.inputPlan(line), true
	}
	return p.inputQuestion(line), true
}

// invalid refuses the typed line in the words of Claude Code's
// screen-reader menus (2.1.337, the numbered select): `"7" isn't an
// option. Enter a number between 1 and 4.`
func (p *Printer) invalid(n int) {
	p.line("warning:", fmt.Sprintf("%q isn't an option. Enter a number between 1 and %d.", p.typed, n))
}

// invalidMulti is invalid for a menu that takes several numbers.
func (p *Printer) invalidMulti(n int) {
	p.line("warning:", fmt.Sprintf("%q isn't an option. Enter numbers between 1 and %d, comma- or space-separated.", p.typed, n))
}

// nothingChosen answers Enter alone at a numbered menu, as Claude Code's
// screen-reader menus do.
func (p *Printer) nothingChosen(n int) {
	p.line("warning:", fmt.Sprintf("Nothing was chosen. Enter a number between 1 and %d.", n))
}

// choices is the number of options of the menu being asked (0: the
// prompt wants free text).
func (p *Printer) choices() int {
	ask := p.ask
	switch {
	case ask == nil || ask.other || ask.feedback:
		return 0
	case ask.approval != nil && ask.approval.OutsideReadsChoice():
		return 4
	case ask.approval != nil:
		return len(ask.scopes) + 2
	case ask.in.Kind == itemPlan && strings.TrimSpace(ask.in.Plan) == "":
		return 2
	case ask.in.Kind == itemPlan:
		return 3
	case ask.q < len(ask.in.Questions):
		return len(ask.in.Questions[ask.q].Options) + 1
	}
	return 0
}

// outsideReadsMenu lists the four answers of auto mode's choice about
// reads outside the working directories (the daemon's labels).
func outsideReadsMenu(a *state.Approval) []string {
	out := []string{"Yes, and keep allowing any reads outside the working directories",
		"No, and block reads outside the working directories from now on",
		"No, and ask again next time", "Yes, but ask again next time"}
	for _, g := range a.GrantOptions {
		switch {
		case g.Label == "":
		case g.Scope == state.ScopeOutsideReads:
			out[0] = term.Sanitize(g.Label, term.Inline)
		case g.Scope == "once":
			out[3] = term.Sanitize(g.Label, term.Inline)
		}
	}
	for _, d := range a.DenyOptions {
		switch {
		case d.Label == "":
		case d.ID == "block_outside_reads":
			out[1] = term.Sanitize(d.Label, term.Inline)
		case d.ID == "":
			out[2] = term.Sanitize(d.Label, term.Inline)
		}
	}
	return out
}

func (p *Printer) inputOutsideReads(line string) *Reply {
	id := p.ask.approval.ID
	switch strings.ToLower(line) {
	case "1":
		return &Reply{Kind: ReplyDecide, ID: id, Approve: true, Scope: state.ScopeOutsideReads}
	case "2":
		return &Reply{Kind: ReplyDecide, ID: id, Deny: "block_outside_reads"}
	case "3", "n", "no":
		return &Reply{Kind: ReplyDecide, ID: id}
	case "4", "y", "yes":
		return &Reply{Kind: ReplyDecide, ID: id, Approve: true}
	}
	p.invalid(4)
	return nil
}

func (p *Printer) inputApproval(line string) *Reply {
	ask := p.ask
	if ask.approval.OutsideReadsChoice() {
		return p.inputOutsideReads(line)
	}
	n := len(ask.scopes) + 2
	id := ask.approval.ID
	switch strings.ToLower(line) {
	case "y", "yes":
		return &Reply{Kind: ReplyDecide, ID: id, Approve: true}
	case "n", "no":
		return p.refuse("")
	}
	k, err := strconv.Atoi(line)
	switch {
	case err != nil || k < 1 || k > n:
		p.invalid(n)
		return nil
	case k == 1:
		return &Reply{Kind: ReplyDecide, ID: id, Approve: true}
	case k == n:
		return p.refuse("")
	}
	return &Reply{Kind: ReplyDecide, ID: id, Approve: true, Scope: ask.scopes[k-2]}
}

// refuse is the approval's "No": with a note the model reads it and the
// turn goes on; without one the turn stops, as Claude Code's "No" does.
func (p *Printer) refuse(note string) *Reply {
	a := p.ask.approval
	r := &Reply{Kind: ReplyDecide, ID: a.ID, Note: note}
	// A subagent's request: "No" refuses that call only (as the
	// fullscreen dialog does for a foreign request).
	if note == "" && (a.SessionID == "" || a.SessionID == p.sessID) {
		r.CancelTurn, r.SessionID, r.TurnID = true, p.sessID, a.TurnID
	}
	return r
}

// approvalOption is the label of approval option k (1-based).
func (p *Printer) approvalOption(k int) string {
	ask := p.ask
	n := len(ask.scopes) + 2
	switch {
	case k == 1:
		return "Yes"
	case k == n:
		return "No"
	case k-2 < len(ask.labels) && ask.labels[k-2] != "":
		return ask.labels[k-2]
	}
	return "Yes, and don't ask again " + scopeLabel(ask.scopes[k-2], ask.approval.Tool)
}

// inputNoteTab is a line with a Tab at a permission prompt: Claude Code
// 2.1.348's note field in screen reader mode (D348-05), "select an
// option, then press Tab". "4<Tab>" asks for the note on the next line;
// "4<Tab>text" sends it at once. Only "Yes" (1) and "No" take a note.
func (p *Printer) inputNoteTab(raw string) *Reply {
	n := len(p.ask.scopes) + 2
	sel, rest, _ := strings.Cut(raw, "\t")
	sel, rest = strings.TrimSpace(sel), strings.TrimSpace(rest)
	if sel == "" {
		p.line("", fmt.Sprintf("To add a note, select 1 or %d, then Tab.", n))
		return nil
	}
	k, err := strconv.Atoi(sel)
	if err != nil || k < 1 || k > n {
		p.typed = sel
		p.invalid(n)
		return nil
	}
	if k != 1 && k != n {
		p.line("", fmt.Sprintf("Option %d doesn't take a note.", k))
		return nil
	}
	if rest != "" {
		return p.noteReply(k, rest)
	}
	p.ask.noteFor = k
	p.line("", fmt.Sprintf("Enter text for option %d (%s), or Escape for the list.", k, p.approvalOption(k)))
	return nil
}

// inputNote takes the note typed for option ask.noteFor; Escape goes back
// to the list.
func (p *Printer) inputNote(raw string) *Reply {
	if strings.Contains(raw, "\x1b") {
		p.ask.noteFor = 0
		n := len(p.ask.scopes) + 2
		p.line("", fmt.Sprintf("Type 1-%d and Enter (y or n also work). To add a note, type 1 or %d, then Tab.", n, n))
		return nil
	}
	note := strings.TrimSpace(raw)
	if note == "" {
		p.line("warning:", "Enter some text, or Escape for the list.")
		return nil
	}
	k := p.ask.noteFor
	p.ask.noteFor = 0
	return p.noteReply(k, note)
}

func (p *Printer) noteReply(k int, note string) *Reply {
	if k == 1 {
		return &Reply{Kind: ReplyDecide, ID: p.ask.approval.ID, Approve: true, Note: note}
	}
	return p.refuse(note)
}

func (p *Printer) inputPlan(line string) *Reply {
	ask := p.ask
	if ask.feedback {
		return &Reply{Kind: ReplyAnswer, ID: ask.in.ID, Answer: map[string]any{"approved": false, "feedback": line}}
	}
	if strings.TrimSpace(ask.in.Plan) == "" {
		// "Exit plan mode?": 1 leaves plan mode, 2 stays.
		switch strings.ToLower(line) {
		case "1", "y", "yes":
			return &Reply{Kind: ReplyAnswer, ID: ask.in.ID, Answer: map[string]any{"approved": true, "next_mode": "default"}}
		case "2", "n", "no":
			return &Reply{Kind: ReplyAnswer, ID: ask.in.ID, Answer: map[string]any{"approved": false}}
		}
		p.invalid(2)
		return nil
	}
	switch line {
	case "1":
		next := "acceptEdits"
		if ask.in.AutoMode {
			next = "auto"
		}
		return &Reply{Kind: ReplyAnswer, ID: ask.in.ID, Answer: map[string]any{"approved": true, "next_mode": next}}
	case "2":
		return &Reply{Kind: ReplyAnswer, ID: ask.in.ID, Answer: map[string]any{"approved": true, "next_mode": "default"}}
	case "3":
		ask.feedback = true
		p.line("", "What should change? Type it and Enter.")
		return nil
	}
	p.invalid(3)
	return nil
}

func (p *Printer) inputQuestion(line string) *Reply {
	ask := p.ask
	q := ask.in.Questions[ask.q]
	nOpts := len(q.Options)
	var val any
	switch {
	case ask.other:
		val = map[string]any{"other": line}
		ask.other = false
	case line == "0":
		return &Reply{Kind: ReplyCancel, ID: ask.in.ID}
	default:
		picks, ok := parseNumbers(line, nOpts+1, q.MultiSelect)
		switch {
		case !ok && !isNumeric(line):
			val = map[string]any{"other": line} // typed their own answer
		case !ok && q.MultiSelect:
			p.invalidMulti(nOpts + 1)
			return nil
		case !ok:
			p.invalid(nOpts + 1)
			return nil
		case len(picks) == 1 && picks[0] == nOpts+1:
			ask.other = true
			p.line("", "Type your answer and Enter.")
			return nil
		case q.MultiSelect:
			var labels []string
			for _, k := range picks {
				if k <= nOpts {
					labels = append(labels, q.Options[k-1].Label)
				}
			}
			val = labels
		default:
			val = q.Options[picks[0]-1].Label
		}
	}
	ask.answers[q.Question] = val
	// Screen-reader mode says what is selected (D345-29).
	switch v := val.(type) {
	case string:
		p.line("", "Selected: "+term.Sanitize(v, term.Inline))
	case []string:
		p.line("", "Selected: "+term.Sanitize(strings.Join(v, ", "), term.Inline))
	case map[string]any:
		p.line("", "Selected: your own answer: "+term.Sanitize(fmt.Sprint(v["other"]), term.Inline))
	}
	ask.q++
	if ask.q < len(ask.in.Questions) {
		p.printQuestion()
		return nil
	}
	return &Reply{Kind: ReplyAnswer, ID: ask.in.ID, Answer: map[string]any{"answers": ask.answers}}
}

// parseNumbers reads "2" or (multi) "1, 3" / "1 3" as choices in 1..n.
func parseNumbers(s string, n int, multi bool) ([]int, bool) {
	fields := strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' })
	if len(fields) == 0 || (!multi && len(fields) > 1) {
		return nil, false
	}
	seen := map[int]bool{}
	var out []int
	for _, f := range fields {
		k, err := strconv.Atoi(f)
		if err != nil || k < 1 || k > n {
			return nil, false
		}
		if !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	return out, true
}

func isNumeric(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return !(r >= '0' && r <= '9' || r == ',' || r == ' ') }) < 0
}

// Rejected reports a reply the daemon refused, and re-shows the prompt
// so the user can try again.
func (p *Printer) Rejected(s *state.Session, err error) {
	p.line("error:", err.Error())
	p.ask = nil
	p.syncPrompt(s)
}
