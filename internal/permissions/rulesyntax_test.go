package permissions

import (
	"errors"
	"strings"
	"testing"
)

var testRC = RuleContext{WorkspaceRoot: "/work/proj", Home: "/home/u"}

func mustParse(t *testing.T, text string, effect Effect) []PolicyRule {
	t.Helper()
	rules, err := ParseRule(text, effect, testRC)
	if err != nil {
		t.Fatalf("ParseRule(%q): %v", text, err)
	}
	return rules
}

func shellQuery(cmd string) Query {
	return Query{Tool: "execute_shell", Resource: cmd, Effects: []string{EffectClassShell}, WorkspaceRoot: "/work/proj", Home: "/home/u"}
}

func fileQuery(tool, path string) Query {
	effects := []string{EffectClassRead}
	if tool == "write_file" || tool == "edit_file" {
		effects = []string{EffectClassWrite}
	}
	return Query{Tool: tool, Resource: path, Effects: effects, WorkspaceRoot: "/work/proj", Home: "/home/u"}
}

func anyMatch(rules []PolicyRule, q Query) bool {
	for _, r := range rules {
		if ruleMatches(r, q) {
			return true
		}
	}
	return false
}

// PERM-11: Claude Code tool names are aliases of the sxh tools.
func TestParseRuleAliases(t *testing.T) {
	cases := []struct {
		text  string
		tools []string
	}{
		{"Bash", []string{"execute_shell"}},
		{"execute_shell", []string{"execute_shell"}},
		{"Read", []string{"read_file", "list_directory", "search_files", "search_text"}},
		{"Read(src/**)", []string{"read_file", "list_directory", "search_files", "search_text"}},
		{"Write(/out/*.txt)", []string{"write_file"}},
		{"Edit", FileEditTools()},
		{"Edit(docs/**)", FileEditTools()},
		{"NotebookEdit", FileEditTools()},
		{"Agent(Explore)", []string{"task"}},
		{"WebFetch(domain:example.com)", []string{"web_fetch"}},
		{"mcp__github", []string{"mcp__github__*"}},
		{"mcp__github__create_issue", []string{"mcp__github__create_issue"}},
		{"git_*", []string{"git_*"}},
		// tool-audit.md §4 (TOOL-40, TOOL-41).
		{"TaskStop", []string{"process_stop", "monitor_stop", "mcp_task_stop"}},
		{"TaskOutput", []string{"process_output"}},
		{"CronCreate", []string{"cron_create"}},
		{"ScheduleWakeup", []string{"schedule_wakeup"}},
		{"ListAgents", []string{"list_agents"}},
		{"EnterPlanMode", []string{"enter_plan_mode"}},
		{"EnterWorktree", []string{"enter_worktree"}},
		{"ExitWorktree", []string{"exit_worktree"}},
	}
	for _, c := range cases {
		rules := mustParse(t, c.text, Ask)
		var got []string
		for _, r := range rules {
			got = append(got, r.ToolPattern)
			if r.Source != SourceSettings || r.Text != c.text || r.Effect != Ask {
				t.Fatalf("%s: rule %+v lacks source/text/effect", c.text, r)
			}
		}
		if strings.Join(got, ",") != strings.Join(c.tools, ",") {
			t.Fatalf("%s: tools = %v, want %v", c.text, got, c.tools)
		}
	}
}

func TestParseRuleRejects(t *testing.T) {
	for _, text := range []string{"", "  ", "Bash(", "Bash()", "Bash(ls", "(ls)", "Ba sh", "Bash)", "WebFetch(domain:)", "Read(../x)", "Read(~/a/../../b)"} {
		if _, err := ParseRule(text, Deny, testRC); !errors.Is(err, ErrBadRule) {
			t.Fatalf("ParseRule(%q) = %v, want ErrBadRule", text, err)
		}
	}
	// An allow rule must name a tool.
	if _, err := ParseRule("*", Allow, testRC); !errors.Is(err, ErrBadRule) {
		t.Fatalf("allow * accepted: %v", err)
	}
	if _, err := ParseRule("*", Deny, testRC); err != nil {
		t.Fatalf("deny * rejected: %v", err)
	}
	if _, err := ParseRule("Bash", "maybe", testRC); err == nil {
		t.Fatal("unknown effect accepted")
	}
}

// PERM-11: shell prefix (":*") and wildcard forms; the space before "*"
// matters; compound commands need every part allowed; wrappers are
// stripped.
func TestShellRuleForms(t *testing.T) {
	prefix := mustParse(t, "Bash(npm run test:*)", Allow)
	if prefix[0].ResourcePattern != "npm run test *" {
		t.Fatalf("prefix pattern = %q", prefix[0].ResourcePattern)
	}
	for cmd, want := range map[string]bool{
		"npm run test":                   true,
		"npm run test -- --watch":        true,
		"npm run tests":                  false,
		"npm run build":                  false,
		"timeout 30 npm run test":        true,
		"npm run test && npm run test a": true,
		"npm run test && rm -rf /":       false,
		"npm run test > out.txt":         false,
		"echo $(npm run test)":           false,
	} {
		if got := anyMatch(prefix, shellQuery(cmd)); got != want {
			t.Errorf("Bash(npm run test:*) allow on %q = %v, want %v", cmd, got, want)
		}
	}
	glued := mustParse(t, "Bash(ls*)", Allow)
	spaced := mustParse(t, "Bash(ls *)", Allow)
	if !anyMatch(glued, shellQuery("lsof")) || anyMatch(spaced, shellQuery("lsof")) {
		t.Fatal("the space before * must separate ls from lsof")
	}
	if !anyMatch(spaced, shellQuery("ls")) || !anyMatch(spaced, shellQuery("ls -la")) {
		t.Fatal("Bash(ls *) must cover ls and ls -la")
	}
	// A deny rule applies as soon as one part of a compound command matches.
	deny := mustParse(t, "Bash(curl:*)", Deny)
	if !anyMatch(deny, shellQuery("ls && curl http://x")) {
		t.Fatal("deny rule must match a part of a compound command")
	}
	// Bash(*) and bare Bash cover every command.
	for _, text := range []string{"Bash", "Bash(*)"} {
		if !anyMatch(mustParse(t, text, Ask), shellQuery("anything at all")) {
			t.Fatalf("%s must cover every command", text)
		}
	}
	// The sxh tool name takes the same specifier.
	if !anyMatch(mustParse(t, "execute_shell(go test:*)", Allow), shellQuery("go test ./...")) {
		t.Fatal("execute_shell(go test:*) must match")
	}
	// A shell rule does not leak to other tools.
	if anyMatch(prefix, fileQuery("read_file", "npm run test")) {
		t.Fatal("a Bash rule matched read_file")
	}
}

// PERM-11: gitignore-style file rules with anchors.
func TestFileRuleAnchors(t *testing.T) {
	cases := []struct {
		rule    string
		pattern string
		yes, no []string
	}{
		{"Read(//etc/hosts)", "/etc/hosts", []string{"/etc/hosts"}, []string{"/etc/hostname", "etc/hosts"}},
		{"Read(~/.ssh/**)", "/home/u/.ssh/**", []string{"/home/u/.ssh/id_rsa", "/home/u/.ssh/a/b"}, []string{"/home/v/.ssh/id_rsa", ".ssh/id_rsa"}},
		{"Read(/src/*.go)", "/work/proj/src/*.go", []string{"src/a.go", "/work/proj/src/a.go", "./src/a.go"}, []string{"src/sub/a.go", "a.go", "/other/src/a.go"}},
		{"Read(./secrets)", "/work/proj/secrets", []string{"secrets", "secrets/key.pem", "secrets/a/b"}, []string{"sub/secrets", "secretsx"}},
		{"Read(docs/**/*.md)", "/work/proj/docs/**/*.md", []string{"docs/a.md", "docs/x/y/a.md"}, []string{"docs/a.txt", "a.md"}},
		{"Read(.env)", "/work/proj/**/.env", []string{".env", "sub/.env", "a/b/.env"}, []string{".env.local", "/elsewhere/.env", "env"}},
		{"Read(*.pem)", "/work/proj/**/*.pem", []string{"key.pem", "certs/key.pem"}, []string{"key.pem.bak"}},
		{"Read(src/**)", "/work/proj/src/**", []string{"src/a", "src/a/b/c.go"}, []string{"srcx/a", "lib/src/a"}},
		{"Read(build/)", "/work/proj/**/build", []string{"build/out.o", "pkg/build/out.o"}, []string{"builder/x"}},
		{"Read(a?c.txt)", "/work/proj/**/a?c.txt", []string{"abc.txt", "x/a-c.txt"}, []string{"a/c.txt", "abbc.txt"}},
	}
	for _, c := range cases {
		rules := mustParse(t, c.rule, Deny)
		if rules[0].Match != MatchPath || rules[0].ResourcePattern != c.pattern {
			t.Fatalf("%s: match %q pattern %q, want path %q", c.rule, rules[0].Match, rules[0].ResourcePattern, c.pattern)
		}
		for _, p := range c.yes {
			if !anyMatch(rules, fileQuery("read_file", p)) {
				t.Errorf("%s must match %q", c.rule, p)
			}
		}
		for _, p := range c.no {
			if anyMatch(rules, fileQuery("read_file", p)) {
				t.Errorf("%s must not match %q", c.rule, p)
			}
		}
	}
	// Edit rules cover every file edit tool; Read rules do not.
	edit := mustParse(t, "Edit(/gen/**)", Deny)
	if !anyMatch(edit, fileQuery("write_file", "gen/a.go")) || !anyMatch(edit, fileQuery("edit_file", "gen/a.go")) {
		t.Fatal("Edit(...) must cover write_file and edit_file")
	}
	if anyMatch(edit, fileQuery("read_file", "gen/a.go")) {
		t.Fatal("Edit(...) must not cover read_file")
	}
	// A path traversal in the call cannot escape a deny rule.
	if !anyMatch(mustParse(t, "Read(/secrets/**)", Deny), fileQuery("read_file", "src/../secrets/key")) {
		t.Fatal("a cleaned path must match")
	}
}

func TestDomainRule(t *testing.T) {
	rules := mustParse(t, "WebFetch(domain:Example.com)", Allow)
	if rules[0].Match != MatchDomain || rules[0].ResourcePattern != "example.com" {
		t.Fatalf("rule = %+v", rules[0])
	}
	q := func(url string) Query {
		return Query{Tool: "web_fetch", Resource: url, Effects: []string{EffectClassNetwork}}
	}
	for url, want := range map[string]bool{
		"https://example.com/a?b=c":   true,
		"http://EXAMPLE.com:8080/":    true,
		"example.com/path":            true,
		"https://sub.example.com/":    false,
		"https://notexample.com/":     false,
		"https://example.com.evil.io": false,
		"":                            false,
	} {
		if got := anyMatch(rules, q(url)); got != want {
			t.Errorf("domain:example.com on %q = %v, want %v", url, got, want)
		}
	}
	wild := mustParse(t, "WebFetch(domain:*.example.com)", Allow)
	if !anyMatch(wild, q("https://a.b.example.com/x")) || anyMatch(wild, q("https://example.com/")) {
		t.Fatal("*.example.com must cover subdomains only")
	}
}

func TestMCPAndNamedRules(t *testing.T) {
	server := mustParse(t, "mcp__github", Deny)
	q := Query{Tool: "mcp__github__create_issue", Effects: []string{EffectClassNetwork}}
	if !anyMatch(server, q) {
		t.Fatal("mcp__github must cover the server's tools")
	}
	if anyMatch(server, Query{Tool: "mcp__gitlab__x"}) {
		t.Fatal("mcp__github matched another server")
	}
	agent := mustParse(t, "Agent(Explore)", Deny)
	if !anyMatch(agent, Query{Tool: "task", Resource: "Explore", Effects: []string{EffectClassAgent}}) ||
		anyMatch(agent, Query{Tool: "task", Resource: "Plan", Effects: []string{EffectClassAgent}}) {
		t.Fatal("Agent(Explore) must match only that agent type")
	}
}

func settingsRules(t *testing.T, deny, ask, allow []string) []PolicyRule {
	t.Helper()
	var out []PolicyRule
	for _, part := range []struct {
		texts  []string
		effect Effect
	}{{deny, Deny}, {ask, Ask}, {allow, Allow}} {
		for _, text := range part.texts {
			rules := mustParse(t, text, part.effect)
			for i := range rules {
				rules[i].Scope = "user"
				rules[i].ID = "settings:user:" + string(part.effect) + ":" + text
			}
			out = append(out, rules...)
		}
	}
	return out
}

// PERM-11: settings rules are evaluated deny, then ask, then allow,
// whatever their specificity; a deny anywhere beats an allow.
func TestEvaluateSettingsOrder(t *testing.T) {
	cfg := DefaultEngine().PolicyRules()
	rs := RuleSet{
		Default: Allow, Config: cfg,
		Settings: settingsRules(t,
			[]string{"Bash(git push --force:*)", "Read(.env)"},
			[]string{"Bash(git push:*)"},
			[]string{"Bash(git:*)", "Bash(npm run test:*)", "Edit(/docs/**)"}),
	}
	cases := []struct {
		q      Query
		effect Effect
		source Source
	}{
		{shellQuery("git status"), Allow, SourceSettings},
		{shellQuery("git push origin main"), Ask, SourceSettings},     // ask beats the broader allow
		{shellQuery("git push --force origin"), Deny, SourceSettings}, // deny beats ask and allow
		{shellQuery("npm run test"), Allow, SourceSettings},
		{shellQuery("make"), Ask, SourceConfig},                      // falls through to the daemon config rule
		{fileQuery("read_file", "sub/.env"), Deny, SourceSettings},   // deny on a read tool
		{fileQuery("edit_file", "docs/a.md"), Allow, SourceSettings}, // allow lifts the config "write asks" rule
		{fileQuery("edit_file", "src/a.go"), Ask, SourceConfig},
		{fileQuery("read_file", "src/a.go"), Allow, SourceDefault},
	}
	for _, c := range cases {
		v := Evaluate(c.q, rs)
		if v.Effect != c.effect || v.Source != c.source {
			t.Errorf("%s %q: %s from %s (%s), want %s from %s", c.q.Tool, c.q.Resource, v.Effect, v.Source, v.Reason, c.effect, c.source)
		}
	}
	v := Evaluate(shellQuery("git push origin main"), rs)
	if v.Reason != "Rule Bash(git push:*) from user settings says to ask.\n/permissions to update rules" || v.RuleID == "" {
		t.Fatalf("reason %q / id %q must name the settings rule", v.Reason, v.RuleID)
	}
}

// A settings ask rule asks in bypassPermissions and acceptEdits and is
// not silenced by a grant; plan mode still denies first; dontAsk turns it
// into a denial.
func TestEvaluateSettingsAskAndModes(t *testing.T) {
	rs := RuleSet{
		Default:   Allow,
		Session:   []PolicyRule{{ID: "g1", Source: SourceSession, ToolPattern: "execute_shell", ResourcePattern: "git push *", Effect: Allow}},
		Settings:  settingsRules(t, nil, []string{"Bash(git push:*)", "Edit(/locked/**)"}, nil),
		Workspace: nil,
	}
	for _, mode := range []Mode{ModeDefault, ModeBypass, ModeAcceptEdits} {
		q := shellQuery("git push origin")
		q.Mode = mode
		if v := Evaluate(q, rs); v.Effect != Ask || v.Source != SourceSettings {
			t.Fatalf("mode %s: %s from %s, want ask from settings", mode, v.Effect, v.Source)
		}
	}
	q := fileQuery("edit_file", "locked/a.txt")
	q.Mode = ModeAcceptEdits
	if v := Evaluate(q, rs); v.Effect != Ask {
		t.Fatalf("acceptEdits must not silence a settings ask rule: %s", v.Effect)
	}
	q = shellQuery("git push origin")
	q.Mode = ModeDontAsk
	if v := Evaluate(q, rs); v.Effect != Deny || v.Source != SourceMode {
		t.Fatalf("dontAsk: %s from %s", v.Effect, v.Source)
	}
	q.Mode = ModePlan
	if v := Evaluate(q, rs); v.Effect != Deny || v.Source != SourceMode {
		t.Fatalf("plan: %s from %s", v.Effect, v.Source)
	}
	// Without the ask rule the session grant allows.
	rs.Settings = nil
	q.Mode = ModeDefault
	if v := Evaluate(q, rs); v.Effect != Allow || v.Source != SourceSession {
		t.Fatalf("grant: %s from %s", v.Effect, v.Source)
	}
}

// Protected paths keep asking unless a settings allow rule names exactly
// the file; a wildcard or a parent directory does not lift the floor.
func TestSettingsRulesAndProtectedPaths(t *testing.T) {
	q := fileQuery("edit_file", ".sxh/settings.json")
	wide := RuleSet{Default: Allow, Settings: settingsRules(t, nil, nil, []string{"Edit(/.sxh/**)", "Edit(/.sxh)", "Edit"})}
	if v := Evaluate(q, wide); v.Effect != Ask || v.Floor == "" {
		t.Fatalf("a wide allow lifted the protected-path floor: %+v", v)
	}
	exact := RuleSet{Default: Allow, Settings: settingsRules(t, nil, nil, []string{"Edit(/.sxh/settings.json)"})}
	if v := Evaluate(q, exact); v.Effect != Allow {
		t.Fatalf("an exact allow must lift the floor: %+v", v)
	}
}
