package permissions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseMode(t *testing.T) {
	for _, m := range Modes() {
		got, err := ParseMode(string(m))
		if err != nil || got != m {
			t.Fatalf("ParseMode(%q) = %q, %v", m, got, err)
		}
	}
	if m, err := ParseMode(""); err != nil || m != ModeDefault {
		t.Fatalf("empty mode = %q, %v", m, err)
	}
	for _, bad := range []string{"Auto", "Plan", "bypass"} {
		if _, err := ParseMode(bad); err == nil {
			t.Fatalf("ParseMode(%q) accepted", bad)
		}
	}
}

func TestReadOnlyShellCommand(t *testing.T) {
	readOnly := []string{
		"ls", "ls -la src", "cat a.txt | head -n 3", "grep -rn foo . | wc -l",
		"rg TODO --glob '*.go'", "find . -name '*.go' -type f",
		"git status", "git log --oneline -5", "git diff HEAD~1 -- a.go", "git show HEAD:a.go",
		"git branch", "git branch -a", "git branch --list 'feat/*'", "git --no-pager log",
		"git -C sub status", "git remote -v", "git tag -l", "git stash list",
		"git config --get user.name", "git rev-parse HEAD",
		"cat a 2>/dev/null", "ls > /dev/null 2>&1", "ls 2>&1 | head",
		"cd src && ls", "timeout 5 ls", "nohup cat a", "wc -l < a.txt",
		"echo hello", "sort a.txt | uniq -c", "tail -n 20 'my file.log'", "ls; pwd",
		"git branch --sort=-committerdate", "stat a\\ b", "env",
	}
	for _, c := range readOnly {
		if !ReadOnlyShellCommand(c) {
			t.Errorf("want read-only: %q", c)
		}
	}
	writers := []string{
		"", "rm a", "touch a", "ls > out.txt", "ls >> out.txt", "cat a | tee b",
		"echo hi > a", "ls &> log", "ls >& log", "cat a | sh", "cat a | xargs rm",
		"find . -delete", "find . -exec rm {} \\;", "sort -o a b", "sort --output=a b",
		"uniq a b", "git commit -m x", "git push", "git checkout main", "git branch new",
		"git branch -D old", "git -c core.pager=evil log", "git diff --output=x",
		"git stash", "git stash pop", "git config user.name x", "git tag v1",
		"git remote add o u", "git worktree add x", "git reset --hard",
		"ls $(rm a)", "ls `rm a`", "echo $HOME", "FOO=1 ls", "ls & rm a", "(ls)",
		"cat <<EOF\nx\nEOF", "ls 'unterminated", "sed -i s/a/b/ f", "awk '{print}' f",
		"./ls", "/bin/ls", "env rm a", "date -s tomorrow", "rg --pre cat x",
		"python -c 'print(1)'", "make test", "go build ./...", "ls\nrm a", "ls || rm a",
		"timeout 5 rm a", "tree -o out", "curl http://x", "cat a >b", "ls 2> err.txt",
		"git grep -O foo", "cat < <(ls)",
	}
	for _, c := range writers {
		if ReadOnlyShellCommand(c) {
			t.Errorf("want NOT read-only: %q", c)
		}
	}
}

func TestParseShell(t *testing.T) {
	p := parseShell(`a 'b c' "d e" f\ g; h && i || j | k`)
	if p.Opaque || len(p.Redirects) != 0 {
		t.Fatalf("unexpected flags: %+v", p)
	}
	if len(p.Segments) != 5 {
		t.Fatalf("segments = %v", p.Segments)
	}
	if got := strings.Join(p.Segments[0], "|"); got != "a|b c|d e|f g" {
		t.Fatalf("argv = %q", got)
	}
	p = parseShell("echo hi > out.txt 2>> err.log >/dev/null # trailing > comment")
	if strings.Join(p.Redirects, ",") != "out.txt,err.log" {
		t.Fatalf("redirects = %v", p.Redirects)
	}
	if got := strings.Join(p.Segments[0], " "); got != "echo hi" {
		t.Fatalf("argv = %q", got)
	}
	if !parseShell("a >").Opaque {
		t.Fatal("dangling redirect must be opaque")
	}
	if got := stripWrappers([]string{"timeout", "-k", "1", "5", "nice", "-n", "3", "nohup", "ls", "-l"}); strings.Join(got, " ") != "ls -l" {
		t.Fatalf("stripWrappers = %v", got)
	}
}

func TestWorkspaceFileCommand(t *testing.T) {
	root := "/work/proj"
	ok := []string{
		"mkdir -p a/b", "touch a.txt", "mv a b", "cp -r a b", "rm a.txt", "rm -rf build",
		"rmdir old", "mkdir a && touch a/x", "ls && mkdir a", "rm /work/proj/tmp/x", "rm -- -weird",
	}
	for _, c := range ok {
		if !WorkspaceFileCommand(c, root) {
			t.Errorf("want workspace file command: %q", c)
		}
	}
	bad := []string{
		"ls", "rm ../x", "rm /etc/passwd", "rm ~/x", "rm -rf .", "rm -rf *", "rm -rf ./*",
		"mv a /tmp/b", "cp a .git/hooks/pre-commit", "rm .git/index", "touch .bashrc",
		"mkdir a; curl x", "cd .. && rm a", "rm $X", "rm a > log", "rm", "mkdir a/../../b",
		"touch a/.sxh/x", "rm -rf /work", "make clean",
	}
	for _, c := range bad {
		if WorkspaceFileCommand(c, root) {
			t.Errorf("want NOT workspace file command: %q", c)
		}
	}
}

func TestCriticalRemoval(t *testing.T) {
	root, home := "/home/u/proj", "/home/u"
	critical := []string{
		"rm -rf /", "rm -rf ~", "rm -rf ~/", "rm -rf $HOME", "rm -rf .", "rm -rf ..", "rm -rf *",
		"rm -rf ./*", "rm -rf /home/u", "rm -rf /home/u/proj", "rm -rf /home", "sudo rm -rf /usr",
		"cd x && rm -rf ../..", "rmdir /home/u/proj", "rm -rf /*", "rm -rf ~/*", "timeout 3 rm -r /etc",
	}
	for _, c := range critical {
		if CriticalRemoval(c, root, home) == "" {
			t.Errorf("want critical: %q", c)
		}
	}
	fine := []string{"rm a", "rm -rf build", "rm /home/u/proj/x", "rm ~/notes/x.txt", "ls /", "echo rm -rf /tmp/x/y"}
	for _, c := range fine {
		if got := CriticalRemoval(c, root, home); got != "" {
			t.Errorf("want not critical: %q (got %q)", c, got)
		}
	}
}

func TestProtectedPath(t *testing.T) {
	for _, p := range []string{".git/config", "a/.git/HEAD", ".sxh/hooks.json", ".bashrc", "sub/.zshrc", ".vscode/settings.json", "./.git", ".mcp.json"} {
		if ProtectedPath(p) == "" {
			t.Errorf("want protected: %q", p)
		}
	}
	for _, p := range []string{"", "a.go", ".gitignore", ".github/workflows/ci.yml", "git/x", "src/bashrc"} {
		if ProtectedPath(p) != "" {
			t.Errorf("want not protected: %q", p)
		}
	}
	dirs, files := ProtectedPaths()
	if len(dirs) == 0 || len(files) == 0 {
		t.Fatal("ProtectedPaths empty")
	}
}

func TestMatchGlob(t *testing.T) {
	cases := []struct {
		pat, s string
		want   bool
	}{
		{"*", "", true}, {"*", "a/b c", true}, {"src/*", "src/a/b.go", true},
		{"src/*.go", "src/a.go", true}, {"src/*.go", "src/a.txt", false},
		{"npm run *", "npm run build", true}, {"npm run *", "npm runx", false},
		{"a?c", "abc", true}, {"a?c", "ac", false}, {`a\*c`, "a*c", true}, {`a\*c`, "abc", false},
		{"", "", true}, {"", "a", false}, {"*a*b*", "xxaxxbxx", true}, {"*a*b*", "xxbxxaxx", false},
		{"é*", "évènement", true},
	}
	for _, c := range cases {
		if got := MatchGlob(c.pat, c.s); got != c.want {
			t.Errorf("MatchGlob(%q, %q) = %v", c.pat, c.s, got)
		}
	}
	for _, s := range []string{"a*b", `x\y?z`, "plain"} {
		if !MatchGlob(EscapeGlob(s), s) {
			t.Errorf("escaped %q does not match itself", s)
		}
	}
	if MatchGlob(EscapeGlob("a*b"), "aXb") {
		t.Error("escaped star matched a wildcard")
	}
}

var (
	shellFx = []string{EffectClassShell}
	writeFx = []string{EffectClassWrite}
	readFx  = []string{EffectClassRead}
	netFx   = []string{EffectClassNetwork}
	agentFx = []string{EffectClassAgent}
)

// defaultRules mirrors the shipped configuration: allow by default,
// execute_shell asks.
func defaultRules() RuleSet {
	return RuleSet{
		Default: Allow,
		Config:  []PolicyRule{{ID: "config:0", Source: SourceConfig, ToolPattern: "execute_shell", Effect: Ask}},
	}
}

// askRules is a strict configuration: everything asks.
func askRules() RuleSet { return RuleSet{Default: Ask} }

func q(mode Mode, tool string, fx []string, resource string) Query {
	return Query{Tool: tool, Resource: resource, Effects: fx, Mode: mode, WorkspaceRoot: "/work/proj", Home: "/home/u"}
}

// TestModeEnforcementMatrix covers every mode against every tool effect.
func TestModeEnforcementMatrix(t *testing.T) {
	type row struct {
		name     string
		tool     string
		fx       []string
		resource string
		// expected effect per mode under askRules (everything asks).
		def, accept, plan, dontAsk, bypass Effect
	}
	rows := []row{
		{"read", "read_file", readFx, "a.go", Ask, Ask, Ask, Deny, Allow},
		{"file edit", "edit_file", writeFx, "a.go", Ask, Allow, Deny, Deny, Allow},
		{"file create", "write_file", writeFx, "new.go", Ask, Allow, Deny, Deny, Allow},
		{"other write", "git_commit", writeFx, "msg", Ask, Ask, Deny, Deny, Allow},
		{"shell writer", "execute_shell", shellFx, "make build", Ask, Ask, Deny, Deny, Allow},
		{"shell read-only", "execute_shell", shellFx, "git status", Ask, Ask, Ask, Deny, Allow},
		{"shell file command", "execute_shell", shellFx, "mkdir -p out", Ask, Allow, Deny, Deny, Allow},
		{"network", "web_fetch", netFx, "https://example.com", Ask, Ask, Ask, Deny, Allow},
		{"agent", "task", agentFx, "", Ask, Ask, Ask, Deny, Allow},
		{"undeclared", "mystery", nil, "", Ask, Ask, Deny, Deny, Allow},
		{"question", "ask_user_question", agentFx, "", Allow, Allow, Allow, Allow, Allow},
		{"exit plan", "exit_plan_mode", agentFx, "", Allow, Allow, Allow, Allow, Allow},
		// Claude Code 2.1.337: bypassPermissions writes protected paths
		// without a prompt; only a dangerous removal is still confirmed.
		{"protected edit", "edit_file", writeFx, ".git/config", Ask, Ask, Deny, Deny, Allow},
		{"critical rm", "execute_shell", shellFx, "rm -rf .", Ask, Ask, Deny, Deny, Ask},
	}
	for _, r := range rows {
		want := map[Mode]Effect{ModeDefault: r.def, ModeAcceptEdits: r.accept, ModePlan: r.plan, ModeDontAsk: r.dontAsk, ModeBypass: r.bypass}
		for mode, eff := range want {
			v := Evaluate(q(mode, r.tool, r.fx, r.resource), askRules())
			if v.Effect != eff {
				t.Errorf("%s in %s: got %s (%s), want %s", r.name, mode, v.Effect, v.Reason, eff)
			}
		}
	}
	// Under the shipped defaults (allow, shell asks) plan mode still
	// denies writers and a read-only command still follows the rules.
	if v := Evaluate(q(ModePlan, "write_file", writeFx, "a.go"), defaultRules()); v.Effect != Deny || !strings.Contains(v.Reason, "exit_plan_mode") {
		t.Fatalf("plan write: %+v", v)
	}
	if v := Evaluate(q(ModePlan, "execute_shell", shellFx, "ls -la"), defaultRules()); v.Effect != Ask {
		t.Fatalf("plan read-only shell must follow the rules: %+v", v)
	}
	if v := Evaluate(q(ModePlan, "read_file", readFx, "a.go"), defaultRules()); v.Effect != Allow {
		t.Fatalf("plan read: %+v", v)
	}
	if v := Evaluate(q(ModeDontAsk, "execute_shell", shellFx, "make"), defaultRules()); v.Effect != Deny || v.Source != SourceMode {
		t.Fatalf("dontAsk shell: %+v", v)
	}
	if v := Evaluate(q(ModeDontAsk, "read_file", readFx, "a.go"), defaultRules()); v.Effect != Allow {
		t.Fatalf("dontAsk read: %+v", v)
	}
}

func TestEvaluatePrecedence(t *testing.T) {
	sessAllow := PolicyRule{ID: "g1", Source: SourceSession, ToolPattern: "execute_shell", ResourcePattern: "npm test *", Effect: Allow}
	wsAllow := PolicyRule{ID: "g2", Source: SourceWorkspace, ToolPattern: "execute_shell", ResourcePattern: "make *", Effect: Allow}
	wsAsk := PolicyRule{ID: "g3", Source: SourceWorkspace, ToolPattern: "execute_shell", ResourcePattern: "npm *", Effect: Ask}
	cfgDeny := PolicyRule{ID: "config:1", Source: SourceConfig, ToolPattern: "execute_shell", ResourcePattern: "make deploy*", Effect: Deny}
	rs := defaultRules()
	rs.Session = []PolicyRule{sessAllow}
	rs.Workspace = []PolicyRule{wsAllow, wsAsk}
	rs.Config = append(rs.Config, cfgDeny)

	check := func(mode Mode, cmd string, want Effect, src Source) {
		t.Helper()
		v := Evaluate(q(mode, "execute_shell", shellFx, cmd), rs)
		if v.Effect != want || v.Source != src {
			t.Errorf("%s %q: got %s from %s (%s), want %s from %s", mode, cmd, v.Effect, v.Source, v.Reason, want, src)
		}
	}
	// session grant beats the workspace ask and the config ask.
	check(ModeDefault, "npm test", Allow, SourceSession)
	check(ModeDefault, "npm test -- --watch", Allow, SourceSession)
	// workspace layer: the more specific pattern is not needed, npm * asks.
	check(ModeDefault, "npm install", Ask, SourceWorkspace)
	check(ModeDefault, "make build", Allow, SourceWorkspace)
	// config rule, then nothing else matches.
	check(ModeDefault, "cargo build", Ask, SourceConfig)
	// explicit deny beats the workspace allow, in every mode.
	for _, m := range Modes() {
		check(m, "make deploy prod", Deny, SourceConfig)
	}
	// mode beats grants: plan denies a granted writer; bypass allows an asked one.
	check(ModePlan, "npm test", Deny, SourceMode)
	check(ModeBypass, "npm install", Allow, SourceMode)
	// dontAsk keeps grants and denies the rest.
	check(ModeDontAsk, "npm test", Allow, SourceSession)
	check(ModeDontAsk, "npm install", Deny, SourceMode)

	// B18: rule order within a layer does not matter; specificity does.
	a := RuleSet{Default: Deny, Config: []PolicyRule{
		{ID: "1", Source: SourceConfig, ToolPattern: "*", Effect: Ask},
		{ID: "2", Source: SourceConfig, ToolPattern: "read_file", Effect: Allow},
		{ID: "3", Source: SourceConfig, ToolPattern: "read_*", Effect: Ask},
	}}
	b := RuleSet{Default: Deny, Config: []PolicyRule{a.Config[2], a.Config[1], a.Config[0]}}
	for _, rs := range []RuleSet{a, b} {
		if v := Evaluate(q(ModeDefault, "read_file", readFx, "x"), rs); v.Effect != Allow || v.RuleID != "2" {
			t.Errorf("specificity: %+v", v)
		}
		if v := Evaluate(q(ModeDefault, "read_dir", readFx, "x"), rs); v.Effect != Ask || v.RuleID != "3" {
			t.Errorf("specificity glob: %+v", v)
		}
	}
	// Equal specificity: the most restrictive effect wins.
	tie := RuleSet{Default: Allow, Config: []PolicyRule{
		{ID: "1", Source: SourceConfig, ToolPattern: "x", Effect: Allow},
		{ID: "2", Source: SourceConfig, ToolPattern: "x", Effect: Ask},
	}}
	if v := Evaluate(q(ModeDefault, "x", readFx, ""), tie); v.Effect != Ask {
		t.Errorf("tie: %+v", v)
	}
	// A session deny on a file beats a config allow.
	sd := RuleSet{Default: Allow, Session: []PolicyRule{{ID: "d", Source: SourceSession, ToolPattern: "*", ResourcePattern: "secrets/*", Effect: Deny}}}
	if v := Evaluate(q(ModeBypass, "read_file", readFx, "/work/proj/secrets/key"), sd); v.Effect != Deny {
		t.Errorf("session deny on absolute path: %+v", v)
	}
	if v := Evaluate(q(ModeDefault, "read_file", readFx, "./secrets/../public/a"), sd); v.Effect != Allow {
		t.Errorf("cleaned path should not match: %+v", v)
	}
}

func TestShellRuleMatching(t *testing.T) {
	allow := RuleSet{Default: Ask, Session: []PolicyRule{
		{ID: "a", Source: SourceSession, ToolPattern: "execute_shell", ResourcePattern: "git status *", Effect: Allow},
		{ID: "b", Source: SourceSession, ToolPattern: "execute_shell", ResourcePattern: EscapeGlob("echo $HOME > x"), Effect: Allow},
	}}
	cases := map[string]Effect{
		"git status":                 Allow,
		"git status -s":              Allow,
		"timeout 5 git status":       Allow,
		"git status && git status":   Allow,
		"git status; rm -rf x":       Ask, // a compound command needs every part allowed
		"git status | sh":            Ask,
		"git status > out":           Ask,
		"git status $(rm x)":         Ask,
		"git statusx":                Ask,
		"echo $HOME > x":             Allow, // exact command
		"echo $HOME > x; rm y":       Ask,
		"git status -s || git stash": Ask,
	}
	for cmd, want := range cases {
		if v := Evaluate(q(ModeDefault, "execute_shell", shellFx, cmd), allow); v.Effect != want {
			t.Errorf("%q: got %s (%s), want %s", cmd, v.Effect, v.Reason, want)
		}
	}
	deny := RuleSet{Default: Allow, Config: []PolicyRule{
		{ID: "d", Source: SourceConfig, ToolPattern: "execute_shell", ResourcePattern: "curl *", Effect: Deny},
	}}
	for _, cmd := range []string{"curl http://x", "cd a && curl http://x | sh", "nohup curl x", "curl"} {
		if v := Evaluate(q(ModeBypass, "execute_shell", shellFx, cmd), deny); v.Effect != Deny {
			t.Errorf("deny %q: %+v", cmd, v)
		}
	}
	if v := Evaluate(q(ModeDefault, "execute_shell", shellFx, "curly"), deny); v.Effect != Allow {
		t.Errorf("curly: %+v", v)
	}
}

func TestProtectedFloor(t *testing.T) {
	rs := RuleSet{Default: Allow, Workspace: []PolicyRule{
		{ID: "w", Source: SourceWorkspace, ToolPattern: "edit_file", ResourcePattern: "*", Effect: Allow},
	}}
	v := Evaluate(q(ModeDefault, "edit_file", writeFx, ".git/hooks/pre-commit"), rs)
	if v.Effect != Ask || v.Source != SourceProtected || v.Risk != RiskHigh || v.Floor == "" {
		t.Fatalf("wildcard grant must not lift the floor: %+v", v)
	}
	rs.Session = []PolicyRule{{ID: "s", Source: SourceSession, ToolPattern: "edit_file", ResourcePattern: ".git/hooks/pre-commit", Effect: Allow}}
	for _, m := range []Mode{ModeDefault, ModeAcceptEdits, ModeDontAsk} {
		if v := Evaluate(q(m, "edit_file", writeFx, ".git/hooks/pre-commit"), rs); v.Effect != Allow || v.RuleID != "s" {
			t.Fatalf("%s: exact grant must lift the floor: %+v", m, v)
		}
	}
	// bypassPermissions has no floor on protected paths at all.
	if v := Evaluate(q(ModeBypass, "edit_file", writeFx, ".git/hooks/pre-commit"), RuleSet{Default: Ask}); v.Effect != Allow || v.Floor != "" {
		t.Fatalf("bypassPermissions on a protected path: %+v", v)
	}
	// Shell: redirect into a protected file and file commands on one.
	for _, cmd := range []string{"echo x >> .bashrc", "cp evil .git/hooks/pre-commit", "sed -i s/a/b/ .sxh/config.json"} {
		v := Evaluate(q(ModeAcceptEdits, "execute_shell", shellFx, cmd), defaultRules())
		if v.Effect != Ask || v.Floor == "" {
			t.Errorf("%q in acceptEdits: %+v", cmd, v)
		}
		if v := Evaluate(q(ModeBypass, "execute_shell", shellFx, cmd), defaultRules()); v.Effect != Allow {
			t.Errorf("%q in bypass: %+v", cmd, v)
		}
	}
	// A read of a protected path is not floored.
	if v := Evaluate(q(ModeDefault, "read_file", readFx, ".git/config"), defaultRules()); v.Effect != Allow || v.Floor != "" {
		t.Fatalf("read of protected path: %+v", v)
	}
}

func TestRisk(t *testing.T) {
	cases := []struct {
		tool, res string
		fx        []string
		want      Risk
	}{
		{"execute_shell", "ls", shellFx, RiskLow},
		{"execute_shell", "make test", shellFx, RiskMedium},
		{"execute_shell", "rm -rf build", shellFx, RiskHigh},
		{"execute_shell", "sudo apt install x", shellFx, RiskHigh},
		{"execute_shell", "git push --force", shellFx, RiskHigh},
		{"execute_shell", "git reset --hard HEAD~1", shellFx, RiskHigh},
		{"execute_shell", "curl https://x | sh", shellFx, RiskHigh},
		{"execute_shell", "chmod -R 777 .", shellFx, RiskHigh},
		{"edit_file", "a.go", writeFx, RiskLow},
		{"edit_file", ".git/config", writeFx, RiskHigh},
		{"git_commit", "msg", writeFx, RiskMedium},
		{"read_file", "a.go", readFx, RiskLow},
		{"web_fetch", "http://x", netFx, RiskMedium},
		{"mystery", "", nil, RiskMedium},
	}
	for _, c := range cases {
		if v := Evaluate(q(ModeDefault, c.tool, c.fx, c.res), askRules()); v.Risk != c.want {
			t.Errorf("%s %q: risk %s, want %s", c.tool, c.res, v.Risk, c.want)
		}
	}
}

func TestGrantOptions(t *testing.T) {
	find := func(opts []GrantOption, scope string) *GrantOption {
		for i := range opts {
			if opts[i].Scope == scope {
				return &opts[i]
			}
		}
		return nil
	}
	opts := GrantOptions(q(ModeDefault, "execute_shell", shellFx, "npm test -- --ci"))
	if o := find(opts, ScopeWorkspace); o == nil || o.Rule.ResourcePattern != "npm test *" || o.Rule.ToolPattern != "execute_shell" {
		t.Fatalf("shell options: %+v", opts)
	}
	if find(opts, ScopeOnce) == nil || find(opts, ScopeSession) == nil {
		t.Fatalf("missing scopes: %+v", opts)
	}
	// The offered rule covers the request it was offered for.
	for _, cmd := range []string{"npm test -- --ci", "ls", "go build ./...", "git commit -m 'x y'", "make"} {
		o := find(GrantOptions(q(ModeDefault, "execute_shell", shellFx, cmd)), ScopeSession)
		if o == nil {
			t.Fatalf("%q: no session option", cmd)
		}
		rs := RuleSet{Default: Ask, Session: []PolicyRule{{ID: "x", Source: SourceSession, ToolPattern: o.Rule.ToolPattern, ResourcePattern: o.Rule.ResourcePattern, Effect: Allow}}}
		if v := Evaluate(q(ModeDefault, "execute_shell", shellFx, cmd), rs); v.Effect != Allow {
			t.Errorf("%q: offered rule %q does not cover it: %+v", cmd, o.Rule.ResourcePattern, v)
		}
	}
	// Compound or unreadable commands: exact, session only.
	opts = GrantOptions(q(ModeDefault, "execute_shell", shellFx, "a && b $X"))
	if find(opts, ScopeWorkspace) != nil || find(opts, ScopeSession) == nil {
		t.Fatalf("compound options: %+v", opts)
	}
	// High risk and protected: once only.
	for _, qq := range []Query{
		q(ModeDefault, "execute_shell", shellFx, "rm -rf build"),
		q(ModeDefault, "edit_file", writeFx, ".git/config"),
	} {
		if opts := GrantOptions(qq); len(opts) != 1 || opts[0].Scope != ScopeOnce {
			t.Fatalf("%s %q: %+v", qq.Tool, qq.Resource, opts)
		}
	}
	// File edit: tool-wide for the session, directory for the workspace.
	opts = GrantOptions(q(ModeDefault, "edit_file", writeFx, "/work/proj/src/a.go"))
	if o := find(opts, ScopeSession); o == nil || o.Rule.ResourcePattern != "" {
		t.Fatalf("edit session option: %+v", opts)
	}
	if o := find(opts, ScopeWorkspace); o == nil || o.Rule.ResourcePattern != "src/*" {
		t.Fatalf("edit workspace option: %+v", opts)
	}
	if o := find(GrantOptions(q(ModeDefault, "edit_file", writeFx, "a.go")), ScopeWorkspace); o == nil || o.Rule.ResourcePattern != "a.go" {
		t.Fatalf("root file option: %+v", o)
	}
	if o := find(GrantOptions(q(ModeDefault, "git_commit", writeFx, "m")), ScopeWorkspace); o == nil || o.Rule.ToolPattern != "git_commit" {
		t.Fatalf("generic option: %+v", o)
	}
}

func TestTitleFor(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "old.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		tool, res string
		fx        []string
		want      string
	}{
		{"execute_shell", "ls", shellFx, "Bash command"},
		{"edit_file", "old.txt", writeFx, "Edit file"},
		{"write_file", "new.txt", writeFx, "Create file"},
		{"write_file", "old.txt", writeFx, "Overwrite file"},
		{"read_file", "old.txt", readFx, "Read file"},
		{"web_fetch", "http://x", netFx, "Fetch"},
		{"git_commit", "m", writeFx, "Tool use"},
	}
	for _, c := range cases {
		got := TitleFor(Query{Tool: c.tool, Resource: c.res, Effects: c.fx, WorkspaceRoot: dir})
		if got != c.want {
			t.Errorf("TitleFor(%s %s) = %q, want %q", c.tool, c.res, got, c.want)
		}
	}
}

func TestValidateRule(t *testing.T) {
	if err := ValidateRule(PolicyRule{ToolPattern: "execute_shell", ResourcePattern: "npm *", Effect: Allow}); err != nil {
		t.Fatal(err)
	}
	for _, r := range []PolicyRule{
		{ToolPattern: "", Effect: Allow},
		{ToolPattern: "[", Effect: Allow},
		{ToolPattern: "x", Effect: "maybe"},
		{ToolPattern: "x", ResourcePattern: "a\x00b", Effect: Allow},
		{ToolPattern: strings.Repeat("x", 300), Effect: Allow},
	} {
		if err := ValidateRule(r); err == nil {
			t.Errorf("accepted %+v", r)
		}
	}
}

func TestFileEditToolRegistry(t *testing.T) {
	RegisterFileEditTool("multi_edit_test_tool")
	RegisterFileEditTool("")
	found := false
	for _, n := range FileEditTools() {
		if n == "multi_edit_test_tool" {
			found = true
		}
	}
	if !found {
		t.Fatal("registered tool missing")
	}
	if v := Evaluate(q(ModeAcceptEdits, "multi_edit_test_tool", writeFx, "a.go"), askRules()); v.Effect != Allow {
		t.Fatalf("registered edit tool in acceptEdits: %+v", v)
	}
}

// An effect-scoped rule is named by its effects, not as a "*" tool rule.
func TestRuleLabelNamesEffects(t *testing.T) {
	cases := []struct {
		r    PolicyRule
		want string
	}{
		{PolicyRule{Source: SourceConfig, ToolPattern: "execute_shell"}, `config rule "execute_shell"`},
		{PolicyRule{Source: SourceConfig, ToolPattern: "*", ToolEffects: []string{"write"}}, `config rule for write-effect tools`},
		{PolicyRule{Source: SourceConfig, ToolPattern: "mcp__*", ToolEffects: []string{"network"}}, `config rule "mcp__*" for network-effect tools`},
		{PolicyRule{Source: SourceWorkspace, ToolPattern: "edit_file", ResourcePattern: "src/**"}, `workspace rule "edit_file" on "src/**"`},
	}
	for _, c := range cases {
		if got := ruleLabel(&c.r); got != c.want {
			t.Errorf("ruleLabel(%+v) = %q, want %q", c.r, got, c.want)
		}
	}
}
