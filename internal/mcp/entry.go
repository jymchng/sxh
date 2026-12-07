package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"sort"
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

// ParseObject decodes a JSON object. An empty or null document is an
// empty object.
func ParseObject(data []byte) (Object, error) {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || bytes.Equal(data, []byte("null")) {
		return Object{}, nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, errors.New("not a JSON object")
	}
	out := Object{}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, _ := kt.(string)
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, err
		}
		out = out.Set(key, raw)
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, errors.New("data after the JSON object")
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
	// Written is the entry as it is stored: the keys sxh knows, in
	// Claude Code's order, unknown keys dropped.
	Written Object
	// Server is the definition, before ${VAR} expansion.
	Server config.MCPServer
	// TimeoutMS is the entry's "timeout" in milliseconds (0: none).
	TimeoutMS int64
	// HasTimeout says that the entry sets "timeout".
	HasTimeout bool
}

// ParseEntry validates one server entry with Claude Code's rules and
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
	written := Object{}
	keep := func(key string) {
		if v, ok := o.Get(key); ok {
			written = written.Set(key, v)
		}
	}
	timeout := func() error {
		raw, ok := o.Get("timeout")
		if !ok {
			return nil
		}
		var n float64
		if err := json.Unmarshal(raw, &n); err != nil || jsonKind(raw) != "number" {
			return entryErr("timeout: expected number, received %s", jsonKind(raw))
		}
		e.TimeoutMS, e.HasTimeout = int64(n), true
		keep("timeout")
		return nil
	}
	disabled := func() error {
		raw, ok := o.Get("disabled")
		if !ok {
			return nil
		}
		if err := json.Unmarshal(raw, &e.Server.Disabled); err != nil {
			return entryErr("disabled: expected boolean, received %s", jsonKind(raw))
		}
		keep("disabled")
		return nil
	}
	switch typ {
	case "stdio":
		e.Type = "stdio"
		if hasType {
			keep("type")
		}
		cmd, _, err := entryString(o, "command", true)
		if err != nil {
			return nil, err
		}
		if cmd == "" {
			return nil, entryErr("command: Command cannot be empty")
		}
		keep("command")
		e.Server.Command = cmd
		if raw, ok := o.Get("args"); ok {
			if jsonKind(raw) != "array" {
				return nil, entryErr("args: expected array, received %s", jsonKind(raw))
			}
			var items []json.RawMessage
			_ = json.Unmarshal(raw, &items)
			for i, it := range items {
				var s string
				if err := json.Unmarshal(it, &s); err != nil {
					return nil, entryErr("args.%d: expected string, received %s", i, jsonKind(it))
				}
				e.Server.Args = append(e.Server.Args, s)
			}
			keep("args")
		} else {
			written = written.Set("args", json.RawMessage("[]"))
		}
		_, env, has, err := entryStringMap(o, "env")
		if err != nil {
			return nil, err
		}
		if has {
			keep("env")
			e.Server.Env = env
		}
		if cwd, has, err := entryString(o, "cwd", false); err != nil {
			return nil, err
		} else if has {
			keep("cwd")
			e.Server.Cwd = cwd
		}
	case "http", "streamable-http", "sse", "ws":
		e.Type = typ
		if typ == "streamable-http" {
			e.Type = "http"
		}
		keep("type")
		u, _, err := entryString(o, "url", true)
		if err != nil {
			return nil, err
		}
		keep("url")
		e.Server.URL, e.Server.Type = u, e.Type
		_, headers, has, err := entryStringMap(o, "headers")
		if err != nil {
			return nil, err
		}
		if has {
			keep("headers")
			e.Server.Headers = headers
		}
		if raw, ok := o.Get("oauth"); ok && e.Type != "ws" {
			if jsonKind(raw) != "object" {
				return nil, entryErr("oauth: expected object, received %s", jsonKind(raw))
			}
			var oa config.MCPOAuth
			if err := json.Unmarshal(raw, &oa); err != nil {
				return nil, entryErr("oauth: %s", strings.TrimPrefix(err.Error(), "json: "))
			}
			if oa.CallbackPort < 0 || oa.CallbackPort > 65535 {
				return nil, entryErr("oauth.callbackPort: Too big: expected number to be <=65535")
			}
			keep("oauth")
			e.Server.OAuth = &oa
		}
	default:
		return nil, entryErr(`unknown "type". Use "stdio", "sse", "http" (or "streamable-http") or "ws".`)
	}
	if err := timeout(); err != nil {
		return nil, err
	}
	if err := disabled(); err != nil {
		return nil, err
	}
	e.Written = written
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
