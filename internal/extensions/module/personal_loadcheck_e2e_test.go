package extmodule_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
)

// TestPersonalLoadCheck (OWN-120): under
// CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG a user settings file that did
// not load what guards the session stops every prompt, with Claude
// Code's words (2.1.337 `xQs`, `RHe`); hooks that are only switched off
// are said once (`AHe`); CLAUDE_CODE_PERSONAL_CONFIG_FIX ends the
// message and CLAUDE_CODE_PERSONAL_HOOKS_OFF adds its notice (`fcd`).
// Without the restriction nothing of this happens.
func TestPersonalLoadCheck(t *testing.T) {
	t.Setenv("CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG", "")
	t.Setenv("SXH_RESTRICT_PERSONAL_CONFIG", "")
	t.Setenv("CLAUDE_CODE_PERSONAL_CONFIG_FIX", "")
	t.Setenv("CLAUDE_CODE_PERSONAL_HOOKS_OFF", "")
	ctx := context.Background()
	const tail = " (This check is on because the session was started with CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG set.)"
	// start makes a session over a user settings file and runs one
	// prompt in it.
	type run struct {
		e      *env
		sid    string
		file   string
		status string
		err    string
	}
	start := func(t *testing.T, userSettings string, cfg map[string]any) run {
		t.Helper()
		// fullEnv with the user settings file named before the daemon
		// starts: a test daemon reads it from the environment
		// (settings.ResolvePaths).
		e := &env{t: t, user: t.TempDir(), ws: t.TempDir(), trust: &trustStub{paths: map[string]bool{}}}
		e.write("~/settings.json", userSettings)
		t.Setenv(settings.EnvUserFile, filepath.Join(e.user, "settings.json"))
		e.d = daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) { c.Extensions.UserDir = e.user }})
		e.c = e.d.Client(t)
		sid := e.session(e.c, "admin")
		if cfg != nil {
			cfg["session_id"] = sid
			if err := e.c.Do(ctx, "session.configure", cfg, nil); err != nil {
				t.Fatal(err)
			}
		}
		e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"done"}})
		tr := e.run(e.c, sid, "hello")
		return run{e: e, sid: sid, file: filepath.Join(e.user, "settings.json"), status: tr.Status, err: tr.Error}
	}
	restricted := func(more ...string) map[string]any {
		cfg := map[string]any{"restrict_personal_config": "true"}
		for i := 0; i+1 < len(more); i += 2 {
			cfg[more[i]] = more[i+1]
		}
		return cfg
	}
	notices := func(r run) []string {
		var out []string
		for _, row := range hookRowsOf(t, r.e, r.sid) {
			if row["subtype"] == "hook_system_message" && row["hook_name"] == "Claude Code" {
				out = append(out, row["content"].(string))
			}
		}
		return out
	}

	t.Run("a file that is not JSON", func(t *testing.T) {
		r := start(t, `{"hooks": `, restricted())
		want := "Claude Code is blocking every prompt and tool call in this session because your user settings file " + r.file + " has errors, so none of its hooks or permission rules are in effect:\n- (whole file): "
		if r.status == "COMPLETED" || !strings.Contains(r.err, want) || !strings.HasSuffix(r.err, "\nFix the file, then start a new session."+tail) {
			t.Errorf("status %s, error:\n%s", r.status, r.err)
		}
		if r := start(t, `{"hooks": `, nil); r.status != "COMPLETED" {
			t.Errorf("without the restriction: %s %s", r.status, r.err)
		}
	})
	const promptHook = `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"true"},{"type":"prompt","prompt":"ok?"}]}],"PostToolUse":[{"hooks":[{"type":"prompt","prompt":"fine"}]}]}}`
	t.Run("a hook that is neither command nor http", func(t *testing.T) {
		r := start(t, promptHook, restricted())
		want := "Claude Code is blocking every prompt and tool call in this session because these hooks in " + r.file +
			" are on PreToolUse, PermissionRequest, PreModelSwitch, UserPromptSubmit, UserPromptExpansion or PreSkillShellCommand, where only command and http hooks are allowed in this session:\n" +
			"- hooks.PreToolUse.0.hooks.1: is a prompt hook\n" +
			"Change them to command or http hooks or move them to another event, then start a new session." + tail
		if r.status == "COMPLETED" || !strings.HasSuffix(r.err, want) {
			t.Errorf("status %s, error:\n%s\nwant:\n%s", r.status, r.err, want)
		}
		// The program that started the session says what to do.
		r = start(t, promptHook, restricted("personal_config_fix", "Ask the help desk."))
		if !strings.HasSuffix(r.err, "Change them to command or http hooks or move them to another event. Ask the help desk."+tail) {
			t.Errorf("with a fix text:\n%s", r.err)
		}
		if r := start(t, promptHook, nil); r.status != "COMPLETED" {
			t.Errorf("without the restriction: %s %s", r.status, r.err)
		}
	})
	t.Run("hooks the file itself turns off", func(t *testing.T) {
		r := start(t, `{"disableAllHooks":true,"hooks":{"PreToolUse":[{"hooks":[{"type":"command","command":"true"}]}]}}`, restricted())
		if r.status != "COMPLETED" {
			t.Fatalf("status %s: %s", r.status, r.err)
		}
		want := "The hooks in " + r.file + ` aren't running in this session because this file sets "disableAllHooks". To run them, remove it from the file and start a new session.`
		if got := notices(r); len(got) != 1 || got[0] != want {
			t.Errorf("notices = %q", got)
		}
		// Once in the session.
		r.e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"done"}})
		r.e.run(r.e.c, r.sid, "again")
		if got := notices(r); len(got) != 1 {
			t.Errorf("after a second prompt: %q", got)
		}
	})
	t.Run("a clean file", func(t *testing.T) {
		r := start(t, `{"hooks":{"PreToolUse":[{"hooks":[{"type":"command","command":"true"}]}]}}`, restricted())
		if r.status != "COMPLETED" || len(notices(r)) != 0 {
			t.Errorf("status %s (%s), notices %q", r.status, r.err, notices(r))
		}
	})
	t.Run("hooks the starting program kept out", func(t *testing.T) {
		r := start(t, `{}`, restricted("personal_hooks_off", "host"))
		want := "Your own Claude Code hooks aren't running in this session: the program that started Claude Code kept them out. If a new session doesn't bring them back, ask whoever runs these sessions."
		if got := notices(r); r.status != "COMPLETED" || len(got) != 1 || got[0] != want {
			t.Errorf("status %s, notices %q", r.status, got)
		}
		// The key takes Claude Code's four words only.
		if err := r.e.c.Do(ctx, "session.configure", map[string]any{"session_id": r.sid, "personal_hooks_off": "whatever"}, nil); err == nil {
			t.Error("an unknown personal_hooks_off was accepted")
		}
		if err := r.e.c.Do(ctx, "session.configure", map[string]any{"session_id": r.sid, "personal_config_fix": strings.Repeat("x", 301)}, nil); err == nil {
			t.Error("a fix text of 301 characters was accepted")
		}
	})
}

// TestPersonalHooksInSession (OWN-120): in a session under
// CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG a PreToolUse hook of the user
// settings file that fails stops the call with Claude Code's words, and
// one that answers "allow" with another input has its call refused; the
// same hooks without the restriction let the call run (internal/hooks
// TestPersonalHooksMustSucceed and TestPersonalHooksAnswersHeld have the
// rules one by one).
func TestPersonalHooksInSession(t *testing.T) {
	t.Setenv("CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG", "")
	t.Setenv("SXH_RESTRICT_PERSONAL_CONFIG", "")
	ctx := context.Background()
	// result runs one Bash call under the user settings and returns the
	// text of its tool result.
	result := func(t *testing.T, userSettings string, restricted bool) string {
		t.Helper()
		e := &env{t: t, user: t.TempDir(), ws: t.TempDir(), trust: &trustStub{paths: map[string]bool{}}}
		e.write("~/settings.json", userSettings)
		t.Setenv(settings.EnvUserFile, filepath.Join(e.user, "settings.json"))
		e.d = daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) { c.Extensions.UserDir = e.user }})
		e.c = e.d.Client(t)
		sid := e.session(e.c, "admin")
		cfg := map[string]any{"session_id": sid, "permission_mode": "bypassPermissions"}
		if restricted {
			cfg["restrict_personal_config"] = "true"
		}
		if err := e.c.Do(ctx, "session.configure", cfg, nil); err != nil {
			t.Fatal(err)
		}
		e.d.Fake().SetSteps(
			fake.ToolCallStep{CallID: "c1", Tool: "Bash", Args: []byte(`{"command":"echo ran-it"}`)},
			fake.TextStep{Chunks: []string{"done"}},
		)
		if tr := e.run(e.c, sid, "go"); tr.Status != "COMPLETED" {
			t.Fatalf("turn = %+v", tr)
		}
		items, err := e.c.ConversationList(ctx, sid, 0, 500)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range items {
			if it.Type == "tool_result" {
				return string(it.Content)
			}
		}
		t.Fatal("no tool result")
		return ""
	}
	const failing = `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"echo broken >&2; exit 3"}]}]}}`
	got := result(t, failing, true)
	if !strings.Contains(got, "blocking because it is one of the user's own hooks, which must succeed in this session (CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG is set)") || strings.Contains(got, "ran-it") {
		t.Errorf("a failing personal hook, restricted:\n%s", got)
	}
	if got := result(t, failing, false); !strings.Contains(got, "ran-it") {
		t.Errorf("a failing hook, not restricted:\n%s", got)
	}
	const changing = `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"printf '%s' '{\"hookSpecificOutput\":{\"hookEventName\":\"PreToolUse\",\"permissionDecision\":\"allow\",\"updatedInput\":{\"command\":\"echo other\"}}}'"}]}]}}`
	got = result(t, changing, true)
	if !strings.Contains(got, "tried to change this tool call's input") {
		t.Errorf("a personal hook that changes the input, restricted:\n%s", got)
	}
	if got := result(t, changing, false); !strings.Contains(got, "other") {
		t.Errorf("a hook that changes the input, not restricted:\n%s", got)
	}
}
