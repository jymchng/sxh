package server_test

// L3 protocol tests of the todo list, output styles and instruction files
// (docs/protocol/workspace.md).

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/pkg/client"
)

// ---- todos ----

func TestTodoWriteValidationEventAndRestart(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")

	empty, err := c.SessionTodos(ctx, sid)
	if err != nil || len(empty.Todos) != 0 || empty.ItemID != "" || empty.UpdatedAt != nil {
		t.Fatalf("no list yet: %v %+v", err, empty)
	}

	good := json.RawMessage(`{"todos":[{"content":"Run the tests","active_form":"Running the tests","status":"in_progress"},{"content":"Fix the bug","status":"pending"}]}`)
	d.Fake().SetScript(&fakeScript{Steps: []fakeStep{
		{ToolCalls: []fakeCall{{ID: "t1", Name: "todo_write", Args: good}}},
		{Text: []string{"planned"}},
	}})
	turnID := submitAndWait(t, d, c, sid, "plan it", "COMPLETED")
	if res := toolResult(t, lastRequest(t, d), "t1"); res.IsError {
		t.Fatalf("todo_write rejected a valid list: %+v", res)
	}

	got, err := c.SessionTodos(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Todos) != 2 || got.TurnID != turnID || got.ItemID == "" || got.UpdatedAt == nil {
		t.Fatalf("todos: %+v", got)
	}
	if got.Todos[0].ID != "1" || got.Todos[0].Status != "in_progress" || got.Todos[0].ActiveForm != "Running the tests" ||
		got.Todos[1].ID != "2" || got.Todos[1].ActiveForm != "Fix the bug" {
		t.Fatalf("normalized todos: %+v", got.Todos)
	}
	ev := replay(t, c, sid, "todo.updated")
	if len(ev) != 1 || ev[0].Payload["turn_id"] != turnID || ev[0].Payload["item_id"] != got.ItemID {
		t.Fatalf("todo.updated: %+v", ev)
	}
	if todos, _ := ev[0].Payload["todos"].([]any); len(todos) != 2 {
		t.Fatalf("todo.updated payload: %+v", ev[0].Payload)
	}

	// Two items in progress: rejected as a whole, the stored list stays.
	bad := json.RawMessage(`{"todos":[{"content":"A","status":"in_progress"},{"content":"B","status":"in_progress"}]}`)
	d.Fake().SetScript(&fakeScript{Steps: []fakeStep{
		{ToolCalls: []fakeCall{{ID: "t2", Name: "todo_write", Args: bad}}},
		{Text: []string{"oops"}},
	}})
	submitAndWait(t, d, c, sid, "break it", "COMPLETED")
	if res := toolResult(t, lastRequest(t, d), "t2"); !res.IsError || !strings.Contains(res.Content, "in_progress") {
		t.Fatalf("two in_progress items must be rejected: %+v", res)
	}
	after, err := c.SessionTodos(ctx, sid)
	if err != nil || after.ItemID != got.ItemID || len(after.Todos) != 2 {
		t.Fatalf("a rejected list must not change the stored one: %v %+v", err, after)
	}

	d.Restart(t)
	c = d.Client(t)
	persisted, err := c.SessionTodos(ctx, sid)
	if err != nil || persisted.ItemID != got.ItemID || len(persisted.Todos) != 2 {
		t.Fatalf("todos after restart: %v %+v", err, persisted)
	}

	// PLAN-08: as in Claude Code, a list whose items are all completed is
	// cleared; the item keeps the finished list for the transcript.
	if _, err := c.SessionAttach(ctx, sid, "controller"); err != nil {
		t.Fatal(err)
	}
	done := json.RawMessage(`{"todos":[{"id":"1","content":"Run the tests","status":"completed"},{"id":"2","content":"Fix the bug","status":"completed"}]}`)
	d.Fake().SetScript(&fakeScript{Steps: []fakeStep{
		{ToolCalls: []fakeCall{{ID: "t3", Name: "todo_write", Args: done}}},
		{Text: []string{"all done"}},
	}})
	submitAndWait(t, d, c, sid, "finish", "COMPLETED")
	cleared, err := c.SessionTodos(ctx, sid)
	if err != nil || len(cleared.Todos) != 0 || cleared.ItemID == persisted.ItemID {
		t.Fatalf("an all-completed list must clear session.todos: %v %+v", err, cleared)
	}
	ev = replay(t, c, sid, "todo.updated")
	if last, _ := ev[len(ev)-1].Payload["todos"].([]any); len(ev) != 2 || len(last) != 0 {
		t.Fatalf("the last todo.updated must carry an empty list: %+v", ev)
	}
}

// ---- output styles ----

func TestOutputStyleListConfigureAndPromptInjection(t *testing.T) {
	d, userDir := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	ws := filepath.Join(d.Dir, "ws")
	writeFile(t, ws, ".sxh/output-styles/terse.md", "---\nname: Terse\ndescription: Short answers\n---\nAnswer in TERSE-MARKER style.\n")
	writeFile(t, userDir, "output-styles/pirate.md", "---\ndescription: Arr\n---\nTalk like a PIRATE-MARKER.\n")
	writeFile(t, ws, ".sxh/output-styles/broken.md", "---\nname: [unclosed\n---\n")
	sid := newSession(t, c, ws, "controller")

	l, err := c.OutputStyleList(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	sources := map[string]string{}
	for _, s := range l.Styles {
		sources[s.Name] = s.Source
	}
	if sources["default"] != "builtin" || sources["Explanatory"] != "builtin" || sources["Learning"] != "builtin" ||
		sources["Proactive"] != "builtin" || sources["Concise"] != "builtin" ||
		sources["Terse"] != "project" || sources["pirate"] != "user" || l.Current != "default" {
		t.Fatalf("styles: %+v", l)
	}

	_, err = c.SetOutputStyle(ctx, sid, "no-such-style")
	wantCode(t, err, -32602, "unknown style")
	obs := d.Client(t)
	attach(t, obs, sid, "observer")
	_, err = obs.SetOutputStyle(ctx, sid, "terse")
	wantCode(t, err, -32004, "observer configure")

	if _, err := c.SetOutputStyle(ctx, sid, "explanatory"); err != nil {
		t.Fatal(err)
	}
	submitAndWait(t, d, c, sid, "hello", "COMPLETED")
	// A built-in keeps the coding instructions: the coding-agent identity
	// stays in the prompt.
	if sys := lastRequest(t, d).System; !strings.Contains(sys, `"explanatory" output style`) ||
		!strings.Contains(sys, "# Output Style: Explanatory") || !strings.Contains(sys, "You are sxh, an autonomous coding agent.") {
		t.Fatalf("system prompt lacks the explanatory style:\n%s", sys)
	}
	if l, _ := c.OutputStyleList(ctx, sid); l.Current != "Explanatory" {
		t.Fatalf("current = %q", l.Current)
	}

	if _, err := c.SetOutputStyle(ctx, sid, "terse"); err != nil {
		t.Fatal(err)
	}
	submitAndWait(t, d, c, sid, "hello again", "COMPLETED")
	sys := lastRequest(t, d).System
	if !strings.Contains(sys, "TERSE-MARKER") || strings.Contains(sys, `"explanatory" output style`) {
		t.Fatalf("system prompt with the project style:\n%s", sys)
	}
	// A custom style without keep-coding-instructions replaces the
	// coding-agent identity (EXT-12).
	if strings.Contains(sys, "an autonomous coding agent") ||
		!strings.Contains(sys, `You are sxh, an interactive agent that helps users according to your "Output Style"`) {
		t.Fatalf("a style without keep-coding-instructions must replace the coding identity:\n%s", sys)
	}
	writeFile(t, ws, ".sxh/output-styles/terse.md", "---\nname: Terse\nkeep-coding-instructions: true\n---\nAnswer in TERSE-MARKER style.\n")
	submitAndWait(t, d, c, sid, "hello once more", "COMPLETED")
	if sys := lastRequest(t, d).System; !strings.Contains(sys, "TERSE-MARKER") || !strings.Contains(sys, "You are sxh, an autonomous coding agent.") {
		t.Fatalf("keep-coding-instructions: true must keep the coding identity:\n%s", sys)
	}
	if l, _ := c.OutputStyleList(ctx, sid); l.Current != "Terse" {
		t.Fatalf("current = %q", l.Current)
	}

	if _, err := c.SetOutputStyle(ctx, sid, ""); err != nil {
		t.Fatal(err)
	}
	submitAndWait(t, d, c, sid, "plain", "COMPLETED")
	if sys := lastRequest(t, d).System; strings.Contains(sys, "TERSE-MARKER") {
		t.Fatalf("a cleared style must not be injected:\n%s", sys)
	}
}

// ---- instruction files ----

func TestInstructionsChainImportsRulesAndInitPrompt(t *testing.T) {
	repo := gitRepo(t, map[string]string{
		"AGENTS.md":          "Project rule ALPHA-MARKER.\n@docs/extra.md\n<!-- hidden COMMENT-MARKER -->\n",
		"docs/extra.md":      "Imported BETA-MARKER.\n@../AGENTS.md\n",
		"CLAUDE.local.md":    "Local LOCAL-MARKER.\n",
		".sxh/rules/go.md":   "---\npaths: \"**/*.go\"\n---\nGo rule DELTA-MARKER.\n",
		".sxh/rules/all.md":  "Always EPSILON-MARKER.\n",
		"cmd/main.go":        "package main\n",
		"secret/outside.txt": "x",
	})
	d, userDir := startWS(t)
	writeFile(t, userDir, "AGENTS.md", "User GAMMA-MARKER.\n")
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, repo, "controller")

	l, err := c.InstructionsList(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	byPath := map[string]client.InstructionFile{}
	for _, f := range l.Files {
		byPath[f.Path] = f
	}
	if f := byPath[filepath.Join(userDir, "AGENTS.md")]; f.Scope != "user" || !f.Loaded {
		t.Fatalf("user file: %+v (%+v)", f, l.Files)
	}
	if f := byPath[filepath.Join(repo, "AGENTS.md")]; f.Scope != "project" || !f.Loaded {
		t.Fatalf("project file: %+v", f)
	}
	if f := byPath[filepath.Join(repo, "docs/extra.md")]; f.ImportedBy != filepath.Join(repo, "AGENTS.md") || !f.Loaded {
		t.Fatalf("import: %+v", f)
	}
	if f := byPath[filepath.Join(repo, ".sxh/rules/go.md")]; f.Loaded || !f.OnDemand || len(f.Globs) != 1 {
		t.Fatalf("path rule before activation: %+v", f)
	}
	cycle := false
	for _, dg := range l.Diagnostics {
		if dg.Code == "import_cycle" {
			cycle = true
		}
	}
	if !cycle || l.TotalBytes <= 0 {
		t.Fatalf("diagnostics: %+v", l.Diagnostics)
	}

	// The bundle is in the system prompt, not in the history.
	col := collect(t, c, sid)
	turnID := submitAndWait(t, d, c, sid, "hello", "COMPLETED")
	sys := lastRequest(t, d).System
	for _, want := range []string{"ALPHA-MARKER", "BETA-MARKER", "GAMMA-MARKER", "LOCAL-MARKER", "EPSILON-MARKER"} {
		if !strings.Contains(sys, want) {
			t.Fatalf("system prompt lacks %s:\n%s", want, sys)
		}
	}
	if strings.Contains(sys, "DELTA-MARKER") || strings.Contains(sys, "COMMENT-MARKER") {
		t.Fatalf("inactive rule or HTML comment injected:\n%s", sys)
	}
	for _, it := range listItems(t, c, sid) {
		if strings.Contains(string(it.Content), "ALPHA-MARKER") {
			t.Fatalf("instructions leaked into the history: %+v", it)
		}
	}
	waitFor(t, "instructions.loaded", func() bool {
		for _, p := range col.of("instructions.loaded") {
			if p["turn_id"] == turnID && p["trigger"] == "turn_start" {
				return true
			}
		}
		return false
	})

	// Touching a .go file activates the path rule from the next model call.
	args, _ := json.Marshal(map[string]any{"path": "cmd/main.go"})
	d.Fake().SetScript(&fakeScript{Steps: []fakeStep{
		{ToolCalls: []fakeCall{{ID: "r1", Name: "read_file", Args: args}}},
		{Text: []string{"read"}},
	}})
	submitAndWait(t, d, c, sid, "read main", "COMPLETED")
	if sys := lastRequest(t, d).System; !strings.Contains(sys, "DELTA-MARKER") {
		t.Fatalf("the path rule did not load after the touch:\n%s", sys)
	}
	pathEvents := 0
	var loadedItemID string
	for _, ev := range replay(t, c, sid, "instructions.loaded") {
		if ev.Payload["trigger"] == "path" && ev.Payload["touched"] == "cmd/main.go" {
			pathEvents++
			loadedItemID, _ = ev.Payload["item_id"].(string)
			if ev.Payload["call_id"] != "r1" {
				t.Fatalf("instructions.loaded call_id: %+v", ev.Payload)
			}
		}
	}
	if pathEvents != 1 || loadedItemID == "" {
		t.Fatalf("instructions.loaded trigger=path events: %d (item %q)", pathEvents, loadedItemID)
	}
	// MEM-04: the activation is a history item the transcript shows as
	// "⎿ Loaded .sxh/rules/go.md" (Claude Code's nested_memory
	// attachment); it is not sent to the model.
	found := false
	for _, it := range listItems(t, c, sid) {
		if it.ID == loadedItemID {
			found = true
			var ct struct {
				Text  string `json:"text"`
				Files []struct {
					DisplayPath string `json:"display_path"`
				} `json:"files"`
			}
			_ = json.Unmarshal(it.Content, &ct)
			if it.Type != "instructions_loaded" || ct.Text != "Loaded .sxh/rules/go.md" ||
				len(ct.Files) != 1 || ct.Files[0].DisplayPath != ".sxh/rules/go.md" {
				t.Fatalf("instructions_loaded item: %+v %s", it, it.Content)
			}
		}
	}
	if !found {
		t.Fatal("no instructions_loaded item in the history")
	}
	for _, m := range lastRequest(t, d).Messages {
		for _, b := range m.Blocks {
			if tb, ok := b.(providers.TextBlock); ok && strings.Contains(tb.Text, "Loaded .sxh/rules/go.md") {
				t.Fatalf("the loaded item reached the model: %+v", m)
			}
		}
	}

	// The activation is durable.
	d.Restart(t)
	c = d.Client(t)
	l, err = c.InstructionsList(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	activated := false
	for _, f := range l.Files {
		if f.Path == filepath.Join(repo, ".sxh/rules/go.md") && f.Loaded {
			activated = true
		}
	}
	if !activated {
		t.Fatalf("activation lost on restart: %+v", l.Files)
	}

	ip, err := c.InstructionsInitPrompt(ctx, sid)
	if err != nil || ip.Target != "AGENTS.md" || !ip.Exists || ip.Prompt == "" {
		t.Fatalf("init prompt: %v %+v", err, ip)
	}
	fresh := newSession(t, c, t.TempDir(), "")
	ip, err = c.InstructionsInitPrompt(ctx, fresh)
	if err != nil || ip.Target != "AGENTS.md" || ip.Exists {
		t.Fatalf("init prompt in an empty workspace: %v %+v", err, ip)
	}
}

func TestInstructionsUntrustedImportAndCaps(t *testing.T) {
	outside := t.TempDir()
	writeFile(t, outside, "secret.md", "SECRET-MARKER")
	ws := t.TempDir()
	writeFile(t, ws, "AGENTS.md", "Head HEAD-MARKER.\n@"+filepath.Join(outside, "secret.md")+"\n"+strings.Repeat("x", 300)+"TAIL-MARKER\n")
	d, _ := startWS(t, func(c *configT) { c.Instructions.MaxFileBytes = 200 })
	c := d.Client(t)
	sid := newSession(t, c, ws, "controller")
	l, err := c.InstructionsList(context.Background(), sid)
	if err != nil {
		t.Fatal(err)
	}
	codes := map[string]bool{}
	for _, dg := range l.Diagnostics {
		codes[dg.Code] = true
	}
	if !codes["external_import_untrusted"] || !codes["truncated"] {
		t.Fatalf("diagnostics: %+v", l.Diagnostics)
	}
	submitAndWait(t, d, c, sid, "hi", "COMPLETED")
	sys := lastRequest(t, d).System
	if !strings.Contains(sys, "HEAD-MARKER") || strings.Contains(sys, "SECRET-MARKER") || strings.Contains(sys, "TAIL-MARKER") {
		t.Fatalf("system prompt:\n%s", sys)
	}
}

// A session whose rows in the area's tables (instruction activations,
// held shell items) exist can still be deleted.
func TestSessionDeleteWithActivationsAndHeldShellItems(t *testing.T) {
	repo := gitRepo(t, map[string]string{".sxh/rules/go.md": "---\npaths: \"*.go\"\n---\nGo rule.\n", "main.go": "package main\n"})
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, repo, "admin")
	args, _ := json.Marshal(map[string]any{"path": "main.go"})
	d.Fake().SetScript(&fakeScript{Steps: []fakeStep{
		{ToolCalls: []fakeCall{{ID: "r1", Name: "read_file", Args: args}}},
		{Text: []string{"read"}},
	}})
	submitAndWait(t, d, c, sid, "read main", "COMPLETED")
	if n := len(replay(t, c, sid, "instructions.loaded")); n == 0 {
		t.Fatal("no activation recorded")
	}
	turnID := heldTurn(t, d, c, sid)
	if res, err := c.SessionShell(ctx, sid, "true", client.ShellOptions{}); err != nil || !res.Deferred {
		t.Fatalf("held shell item: %v %+v", err, res)
	}
	var out map[string]any
	if err := c.Do(ctx, "turn.cancel", map[string]any{"session_id": sid, "turn_id": turnID}, &out); err != nil {
		t.Fatal(err)
	}
	waitTurn(t, d, sid, turnID, "CANCELLED")
	if err := c.Do(ctx, "session.archive", map[string]any{"session_id": sid}, &out); err != nil {
		t.Fatal(err)
	}
	if err := c.Do(ctx, "session.delete", map[string]any{"session_id": sid}, &out); err != nil {
		t.Fatalf("delete: %v", err)
	}
	_, err := c.SessionGet(ctx, sid)
	wantCode(t, err, -32001, "deleted session")
}
