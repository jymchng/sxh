package stub

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Record is one request the stub received.
type Record struct {
	Seq     int               `json:"seq"`
	Time    string            `json:"time"`
	Method  string            `json:"method"`
	Path    string            `json:"path"`
	Query   map[string]string `json:"query,omitempty"`
	Headers map[string]string `json:"headers"`
	// Body is the JSON body (or a JSON string with the raw body when it
	// is not JSON).
	Body json.RawMessage `json:"body,omitempty"`
	// Rule names the script rule that answered ("" for the default).
	Rule   string `json:"rule,omitempty"`
	Status int    `json:"status"`
}

// Server is the recording stand-in.
type Server struct {
	script  *Script
	mu      sync.Mutex
	used    map[int]int
	served  map[string]int // by rule name, from the moment it is chosen
	records []Record
	out     io.Writer
	secrets []string
	ln      net.Listener
	srv     *http.Server
	ids     int
	ca      *CA
}

// Options configure New.
type Options struct {
	// Log receives one JSON line per request (nil: none).
	Log io.Writer
	// Secrets are masked wherever they appear in a recorded header or
	// body, besides the credential headers that are always masked.
	Secrets []string
}

// New returns a stub answering from script.
func New(script *Script, o Options) *Server {
	if script == nil {
		script = &Script{}
	}
	return &Server{script: script, used: map[int]int{}, served: map[string]int{}, out: o.Log, secrets: o.Secrets}
}

// Start listens on addr ("127.0.0.1:0" for any port) and serves in the
// background.
func (s *Server) Start(addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	s.ln = ln
	s.srv = &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = s.srv.Serve(ln) }()
	return nil
}

// URL is the base URL to give as ANTHROPIC_BASE_URL.
func (s *Server) URL() string { return "http://" + s.ln.Addr().String() }

// Close stops the server.
func (s *Server) Close() error {
	if s.srv == nil {
		return nil
	}
	return s.srv.Close()
}

// Records returns a copy of the requests recorded so far.
func (s *Server) Records() []Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Record(nil), s.records...)
}

// SetScript replaces the script and resets the rule counters.
func (s *Server) SetScript(sc *Script) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sc == nil {
		sc = &Script{}
	}
	s.script = sc
	s.used = map[int]int{}
}

// secretHeaders are masked in every record.
var secretHeaders = map[string]bool{
	"x-api-key": true, "authorization": true, "proxy-authorization": true,
	"cookie": true, "set-cookie": true, "anthropic-api-key": true,
}

func (s *Server) mask(v string) string {
	for _, sec := range s.secrets {
		if sec != "" {
			v = strings.ReplaceAll(v, sec, "<masked>")
		}
	}
	return v
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		s.connect(w, r)
		return
	}
	body, _ := io.ReadAll(r.Body)
	rec := Record{
		Time:    time.Now().UTC().Format(time.RFC3339Nano),
		Method:  r.Method,
		Path:    r.URL.Path,
		Headers: map[string]string{},
	}
	if q := r.URL.Query(); len(q) > 0 {
		rec.Query = map[string]string{}
		for k, v := range q {
			rec.Query[k] = strings.Join(v, ",")
		}
	}
	names := make([]string, 0, len(r.Header))
	for k := range r.Header {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		lk := strings.ToLower(k)
		v := strings.Join(r.Header.Values(k), ", ")
		if secretHeaders[lk] {
			v = "<masked>"
		}
		rec.Headers[lk] = s.mask(v)
	}
	if r.Host != "" {
		rec.Headers["host"] = r.Host
	}
	if len(body) > 0 {
		masked := []byte(s.mask(string(body)))
		if json.Valid(masked) {
			rec.Body = masked
		} else {
			rec.Body, _ = json.Marshal(string(masked))
		}
	}

	status := s.answer(w, r, body, &rec)
	rec.Status = status
	s.store(rec)
}

// store numbers and keeps a record, and logs it.
func (s *Server) store(rec Record) {
	s.mu.Lock()
	rec.Seq = len(s.records) + 1
	s.records = append(s.records, rec)
	if s.out != nil {
		line, _ := json.Marshal(rec)
		_, _ = s.out.Write(append(line, '\n'))
		if f, ok := s.out.(*os.File); ok {
			_ = f.Sync()
		}
	}
	s.mu.Unlock()
}

func (s *Server) answer(w http.ResponseWriter, r *http.Request, body []byte, rec *Record) int {
	p := r.URL.Path
	switch {
	case r.Method == http.MethodGet && (p == "/v1/models" || strings.HasPrefix(p, "/v1/models/")):
		return s.models(w, p)
	case r.Method == http.MethodPost && p == "/v1/messages/count_tokens":
		s.mu.Lock()
		status := s.script.CountTokensStatus
		s.mu.Unlock()
		if status >= 400 {
			writeError(w, status, "not_found_error", "stub: no token counting here", nil)
			return status
		}
		writeJSON(w, 200, map[string]any{"input_tokens": 1000 + len(body)/4})
		return 200
	case r.Method == http.MethodPost && p == "/v1/messages":
		var req Request
		if err := json.Unmarshal(body, &req); err != nil {
			writeError(w, 400, "invalid_request_error", "stub: body is not JSON: "+err.Error(), nil)
			return 400
		}
		reply, name := s.pick(&req)
		rec.Rule = name
		if reply.DelayMS > 0 {
			// A held answer ends when the program gives the request up
			// (a subagent that was stopped): the request is still
			// recorded, with status 499, and nothing is written.
			select {
			case <-time.After(time.Duration(reply.DelayMS) * time.Millisecond):
			case <-r.Context().Done():
				return 499
			}
			reply.DelayMS = 0
		}
		return s.reply(w, &req, reply)
	case r.Method == http.MethodHead || (r.Method == http.MethodGet && p == "/"):
		w.WriteHeader(200)
		return 200
	}
	writeError(w, 404, "not_found_error", "stub: no route for "+r.Method+" "+p, nil)
	return 404
}

// StubModels are the models /v1/models lists.
var StubModels = []string{"claude-opus-4-8", "claude-sonnet-4-6", "claude-haiku-4-5-20251001", "claude-fable-5"}

func (s *Server) models(w http.ResponseWriter, p string) int {
	item := func(id string) map[string]any {
		return map[string]any{"type": "model", "id": id, "display_name": id, "created_at": "2026-01-01T00:00:00Z"}
	}
	if id := strings.TrimPrefix(p, "/v1/models/"); id != p && id != "" {
		writeJSON(w, 200, item(id))
		return 200
	}
	data := []any{}
	for _, m := range StubModels {
		data = append(data, item(m))
	}
	writeJSON(w, 200, map[string]any{"data": data, "has_more": false, "first_id": StubModels[0], "last_id": StubModels[len(StubModels)-1]})
	return 200
}

// Served is how many requests the named rule answered or is answering.
func (s *Server) Served(rule string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.served[rule]
}

// pick chooses the rule that answers req.
func (s *Server) pick(req *Request) (Reply, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, rule := range s.script.Rules {
		if rule.Times > 0 && s.used[i] >= rule.Times {
			continue
		}
		if !rule.Match.accepts(req) {
			continue
		}
		s.used[i]++
		name := rule.Name
		if name == "" {
			name = fmt.Sprintf("rule%d", i+1)
		}
		s.served[name]++
		return rule.Reply, name
	}
	if s.script.Default != nil {
		return *s.script.Default, ""
	}
	return Reply{Content: []Block{{Type: "text", Text: "OK."}}}, ""
}

func (s *Server) nextID(prefix string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ids++
	return fmt.Sprintf("%s_stub%04d", prefix, s.ids)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("content-type", "application/json")
	w.Header().Set("request-id", "req_stub")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, typ, msg string, headers map[string]string) {
	for k, v := range headers {
		w.Header().Set(k, v)
	}
	w.Header().Set("x-should-retry", fmt.Sprint(status == 408 || status == 409 || status == 429 || status >= 500))
	writeJSON(w, status, map[string]any{"type": "error", "error": map[string]any{"type": typ, "message": msg}, "request_id": "req_stub"})
}

// foundRE is a value a script takes from the request it answers, such as
// an id the program made: "{{Task ID: (\\w+)}}" is what the expression's
// group matched last.
var foundRE = regexp.MustCompile(`\{\{(.+?\))\}\}`)

func fillFound(input json.RawMessage, req *Request) json.RawMessage {
	if !foundRE.Match(input) {
		return input
	}
	var text strings.Builder
	text.WriteString(req.SystemText() + "\n")
	for _, m := range req.Messages {
		text.WriteString(m.Text() + "\n")
	}
	return foundRE.ReplaceAllFunc(input, func(m []byte) []byte {
		var expr string
		if json.Unmarshal([]byte(`"`+string(m[2:len(m)-2])+`"`), &expr) != nil {
			return m
		}
		re, err := regexp.Compile(expr)
		if err != nil {
			return m
		}
		all := re.FindAllStringSubmatch(text.String(), -1)
		if len(all) == 0 {
			return m
		}
		return []byte(all[len(all)-1][1])
	})
}

// reply writes the answer to a /v1/messages request.
func (s *Server) reply(w http.ResponseWriter, req *Request, rp Reply) int {
	if rp.DelayMS > 0 {
		time.Sleep(time.Duration(rp.DelayMS) * time.Millisecond)
	}
	if rp.Status >= 400 && !rp.StreamError {
		typ, msg := rp.errorBody()
		writeError(w, rp.Status, typ, msg, rp.Headers)
		return rp.Status
	}
	in, out := rp.InputTokens, rp.OutputTokens
	if in == 0 {
		in = 100
	}
	if out == 0 {
		out = 10
	}
	stop := rp.StopReason
	content := []map[string]any{}
	for _, b := range rp.Content {
		switch b.Type {
		case "tool_use":
			id := b.ID
			if id == "" {
				id = s.nextID("toolu")
			}
			input := b.Input
			if len(input) == 0 {
				input = json.RawMessage(`{}`)
			}
			input = fillFound(input, req)
			content = append(content, map[string]any{"type": "tool_use", "id": id, "name": b.Name, "input": input})
			if stop == "" {
				stop = "tool_use"
			}
		case "thinking":
			content = append(content, map[string]any{"type": "thinking", "thinking": b.Thinking, "signature": "c3R1Yi1zaWduYXR1cmU="})
		default:
			text := b.Text
			if b.Repeat > 1 {
				text = strings.Repeat(b.Text, b.Repeat)
			}
			content = append(content, map[string]any{"type": "text", "text": text})
		}
	}
	if stop == "" {
		stop = "end_turn"
	}
	model := req.Model
	if model == "" {
		model = "claude-stub"
	}
	msgID := s.nextID("msg")
	usage := map[string]any{"input_tokens": in, "output_tokens": out, "cache_creation_input_tokens": 0, "cache_read_input_tokens": 0}
	for k, v := range rp.Headers {
		w.Header().Set(k, v)
	}
	if !req.Stream {
		body := map[string]any{
			"id": msgID, "type": "message", "role": "assistant", "model": model,
			"content": content, "stop_reason": stop, "stop_sequence": nil, "usage": usage,
		}
		if len(rp.StopDetails) > 0 {
			body["stop_details"] = rp.StopDetails
		}
		if len(rp.SafeguardResults) > 0 {
			body["safeguard_results"] = rp.SafeguardResults
		}
		writeJSON(w, 200, body)
		return 200
	}
	w.Header().Set("content-type", "text/event-stream")
	w.Header().Set("cache-control", "no-cache")
	w.Header().Set("request-id", "req_stub")
	w.WriteHeader(200)
	fl, _ := w.(http.Flusher)
	send := func(event string, data any) {
		b, _ := json.Marshal(data)
		var buf bytes.Buffer
		fmt.Fprintf(&buf, "event: %s\ndata: %s\n\n", event, b)
		_, _ = w.Write(buf.Bytes())
		if fl != nil {
			fl.Flush()
		}
	}
	send("message_start", map[string]any{"type": "message_start", "message": map[string]any{
		"id": msgID, "type": "message", "role": "assistant", "model": model, "content": []any{},
		"stop_reason": nil, "stop_sequence": nil,
		"usage": map[string]any{"input_tokens": in, "output_tokens": 1, "cache_creation_input_tokens": 0, "cache_read_input_tokens": 0},
	}})
	if rp.StreamError {
		typ, msg := rp.errorBody()
		send("error", map[string]any{"type": "error", "error": map[string]any{"type": typ, "message": msg}})
		return 200
	}
	send("ping", map[string]any{"type": "ping"})
	for i, c := range content {
		switch c["type"] {
		case "text":
			send("content_block_start", map[string]any{"type": "content_block_start", "index": i, "content_block": map[string]any{"type": "text", "text": ""}})
			text := c["text"].(string)
			size := 2000
			if rp.ChunkDelayMS > 0 {
				size = rp.ChunkChars
				if size <= 0 {
					size = 40
				}
			}
			for k, chunk := range chunks(text, size) {
				if k > 0 && rp.ChunkDelayMS > 0 {
					time.Sleep(time.Duration(rp.ChunkDelayMS) * time.Millisecond)
				}
				send("content_block_delta", map[string]any{"type": "content_block_delta", "index": i, "delta": map[string]any{"type": "text_delta", "text": chunk}})
			}
		case "thinking":
			send("content_block_start", map[string]any{"type": "content_block_start", "index": i, "content_block": map[string]any{"type": "thinking", "thinking": "", "signature": ""}})
			send("content_block_delta", map[string]any{"type": "content_block_delta", "index": i, "delta": map[string]any{"type": "thinking_delta", "thinking": c["thinking"]}})
			send("content_block_delta", map[string]any{"type": "content_block_delta", "index": i, "delta": map[string]any{"type": "signature_delta", "signature": c["signature"]}})
		case "tool_use":
			send("content_block_start", map[string]any{"type": "content_block_start", "index": i, "content_block": map[string]any{"type": "tool_use", "id": c["id"], "name": c["name"], "input": map[string]any{}}})
			send("content_block_delta", map[string]any{"type": "content_block_delta", "index": i, "delta": map[string]any{"type": "input_json_delta", "partial_json": string(c["input"].(json.RawMessage))}})
		}
		send("content_block_stop", map[string]any{"type": "content_block_stop", "index": i})
	}
	delta := map[string]any{"stop_reason": stop, "stop_sequence": nil}
	if len(rp.StopDetails) > 0 {
		delta["stop_details"] = rp.StopDetails
	}
	if len(rp.SafeguardResults) > 0 {
		delta["safeguard_results"] = rp.SafeguardResults
	}
	send("message_delta", map[string]any{"type": "message_delta", "delta": delta, "usage": map[string]any{"output_tokens": out}})
	send("message_stop", map[string]any{"type": "message_stop"})
	return 200
}

func chunks(s string, n int) []string {
	if s == "" {
		return []string{""}
	}
	var out []string
	for len(s) > n {
		cut := n
		for cut > 0 && (s[cut]&0xC0) == 0x80 { // do not split a UTF-8 sequence
			cut--
		}
		out = append(out, s[:cut])
		s = s[cut:]
	}
	return append(out, s)
}
