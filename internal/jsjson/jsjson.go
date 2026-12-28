// Package jsjson words JSON syntax errors as JavaScriptCore does: Claude
// Code quotes its runtime's JSON.parse errors in flag errors and tool
// results, and Go's parser words them differently.
package jsjson

import (
	"fmt"
	"strings"
)

// ParseError is the text of the error Claude Code's runtime
// (JavaScriptCore's JSON.parse) gives for text that is not JSON, as its
// flag errors quote it ("JSON Parse error: Expected '}'"); "" for valid
// JSON. It covers the messages a hand-typed flag value meets: Go's own
// parser words them differently.
func ParseError(text string) string {
	p := &jsParser{s: text}
	p.space()
	if msg := p.value(); msg != "" {
		return "JSON Parse error: " + msg
	}
	p.space()
	if p.i < len(p.s) {
		return "JSON Parse error: Unable to parse JSON string"
	}
	return ""
}

type jsParser struct {
	s string
	i int
}

func (p *jsParser) space() {
	for p.i < len(p.s) && strings.IndexByte(" \t\r\n", p.s[p.i]) >= 0 {
		p.i++
	}
}

func (p *jsParser) eof() bool { return p.i >= len(p.s) }

func (p *jsParser) value() string {
	p.space()
	if p.eof() {
		return "Unexpected EOF"
	}
	switch c := p.s[p.i]; {
	case c == '{':
		return p.object()
	case c == '[':
		return p.array()
	case c == '"':
		return p.str()
	case c == '\'':
		return "Single quotes (') are not allowed in JSON"
	case c == '-' || (c >= '0' && c <= '9'):
		return p.number()
	case isIdentStart(c):
		j := p.i
		for j < len(p.s) && isIdentPart(p.s[j]) {
			j++
		}
		word := p.s[p.i:j]
		p.i = j
		switch word {
		case "true", "false", "null":
			return ""
		}
		return fmt.Sprintf("Unexpected identifier %q", word)
	default:
		return fmt.Sprintf("Unrecognized token '%c'", c)
	}
}

func isIdentStart(c byte) bool {
	return c == '_' || c == '$' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isIdentPart(c byte) bool { return isIdentStart(c) || (c >= '0' && c <= '9') }

func (p *jsParser) str() string {
	p.i++ // the opening quote
	for p.i < len(p.s) {
		switch p.s[p.i] {
		case '"':
			p.i++
			return ""
		case '\\':
			p.i += 2
		default:
			p.i++
		}
	}
	return "Unterminated string"
}

func (p *jsParser) number() string {
	if p.s[p.i] == '-' {
		p.i++
	}
	digits := func() int {
		n := 0
		for p.i < len(p.s) && p.s[p.i] >= '0' && p.s[p.i] <= '9' {
			p.i++
			n++
		}
		return n
	}
	start := p.i
	if digits() == 0 {
		return "Invalid number"
	}
	if p.s[start] == '0' && p.i-start > 1 {
		// A leading zero ends the number; what follows is extra text.
		p.i = start + 1
	}
	if p.i < len(p.s) && p.s[p.i] == '.' {
		p.i++
		if digits() == 0 {
			return "Invalid digits after decimal point"
		}
	}
	if p.i < len(p.s) && (p.s[p.i] == 'e' || p.s[p.i] == 'E') {
		p.i++
		if p.i < len(p.s) && (p.s[p.i] == '+' || p.s[p.i] == '-') {
			p.i++
		}
		if digits() == 0 {
			return "Exponent symbols should be followed by an optional '+' or '-' and then by at least one number"
		}
	}
	return ""
}

func (p *jsParser) object() string {
	p.i++ // {
	p.space()
	if !p.eof() && p.s[p.i] == '}' {
		p.i++
		return ""
	}
	first := true
	for {
		p.space()
		if p.eof() {
			return "Unexpected EOF"
		}
		if p.s[p.i] != '"' {
			if p.s[p.i] == '\'' {
				return "Single quotes (') are not allowed in JSON"
			}
			if first {
				return "Expected '}'"
			}
			return "Property name must be a string literal"
		}
		first = false
		if msg := p.str(); msg != "" {
			return msg
		}
		p.space()
		if p.eof() {
			return "Unexpected EOF"
		}
		if p.s[p.i] != ':' {
			return "Expected ':' before value in object property definition"
		}
		p.i++
		if msg := p.value(); msg != "" {
			return msg
		}
		p.space()
		if p.eof() {
			return "Unexpected EOF"
		}
		switch p.s[p.i] {
		case ',':
			p.i++
		case '}':
			p.i++
			return ""
		default:
			return "Expected '}'"
		}
	}
}

func (p *jsParser) array() string {
	p.i++ // [
	p.space()
	if !p.eof() && p.s[p.i] == ']' {
		p.i++
		return ""
	}
	for {
		if msg := p.value(); msg != "" {
			return msg
		}
		p.space()
		if p.eof() {
			return "Unexpected EOF"
		}
		switch p.s[p.i] {
		case ',':
			p.i++
			p.space()
			if !p.eof() && p.s[p.i] == ']' {
				return "Unexpected comma at the end of array expression"
			}
		case ']':
			p.i++
			return ""
		default:
			return "Expected ']'"
		}
	}
}
