package linear

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// MCP input requests in linear mode (D345-29, owner decision OWN-034:
// linear mode follows Claude Code's screen-reader mode, where MCP
// questions and forms say what is selected). The form of an MCP server
// (interaction kind "elicitation", docs/protocol/interactions.md) is
// asked one field per line; every answer is read back ("Selected: …"),
// and the whole form once more before it is sent:
//
//	MCP input: MCP server "tracker" requests your input
//	  Which ticket?
//	Field 1 of 2: Title (required)
//	  Type the value and Enter. 0 declines the request.
//	…
//	Review: Title: Fix login; Priority: High
//	  1. Accept
//	  2. Decline
//
// A URL request prints the address and asks the same two choices.

// elicitPayload is the payload of an elicitation.
type elicitPayload struct {
	Server string          `json:"server"`
	Msg    string          `json:"message"`
	Mode   string          `json:"mode"`
	URL    string          `json:"url"`
	Schema json.RawMessage `json:"requested_schema"`
	// Purpose "sign_in": sxh's sign-in prompt at a tool call (Claude
	// Code 2.1.349, D349-03).
	Purpose string `json:"purpose"`
}

// field is one property of the requested form.
type field struct {
	name, title, desc, typ string
	required               bool
	enum, enumNames        []string
	multi                  bool
	def                    any // the schema's default (nil = none)
}

func (f *field) label() string {
	if f.title != "" {
		return term.Sanitize(f.title, term.Inline)
	}
	return term.Sanitize(f.name, term.Inline)
}

func (f *field) option(i int) string {
	if i < len(f.enumNames) && f.enumNames[i] != "" {
		return term.Sanitize(f.enumNames[i], term.Inline)
	}
	return term.Sanitize(f.enum[i], term.Inline)
}

// elicitation is the state of the form being answered.
type elicitation struct {
	p      elicitPayload
	fields []*field
	i      int            // the field being asked; len(fields): the review
	values map[string]any // answers so far
}

// orderedKeys reads a JSON object's keys in the order they were written.
func orderedKeys(raw json.RawMessage) ([]string, map[string]json.RawMessage) {
	props := map[string]json.RawMessage{}
	if json.Unmarshal(raw, &props) != nil {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	var order []string
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, nil
	}
	for dec.More() {
		t, err := dec.Token()
		k, ok := t.(string)
		if err != nil || !ok {
			break
		}
		order = append(order, k)
		var skip json.RawMessage
		if dec.Decode(&skip) != nil {
			break
		}
	}
	return order, props
}

func constTitles(list []json.RawMessage) (values, titles []string) {
	for _, raw := range list {
		var c struct {
			Const string `json:"const"`
			Title string `json:"title"`
		}
		if json.Unmarshal(raw, &c) == nil && c.Const != "" {
			values, titles = append(values, c.Const), append(titles, c.Title)
		}
	}
	return values, titles
}

func parseForm(raw json.RawMessage) []*field {
	var s struct {
		Properties json.RawMessage `json:"properties"`
		Required   []string        `json:"required"`
	}
	if json.Unmarshal(raw, &s) != nil {
		return nil
	}
	req := map[string]bool{}
	for _, r := range s.Required {
		req[r] = true
	}
	order, props := orderedKeys(s.Properties)
	var out []*field
	for _, name := range order {
		var d struct {
			Type        string            `json:"type"`
			Title       string            `json:"title"`
			Description string            `json:"description"`
			Enum        []string          `json:"enum"`
			EnumNames   []string          `json:"enumNames"`
			OneOf       []json.RawMessage `json:"oneOf"`
			Default     any               `json:"default"`
			Items       struct {
				Enum  []string          `json:"enum"`
				AnyOf []json.RawMessage `json:"anyOf"`
				OneOf []json.RawMessage `json:"oneOf"`
			} `json:"items"`
		}
		if json.Unmarshal(props[name], &d) != nil {
			continue
		}
		f := &field{name: name, title: d.Title, desc: d.Description, typ: d.Type, required: req[name],
			enum: d.Enum, enumNames: d.EnumNames, def: d.Default}
		if f.enum == nil && len(d.OneOf) > 0 {
			f.enum, f.enumNames = constTitles(d.OneOf)
		}
		if d.Type == "array" {
			f.multi = true
			if f.enum = d.Items.Enum; f.enum == nil {
				f.enum, f.enumNames = constTitles(append(d.Items.AnyOf, d.Items.OneOf...))
			}
		}
		out = append(out, f)
	}
	return out
}

// pendingElicitation is the oldest MCP input request waiting in s.
func pendingElicitation(s *state.Session) *state.Interaction {
	for _, in := range state.PendingInteractions(s) {
		if in.Kind == state.KindElicitation {
			return in
		}
	}
	return nil
}

func newElicitation(in *state.Interaction) *elicitation {
	e := &elicitation{values: map[string]any{}}
	_ = json.Unmarshal(in.Payload, &e.p)
	if e.p.Mode != "url" {
		e.fields = parseForm(e.p.Schema)
	}
	return e
}

// show renders one value as it is read back.
func (f *field) show(v any) string {
	switch x := v.(type) {
	case nil:
		return "(empty)"
	case bool:
		if x {
			return "yes"
		}
		return "no"
	case string:
		for i, e := range f.enum {
			if e == x {
				return f.option(i)
			}
		}
		return term.Sanitize(x, term.Inline)
	case []string:
		var out []string
		for _, s := range x {
			out = append(out, f.show(s))
		}
		if len(out) == 0 {
			return "(none)"
		}
		return strings.Join(out, ", ")
	case []any:
		var out []string
		for _, s := range x {
			out = append(out, f.show(s))
		}
		return strings.Join(out, ", ")
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return term.Sanitize(fmt.Sprint(v), term.Inline)
}

func (p *Printer) printElicitation() {
	e := p.ask.elicit
	if e.p.Purpose == "sign_in" {
		// Claude Code 2.1.351's words; this mode prints the page, with
		// its sentence for a page that does not open by itself.
		p.line("MCP input:", "Sign in to \""+term.Sanitize(e.p.Server, term.Inline)+"\"")
		p.line("", "  "+term.Sanitize(e.p.Msg, term.Inline))
		p.line("", "  If it doesn't open, use this link to the server's sign-in page: "+term.Sanitize(e.p.URL, term.Inline))
		p.menu([]string{"Accept (I am opening it)", "Decline"})
		p.line("", "Type 1-2 and Enter.")
		return
	}
	p.line("MCP input:", "MCP server \""+term.Sanitize(e.p.Server, term.Inline)+"\" requests your input")
	for _, l := range strings.Split(strings.TrimSpace(term.Sanitize(e.p.Msg, term.Prose)), "\n") {
		if l != "" {
			p.line("", "  "+l)
		}
	}
	if e.p.Mode == "url" {
		p.line("", "  Open this address in a browser: "+term.Sanitize(e.p.URL, term.Inline))
		p.menu([]string{"Accept (I am opening it)", "Decline"})
		p.line("", "Type 1-2 and Enter.")
		return
	}
	p.printField()
}

// printField asks the current field, or shows the review after the last.
func (p *Printer) printField() {
	e := p.ask.elicit
	if e.i >= len(e.fields) {
		var parts []string
		for _, f := range e.fields {
			if v, ok := e.values[f.name]; ok {
				parts = append(parts, f.label()+": "+f.show(v))
			}
		}
		review := "nothing entered"
		if len(parts) > 0 {
			review = strings.Join(parts, "; ")
		}
		p.line("Review:", review)
		p.menu([]string{"Accept", "Decline"})
		p.line("", "Type 1-2 and Enter.")
		return
	}
	f := e.fields[e.i]
	text := f.label()
	if f.required {
		text += " (required)"
	}
	if f.desc != "" {
		text += " - " + term.Sanitize(f.desc, term.Inline)
	}
	p.line(fmt.Sprintf("Field %d of %d:", e.i+1, len(e.fields)), text)
	empty := "Enter alone skips it."
	switch {
	case f.def != nil:
		empty = "Enter alone keeps " + f.show(f.def) + "."
	case f.required:
		empty = ""
	}
	var how string
	switch {
	case len(f.enum) > 0:
		opts := make([]string, len(f.enum))
		for i := range f.enum {
			opts[i] = f.option(i)
		}
		p.menu(opts)
		how = fmt.Sprintf("Type 1-%d and Enter.", len(opts))
		if f.multi {
			how = fmt.Sprintf("Type one or more of 1-%d separated by commas, and Enter.", len(opts))
		}
	case f.typ == "boolean":
		how = "Type y or n and Enter."
	case f.typ == "number" || f.typ == "integer":
		how = "Type a number and Enter."
	default:
		how = "Type the value and Enter."
	}
	p.line("", strings.Join(nonEmpty(how, empty, "0 declines the request."), " "))
}

// inputElicitation takes one typed line for the form.
func (p *Printer) inputElicitation(line string) *Reply {
	ask := p.ask
	e := ask.elicit
	decline := &Reply{Kind: ReplyAnswer, ID: ask.in.ID, Answer: map[string]any{"action": "decline"}}
	if e.p.Mode == "url" || e.i >= len(e.fields) {
		switch strings.ToLower(line) {
		case "1", "y", "yes":
			ans := map[string]any{"action": "accept"}
			if e.p.Mode != "url" {
				ans["content"] = e.values
			}
			return &Reply{Kind: ReplyAnswer, ID: ask.in.ID, Answer: ans}
		case "2", "n", "no", "0":
			return decline
		case "":
			p.nothingChosen(2)
			return nil
		}
		p.invalid(2)
		return nil
	}
	f := e.fields[e.i]
	isChoice := len(f.enum) > 0
	// 0 declines, except where 0 is a value (a number field).
	if line == "0" && f.typ != "number" && f.typ != "integer" {
		return decline
	}
	var val any
	switch {
	case line == "":
		switch {
		case f.def != nil:
			val = f.def
		case f.required:
			p.line("warning:", f.label()+" is required")
			return nil
		default:
			p.line("", "Skipped: "+f.label())
			e.i++
			p.printField()
			return nil
		}
	case isChoice:
		picks, ok := parseNumbers(line, len(f.enum), f.multi)
		if !ok {
			if f.multi {
				p.invalidMulti(len(f.enum))
			} else {
				p.invalid(len(f.enum))
			}
			return nil
		}
		if f.multi {
			vals := make([]string, len(picks))
			for i, k := range picks {
				vals[i] = f.enum[k-1]
			}
			val = vals
		} else {
			val = f.enum[picks[0]-1]
		}
	case f.typ == "boolean":
		switch strings.ToLower(line) {
		case "y", "yes", "true", "1":
			val = true
		case "n", "no", "false":
			val = false
		default:
			p.line("warning:", "Answer y or n.") // Claude Code's words
			return nil
		}
	case f.typ == "integer":
		n, err := strconv.ParseInt(line, 10, 64)
		if err != nil {
			p.line("warning:", "type a whole number")
			return nil
		}
		val = n
	case f.typ == "number":
		n, err := strconv.ParseFloat(line, 64)
		if err != nil {
			p.line("warning:", "type a number")
			return nil
		}
		val = n
	default:
		val = line
	}
	e.values[f.name] = val
	shown := val
	if n, ok := val.(int64); ok {
		shown = float64(n)
	}
	p.line("", "Selected: "+f.label()+": "+f.show(shown))
	e.i++
	p.printField()
	return nil
}
