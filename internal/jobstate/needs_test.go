package jobstate

import (
	"encoding/json"
	"testing"
)

// The needs texts of Claude Code 2.1.351's agents view (hubstate probes
// 2026-12-18: `approve Bash: touch perm.txt`, `answer: Which colour do
// you want? (Red · Blue)`, `API unavailable — retry · API Error: 529
// Overloaded. …`).
func TestNeedsTextsLikeClaudeCode(t *testing.T) {
	for _, tc := range []struct {
		tool, input, want string
	}{
		{"Bash", `{"command":"touch perm.txt"}`, "approve Bash: touch perm.txt"},
		{"Write", `{"file_path":"/w/a.go","content":"x"}`, "approve Write: /w/a.go"},
		{"WebFetch", `{"url":"https://example.com","prompt":"p"}`, "approve WebFetch: https://example.com"},
		{"mcp__srv__tool", `{"q":1}`, "approve mcp__srv__tool"},
		{"Bash", `{"command":"echo a\n  b"}`, "approve Bash: echo a b"},
		{"ExitPlanMode", `{"plan":"x"}`, "approve plan"},
		{"AskUserQuestion", `{"questions":[{"question":"Which colour do you want?","options":[{"label":"Red"},{"label":"Blue"}]}]}`, "answer: Which colour do you want? (Red · Blue)"},
		{"AskUserQuestion", `{}`, "answer question"},
		// The sandbox's network prompt (Claude Code 2.1.337 wKe, "sandbox
		// request": `allow network: <host>`).
		{"SandboxNetworkAccess", `{"host":"example.com","port":443}`, "allow network: example.com"},
		{"SandboxNetworkAccess", `{}`, "allow network"},
	} {
		if got := ApprovalNeeds(tc.tool, json.RawMessage(tc.input)); got != tc.want {
			t.Errorf("%s %s: %q, want %q", tc.tool, tc.input, got, tc.want)
		}
	}
	if got := QuestionNeeds(json.RawMessage(`{"questions":[{"question":"Name?"}]}`)); got != "answer: Name?" {
		t.Errorf("no options: %q", got)
	}
	if got := InputNeeds("Sign in to the server"); got != "awaiting input: Sign in to the server" {
		t.Errorf("dialog: %q", got)
	}
	// An MCP server's elicitation names the server (Claude Code 2.1.337
	// wKe, "input needed": `MCP input: <server>`).
	if got := ElicitationNeeds("github", "Sign in"); got != "MCP input: github" {
		t.Errorf("elicitation: %q", got)
	}
	if got := ElicitationNeeds("", "Sign in"); got != "awaiting input: Sign in" {
		t.Errorf("elicitation without a server: %q", got)
	}
}

func TestAPIErrorStateLikeClaudeCode(t *testing.T) {
	st, needs, detail := APIErrorState("server_error", "API Error: 529 Overloaded. This is a server-side issue.")
	if st != Blocked || needs != "API unavailable — retry · API Error: 529 Overloaded. This is a server-side issue." || detail != "API Error: 529 Overloaded. This is a server-side issue." {
		t.Fatalf("529: %q %q %q", st, needs, detail)
	}
	st, needs, detail = APIErrorState("unknown", "API Error: 400 something odd")
	if st != Failed || needs != "" || detail != "API Error: 400 something odd" {
		t.Fatalf("400: %q %q %q", st, needs, detail)
	}
	if _, needs, _ = APIErrorState("authentication_failed", "Not logged in · Please run /login"); needs != "login required — run /login" {
		t.Fatalf("login: %q", needs)
	}
}
