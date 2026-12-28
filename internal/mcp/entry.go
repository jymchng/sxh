package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	neturl "net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/config"
)

// A server entry is the JSON object of one server in a "mcpServers"
// map, with the shape Claude Code writes:
//
//	{"type":"stdio","command":"npx","args":["-y","srv"],"env":{}}
//	{"type":"http","url":"https://mcp.example.com/mcp","headers":{"X-Key":"v"}}
//	{"type":"sse","url":"https://mcp.example.com/sse"}
//
// "type" may be left out of a stdio entry; "streamable-http" is read as
// "http". Entries are kept as written (key order included) in the
// files; ParseEntry gives the definition sxh runs.

// Field is one key of a JSON object, in the order of the document.
type Field struct {
	Key   string
	Value json.RawMessage
}

// Object is a JSON object that keeps the order of its keys, as the
// configuration files do when Claude Code rewrites them.
type Object []Field

// SyntaxError is a JSON document that does not parse; Index is the
// byte (0-based) where it fails, as Claude Code reports it.
type SyntaxError struct {
	Err   error
	Index int
}

func (e *SyntaxError) Error() string { return e.Err.Error() }
func (e *SyntaxError) Unwrap() error { return e.Err }

// Position gives the 1-based line and column of byte i of data.
func Position(data []byte, i int) (line, column int) {
	i = min(max(i, 0), len(data))
	before := data[:i]
	line = bytes.Count(before, []byte("\n")) + 1
	return line, i - (bytes.LastIndexByte(before, '\n') + 1) + 1
}

// ParseObject decodes a JSON object. An empty or null document is an
// empty object. A syntax error is a *SyntaxError.
func ParseObject(data []byte) (Object, error) {
	orig := data
	lead := len(data) - len(bytes.TrimLeft(data, " \t\r\n"))
	data = bytes.TrimSpace(data)
	if len(data) == 0 || bytes.Equal(data, []byte("null")) {
		return Object{}, nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	syntax := func(err error) error {
		var se *json.SyntaxError
		switch {
		case errors.As(err, &se):
			return &SyntaxError{Err: err, Index: lead + int(se.Offset) - 1}
		case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
			return &SyntaxError{Err: err, Index: len(orig)}
		}
		return err
	}
	tok, err := dec.Token()
	if err != nil {
		return nil, syntax(err)
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, errors.New("not a JSON object")
	}
	out := Object{}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return nil, syntax(err)
		}
		key, _ := kt.(string)
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, syntax(err)
		}
		out = out.Set(key, raw)
	}
	if _, err := dec.Token(); err != nil {
		return nil, syntax(err)
	}
	if dec.More() {
		i := int(dec.InputOffset())
		for i < len(data) && strings.ContainsRune(" \t\r\n", rune(data[i])) {
			i++
		}
		return nil, &SyntaxError{Err: errors.New("data after the JSON object"), Index: lead + i}
	}
	return out, nil
}

// Get returns the value of key.
func (o Object) Get(key string) (json.RawMessage, bool) {
	for _, f := range o {
		if f.Key == key {
			return f.Value, true
		}
	}
	return nil, false
}

// Has reports whether key is present.
func (o Object) Has(key string) bool { _, ok := o.Get(key); return ok }

// Set replaces the value of key in place, or appends the key.
func (o Object) Set(key string, value json.RawMessage) Object {
	for i := range o {
		if o[i].Key == key {
			o[i].Value = value
			return o
		}
	}
	return append(o, Field{Key: key, Value: value})
}

// Delete removes key.
func (o Object) Delete(key string) Object {
	for i := range o {
		if o[i].Key == key {
			return append(o[:i:i], o[i+1:]...)
		}
	}
	return o
}

// Keys lists the keys in document order.
func (o Object) Keys() []string {
	out := make([]string, len(o))
	for i, f := range o {
		out[i] = f.Key
	}
	return out
}

// MarshalJSON writes the keys in order.
func (o Object) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, f := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(f.Key)
		b.Write(k)
		b.WriteByte(':')
		if len(f.Value) == 0 {
			b.WriteString("null")
		} else {
			b.Write(f.Value)
		}
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// Indented is the object as Claude Code writes its files: two spaces,
// no trailing newline.
func (o Object) Indented() []byte {
	raw, _ := o.MarshalJSON()
	var b bytes.Buffer
	if err := json.Indent(&b, raw, "", "  "); err != nil {
		return raw
	}
	return b.Bytes()
}

// ErrInvalidEntry marks a server entry that is not valid; the message
// is Claude Code's.
var ErrInvalidEntry = errors.New("mcp: invalid server entry")

func entryErr(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidEntry, fmt.Sprintf(format, a...))
}

// EntryMessage is the text of an entry error without the sentinel.
func EntryMessage(err error) string {
	return strings.TrimPrefix(err.Error(), ErrInvalidEntry.Error()+": ")
}

// JSONKind names a JSON value as Claude Code's validator does.
func JSONKind(raw json.RawMessage) string { return jsonKind(raw) }

// jsonKind names a JSON value as Claude Code's validator does.
func jsonKind(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return "undefined"
	}
	switch raw[0] {
	case '"':
		return "string"
	case '{':
		return "object"
	case '[':
		return "array"
	case 't', 'f':
		return "boolean"
	case 'n':
		return "null"
	}
	return "number"
}

func entryString(o Object, key string, required bool) (string, bool, error) {
	raw, ok := o.Get(key)
	if !ok {
		if required {
			return "", false, entryErr("%s: expected string, received undefined", key)
		}
		return "", false, nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", true, entryErr("%s: expected string, received %s", key, jsonKind(raw))
	}
	return s, true, nil
}

func entryStringMap(o Object, key string) (Object, map[string]string, bool, error) {
	raw, ok := o.Get(key)
	if !ok {
		return nil, nil, false, nil
	}
	if jsonKind(raw) != "object" {
		return nil, nil, true, entryErr("%s: expected record, received %s", key, jsonKind(raw))
	}
	obj, err := ParseObject(raw)
	if err != nil {
		return nil, nil, true, entryErr("%s: expected record, received %s", key, jsonKind(raw))
	}
	m := make(map[string]string, len(obj))
	for _, f := range obj {
		var s string
		if err := json.Unmarshal(f.Value, &s); err != nil {
			return nil, nil, true, entryErr("%s.%s: expected string, received %s", key, f.Key, jsonKind(f.Value))
		}
		m[f.Key] = s
	}
	return obj, m, true, nil
}

// Entry is a parsed server entry.
type Entry struct {
	// Type is "stdio", "http", "sse" or "ws".
	Type string
	// Written is the entry as Claude Code stores it: its schema's keys in
	// the schema's order, "streamable-http" written "http", a stdio
	// entry's "args" defaulted to [], keys the schema does not know
	// dropped (as "cwd" and "disabled" are).
	Written Object
	// Server is the definition, before ${VAR} expansion.
	Server config.MCPServer
	// TimeoutMS is the entry's "timeout" in milliseconds (0: none).
	TimeoutMS int64
	// HasTimeout says that the entry sets "timeout".
	HasTimeout bool
	// HeadersHelper is a command whose output (a JSON object) gives
	// headers of a remote server, over "headers".
	HeadersHelper string
	// AlwaysLoad keeps the server's tools loaded (never deferred to the
	// tool search).
	AlwaysLoad bool
	// AuthServerMetadataURL is oauth.authServerMetadataUrl: the
	// authorization server metadata, instead of discovery.
	AuthServerMetadataURL string
}

// maxURLLength is Claude Code's limit of a server URL.
const maxURLLength = 65536

// entryReader validates the keys of one entry in schema order.
type entryReader struct {
	in  Object
	out Object
	err error
}

func (r *entryReader) fail(err error) {
	if r.err == nil {
		r.err = err
	}
}

func (r *entryReader) put(key string, v json.RawMessage) { r.out = r.out.Set(key, v) }

func (r *entryReader) str(key string, required bool) (string, bool) {
	if r.err != nil {
		return "", false
	}
	s, has, err := entryString(r.in, key, required)
	if err != nil {
		r.fail(err)
		return "", false
	}
	if has {
		v, _ := json.Marshal(s)
		r.put(key, v)
	}
	return s, has
}

func (r *entryReader) boolean(key string) bool {
	raw, ok := r.in.Get(key)
	if !ok || r.err != nil {
		return false
	}
	var b bool
	if jsonKind(raw) != "boolean" || json.Unmarshal(raw, &b) != nil {
		r.fail(entryErr("%s: expected boolean, received %s", key, jsonKind(raw)))
		return false
	}
	r.put(key, raw)
	return b
}

// positiveInt reads a positive integer (zod's int().positive()).
func positiveInt(raw json.RawMessage, path string) (int64, error) {
	if jsonKind(raw) != "number" {
		return 0, entryErr("%s: expected number, received %s", path, jsonKind(raw))
	}
	var f float64
	if err := json.Unmarshal(raw, &f); err != nil {
		return 0, entryErr("%s: expected number, received %s", path, jsonKind(raw))
	}
	if f != float64(int64(f)) {
		return 0, entryErr("%s: Invalid input: expected int, received number", path)
	}
	if f <= 0 {
		return 0, entryErr("%s: Too small: expected number to be >0", path)
	}
	return int64(f), nil
}

func (r *entryReader) stringMap(key string) map[string]string {
	if r.err != nil {
		return nil
	}
	obj, m, has, err := entryStringMap(r.in, key)
	if err != nil {
		r.fail(err)
		return nil
	}
	if has {
		v, _ := obj.MarshalJSON()
		r.put(key, v)
	}
	return m
}

func (r *entryReader) url() string {
	u, _ := r.str("url", true)
	if r.err == nil && len(u) > maxURLLength {
		r.fail(entryErr("url: url is too long"))
	}
	return u
}

func (r *entryReader) timeout(e *Entry) {
	raw, ok := r.in.Get("timeout")
	if !ok || r.err != nil {
		return
	}
	n, err := positiveInt(raw, "timeout")
	if err != nil {
		r.fail(err)
		return
	}
	e.TimeoutMS, e.HasTimeout = n, true
	r.put("timeout", raw)
}

// oauth reads the "oauth" object of an HTTP or SSE entry.
func (r *entryReader) oauth(e *Entry) {
	raw, ok := r.in.Get("oauth")
	if !ok || r.err != nil {
		return
	}
	if jsonKind(raw) != "object" {
		r.fail(entryErr("oauth: expected object, received %s", jsonKind(raw)))
		return
	}
	in, err := ParseObject(raw)
	if err != nil {
		r.fail(entryErr("oauth: expected object, received %s", jsonKind(raw)))
		return
	}
	sub := &entryReader{in: in}
	oa := &config.MCPOAuth{}
	if id, has := sub.str("clientId", false); has {
		oa.ClientID = id
	}
	if raw, ok := in.Get("callbackPort"); ok && sub.err == nil {
		n, err := positiveInt(raw, "callbackPort")
		if err != nil {
			sub.fail(err)
		} else {
			oa.CallbackPort = int(n)
			sub.put("callbackPort", raw)
		}
	}
	if u, has := sub.str("authServerMetadataUrl", false); has && sub.err == nil {
		switch {
		case len(u) > 4096:
			sub.fail(entryErr("authServerMetadataUrl: authServerMetadataUrl is too long"))
		case !validURL(u):
			sub.fail(entryErr("authServerMetadataUrl: Invalid URL"))
		case !strings.HasPrefix(u, "https://"):
			sub.fail(entryErr("authServerMetadataUrl: authServerMetadataUrl must use https://"))
		}
		e.AuthServerMetadataURL = u
	}
	if s, has := sub.str("scopes", false); has && sub.err == nil {
		if s == "" {
			sub.fail(entryErr("scopes: Too small: expected string to have >=1 characters"))
		}
		oa.Scope = s
	}
	// oauth.xaa went with Claude Code 2.1.352's XAA sign-in: it is an
	// unknown key now, dropped like the others, whatever its type.
	if sub.err != nil {
		r.fail(entryErr("oauth.%s", EntryMessage(sub.err)))
		return
	}
	v, _ := sub.out.MarshalJSON()
	r.put("oauth", v)
	e.Server.OAuth = oa
}

func validURL(s string) bool {
	u, err := neturl.Parse(s)
	return err == nil && u.Scheme != "" && (u.Host != "" || u.Opaque != "")
}

// copyRaw keeps a key whose value Claude Code's schema accepts without a
// function in sxh (tools, toolPermissions, orgMaxPermission), after a
// light check of its JSON kind.
func (r *entryReader) copyRaw(key string, kinds ...string) {
	raw, ok := r.in.Get(key)
	if !ok || r.err != nil {
		return
	}
	k := jsonKind(raw)
	for _, want := range kinds {
		if k == want {
			r.put(key, raw)
			return
		}
	}
	r.fail(entryErr("%s: expected %s, received %s", key, kinds[0], k))
}

// ParseEntry validates one server entry with Claude Code's schema and
// messages (the messages follow "Invalid configuration: ").
func ParseEntry(raw json.RawMessage) (*Entry, error) {
	if jsonKind(raw) != "object" {
		return nil, entryErr("not a JSON object. Check its quotes, commas and braces.")
	}
	o, err := ParseObject(raw)
	if err != nil {
		return nil, entryErr("not a JSON object. Check its quotes, commas and braces.")
	}
	hasType, hasCommand := o.Has("type"), o.Has("command")
	switch {
	case !hasType && !hasCommand && o.Has("url"):
		return nil, entryErr(`it has a "url" but no "type". Add "type": "http" (or "sse" / "ws").`)
	case !hasType && !hasCommand && o.Has("mcpServers"):
		return nil, entryErr(`leave out the "mcpServers" wrapper and the server name. Pass only the settings inside them.`)
	case !hasType && !hasCommand:
		return nil, entryErr(`it needs a "command" for a local server, or a "type" and a "url" for a remote one.`)
	}
	typ := "stdio"
	if hasType {
		t, _, terr := entryString(o, "type", true)
		if terr != nil {
			return nil, entryErr(`unknown "type". Use "stdio", "sse", "http" (or "streamable-http") or "ws".`)
		}
		typ = t
	}
	e := &Entry{}
	r := &entryReader{in: o}
	switch typ {
	case "stdio":
		e.Type = "stdio"
		if hasType {
			r.put("type", json.RawMessage(`"stdio"`))
		}
		cmd, _ := r.str("command", true)
		if r.err == nil && cmd == "" {
			r.fail(entryErr("command: Command cannot be empty"))
		}
		e.Server.Command = cmd
		if raw, ok := o.Get("args"); ok && r.err == nil {
			if jsonKind(raw) != "array" {
				r.fail(entryErr("args: expected array, received %s", jsonKind(raw)))
			} else {
				var items []json.RawMessage
				_ = json.Unmarshal(raw, &items)
				for i, it := range items {
					var s string
					if jsonKind(it) != "string" || json.Unmarshal(it, &s) != nil {
						r.fail(entryErr("args.%d: expected string, received %s", i, jsonKind(it)))
						break
					}
					e.Server.Args = append(e.Server.Args, s)
				}
				r.put("args", raw)
			}
		} else if r.err == nil {
			r.put("args", json.RawMessage("[]"))
		}
		e.Server.Env = r.stringMap("env")
		r.timeout(e)
		e.AlwaysLoad = r.boolean("alwaysLoad")
		r.boolean("bareElicitationCapability")
	case "http", "streamable-http", "sse":
		e.Type = typ
		if typ == "streamable-http" {
			e.Type = "http"
		}
		t, _ := json.Marshal(e.Type)
		r.put("type", t)
		e.Server.URL, e.Server.Type = r.url(), e.Type
		e.Server.Headers = r.stringMap("headers")
		e.HeadersHelper, _ = r.str("headersHelper", false)
		r.oauth(e)
		r.timeout(e)
		if raw, ok := o.Get("request_timeout_ms"); ok && !e.HasTimeout && r.err == nil {
			// Claude Code folds this wire hint into "timeout" (at most
			// 300000) and ignores a value that is not a positive integer.
			if n, err := positiveInt(raw, "request_timeout_ms"); err == nil {
				if n > 300000 {
					n = 300000
				}
				e.TimeoutMS, e.HasTimeout = n, true
				r.put("timeout", json.RawMessage(strconv.FormatInt(n, 10)))
			}
		}
		r.copyRaw("tools", "array")
		e.AlwaysLoad = r.boolean("alwaysLoad")
		if raw, ok := o.Get("displayName"); ok && jsonKind(raw) == "string" {
			r.put("displayName", raw)
		}
		r.boolean("bareElicitationCapability")
		r.boolean("discoveryCache")
		r.copyRaw("toolPermissions", "object")
		if raw, ok := o.Get("orgMaxPermission"); ok && r.err == nil {
			var s string
			switch {
			case jsonKind(raw) == "null":
				r.put("orgMaxPermission", raw)
			case json.Unmarshal(raw, &s) == nil && s == "allow":
				// dropped, as Claude Code does
			case jsonKind(raw) == "string":
				r.put("orgMaxPermission", raw)
			default:
				r.put("orgMaxPermission", json.RawMessage(`"malformed"`))
			}
		}
	case "ws":
		e.Type = "ws"
		r.put("type", json.RawMessage(`"ws"`))
		e.Server.URL, e.Server.Type = r.url(), "ws"
		e.Server.Headers = r.stringMap("headers")
		e.HeadersHelper, _ = r.str("headersHelper", false)
		r.timeout(e)
		e.AlwaysLoad = r.boolean("alwaysLoad")
		r.boolean("bareElicitationCapability")
	default:
		return nil, entryErr(`unknown "type". Use "stdio", "sse", "http" (or "streamable-http") or "ws".`)
	}
	if r.err != nil {
		return nil, r.err
	}
	e.Written = r.out
	return e, nil
}

// StdioEntry builds the entry "sxh mcp add" writes for a stdio server.
func StdioEntry(command string, args []string, env Object) json.RawMessage {
	if args == nil {
		args = []string{}
	}
	if env == nil {
		env = Object{}
	}
	c, _ := json.Marshal(command)
	a, _ := json.Marshal(args)
	e, _ := env.MarshalJSON()
	out, _ := Object{{"type", json.RawMessage(`"stdio"`)}, {"command", c}, {"args", a}, {"env", e}}.MarshalJSON()
	return out
}

// RemoteEntry builds the entry "sxh mcp add" writes for an HTTP or SSE
// server. headers and oauth are left out when nil.
func RemoteEntry(typ, url string, headers Object, oauth *config.MCPOAuth) json.RawMessage {
	t, _ := json.Marshal(typ)
	u, _ := json.Marshal(url)
	o := Object{{"type", t}, {"url", u}}
	if headers != nil {
		h, _ := headers.MarshalJSON()
		o = o.Set("headers", h)
	}
	if oauth != nil {
		oa := Object{}
		if oauth.ClientID != "" {
			v, _ := json.Marshal(oauth.ClientID)
			oa = oa.Set("clientId", v)
		}
		if oauth.CallbackPort != 0 {
			v, _ := json.Marshal(oauth.CallbackPort)
			oa = oa.Set("callbackPort", v)
		}
		v, _ := oa.MarshalJSON()
		o = o.Set("oauth", v)
	}
	out, _ := o.MarshalJSON()
	return out
}

// nameRE is Claude Code's rule for names given to "mcp add".
var badNameRE = regexp.MustCompile(`[^a-zA-Z0-9_-]`)

// CheckName vets a server name for "mcp add" with Claude Code's message.
func CheckName(name string) error {
	if name == "" || badNameRE.MatchString(name) {
		return fmt.Errorf("Invalid name %s. Names can only contain letters, numbers, hyphens, and underscores.", name)
	}
	return nil
}

// ---- ${VAR} expansion ----

var envRefRE = regexp.MustCompile(`\$\{([^}]+)\}`)

// Getenv looks a variable up; os.LookupEnv by default.
type Getenv func(string) (string, bool)

// ExpandString replaces ${VAR} and ${VAR:-default} as Claude Code does:
// a variable that is set (even empty) gives its value, an unset one its
// default, and an unset one without a default stays as written and is
// reported in missing.
func ExpandString(s string, getenv Getenv) (out string, missing []string) {
	if getenv == nil {
		getenv = os.LookupEnv
	}
	out = envRefRE.ReplaceAllStringFunc(s, func(m string) string {
		body := m[2 : len(m)-1]
		name, def, hasDef := strings.Cut(body, ":-")
		if v, ok := getenv(name); ok {
			return v
		}
		if hasDef {
			return def
		}
		missing = append(missing, name)
		return m
	})
	return out, missing
}

// MaskString shows a value as written with every reference reduced to
// ${VAR} (a default may hold a secret).
func MaskString(s string) string {
	return envRefRE.ReplaceAllStringFunc(s, func(m string) string {
		name, _, _ := strings.Cut(m[2:len(m)-1], ":-")
		return "${" + name + "}"
	})
}

// HasEnvRef reports a ${VAR} reference in the fields Claude Code
// expands (command, args, env values, url, header values).
func HasEnvRef(s config.MCPServer) bool {
	has := func(v string) bool { return envRefRE.MatchString(v) }
	if has(s.Command) || has(s.URL) {
		return true
	}
	for _, a := range s.Args {
		if has(a) {
			return true
		}
	}
	for _, v := range s.Env {
		if has(v) {
			return true
		}
	}
	for _, v := range s.Headers {
		if has(v) {
			return true
		}
	}
	return false
}

// ExpandServer expands the references of a definition and lists the
// variables that are not set (sorted, once each).
func ExpandServer(s config.MCPServer, getenv Getenv) (config.MCPServer, []string) {
	seen := map[string]bool{}
	var missing []string
	ex := func(v string) string {
		out, miss := ExpandString(v, getenv)
		for _, m := range miss {
			if !seen[m] {
				seen[m] = true
				missing = append(missing, m)
			}
		}
		return out
	}
	s.Command, s.URL, s.Cwd = ex(s.Command), ex(s.URL), ex(s.Cwd)
	if len(s.Args) > 0 {
		args := make([]string, len(s.Args))
		for i, a := range s.Args {
			args[i] = ex(a)
		}
		s.Args = args
	}
	exMap := func(m map[string]string) map[string]string {
		if len(m) == 0 {
			return m
		}
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := make(map[string]string, len(m))
		for _, k := range keys {
			out[k] = ex(m[k])
		}
		return out
	}
	s.Env, s.Headers = exMap(s.Env), exMap(s.Headers)
	sort.Strings(missing)
	return s, missing
}

func expandServer(s config.MCPServer) config.MCPServer {
	out, _ := ExpandServer(s, nil)
	return out
}
