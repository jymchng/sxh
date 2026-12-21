package netx

import (
	"fmt"
	"strings"
	"unicode/utf16"
)

// Request header values refused before a request is sent (Claude Code
// 2.1.337's InvalidRequestHeaderValueError, `kPe`, thrown by `rws`
// before the request leaves: "request header value rejected before
// send: not a valid HTTP header value"). The message names the header,
// where its value came from and what is wrong with it, never the value
// (docs/cc-parity/knowledge/09-settings-and-configuration.md).

// HeaderValueError is a request header whose value (or name) the HTTP
// runtime refuses, found before the request is sent.
type HeaderValueError struct {
	// Header is "X-Api-Key", "Authorization" or "other".
	Header string
	// Source is where the value came from: a variable's name
	// (ANTHROPIC_API_KEY, ANTHROPIC_AUTH_TOKEN, a provider's apiKeyEnv
	// or headerEnv variable), "apiKeyHelper", "stored" (the key `sxh
	// auth set` stored), "unknown" (a header of the request whose
	// origin is not known), or "sxh" (a header sxh builds itself).
	Source string
	// Custom is true when the value came from a custom headers variable
	// (ANTHROPIC_CUSTOM_HEADERS or a provider's customHeadersEnv), named
	// by Source.
	Custom bool
	// Msg says what is wrong: "Invalid X-Api-Key header value from
	// ANTHROPIC_API_KEY: it contains a line break at character 41 (52
	// characters on 2 lines)."
	Msg string
}

func (e *HeaderValueError) Error() string { return e.Msg }

// UserSupplied reports whether the value came from the user's
// configuration rather than from sxh (Claude Code's isUserSupplied).
func (e *HeaderValueError) UserSupplied() bool { return e.Source != "sxh" }

// Text is Claude Code's message for the refusal: the advice, then the
// reason ("Invalid API key · Fix external API key · Invalid X-Api-Key
// header value from ANTHROPIC_API_KEY: …").
func (e *HeaderValueError) Text() string {
	var z string
	switch {
	case e.Custom:
		// Claude Code: "Invalid ANTHROPIC_CUSTOM_HEADERS · Fix the
		// environment variable"; sxh names the provider's variable.
		z = "Invalid " + e.Source + " · Fix the environment variable"
	case !e.UserSupplied():
		z = "API Error"
	case e.Header == "other":
		z = "Invalid request header from the environment · Fix the environment variable"
	case e.Header == "X-Api-Key":
		z = "Invalid API key · Fix external API key"
	default:
		z = "Invalid auth token · Fix external auth token"
	}
	return z + " · " + e.Msg
}

// SourceSuffix is Claude Code's " from <source>" of a header value's
// source ("" when it is not known).
func SourceSuffix(source string) string {
	switch source {
	case "", "unknown", "sxh":
		return ""
	case "stored":
		// Claude Code: " from the saved /login API key".
		return " from the key stored with sxh auth set"
	}
	return " from " + source
}

// ValidHeaderValue reports whether v can be sent as a header value as
// it is (after TrimHeaderValue): no line break, NUL or other control
// character but tab, and no character above U+00FF.
func ValidHeaderValue(v string) bool {
	for _, r := range v {
		if (r < 0x20 && r != '\t') || r == 0x7f || r > 0xff {
			return false
		}
	}
	return true
}

// TrimHeaderValue drops the tabs, spaces and line breaks around a
// header value, as the fetch Headers of Claude Code's runtime do.
func TrimHeaderValue(v string) string { return strings.Trim(v, " \t\r\n") }

// HeaderValueProblem says why v cannot be sent ("" when it can): Claude
// Code's wording ("it contains a line break at character 12 (40
// characters on 2 lines)", "it contains a NUL byte at character …", "it
// contains a typographic quote (U+201C) at character …", "it contains a
// character the HTTP runtime does not accept (40 characters)").
// Characters are counted as JavaScript counts code points.
func HeaderValueProblem(v string) string {
	t := TrimHeaderValue(v)
	if ValidHeaderValue(t) {
		return ""
	}
	u := utf16.Encode([]rune(v))
	start := len(utf16.Encode([]rune(v[:strings.Index(v, t)])))
	length, lines := codePoints(u, len(u)), lineCount(u)
	size := plural(length)
	if lines > 1 {
		size = fmt.Sprintf("%s on %d lines", size, lines)
	}
	tu := utf16.Encode([]rune(t))
	if i := firstLineBreak(tu); i >= 0 {
		return fmt.Sprintf("it contains a line break at character %d (%s)", codePoints(u, start+i)+1, size)
	}
	for i := 0; i < len(tu); i++ {
		c := tu[i]
		if c == 0 {
			return fmt.Sprintf("it contains a NUL byte at character %d (%s)", codePoints(u, start+i)+1, size)
		}
		if c > 255 {
			cp := rune(c)
			if utf16.IsSurrogate(cp) && i+1 < len(tu) {
				if r := utf16.DecodeRune(cp, rune(tu[i+1])); r != 0xfffd {
					cp = r
				}
			}
			what := describeRune(cp)
			if what == "" {
				what = "a non-ASCII character"
			}
			return fmt.Sprintf("it contains %s at character %d (%s)", what, codePoints(u, start+i)+1, size)
		}
	}
	return fmt.Sprintf("it contains a character the HTTP runtime does not accept (%s)", plural(length))
}

func plural(n int) string {
	if n == 1 {
		return "1 character"
	}
	return fmt.Sprintf("%d characters", n)
}

// codePoints counts the code points of u[:end] (a surrogate pair is
// one).
func codePoints(u []uint16, end int) int {
	n := 0
	for i := 0; i < end; i++ {
		if u[i] >= 0xd800 && u[i] <= 0xdbff && i+1 < len(u) && u[i+1]&0xfc00 == 0xdc00 {
			i++
		}
		n++
	}
	return n
}

func lineCount(u []uint16) int {
	n := 1
	for i := 0; i < len(u); i++ {
		switch u[i] {
		case '\n':
			n++
		case '\r':
			n++
			if i+1 < len(u) && u[i+1] == '\n' {
				i++
			}
		}
	}
	return n
}

func firstLineBreak(u []uint16) int {
	for i, c := range u {
		if c == '\n' || c == '\r' {
			return i
		}
	}
	return -1
}

func describeRune(r rune) string {
	code := fmt.Sprintf("U+%04X", r)
	switch r {
	case 0xfeff:
		return "a byte-order mark (U+FEFF)"
	case 0x200b, 0x200c, 0x200d, 0x2060:
		return "a zero-width character (" + code + ")"
	case 0xa0, 0x202f:
		return "a no-break space (" + code + ")"
	case 0x2018, 0x2019, 0x201c, 0x201d:
		return "a typographic quote (" + code + ")"
	case 0x2013, 0x2014:
		return "a typographic dash (" + code + ")"
	case 0x2026:
		return "an ellipsis character (U+2026)"
	case 0x2028, 0x2029:
		return "a line or paragraph separator (" + code + ")"
	case 0xfffd:
		return "a replacement character (U+FFFD)"
	}
	if r >= 0xd800 && r <= 0xdfff {
		return "an unpaired UTF-16 surrogate"
	}
	return ""
}
