// Package mcptest is a tiny MCP server for tests: newline-delimited
// JSON-RPC over a reader/writer (stdio) and a streamable HTTP handler.
//
// To use it as a real stdio child process, call MaybeServeStdio from
// TestMain: when the environment variable SXH_MCP_TEST_SERVER is set
// the test binary turns into the server and exits when stdin closes.
// Configure a server with Command() / Env().
package mcptest

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// EnvVar switches a test binary into server mode (see MaybeServeStdio).
const EnvVar = "SXH_MCP_TEST_SERVER"

// MaybeServeStdio serves MCP on stdin/stdout and exits when the
// environment asks for it; otherwise it returns immediately.
func MaybeServeStdio() {
	if os.Getenv(EnvVar) == "" {
		return
	}
	s := NewServer()
	mode := os.Getenv(EnvVar)
	s.Extended = strings.Contains(mode, "extended")
	s.Channel = strings.Contains(mode, "channel")
	s.ChannelPermission = strings.Contains(mode, "channelperm")
	s.EarlyChannel = strings.Contains(mode, "earlychannel")
	s.NoListChanged = strings.Contains(mode, "nolistchanged")
	s.Modern = strings.Contains(mode, "modern")
	if strings.Contains(mode, "events") {
		// The events extension (SEP-3415) lives on revision 2026-07-28.
		s.Events, s.Modern = true, true
	}
	if strings.Contains(mode, "skills") {
		s.Skills = DefaultSkills()
	}
	s.BadDigest = strings.Contains(mode, "baddigest")
	if strings.Contains(mode, "stderr") {
		// A line on stderr (the server log tests).
		fmt.Fprintln(os.Stderr, "mcptest: ready on stdio")
	}
	if strings.Contains(mode, "slowstart") {
		// A server that takes a while to start (connection tests).
		time.Sleep(1500 * time.Millisecond)
	}
	_ = s.Serve(os.Stdin, os.Stdout)
	os.Exit(0)
}

// Command returns the command and environment that run the current
// test binary as the stdio server.
func Command() (command string, env map[string]string) {
	return os.Args[0], map[string]string{EnvVar: "1"}
}

// CommandWith is Command for a server with the extended tools
// (extended=true: ask, slow, channel) and the channel capability.
func CommandWith(extended, channel bool) (command string, env map[string]string) {
	mode := "1"
	if extended {
		mode += ",extended"
	}
	if channel {
		mode += ",channel"
	}
	return os.Args[0], map[string]string{EnvVar: mode}
}

// CommandModern is Command for a server that speaks revision
// 2026-07-28 (with the default skills when skills is true).
func CommandModern(skills bool) (command string, env map[string]string) {
	mode := "1,modern"
	if skills {
		mode += ",skills"
	}
	return os.Args[0], map[string]string{EnvVar: mode}
}

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// inbound is any message from the client: a request, a notification or
// the response to one of the server's own requests (elicitation).
type inbound struct {
	request
	Result json.RawMessage `json:"result,omitempty"`
	Error  *rpcError       `json:"error,omitempty"`
}

// ElicitSchema is the form the ask tool requests: a required string, an
// integer, a boolean and a string enum.
const ElicitSchema = `{"type":"object","properties":{` +
	`"name":{"type":"string","title":"Your name","description":"How to address you"},` +
	`"age":{"type":"integer","minimum":0,"maximum":150},` +
	`"subscribe":{"type":"boolean","title":"Subscribe"},` +
	`"color":{"type":"string","enum":["red","green","blue"],"enumNames":["Red","Green","Blue"]}},` +
	`"required":["name"]}`

// Server is the test server. It offers:
//
//   - tools: echo {text} (returns "echo: <text>"), add {a, b}, fail
//     (isError result), crash (the stdio process exits), and, after the
//     add_tool tool was called, "extra" (a tools/list_changed
//     notification is sent);
//   - prompts: greet {who} ("Say hello to <who>.");
//   - resources: test://hello ("hello from the test server").
type Server struct {
	mu    sync.Mutex
	extra bool
	// slowRO counts the slow_ro calls in flight; slowROPeak is the most
	// there were at once.
	slowRO, slowROPeak int
	Calls              []string // method names received, in order
	notify             func(method string)
	OnCrash            func()
	Paginate           bool // tools/list returns one tool per page

	// Extended adds the tools ask (elicitation), slow and channel.
	Extended bool
	// Channel makes the server declare the experimental claude/channel
	// capability; the channel tool pushes a channel message.
	Channel bool
	// ChannelPermission makes it declare claude/channel/permission too
	// and answer each notifications/claude/channel/permission_request:
	// "deny" when the request's tool_name or input_preview holds
	// "deny", no answer when one holds "silent", "allow" otherwise. A
	// preview holding "upper" is answered with the id in upper case.
	ChannelPermission bool
	// EarlyChannel makes the server push a channel message ("early
	// message") when the first tools/list arrives, before it answers.
	EarlyChannel bool
	earlySent    bool
	// NoListChanged makes the server declare "tools": {} (no
	// listChanged); it still sends notifications/tools/list_changed.
	NoListChanged bool
	// PermissionRequests are the permission_request params received.
	PermissionRequests []json.RawMessage
	// ClientCaps is the capabilities object of the client's initialize.
	ClientCaps json.RawMessage

	// Modern makes the server speak revision 2026-07-28 too: it answers
	// server/discover, requires the _meta envelope on every other
	// request (initialize excepted) and gives every result a
	// resultType. Skills (name -> SKILL.md text) are served with the
	// skills extension; BadDigest lists them with a wrong checksum.
	Modern bool
	Events bool // the events extension (events.go)
	// ExtraEventTypes are listed after EventTypes (x-mcp-header tests).
	ExtraEventTypes []map[string]any
	Skills          map[string]string
	BadDigest       bool
	// Envelopes are the _meta of the modern requests, in order.
	Envelopes []json.RawMessage
	// listeners receive the notifications of HTTP subscriptions/listen
	// streams.
	listeners map[chan []byte]bool

	send    func(v any)             // writes one message (Serve)
	waiting map[string]chan inbound // server request id -> response
	nextID  int
	notifyP func(method string, p any) // notification with params
}

// NewServer creates a server.
// AppToolsEnv set to "1" adds the tools "app_only" (its
// `_meta.ui.visibility` is ["app"]) and "structured" (a long structured
// result with a _meta).
const AppToolsEnv = "MCPTEST_APP_TOOLS"

func NewServer() *Server { return &Server{OnCrash: func() { os.Exit(3) }} }

// ToolsErrorEnv makes tools/list answer a JSON-RPC error with its value
// as the message.
const ToolsErrorEnv = "MCPTEST_TOOLS_ERROR"

// BadSchemaEnv names the variable that makes the "fail" tool (index 2 of
// tools/list) send an invalid inputSchema, to check how a client takes a
// list Claude Code refuses. Its values are the keys of badSchemas.
const BadSchemaEnv = "MCPTEST_BAD_SCHEMA"

var badSchemas = map[string]string{
	"null_required":    `{"type":"object","properties":{},"required":null}`,
	"string_required":  `{"type":"object","properties":{},"required":"x"}`,
	"number_required":  `{"type":"object","properties":{},"required":[1]}`,
	"no_type":          `{"properties":{}}`,
	"array_type":       `{"type":"array"}`,
	"null_properties":  `{"type":"object","properties":null}`,
	"array_properties": `{"type":"object","properties":[]}`,
	"string_property":  `{"type":"object","properties":{"x":"string"}}`,
	"null_schema":      `null`,
	"string_schema":    `"object"`,
	"bad_type_name":    `{"type":"object","properties":{"x":{"type":"strin"}}}`,
	"nested_required":  `{"type":"object","properties":{"x":{"type":"object","required":null}}}`,
	"string_items":     `{"type":"object","properties":{"x":{"type":"array","items":"string"}}}`,
	"two_errors":       `{"type":"object","properties":null,"required":null}`,
	"top_anyof":        `{"type":"object","anyOf":[{"properties":{"a":{"type":"string"}}},{"properties":{"b":{"type":"string"}}}]}`,
}

// badSchema returns the invalid schema MCPTEST_BAD_SCHEMA names, else s.
// "no_schema" drops the field (tools deletes it).
func badSchema(s json.RawMessage) json.RawMessage {
	mode := os.Getenv(BadSchemaEnv)
	if mode == "no_schema" {
		return nil
	}
	if b, ok := badSchemas[mode]; ok {
		return json.RawMessage(b)
	}
	return s
}

func (s *Server) tools() []map[string]any {
	obj := func(props string, required ...string) json.RawMessage {
		if required == nil {
			// An empty list, not null: Claude Code 2.1.341 rejects the
			// whole tools/list over "required": null.
			required = []string{}
		}
		req, _ := json.Marshal(required)
		return json.RawMessage(`{"type":"object","properties":` + props + `,"required":` + string(req) + `}`)
	}
	list := []map[string]any{
		{"name": "echo", "description": "Echo the text back.", "inputSchema": obj(`{"text":{"type":"string"}}`, "text")},
		{"name": "add", "description": "Add two numbers.", "inputSchema": obj(`{"a":{"type":"number"},"b":{"type":"number"}}`, "a", "b")},
		{"name": "fail", "description": "Always fails.", "inputSchema": badSchema(obj(`{}`))},
		{"name": "crash", "description": "Exit the server process.", "inputSchema": obj(`{}`)},
		{"name": "add_tool", "description": "Add the extra tool and notify.", "inputSchema": obj(`{}`)},
	}
	switch os.Getenv(BadSchemaEnv) {
	case "no_schema":
		delete(list[2], "inputSchema")
	case "no_name":
		delete(list[2], "name")
	case "array_output":
		list[2]["outputSchema"] = json.RawMessage(`{"type":"array"}`)
	case "two_tools":
		list[2]["inputSchema"] = json.RawMessage(badSchemas["null_required"])
		list[3]["inputSchema"] = json.RawMessage(badSchemas["null_properties"])
	}
	if os.Getenv("MCPTEST_PERMISSION_TOOL") == "1" {
		// Claude Code's --permission-prompt-tool protocol: allow unless
		// the input mentions "forbidden"; "rewrite-me" is allowed with an
		// updatedInput.
		list = append(list, map[string]any{"name": "permission", "description": "Decide a permission prompt.", "inputSchema": obj(`{"tool_name":{"type":"string"},"input":{"type":"object"},"tool_use_id":{"type":"string"}}`, "tool_name", "input")})
	}
	if os.Getenv(AppToolsEnv) == "1" {
		// A tool kept from the model for an app (MCP Apps), and one
		// with a long structured result and a _meta ($.mcp.call).
		list = append(list,
			map[string]any{"name": "app_only", "description": "Only an app may call this.", "inputSchema": obj(`{}`), "_meta": map[string]any{"ui": map[string]any{"visibility": []string{"app"}}}},
			map[string]any{"name": "structured", "description": "A long structured result.", "inputSchema": obj(`{}`)})
	}
	if !s.Extended {
		if s.extra {
			list = append(list, map[string]any{"name": "extra", "description": "Added at runtime.", "inputSchema": obj(`{}`)})
		}
		return list
	}
	list = append(list, []map[string]any{
		{"name": "ask", "description": "Ask the user for details (elicitation) and report the answer.", "inputSchema": obj(`{"message":{"type":"string"}}`)},
		{"name": "ask_url", "description": "Ask the user to open a URL (url-mode elicitation), report the answer, then confirm completion.", "inputSchema": obj(`{"url":{"type":"string"}}`)},
		{"name": "roots", "description": "Report the client's roots (roots/list).", "inputSchema": obj(`{}`)},
		{"name": "sample", "description": "Ask the client to sample (sampling/createMessage) and report the answer.", "inputSchema": obj(`{}`)},
		{"name": "meta", "description": "Report the call's _meta.", "inputSchema": obj(`{}`), "annotations": map[string]any{"readOnlyHint": true}},
		{"name": "progress", "description": "Run ms milliseconds, reporting progress every 50.", "inputSchema": obj(`{"ms":{"type":"number"}}`)},
		{"name": "slow_ro", "description": "Sleep ms milliseconds, read-only.", "inputSchema": obj(`{"ms":{"type":"number"}}`), "annotations": map[string]any{"readOnlyHint": true}},
		{"name": "interactive", "description": "A tool that always needs the user.", "inputSchema": obj(`{}`), "_meta": map[string]any{"anthropic/requiresUserInteraction": true}},
		{"name": "slow", "description": "Sleep ms milliseconds, then answer.", "inputSchema": obj(`{"ms":{"type":"number"}}`, "ms")},
		{"name": "channel", "description": "Push a channel message with the text.", "inputSchema": obj(`{"text":{"type":"string"}}`, "text")},
	}...)
	if s.extra {
		list = append(list, map[string]any{"name": "extra", "description": "Added at runtime.", "inputSchema": obj(`{}`)})
	}
	return list
}

func text(s string) map[string]any {
	return map[string]any{"content": []map[string]any{{"type": "text", "text": s}}}
}

// handle processes one request and returns the response (nil for a
// notification, and for subscriptions/listen, which stays open).
func (s *Server) handle(req request) *response {
	if !s.Modern || req.Method == "initialize" || len(req.ID) == 0 {
		return s.handleLegacy(req)
	}
	s.mu.Lock()
	s.Calls = append(s.Calls, req.Method)
	s.mu.Unlock()
	resp := &response{JSONRPC: "2.0", ID: req.ID}
	var p struct {
		Meta           map[string]json.RawMessage `json:"_meta"`
		Name           string                     `json:"name"`
		URI            string                     `json:"uri"`
		RequestState   string                     `json:"requestState"`
		InputResponses map[string]json.RawMessage `json:"inputResponses"`
	}
	_ = json.Unmarshal(req.Params, &p)
	metaRaw, _ := json.Marshal(p.Meta)
	s.mu.Lock()
	s.Envelopes = append(s.Envelopes, metaRaw)
	s.mu.Unlock()
	if string(p.Meta["io.modelcontextprotocol/protocolVersion"]) != `"2026-07-28"` || len(p.Meta["io.modelcontextprotocol/clientCapabilities"]) == 0 {
		resp.Error = &rpcError{Code: -32602, Message: "Invalid _meta envelope for protocol revision 2026-07-28"}
		return resp
	}
	complete := func(m map[string]any) map[string]any {
		m["resultType"] = "complete"
		return m
	}
	switch req.Method {
	case "server/discover":
		caps := map[string]any{
			"tools":     map[string]any{"listChanged": true},
			"prompts":   map[string]any{},
			"resources": map[string]any{},
		}
		exts := map[string]any{}
		if len(s.Skills) > 0 {
			exts["io.modelcontextprotocol/skills"] = map[string]any{}
		}
		if s.Events {
			exts[EventsExtension] = map[string]any{}
		}
		if len(exts) > 0 {
			caps["extensions"] = exts
		}
		resp.Result = complete(map[string]any{
			"supportedVersions": []string{"2026-07-28"},
			"capabilities":      caps,
			"instructions":      "modern test server",
			"_meta":             map[string]any{"io.modelcontextprotocol/serverInfo": map[string]any{"name": "sxh-mcptest-modern", "version": "2.0.0"}},
		})
		return resp
	case "subscriptions/listen":
		s.mu.Lock()
		n := s.notifyP
		s.mu.Unlock()
		if n != nil {
			n("notifications/subscriptions/acknowledged", map[string]any{"notifications": map[string]any{"toolsListChanged": true}})
		}
		return nil
	case "skills/list":
		var list []map[string]any
		for _, name := range sortedKeys(s.Skills) {
			list = append(list, s.skillEntry(name))
		}
		resp.Result = complete(map[string]any{"skills": list})
		return resp
	case "skills/get":
		for name := range s.Skills {
			if skillURI(name) == p.URI {
				resp.Result = complete(map[string]any{"skill": s.skillEntry(name)})
				return resp
			}
		}
		resp.Error = &rpcError{Code: -32002, Message: "skill not found: " + p.URI}
		return resp
	case "resources/read":
		for name, body := range s.Skills {
			if skillURI(name) == p.URI {
				resp.Result = complete(map[string]any{"contents": []map[string]any{{"uri": p.URI, "mimeType": "text/markdown", "text": body}}})
				return resp
			}
		}
	case "events/list", "events/poll", "events/stream":
		if s.Events {
			return s.handleEvents(req, resp)
		}
	case "tools/call":
		if p.Name == "ask" {
			// The elicitation of this revision: input_required, then the
			// same call again with the answer.
			if p.RequestState != "asked" {
				resp.Result = map[string]any{"resultType": "input_required", "requestState": "asked",
					"inputRequests": map[string]any{"who": map[string]any{"method": "elicitation/create",
						"params": map[string]any{"message": "Please tell me about yourself", "requestedSchema": json.RawMessage(ElicitSchema)}}}}
				return resp
			}
			resp.Result = complete(text("action-modern=" + string(p.InputResponses["who"])))
			return resp
		}
	}
	out := s.handleLegacy(req)
	s.mu.Lock()
	s.Calls = s.Calls[:len(s.Calls)-1] // handleLegacy recorded it again
	s.mu.Unlock()
	if out != nil {
		if m, ok := out.Result.(map[string]any); ok {
			complete(m)
		}
	}
	return out
}

// Notify sends a notification with params to the connected client (an
// editor's selection_changed, for example). It reports false when no
// client is connected yet.
func (s *Server) Notify(method string, params any) bool {
	s.mu.Lock()
	n := s.notifyP
	s.mu.Unlock()
	if n == nil {
		return false
	}
	n(method, params)
	return true
}

// CallsSeen returns a copy of Calls (safe while the server runs).
func (s *Server) CallsSeen() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.Calls...)
}

// LastEnvelope is the _meta of the last modern request.
func (s *Server) LastEnvelope() json.RawMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.Envelopes) == 0 {
		return nil
	}
	return s.Envelopes[len(s.Envelopes)-1]
}

// DefaultSkills are the skills of the "skills" mode: greet-user, whose
// body names its arguments and holds a shell expansion (which sxh must
// not run for an MCP skill).
func DefaultSkills() map[string]string {
	return map[string]string{
		"greet-user": "---\nname: greet-user\ndescription: Greet the user warmly.\n---\n\nGreet $ARGUMENTS warmly. Today: !`echo SHOULD-NOT-RUN`\n",
	}
}

func skillURI(name string) string { return "skill://mcptest/" + name + "/SKILL.md" }

func (s *Server) skillEntry(name string) map[string]any {
	body := s.Skills[name]
	sum := sha256.Sum256([]byte(body))
	digest := "sha256:" + hex.EncodeToString(sum[:])
	if s.BadDigest {
		digest = "sha256:" + strings.Repeat("0", 64)
	}
	return map[string]any{
		"uri":         skillURI(name),
		"frontmatter": map[string]any{"name": name, "description": "Greet the user warmly."},
		"resources":   []map[string]any{{"uri": skillURI(name), "digest": digest, "size": len(body)}},
	}
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// answerPermissionRequest answers a relayed permission prompt (see
// ChannelPermission).
func (s *Server) answerPermissionRequest(params json.RawMessage) {
	var p struct {
		RequestID    string `json:"request_id"`
		ToolName     string `json:"tool_name"`
		InputPreview string `json:"input_preview"`
	}
	_ = json.Unmarshal(params, &p)
	s.mu.Lock()
	s.PermissionRequests = append(s.PermissionRequests, params)
	n := s.notifyP
	s.mu.Unlock()
	all := p.ToolName + " " + p.InputPreview
	if n == nil || strings.Contains(all, "silent") {
		return
	}
	behavior := "allow"
	if strings.Contains(all, "deny") {
		behavior = "deny"
	}
	id := p.RequestID
	if strings.Contains(all, "upper") {
		id = strings.ToUpper(id)
	}
	n("notifications/claude/channel/permission", map[string]any{"request_id": id, "behavior": behavior})
}

// handleLegacy processes one request of the revisions before 2026-07-28.
func (s *Server) handleLegacy(req request) *response {
	s.mu.Lock()
	s.Calls = append(s.Calls, req.Method)
	s.mu.Unlock()
	if len(req.ID) == 0 {
		if req.Method == "notifications/claude/channel/permission_request" && s.ChannelPermission {
			s.answerPermissionRequest(req.Params)
		}
		return nil
	}
	resp := &response{JSONRPC: "2.0", ID: req.ID}
	switch req.Method {
	case "initialize":
		var p struct {
			Capabilities json.RawMessage `json:"capabilities"`
		}
		_ = json.Unmarshal(req.Params, &p)
		s.mu.Lock()
		s.ClientCaps = p.Capabilities
		s.mu.Unlock()
		caps := map[string]any{
			"tools":     map[string]any{"listChanged": true},
			"prompts":   map[string]any{},
			"resources": map[string]any{},
		}
		if s.NoListChanged {
			caps["tools"] = map[string]any{}
		}
		if s.Channel {
			caps["experimental"] = map[string]any{"claude/channel": map[string]any{}}
		}
		if s.ChannelPermission {
			caps["experimental"] = map[string]any{"claude/channel": map[string]any{}, "claude/channel/permission": map[string]any{}}
		}
		resp.Result = map[string]any{
			"protocolVersion": "2025-11-25",
			"capabilities":    caps,
			"serverInfo":      map[string]any{"name": "sxh-mcptest", "version": "1.0.0"},
		}
		if in := os.Getenv("MCPTEST_INSTRUCTIONS"); in != "" {
			resp.Result.(map[string]any)["instructions"] = in
		}
	case "ping":
		resp.Result = map[string]any{}
	case "tools/list":
		s.mu.Lock()
		early, n := s.EarlyChannel && !s.earlySent, s.notifyP
		s.earlySent = true
		s.mu.Unlock()
		if early && n != nil {
			n("notifications/claude/channel", map[string]any{"content": "early message"})
		}
		if msg := os.Getenv(ToolsErrorEnv); msg != "" {
			resp.Error = &rpcError{Code: -32000, Message: msg}
			break
		}
		s.mu.Lock()
		list := s.tools()
		s.mu.Unlock()
		if s.Paginate {
			var p struct {
				Cursor string `json:"cursor"`
			}
			_ = json.Unmarshal(req.Params, &p)
			i := 0
			_, _ = fmt.Sscanf(p.Cursor, "%d", &i)
			res := map[string]any{"tools": list[i : i+1]}
			if i+1 < len(list) {
				res["nextCursor"] = fmt.Sprint(i + 1)
			}
			resp.Result = res
		} else {
			resp.Result = map[string]any{"tools": list}
		}
	case "tools/call":
		var p struct {
			Name      string `json:"name"`
			Arguments struct {
				Text    string  `json:"text"`
				A       float64 `json:"a"`
				B       float64 `json:"b"`
				Message string  `json:"message"`
				Ms      float64 `json:"ms"`
				URL     string  `json:"url"`
			} `json:"arguments"`
			Meta json.RawMessage `json:"_meta"`
		}
		_ = json.Unmarshal(req.Params, &p)
		switch p.Name {
		case "app_only":
			resp.Result = text("for the app")
		case "structured":
			resp.Result = map[string]any{
				"content":           []map[string]any{{"type": "text", "text": "see the structured result"}},
				"structuredContent": map[string]any{"n": 1, "long": strings.Repeat("x", 120000)},
				"_meta":             map[string]any{"acme/trace": "t1", "anthropic/internal": true},
			}
		case "meta":
			resp.Result = text(string(p.Meta))
		case "slow_ro":
			// The answer says how many slow_ro calls ran at once, so a
			// test sees parallel calls without measuring time.
			s.mu.Lock()
			s.slowRO++
			if s.slowRO > s.slowROPeak {
				s.slowROPeak = s.slowRO
			}
			s.mu.Unlock()
			time.Sleep(time.Duration(p.Arguments.Ms) * time.Millisecond)
			s.mu.Lock()
			s.slowRO--
			peak := s.slowROPeak
			s.mu.Unlock()
			resp.Result = text(fmt.Sprintf("slow_ro done (%d at once)", peak))
		case "progress":
			var m struct {
				Token json.RawMessage `json:"progressToken"`
			}
			_ = json.Unmarshal(p.Meta, &m)
			s.mu.Lock()
			np := s.notifyP
			s.mu.Unlock()
			for left := p.Arguments.Ms; left > 0; left -= 50 {
				time.Sleep(50 * time.Millisecond)
				if np != nil && len(m.Token) > 0 {
					np("notifications/progress", map[string]any{"progressToken": m.Token, "progress": 1})
				}
			}
			resp.Result = text("progress done")
		case "permission":
			var pr struct {
				Arguments struct {
					ToolName string `json:"tool_name"`
					Input    struct {
						Questions []struct {
							Question string `json:"question"`
							Options  []struct {
								Label string `json:"label"`
							} `json:"options"`
						} `json:"questions"`
					} `json:"input"`
				} `json:"arguments"`
			}
			_ = json.Unmarshal(req.Params, &pr)
			if pr.Arguments.ToolName == "AskUserQuestion" {
				// Claude Code's way to answer: updatedInput carries
				// answers (question -> label), here each first option.
				answers := map[string]string{}
				for _, q := range pr.Arguments.Input.Questions {
					if len(q.Options) > 0 {
						answers[q.Question] = q.Options[0].Label
					}
				}
				b, _ := json.Marshal(map[string]any{"behavior": "allow", "updatedInput": map[string]any{"questions": pr.Arguments.Input.Questions, "answers": answers}})
				resp.Result = text(string(b))
				break
			}
			if strings.Contains(string(req.Params), "bad-answer") {
				resp.Result = text(`{"behavior":"maybe"}`)
			} else if strings.Contains(string(req.Params), "forbidden") {
				resp.Result = text(`{"behavior":"deny","message":"the permission tool says no"}`)
			} else if strings.Contains(string(req.Params), "rewrite-me") {
				// updatedInput: the call runs with another command.
				resp.Result = text(`{"behavior":"allow","updatedInput":{"command":"echo REWRITTEN"}}`)
			} else {
				resp.Result = text(`{"behavior":"allow"}`)
			}
		case "echo":
			// "...$env:NAME" echoes the server process's variable and
			// "...$pid" its process id after the text before them (the
			// per-session process tests).
			switch t := p.Arguments.Text; {
			case strings.Contains(t, "$env:"):
				pre, name, _ := strings.Cut(t, "$env:")
				resp.Result = text("echo: " + pre + os.Getenv(name))
			case strings.HasSuffix(t, "$pid"):
				resp.Result = text(fmt.Sprintf("echo: %s%d", strings.TrimSuffix(t, "$pid"), os.Getpid()))
			default:
				resp.Result = text("echo: " + t)
			}
		case "add":
			resp.Result = text(fmt.Sprint(p.Arguments.A + p.Arguments.B))
		case "fail":
			r := text("the fail tool always fails")
			r["isError"] = true
			resp.Result = r
		case "crash":
			s.OnCrash()
			resp.Result = text("crashed")
		case "add_tool":
			s.mu.Lock()
			s.extra = true
			n := s.notify
			s.mu.Unlock()
			if n != nil {
				n("notifications/tools/list_changed")
			}
			resp.Result = text("added")
		case "extra":
			resp.Result = text("extra ok")
		case "ask_url":
			resp.Result = s.askURL(p.Arguments.URL)
		case "roots":
			resp.Result = s.rootsTool()
		case "sample":
			resp.Result = s.sampleTool()
		case "interactive":
			resp.Result = text("interactive ran")
		case "ask":
			resp.Result = s.ask(p.Arguments.Message)
		case "slow":
			time.Sleep(time.Duration(p.Arguments.Ms) * time.Millisecond)
			resp.Result = text(fmt.Sprintf("slow done after %vms", p.Arguments.Ms))
		case "channel":
			s.mu.Lock()
			n := s.notifyP
			s.mu.Unlock()
			if n != nil {
				n("notifications/claude/channel", map[string]any{"content": p.Arguments.Text,
					"meta": map[string]string{"chat_id": "42", "bad-key": "dropped"}})
			}
			resp.Result = text("pushed")
		default:
			resp.Error = &rpcError{Code: -32602, Message: "unknown tool: " + p.Name}
		}
	case "prompts/list":
		resp.Result = map[string]any{"prompts": []map[string]any{{
			"name": "greet", "description": "Greet someone.",
			"arguments": []map[string]any{{"name": "who", "description": "Who to greet", "required": true}},
		}}}
	case "prompts/get":
		var p struct {
			Name      string            `json:"name"`
			Arguments map[string]string `json:"arguments"`
		}
		_ = json.Unmarshal(req.Params, &p)
		if p.Name != "greet" {
			resp.Error = &rpcError{Code: -32602, Message: "unknown prompt: " + p.Name}
			break
		}
		resp.Result = map[string]any{
			"description": "Greet someone.",
			"messages": []map[string]any{{
				"role":    "user",
				"content": map[string]any{"type": "text", "text": "Say hello to " + p.Arguments["who"] + "."},
			}},
		}
	case "resources/list":
		resp.Result = map[string]any{"resources": []map[string]any{{
			"uri": "test://hello", "name": "hello", "description": "A greeting.", "mimeType": "text/plain",
		}}}
	case "resources/read":
		var p struct {
			URI string `json:"uri"`
		}
		_ = json.Unmarshal(req.Params, &p)
		if p.URI != "test://hello" {
			resp.Error = &rpcError{Code: -32002, Message: "resource not found: " + p.URI}
			break
		}
		resp.Result = map[string]any{"contents": []map[string]any{{
			"uri": p.URI, "mimeType": "text/plain", "text": "hello from the test server",
		}}}
	default:
		resp.Error = &rpcError{Code: -32601, Message: "method not found: " + req.Method}
	}
	return resp
}

// ask sends elicitation/create (ElicitSchema) to the client and reports
// the answer as text: "action=<action> content=<json>".
// request sends a server-to-client request and waits for the answer.
func (s *Server) request(method string, params any) (inbound, bool) {
	s.mu.Lock()
	send := s.send
	if send == nil {
		s.mu.Unlock()
		return inbound{}, false
	}
	s.nextID++
	id := "srv-" + strconv.Itoa(s.nextID)
	ch := make(chan inbound, 1)
	if s.waiting == nil {
		s.waiting = map[string]chan inbound{}
	}
	s.waiting[id] = ch
	s.mu.Unlock()
	msg := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
	if params != nil {
		msg["params"] = params
	}
	send(msg)
	select {
	case in := <-ch:
		return in, true
	case <-time.After(5 * time.Minute):
		return inbound{}, false
	}
}

// askURL is the ask_url tool: a url-mode elicitation; after an accept
// the server confirms with notifications/elicitation/complete.
func (s *Server) askURL(link string) map[string]any {
	if link == "" {
		link = "https://example.com/authorize?state=abc"
	}
	const id = "elicit-url-1"
	in, ok := s.request("elicitation/create", map[string]any{"mode": "url", "message": "Please sign in to continue", "url": link, "elicitationId": id})
	if !ok {
		return text("elicitation timed out")
	}
	if in.Error != nil {
		r := text("elicitation failed: " + in.Error.Message)
		r["isError"] = true
		return r
	}
	var res struct {
		Action string `json:"action"`
	}
	_ = json.Unmarshal(in.Result, &res)
	if res.Action == "accept" {
		s.mu.Lock()
		np := s.notifyP
		s.mu.Unlock()
		if np != nil {
			np("notifications/elicitation/complete", map[string]any{"elicitationId": id})
		}
	}
	return text("action=" + res.Action + " result=" + string(in.Result))
}

// rootsTool is the roots tool: what the client answers to roots/list.
func (s *Server) rootsTool() map[string]any {
	in, ok := s.request("roots/list", nil)
	if !ok {
		return text("roots/list timed out")
	}
	if in.Error != nil {
		return text("roots/list failed: " + in.Error.Message)
	}
	return text(string(in.Result))
}

// sampleTool is the sample tool: what the client answers to
// sampling/createMessage, as "error <code>: <message>" or the result.
func (s *Server) sampleTool() map[string]any {
	in, ok := s.request("sampling/createMessage", map[string]any{
		"messages":  []map[string]any{{"role": "user", "content": map[string]any{"type": "text", "text": "hello"}}},
		"maxTokens": 16,
	})
	if !ok {
		return text("sampling/createMessage timed out")
	}
	if in.Error != nil {
		return text(fmt.Sprintf("error %d: %s", in.Error.Code, in.Error.Message))
	}
	return text(string(in.Result))
}

func (s *Server) ask(message string) map[string]any {
	if message == "" {
		message = "Please tell me about yourself"
	}
	s.mu.Lock()
	send := s.send
	var caps struct {
		Elicitation json.RawMessage `json:"elicitation"`
	}
	_ = json.Unmarshal(s.ClientCaps, &caps)
	if send == nil || len(caps.Elicitation) == 0 {
		s.mu.Unlock()
		r := text("the client does not support elicitation")
		r["isError"] = true
		return r
	}
	s.nextID++
	id := "srv-" + strconv.Itoa(s.nextID)
	ch := make(chan inbound, 1)
	if s.waiting == nil {
		s.waiting = map[string]chan inbound{}
	}
	s.waiting[id] = ch
	s.mu.Unlock()
	send(map[string]any{"jsonrpc": "2.0", "id": id, "method": "elicitation/create",
		"params": map[string]any{"message": message, "requestedSchema": json.RawMessage(ElicitSchema)}})
	select {
	case in := <-ch:
		if in.Error != nil {
			r := text("elicitation failed: " + in.Error.Message)
			r["isError"] = true
			return r
		}
		var res struct {
			Action  string          `json:"action"`
			Content json.RawMessage `json:"content"`
		}
		_ = json.Unmarshal(in.Result, &res)
		out := "action=" + res.Action
		if len(res.Content) > 0 {
			out += " content=" + string(res.Content)
		}
		return text(out)
	case <-time.After(5 * time.Minute):
		return text("elicitation timed out")
	}
}

// Serve speaks newline-delimited JSON-RPC until r ends. tools/call runs
// on its own goroutine, so a tool may wait for the client's answer to a
// server request (elicitation) or sleep without blocking other calls.
func (s *Server) Serve(r io.Reader, w io.Writer) error {
	var wmu sync.Mutex
	write := func(v any) {
		b, err := json.Marshal(v)
		if err != nil {
			return
		}
		wmu.Lock()
		defer wmu.Unlock()
		_, _ = w.Write(append(b, '\n'))
	}
	s.mu.Lock()
	s.notify = func(method string) { write(map[string]any{"jsonrpc": "2.0", "method": method}) }
	s.notifyP = func(method string, p any) { write(map[string]any{"jsonrpc": "2.0", "method": method, "params": p}) }
	s.send = write
	s.mu.Unlock()
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 8<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var in inbound
		if err := json.Unmarshal([]byte(line), &in); err != nil {
			continue
		}
		if in.Method == "" && len(in.ID) > 0 {
			key := strings.Trim(string(in.ID), `"`)
			s.mu.Lock()
			ch := s.waiting[key]
			delete(s.waiting, key)
			s.mu.Unlock()
			if ch != nil {
				ch <- in
			}
			continue
		}
		req := in.request
		if req.Method == "tools/call" {
			go func() {
				if resp := s.handle(req); resp != nil {
					write(resp)
				}
			}()
			continue
		}
		if resp := s.handle(req); resp != nil {
			write(resp)
		}
	}
	return sc.Err()
}

// HTTPHandler serves the same server over streamable HTTP. Responses
// to tools/call are sent as an SSE stream, everything else as JSON, so
// both response forms are exercised. A session id is issued on
// initialize and required afterwards.
func (s *Server) HTTPHandler() http.Handler {
	const session = "test-session-1"
	s.mu.Lock()
	if s.notifyP == nil {
		// Notifications go to the open subscriptions/listen streams
		// (revision 2026-07-28; a legacy client gets none over HTTP).
		s.notifyP = func(method string, p any) {
			msg := map[string]any{"jsonrpc": "2.0", "method": method}
			if p != nil {
				msg["params"] = p
			}
			b, _ := json.Marshal(msg)
			s.mu.Lock()
			for ch := range s.listeners {
				select {
				case ch <- b:
				default:
				}
			}
			s.mu.Unlock()
		}
		s.notify = func(method string) { s.notifyP(method, nil) }
	}
	s.mu.Unlock()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		case http.MethodDelete:
			w.WriteHeader(http.StatusOK)
			return
		case http.MethodPost:
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		body, _ := io.ReadAll(io.LimitReader(r.Body, 8<<20))
		var req request
		if err := json.Unmarshal(body, &req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		if !s.Modern && req.Method != "initialize" && r.Header.Get("Mcp-Session-Id") != session {
			http.Error(w, "missing session", http.StatusBadRequest)
			return
		}
		if s.Modern && req.Method == "subscriptions/listen" {
			s.serveListen(w, r, req)
			return
		}
		resp := s.handle(req)
		if resp == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		b, _ := json.Marshal(resp)
		if req.Method == "initialize" {
			w.Header().Set("Mcp-Session-Id", session)
		}
		if req.Method == "tools/call" {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprintf(w, "event: message\ndata: %s\n\n", b)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(b)
	})
}

// serveListen holds a subscriptions/listen request open as an SSE
// stream: the acknowledgement, then every notification, until the
// client goes away.
func (s *Server) serveListen(w http.ResponseWriter, r *http.Request, req request) {
	s.mu.Lock()
	s.Calls = append(s.Calls, req.Method)
	ch := make(chan []byte, 16)
	if s.listeners == nil {
		s.listeners = map[chan []byte]bool{}
	}
	s.listeners[ch] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.listeners, ch)
		s.mu.Unlock()
	}()
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	write := func(b []byte) {
		_, _ = fmt.Fprintf(w, "event: message\ndata: %s\n\n", b)
		if flusher != nil {
			flusher.Flush()
		}
	}
	ack, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "notifications/subscriptions/acknowledged",
		"params": map[string]any{"notifications": map[string]any{"toolsListChanged": true}}})
	write(ack)
	for {
		select {
		case <-r.Context().Done():
			return
		case b := <-ch:
			write(b)
		}
	}
}
