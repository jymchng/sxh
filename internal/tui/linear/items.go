package linear

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// Per-kind output for linear mode (design §6.1): every item kind gets a
// plain label, tables become "Header: value" lines and edits become
// "added line N:" / "removed line N:" lines, so a screen reader never
// meets box drawing or column layout.

// item prints one durable item the first time it is seen.
func (p *Printer) item(s *state.Session, it *state.Item) {
	switch it.Type {
	case state.ItemUser:
		if !s.ItemFromUser(it) {
			// An input the daemon delivered itself, not the user's.
			p.line("notice:", firstLine(it.Text()))
			break
		}
		p.line("you:", it.Text())
		// Claude Code's screen-reader mode reads each image of the prompt
		// on its own line under it (2.1.351, live).
		for _, im := range it.PromptImages() {
			if im.Error != "" {
				p.line("", "[Image could not be processed: "+im.Error+"]")
				continue
			}
			p.line("", fmt.Sprintf("[Image #%d]", im.N))
		}
	case state.ItemAssistant:
		if t := strings.TrimSpace(it.Text()); t != "" {
			p.block("claude:", plainMarkdown(t))
		}
	case state.ItemReasoning:
		if t := strings.TrimSpace(it.ReasoningText()); t != "" {
			p.line("thinking:", firstLine(t))
		}
	case state.ItemToolCall:
		_, name, args := it.ToolCall()
		if interactionTool(name) {
			return // the question or plan item speaks for it
		}
		p.line("tool:", ToolTitle(name, args))
		if name == "Edit" {
			for _, l := range editLines(args) {
				p.line("", "  "+l)
			}
		}
	case state.ItemSystem:
		// A hook summary with nothing to say has no text. The "⎿" of a
		// row hung under the prompt ("⎿  1 skill available") is layout,
		// not words.
		if t := strings.TrimSpace(strings.TrimPrefix(it.Text(), "⎿")); t != "" {
			p.line("system:", t)
		}
	case itemQuestion, itemPlan:
		in := decodeInteraction(it)
		if in.State != "PENDING" { // resolved before we saw it (history)
			p.interactionHeader(in)
		}
		p.interactionOutcome(it, in)
	case state.ItemElicitation:
		p.elicitationOutcome(s, it)
	case itemUserShell:
		p.userShell(it)
	case itemTodoList:
		p.todos(it)
	case itemCompaction:
		p.line("status:", "conversation compacted")
	case itemSteer:
		p.line("you (while running):", it.Text())
	case itemInbound:
		p.block("message:", it.Text())
	case itemSubagent:
		p.subagent(it)
	case itemLocalCmd:
		p.localCommandItem(it)
	case itemContext, state.ItemAPISystem:
		// Extra model context: not part of the conversation people read,
		// but for the note given with a "Yes", read as the user's words
		// (Claude Code 2.1.351's screen-reader mode: "you: <note>").
		var v struct {
			Text   string `json:"text"`
			Source string `json:"source"`
		}
		if it.Type == itemContext && json.Unmarshal(it.Content, &v) == nil && v.Source == "approval_note" {
			p.line("you:", v.Text)
		}
	default:
		switch {
		case it.Missing:
			p.line("warning:", "content unavailable")
		case strings.TrimSpace(it.Text()) != "":
			p.block(term.Sanitize(it.Type, term.Inline)+":", it.Text())
		}
	}
}

// block writes multi-line text: the label on the first line, the rest
// indented by two spaces.
func (p *Printer) block(label, text string) {
	lines := strings.Split(strings.TrimRight(term.Sanitize(text, term.Prose), "\n"), "\n")
	p.line(label, lines[0])
	for _, l := range lines[1:] {
		if strings.TrimSpace(l) == "" {
			continue // blank lines are noise for a screen reader
		}
		p.line("", "  "+l)
	}
}

func interactionTool(name string) bool {
	return name == "AskUserQuestion" || name == "ExitPlanMode"
}

// interactionHeader restates a question or plan seen only after it was
// resolved.
func (p *Printer) interactionHeader(in interaction) {
	if in.Kind == itemPlan {
		p.block("plan:", in.Plan)
		return
	}
	for _, q := range in.Questions {
		text := q.Question
		if q.Header != "" {
			text = q.Header + ": " + text
		}
		p.line("Question:", text)
	}
}

// interactionOutcome prints the answer once the interaction is resolved
// (by us or another client).
func (p *Printer) interactionOutcome(it *state.Item, in interaction) {
	if in.State == "PENDING" || in.State == "" {
		return
	}
	key := "outcome:" + it.ID
	if p.printed[key] {
		return
	}
	p.printed[key] = true
	switch in.State {
	case "CANCELLED", "EXPIRED":
		what := "question"
		if in.Kind == itemPlan {
			what = "plan"
		}
		verb := "declined"
		if in.State == "EXPIRED" {
			verb = "expired"
		}
		msg := what + " " + verb
		if in.Note != "" {
			msg += " (" + in.Note + ")"
		}
		p.line("status:", msg)
		return
	}
	if in.Kind == itemPlan {
		var a struct {
			Approved bool   `json:"approved"`
			NextMode string `json:"next_mode"`
			Feedback string `json:"feedback"`
		}
		_ = json.Unmarshal(in.Answer, &a)
		switch {
		case a.Approved:
			p.line("status:", "plan approved")
		case a.Feedback != "":
			p.line("status:", "plan rejected: "+a.Feedback)
		default:
			p.line("status:", "plan rejected")
		}
		return
	}
	var a struct {
		Answers map[string]json.RawMessage `json:"answers"`
	}
	_ = json.Unmarshal(in.Answer, &a)
	for _, q := range in.Questions {
		raw, ok := a.Answers[q.Question]
		if !ok {
			continue
		}
		name := q.Header
		if name == "" {
			name = q.Question
		}
		p.line("answer:", name+": "+answerText(raw))
	}
}

func answerText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		return strings.Join(list, ", ")
	}
	var other struct {
		Labels []string `json:"labels"`
		Other  string   `json:"other"`
	}
	if json.Unmarshal(raw, &other) == nil && other.Other != "" {
		return strings.Join(append(other.Labels, other.Other), ", ")
	}
	return string(raw)
}

func (p *Printer) userShell(it *state.Item) {
	var c struct {
		Command  string `json:"command"`
		Stdout   string `json:"stdout"`
		Stderr   string `json:"stderr"`
		ExitCode int    `json:"exit_code"`
		TimedOut bool   `json:"timed_out"`
	}
	_ = json.Unmarshal(it.Content, &c)
	p.line("shell:", "!"+term.Sanitize(c.Command, term.Inline))
	out := strings.TrimSpace(term.Sanitize(c.Stdout+c.Stderr, term.ToolOutput))
	switch {
	case c.TimedOut:
		p.line("tool error:", "timed out")
	case c.ExitCode != 0:
		msg := fmt.Sprintf("exit code %d", c.ExitCode)
		if out != "" {
			msg += ": " + firstLine(out)
		}
		p.line("tool error:", msg)
	default:
		p.line("result:", summarise(out))
	}
}

func (p *Printer) todos(it *state.Item) {
	var c struct {
		Todos []struct {
			Content    string `json:"content"`
			ActiveForm string `json:"active_form"`
			Status     string `json:"status"`
		} `json:"todos"`
	}
	_ = json.Unmarshal(it.Content, &c)
	done := 0
	for _, t := range c.Todos {
		if t.Status == "completed" {
			done++
		}
	}
	p.line("todos:", fmt.Sprintf("%d of %d done", done, len(c.Todos)))
	for _, t := range c.Todos {
		label, text := "pending:", t.Content
		switch t.Status {
		case "completed":
			label = "done:"
		case "in_progress":
			label = "in progress:"
			if t.ActiveForm != "" {
				text = t.ActiveForm
			}
		}
		p.line("  "+label, text)
	}
}

func (p *Printer) subagent(it *state.Item) {
	var c struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Status      string `json:"status"`
		Summary     string `json:"summary"`
		Text        string `json:"text"`
	}
	_ = json.Unmarshal(it.Content, &c)
	text := strings.TrimSpace(strings.Join(nonEmpty(c.Name, c.Description, c.Status), " · "))
	if text == "" {
		text = "sub-agent"
	}
	p.line("agent:", text)
	if body := firstNonEmpty(c.Summary, c.Text); body != "" {
		p.block("agent result:", body)
	}
}

func nonEmpty(ss ...string) []string {
	var out []string
	for _, s := range ss {
		if strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
	}
	return out
}

func firstNonEmpty(ss ...string) string {
	if v := nonEmpty(ss...); len(v) > 0 {
		return v[0]
	}
	return ""
}

// summarise is the one-line result: the first line and how many follow.
func summarise(out string) string {
	if out == "" {
		return "(no output)"
	}
	n := strings.Count(out, "\n")
	if n == 0 {
		return out
	}
	return fmt.Sprintf("%s (+%d lines)", firstLine(out), n)
}

// ---- tables ----

var tableSep = regexp.MustCompile(`^\s*\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?\s*$`)

func tableCells(l string) []string {
	l = strings.TrimSpace(l)
	l = strings.TrimPrefix(l, "|")
	l = strings.TrimSuffix(l, "|")
	cells := strings.Split(l, "|")
	for i := range cells {
		cells[i] = strings.TrimSpace(cells[i])
	}
	return cells
}

// plainMarkdown is a reply as Claude Code 2.1.351's screen reader mode
// reads it (live capture cc-2.1.351/probe-tui, D347-54): a heading says
// "heading level N: ", a quoted line "quoted: " (once per level), a link
// gives its address after its text ("docs (https://…)", the address
// alone when it is the text), inline code, bold and italic lose their
// marks, a code block its fences, and a table row reads
// "Header: value. Header: value." Lists, rules and the rest stay as
// written.
func plainMarkdown(md string) string {
	lines := strings.Split(md, "\n")
	var out []string
	fence := false
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if t := strings.TrimSpace(l); strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			fence = !fence
			continue
		}
		if fence {
			out = append(out, l)
			continue
		}
		if !strings.Contains(l, "|") || i+1 >= len(lines) || !tableSep.MatchString(lines[i+1]) {
			out = append(out, readLine(l))
			continue
		}
		head := tableCells(l)
		j := i + 2
		for ; j < len(lines) && strings.Contains(lines[j], "|") && strings.TrimSpace(lines[j]) != ""; j++ {
			cells := tableCells(lines[j])
			var parts []string
			for c, v := range cells {
				h := fmt.Sprintf("column %d", c+1)
				if c < len(head) && head[c] != "" {
					h = inlineText(head[c])
				}
				parts = append(parts, h+": "+inlineText(v)+".")
			}
			out = append(out, strings.Join(parts, " "))
		}
		i = j - 1
	}
	return strings.Join(out, "\n")
}

var (
	headingRE = regexp.MustCompile(`^ {0,3}(#{1,6})[ \t]+(.*?)(?:[ \t]+#+)?[ \t]*$`)
	quoteRE   = regexp.MustCompile(`^ {0,3}>[ ]?`)
	linkRE    = regexp.MustCompile(`\[([^\]]*)\]\(([^()\s]+)(?:\s+"[^"]*")?\)`)
	autoRE    = regexp.MustCompile(`<((?:https?|mailto|ftp):[^<>\s]+)>`)
	boldRE    = regexp.MustCompile(`\*\*([^*\n]+)\*\*|__([^_\n]+)__`)
	italRE    = regexp.MustCompile(`(^|[^*\w])\*([^*\s][^*\n]*?)\*`)
)

// readLine is one line outside code blocks and tables.
func readLine(l string) string {
	prefix := ""
	for {
		loc := quoteRE.FindStringIndex(l)
		if loc == nil {
			break
		}
		prefix += "quoted: "
		l = l[loc[1]:]
	}
	if m := headingRE.FindStringSubmatch(l); m != nil {
		return prefix + fmt.Sprintf("heading level %d: ", len(m[1])) + inlineText(m[2])
	}
	return prefix + inlineText(l)
}

// inlineText takes the marks off inline code, bold, italic and links.
// Code spans are kept as they are written.
func inlineText(s string) string {
	parts := strings.Split(s, "`")
	if len(parts)%2 == 0 {
		parts = []string{s} // an unclosed backtick: no code span
	}
	for i := range parts {
		if i%2 == 1 && len(parts) > 1 {
			continue // inside a code span
		}
		t := autoRE.ReplaceAllString(parts[i], "$1")
		t = linkRE.ReplaceAllStringFunc(t, func(m string) string {
			sub := linkRE.FindStringSubmatch(m)
			if sub[1] == sub[2] || sub[1] == "" {
				return sub[2]
			}
			return sub[1] + " (" + sub[2] + ")"
		})
		t = boldRE.ReplaceAllString(t, "$1$2")
		t = italRE.ReplaceAllString(t, "$1$2")
		parts[i] = t
	}
	return strings.Join(parts, "")
}

// ---- edits ----

// editLines describes an Edit call's change line by line. Line
// numbers are relative to the edited region (the daemon does not report
// the file position yet, as in the transcript's diff).
func editLines(args json.RawMessage) []string {
	var a struct {
		Old string `json:"old_string"`
		New string `json:"new_string"`
	}
	_ = json.Unmarshal(args, &a)
	if a.Old == "" && a.New == "" {
		return nil
	}
	split := func(s string) []string {
		s = strings.TrimRight(term.Sanitize(s, term.Prose), "\n")
		if s == "" {
			return nil
		}
		return strings.Split(s, "\n")
	}
	oldL, newL := split(a.Old), split(a.New)
	pre := 0
	for pre < len(oldL) && pre < len(newL) && oldL[pre] == newL[pre] {
		pre++
	}
	suf := 0
	for suf < len(oldL)-pre && suf < len(newL)-pre && oldL[len(oldL)-1-suf] == newL[len(newL)-1-suf] {
		suf++
	}
	var out []string
	const most = 40
	for k := pre; k < len(oldL)-suf; k++ {
		out = append(out, fmt.Sprintf("removed line %d: %s", k+1, oldL[k]))
	}
	for k := pre; k < len(newL)-suf; k++ {
		out = append(out, fmt.Sprintf("added line %d: %s", k+1, newL[k]))
	}
	if len(out) > most {
		n := len(out) - most
		out = append(out[:most], fmt.Sprintf("… %d more changed lines", n))
	}
	return out
}

// elicitationOutcome says how an MCP input request ended (nothing while
// it waits: the prompt speaks for it).
func (p *Printer) elicitationOutcome(s *state.Session, it *state.Item) {
	in := state.InteractionOfItem(s, it)
	if in == nil || in.Pending() {
		delete(p.printed, it.ID) // printed once it is resolved
		return
	}
	var pl elicitPayload
	_ = json.Unmarshal(in.Payload, &pl)
	var ans struct {
		Action  string         `json:"action"`
		Content map[string]any `json:"content"`
	}
	_ = json.Unmarshal(in.Answer, &ans)
	head := "MCP server \"" + term.Sanitize(pl.Server, term.Inline) + "\" requested input: "
	if pl.Purpose == "sign_in" {
		head = "Sign in to \"" + term.Sanitize(pl.Server, term.Inline) + "\": "
	}
	switch {
	case in.State == state.InteractionAnswered && ans.Action == "accept":
		var parts []string
		for _, f := range parseForm(pl.Schema) {
			if v, ok := ans.Content[f.name]; ok {
				parts = append(parts, f.label()+": "+f.show(v))
			}
		}
		out := "accepted"
		if len(parts) > 0 {
			out += " (" + strings.Join(parts, "; ") + ")"
		}
		p.line("MCP input:", head+out)
	case in.State == state.InteractionAnswered:
		p.line("MCP input:", head+"declined")
	case in.State == state.InteractionExpired:
		p.line("MCP input:", head+"nobody answered in time")
	default:
		p.line("MCP input:", head+"cancelled")
	}
}
