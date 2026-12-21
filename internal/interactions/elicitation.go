package interactions

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/sxh-io/sxh/internal/domain/conversation"
)

// MCP elicitation (EXT-10): an MCP server asks the user for input while
// one of the session's tool calls runs on it (elicitation/create, form
// mode). The request is an interaction of kind "elicitation", persisted,
// announced and answered like a question. Its answer maps onto the MCP
// result: {action: "accept", content} or {action: "decline"};
// interaction.cancel, expiry and turn cancellation answer "cancel".

// KindElicitation is the interaction kind of an MCP elicitation.
const KindElicitation Kind = "elicitation"

func init() { conversation.RegisterItemType(conversation.ItemType(KindElicitation)) }

// Elicitation actions (the MCP result's action).
const (
	ActionAccept  = "accept"
	ActionDecline = "decline"
	ActionCancel  = "cancel"
)

// Limits of an elicitation request.
const (
	maxElicitMessage = 8 << 10
	maxElicitFields  = 32
	maxElicitString  = 16 << 10
	maxEnumValues    = 100
)

// ElicitationPayload is the payload of an elicitation interaction.
type ElicitationPayload struct {
	// Server is the MCP server that asks.
	Server string `json:"server"`
	// Message is the server's explanation of what it needs.
	Message string `json:"message"`
	// RequestedSchema is the form: a JSON schema of type object with flat
	// primitive properties (string, number, integer, boolean, string
	// enums, arrays of string enums).
	RequestedSchema json.RawMessage `json:"requested_schema"`
	// Mode is "form", or "url": the server asks the user to open URL
	// in a browser (MCP 2025-11-25); the form is then empty and the
	// answer is accept (the user agrees to open it), or decline.
	Mode string `json:"mode,omitempty"`
	// URL and ElicitationID belong to the url mode.
	URL           string `json:"url,omitempty"`
	ElicitationID string `json:"elicitation_id,omitempty"`
	// Tool is the MCP tool whose call the request belongs to (display).
	Tool string `json:"tool,omitempty"`
	// Purpose "sign_in" marks sxh's own url-mode request to sign in to
	// the server a tool call needs (Claude Code 2.1.349's "Sign in to"
	// prompt, D349-03): URL is the server's sign-in page, the clients
	// that know the purpose draw Claude Code's prompt, the others the
	// usual url request. It is never a server's request. Purpose
	// "sign_in_confirm" (form mode) is sxh's question that confirms a
	// sign-in the authenticate tool started (PurposeSignInConfirm).
	Purpose string `json:"purpose,omitempty"`
}

// PurposeSignIn is the Purpose of a sign-in request.
const PurposeSignIn = "sign_in"

// PurposeSignInConfirm marks sxh's own form-mode question that confirms
// a sign-in Claude started with a server's authenticate tool (Claude
// Code 2.1.353, D353-98): the form is empty, Tool is
// mcp__<server>__authenticate and the schema's title is the origin of
// the server's URL. Clients that know it draw Claude Code's permission
// card (Yes / No, No selected); the others the usual empty form.
const PurposeSignInConfirm = "sign_in_confirm"

// FieldSchema is one property of a requested schema.
type FieldSchema struct {
	Type        string   `json:"type"`
	Title       string   `json:"title,omitempty"`
	Description string   `json:"description,omitempty"`
	Enum        []string `json:"enum,omitempty"`
	EnumNames   []string `json:"enumNames,omitempty"`
	Format      string   `json:"format,omitempty"`
	MinLength   *int     `json:"minLength,omitempty"`
	MaxLength   *int     `json:"maxLength,omitempty"`
	Minimum     *float64 `json:"minimum,omitempty"`
	Maximum     *float64 `json:"maximum,omitempty"`
	Default     any      `json:"default,omitempty"`
	// Items is the element schema of a multi-select (type array).
	Items *struct {
		Type string   `json:"type,omitempty"`
		Enum []string `json:"enum,omitempty"`
	} `json:"items,omitempty"`
	MinItems *int `json:"minItems,omitempty"`
	MaxItems *int `json:"maxItems,omitempty"`
}

// RequestedSchema is a parsed requested schema.
type RequestedSchema struct {
	Type       string                 `json:"type"`
	Properties map[string]FieldSchema `json:"properties"`
	Required   []string               `json:"required,omitempty"`
	// Order is the property order of the wire form (JSON objects keep
	// their order on the wire; Go maps do not).
	Order []string `json:"-"`
}

// ParseRequestedSchema decodes and checks a requested schema: an object
// with at most 32 flat primitive properties, required names defined.
func ParseRequestedSchema(raw json.RawMessage) (RequestedSchema, error) {
	var s RequestedSchema
	if len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null" {
		return RequestedSchema{Type: "object", Properties: map[string]FieldSchema{}}, nil
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return s, fmt.Errorf("%w: requested schema: %v", ErrInvalid, err)
	}
	if s.Type != "object" {
		return s, fmt.Errorf("%w: requested schema must be of type object", ErrInvalid)
	}
	if s.Properties == nil {
		s.Properties = map[string]FieldSchema{}
	}
	if len(s.Properties) > maxElicitFields {
		return s, fmt.Errorf("%w: requested schema has more than %d properties", ErrInvalid, maxElicitFields)
	}
	for name, f := range s.Properties {
		if name == "" {
			return s, fmt.Errorf("%w: requested schema has an empty property name", ErrInvalid)
		}
		switch f.Type {
		case "string":
			if len(f.Enum) > maxEnumValues {
				return s, fmt.Errorf("%w: property %q has more than %d enum values", ErrInvalid, name, maxEnumValues)
			}
		case "number", "integer", "boolean":
		case "array":
			if f.Items == nil || len(f.Items.Enum) == 0 || len(f.Items.Enum) > maxEnumValues {
				return s, fmt.Errorf("%w: property %q is an array without a string enum of items", ErrInvalid, name)
			}
		default:
			return s, fmt.Errorf("%w: property %q has unsupported type %q (only flat primitive properties: string, number, integer, boolean, string enums)", ErrInvalid, name, f.Type)
		}
	}
	for _, r := range s.Required {
		if _, ok := s.Properties[r]; !ok {
			return s, fmt.Errorf("%w: required property %q is not defined", ErrInvalid, r)
		}
	}
	s.Order = propertyOrder(raw, s.Properties)
	return s, nil
}

// propertyOrder returns the property names in wire order (names the
// decoder cannot place come last, sorted).
func propertyOrder(raw json.RawMessage, props map[string]FieldSchema) []string {
	var top map[string]json.RawMessage
	var order []string
	if json.Unmarshal(raw, &top) == nil {
		dec := json.NewDecoder(bytes.NewReader(top["properties"]))
		if t, err := dec.Token(); err == nil && t == json.Delim('{') {
			for dec.More() {
				t, err := dec.Token()
				if err != nil {
					break
				}
				name, _ := t.(string)
				var skip json.RawMessage
				if dec.Decode(&skip) != nil {
					break
				}
				if _, ok := props[name]; ok {
					order = append(order, name)
				}
			}
		}
	}
	seen := map[string]bool{}
	for _, n := range order {
		seen[n] = true
	}
	var rest []string
	for n := range props {
		if !seen[n] {
			rest = append(rest, n)
		}
	}
	sort.Strings(rest)
	return append(order, rest...)
}

// Validate checks an elicitation request.
func (p ElicitationPayload) Validate() error {
	if strings.TrimSpace(p.Server) == "" {
		return fmt.Errorf("%w: elicitation needs a server", ErrInvalid)
	}
	if strings.TrimSpace(p.Message) == "" || len(p.Message) > maxElicitMessage {
		return fmt.Errorf("%w: elicitation message is empty or longer than %d bytes", ErrInvalid, maxElicitMessage)
	}
	switch {
	case p.Purpose == "":
	case p.Purpose == PurposeSignIn && p.Mode == "url":
	case p.Purpose == PurposeSignInConfirm && p.Mode != "url":
		if s, err := ParseRequestedSchema(p.RequestedSchema); err != nil || len(s.Properties) > 0 {
			return fmt.Errorf("%w: a sign_in_confirm elicitation has an empty form", ErrInvalid)
		}
	default:
		return fmt.Errorf("%w: elicitation purpose %q is not supported (sign_in in url mode, sign_in_confirm in form mode)", ErrInvalid, p.Purpose)
	}
	switch p.Mode {
	case "", "form":
	case "url":
		u, err := url.Parse(p.URL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return fmt.Errorf("%w: the elicitation url must be an http or https URL", ErrInvalid)
		}
		if len(p.URL) > maxElicitMessage {
			return fmt.Errorf("%w: the elicitation url is longer than %d bytes", ErrInvalid, maxElicitMessage)
		}
		return nil // no form
	default:
		return fmt.Errorf("%w: elicitation mode %q is not supported (form or url)", ErrInvalid, p.Mode)
	}
	_, err := ParseRequestedSchema(p.RequestedSchema)
	return err
}

// ElicitationAnswer is the answer to an elicitation: accept with the
// form's content, or decline.
type ElicitationAnswer struct {
	Action  string         `json:"action"`
	Content map[string]any `json:"content,omitempty"`
}

// ParseElicitationAnswer validates raw against the requested schema:
// action accept or decline; for accept, every required field is set,
// no unknown field, and each value has the field's type and bounds.
func ParseElicitationAnswer(p ElicitationPayload, raw json.RawMessage) (ElicitationAnswer, json.RawMessage, error) {
	var a ElicitationAnswer
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	dec.UseNumber()
	if err := dec.Decode(&a); err != nil {
		return a, nil, fmt.Errorf("%w: answer: %v", ErrInvalid, err)
	}
	switch a.Action {
	case ActionAccept:
	case ActionDecline:
		if len(a.Content) > 0 {
			return a, nil, fmt.Errorf("%w: a declined elicitation carries no content", ErrInvalid)
		}
		a.Content = nil
		norm, err := json.Marshal(a)
		return a, norm, err
	case ActionCancel:
		return a, nil, fmt.Errorf("%w: cancel an elicitation with interaction.cancel", ErrInvalid)
	default:
		return a, nil, fmt.Errorf("%w: answer.action must be accept or decline", ErrInvalid)
	}
	if p.Mode == "url" {
		// Accepting is agreeing to open the URL: there is no form.
		if len(a.Content) > 0 {
			return a, nil, fmt.Errorf("%w: a url-mode elicitation carries no content", ErrInvalid)
		}
		a.Content = nil
		norm, err := json.Marshal(a)
		return a, norm, err
	}
	schema, err := ParseRequestedSchema(p.RequestedSchema)
	if err != nil {
		return a, nil, err
	}
	out := map[string]any{}
	for name, v := range a.Content {
		f, ok := schema.Properties[name]
		if !ok {
			return a, nil, fmt.Errorf("%w: %q is not a field of the form", ErrInvalid, name)
		}
		nv, err := checkField(name, f, v)
		if err != nil {
			return a, nil, err
		}
		out[name] = nv
	}
	for _, r := range schema.Required {
		if _, ok := out[r]; !ok {
			return a, nil, fmt.Errorf("%w: %q is required", ErrInvalid, r)
		}
	}
	a.Content = out
	norm, err := json.Marshal(a)
	return a, norm, err
}

func checkField(name string, f FieldSchema, v any) (any, error) {
	bad := func(format string, args ...any) error {
		return fmt.Errorf("%w: field %q: %s", ErrInvalid, name, fmt.Sprintf(format, args...))
	}
	switch f.Type {
	case "string":
		s, ok := v.(string)
		if !ok {
			return nil, bad("must be a string")
		}
		n := utf8.RuneCountInString(s)
		if n > maxElicitString {
			return nil, bad("is too long")
		}
		if f.MinLength != nil && n < *f.MinLength {
			return nil, bad("must be at least %d characters", *f.MinLength)
		}
		if f.MaxLength != nil && n > *f.MaxLength {
			return nil, bad("must be at most %d characters", *f.MaxLength)
		}
		if len(f.Enum) > 0 && !contains(f.Enum, s) {
			return nil, bad("%q is not one of the options", s)
		}
		return s, nil
	case "number", "integer":
		num, ok := v.(json.Number)
		if !ok {
			return nil, bad("must be a number")
		}
		x, err := num.Float64()
		if err != nil || math.IsInf(x, 0) || math.IsNaN(x) {
			return nil, bad("must be a number")
		}
		if f.Type == "integer" && x != math.Trunc(x) {
			return nil, bad("must be an integer")
		}
		if f.Minimum != nil && x < *f.Minimum {
			return nil, bad("must be at least %v", *f.Minimum)
		}
		if f.Maximum != nil && x > *f.Maximum {
			return nil, bad("must be at most %v", *f.Maximum)
		}
		return num, nil
	case "boolean":
		b, ok := v.(bool)
		if !ok {
			return nil, bad("must be true or false")
		}
		return b, nil
	case "array":
		list, ok := v.([]any)
		if !ok {
			return nil, bad("must be a list of options")
		}
		out := make([]string, 0, len(list))
		for _, x := range list {
			s, ok := x.(string)
			if !ok || f.Items == nil || !contains(f.Items.Enum, s) || contains(out, s) {
				return nil, bad("%v is not one of the options (or repeats one)", x)
			}
			out = append(out, s)
		}
		if f.MinItems != nil && len(out) < *f.MinItems {
			return nil, bad("select at least %d items", *f.MinItems)
		}
		if f.MaxItems != nil && len(out) > *f.MaxItems {
			return nil, bad("select at most %d items", *f.MaxItems)
		}
		return out, nil
	}
	return nil, bad("unsupported type %q", f.Type)
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// ElicitationResult is the MCP result of an elicitation outcome:
// accept/decline from an answer, cancel otherwise (interaction.cancel,
// expiry, turn cancellation).
func ElicitationResult(out Outcome) map[string]any {
	if out.State == "ANSWERED" {
		var a ElicitationAnswer
		if json.Unmarshal(out.Answer, &a) == nil && (a.Action == ActionAccept || a.Action == ActionDecline) {
			res := map[string]any{"action": a.Action}
			if a.Action == ActionAccept {
				content := a.Content
				if content == nil {
					content = map[string]any{}
				}
				res["content"] = content
			}
			return res
		}
	}
	return map[string]any{"action": ActionCancel}
}
