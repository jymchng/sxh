// Package workflow runs Claude Code 2.1.337's dynamic workflow scripts:
// the meta statement, the script runtime (agent, parallel, pipeline,
// phase, log, args, budget, workflow) on a pure-Go JavaScript engine
// (goja), the resume journal and the named (saved and built-in)
// workflows. The application layer (internal/application/workflows*.go)
// supplies the agents, the tool and the notifications.
package workflow

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
)

// MaxScriptBytes is Claude Code's zP: the largest script (and saved
// workflow file) it reads.
const MaxScriptBytes = 524288

// Phase is one entry of meta.phases.
type Phase struct {
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"`
	Model  string `json:"model,omitempty"`
}

// Meta is a script's `export const meta = {...}`.
type Meta struct {
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Title       string  `json:"title,omitempty"`
	WhenToUse   string  `json:"whenToUse,omitempty"`
	Phases      []Phase `json:"phases,omitempty"`
}

// The meta parser's messages (Claude Code's HP and W).
const (
	errMetaStart = "`export const meta = {` must begin the script, with only whitespace and comments before it, only whitespace between those words, and no type annotation."
	errMetaFirst = "`export const meta = { name, description, phases }` must be the FIRST statement in the script"
	errMetaAfter = "What follows the meta's closing brace may continue its statement. Put a semicolon right after the brace."
	errHTMLOpen  = "The script contains `<!--` after its meta statement. Some JavaScript engines read it as the start of a comment and others as code, so this session refuses it there, even inside a string, regular expression, or comment. In a string or regular expression, write it as \\x3C!--. In code, put a space after the <. In a comment, remove it."
	// ParseHint closes every script parse error.
	ParseHint = "Workflow scripts must be plain JavaScript — common causes are TypeScript syntax (type annotations, interfaces, generics) and broken string quoting or escaping."
)

// JSLen is the length of s in UTF-16 code units (JavaScript's length).
func JSLen(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// ParseMeta parses a script's meta statement (Claude Code's HP). It
// returns the meta and the script body (the text after the statement).
// validateBody also checks that the body is valid JavaScript.
func ParseMeta(script string, validateBody bool) (Meta, string, error) {
	if JSLen(script) > MaxScriptBytes {
		return Meta{}, "", fmt.Errorf("Script exceeds %d bytes", MaxScriptBytes)
	}
	src := []rune(script)
	meta, bodyStart, err := literalMeta(src)
	if err == nil {
		body := scriptBody(src, bodyStart)
		if validateBody {
			if perr := CheckSyntax(body, script); perr != nil {
				return Meta{}, "", perr
			}
			if strings.Contains(body, "<!--") {
				return Meta{}, "", fmt.Errorf("%s", errHTMLOpen)
			}
		}
		return meta, body, nil
	}
	// The literal parser refused: explain it as Claude Code's parser
	// path does.
	if perr := CheckSyntax(blankExport(script), script); perr != nil {
		return Meta{}, "", perr
	}
	if reason := astMetaProblem(script); reason != "" {
		return Meta{}, "", fmt.Errorf("%s", reason)
	}
	return Meta{}, "", err
}

// ValidScript reports whether a saved workflow's script parses
// (Claude Code's AHn).
func ValidScript(script string) bool {
	_, _, err := ParseMeta(script, true)
	return err == nil
}

var reTrimBodyHead = regexp.MustCompile(`^[;\s]*\n`)

// scriptBody is the text after the meta statement (Claude Code's z).
func scriptBody(src []rune, at int) string {
	if at > len(src) {
		at = len(src)
	}
	rest := string(src[at:])
	rest = reTrimBodyHead.ReplaceAllString(rest, "")
	return strings.TrimLeftFunc(rest, isJSSpace)
}

// isJSSpace is JavaScript's \s.
func isJSSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}

func isLineTerm(r rune) bool { return r == '\n' || r == '\r' || r == 0x2028 || r == 0x2029 }

// skipTrivia skips whitespace and comments (Claude Code's c regex).
func skipTrivia(s []rune, i int) int {
	for i < len(s) {
		switch {
		case isJSSpace(s[i]):
			i++
		case s[i] == '/' && i+1 < len(s) && s[i+1] == '/':
			j := i + 2
			for j < len(s) && !isLineTerm(s[j]) {
				j++
			}
			if j < len(s) {
				j++
			}
			i = j
		case s[i] == '/' && i+1 < len(s) && s[i+1] == '*':
			end := -1
			for j := i + 2; j+1 < len(s); j++ {
				if s[j] == '*' && s[j+1] == '/' {
					end = j + 2
					break
				}
			}
			if end < 0 {
				return i
			}
			i = end
		default:
			return i
		}
	}
	return i
}

func isIdentStart(r rune) bool {
	return r == '_' || r == '$' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
}

func isIdentPart(r rune) bool { return isIdentStart(r) || (r >= '0' && r <= '9') }

// identAt reads an ASCII identifier (Claude Code's g): none when it runs
// into a word character, a backslash or a non-ASCII character.
func identAt(s []rune, i int) (string, bool) {
	if i >= len(s) || !isIdentStart(s[i]) {
		return "", false
	}
	j := i + 1
	for j < len(s) && isIdentPart(s[j]) {
		j++
	}
	if wordAfter(s, j) {
		return "", false
	}
	return string(s[i:j]), true
}

func wordAfter(s []rune, i int) bool {
	if i >= len(s) {
		return false
	}
	r := s[i]
	return isIdentPart(r) || r == '\\' || r > 127
}

// literalMeta is Claude Code's W: the meta statement read by a literal
// parser, without a JavaScript parser.
func literalMeta(s []rune) (Meta, int, error) {
	i := skipTrivia(s, 0)
	for _, w := range []string{"export", "const", "meta"} {
		if !hasWordAt(s, i, w) {
			return Meta{}, 0, fmt.Errorf("%s", errMetaStart)
		}
		j := i + len(w)
		k := j
		for k < len(s) && isJSSpace(s[k]) {
			k++
		}
		if w != "meta" && k == j {
			return Meta{}, 0, fmt.Errorf("%s", errMetaStart)
		}
		i = k
	}
	if i >= len(s) || s[i] != '=' {
		return Meta{}, 0, fmt.Errorf("%s", errMetaStart)
	}
	i++
	for i < len(s) && isJSSpace(s[i]) {
		i++
	}
	if i >= len(s) || s[i] != '{' {
		return Meta{}, 0, fmt.Errorf("%s", errMetaStart)
	}
	p := &litParser{s: s}
	v, end, ok := p.object(i)
	if !ok {
		return Meta{}, 0, fmt.Errorf("%s", errMetaValues)
	}
	after, ok := statementEnd(s, end)
	if !ok {
		return Meta{}, 0, fmt.Errorf("%s", errMetaAfter)
	}
	m, err := metaFrom(v)
	if err != nil {
		return Meta{}, 0, err
	}
	return m, after, nil
}

const errMetaValues = "Each value in meta must be a string, a number written like 3, -2, or 0.5, true, false, null, or a list or object of these. A string may not hold a backslash before a digit, such as \\1 or \\8 (\\0 alone is fine), and a template may not hold ${…}. Each key must be an ASCII name or quoted text, other than __proto__, constructor, and prototype. Check the meta's commas, quotes, and brackets too."

func hasWordAt(s []rune, i int, w string) bool {
	rw := []rune(w)
	if i+len(rw) > len(s) {
		return false
	}
	for k, r := range rw {
		if s[i+k] != r {
			return false
		}
	}
	return true
}

// statementEnd is Claude Code's b: where the body starts after the
// meta's closing brace, or false when what follows could continue the
// statement.
func statementEnd(s []rune, t int) (int, bool) {
	n := skipTrivia(s, t)
	if n < len(s) && s[n] == ';' {
		return n + 1, true
	}
	if n >= len(s) {
		return t, true
	}
	hasNL := false
	for _, r := range s[t:n] {
		if isLineTerm(r) {
			hasNL = true
			break
		}
	}
	if !hasNL {
		return 0, false
	}
	w, ok := identAt(s, n)
	if !ok || w == "in" || w == "instanceof" {
		return 0, false
	}
	return t, true
}

// jsObject keeps the key order of a meta object.
type jsObject struct {
	keys []string
	vals map[string]any
}

type litParser struct{ s []rune }

var reservedKeys = map[string]bool{"__proto__": true, "constructor": true, "prototype": true}

func (p *litParser) value(i int) (any, int, bool) {
	s := p.s
	if i >= len(s) {
		return nil, 0, false
	}
	switch s[i] {
	case '{':
		return p.object(i)
	case '[':
		var out []any
		end, ok := p.list(i, ']', func(j int) (int, bool) {
			v, e, ok := p.value(j)
			if ok {
				out = append(out, v)
			}
			return e, ok
		})
		if out == nil {
			out = []any{}
		}
		return out, end, ok
	case '\'', '"', '`':
		return p.str(i)
	case '-':
		v, e, ok := p.number(skipTrivia(s, i+1))
		if !ok {
			return nil, 0, false
		}
		return -v, e, true
	}
	if v, e, ok := p.number(i); ok {
		return v, e, true
	}
	w, ok := identAt(s, i)
	if !ok {
		return nil, 0, false
	}
	switch w {
	case "true":
		return true, i + 4, true
	case "false":
		return false, i + 5, true
	case "null":
		return nil, i + 4, true
	}
	return nil, 0, false
}

func (p *litParser) object(i int) (any, int, bool) {
	obj := &jsObject{vals: map[string]any{}}
	end, ok := p.list(i, '}', func(j int) (int, bool) {
		s := p.s
		var key string
		var kend int
		if j < len(s) && (s[j] == '\'' || s[j] == '"') {
			v, e, ok := p.str(j)
			if !ok {
				return 0, false
			}
			key, kend = v.(string), e
		} else {
			w, ok := identAt(s, j)
			if !ok {
				return 0, false
			}
			key, kend = w, j+len([]rune(w))
		}
		if reservedKeys[key] {
			return 0, false
		}
		c := skipTrivia(s, kend)
		if c >= len(s) || s[c] != ':' {
			return 0, false
		}
		v, e, ok := p.value(skipTrivia(s, c+1))
		if !ok {
			return 0, false
		}
		if _, dup := obj.vals[key]; !dup {
			obj.keys = append(obj.keys, key)
		}
		obj.vals[key] = v
		return e, true
	})
	if !ok {
		return nil, 0, false
	}
	return obj, end, true
}

// list is Claude Code's x: a comma-separated list closed by close.
func (p *litParser) list(i int, close rune, item func(int) (int, bool)) (int, bool) {
	s := p.s
	o := i + 1
	n := 0
	for {
		o = skipTrivia(s, o)
		if o < len(s) && s[o] == close {
			return o + 1, true
		}
		if n > 0 {
			if o >= len(s) || s[o] != ',' {
				return 0, false
			}
			o = skipTrivia(s, o+1)
			if o < len(s) && s[o] == close {
				return o + 1, true
			}
		}
		e, ok := item(o)
		if !ok {
			return 0, false
		}
		n++
		o = e
	}
}

func (p *litParser) number(i int) (float64, int, bool) {
	s := p.s
	j := i
	digits := func() int {
		k := j
		for j < len(s) && s[j] >= '0' && s[j] <= '9' {
			j++
		}
		return j - k
	}
	switch {
	case j < len(s) && s[j] == '0':
		j++
		if j < len(s) && s[j] == '.' {
			j++
			digits()
		}
	case j < len(s) && s[j] >= '1' && s[j] <= '9':
		digits()
		if j < len(s) && s[j] == '.' {
			j++
			digits()
		}
	case j < len(s) && s[j] == '.':
		j++
		if digits() == 0 {
			return 0, 0, false
		}
	default:
		return 0, 0, false
	}
	if j < len(s) && (s[j] == 'e' || s[j] == 'E') {
		k := j + 1
		if k < len(s) && (s[k] == '+' || s[k] == '-') {
			k++
		}
		if k < len(s) && s[k] >= '0' && s[k] <= '9' {
			j = k
			digits()
		}
	}
	if wordAfter(s, j) || (j < len(s) && s[j] == '.') {
		return 0, 0, false
	}
	f, err := strconv.ParseFloat(string(s[i:j]), 64)
	if err != nil && !math.IsInf(f, 0) {
		return 0, 0, false
	}
	return f, j, true
}

// str is Claude Code's P: a quoted string or a template without
// substitutions.
func (p *litParser) str(t int) (any, int, bool) {
	s := p.s
	q := s[t]
	tmpl := q == '`'
	var b strings.Builder
	o := t + 1
	i := o
	for i < len(s) {
		a := s[i]
		switch {
		case a == q:
			b.WriteString(string(s[o:i]))
			return b.String(), i + 1, true
		case a == '\\':
			v, e, ok := escapeAt(s, i)
			if !ok {
				return nil, 0, false
			}
			b.WriteString(string(s[o:i]))
			b.WriteString(v)
			i, o = e, e
		case tmpl && a == '$' && i+1 < len(s) && s[i+1] == '{':
			return nil, 0, false
		case !tmpl && (a == '\n' || a == '\r'):
			return nil, 0, false
		case tmpl && a == '\r':
			b.WriteString(string(s[o:i]))
			b.WriteByte('\n')
			if i+1 < len(s) && s[i+1] == '\n' {
				i += 2
			} else {
				i++
			}
			o = i
		default:
			i++
		}
	}
	return nil, 0, false
}

var simpleEscapes = map[rune]string{'n': "\n", 'r': "\r", 't': "\t", 'b': "\b", 'f': "\f", 'v': "\v"}

// escapeAt is Claude Code's L.
func escapeAt(s []rune, t int) (string, int, bool) {
	if t+1 >= len(s) {
		return "", 0, false
	}
	n := s[t+1]
	if v, ok := simpleEscapes[n]; ok {
		return v, t + 2, true
	}
	if n == '0' {
		if t+2 < len(s) && s[t+2] >= '0' && s[t+2] <= '9' {
			return "", 0, false
		}
		return "\x00", t + 2, true
	}
	if n >= '1' && n <= '9' {
		return "", 0, false
	}
	if n == 'x' || n == 'u' {
		hex := func(from, n int) (int64, bool) {
			if from+n > len(s) {
				return 0, false
			}
			v, err := strconv.ParseInt(string(s[from:from+n]), 16, 64)
			return v, err == nil && !strings.ContainsAny(string(s[from:from+n]), "+-")
		}
		var cp int64
		var end int
		switch {
		case n == 'x':
			v, ok := hex(t+2, 2)
			if !ok {
				return "", 0, false
			}
			cp, end = v, t+4
		case t+2 < len(s) && s[t+2] == '{':
			k := t + 3
			for k < len(s) && unicode.Is(unicode.ASCII_Hex_Digit, s[k]) {
				k++
			}
			if k == t+3 || k >= len(s) || s[k] != '}' {
				return "", 0, false
			}
			v, err := strconv.ParseInt(string(s[t+3:k]), 16, 64)
			if err != nil {
				return "", 0, false
			}
			cp, end = v, k+1
		default:
			v, ok := hex(t+2, 4)
			if !ok {
				return "", 0, false
			}
			cp, end = v, t+6
		}
		if cp > 0x10ffff {
			return "", 0, false
		}
		if utf16.IsSurrogate(rune(cp)) {
			return string(unicode.ReplacementChar), end, true
		}
		return string(rune(cp)), end, true
	}
	if n == '\r' {
		if t+2 < len(s) && s[t+2] == '\n' {
			return "", t + 3, true
		}
		return "", t + 2, true
	}
	if isLineTerm(n) {
		return "", t + 2, true
	}
	return string(n), t + 2, true
}

// metaFrom is Claude Code's M (with X for phases).
func metaFrom(v any) (Meta, error) {
	obj, _ := v.(*jsObject)
	if obj == nil {
		obj = &jsObject{vals: map[string]any{}}
	}
	name, _ := obj.vals["name"].(string)
	if name == "" {
		return Meta{}, fmt.Errorf("meta.name must be a non-empty string")
	}
	desc, _ := obj.vals["description"].(string)
	if desc == "" {
		return Meta{}, fmt.Errorf("meta.description must be a non-empty string")
	}
	m := Meta{Name: name, Description: desc}
	m.Title, _ = obj.vals["title"].(string)
	m.WhenToUse, _ = obj.vals["whenToUse"].(string)
	if list, ok := obj.vals["phases"].([]any); ok {
		for _, e := range list {
			po, ok := e.(*jsObject)
			if !ok {
				continue
			}
			t, ok := po.vals["title"].(string)
			if !ok {
				continue
			}
			ph := Phase{Title: t}
			ph.Detail, _ = po.vals["detail"].(string)
			ph.Model, _ = po.vals["model"].(string)
			m.Phases = append(m.Phases, ph)
		}
	}
	return m, nil
}
