package hooks

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/version"
)

// ENV-01: a command hook gets the variables Claude Code 2.1.341 sets for
// hooks, each with its SXH_ name, and none of the Bash-only ones.
func TestHookChildEnvMatchesClaudeCode(t *testing.T) {
	t.Setenv("GIT_EDITOR", "")
	t.Setenv("CLAUDE_CODE_EXECPATH", "")
	t.Setenv("CLAUDE_CODE_LAUNCHED_BY_SESSION_IDS", "")
	dir := t.TempDir()
	h := Hook{Event: PreToolUse, Command: `env > env.txt`}
	r := &Runner{
		Attended:   func(string) bool { return true },
		Entrypoint: func(string) string { return "cli" },
	}
	p := Payload{SessionID: "sess-1", ToolName: "Bash", Effort: &Effort{Level: "high"}}
	res := r.Dispatch(context.Background(), []Hook{h}, PreToolUse, "Bash", dir, p, nil)
	if len(res.Outcomes) != 1 || res.Outcomes[0].ExitCode != 0 {
		t.Fatalf("result = %+v", res)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "env.txt"))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, l := range strings.Split(string(raw), "\n") {
		if k, v, ok := strings.Cut(l, "="); ok {
			got[k] = v
		}
	}
	ver := strings.ReplaceAll(version.Version, ".", "-")
	want := map[string]string{
		"CLAUDE_CODE_SESSION_ID": "sess-1", "SXH_SESSION_ID": "sess-1",
		"CLAUDECODE": "1", "SXHCODE": "1",
		"CLAUDE_CODE_ENTRYPOINT": "cli", "SXH_ENTRYPOINT": "cli",
		"AI_AGENT": "sxh_" + ver + "_harness", "SXH_VERSION": version.Version,
		"CLAUDE_CODE_CHILD_SESSION": "1", "SXH_CHILD_SESSION": "1",
		"CLAUDE_CODE_SESSION_ATTENDED": "1", "SXH_SESSION_ATTENDED": "1",
		"CLAUDE_PID": strconv.Itoa(os.Getpid()), "SXH_PID": strconv.Itoa(os.Getpid()),
		"CLAUDE_EFFORT": "high", "SXH_EFFORT": "high",
		"CLAUDE_PROJECT_DIR": dir, "SXH_PROJECT_DIR": dir,
		"COREPACK_ENABLE_AUTO_PIN": "0", "NoDefaultCurrentDirectoryInExePath": "1",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	for _, k := range []string{"GIT_EDITOR", "CLAUDE_CODE_EXECPATH", "CLAUDE_CODE_LAUNCHED_BY_SESSION_IDS"} {
		if got[k] != "" {
			t.Errorf("%s = %q, want unset in a hook", k, got[k])
		}
	}

	// Print mode: sdk-cli and not attended; no effort without one in
	// the event; a subagent's hook carries its main session's id.
	t.Setenv("CLAUDE_EFFORT", "")
	t.Setenv("SXH_EFFORT", "")
	r = &Runner{Attended: func(string) bool { return false }, MainSession: func(string) string { return "sess-main" }}
	res = r.Dispatch(context.Background(), []Hook{h}, PreToolUse, "Bash", dir, Payload{SessionID: "sess-2", ToolName: "Bash"}, nil)
	if len(res.Outcomes) != 1 || res.Outcomes[0].ExitCode != 0 {
		t.Fatalf("result = %+v", res)
	}
	raw, _ = os.ReadFile(filepath.Join(dir, "env.txt"))
	s := string(raw)
	for _, line := range []string{"CLAUDE_CODE_ENTRYPOINT=sdk-cli", "CLAUDE_CODE_SESSION_ATTENDED=0", "CLAUDE_CODE_SESSION_ID=sess-main"} {
		if !strings.Contains(s, "\n"+line+"\n") && !strings.HasPrefix(s, line+"\n") {
			t.Errorf("print-mode hook env lacks %s", line)
		}
	}
	if strings.Contains(s, "\nCLAUDE_EFFORT=") {
		t.Errorf("CLAUDE_EFFORT set without an effort in the event")
	}
}

// ENV-07: a subagent's hook reads its main session's session_id and
// transcript_path, as Claude Code sends them (the subagent is agent_id),
// and CLAUDE_CODE_SESSION_ID agrees.
func TestSubagentHookInputCarriesMainSession(t *testing.T) {
	dir := t.TempDir()
	h := Hook{Event: PreToolUse, Command: `cat > in.json; printf '%s' "$CLAUDE_CODE_SESSION_ID" > sid.txt`}
	r := &Runner{
		MainSession:    func(id string) string { return map[string]string{"sub": "main"}[id] },
		TranscriptPath: func(_ context.Context, id string) string { return "/t/" + id + ".jsonl" },
	}
	p := Payload{SessionID: "sub", AgentID: "sub", AgentType: "Explore", ToolName: "Bash"}
	res := r.Dispatch(context.Background(), []Hook{h}, PreToolUse, "Bash", dir, p, nil)
	if len(res.Outcomes) != 1 || res.Outcomes[0].ExitCode != 0 {
		t.Fatalf("result = %+v", res)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "in.json"))
	var in map[string]any
	if err := json.Unmarshal(raw, &in); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	if in["session_id"] != "main" || in["transcript_path"] != "/t/main.jsonl" || in["agent_id"] != "sub" || in["agent_type"] != "Explore" {
		t.Fatalf("input = %s", raw)
	}
	if sid, _ := os.ReadFile(filepath.Join(dir, "sid.txt")); string(sid) != "main" {
		t.Fatalf("CLAUDE_CODE_SESSION_ID = %q", sid)
	}
	// A main session's own hook is unchanged.
	res = r.Dispatch(context.Background(), []Hook{h}, PreToolUse, "Bash", dir, Payload{SessionID: "main", ToolName: "Bash"}, nil)
	raw, _ = os.ReadFile(filepath.Join(dir, "in.json"))
	if err := json.Unmarshal(raw, &in); err != nil || in["session_id"] != "main" || in["transcript_path"] != "/t/main.jsonl" {
		t.Fatalf("main input = %s", raw)
	}
}
