package mcp

// Arguments sent as HTTP headers (SEP-2243 `x-mcp-header`, used by the
// events extension as Claude Code 2.1.346 does): a property of an event
// type's inputSchema that carries "x-mcp-header": "<Name>" is also sent,
// on an HTTP connection, as the header "Mcp-Param-<Name>", where a proxy
// can read it. The declaration rules and the value encoding are the MCP
// SDK's in Claude Code 2.1.337 (`kn`, `au`, `nu`, `Ea`, `Wi`):
//
//   - only on a property reached from the root through "properties"
//     keys (not under items, additionalProperties, oneOf/anyOf/allOf/
//     not, if/then/else, $defs, ...);
//   - the name is a non-empty RFC 9110 token, unique without regard to
//     case; the property's type is string, integer, boolean or number;
//   - a value that is empty, has spaces at an end, has characters
//     outside tab and printable ASCII, or looks encoded already is sent
//     as "=?base64?<base64 of its UTF-8>?=".
//
// An event type whose declarations break these rules is left out of the
// listing. A value a header cannot carry (Claude Code 2.1.346: "It must
// be a boolean, a whole number under 2^53 in size, or text with no half
// of a surrogate pair") stops the request before it is sent.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
)

// ParamHeaderPrefix starts the header of a marked argument.
const ParamHeaderPrefix = "Mcp-Param-"

// xMCPHeader is the schema keyword that marks an argument.
const xMCPHeader = "x-mcp-header"

// CodeHeaderMismatch is SEP-2243's error for headers that disagree with
// the body (HTTP 400).
const CodeHeaderMismatch = -32020

// headerTokenRe is an RFC 9110 token.
var headerTokenRe = regexp.MustCompile("^[!#$%&'*+\\-.^_`|~0-9A-Za-z]+$")

// headerTypes are the property types a header may carry.
var headerTypes = map[string]bool{"string": true, "integer": true, "boolean": true, "number": true}

// headerNested are the keywords under which a declaration is refused;
// headerMaps those whose value maps names to schemas.
var (
	headerNested = []string{"items", "prefixItems", "contains", "additionalProperties", "unevaluatedProperties", "unevaluatedItems",
		"propertyNames", "patternProperties", "dependentSchemas", "oneOf", "anyOf", "allOf", "not", "if", "then", "else", "$defs", "definitions"}
	headerMaps = map[string]bool{"patternProperties": true, "dependentSchemas": true, "$defs": true, "definitions": true}
)

// HeaderParam is one marked argument: its path in the arguments, the
// header's name (after the prefix) and the property's type.
type HeaderParam struct {
	Path []string
	Name string
	Type string
}

// HeaderParams reads the x-mcp-header declarations of an inputSchema;
// the error says which rule a declaration breaks (the SDK's texts).
func HeaderParams(schema json.RawMessage) ([]HeaderParam, error) {
	if len(schema) == 0 || !bytes.Contains(schema, []byte(xMCPHeader)) {
		return nil, nil
	}
	var root any
	if err := json.Unmarshal(schema, &root); err != nil {
		return nil, nil
	}
	var out []HeaderParam
	seen := map[string]string{}
	var walk func(node any, path []string, reachable bool) error
	walk = func(node any, path []string, reachable bool) error {
		m, ok := node.(map[string]any)
		if !ok {
			return nil
		}
		if v, ok := m[xMCPHeader]; ok {
			at := headerPath(path)
			if !reachable || len(path) == 0 {
				return fmt.Errorf("%s: x-mcp-header is only permitted on properties statically reachable via a chain of 'properties' keys (not under items, additionalProperties, oneOf/anyOf/allOf/not, if/then/else, or $ref)", at)
			}
			name, _ := v.(string)
			if name == "" {
				return fmt.Errorf("%s: x-mcp-header MUST be a non-empty string", at)
			}
			if !headerTokenRe.MatchString(name) {
				return fmt.Errorf("%s: x-mcp-header '%s' is not a valid RFC 9110 token (no spaces, control characters or HTTP delimiters)", at, name)
			}
			typ, _ := m["type"].(string)
			if !headerTypes[typ] {
				if typ == "" {
					typ = "<none>"
				}
				return fmt.Errorf("%s: x-mcp-header is only permitted on primitive-typed properties (string, integer, boolean); got %s", at, typ)
			}
			low := strings.ToLower(name)
			if other, dup := seen[low]; dup {
				return fmt.Errorf("x-mcp-header '%s' is not case-insensitively unique (also declared as '%s')", name, other)
			}
			seen[low] = name
			out = append(out, HeaderParam{Path: append([]string(nil), path...), Name: name, Type: typ})
		}
		if props, ok := m["properties"].(map[string]any); ok {
			for _, k := range schemaKeys(props) {
				if err := walk(props[k], append(append([]string(nil), path...), k), reachable); err != nil {
					return err
				}
			}
		}
		for _, kw := range headerNested {
			v, ok := m[kw]
			if !ok {
				continue
			}
			var kids []any
			switch x := v.(type) {
			case []any:
				kids = x
			case map[string]any:
				if headerMaps[kw] {
					for _, k := range schemaKeys(x) {
						kids = append(kids, x[k])
					}
				} else {
					kids = []any{x}
				}
			default:
				kids = []any{x}
			}
			for _, kid := range kids {
				if err := walk(kid, append(append([]string(nil), path...), "<"+kw+">"), false); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(root, nil, true); err != nil {
		return nil, err
	}
	return out, nil
}

func headerPath(path []string) string {
	if len(path) == 0 {
		return "<root>"
	}
	return strings.Join(path, ".")
}

func schemaKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ErrHeaderValue is Claude Code 2.1.346's refusal of a marked argument
// whose value no header can carry ("Claude" reads "sxh").
var ErrHeaderValue = errors.New("sxh did not send the request: an argument that the event type's inputSchema marks with x-mcp-header has a value that a header cannot carry. It must be a boolean, a whole number under 2^53 in size, or text with no half of a surrogate pair. List the server's events before you subscribe again.")

// ErrHeadersRefused: the server refused the headers (SEP-2243's
// HeaderMismatch, -32020 / HTTP 400).
var ErrHeadersRefused = &RPCError{Code: CodeHeaderMismatch, Message: "the headers were refused"}

// ParamHeaders returns the headers of the marked arguments of args. An
// absent or null argument sends no header.
func ParamHeaders(params []HeaderParam, args json.RawMessage) (map[string]string, error) {
	if len(params) == 0 {
		return nil, nil
	}
	var root map[string]json.RawMessage
	if len(args) > 0 && string(args) != "null" {
		if err := json.Unmarshal(args, &root); err != nil {
			return nil, ErrHeaderValue
		}
	}
	out := map[string]string{}
	for _, p := range params {
		raw, ok := lookupArg(root, p.Path)
		if !ok {
			continue
		}
		v, err := headerValue(raw)
		if err != nil {
			return nil, err
		}
		out[ParamHeaderPrefix+p.Name] = encodeHeaderValue(v)
	}
	return out, nil
}

// lookupArg follows a path in the arguments; ok is false for an absent
// or null value.
func lookupArg(root map[string]json.RawMessage, path []string) (json.RawMessage, bool) {
	cur := root
	for i, k := range path {
		raw, ok := cur[k]
		if !ok || string(bytes.TrimSpace(raw)) == "null" {
			return nil, false
		}
		if i == len(path)-1 {
			return raw, true
		}
		var next map[string]json.RawMessage
		if json.Unmarshal(raw, &next) != nil {
			return nil, false
		}
		cur = next
	}
	return nil, false
}

// headerValue is a value's text in a header: a boolean, a whole number
// under 2^53 in size, or text with no half of a surrogate pair.
func headerValue(raw json.RawMessage) (string, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return "", ErrHeaderValue
	}
	switch raw[0] {
	case 't', 'f':
		var b bool
		if json.Unmarshal(raw, &b) != nil {
			return "", ErrHeaderValue
		}
		return strconv.FormatBool(b), nil
	case '"':
		if loneSurrogate(raw) {
			return "", ErrHeaderValue
		}
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return "", ErrHeaderValue
		}
		return s, nil
	case '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		f, err := strconv.ParseFloat(string(raw), 64)
		if err != nil || math.IsInf(f, 0) || f != math.Trunc(f) || math.Abs(f) > 1<<53-1 {
			return "", ErrHeaderValue
		}
		return strconv.FormatInt(int64(f), 10), nil
	}
	return "", ErrHeaderValue
}

// loneSurrogate reports a JSON string literal with a \uD800-\uDFFF
// escape that is not half of a pair.
func loneSurrogate(lit []byte) bool {
	s := string(lit)
	for i := 0; i+1 < len(s); i++ {
		if s[i] != '\\' {
			continue
		}
		if s[i+1] != 'u' || i+6 > len(s) {
			i++
			continue
		}
		r, err := strconv.ParseUint(s[i+2:i+6], 16, 32)
		if err != nil {
			return true
		}
		switch {
		case utf16.IsSurrogate(rune(r)) && r < 0xDC00:
			if i+12 > len(s) || s[i+6:i+8] != `\u` {
				return true
			}
			lo, err := strconv.ParseUint(s[i+8:i+12], 16, 32)
			if err != nil || lo < 0xDC00 || lo > 0xDFFF {
				return true
			}
			i += 11
		case utf16.IsSurrogate(rune(r)):
			return true // a low half alone
		default:
			i += 5
		}
	}
	return false
}

// encodeHeaderValue is the SDK's `Ea`: the value itself, or
// "=?base64?<base64>?=" when a header cannot hold it as it is.
func encodeHeaderValue(v string) string {
	if !needsBase64(v) {
		return v
	}
	return "=?base64?" + base64.StdEncoding.EncodeToString([]byte(v)) + "?="
}

func needsBase64(v string) bool {
	if v == "" || strings.HasPrefix(v, "=?base64?") && strings.HasSuffix(v, "?=") || v != strings.TrimSpace(v) {
		return true
	}
	for _, r := range v {
		if r != '\t' && (r < 0x20 || r > 0x7e) {
			return true
		}
	}
	return false
}

// requestHeadersKey carries the extra headers of one HTTP request.
type requestHeadersKey struct{}

// withRequestHeaders returns ctx carrying headers the HTTP transport
// adds to the request sent with it.
func withRequestHeaders(ctx context.Context, h map[string]string) context.Context {
	if len(h) == 0 {
		return ctx
	}
	return context.WithValue(ctx, requestHeadersKey{}, h)
}

func requestHeadersFrom(ctx context.Context) map[string]string {
	h, _ := ctx.Value(requestHeadersKey{}).(map[string]string)
	return h
}

// headersRefused reports a request the server refused for its headers.
func headersRefused(err error) bool {
	var rpc *RPCError
	if errors.As(err, &rpc) && rpc.Code == CodeHeaderMismatch {
		return true
	}
	var hs *httpStatusError
	return errors.As(err, &hs) && hs.Status == 400 && strings.Contains(hs.Body, strconv.Itoa(CodeHeaderMismatch))
}
