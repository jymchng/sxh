package application_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// OWN-031 and OWN-030: every model call carries the members of
// metadata.user_id, and an auto mode call the classifier context of the
// safeguards field, in Claude Code 2.1.346's shape.
func TestRequestMetadataAndClassifierContext(t *testing.T) {
	t.Setenv("USER", "pa rity!")
	t.Setenv("GITHUB_ACTOR", "")
	os.Unsetenv("GITHUB_ACTOR")
	app := newServicesWith(t, nil)
	f := fakeOf(t, app)
	f.SetSteps(fake.TextStep{Chunks: []string{"a"}}, fake.TextStep{Chunks: []string{"b"}})
	ctx := context.Background()
	ws := filepath.Join(t.TempDir(), "ws")
	sess, err := app.SessionCreateWith(ctx, application.CreateOptions{Name: "auto", WorkspacePath: ws,
		Config: map[string]string{"permission_mode": "auto"}})
	if err != nil {
		t.Fatal(err)
	}
	tr, err := app.TurnSubmit(ctx, sess.ID, "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	waitTurn(t, app, sess.ID, tr.ID)
	reqs := f.Requests()
	if len(reqs) == 0 {
		t.Fatal("no request")
	}
	req := reqs[len(reqs)-1]
	md := req.Metadata
	if md == nil || md.SessionID != sess.ID || md.Entrypoint != "cli" || !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(md.DeviceID) {
		t.Fatalf("metadata = %+v", md)
	}
	if again := app.RequestMetadata(sess); again == nil || again.DeviceID != md.DeviceID {
		t.Fatalf("the device id changed: %+v", again)
	}
	if !req.AutoMode || req.Safeguards == nil {
		t.Fatalf("auto mode %v, safeguards %s", req.AutoMode, req.Safeguards)
	}
	var c map[string]any
	if err := json.Unmarshal(req.Safeguards, &c); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"v", "permission_mode", "platform", "live_cwd", "rule_roots", "trusted_directories", "rules", "auto_mode",
		"artifact_consent_holdback", "case_insensitive_paths", "restricted", "is_remote_mode", "classify_all_shell", "user_identity",
		"git_state", "classifier_facts", "refused_calls", "text_provenance"} {
		if _, ok := c[k]; !ok {
			t.Errorf("classifier context has no %q", k)
		}
	}
	if c["permission_mode"] != "auto" || c["live_cwd"] != ws || c["user_identity"] != "parity" || c["v"] != float64(1) {
		t.Errorf("context = %s", req.Safeguards)
	}
	git, _ := c["git_state"].(map[string]any)
	if git["error"] != "not_a_repo" || git["cwd"] != ws || git["status"] != nil {
		t.Errorf("git_state = %v", git)
	}
	td, _ := c["trusted_directories"].(map[string]any)
	if p, _ := td["primary"].(map[string]any); p["path"] != ws {
		t.Errorf("trusted_directories = %v", td)
	}
	if roots, _ := c["rule_roots"].(map[string]any); len(roots) != 11 || roots["projectSettings"] != ws {
		t.Errorf("rule_roots = %v", c["rule_roots"])
	}

	// Outside auto mode: metadata only.
	plain, err := app.SessionCreateWith(ctx, application.CreateOptions{Name: "plain", WorkspacePath: ws, Config: map[string]string{"entrypoint": "sdk-cli"}})
	if err != nil {
		t.Fatal(err)
	}
	tr, err = app.TurnSubmit(ctx, plain.ID, "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	waitTurn(t, app, plain.ID, tr.ID)
	reqs = f.Requests()
	req = reqs[len(reqs)-1]
	if req.Safeguards != nil || req.Metadata == nil || req.Metadata.Entrypoint != "sdk-cli" || req.Metadata.SessionID != plain.ID || req.Metadata.DeviceID != md.DeviceID {
		t.Fatalf("default mode: safeguards %s, metadata %+v", req.Safeguards, req.Metadata)
	}
}

// Claude Code 2.1.351 (parity harness 2026-12-17, bash/auto and the tui
// runs): text_provenance comes before refused_calls; interactively it is
// {typed: [id], instructions: [], authors: [{id, typed}]}, under -p
// {unknown: headless, instructions: [], authors: []}; the daemon's
// default "ask" rule for Bash is not listed under rules.ask.
func TestClassifierContextProvenance351(t *testing.T) {
	app := newServicesWith(t, nil)
	f := fakeOf(t, app)
	f.SetSteps(fake.TextStep{Chunks: []string{"a"}}, fake.TextStep{Chunks: []string{"b"}})
	ctx := context.Background()
	ws := filepath.Join(t.TempDir(), "ws")
	for _, tc := range []struct {
		entry, want string
	}{
		{"cli", `"text_provenance":{"typed":["<id>"],"instructions":[],"authors":[{"id":"<id>","author":"typed"}]},"refused_calls":[]`},
		{"sdk-cli", `"text_provenance":{"unknown":"headless","instructions":[],"authors":[]},"refused_calls":[]`},
	} {
		sess, err := app.SessionCreateWith(ctx, application.CreateOptions{Name: tc.entry, WorkspacePath: ws,
			Config: map[string]string{"permission_mode": "auto", "entrypoint": tc.entry}})
		if err != nil {
			t.Fatal(err)
		}
		tr, err := app.TurnSubmit(ctx, sess.ID, "hi", "")
		if err != nil {
			t.Fatal(err)
		}
		waitTurn(t, app, sess.ID, tr.ID)
		reqs := f.Requests()
		got := regexp.MustCompile(`[0-9a-f]{32}`).ReplaceAllString(string(reqs[len(reqs)-1].Safeguards), "<id>")
		if !regexp.MustCompile(regexp.QuoteMeta(tc.want) + `}$`).MatchString(got) {
			t.Errorf("%s: classifier context ends\n%s\nwant ...%s}", tc.entry, got[max(0, len(got)-200):], tc.want)
		}
		if !regexp.MustCompile(`"ask":\[\]`).MatchString(got) {
			t.Errorf("%s: rules.ask is not empty: %s", tc.entry, got)
		}
	}
}

// Claude Code 2.1.351 runs subagents and teammates in the main
// conversation's process (parity harness agent.stream-json and
// teams.tui): their metadata.user_id carries the main session's id, a
// teammate's also parent_session_id, the lead's.
func TestRequestMetadataOfSubagents351(t *testing.T) {
	app := newServicesWith(t, nil)
	ctx := context.Background()
	ws := filepath.Join(t.TempDir(), "ws")
	lead, err := app.SessionCreateWith(ctx, application.CreateOptions{Name: "lead", WorkspacePath: ws, Config: map[string]string{"entrypoint": "sdk-cli"}})
	if err != nil {
		t.Fatal(err)
	}
	child := func(name string, cfg map[string]string) *session.Session {
		s, err := app.SessionCreateWith(ctx, application.CreateOptions{Name: name, WorkspacePath: ws, Config: cfg,
			Lineage: session.Lineage{Kind: session.KindSubagent, ParentSessionID: lead.ID, ParentTurnID: "trn_p", ParentCallID: "call_" + name}})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	sub := app.RequestMetadata(child("sub", nil))
	if sub.SessionID != lead.ID || sub.ParentSessionID != "" || sub.Entrypoint != "sdk-cli" {
		t.Errorf("subagent metadata = %+v", sub)
	}
	mate := app.RequestMetadata(child("mate", map[string]string{application.ConfigTeammate: "team/mate"}))
	if mate.SessionID != lead.ID || mate.ParentSessionID != lead.ID {
		t.Errorf("teammate metadata = %+v", mate)
	}
}

// Claude Code 2.1.351 (parity harness bgbashtui and a probe with
// --allowedTools Bash(sleep:*) --allowedTools Read, 2026-12-17): the
// classifier context lists the command-line rules with source cliArg,
// each written rule once, and leaves out the allow rules auto mode
// ignores (a bare Bash rule).
func TestClassifierContextCLIRules351(t *testing.T) {
	app := newServicesWith(t, nil)
	f := fakeOf(t, app)
	f.SetSteps(fake.TextStep{Chunks: []string{"a"}})
	ctx := context.Background()
	ws := filepath.Join(t.TempDir(), "ws")
	sess, err := app.SessionCreateWith(ctx, application.CreateOptions{Name: "auto", WorkspacePath: ws,
		Config: map[string]string{"permission_mode": "auto", application.ConfigCLIPermissionRules: `{"allow":["Bash","Bash(sleep:*)","Read"]}`}})
	if err != nil {
		t.Fatal(err)
	}
	tr, err := app.TurnSubmit(ctx, sess.ID, "hi", "")
	if err != nil {
		t.Fatal(err)
	}
	waitTurn(t, app, sess.ID, tr.ID)
	reqs := f.Requests()
	if len(reqs) == 0 || reqs[len(reqs)-1].Safeguards == nil {
		t.Fatal("no safeguards")
	}
	var c struct {
		Rules struct {
			Allow json.RawMessage `json:"allow"`
		} `json:"rules"`
	}
	if err := json.Unmarshal(reqs[len(reqs)-1].Safeguards, &c); err != nil {
		t.Fatal(err)
	}
	if want := `[{"rule":"Bash(sleep:*)","source":"cliArg"},{"rule":"Read","source":"cliArg"}]`; string(c.Rules.Allow) != want {
		t.Fatalf("rules.allow = %s, want %s", c.Rules.Allow, want)
	}
}

// Claude Code 2.1.354 (live, yinstr.tui): the second prompt after a turn
// that ended has an author of its own, and system_reminders says that it
// answers the model; a prompt after a stopped turn has no such note.
func TestClassifierContextHumanReply(t *testing.T) {
	app := newServicesWith(t, nil)
	f := fakeOf(t, app)
	f.SetSteps(fake.TextStep{Chunks: []string{"a"}}, fake.TextStep{Chunks: []string{"b"}}, fake.TextStep{Chunks: []string{"c"}})
	ctx := context.Background()
	sess, err := app.SessionCreateWith(ctx, application.CreateOptions{Name: "s", WorkspacePath: filepath.Join(t.TempDir(), "ws"),
		Config: map[string]string{"permission_mode": "auto", "entrypoint": "cli"}})
	if err != nil {
		t.Fatal(err)
	}
	// Claude Code 2.1.358 (live, 2026-12-30): the notes add up, one for
	// each answered prompt, the earlier ones as they were.
	first := ""
	for i, prompt := range []string{"first", "second", "third"} {
		tr, err := app.TurnSubmit(ctx, sess.ID, prompt, "")
		if err != nil {
			t.Fatal(err)
		}
		waitTurn(t, app, sess.ID, tr.ID)
		reqs := f.Requests()
		var c struct {
			Reminders []map[string]string      `json:"system_reminders"`
			Text      struct{ Typed []string } `json:"text_provenance"`
		}
		if err := json.Unmarshal(reqs[len(reqs)-1].Safeguards, &c); err != nil {
			t.Fatal(err)
		}
		if len(c.Text.Typed) != i+1 || len(c.Reminders) != i || i == 1 && (c.Reminders[0]["provenance"] != "human_reply" || c.Text.Typed[0] == c.Text.Typed[1]) {
			t.Fatalf("prompt %d: %+v", i+1, c)
		}
		switch i {
		case 1:
			first = c.Reminders[0]["id"]
		case 2:
			if c.Reminders[0]["id"] != first || c.Reminders[1]["id"] == first || c.Reminders[1]["provenance"] != "human_reply" {
				t.Errorf("prompt 3: %+v", c.Reminders)
			}
		}
	}
}
