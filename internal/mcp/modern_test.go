package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/mcp/mcptest"
)

func modernStdioConfig(name string, skills bool) ServerConfig {
	cmd, env := mcptest.CommandModern(skills)
	return ServerConfig{Name: name, Scope: ScopeUser, MCPServer: config.MCPServer{Command: cmd, Env: env}}
}

// A server of revision 2026-07-28 answers server/discover: no
// initialize, the envelope on every request, results with resultType.
func TestModernStdioDiscoverEnvelopeAndSkills(t *testing.T) {
	c, err := Dial(ctxT(t), modernStdioConfig("modern", true), t.TempDir(), ClientInfo{Name: "sxh-test", Version: "9"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	info := c.Info()
	if !info.Modern || info.ProtocolVersion != ModernProtocolVersion || info.Name != "sxh-mcptest-modern" ||
		info.Instructions != "modern test server" || !info.HasSkills || !info.HasTools {
		t.Fatalf("info = %+v", info)
	}
	ctx := ctxT(t)
	res, err := c.CallTool(ctx, "echo", json.RawMessage(`{"text":"hi"}`))
	if err != nil || ContentText(res.Content) != "echo: hi" {
		t.Fatalf("echo = %+v, %v", res, err)
	}
	listing, err := c.ListSkills(ctx)
	if err != nil || len(listing.Skills) != 1 || listing.Skills[0].Name != "greet-user" ||
		listing.Skills[0].Root != "skill://mcptest/greet-user" {
		t.Fatalf("ListSkills = %+v, %v", listing, err)
	}
	md, err := c.ReadSkillMD(ctx, listing.Skills[0])
	if err != nil || !strings.Contains(md, "Greet $ARGUMENTS warmly") {
		t.Fatalf("ReadSkillMD = %q, %v", md, err)
	}
	e, reason, err := c.GetSkill(ctx, listing.Skills[0].URI)
	if err != nil || reason != "" || e.URI != listing.Skills[0].URI {
		t.Fatalf("GetSkill = %+v %q %v", e, reason, err)
	}
}

// The probe falls back to initialize for a server of an earlier
// revision, and the verdict is remembered: the reconnect does not probe.
func TestLegacyServerFallsBackAndIsRemembered(t *testing.T) {
	srv := mcptest.NewServer()
	inner := srv.HTTPHandler()
	var mu sync.Mutex
	var methods []string
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Method string `json:"method"`
		}
		_ = json.Unmarshal(body, &req)
		mu.Lock()
		methods = append(methods, req.Method)
		mu.Unlock()
		r.Body = io.NopCloser(bytes.NewReader(body))
		inner.ServeHTTP(w, r)
	}))
	defer hs.Close()
	cfg := ServerConfig{Name: "web", MCPServer: config.MCPServer{URL: hs.URL}}
	for i := 0; i < 2; i++ {
		c, err := Dial(ctxT(t), cfg, "", ClientInfo{Name: "sxh-test"}, hs.Client(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if c.Info().Modern || c.Info().ProtocolVersion != "2025-11-25" {
			t.Fatalf("info = %+v", c.Info())
		}
		_ = c.Close()
	}
	mu.Lock()
	defer mu.Unlock()
	n := 0
	for _, m := range methods {
		if m == "server/discover" {
			n++
		}
	}
	if n != 1 || methods[0] != "server/discover" || methods[1] != "initialize" {
		t.Fatalf("methods = %v (want one probe, then initialize)", methods)
	}
}

// MCP_PROTOCOL_NEGOTIATION=legacy sends initialize right away.
func TestNegotiationLegacyEnv(t *testing.T) {
	t.Setenv("MCP_PROTOCOL_NEGOTIATION", "legacy")
	srv := mcptest.NewServer()
	srv.Modern = true
	hs := httptest.NewServer(srv.HTTPHandler())
	defer hs.Close()
	c, err := Dial(ctxT(t), ServerConfig{Name: "w", MCPServer: config.MCPServer{URL: hs.URL + "/legacy-env"}}, "", ClientInfo{Name: "x"}, hs.Client(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if calls := srv.CallsSeen(); c.Info().Modern || calls[0] != "initialize" {
		t.Fatalf("modern=%v calls=%v", c.Info().Modern, calls)
	}
}

// Over streamable HTTP: no session, the MCP-Protocol-Version header, the
// input_required round of an elicitation, and list_changed delivered on
// the subscriptions/listen stream.
func TestModernHTTPInputRequiredAndListen(t *testing.T) {
	srv := mcptest.NewServer()
	srv.Modern = true
	srv.Extended = true
	var mu sync.Mutex
	var versions []string
	inner := srv.HTTPHandler()
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		versions = append(versions, r.Header.Get("MCP-Protocol-Version"))
		mu.Unlock()
		inner.ServeHTTP(w, r)
	}))
	defer hs.Close()
	notes := make(chan string, 8)
	c, err := dial(ctxT(t), ServerConfig{Name: "m", MCPServer: config.MCPServer{URL: hs.URL}}, "", ClientInfo{Name: "x"}, hs.Client(), nil, Handlers{
		Notification: func(method string, _ json.RawMessage) { notes <- method },
		Request: func(ctx context.Context, method string, params json.RawMessage) (any, error) {
			return map[string]any{"action": "accept", "content": map[string]any{"name": "Ada"}}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if !c.Info().Modern {
		t.Fatalf("info = %+v", c.Info())
	}
	waitNote := func(want string) {
		t.Helper()
		deadline := time.After(10 * time.Second)
		for {
			select {
			case m := <-notes:
				if m == want {
					return
				}
			case <-deadline:
				t.Fatalf("no %s", want)
			}
		}
	}
	waitNote("notifications/subscriptions/acknowledged")
	res, err := c.CallTool(ctxT(t), "ask", nil)
	if err != nil || ContentText(res.Content) != `action-modern={"action":"accept","content":{"name":"Ada"}}` {
		t.Fatalf("ask = %+v, %v", res, err)
	}
	if _, err := c.CallTool(ctxT(t), "add_tool", nil); err != nil {
		t.Fatal(err)
	}
	waitNote("notifications/tools/list_changed")
	mu.Lock()
	last := versions[len(versions)-1]
	mu.Unlock()
	if last != ModernProtocolVersion {
		t.Fatalf("MCP-Protocol-Version header = %q", last)
	}
	var env map[string]json.RawMessage
	_ = json.Unmarshal(srv.LastEnvelope(), &env)
	if string(env[metaClientInfo]) != `{"name":"x","version":""}` || !strings.Contains(string(env[metaClientCapabilities]), `"elicitation"`) {
		t.Fatalf("envelope = %s", srv.LastEnvelope())
	}
}

// A result without resultType is refused on a 2026-07-28 connection.
func TestModernMissingResultType(t *testing.T) {
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		result := `{}`
		if req.Method == "server/discover" {
			result = `{"resultType":"complete","supportedVersions":["2026-07-28"],"capabilities":{"tools":{}}}`
		}
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + string(req.ID) + `,"result":` + result + `}`))
	}))
	defer hs.Close()
	c, err := Dial(ctxT(t), ServerConfig{Name: "m", MCPServer: config.MCPServer{URL: hs.URL}}, "", ClientInfo{Name: "x"}, hs.Client(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.ListTools(ctxT(t)); err == nil || !strings.Contains(err.Error(), "missing required resultType") {
		t.Fatalf("err = %v", err)
	}
}

// An unsupported-version error that names only earlier revisions is a
// legacy server; one naming a later revision only fails.
func TestProbeUnsupportedVersion(t *testing.T) {
	for _, tc := range []struct {
		supported string
		wantErr   bool
	}{{`["2025-11-25"]`, false}, {`["2027-01-01"]`, true}} {
		hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			w.Header().Set("Content-Type", "application/json")
			switch req.Method {
			case "server/discover":
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + string(req.ID) + `,"error":{"code":-32022,"message":"no","data":{"supported":` + tc.supported + `}}}`))
			case "initialize":
				_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + string(req.ID) + `,"result":{"protocolVersion":"2025-11-25","capabilities":{},"serverInfo":{"name":"old","version":"1"}}}`))
			default:
				w.WriteHeader(http.StatusAccepted)
			}
		}))
		c, err := Dial(ctxT(t), ServerConfig{Name: "m", MCPServer: config.MCPServer{URL: hs.URL}}, "", ClientInfo{Name: "x"}, hs.Client(), nil)
		if tc.wantErr != (err != nil) {
			t.Fatalf("supported %s: err = %v", tc.supported, err)
		}
		if err == nil {
			_ = c.Close()
		}
		hs.Close()
	}
}

func TestParseSkillEntry(t *testing.T) {
	d := "sha256:" + strings.Repeat("a", 64)
	ok := `{"uri":"skill://s/pdf/SKILL.md","frontmatter":{"name":"pdf","description":"PDFs"},"resources":[{"uri":"skill://s/pdf/SKILL.md","digest":"` + d + `","size":10},{"uri":"skill://s/pdf/ref.md","digest":"` + d + `","size":5}]}`
	if e, reason := ParseSkillEntry(json.RawMessage(ok)); reason != "" || e.Name != "pdf" || e.SkillMD.Size != 10 || len(e.Files) != 2 {
		t.Fatalf("ok entry = %+v %q", e, reason)
	}
	for want, raw := range map[string]string{
		"name_mismatch":    `{"uri":"skill://s/pdf/SKILL.md","frontmatter":{"name":"doc","description":""},"resources":[]}`,
		"invalid_name":     `{"uri":"skill://s/Bad_Name/SKILL.md","frontmatter":{"name":"Bad_Name","description":""},"resources":[]}`,
		"dynamic_declined": `{"uri":"skill://s/pdf/SKILL.md","frontmatter":{"name":"pdf","description":""},"resources":"dynamic"}`,
		"invalid_manifest": `{"uri":"skill://s/pdf/SKILL.md","frontmatter":{"name":"pdf","description":""},"resources":[{"uri":"skill://other/x","digest":"` + d + `","size":1}]}`,
		"placeholder_uri":  `{"uri":"skill://s/$x/pdf/SKILL.md","frontmatter":{"name":"pdf","description":""},"resources":[]}`,
		"invalid_entry":    `{"uri":"skill://s/pdf/README.md","frontmatter":{"name":"pdf","description":""},"resources":[]}`,
	} {
		if _, reason := ParseSkillEntry(json.RawMessage(raw)); reason != want {
			t.Errorf("%s: reason = %q", raw, reason)
		}
	}
}

// A SKILL.md whose checksum differs from the listing is refused.
func TestReadSkillMDChecksDigest(t *testing.T) {
	srv := mcptest.NewServer()
	srv.Modern, srv.Skills, srv.BadDigest = true, mcptest.DefaultSkills(), true
	hs := httptest.NewServer(srv.HTTPHandler())
	defer hs.Close()
	c, err := Dial(ctxT(t), ServerConfig{Name: "m", MCPServer: config.MCPServer{URL: hs.URL}}, "", ClientInfo{Name: "x"}, hs.Client(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	l, err := c.ListSkills(ctxT(t))
	if err != nil || len(l.Skills) != 1 {
		t.Fatalf("ListSkills = %+v, %v", l, err)
	}
	_, err = c.ReadSkillMD(ctxT(t), l.Skills[0])
	if le, ok := err.(*SkillLoadError); !ok || le.Reason != "digest_mismatch" {
		t.Fatalf("err = %v", err)
	}
}

// The pool keeps a modern server's skills in its state.
func TestPoolKeepsSkills(t *testing.T) {
	p := NewPool(PoolOptions{})
	defer p.Close()
	ws := t.TempDir()
	p.Register(ws, modernStdioConfig("sk", true))
	st, err := p.Ensure(ctxT(t), ws, "sk")
	if err != nil || len(st.Skills) != 1 || st.Skills[0].Name != "greet-user" || !st.Server.Modern {
		t.Fatalf("state = %+v, %v", st, err)
	}
	md, err := p.ReadSkill(ctxT(t), ws, "sk", st.Skills[0])
	if err != nil || !strings.HasPrefix(md, "---\nname: greet-user") {
		t.Fatalf("ReadSkill = %q, %v", md, err)
	}
}

// OWN-045: an MCP skill's version is Claude Code's `tWe`: the SHA-256 of
// the length-prefixed (in UTF-8 bytes) server name, SKILL.md address
// and files (address, digest) sorted by the bytes of the address,
// whatever order the server lists them in.
func TestSkillVersion(t *testing.T) {
	e := SkillEntry{URI: "skill://docs/greet/SKILL.md", Files: []SkillFile{
		{URI: "skill://docs/greet/z.txt", Digest: "sha256:" + strings.Repeat("b", 64)},
		{URI: "skill://docs/greet/SKILL.md", Digest: "sha256:" + strings.Repeat("a", 64)},
		{URI: "skill://docs/greet/é.md", Digest: "sha256:" + strings.Repeat("c", 64)},
	}}
	const want = "sha256:8f06fd8c557f7b91a61a78b04cd3fd0b45bf8b44a6ade32b72dab6473ae775b7"
	if got := SkillVersion("docs", e); got != want {
		t.Fatalf("version = %s", got)
	}
	e.Files[0], e.Files[2] = e.Files[2], e.Files[0]
	if got := SkillVersion("docs", e); got != want {
		t.Fatalf("order changed the version: %s", got)
	}
	if SkillVersion("docs2", e) == want {
		t.Fatal("the server name is not in the version")
	}
	e.Files[1].Digest = "sha256:" + strings.Repeat("d", 64)
	if SkillVersion("docs", e) == want {
		t.Fatal("a file's digest is not in the version")
	}
}
