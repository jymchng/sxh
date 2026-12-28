package server_test

// L3 protocol tests of the todo list, output styles and instruction files
// (docs/protocol/workspace.md).

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/sxh-io/sxh/internal/settings"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/pkg/client"
)

// ---- todos ----

// TodoWrite is Claude Code's tool in its CLAUDE_CODE_ENABLE_TASKS=false
// mode.
func TestTodoWriteValidationEventAndRestart(t *testing.T) {
	t.Setenv("CLAUDE_CODE_ENABLE_TASKS", "false")
	d, _ := startWS(t, func(c *config.Config) { c.Tools.OptIn = []string{"TodoWrite"} })
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")

	empty, err := c.SessionTodos(ctx, sid)
	if err != nil || len(empty.Todos) != 0 || empty.ItemID != "" || empty.UpdatedAt != nil {
		t.Fatalf("no list yet: %v %+v", err, empty)
	}

	good := json.RawMessage(`{"todos":[{"content":"Run the tests","activeForm":"Running the tests","status":"in_progress"},{"content":"Fix the bug","activeForm":"Fixing the bug","status":"pending"}]}`)
	d.Fake().SetScript(&fakeScript{Steps: []fakeStep{
		{ToolCalls: []fakeCall{{ID: "t1", Name: "TodoWrite", Args: good}}},
		{Text: []string{"planned"}},
	}})
	turnID := submitAndWait(t, d, c, sid, "plan it", "COMPLETED")
	if res := toolResult(t, lastRequest(t, d), "t1"); res.IsError {
		t.Fatalf("TodoWrite rejected a valid list: %+v", res)
	}

	got, err := c.SessionTodos(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Todos) != 2 || got.TurnID != turnID || got.ItemID == "" || got.UpdatedAt == nil {
		t.Fatalf("todos: %+v", got)
	}
	if got.Todos[0].ID != "1" || got.Todos[0].Status != "in_progress" || got.Todos[0].ActiveForm != "Running the tests" ||
		got.Todos[1].ID != "2" || got.Todos[1].ActiveForm != "Fixing the bug" {
		t.Fatalf("normalized todos: %+v", got.Todos)
	}
	ev := replay(t, c, sid, "todo.updated")
	if len(ev) != 1 || ev[0].Payload["turn_id"] != turnID || ev[0].Payload["item_id"] != got.ItemID {
		t.Fatalf("todo.updated: %+v", ev)
	}
	if todos, _ := ev[0].Payload["todos"].([]any); len(todos) != 2 {
		t.Fatalf("todo.updated payload: %+v", ev[0].Payload)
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
	done := json.RawMessage(`{"todos":[{"content":"Run the tests","activeForm":"Running the tests","status":"completed"},{"content":"Fix the bug","activeForm":"Fixing the bug","status":"completed"}]}`)
	d.Fake().SetScript(&fakeScript{Steps: []fakeStep{
		{ToolCalls: []fakeCall{{ID: "t3", Name: "TodoWrite", Args: done}}},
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

// ---- task list ----

// TOOL-94..97: the task tools write the session's list, session.tasks
// returns it and tasks.updated reports every change; the reminder comes
// after 10 assistant messages without TaskCreate/TaskUpdate.
func TestTaskListEventsAndReminder(t *testing.T) {
	d, _ := startWS(t, func(c *config.Config) { c.Tools.OptIn = []string{"TaskCreate"} })
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	steps := []fakeStep{
		{ToolCalls: []fakeCall{{ID: "c1", Name: "TaskCreate", Args: json.RawMessage(`{"subject":"Run the tests","description":"Run them.","activeForm":"Running the tests"}`)}}},
		{ToolCalls: []fakeCall{{ID: "u1", Name: "TaskUpdate", Args: json.RawMessage(`{"taskId":"1","status":"in_progress"}`)}}},
	}
	// Ten assistant messages without a task tool, then the reminder.
	for i := 0; i < 10; i++ {
		steps = append(steps, fakeStep{ToolCalls: []fakeCall{{ID: fmt.Sprintf("g%d", i), Name: "TaskGet", Args: json.RawMessage(`{"taskId":"1"}`)}}})
	}
	steps = append(steps, fakeStep{Text: []string{"done"}})
	d.Fake().SetScript(&fakeScript{Steps: steps})
	submitAndWait(t, d, c, sid, "work", "COMPLETED")

	got, err := c.SessionTasks(ctx, sid)
	if err != nil || got.TaskListID != sid || len(got.Tasks) != 1 || got.Tasks[0].Status != "in_progress" || got.Tasks[0].ActiveForm != "Running the tests" {
		t.Fatalf("session.tasks: %v %+v", err, got)
	}
	ev := replay(t, c, sid, "tasks.updated")
	if len(ev) != 2 {
		t.Fatalf("tasks.updated: %+v", ev)
	}
	reqs := d.Fake().Requests()
	reminder := "The task tools haven't been used recently."
	for i, r := range reqs {
		has := strings.Contains(fmt.Sprint(r.Messages), reminder)
		// Request 12 follows the 2 task messages and 10 others.
		if want := i >= 12; has != want {
			t.Fatalf("request %d: reminder %v, want %v", i, has, want)
		}
	}
	if last := fmt.Sprint(reqs[len(reqs)-1].Messages); !strings.Contains(last, "Here are the existing tasks:\n\n#1. [in_progress] Run the tests") {
		t.Fatalf("reminder list missing: %s", last)
	}

	// TOOL-96: a list a client shows (session.tasks above) is emptied 5 s
	// after its tasks are all completed; ids keep growing.
	d.Fake().SetScript(&fakeScript{Steps: []fakeStep{
		{ToolCalls: []fakeCall{{ID: "u2", Name: "TaskUpdate", Args: json.RawMessage(`{"taskId":"1","status":"completed"}`)}}},
		{Text: []string{"finished"}},
	}})
	submitAndWait(t, d, c, sid, "finish", "COMPLETED")
	deadline := time.Now().Add(15 * time.Second)
	for {
		got, err = c.SessionTasks(ctx, sid)
		if err == nil && len(got.Tasks) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the finished list was not reset: %v %+v", err, got)
		}
		time.Sleep(200 * time.Millisecond)
	}
	d.Fake().SetScript(&fakeScript{Steps: []fakeStep{
		{ToolCalls: []fakeCall{{ID: "c2", Name: "TaskCreate", Args: json.RawMessage(`{"subject":"Next","description":"Next."}`)}}},
		{Text: []string{"ok"}},
	}})
	submitAndWait(t, d, c, sid, "more", "COMPLETED")
	if res := toolResult(t, lastRequest(t, d), "c2"); res.Content != "Task #2 created successfully: Next" {
		t.Fatalf("id after reset: %+v", res)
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
	// Claude Code's layout (captured 138): any style changes the opening
	// line of the system prompt; its instructions come in a system
	// message ("# Output Style: <name>"), then its reminder.
	req := lastRequest(t, d)
	if !strings.Contains(req.System, ccprompt.OpeningOutputStyle) || strings.Contains(req.System, "# Output Style") ||
		!strings.Contains(latestSystem(req), "# Output Style: Explanatory\n") ||
		!strings.Contains(latestSystem(req), "Explanatory output style is active. Remember to follow the specific guidelines for this style.") {
		t.Fatalf("explanatory style:\n%s\n---\n%s", req.System, latestSystem(req))
	}
	if l, _ := c.OutputStyleList(ctx, sid); l.Current != "Explanatory" {
		t.Fatalf("current = %q", l.Current)
	}

	if _, err := c.SetOutputStyle(ctx, sid, "terse"); err != nil {
		t.Fatal(err)
	}
	submitAndWait(t, d, c, sid, "hello again", "COMPLETED")
	req = lastRequest(t, d)
	if n := latestSystem(req); !strings.Contains(n, "# Output Style: Terse\nAnswer in TERSE-MARKER style.") || !strings.Contains(n, "Terse output style is active.") {
		t.Fatalf("project style notice:\n%s", n)
	}
	// Claude Code 2.1.346 keeps the output styles as first read for the
	// life of its process (outputStyleDirStyles): an edited style file is
	// not read again while the workspace has sessions (OWN-064).
	writeFile(t, ws, ".sxh/output-styles/terse.md", "---\nname: Terse\nkeep-coding-instructions: true\n---\nAnswer in TERSE2-MARKER style.\n")
	submitAndWait(t, d, c, sid, "hello once more", "COMPLETED")
	req = lastRequest(t, d)
	if n := strings.Join(systemTexts(req), "\n"); strings.Contains(n, "TERSE2-MARKER") || !strings.Contains(req.System, ccprompt.OpeningOutputStyle) {
		t.Fatalf("an edited style file was read again:\n%s", n)
	}
	if l, _ := c.OutputStyleList(ctx, sid); l.Current != "Terse" {
		t.Fatalf("current = %q", l.Current)
	}

	if _, err := c.SetOutputStyle(ctx, sid, ""); err != nil {
		t.Fatal(err)
	}
	submitAndWait(t, d, c, sid, "plain", "COMPLETED")
	req = lastRequest(t, d)
	// The system prompt is the one recorded on the session's first
	// request (the snapshot, on by default as in Claude Code): its
	// opening line stays, and the reset reaches the model as a notice.
	if n := latestSystem(req); !strings.Contains(req.System, ccprompt.OpeningOutputStyle) || !strings.Contains(n, ccprompt.OutputStyleReset) || strings.Contains(n, "output style is active") {
		t.Fatalf("a cleared style:\n%s", n)
	}
	// Without the snapshot the opening line follows the style.
	if err := c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "system_prompt_snapshot": "off"}, nil); err != nil {
		t.Fatal(err)
	}
	submitAndWait(t, d, c, sid, "plain again", "COMPLETED")
	if req = lastRequest(t, d); !strings.Contains(req.System, ccprompt.OpeningDefault) {
		t.Fatalf("snapshot off: the opening line did not follow the cleared style:\n%.200s", req.System)
	}
}

// systemTexts are the texts of a request's system messages.
func systemTexts(req providers.Request) []string {
	var out []string
	for _, m := range req.Messages {
		if m.Role == providers.RoleSystem {
			out = append(out, m.Text())
		}
	}
	return out
}

// latestSystem is the last system message of a request: the notices of
// its model call.
func latestSystem(req providers.Request) string {
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role == providers.RoleSystem {
			return req.Messages[i].Text()
		}
	}
	return ""
}

// ---- instruction files ----

func TestInstructionsChainImportsRulesAndInitPrompt(t *testing.T) {
	repo := gitRepo(t, map[string]string{
		"AGENTS.md":     "Project rule ALPHA-MARKER.\n@docs/extra.md\n<!-- hidden COMMENT-MARKER -->\n",
		"docs/extra.md": "Imported BETA-MARKER.\n@../AGENTS.md\n",
		// sxh's own local file: a CLAUDE.local.md would make this a
		// CLAUDE.md project, where AGENTS.md does not load
		// (cc-plugin-agents-md's default).
		".sxh/instructions.local.md": "Local LOCAL-MARKER.\n",
		".sxh/rules/go.md":           "---\npaths: \"**/*.go\"\n---\nGo rule DELTA-MARKER.\n",
		".sxh/rules/all.md":          "Always EPSILON-MARKER.\n",
		"cmd/main.go":                "package main\n",
		"secret/outside.txt":         "x",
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
	sys := requestText(lastRequest(t, d))
	for _, want := range []string{"ALPHA-MARKER", "BETA-MARKER", "GAMMA-MARKER", "LOCAL-MARKER", "EPSILON-MARKER"} {
		if !strings.Contains(sys, want) {
			t.Fatalf("system prompt lacks %s:\n%s", want, sys)
		}
	}
	if strings.Contains(sys, "DELTA-MARKER") || strings.Contains(sys, "COMMENT-MARKER") {
		t.Fatalf("inactive rule or HTML comment injected:\n%s", sys)
	}
	// The history holds them once, in the record of the files as first
	// sent (a context item with no text: the model reads the block, not
	// the item; D347-18).
	records := 0
	for _, it := range listItems(t, c, sid) {
		if !strings.Contains(string(it.Content), "ALPHA-MARKER") {
			continue
		}
		if it.Type != "context" || !strings.HasPrefix(string(it.Content), `{"text":"","source":"instructions",`) {
			t.Fatalf("instructions leaked into the history: %+v", it)
		}
		records++
	}
	if records != 1 {
		t.Fatalf("%d records of the instructions as sent, want 1", records)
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
		{ToolCalls: []fakeCall{{ID: "r1", Name: "Read", Args: args}}},
		{Text: []string{"read"}},
	}})
	submitAndWait(t, d, c, sid, "read main", "COMPLETED")
	// Claude Code's nested_memory: announced in the conversation, the
	// instructions block unchanged.
	if req := lastRequest(t, d); !strings.Contains(latestSystem(req), "Contents of "+filepath.Join(repo, ".sxh/rules/go.md")+":\n\n") ||
		!strings.Contains(latestSystem(req), "DELTA-MARKER") || strings.Contains(req.Messages[0].Text(), "DELTA-MARKER") {
		t.Fatalf("the path rule did not load after the touch:\n%s", requestText(req))
	}
	pathEvents := 0
	for _, ev := range replay(t, c, sid, "instructions.loaded") {
		if ev.Payload["trigger"] == "path" && ev.Payload["touched"] == "cmd/main.go" {
			pathEvents++
		}
	}
	if pathEvents != 1 {
		t.Fatalf("instructions.loaded trigger=path events: %d", pathEvents)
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
	sys := requestText(lastRequest(t, d))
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
		{ToolCalls: []fakeCall{{ID: "r1", Name: "Read", Args: args}}},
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

// TOOL-96: Claude Code 2.1.337 offers the task tools (deferred) to the
// models of its uKi list (Claude models before claude-opus-4-8) and not
// to later ones; CLAUDE_CODE_ENABLE_TASKS=false offers TodoWrite in their
// place. The session's model decides, as in Claude Code.
func TestTodoToolsGatedByModel(t *testing.T) {
	cases := []struct {
		model, env string
		want, not  []string
	}{
		{"claude-sonnet-4-5", "", []string{"TaskCreate", "TaskGet", "TaskList", "TaskUpdate"}, []string{"TodoWrite"}},
		{"claude-opus-4-7", "false", []string{"TodoWrite"}, []string{"TaskCreate", "TaskUpdate"}},
		{"claude-opus-4-8", "", nil, []string{"TaskCreate", "TaskUpdate", "TodoWrite"}},
		{"fake-1", "", nil, []string{"TaskCreate", "TaskUpdate", "TodoWrite"}},
	}
	for _, tc := range cases {
		t.Run(tc.model, func(t *testing.T) {
			if tc.env != "" {
				t.Setenv("CLAUDE_CODE_ENABLE_TASKS", tc.env)
			}
			d, _ := startWS(t)
			c := d.Client(t)
			sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
			m := tc.model
			if _, err := c.SessionConfigure(context.Background(), sid, client.ConfigureOptions{Model: &m}); err != nil {
				t.Fatal(err)
			}
			d.Fake().SetScript(&fakeScript{Steps: []fakeStep{{Text: []string{"ok"}}}})
			submitAndWait(t, d, c, sid, "hi", "COMPLETED")
			reqs := d.Fake().Requests()
			if len(reqs) == 0 {
				t.Fatal("no request")
			}
			r := reqs[0]
			if r.Model != tc.model {
				t.Fatalf("model %q, want %q", r.Model, tc.model)
			}
			offered := fmt.Sprint(r.Messages)
			for _, tl := range r.Tools {
				offered += " " + tl.Name
			}
			for _, n := range tc.want {
				if !regexp.MustCompile(`\b` + n + `\b`).MatchString(offered) {
					t.Errorf("%s not offered", n)
				}
			}
			for _, n := range tc.not {
				if regexp.MustCompile(`\b` + n + `\b`).MatchString(offered) {
					t.Errorf("%s offered", n)
				}
			}
		})
	}
}

// TestOutputStyleOfSettingsIsCurrent: the style a settings file names is
// the session's current one, and a project's style is found by its name
// as written only (Claude Code 2.1.358, live, capture
// cc-2.1.358/extensions-runtime, case os1).
func TestOutputStyleOfSettingsIsCurrent(t *testing.T) {
	for setting, want := range map[string]string{"pirate": "pirate", "PIRATE": "pirate", "Terse": "Terse", "terse": ""} {
		user := filepath.Join(t.TempDir(), "settings.json")
		writeJSONFile(t, user, `{"outputStyle":"`+setting+`"}`)
		t.Setenv(settings.EnvUserFile, user)
		d, userDir := startWS(t)
		c := d.Client(t)
		ws := filepath.Join(d.Dir, "ws")
		writeFile(t, ws, ".sxh/output-styles/terse.md", "---\nname: Terse\n---\nAnswer in TERSE-MARKER style.\n")
		writeFile(t, userDir, "output-styles/pirate.md", "Talk like a PIRATE-MARKER.\n")
		sid := newSession(t, c, ws, "controller")
		l, err := c.OutputStyleList(context.Background(), sid)
		if err != nil {
			t.Fatal(err)
		}
		if want == "" {
			if !l.CurrentMissing || l.Current != setting {
				t.Errorf("%s: current %q, missing %v", setting, l.Current, l.CurrentMissing)
			}
		} else if l.CurrentMissing || l.Current != want {
			t.Errorf("%s: current %q, missing %v", setting, l.Current, l.CurrentMissing)
		}
	}
}
