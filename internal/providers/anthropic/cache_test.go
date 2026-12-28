package anthropic

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// Golden request skeletons of the prompt cache cases of
// docs/cc-parity/prompt-caching.md. Each case builds the request sxh
// sends for it and compares the wire skeleton (beta header, system
// blocks, message blocks, and where cache_control sits) with the
// skeleton of Claude Code 2.1.337's captured request for the same case,
// read the same way (the capture's billing-header block and its
// mid-conversation system messages, which sxh does not send, left out).

// skeleton renders a request body and its anthropic-beta header.
func skeleton(body map[string]any, beta string) string {
	var b strings.Builder
	cc := func(m map[string]any) string {
		c, ok := m["cache_control"].(map[string]any)
		if !ok {
			return "-"
		}
		out := "ephemeral"
		if ttl, ok := c["ttl"].(string); ok {
			out += " " + ttl
		}
		if scope, ok := c["scope"].(string); ok {
			out += " scope " + scope
		}
		return out
	}
	for _, name := range []string{providers.BetaExtendedCacheTTL, betaPromptCachingScope, betaCacheDiagnosis} {
		if strings.Contains(beta, name) {
			fmt.Fprintf(&b, "beta %s\n", name)
		}
	}
	sys, _ := body["system"].([]any)
	for _, s := range sys {
		m := s.(map[string]any)
		text := m["text"].(string)
		fmt.Fprintf(&b, "system %q %s\n", firstLine(text), cc(m))
	}
	if tools, _ := body["tools"].([]any); len(tools) > 0 {
		n := 0
		for _, t := range tools {
			if _, ok := t.(map[string]any)["cache_control"]; ok {
				n++
			}
		}
		real := slices.DeleteFunc(slices.Clone(tools), func(t any) bool { return t.(map[string]any)["name"] == placeholderName })
		fmt.Fprintf(&b, "tools %d, %d with cache_control\n", len(real), n)
	}
	for i, m := range body["messages"].([]any) {
		msg := m.(map[string]any)
		if text, ok := msg["content"].(string); ok {
			fmt.Fprintf(&b, "msg %d %s string %q\n", i, msg["role"], firstLine(text))
			continue
		}
		for _, c := range msg["content"].([]any) {
			blk := c.(map[string]any)
			label := ""
			switch blk["type"] {
			case "text":
				label = fmt.Sprintf(" %q", firstLine(blk["text"].(string)))
			case "tool_use":
				label = " " + blk["name"].(string)
			}
			fmt.Fprintf(&b, "msg %d %s %s%s %s\n", i, msg["role"], blk["type"], label, cc(blk))
		}
	}
	return b.String()
}

func firstLine(s string) string {
	s = strings.TrimPrefix(s, "\n")
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 26 {
		s = s[:26]
	}
	return s
}

// capture sends req through the adapter and returns its skeleton.
func capture(t *testing.T, req providers.Request) string {
	t.Helper()
	var body map[string]any
	var beta string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		beta = r.Header.Get("anthropic-beta")
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, okSSE)
	}))
	t.Cleanup(srv.Close)
	runStream(t, srv, req)
	return skeleton(body, beta)
}

// The main conversation's system prompt as the agent loop builds it:
// the identity line, the static part, the session's part.
const (
	mainIdentity = "You are sxh, an autonomous coding agent."
	mainStatic   = "Stay inside the workspace. Ask for approval before destructive operations.\n"
	mainDynamic  = "Available tools: Bash, Read\n"
	mainSystem   = mainIdentity + "\n" + mainStatic + "\n\n" + mainDynamic
	environment  = "# Environment\nYou have been invoked in the following environment: \n - Primary working directory: /w"
)

// system is a mid-conversation system message.
func system(text string) providers.Message {
	return providers.Message{Role: providers.RoleSystem, Blocks: []providers.ContentBlock{providers.TextBlock{Text: text}}}
}

func user(texts ...string) providers.Message {
	m := providers.Message{Role: providers.RoleUser}
	for _, t := range texts {
		m.Blocks = append(m.Blocks, providers.TextBlock{Text: t})
	}
	return m
}

func assistantText(text string) providers.Message {
	return providers.Message{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{providers.TextBlock{Text: text}}}
}

func toolUse(id string) providers.Message {
	return providers.Message{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{
		providers.ToolUseBlock{CallID: id, Name: "Bash", Input: json.RawMessage(`{"command":"echo one"}`)},
	}}
}

func toolResult(id string) providers.Message {
	return providers.Message{Role: providers.RoleTool, Blocks: []providers.ContentBlock{providers.ToolResultBlock{CallID: id, Content: "one"}}}
}

// conversation is a request of the main conversation as the agent loop
// builds it.
func conversation(cache providers.PromptCache, msgs ...providers.Message) providers.Request {
	return providers.Request{
		System: mainSystem, SystemBlocks: providers.ConversationBlocks(mainIdentity, mainStatic, mainDynamic), Messages: msgs,
		Tools: []providers.ToolDef{{Name: "Bash"}, {Name: "Read"}}, Cache: cache,
	}
}

var on5m = providers.PromptCache{On: true, TTL: providers.CacheTTL5m}

func TestPromptCacheGoldens(t *testing.T) {
	skip := on5m
	skip.SkipWrite = true
	cases := []struct {
		name string
		env  map[string]string
		req  providers.Request
		want string
	}{{
		// Captured: c1/req-002 (claude -p, first request). The system
		// identity line and the rest each end a breakpoint; the
		// environment system message after the prompt ends the last.
		name: "main turn",
		req:  conversation(on5m, user("Say hi in three words."), system(environment)),
		want: `system "You are sxh, an autonomous" ephemeral
system "Stay inside the workspace." ephemeral
tools 2, 0 with cache_control
msg 0 user string "Say hi in three words."
msg 1 system text "# Environment" ephemeral
`,
	}, {
		// Captured: c3/req-002 (--continue): the previous answer and the
		// new prompt end the two message breakpoints.
		name: "turn N+1",
		req: conversation(on5m, user("first"), toolUse("c1"), toolResult("c1"), toolUse("c2"), toolResult("c2"),
			assistantText("done"), user("Now say bye in two words.")),
		want: `system "You are sxh, an autonomous" ephemeral
system "Stay inside the workspace." ephemeral
tools 2, 0 with cache_control
msg 0 user string "first"
msg 1 assistant tool_use Bash -
msg 2 user tool_result -
msg 3 assistant tool_use Bash -
msg 4 user tool_result -
msg 5 assistant text "done" -
msg 6 user text "Now say bye in two words." ephemeral
`,
	}, {
		// Captured: c2/req-003 and req-004, c8/req-006: the tool call
		// and its result; the environment message before them is a
		// string.
		name: "tool loop",
		req:  conversation(on5m, user("run it"), system(environment), toolUse("c1"), toolResult("c1")),
		want: `system "You are sxh, an autonomous" ephemeral
system "Stay inside the workspace." ephemeral
tools 2, 0 with cache_control
msg 0 user string "run it"
msg 1 system string "# Environment"
msg 2 assistant tool_use Bash -
msg 3 user tool_result ephemeral
`,
	}, {
		// Captured: c8/req-007: the next prompt after the answer.
		name: "next prompt",
		req: conversation(on5m, user("Create notes.txt"), system(environment), toolUse("c1"), toolResult("c1"),
			assistantText("done"), user("Now say bye.")),
		want: `system "You are sxh, an autonomous" ephemeral
system "Stay inside the workspace." ephemeral
tools 2, 0 with cache_control
msg 0 user string "Create notes.txt"
msg 1 system string "# Environment"
msg 2 assistant tool_use Bash -
msg 3 user tool_result -
msg 4 assistant text "done" -
msg 5 user text "Now say bye." ephemeral
`,
	}, {
		// Captured: c8/req-010: after a compaction the deferred tools are
		// announced again, in a system message after the prompt that
		// takes the last breakpoint; the prompt takes none.
		name: "notice after compaction",
		req: conversation(on5m, user("This session is being continued"), assistantText("bye"), user("Say again."),
			system("The following deferred tools are now available via ToolSearch.")),
		want: `system "You are sxh, an autonomous" ephemeral
system "Stay inside the workspace." ephemeral
tools 2, 0 with cache_control
msg 0 user string "This session is being cont"
msg 1 assistant text "bye" -
msg 2 user string "Say again."
msg 3 system text "The following deferred too" ephemeral
`,
	}, {
		// Captured: c7/req-002 (first-party base URL): the identity line
		// without a breakpoint, the static part with a global-scope one,
		// the session's part; the scope and diagnosis betas.
		name: "first party",
		env:  map[string]string{"_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL": "1"},
		req:  conversation(on5m, user("Run it."), system(environment)),
		want: `beta prompt-caching-scope-2026-01-05
beta cache-diagnosis-2026-04-07
system "You are sxh, an autonomous" -
system "Stay inside the workspace." ephemeral scope global
system "Available tools: Bash, Rea" ephemeral
tools 2, 0 with cache_control
msg 0 user string "Run it."
msg 1 system text "# Environment" ephemeral
`,
	}, {
		// Captured: c7/req-003: the tool loop on a first-party base URL.
		name: "first party tool loop",
		env:  map[string]string{"_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL": "1"},
		req:  conversation(on5m, user("Run it."), system(environment), toolUse("c1"), toolResult("c1")),
		want: `beta prompt-caching-scope-2026-01-05
beta cache-diagnosis-2026-04-07
system "You are sxh, an autonomous" -
system "Stay inside the workspace." ephemeral scope global
system "Available tools: Bash, Rea" ephemeral
tools 2, 0 with cache_control
msg 0 user string "Run it."
msg 1 system string "# Environment"
msg 2 assistant tool_use Bash -
msg 3 user tool_result ephemeral
`,
	}, {
		// First party with caching off (bundle BRa, KUi): the same
		// blocks and betas, no breakpoint.
		name: "first party caching disabled",
		env:  map[string]string{"_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL": "1"},
		req:  conversation(providers.PromptCache{}, user("Run it."), system(environment)),
		want: `beta prompt-caching-scope-2026-01-05
beta cache-diagnosis-2026-04-07
system "You are sxh, an autonomous" -
system "Stay inside the workspace." -
system "Available tools: Bash, Rea" -
tools 2, 0 with cache_control
msg 0 user string "Run it."
msg 1 system string "# Environment"
`,
	}, {
		// First party under CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS
		// (bundle lb): no global scope, no betas (c9's layout).
		name: "first party experimental betas disabled",
		env: map[string]string{"_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL": "1",
			"CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS": "1"},
		req: conversation(providers.PromptCache{On: true, TTL: providers.CacheTTL5m, NoBetas: true},
			user("Run it."), system(environment)),
		want: `system "You are sxh, an autonomous" ephemeral
system "Stay inside the workspace." ephemeral
tools 2, 0 with cache_control
msg 0 user text "Run it." ephemeral
msg 1 system string "# Environment"
`,
	}, {
		// A model before claude-opus-4-8 (bundle Rv) gets the system
		// message as a system reminder in the prompt's message, before
		// the prompt (Claude Code 2.1.339, parity harness model/id).
		name: "older model",
		req: func() providers.Request {
			r := conversation(on5m, user("Run it."), system(environment))
			r.Model = "claude-sonnet-4-5-20250929"
			return r
		}(),
		want: `system "You are sxh, an autonomous" ephemeral
system "Stay inside the workspace." ephemeral
tools 2, 0 with cache_control
msg 0 user text "<system-reminder>" -
msg 0 user text "Run it." ephemeral
`,
	}, {
		// Captured: c6/req-006: an assistant message that ends with its
		// text after a thinking block takes the breakpoint on the text.
		name: "assistant with thinking",
		req: conversation(on5m, user("go"), providers.Message{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{
			providers.TextBlock{Text: "The agent is still running."},
		}}, user("<system-reminder>notification</system-reminder>")),
		want: `system "You are sxh, an autonomous" ephemeral
system "Stay inside the workspace." ephemeral
tools 2, 0 with cache_control
msg 0 user string "go"
msg 1 assistant text "The agent is still running" -
msg 2 user text "<system-reminder>notificat" ephemeral
`,
	}, {
		// Captured: c6/req-004, req-005 (Agent tool): a subagent's
		// requests are laid out as the main conversation's.
		name: "subagent",
		req: providers.Request{
			System:       "You are sxh, an autonomous coding agent.\nYou are a subagent.\n\nWorkspace root: /w\n",
			SystemBlocks: providers.IdentityBlocks("You are sxh, an autonomous coding agent.\nYou are a subagent.\n\nWorkspace root: /w\n"),
			Messages:     []providers.Message{user("Run echo sub."), toolUse("s1"), toolResult("s1")}, Cache: on5m,
		},
		want: `system "You are sxh, an autonomous" ephemeral
system "You are a subagent." ephemeral
msg 0 user string "Run echo sub."
msg 1 assistant tool_use Bash -
msg 2 user tool_result ephemeral
`,
	}, {
		// Captured: c8/req-009 (/compact): the conversation forked, one
		// breakpoint on the message before the compaction prompt.
		name: "compaction",
		req:  conversation(skip, user("first"), assistantText("bye"), user("CRITICAL: Respond with TEXT ONLY.")),
		want: `system "You are sxh, an autonomous" ephemeral
system "Stay inside the workspace." ephemeral
tools 2, 0 with cache_control
msg 0 user string "first"
msg 1 assistant text "bye" ephemeral
msg 2 user string "CRITICAL: Respond with TEX"
`,
	}, {
		// Captured: c8/req-008 (/btw): as compaction.
		name: "side question",
		req:  conversation(skip, user("first"), assistantText("bye"), user("<system-reminder>side</system-reminder>", "what file?")),
		want: `system "You are sxh, an autonomous" ephemeral
system "Stay inside the workspace." ephemeral
tools 2, 0 with cache_control
msg 0 user string "first"
msg 1 assistant text "bye" ephemeral
msg 2 user text "<system-reminder>side</sys" -
msg 2 user text "what file?" -
`,
	}, {
		// Captured: c8/req-004 (session title): a one-prompt helper sends
		// no breakpoint; its system is still an array of blocks.
		name: "title helper",
		req:  providers.Request{System: "You name coding sessions.", Messages: []providers.Message{user("<session>fix</session>")}},
		want: `system "You name coding sessions." -
msg 0 user string "<session>fix</session>"
`,
	}, {
		// Captured: permission-modes classifier-stage1-block.json: the
		// classifier prompt ends a breakpoint, the session context does
		// not; the last user line and the action do.
		name: "auto mode classifier",
		req: providers.Request{
			System: "You are a security monitor.\n## Session Context\n- user\n",
			SystemBlocks: []providers.SystemBlock{
				{Text: "You are a security monitor.", Cache: true}, {Text: "\n## Session Context\n- user\n"},
			},
			Messages: []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{
				providers.TextBlock{Text: "<transcript>\n"},
				providers.TextBlock{Text: `{"user":"ls"}` + "\n"},
				providers.TextBlock{Text: `{"Bash":"ls"}` + "\n"},
				providers.TextBlock{Text: `{"user":"push"}` + "\n", CacheBreakpoint: true},
				providers.TextBlock{Text: `{"Bash":"git push --force"}` + "\n", CacheBreakpoint: true},
				providers.TextBlock{Text: "</transcript>\n"},
				providers.TextBlock{Text: "Err on the side of blocking."},
			}}},
			Cache: on5m,
		},
		want: `system "You are a security monitor" ephemeral
system "## Session Context" -
msg 0 user text "<transcript>" -
msg 0 user text "{\"user\":\"ls\"}" -
msg 0 user text "{\"Bash\":\"ls\"}" -
msg 0 user text "{\"user\":\"push\"}" ephemeral
msg 0 user text "{\"Bash\":\"git push --force\"" ephemeral
msg 0 user text "</transcript>" -
msg 0 user text "Err on the side of blockin" -
`,
	}, {
		// Captured: c4 (ENABLE_PROMPT_CACHING_1H=1): ttl 1h everywhere and
		// the extended-cache-ttl beta.
		name: "one hour",
		req:  conversation(providers.PromptCache{On: true, TTL: providers.CacheTTL1h}, user("run it"), toolUse("c1"), toolResult("c1")),
		want: `beta extended-cache-ttl-2025-04-11
system "You are sxh, an autonomous" ephemeral 1h
system "Stay inside the workspace." ephemeral 1h
tools 2, 0 with cache_control
msg 0 user string "run it"
msg 1 assistant tool_use Bash -
msg 2 user tool_result ephemeral 1h
`,
	}, {
		// Captured: c9 (ENABLE_PROMPT_CACHING_1H=1 and
		// CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS=1): ttl 1h without the
		// beta header, one message breakpoint.
		name: "experimental betas disabled",
		req: conversation(providers.PromptCache{On: true, TTL: providers.CacheTTL1h, NoBetas: true},
			user("run it"), system(environment), toolUse("c1"), toolResult("c1")),
		want: `system "You are sxh, an autonomous" ephemeral 1h
system "Stay inside the workspace." ephemeral 1h
tools 2, 0 with cache_control
msg 0 user string "run it"
msg 1 system string "# Environment"
msg 2 assistant tool_use Bash -
msg 3 user tool_result ephemeral 1h
`,
	}, {
		// Captured: c9/req-002: with experimental betas disabled the
		// trailing system message takes no breakpoint; the prompt does.
		name: "experimental betas disabled first request",
		req: conversation(providers.PromptCache{On: true, TTL: providers.CacheTTL1h, NoBetas: true},
			user("run it"), system(environment)),
		want: `system "You are sxh, an autonomous" ephemeral 1h
system "Stay inside the workspace." ephemeral 1h
tools 2, 0 with cache_control
msg 0 user text "run it" ephemeral 1h
msg 1 system string "# Environment"
`,
	}, {
		// Captured: c5 (DISABLE_PROMPT_CACHING=1): no breakpoint at all.
		name: "caching disabled",
		req:  conversation(providers.PromptCache{}, user("run it"), toolUse("c1"), toolResult("c1")),
		want: `system "You are sxh, an autonomous" -
system "Stay inside the workspace." -
tools 2, 0 with cache_control
msg 0 user string "run it"
msg 1 assistant tool_use Bash -
msg 2 user tool_result -
`,
	}, {
		// CLAUDE_CODE_MESSAGES_PROMPT_CACHE_TTL=5m under a one-hour
		// lifetime (bundle: qye): the messages keep five minutes.
		name: "messages five minutes",
		req: conversation(providers.PromptCache{On: true, TTL: providers.CacheTTL1h, MessagesTTL: providers.CacheTTL5m},
			user("run it"), toolUse("c1"), toolResult("c1")),
		want: `beta extended-cache-ttl-2025-04-11
system "You are sxh, an autonomous" ephemeral 1h
system "Stay inside the workspace." ephemeral 1h
tools 2, 0 with cache_control
msg 0 user string "run it"
msg 1 assistant tool_use Bash -
msg 2 user tool_result ephemeral
`,
	}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for k, v := range c.env {
				t.Setenv(k, v)
			}
			if got := capture(t, c.req); got != c.want {
				t.Fatalf("skeleton:\n%s\nwant (Claude Code 2.1.337; 2.1.339 without the pinned breakpoint):\n%s", got, c.want)
			}
		})
	}
}

// A system prompt whose blocks no longer add up to it (a hook changed
// it after the blocks were cut) goes as one block.
func TestPromptCacheStaleSystemBlocks(t *testing.T) {
	req := conversation(on5m, user("hi"))
	req.System += "changed\n"
	want := "system \"You are sxh, an autonomous\" ephemeral\ntools 2, 0 with cache_control\nmsg 0 user text \"hi\" ephemeral\n"
	if got := capture(t, req); got != want {
		t.Fatalf("skeleton:\n%s\nwant:\n%s", got, want)
	}
}

// An assistant message ending with a thinking block, or with white
// space, takes no breakpoint: the one before it does (bundle: Q$o, xqt).
func TestPromptCacheUnstampableAssistant(t *testing.T) {
	msgs := []anthropicMessage{
		{Role: "user", Content: []block{{Type: "text", Text: "a"}}},
		{Role: "assistant", Content: []block{{Type: "text", Text: "b"}}},
		{Role: "user", Content: []block{{Type: "text", Text: "c"}}},
		{Role: "assistant", Content: []block{{Type: "text", Text: " \n"}}},
	}
	if got := cacheMarkers(msgs, false, true, true); fmt.Sprint(got) != "[2 1]" {
		t.Fatalf("markers = %v, want [2 1]", got)
	}
	msgs[3].Content = []block{{Type: "thinking", raw: json.RawMessage(`{}`)}}
	if got := cacheMarkers(msgs, true, true, true); fmt.Sprint(got) != "[1]" {
		t.Fatalf("skip-write markers = %v, want [1]", got)
	}
}

// The cache write split by lifetime (cache_creation) is read: the
// one-hour part prices at twice the input price.
func TestCacheCreationOneHourUsage(t *testing.T) {
	sse := `event: message_start
data: {"type":"message_start","message":{"usage":{"input_tokens":3,"output_tokens":1,"cache_read_input_tokens":100,"cache_creation_input_tokens":700,"cache_creation":{"ephemeral_5m_input_tokens":200,"ephemeral_1h_input_tokens":500}}}}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}

event: message_stop
data: {"type":"message_stop"}

`
	srv := serveSSE(t, sse, nil)
	d := runStream(t, srv, providers.Request{Messages: []providers.Message{user("hi")}})
	if d.usage == nil || d.usage.CacheReadTokens != 100 || d.usage.CacheWriteTokens != 700 || d.usage.CacheWrite1hTokens != 500 {
		t.Fatalf("usage = %+v", d.usage)
	}
}

// CACHE-11: the first-party test (bundle Que, lb, Zi).
func TestGlobalScope(t *testing.T) {
	env := func(kv ...string) func(string) (string, bool) {
		return func(k string) (string, bool) {
			for i := 0; i+1 < len(kv); i += 2 {
				if kv[i] == k {
					return kv[i+1], true
				}
			}
			return "", false
		}
	}
	cases := []struct {
		base string
		env  func(string) (string, bool)
		want bool
	}{
		{"https://api.anthropic.com", nil, true},
		{"https://API.anthropic.com/", env(), true},
		{"http://127.0.0.1:4000", nil, false},
		{"https://gateway.example.com", nil, false},
		{"http://127.0.0.1:4000", env("_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL", "1"), true},
		{"https://api.anthropic.com", env("CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS", "true"), false},
		{"https://api.anthropic.com", env("CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS", "0"), true},
	}
	for _, c := range cases {
		if got := globalScope(c.base, c.env); got != c.want {
			t.Errorf("%s: got %v, want %v", c.base, got, c.want)
		}
	}
}

// TestCachePinSwitch: one message breakpoint by default, as Claude Code
// 2.1.358 without flags; with the switch (Claude Code's tengu_basalt_spur)
// the message before the last is marked as well: the last assistant
// message's last block, as in Claude Code's requests with the flag
// (docs/cc-parity/captures/cc-2.1.358/flags/cache-pin.txt).
func TestCachePinSwitch(t *testing.T) {
	build := func() []anthropicMessage {
		return []anthropicMessage{
			{Role: "user", Content: []block{{Type: "text", Text: "go"}}},
			{Role: "assistant", Content: []block{{Type: "text", Text: "I look."}, {Type: "tool_use", ID: "t1", Name: "Read"}}},
			{Role: "user", Content: []block{{Type: "tool_result", ToolUseID: "t1"}, {Type: "text", Text: "note"}}},
		}
	}
	marks := func(msgs []anthropicMessage) string {
		var out []string
		for i, m := range msgs {
			for j, b := range m.Content {
				if b.CacheControl != nil {
					out = append(out, fmt.Sprintf("%d.%d", i, j))
				}
			}
		}
		return strings.Join(out, " ")
	}
	t.Setenv(EnvCachePin, "")
	msgs := build()
	stampMessages(msgs, providers.PromptCache{On: true}, nil)
	if got := marks(msgs); got != "2.1" {
		t.Fatalf("default marks = %q, want 2.1", got)
	}
	t.Setenv(EnvCachePin, "1")
	msgs = build()
	stampMessages(msgs, providers.PromptCache{On: true}, nil)
	if got := marks(msgs); got != "1.1 2.1" {
		t.Fatalf("pinned marks = %q, want 1.1 2.1", got)
	}
	// A request that must not write the cache keeps one mark.
	msgs = build()
	stampMessages(msgs, providers.PromptCache{On: true, SkipWrite: true}, nil)
	if got := marks(msgs); got != "1.1" {
		t.Fatalf("skip-write marks = %q, want 1.1", got)
	}
}

// The Edit call kept in the history gets "replace_all": false as Claude
// Code adds it; with SXH_REPLAY_INPUT_AS_SENT (Claude Code's server flag
// tengu_humble_hammock, 2.1.358) the input stays as the model sent it.
func TestReplayInputAsSentSwitch(t *testing.T) {
	in := json.RawMessage(`{"file_path":"/a","old_string":"x","new_string":"y"}`)
	t.Setenv(EnvReplayAsSent, "")
	if got := string(replayInput("Edit", in)); !strings.Contains(got, `"replace_all":false`) {
		t.Errorf("default: %s", got)
	}
	t.Setenv(EnvReplayAsSent, "1")
	if got := string(replayInput("Edit", in)); got != string(in) {
		t.Errorf("switch on: %s, want the input as sent", got)
	}
	// An input that is no object keeps Claude Code's wrapper either way.
	if got := string(replayInput("Edit", json.RawMessage(`"oops"`))); !strings.Contains(got, "__unparsedToolInput") {
		t.Errorf("unparsed input: %s", got)
	}
}
