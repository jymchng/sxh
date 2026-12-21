package application

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/settings"
)

// D353-97: the deny rules the reminder quotes, as measured on Claude
// Code 2.1.353 (2026-12-21): sources in the order user, project, local,
// flag; each rule once; `Bash(*)` as `Bash`, `Task(Plan)` as
// `Agent(Plan)`; no rule on the whole of WebSearch or WebFetch; no rule
// on a whole tool from the flag settings.
func TestAutoModeDenyShown(t *testing.T) {
	deny := func(scope settings.Scope, texts ...string) []permissions.PolicyRule {
		var out []permissions.PolicyRule
		for _, x := range texts {
			out = append(out, permissions.PolicyRule{Effect: permissions.Deny, Text: x, Scope: string(scope)})
		}
		return out
	}
	join := func(lists ...[]permissions.PolicyRule) []permissions.PolicyRule {
		var out []permissions.PolicyRule
		for _, l := range lists {
			out = append(out, l...)
		}
		return out
	}
	for _, tc := range []struct {
		name  string
		rules []permissions.PolicyRule
		want  []string
	}{
		{"sources in order, duplicates once",
			join(deny(settings.ScopeFlag, "Bash(flag:*)", "WebFetch", "Bash"), deny(settings.ScopeLocal, "Bash(local:*)"),
				deny(settings.ScopeProject, "Bash(project:*)", "WebSearch(*)", "Bash(user:*)"),
				deny(settings.ScopeUser, "Bash(user:*)", "WebFetch(domain:a.com)", "mcp__x", "Agent(Explore)")),
			[]string{"Bash(user:*)", "WebFetch(domain:a.com)", "mcp__x", "Agent(Explore)", "Bash(project:*)", "Bash(local:*)", "Bash(flag:*)"}},
		{"whole tools of the user settings",
			deny(settings.ScopeUser, "Read", "Edit", "mcp__x__y", "Agent", "Bash(*)", "NotATool", "Bash(a:*)", "Write(*)", "mcp__x__*", "Glob", "WebFetch(*)", "Task(Plan)", "NotebookEdit", "Skill", "Skill(foo)", "TodoWrite"),
			[]string{"Read", "Edit", "mcp__x__y", "Agent", "Bash", "NotATool", "Bash(a:*)", "Write", "mcp__x__*", "Glob", "Agent(Plan)", "NotebookEdit", "Skill", "Skill(foo)", "TodoWrite"}},
		{"web tools and repeats",
			deny(settings.ScopeUser, "WebFetch", "Bash", "WebSearch", "Bash(b:*)", "Bash(b:*)", "Bash(*)"),
			[]string{"Bash", "Bash(b:*)"}},
		{"whole tools of the flag settings are not listed",
			join(deny(settings.ScopeUser, "Bash(a:*)", "Bash", "Read(x)", "Read"), deny(settings.ScopeFlag, "Edit", "Glob(*)")),
			[]string{"Bash(a:*)", "Bash", "Read(x)", "Read"}},
		{"allow and ask rules are not deny rules",
			[]permissions.PolicyRule{{Effect: permissions.Allow, Text: "Bash(ls:*)", Scope: "user"}, {Effect: permissions.Ask, Text: "Bash(rm:*)", Scope: "user"}},
			nil},
	} {
		if got := autoModeDenyShown(tc.rules); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s:\n got %q\nwant %q", tc.name, got, tc.want)
		}
	}
	if got := withoutDefaults([]string{"$defaults", "Never push to main", " "}); !reflect.DeepEqual(got, []string{"Never push to main"}) {
		t.Errorf("withoutDefaults: %q", got)
	}
}

// userTexts are the text blocks of a request's user messages, one list
// per message.
func userTexts(req providers.Request) [][]string {
	var out [][]string
	for _, m := range req.Messages {
		if m.Role != providers.RoleUser {
			continue
		}
		var texts []string
		for _, b := range m.Blocks {
			if tb, ok := b.(providers.TextBlock); ok {
				texts = append(texts, tb.Text)
			}
		}
		out = append(out, texts)
	}
	return out
}

// D353-97: in auto mode the model is shown the block rules of the
// settings in a reminder that opens the prompt's user message: with the
// first prompt, again when the lists change and after a compaction, not
// otherwise, not in another mode and not without rules
// (docs/cc-parity/captures/cc-2.1.353/auto-mode-rules/).
func TestAutoModeRulesReminderInRequests(t *testing.T) {
	t.Setenv(settings.EnvUserFile, filepath.Join(t.TempDir(), "user-settings.json"))
	s := newPermissionSettingsServices(t)
	ctx := context.Background()
	p, err := s.Providers().Get("fake")
	if err != nil {
		t.Fatal(err)
	}
	f := p.(*fake.Fake)
	sess, err := s.SessionCreateWith(ctx, CreateOptions{Name: "auto", WorkspacePath: t.TempDir(), Config: map[string]string{"permission_mode": "auto"}})
	if err != nil {
		t.Fatal(err)
	}
	set := func(key string, op settings.Op, v any) {
		t.Helper()
		raw, _ := json.Marshal(v)
		if _, _, err := s.SettingsUpdate(ctx, SettingsUpdateRequest{SessionID: sess.ID, Scope: string(settings.ScopeUser), Key: key, Op: string(op), Value: raw, By: "test"}); err != nil {
			t.Fatalf("settings %s: %v", key, err)
		}
	}
	// prompt runs a turn and returns the text blocks of the user
	// messages of its request.
	prompt := func(text string) [][]string {
		t.Helper()
		f.SetSteps(fake.TextStep{Chunks: []string{"OK."}})
		before := len(f.Requests())
		tr, err := s.TurnSubmit(ctx, sess.ID, text, "")
		if err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(15 * time.Second)
		for {
			got, err := s.TurnGet(ctx, sess.ID, tr.ID)
			if err == nil && got.Status.Terminal() {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("turn %q did not end", text)
			}
			time.Sleep(10 * time.Millisecond)
		}
		reqs := f.Requests()
		if len(reqs) <= before {
			t.Fatalf("no request for %q", text)
		}
		return userTexts(reqs[len(reqs)-1])
	}
	last := func(msgs [][]string) []string { return msgs[len(msgs)-1] }
	hasRules := func(texts []string) bool {
		for _, x := range texts {
			if strings.Contains(x, ccprompt.AutoModeRulesHeading) {
				return true
			}
		}
		return false
	}

	// No rule: no reminder.
	if got := prompt("zero"); hasRules(last(got)) {
		t.Fatalf("a reminder with no rule: %q", got)
	}
	set(settings.KeyDeny, settings.OpAdd, []string{"Bash(curl:*)", "WebSearch"})
	set(settings.KeyAutoSoftDeny, settings.OpSet, []string{"$defaults", "Never push to main"})
	set(settings.KeyAutoHardDeny, settings.OpSet, []string{"Never delete prod"})
	block := func(deny ...string) string {
		return ccprompt.Reminder(ccprompt.AutoModeRules([]string{"Never delete prod"}, deny, []string{"Never push to main"}))
	}
	// The next prompt opens with the block; its text follows directly,
	// so the block ends in a newline.
	got := last(prompt("one"))
	if len(got) != 2 || got[0] != block("Bash(curl:*)")+"\n" || got[1] != "one" {
		t.Fatalf("the first prompt with rules:\n%q", got)
	}
	// Sent once.
	all := prompt("two")
	if hasRules(last(all)) {
		t.Fatalf("sent again with the second prompt: %q", last(all))
	}
	if prev := all[len(all)-2]; len(prev) != 2 || prev[0] != block("Bash(curl:*)")+"\n" {
		t.Fatalf("the earlier message lost its block: %q", prev)
	}
	// The lists change: the whole block again, with the next prompt.
	set(settings.KeyDeny, settings.OpAdd, []string{"Bash(nc:*)"})
	if got := last(prompt("three")); len(got) != 2 || got[0] != block("Bash(curl:*)", "Bash(nc:*)")+"\n" || got[1] != "three" {
		t.Fatalf("after a rule change:\n%q", got)
	}
	// Another mode: nothing, also when the lists change there.
	if _, err := s.SessionConfigure(ctx, sess.ID, map[string]string{"permission_mode": "default"}, "test"); err != nil {
		t.Fatal(err)
	}
	if got := last(prompt("four")); hasRules(got) {
		t.Fatalf("a reminder outside auto mode: %q", got)
	}
	// Back in auto mode with the same lists: not again.
	if _, err := s.SessionConfigure(ctx, sess.ID, map[string]string{"permission_mode": "auto"}, "test"); err != nil {
		t.Fatal(err)
	}
	if got := last(prompt("five")); hasRules(got) {
		t.Fatalf("sent again after coming back to auto mode: %q", got)
	}
	want := block("Bash(curl:*)", "Bash(nc:*)")
	if sent := s.autoModeRulesSent(ctx, sess.ID); sent != want {
		t.Fatalf("autoModeRulesSent:\n got %q\nwant %q", sent, want)
	}
	if s.autoModeRulesText(ctx, sess) != want {
		t.Fatalf("autoModeRulesText: %q", s.autoModeRulesText(ctx, sess))
	}
	// A compaction summarized the part that held the block: the first
	// prompt after it carries the block again.
	var through int64
	if err := s.db.SQL().QueryRowContext(ctx, `SELECT MAX(seq) FROM conversation_items WHERE session_id = ?`, sess.ID).Scan(&through); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"summary": "earlier work", "from_seq": 0, "through_seq": through})
	item, err := conversation.New(sess.ID, "", conversation.Compaction, raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.events.Commit(ctx, sess.ID, func(tx *sqlTx) error {
		return s.repos.Items.AppendTx(ctx, tx, item)
	}, evm(event.MessageCreated, map[string]any{"item_id": item.ID, "type": string(item.Type)})); err != nil {
		t.Fatal(err)
	}
	if sent := s.autoModeRulesSent(ctx, sess.ID); sent != "" {
		t.Fatalf("a summarized block still counts: %q", sent)
	}
	if got := last(prompt("six")); !hasRules(got) || got[len(got)-1] != "six" {
		t.Fatalf("after a compaction:\n%q", got)
	}
	// A new session: the block opens the first message, before the
	// user context; it ends in a newline only when the prompt's text
	// follows it directly.
	sess, err = s.SessionCreateWith(ctx, CreateOptions{Name: "auto 2", WorkspacePath: t.TempDir(), Config: map[string]string{"permission_mode": "auto"}})
	if err != nil {
		t.Fatal(err)
	}
	first := prompt("fresh")
	if len(first) != 1 {
		t.Fatalf("user messages of a new session's first request: %d", len(first))
	}
	got = first[0]
	if len(got) < 2 || strings.TrimSuffix(got[0], "\n") != want || got[len(got)-1] != "fresh" ||
		(len(got) > 2) == strings.HasSuffix(got[0], "\n") {
		t.Fatalf("the first message of a new session:\n%q", got)
	}
}
