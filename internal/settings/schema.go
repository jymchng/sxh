package settings

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// The schema of a settings file, as Claude Code 2.1.337 declares it (a
// zod object, docs/cc-parity/source-notes/configuration-2.1.337.md
// sections 5 and 6). A node describes the accepted shape of one value;
// validate checks a decoded JSON value against it and reports problems
// with Claude Code's wording.

type nodeKind uint8

const (
	kindAny nodeKind = iota
	kindString
	kindBool
	kindInt
	kindNumber
	kindEnum
	kindArray
	kindRecord
	kindObject
	kindUnion
)

type node struct {
	kind nodeKind
	// enum lists the accepted strings of a kindEnum node; open accepts
	// any other string too (theme, timeFormat).
	enum []string
	open bool
	// Numeric bounds (kindInt, kindNumber); exclMin makes min exclusive.
	min, max *float64
	exclMin  bool
	// minLen is the minimum length of a string; re a pattern it must
	// match (reMsg replaces the default message); format is "url".
	minLen int
	re     *regexp.Regexp
	reMsg  string
	format string
	// items is the element shape of an array, values of a record.
	items, values *node
	// props are the known members of an object; required those that
	// must be present; passthrough keeps unknown members (zod's
	// .passthrough(); other objects drop them silently).
	props       map[string]*node
	required    map[string]bool
	passthrough bool
	// alts are the alternatives of a union.
	alts []*node
	// lenient: a bad value is "unset" instead of an error (zod's
	// .catch(undefined)).
	lenient bool
	// coerce turns numbers and booleans into strings (env values).
	coerce bool
	// rule marks the elements of a permission rule list ("allow",
	// "ask", "deny"): an invalid rule is dropped with a warning, the
	// others stay.
	rule string
	// check is an extra test of a value that passed the shape test; it
	// returns a message, or "".
	check func(v any) string
	// anchor marks the node resolveAddr makes for an address below an
	// object whose members the schema does not name: the object's node,
	// and the number of leading path segments that lead to it.
	anchor      *node
	anchorDepth int
}

func str() *node                  { return &node{kind: kindString} }
func boolean() *node              { return &node{kind: kindBool} }
func integer() *node              { return &node{kind: kindInt} }
func number() *node               { return &node{kind: kindNumber} }
func anyv() *node                 { return &node{kind: kindAny} }
func enum(values ...string) *node { return &node{kind: kindEnum, enum: values} }
func arr(items *node) *node       { return &node{kind: kindArray, items: items} }
func rec(values *node) *node      { return &node{kind: kindRecord, values: values} }
func union(alts ...*node) *node   { return &node{kind: kindUnion, alts: alts} }

// enumOpen is an enum that also accepts any other string.
func enumOpen(values ...string) *node { return &node{kind: kindEnum, enum: values, open: true} }

// rules is a list of permission rules of one effect.
func rules(effect string) *node {
	return &node{kind: kindArray, items: &node{kind: kindString, rule: effect}}
}

type prop struct {
	name string
	n    *node
	req  bool
}

func opt(name string, n *node) prop { return prop{name, n, false} }
func req(name string, n *node) prop { return prop{name, n, true} }

func obj(props ...prop) *node {
	n := &node{kind: kindObject, props: map[string]*node{}, required: map[string]bool{}}
	for _, p := range props {
		n.props[p.name] = p.n
		if p.req {
			n.required[p.name] = true
		}
	}
	return n
}

func (n *node) lax() *node                         { n.lenient = true; return n }
func (n *node) pass() *node                        { n.passthrough = true; return n }
func (n *node) coerced() *node                     { n.coerce = true; return n }
func (n *node) minLength(l int) *node              { n.minLen = l; return n }
func (n *node) gte(v float64) *node                { n.min, n.exclMin = &v, false; return n }
func (n *node) gt(v float64) *node                 { n.min, n.exclMin = &v, true; return n }
func (n *node) lte(v float64) *node                { n.max = &v; return n }
func (n *node) url() *node                         { n.format = "url"; return n }
func (n *node) checked(f func(v any) string) *node { n.check = f; return n }

func (n *node) pattern(re, msg string) *node {
	n.re, n.reMsg = regexp.MustCompile(re), msg
	return n
}

// isStringList reports whether the node is an array of plain strings (or
// of permission rules).
func (n *node) isStringList() bool {
	return n != nil && n.kind == kindArray && n.items != nil && (n.items.kind == kindString || n.items.kind == kindEnum)
}

// isStringMap reports whether the node is a record of strings.
func (n *node) isStringMap() bool {
	return n != nil && n.kind == kindRecord && n.values != nil && n.values.kind == kindString
}

// typeOf names the protocol type of a node.
func (n *node) typeOf() Type {
	switch n.kind {
	case kindString:
		return TypeString
	case kindBool:
		return TypeBool
	case kindInt:
		return TypeInt
	case kindNumber:
		return TypeNumber
	case kindEnum:
		return TypeEnum
	case kindArray:
		if n.isStringList() {
			return TypeStringList
		}
		return TypeList
	case kindRecord:
		if n.isStringMap() {
			return TypeStringMap
		}
		return TypeObject
	case kindObject:
		return TypeObject
	case kindUnion:
		return TypeUnion
	}
	return TypeAny
}

// describe is the type as the reference table shows it.
func (n *node) describe() string {
	switch n.kind {
	case kindString:
		switch {
		case n.rule != "":
			return "permission rule"
		case n.format == "url":
			return "string (URL)"
		case n.re != nil:
			return "string matching `" + n.re.String() + "`"
		case n.minLen > 0:
			return "non-empty string"
		}
		return "string"
	case kindBool:
		return "boolean"
	case kindInt, kindNumber:
		s := "number"
		if n.kind == kindInt {
			s = "integer"
		}
		if n.min != nil {
			op := ">="
			if n.exclMin {
				op = ">"
			}
			s += " " + op + " " + fmtNum(*n.min)
		}
		if n.max != nil {
			s += " <= " + fmtNum(*n.max)
		}
		return s
	case kindEnum:
		q := make([]string, len(n.enum))
		for i, e := range n.enum {
			q[i] = "`" + e + "`"
		}
		s := strings.Join(q, ", ")
		if n.open {
			s += ", or another string"
		}
		return s
	case kindArray:
		return "list of " + n.items.describe()
	case kindRecord:
		return "object of " + n.values.describe()
	case kindObject:
		return "object"
	case kindUnion:
		parts := make([]string, len(n.alts))
		for i, a := range n.alts {
			parts[i] = a.describe()
		}
		return strings.Join(parts, " or ")
	}
	return "any"
}

func fmtNum(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// issue is one validation finding.
type issue struct {
	// path is the dotted path as Claude Code prints it
	// ("permissions.allow", "hooks.PreToolUse.0"); loc the same place in
	// the notation of locate ("hooks.PreToolUse[0]").
	path, loc string
	message   string
	expected  string
	invalid   any
	// warning: the value was dropped and the file still loads (a skipped
	// permission rule). note: sxh's own remark, not one of Claude
	// Code's (a lenient key that was unset).
	warning, note bool
	suggestion    string
	docLink       string
}

type vctx struct {
	issues []issue
}

func (c *vctx) add(i issue) { c.issues = append(c.issues, i) }

// fatal reports whether an issue makes the file invalid.
func (c *vctx) fatal() bool {
	for _, i := range c.issues {
		if !i.warning && !i.note {
			return true
		}
	}
	return false
}

// jsType names a decoded JSON value as zod does.
func jsType(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case json.Number, float64, int64, int:
		return "number"
	case string:
		return "string"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	}
	return "undefined"
}

func joinPath(path, seg string) string {
	if path == "" {
		return seg
	}
	return path + "." + seg
}

func typeIssue(path, loc, expected string, v any) issue {
	got := jsType(v)
	return issue{path: path, loc: loc, message: "Expected " + expected + ", but received " + got, expected: expected, invalid: got}
}

// validate checks v against the node. It returns the value to keep
// (cleaned: unknown members of closed objects, invalid rules and unset
// lenient members removed) and whether to keep it at all.
func (n *node) validate(v any, path, loc string, c *vctx) (any, bool) {
	if n.lenient {
		sub := &vctx{}
		strict := *n
		strict.lenient = false
		out, keep := strict.validate(v, path, loc, sub)
		if sub.fatal() || !keep {
			msg := "invalid value: the key is treated as unset"
			for _, i := range sub.issues {
				if !i.warning && !i.note {
					msg = i.message + " (the key is treated as unset)"
					break
				}
			}
			c.add(issue{path: path, loc: loc, message: msg, note: true})
			return nil, false
		}
		c.issues = append(c.issues, sub.issues...)
		return out, true
	}
	switch n.kind {
	case kindAny:
		return v, true
	case kindString:
		s, ok := v.(string)
		if !ok {
			if n.coerce {
				switch t := v.(type) {
				case bool:
					return strconv.FormatBool(t), true
				case json.Number:
					return t.String(), true
				}
			}
			c.add(typeIssue(path, loc, "string", v))
			return nil, false
		}
		if n.minLen > 0 && len(s) < n.minLen {
			c.add(issue{path: path, loc: loc, message: fmt.Sprintf("Too small: expected string to have >=%d characters", n.minLen)})
			return nil, false
		}
		if n.re != nil && !n.re.MatchString(s) {
			msg := n.reMsg
			if msg == "" {
				msg = "Invalid string: must match pattern /" + n.re.String() + "/"
			}
			c.add(issue{path: path, loc: loc, message: msg, invalid: s})
			return nil, false
		}
		if n.format == "url" {
			if u, err := url.Parse(s); err != nil || u.Scheme == "" || u.Host == "" {
				c.add(issue{path: path, loc: loc, message: "Invalid URL", invalid: s})
				return nil, false
			}
		}
	case kindBool:
		if _, ok := v.(bool); !ok {
			c.add(typeIssue(path, loc, "boolean", v))
			return nil, false
		}
	case kindInt, kindNumber:
		num, ok := v.(json.Number)
		if !ok {
			c.add(typeIssue(path, loc, "number", v))
			return nil, false
		}
		f, err := num.Float64()
		if err != nil {
			c.add(typeIssue(path, loc, "number", v))
			return nil, false
		}
		if n.kind == kindInt {
			if _, ierr := num.Int64(); ierr != nil && f != float64(int64(f)) {
				c.add(issue{path: path, loc: loc, message: "Expected int, but received number", expected: "int", invalid: "number"})
				return nil, false
			}
		}
		if n.min != nil && (f < *n.min || (n.exclMin && f == *n.min)) {
			word := "greater than or equal to"
			if n.exclMin {
				word = "greater than"
			}
			c.add(issue{path: path, loc: loc, message: "Number must be " + word + " " + fmtNum(*n.min), expected: fmtNum(*n.min)})
			return nil, false
		}
		if n.max != nil && f > *n.max {
			c.add(issue{path: path, loc: loc, message: "Too big: expected number to be <=" + fmtNum(*n.max)})
			return nil, false
		}
	case kindEnum:
		s, ok := v.(string)
		if ok && n.open {
			break
		}
		found := false
		for _, e := range n.enum {
			found = found || (ok && e == s)
		}
		if !found {
			q := make([]string, len(n.enum))
			for i, e := range n.enum {
				q[i] = `"` + e + `"`
			}
			inv := v
			if !ok {
				inv = jsType(v)
			}
			c.add(issue{path: path, loc: loc, message: "Invalid value. Expected one of: " + strings.Join(q, ", "),
				expected: strings.Join(q, ", "), invalid: inv})
			return nil, false
		}
	case kindArray:
		list, ok := v.([]any)
		if !ok {
			c.add(typeIssue(path, loc, "array", v))
			return nil, false
		}
		out := make([]any, 0, len(list))
		for i, it := range list {
			idx := strconv.Itoa(i)
			if n.items.rule != "" {
				// Permission rules: a bad entry is dropped, the list stays.
				s, isStr := it.(string)
				if !isStr {
					c.add(issue{path: path, loc: loc + "[" + idx + "]", warning: true,
						message: "Non-string value in " + path + " array was removed", invalid: jsType(it)})
					continue
				}
				if msg := ruleProblem(s, n.items.rule); msg != "" {
					c.add(issue{path: path, loc: loc + "[" + idx + "]", warning: true, invalid: s,
						message: `Invalid permission rule "` + s + `" was skipped: ` + msg})
					continue
				}
				out = append(out, s)
				continue
			}
			cv, keep := n.items.validate(it, joinPath(path, idx), loc+"["+idx+"]", c)
			if keep {
				out = append(out, cv)
			}
		}
		v = out
	case kindRecord:
		m, ok := v.(map[string]any)
		if !ok {
			c.add(typeIssue(path, loc, "record", v))
			return nil, false
		}
		out := make(map[string]any, len(m))
		for _, name := range sortedKeys(m) {
			cv, keep := n.values.validate(m[name], joinPath(path, name), joinPath(loc, name), c)
			if keep {
				out[name] = cv
			}
		}
		v = out
	case kindObject:
		m, ok := v.(map[string]any)
		if !ok {
			c.add(typeIssue(path, loc, "object", v))
			return nil, false
		}
		out := make(map[string]any, len(m))
		for _, name := range sortedKeys(m) {
			pn, known := n.props[name]
			if !known {
				if n.passthrough {
					out[name] = m[name]
				}
				continue
			}
			cv, keep := pn.validate(m[name], joinPath(path, name), joinPath(loc, name), c)
			if keep {
				out[name] = cv
			}
		}
		for _, name := range sortedBoolKeys(n.required) {
			if _, has := m[name]; !has {
				exp := "string"
				if pn := n.props[name]; pn != nil {
					exp = pn.zodName()
				}
				c.add(issue{path: joinPath(path, name), loc: loc, message: "Expected " + exp + ", but received undefined",
					expected: exp, invalid: "undefined"})
			}
		}
		v = out
	case kindUnion:
		for _, a := range n.alts {
			sub := &vctx{}
			if out, keep := a.validate(v, path, loc, sub); keep && !sub.fatal() {
				c.issues = append(c.issues, sub.issues...)
				v = out
				goto checked
			}
		}
		// As zod reports a union of plain types: the first alternative
		// of the value's own kind explains best; else "Invalid input".
		for _, a := range n.alts {
			if a.zodName() == jsType(v) {
				return a.validate(v, path, loc, c)
			}
		}
		c.add(issue{path: path, loc: loc, message: "Invalid input", invalid: jsType(v)})
		return nil, false
	}
checked:
	if n.check != nil {
		if msg := n.check(v); msg != "" {
			c.add(issue{path: path, loc: loc, message: msg})
			return nil, false
		}
	}
	return v, true
}

// zodName is the type name zod prints for the node.
func (n *node) zodName() string {
	switch n.kind {
	case kindString, kindEnum:
		return "string"
	case kindBool:
		return "boolean"
	case kindInt, kindNumber:
		return "number"
	case kindArray:
		return "array"
	case kindRecord:
		return "record"
	case kindObject:
		return "object"
	}
	return "unknown"
}

func sortedKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sortedBoolKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// decodeJSON decodes one JSON document keeping numbers as written.
func decodeJSON(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, &json.SyntaxError{Offset: dec.InputOffset() + 1}
	}
	return v, nil
}

// encodeJSON is the compact JSON text of a decoded value (object keys
// sorted, no HTML escaping).
func encodeJSON(v any) json.RawMessage {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return json.RawMessage("null")
	}
	return json.RawMessage(bytes.TrimRight(b.Bytes(), "\n"))
}

// cloneJSON copies a decoded value.
func cloneJSON(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, e := range t {
			out[k] = cloneJSON(e)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = cloneJSON(e)
		}
		return out
	}
	return v
}

// lookupPath returns the value at a dotted path of object members.
func lookupPath(tree map[string]any, path []string) (any, bool) {
	var cur any = tree
	for _, seg := range path {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		if cur, ok = m[seg]; !ok {
			return nil, false
		}
	}
	return cur, true
}

// deletePath removes the member at a dotted path (and nothing else).
func deletePath(tree map[string]any, path []string) {
	cur := tree
	for i, seg := range path {
		if i == len(path)-1 {
			delete(cur, seg)
			return
		}
		next, ok := cur[seg].(map[string]any)
		if !ok {
			return
		}
		cur = next
	}
}

// typedValue converts a validated JSON value into the Go value an Entry
// carries for a key of the given type: string, bool, int64, float64,
// []string, map[string]string, or json.RawMessage for everything else.
func typedValue(t Type, v any) any {
	switch t {
	case TypeString, TypeEnum:
		if s, ok := v.(string); ok {
			return s
		}
	case TypeBool:
		if b, ok := v.(bool); ok {
			return b
		}
	case TypeInt:
		if num, ok := v.(json.Number); ok {
			if i, err := num.Int64(); err == nil {
				return i
			}
			if f, err := num.Float64(); err == nil {
				return int64(f)
			}
		}
	case TypeNumber:
		if num, ok := v.(json.Number); ok {
			if f, err := num.Float64(); err == nil {
				return f
			}
		}
	case TypeStringList:
		if list, ok := v.([]any); ok {
			out := make([]string, 0, len(list))
			for _, it := range list {
				if s, ok := it.(string); ok {
					out = append(out, s)
				}
			}
			return out
		}
	case TypeStringMap:
		if m, ok := v.(map[string]any); ok {
			out := make(map[string]string, len(m))
			for k, e := range m {
				if s, ok := e.(string); ok {
					out[k] = s
				}
			}
			return out
		}
	}
	return encodeJSON(v)
}
