package dialogs

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// MCP elicitation pane (EXT-10, docs/protocol/interactions.md
// "Elicitation"): an MCP server asks for input while one of its tools
// runs. Claude Code's dialog: the title `MCP server “name” requests your
// input`, the server's message, one row per form field (`❯` on the
// focused row; `*` a required field not set, `✔` a set field, `⚠` an
// invalid one; `label: value` or `not set`), then the ` Accept ` and
// ` Decline` buttons. Esc cancels.

// Elicitation actions sent with ElicitationAnswerIntent.
const (
	ElicitAccept  = "accept"
	ElicitDecline = "decline"
)

// ElicitationAnswerIntent answers an elicitation (interaction.answer
// {action, content}).
type ElicitationAnswerIntent struct {
	InteractionID string
	Action        string
	Content       map[string]any
}

// ElicitationOptions configure the pane.
type ElicitationOptions struct {
	ClientID  string
	CanAnswer bool   // controller role
	Role      string // shown when the role cannot answer
}

// ElicitationID is the dialog id for an elicitation interaction.
func ElicitationID(interactionID string) string { return "elicitation:" + interactionID }

// elicitField is one form field of the requested schema.
type elicitField struct {
	name, title, desc, typ, format string
	required                       bool
	enum, enumNames                []string
	multi                          bool // array of enum values
	min, max                       *float64
	minLen, maxLen                 *int
	minItems, maxItems             *int

	// value
	set    bool
	text   string       // string, number, integer
	on     bool         // boolean
	choice int          // enum
	picks  map[int]bool // multi
	err    string
}

func (f *elicitField) label() string {
	if f.title != "" {
		return f.title
	}
	return f.name
}

func (f *elicitField) isText() bool {
	return f.enum == nil && (f.typ == "string" || f.typ == "number" || f.typ == "integer")
}

func (f *elicitField) optionLabel(i int) string {
	if i < len(f.enumNames) && f.enumNames[i] != "" {
		return f.enumNames[i]
	}
	return f.enum[i]
}

// ElicitationPane is the MCP input pane.
type ElicitationPane struct {
	id, iid string
	o       ElicitationOptions
	server  string
	message string
	fields  []*elicitField
	cursor  int  // field index; len(fields) Accept, len(fields)+1 Decline
	open    bool // the focused enum field is expanded
	sub     int  // cursor in the expanded list
	sent    bool
	bad     bool // the schema could not be shown
	// url is the page of a url-mode request ("" in form mode).
	url string
	// signIn: sxh's request to sign in to the server a tool call needs
	// (purpose sign_in, Claude Code 2.1.349 D349-03). Its words are
	// Claude Code 2.1.351's; the layout is inferred from its string
	// table, not captured: the title `Sign in to "<server>"`, the
	// question, and the advice for a browser that does not open; the
	// page's address is not shown (/mcp's sign-in screen shows it).
	signIn bool
	// confirm: the question after the browser step of a sign-in that
	// Claude started (signin_confirm.go); origin is its "server:" row.
	confirm bool
	origin  string
}

// SignInAdvice is the sign-in prompt's line for a browser that does not
// open (Claude Code 2.1.351).
const SignInAdvice = "If it doesn't open, run /mcp to sign back in; its sign-in screen shows the link."

// ElicitationOpenURLIntent asks the app to open the page of a url-mode
// elicitation the user accepted.
type ElicitationOpenURLIntent struct {
	Server, URL string
	// SignIn: the page is the server's sign-in page (no waiting line:
	// the prompt's own advice covers a browser that does not open).
	SignIn bool
}

// NewElicitation builds the pane for a pending elicitation interaction.
func NewElicitation(in *state.Interaction, o ElicitationOptions) *ElicitationPane {
	var p struct {
		Server          string          `json:"server"`
		Message         string          `json:"message"`
		RequestedSchema json.RawMessage `json:"requested_schema"`
		Mode            string          `json:"mode"`
		URL             string          `json:"url"`
		Purpose         string          `json:"purpose"`
		Tool            string          `json:"tool"`
	}
	_ = json.Unmarshal(in.Payload, &p)
	e := &ElicitationPane{id: ElicitationID(in.ID), iid: in.ID, o: o, server: p.Server, message: p.Message}
	if p.Mode == "url" {
		e.url, e.signIn = p.URL, p.Purpose == "sign_in"
		return e
	}
	fields, err := parseElicitSchema(p.RequestedSchema)
	e.fields, e.bad = fields, err != nil
	if len(e.fields) == 0 {
		e.cursor = 0 // Accept
	}
	if err == nil && SignInConfirm(p.Purpose, p.Mode, p.Tool, len(fields)) {
		// No is selected: Enter alone connects nothing.
		e.confirm, e.cursor = true, e.decline()
		e.origin = signInOrigin(p.RequestedSchema)
	}
	return e
}

// parseElicitSchema reads the flat form schema, in the server's order.
func parseElicitSchema(raw json.RawMessage) ([]*elicitField, error) {
	var s struct {
		Properties json.RawMessage `json:"properties"`
		Required   []string        `json:"required"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, err
	}
	required := map[string]bool{}
	for _, r := range s.Required {
		required[r] = true
	}
	order, props, err := orderedProps(s.Properties)
	if err != nil {
		return nil, err
	}
	var out []*elicitField
	for _, name := range order {
		var d struct {
			Type        string            `json:"type"`
			Title       string            `json:"title"`
			Description string            `json:"description"`
			Format      string            `json:"format"`
			Enum        []string          `json:"enum"`
			EnumNames   []string          `json:"enumNames"`
			OneOf       []json.RawMessage `json:"oneOf"`
			Minimum     *float64          `json:"minimum"`
			Maximum     *float64          `json:"maximum"`
			MinLength   *int              `json:"minLength"`
			MaxLength   *int              `json:"maxLength"`
			MinItems    *int              `json:"minItems"`
			MaxItems    *int              `json:"maxItems"`
			Default     json.RawMessage   `json:"default"`
			Items       struct {
				Enum  []string          `json:"enum"`
				AnyOf []json.RawMessage `json:"anyOf"`
				OneOf []json.RawMessage `json:"oneOf"`
			} `json:"items"`
		}
		if err := json.Unmarshal(props[name], &d); err != nil {
			return nil, err
		}
		f := &elicitField{name: name, title: d.Title, desc: d.Description, typ: d.Type, format: d.Format,
			required: required[name], min: d.Minimum, max: d.Maximum, minLen: d.MinLength, maxLen: d.MaxLength,
			minItems: d.MinItems, maxItems: d.MaxItems, picks: map[int]bool{}}
		f.enum, f.enumNames = d.Enum, d.EnumNames
		if f.enum == nil && len(d.OneOf) > 0 {
			f.enum, f.enumNames = constTitles(d.OneOf)
		}
		if d.Type == "array" {
			f.multi = true
			f.enum = d.Items.Enum
			if f.enum == nil {
				f.enum, f.enumNames = constTitles(append(d.Items.AnyOf, d.Items.OneOf...))
			}
		}
		f.applyDefault(d.Default)
		out = append(out, f)
	}
	return out, nil
}

// constTitles reads [{const, title}] choices.
func constTitles(list []json.RawMessage) (values, titles []string) {
	for _, raw := range list {
		var c struct {
			Const string `json:"const"`
			Title string `json:"title"`
		}
		if json.Unmarshal(raw, &c) == nil && c.Const != "" {
			values = append(values, c.Const)
			titles = append(titles, c.Title)
		}
	}
	return values, titles
}

func (f *elicitField) applyDefault(raw json.RawMessage) {
	if len(raw) == 0 || string(raw) == "null" {
		return
	}
	switch {
	case f.multi:
		var l []string
		if json.Unmarshal(raw, &l) == nil {
			for _, v := range l {
				for i, e := range f.enum {
					if e == v {
						f.picks[i] = true
					}
				}
			}
			f.set = len(f.picks) > 0
		}
	case f.enum != nil:
		var v string
		if json.Unmarshal(raw, &v) == nil {
			for i, e := range f.enum {
				if e == v {
					f.choice, f.set = i, true
				}
			}
		}
	case f.typ == "boolean":
		if json.Unmarshal(raw, &f.on) == nil {
			f.set = true
		}
	case f.typ == "string":
		if json.Unmarshal(raw, &f.text) == nil {
			f.set = f.text != ""
		}
	default:
		var n json.Number
		if json.Unmarshal(raw, &n) == nil {
			f.text, f.set = n.String(), true
		}
	}
}

// orderedProps decodes an object keeping its key order.
func orderedProps(raw json.RawMessage) ([]string, map[string]json.RawMessage, error) {
	props := map[string]json.RawMessage{}
	if len(raw) == 0 {
		return nil, props, nil
	}
	if err := json.Unmarshal(raw, &props); err != nil {
		return nil, nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.Token(); err != nil {
		return nil, nil, err
	}
	var order []string
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, nil, err
		}
		k, _ := tok.(string)
		order = append(order, k)
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return nil, nil, err
		}
	}
	return order, props, nil
}

// Failed re-enables input after a failed answer.
func (p *ElicitationPane) Failed() { p.sent = false }

func (p *ElicitationPane) ID() string           { return p.id }
func (p *ElicitationPane) Placement() Placement { return Pane }
func (p *ElicitationPane) Modal() bool          { return true }
func (p *ElicitationPane) Contexts() []keymap.Context {
	return []keymap.Context{keymap.Tabs, keymap.Select}
}

func (p *ElicitationPane) disabled(env Env) bool {
	return p.sent || !p.o.CanAnswer || env.Session == nil || env.Session.Conn().State != state.ConnConnected
}

func (p *ElicitationPane) accept() int  { return len(p.fields) }
func (p *ElicitationPane) decline() int { return len(p.fields) + 1 }

func (p *ElicitationPane) field() *elicitField {
	if p.cursor < len(p.fields) {
		return p.fields[p.cursor]
	}
	return nil
}

// typing reports whether a key bound to an action is text for the
// focused text field (j, k, digits).
func (p *ElicitationPane) typing(a keymap.Action, key string) bool {
	f := p.field()
	if f == nil || !f.isText() {
		return false
	}
	switch a {
	case keymap.SelectChoose:
		return true
	case keymap.SelectPrev, keymap.SelectNext:
		return key != "up" && key != "down"
	}
	return false
}

func (p *ElicitationPane) move(d int) {
	if p.open {
		f := p.field()
		p.sub = (p.sub + d + len(f.enum)) % len(f.enum)
		return
	}
	n := len(p.fields) + 2
	p.cursor = (p.cursor + d + n) % n
}

// expand opens the focused enum field's choices.
func (p *ElicitationPane) expand() {
	f := p.field()
	if f == nil || f.enum == nil || len(f.enum) == 0 {
		return
	}
	p.open = true
	p.sub = 0
	if f.set && !f.multi {
		p.sub = f.choice
	}
}

// choose applies Enter or Space in the expanded list.
func (p *ElicitationPane) choose() {
	f := p.field()
	f.err = ""
	if f.multi {
		f.picks[p.sub] = !f.picks[p.sub]
		if !f.picks[p.sub] {
			delete(f.picks, p.sub)
		}
		f.set = len(f.picks) > 0
		return
	}
	f.choice, f.set = p.sub, true
	p.open = false
}

// HandleAction implements Dialog.
func (p *ElicitationPane) HandleAction(env Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if a == keymap.SelectCancel {
		if p.open {
			p.open = false
			return true, nil
		}
		if !p.o.CanAnswer {
			return true, Close(p.id, "")
		}
		if p.disabled(env) {
			return true, nil
		}
		p.sent = true
		return true, intent(InteractionCancelIntent{InteractionID: p.iid, Kind: state.KindElicitation, Reason: "user cancelled the MCP input request"})
	}
	if p.disabled(env) {
		return true, nil
	}
	if p.typing(a, key) {
		return false, nil
	}
	if p.confirm && (key == "1" || key == "2") {
		// The card's numbers: 1 is Yes, 2 is No.
		p.cursor = p.accept() + int(key[0]-'1')
		a = keymap.SelectAccept
	}
	f := p.field()
	switch a {
	case keymap.SelectPrev:
		p.move(-1)
	case keymap.SelectNext:
		p.move(1)
	case keymap.TabsNext:
		switch {
		case p.cursor == p.accept():
			p.cursor = p.decline()
		case f != nil && !p.open:
			p.expand()
		}
	case keymap.TabsPrev:
		switch {
		case p.cursor == p.decline():
			p.cursor = p.accept()
		case p.open:
			p.open = false
		}
	case keymap.SelectAccept:
		switch {
		case p.cursor == p.accept():
			return true, p.submit()
		case p.cursor == p.decline():
			p.sent = true
			return true, intent(ElicitationAnswerIntent{InteractionID: p.iid, Action: ElicitDecline})
		case p.open:
			p.choose()
		case f.typ == "boolean":
			p.toggle(f)
		case f.enum != nil:
			p.expand()
		default:
			p.move(1)
		}
	default:
		return false, nil
	}
	return true, nil
}

func (p *ElicitationPane) toggle(f *elicitField) {
	f.on = !f.on || !f.set
	f.set, f.err = true, ""
}

// HandleKey implements Dialog: text for text fields, Space toggles,
// Backspace deletes or unsets.
func (p *ElicitationPane) HandleKey(env Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	if p.disabled(env) {
		return false, nil
	}
	f := p.field()
	if f == nil {
		return false, nil
	}
	switch msg.String() {
	case "space":
		switch {
		case p.open:
			p.choose()
		case f.isText():
			p.typeText(f, " ")
		case f.typ == "boolean":
			p.toggle(f)
		case f.enum != nil:
			p.expand()
		}
		return true, nil
	case "backspace":
		f.err = ""
		if f.isText() && f.text != "" {
			r := []rune(f.text)
			f.text = string(r[:len(r)-1])
			f.set = f.text != ""
			return true, nil
		}
		f.set, f.text, f.on, f.picks = false, "", false, map[int]bool{}
		return true, nil
	}
	if f.isText() && msg.Text != "" {
		p.typeText(f, msg.Text)
		return true, nil
	}
	return false, nil
}

func (p *ElicitationPane) typeText(f *elicitField, s string) {
	f.text += term.Sanitize(s, term.Inline)
	f.set, f.err = f.text != "", ""
}

// Paste adds pasted text to the focused text field.
func (p *ElicitationPane) Paste(text string) bool {
	f := p.field()
	if f == nil || !f.isText() || p.sent {
		return false
	}
	p.typeText(f, text)
	return true
}

// validate checks every field; it returns the first invalid index or -1.
func (p *ElicitationPane) validate() int {
	first := -1
	for i, f := range p.fields {
		f.err = f.check()
		if f.err != "" && first < 0 {
			first = i
		}
	}
	return first
}

func (f *elicitField) check() string {
	if !f.set {
		if f.required {
			return "This field is required"
		}
		return ""
	}
	switch {
	case f.multi:
		n := len(f.picks)
		if f.minItems != nil && n < *f.minItems {
			return fmt.Sprintf("Select at least %d items", *f.minItems)
		}
		if f.maxItems != nil && n > *f.maxItems {
			return fmt.Sprintf("Select at most %d items", *f.maxItems)
		}
	case f.typ == "number" || f.typ == "integer":
		v, err := strconv.ParseFloat(strings.TrimSpace(f.text), 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return "Enter a number"
		}
		if f.typ == "integer" && v != math.Trunc(v) {
			return "Enter a whole number"
		}
		if f.min != nil && v < *f.min {
			return "Must be at least " + strconv.FormatFloat(*f.min, 'f', -1, 64)
		}
		if f.max != nil && v > *f.max {
			return "Must be at most " + strconv.FormatFloat(*f.max, 'f', -1, 64)
		}
	case f.isText():
		n := len([]rune(f.text))
		if f.minLen != nil && n < *f.minLen {
			return fmt.Sprintf("Must be at least %d characters", *f.minLen)
		}
		if f.maxLen != nil && n > *f.maxLen {
			return fmt.Sprintf("Must be at most %d characters", *f.maxLen)
		}
		if f.format == "email" && !strings.Contains(f.text, "@") {
			return "Enter a valid email address"
		}
	}
	return ""
}

// value is the field's JSON value.
func (f *elicitField) value() any {
	switch {
	case f.multi:
		out := []string{}
		for i, e := range f.enum {
			if f.picks[i] {
				out = append(out, e)
			}
		}
		return out
	case f.enum != nil:
		return f.enum[f.choice]
	case f.typ == "boolean":
		return f.on
	case f.typ == "number" || f.typ == "integer":
		v, _ := strconv.ParseFloat(strings.TrimSpace(f.text), 64)
		if f.typ == "integer" {
			return int64(v)
		}
		return v
	}
	return f.text
}

func (p *ElicitationPane) submit() tea.Cmd {
	if i := p.validate(); i >= 0 {
		p.cursor = i
		return nil
	}
	content := map[string]any{}
	for _, f := range p.fields {
		if f.set {
			content[f.name] = f.value()
		}
	}
	p.sent = true
	if p.url != "" {
		return tea.Batch(
			intent(ElicitationOpenURLIntent{Server: p.server, URL: p.url, SignIn: p.signIn}),
			intent(ElicitationAnswerIntent{InteractionID: p.iid, Action: ElicitAccept}),
		)
	}
	return intent(ElicitationAnswerIntent{InteractionID: p.iid, Action: ElicitAccept, Content: content})
}

// Sync closes the pane once the request is resolved.
func (p *ElicitationPane) Sync(env Env, ch state.Change) tea.Cmd {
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
	if p.confirm {
		return Close(p.id, "") // the transcript's notice row says how it ended
	}
	return Close(p.id, interactionToast(in, p.o.ClientID, "MCP input request"))
}

// Height implements Dialog.
func (p *ElicitationPane) Height(env Env, w int) int { return len(p.View(env, w, 1<<20)) }

// display is the field's value as shown in its row.
func (f *elicitField) display(g *term.GlyphSet) string {
	switch {
	case f.multi:
		var l []string
		for i := range f.enum {
			if f.picks[i] {
				l = append(l, f.optionLabel(i))
			}
		}
		return strings.Join(l, ", ")
	case f.enum != nil:
		return f.optionLabel(f.choice)
	case f.typ == "boolean":
		if f.on {
			return "[" + g.Check + "]"
		}
		return "[ ]"
	}
	return f.text
}

// View implements Dialog.
func (p *ElicitationPane) View(env Env, w, h int) []string {
	if p.confirm {
		return p.viewSignInConfirm(env, w, h)
	}
	th, g := env.Theme, env.Glyphs
	title := "MCP server “" + term.Sanitize(p.server, term.Inline) + "” requests your input"
	switch {
	case p.signIn:
		title = `Sign in to "` + term.Sanitize(p.server, term.Inline) + `"`
	case p.url != "":
		title = "MCP server “" + term.Sanitize(p.server, term.Inline) + "” wants to open a URL"
	}
	head := []string{" " + th.RenderMerged(term.Truncate(title, w-2), theme.Suggestion, theme.TextStrong)}
	if msg := strings.TrimSpace(term.Sanitize(p.message, term.Prose)); msg != "" {
		head = append(head, Indent(msg, w, 1)...)
	}
	if p.signIn {
		head = append(head, "")
		for _, l := range Indent(SignInAdvice, w, 1) {
			head = append(head, th.Render(theme.Subtle, l))
		}
	} else if p.url != "" {
		// The whole URL, wrapped: the user reviews it before accepting.
		head = append(head, "")
		head = append(head, Indent(term.Sanitize(p.url, term.Inline), w, 1)...)
	}
	head = append(head, "")
	var rows []string
	inert := !p.o.CanAnswer
	if p.bad {
		rows = append(rows, " "+th.Render(theme.Warning, term.Truncate(g.Warning+" The server's form cannot be shown; Decline or Esc", w-2)))
	}
	for i, f := range p.fields {
		focused := i == p.cursor && !inert
		ptr := "  "
		if focused {
			ptr = th.Render(theme.Suggestion, g.Prompt) + " "
		}
		mark := " "
		switch {
		case f.err != "":
			mark = th.Render(theme.Warning, g.Warning)
		case f.set:
			mark = th.Render(theme.Success, g.Check)
		case f.required:
			mark = th.Render(theme.Error, "*")
		}
		label := term.Sanitize(f.label(), term.Inline) + ": "
		var val string
		switch {
		case f.set:
			val = term.Sanitize(f.display(g), term.Inline)
			if focused && f.isText() {
				val += "▏"
			}
		case focused && f.isText():
			val = "▏" + th.Render(theme.Subtle, "Type something…")
		default:
			val = th.Render(theme.Subtle, "not set")
		}
		line := ptr + mark + " "
		if focused {
			line += th.Render(theme.Suggestion, label)
		} else {
			line += label
		}
		rows = append(rows, " "+term.Truncate(line+val, w-1))
		if f.desc != "" {
			for _, l := range term.WrapIndent(term.Sanitize(f.desc, term.Inline), w, "     ", "     ") {
				rows = append(rows, th.Render(theme.Subtle, l))
			}
		}
		if f.err != "" {
			rows = append(rows, "     "+th.Render(theme.Warning, term.Truncate(f.err, w-5)))
		}
		if focused && p.open {
			for j := range f.enum {
				sp := "  "
				if j == p.sub {
					sp = th.Render(theme.Suggestion, g.Prompt) + " "
				}
				var box string
				switch {
				case f.multi && f.picks[j]:
					box = "[" + g.Check + "] "
				case f.multi:
					box = "[ ] "
				case f.set && f.choice == j:
					box = g.RadioOn + " "
				default:
					box = g.RadioOff + " "
				}
				rows = append(rows, "     "+sp+term.Truncate(box+term.Sanitize(f.optionLabel(j), term.Inline), w-10))
			}
		}
	}
	rows = append(rows, "", " "+p.button(env, "Accept", p.cursor == p.accept(), theme.Success)+"  "+p.button(env, "Decline", p.cursor == p.decline(), theme.Error))
	f := Frame{RuleTok: theme.Suggestion, Margin: 1, Hint: term.Truncate(p.hint(env), w-1)}
	if h > 0 {
		if room := h - f.Height(0) - len(rows); len(head) > room {
			head = head[:max(room, 1)]
		}
	}
	return f.Render(env, append(head, rows...), w, h)
}

func (p *ElicitationPane) button(env Env, label string, focused bool, tok theme.Token) string {
	th, g := env.Theme, env.Glyphs
	if focused && p.o.CanAnswer {
		return th.Render(theme.Suggestion, g.Prompt) + " " + th.RenderMerged(label, tok, theme.TextStrong)
	}
	return "  " + th.Render(tok, label)
}

func (p *ElicitationPane) hint(env Env) string {
	switch {
	case !p.o.CanAnswer:
		return "Waiting for a controller · you are attached as " + nonEmptyStr(p.o.Role, "observer")
	case env.Session != nil && env.Session.Conn().State != state.ConnConnected:
		return "Answers are disabled while disconnected from sxh-daemon"
	case p.sent:
		return "Sending answer…"
	}
	if p.confirm {
		return "esc to cancel" // Claude Code's card
	}
	parts := []string{"enter to confirm", "↑/↓ to navigate"}
	if f := p.field(); f != nil {
		switch {
		case p.open && f.multi:
			parts = []string{"space to toggle", "↑/↓ to navigate", "← to close"}
		case p.open:
			parts = []string{"enter to select", "↑/↓ to navigate", "← to close"}
		case f.typ == "boolean":
			parts = append(parts, "space to toggle")
		case f.enum != nil:
			parts = append(parts, "→ to expand")
		}
		if f.set && !p.open {
			parts = append(parts, "backspace to unset")
		}
	}
	return strings.Join(append(parts, "esc to cancel"), " · ")
}

// ElicitationSummary renders an accepted form for the transcript:
// `label: value` pairs in the schema's order.
func ElicitationSummary(payload json.RawMessage, content map[string]json.RawMessage) string {
	var p struct {
		RequestedSchema json.RawMessage `json:"requested_schema"`
	}
	_ = json.Unmarshal(payload, &p)
	fields, _ := parseElicitSchema(p.RequestedSchema)
	var parts []string
	seen := map[string]bool{}
	add := func(label string, raw json.RawMessage) {
		var v any
		if json.Unmarshal(raw, &v) != nil {
			return
		}
		var s string
		switch x := v.(type) {
		case string:
			s = x
		case []any:
			var l []string
			for _, e := range x {
				l = append(l, fmt.Sprint(e))
			}
			s = strings.Join(l, ", ")
		case bool:
			s = "no"
			if x {
				s = "yes"
			}
		default:
			s = fmt.Sprint(x)
		}
		parts = append(parts, label+": "+s)
	}
	for _, f := range fields {
		if raw, ok := content[f.name]; ok {
			seen[f.name] = true
			add(f.label(), raw)
		}
	}
	var rest []string
	for k := range content {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	for _, k := range rest {
		add(k, content[k])
	}
	return strings.Join(parts, ", ")
}
