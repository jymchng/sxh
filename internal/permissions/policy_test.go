package permissions

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/storage/sqlite"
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
		"git branch", "git branch -a", "git branch --list 'feat/*'",
		"git remote -v", "git tag -l", "git stash list",
		"git config --get user.name", "git rev-parse HEAD",
		"cat a 2>/dev/null", "ls > /dev/null 2>&1", "ls 2>&1 | head",
		"cd src && ls", "timeout 5 ls", "wc -l < a.txt",
		"echo hello", "sort a.txt | uniq -c", "tail -n 20 'my file.log'", "ls; pwd",
		"git branch --sort=-committerdate", "stat a\\ b",
		// Claude Code 2.1.339's lists: flag-checked commands, the exact
		// forms, docker read-only subcommands, sed printing.
		"grep -rn --include=*.go -A3 foo .", "grep --color=auto -e x f", "rg -i -g '*.go' foo",
		"sort -k 2 -t , -nr a.csv", "uniq -c", "jq -r --arg k v '.a' f.json", "sed -n '1,10p' f",
		"sed 's/a/b/g' f", "date +%Y", "date", "hostname", "which go", "base64 -d f", "ps aux",
		"tree -L 2", "git ls-remote origin", "git worktree list",
		"docker ps -a", "node --version", "ip addr", "pwd", "echo parity-model", "cal", "seq 1 3",
		"sha256sum a", "file -b a", "printf '%s' x", "test -f a", "find . -name x -print",
		// Claude Code 2.1.351 (live, -p, sandbox run sbx10/var): echo of
		// a variable whose value is known is read-only.
		"echo $HOME", "echo \"$HOME\"", "echo $HOME | cat",
	}
	for _, c := range readOnly {
		if !ReadOnlyShellCommand(c) {
			t.Errorf("want read-only: %q", c)
		}
	}
	writers := []string{
		// Claude Code 2.1.358 asks about these (live, -p).
		"nohup cat a", "time ls", "nice ls", "gh pr view 1", "gh api repos/o/r",
		"", "rm a", "touch a", "ls > out.txt", "ls >> out.txt", "cat a | tee b",
		"echo hi > a", "ls &> log", "ls >& log", "cat a | sh", "cat a | xargs rm",
		"find . -delete", "find . -exec rm {} \\;", "sort -o a b", "sort --output=a b",
		"uniq a b", "git commit -m x", "git push", "git checkout main", "git branch new",
		"git branch -D old", "git -c core.pager=evil log", "git diff --output=x",
		"git stash", "git stash pop", "git config user.name x", "git tag v1",
		"git remote add o u", "git worktree add x", "git reset --hard",
		"git --no-pager log", "git -C sub status", "git --version", "echo $#", "echo \"$!\"",
		"ls $(rm a)", "ls `rm a`", "echo $FOO", "echo rc=$?", "cat $HOME/a", "echo ${HOME}", "echo $HOME > a", "echo $(echo $HOME)", "FOO=1 ls", "ls & rm a", "(ls)",
		"cat <<EOF\nx\nEOF", "ls 'unterminated", "sed -i s/a/b/ f", "awk '{print}' f",
		"./ls", "/bin/ls", "env rm a", "date -s tomorrow", "rg --pre cat x",
		"python -c 'print(1)'", "make test", "go build ./...", "ls\nrm a", "ls || rm a",
		"timeout 5 rm a", "tree -o out", "curl http://x", "cat a >b", "ls 2> err.txt",
		"git grep -O foo", "cat < <(ls)",
		// not on Claude Code's lists, or past its checks
		"env", "printenv", "pwd -P", "whoami x", "node -e 1", "grep --pre x f", "sort -o x",
		"date 0101", "hostname evil", "sed -i 's/a/b/' f", "sed 's/a/b/w out' f", "sed 'e ls' f",
		"sed '1d;w x' f", "ps auxe", "printf -v x y", "test -v X", "gh pr create", "gh api -X POST x",
		"gh api x -f a=b", "gh pr view --web", "docker run x", "history -c", "echo {a,b}",
		"cd a && cd b", "cd sub && git status", "find . -fprint x", "jq --rawfile", "tree -o x",
		"git diff --ext-diff",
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
		"mkdir -p a/b", "touch a.txt", "cp a b", "rm a.txt", "rm -rf build",
		"rmdir old", "mkdir a && touch a/x", "ls && mkdir a", "rm /work/proj/tmp/x", "rm -- -weird",
	}
	for _, c := range ok {
		if !WorkspaceFileCommand(c, root) {
			t.Errorf("want workspace file command: %q", c)
		}
	}
	bad := []string{
		"ls", "rm ../x", "rm /etc/passwd", "rm ~/x", "rm -rf .", "rm -rf *", "rm -rf ./*",
		"mv a /tmp/b", "mv a b", "mkdir a && mv a b", "cp a .git/hooks/pre-commit", "rm .git/index", "touch .bashrc",
		"mkdir a; curl x", "cd .. && rm a", "rm $X", "rm", "mkdir a/../../b",
		"touch a/.sxh/x", "cp -r a b", "touch -d now a", "rm sub/*", "touch sub/../f", "rm -rf /work", "make clean",
	}
	for _, c := range bad {
		if WorkspaceFileCommand(c, root) {
			t.Errorf("want NOT workspace file command: %q", c)
		}
	}
}

// Claude Code 2.1.351 (live, acceptEdits mode; auto mode runs the same
// commands by the mode, without its classifier): an output redirection
// to a file inside the working directory, and a plain in-place sed
// substitution, are file edits the mode accepts.
func TestWorkspaceFileCommandRedirectionsAndSed(t *testing.T) {
	root := "/work/proj"
	for _, c := range []string{
		"echo inside > inside.txt && cat inside.txt", "echo x >> inside.txt", "echo x > sub/new.txt",
		"cat f.txt > g.txt", "sed 's/a/b/' f.txt > f2.txt", "echo a 2> err.txt", "ls && echo y > y.txt",
		"rm a > log", "echo x > /work/proj/abs.txt",
		"sed -i s/a/b/ f.txt", "sed -i -E s/a+/b/ f.txt", "sed --in-place s/a/b/ f.txt",
		"sed -i s/a/b/ f.txt sub/new.txt", "sed -i 's/a/b/g' f.txt && cat f.txt",
	} {
		if !WorkspaceFileCommand(c, root) {
			t.Errorf("want accepted: %q", c)
		}
	}
	for _, c := range []string{
		"python3 -c 'print(1)' > out.txt", // neither read-only nor a file command
		"cd sub && echo x > z.txt",        // a cd before the redirection
		"echo x > $HOME/x.txt",            // not checkable
		"echo x > .sxh/settings.json",     // a settings file (Claude Code: .claude/settings.json)
		"echo x > ../outside.txt", "echo x > /tmp/outside.txt", "echo x > sub/../../esc.txt",
		"echo hi | tee h.txt", "echo x | tee -a f.txt > /dev/null",
		"sed -i -e s/a/b/ f.txt", "sed -i 's/a/b/w out' f.txt", "sed -i 's|a|b|' f.txt", "sed -i '2d' f.txt",
		"sed -i.bak s/a/b/ f.txt", "sed -i 's/a/b/;s/c/d/' f.txt", "sed -i -n s/a/b/p f.txt", "sed -i s/a/b/e f.txt",
		"sed -i s/a/b/ ../x.txt", "sed -i s/a/b/ .sxh/settings.json", "sed -i s/a/b/",
		"echo x > /dev/null", "ls", // nothing written
	} {
		if WorkspaceFileCommand(c, root) {
			t.Errorf("want NOT accepted: %q", c)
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
	for _, p := range []string{".git/config", "a/.git/HEAD", ".sxh/hooks.json", ".bashrc", "sub/.zshrc", ".vscode/settings.json", "./.git", ".mcp.json",
		"/h/.sxh/worktrees/r/n/.sxh/settings.json", "/h/.sxh/worktrees/r/n/.git", "/h/.sxh/worktree/x"} {
		if ProtectedPath(p) == "" {
			t.Errorf("want protected: %q", p)
		}
	}
	for _, p := range []string{"", "a.go", ".gitignore", ".github/workflows/ci.yml", "git/x", "src/bashrc", "/h/.sxh/worktrees/r/n/a.go"} {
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
// Bash asks.
func defaultRules() RuleSet {
	return RuleSet{
		Default: Allow,
		Config:  []PolicyRule{{ID: "config:0", Source: SourceConfig, ToolPattern: "Bash", Effect: Ask}},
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
		{"read", "Read", readFx, "a.go", Ask, Ask, Ask, Deny, Allow},
		{"file edit", "Edit", writeFx, "a.go", Ask, Allow, Deny, Deny, Allow},
		{"file create", "Write", writeFx, "new.go", Ask, Allow, Deny, Deny, Allow},
		{"other write", "git_commit", writeFx, "msg", Ask, Ask, Deny, Deny, Allow},
		{"shell writer", "Bash", shellFx, "make build", Ask, Ask, Deny, Deny, Allow},
		// Claude Code 2.1.339 runs a read-only command without asking in
		// every mode.
		{"shell read-only", "Bash", shellFx, "git status", Allow, Allow, Allow, Allow, Allow},
		{"shell read-only outside", "Bash", shellFx, "cat /etc/hosts", Ask, Ask, Ask, Deny, Allow},
		{"shell file command", "Bash", shellFx, "mkdir -p out", Ask, Allow, Deny, Deny, Allow},
		{"network", "WebFetch", netFx, "https://example.com", Ask, Ask, Ask, Deny, Allow},
		{"agent", "task", agentFx, "", Ask, Ask, Ask, Deny, Allow},
		{"undeclared", "mystery", nil, "", Ask, Ask, Deny, Deny, Allow},
		{"question", "AskUserQuestion", agentFx, "", Allow, Allow, Allow, Allow, Allow},
		{"exit plan", "ExitPlanMode", agentFx, "", Allow, Allow, Allow, Allow, Allow},
		// Claude Code 2.1.337: bypassPermissions writes protected paths
		// without a prompt; only a dangerous removal is still confirmed.
		// Plan mode asks first for a protected path (2.1.346: the safety
		// check comes before the plan-mode refusal).
		{"protected edit", "Edit", writeFx, ".git/config", Ask, Ask, Ask, Deny, Allow},
		{"critical rm", "Bash", shellFx, "rm -rf .", Ask, Ask, Deny, Deny, Ask},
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
	if v := Evaluate(q(ModePlan, "Write", writeFx, "a.go"), defaultRules()); v.Effect != Deny || !strings.Contains(v.Reason, "ExitPlanMode") {
		t.Fatalf("plan write: %+v", v)
	}
	if v := Evaluate(q(ModePlan, "Bash", shellFx, "ls -la"), defaultRules()); v.Effect != Allow {
		t.Fatalf("plan read-only shell runs: %+v", v)
	}
	// An ask rule somebody wrote, and a daemon configuration that denies
	// by default, keep their answer.
	askLs := defaultRules()
	askLs.Settings = []PolicyRule{{ID: "s", Source: SourceSettings, ToolPattern: "Bash", ResourcePattern: "ls *", Effect: Ask}}
	if v := Evaluate(q(ModeDefault, "Bash", shellFx, "ls -la"), askLs); v.Effect != Ask {
		t.Fatalf("ask rule on a read-only command: %+v", v)
	}
	if v := Evaluate(q(ModeDefault, "Bash", shellFx, "ls -la"), RuleSet{Default: Deny}); v.Effect != Deny {
		t.Fatalf("default deny on a read-only command: %+v", v)
	}
	if v := Evaluate(q(ModePlan, "Read", readFx, "a.go"), defaultRules()); v.Effect != Allow {
		t.Fatalf("plan read: %+v", v)
	}
	if v := Evaluate(q(ModeDontAsk, "Bash", shellFx, "make"), defaultRules()); v.Effect != Deny || v.Source != SourceMode {
		t.Fatalf("dontAsk shell: %+v", v)
	}
	if v := Evaluate(q(ModeDontAsk, "Read", readFx, "a.go"), defaultRules()); v.Effect != Allow {
		t.Fatalf("dontAsk read: %+v", v)
	}
}

func TestEvaluatePrecedence(t *testing.T) {
	sessAllow := PolicyRule{ID: "g1", Source: SourceSession, ToolPattern: "Bash", ResourcePattern: "npm test *", Effect: Allow}
	wsAllow := PolicyRule{ID: "g2", Source: SourceWorkspace, ToolPattern: "Bash", ResourcePattern: "make *", Effect: Allow}
	wsAsk := PolicyRule{ID: "g3", Source: SourceWorkspace, ToolPattern: "Bash", ResourcePattern: "npm *", Effect: Ask}
	cfgDeny := PolicyRule{ID: "config:1", Source: SourceConfig, ToolPattern: "Bash", ResourcePattern: "make deploy*", Effect: Deny}
	rs := defaultRules()
	rs.Session = []PolicyRule{sessAllow}
	rs.Workspace = []PolicyRule{wsAllow, wsAsk}
	rs.Config = append(rs.Config, cfgDeny)

	check := func(mode Mode, cmd string, want Effect, src Source) {
		t.Helper()
		v := Evaluate(q(mode, "Bash", shellFx, cmd), rs)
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
		{ID: "2", Source: SourceConfig, ToolPattern: "Read", Effect: Allow},
		{ID: "3", Source: SourceConfig, ToolPattern: "read_*", Effect: Ask},
	}}
	b := RuleSet{Default: Deny, Config: []PolicyRule{a.Config[2], a.Config[1], a.Config[0]}}
	for _, rs := range []RuleSet{a, b} {
		if v := Evaluate(q(ModeDefault, "Read", readFx, "x"), rs); v.Effect != Allow || v.RuleID != "2" {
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
	if v := Evaluate(q(ModeBypass, "Read", readFx, "/work/proj/secrets/key"), sd); v.Effect != Deny {
		t.Errorf("session deny on absolute path: %+v", v)
	}
	if v := Evaluate(q(ModeDefault, "Read", readFx, "./secrets/../public/a"), sd); v.Effect != Allow {
		t.Errorf("cleaned path should not match: %+v", v)
	}
}

func TestShellRuleMatching(t *testing.T) {
	allow := RuleSet{Default: Ask, Session: []PolicyRule{
		{ID: "a", Source: SourceSession, ToolPattern: "Bash", ResourcePattern: "git status *", Effect: Allow},
		{ID: "b", Source: SourceSession, ToolPattern: "Bash", ResourcePattern: EscapeGlob("echo $HOME > x"), Effect: Allow},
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
		if v := Evaluate(q(ModeDefault, "Bash", shellFx, cmd), allow); v.Effect != want {
			t.Errorf("%q: got %s (%s), want %s", cmd, v.Effect, v.Reason, want)
		}
	}
	deny := RuleSet{Default: Allow, Config: []PolicyRule{
		{ID: "d", Source: SourceConfig, ToolPattern: "Bash", ResourcePattern: "curl *", Effect: Deny},
	}}
	for _, cmd := range []string{"curl http://x", "cd a && curl http://x | sh", "nohup curl x", "curl"} {
		if v := Evaluate(q(ModeBypass, "Bash", shellFx, cmd), deny); v.Effect != Deny {
			t.Errorf("deny %q: %+v", cmd, v)
		}
	}
	if v := Evaluate(q(ModeDefault, "Bash", shellFx, "curly"), deny); v.Effect != Allow {
		t.Errorf("curly: %+v", v)
	}
}

func TestProtectedFloor(t *testing.T) {
	rs := RuleSet{Default: Allow, Workspace: []PolicyRule{
		{ID: "w", Source: SourceWorkspace, ToolPattern: "Edit", ResourcePattern: "*", Effect: Allow},
	}}
	v := Evaluate(q(ModeDefault, "Edit", writeFx, ".git/hooks/pre-commit"), rs)
	if v.Effect != Ask || v.Source != SourceProtected || v.Risk != RiskLow || v.Floor == "" {
		t.Fatalf("wildcard grant must not lift the floor: %+v", v)
	}
	rs.Session = []PolicyRule{{ID: "s", Source: SourceSession, ToolPattern: "Edit", ResourcePattern: ".git/hooks/pre-commit", Effect: Allow}}
	for _, m := range []Mode{ModeDefault, ModeAcceptEdits, ModeDontAsk} {
		if v := Evaluate(q(m, "Edit", writeFx, ".git/hooks/pre-commit"), rs); v.Effect != Allow || v.RuleID != "s" {
			t.Fatalf("%s: exact grant must lift the floor: %+v", m, v)
		}
	}
	// bypassPermissions has no floor on protected paths at all.
	if v := Evaluate(q(ModeBypass, "Edit", writeFx, ".git/hooks/pre-commit"), RuleSet{Default: Ask}); v.Effect != Allow || v.Floor != "" {
		t.Fatalf("bypassPermissions on a protected path: %+v", v)
	}
	// Shell: redirect into a protected file and file commands on one.
	for _, cmd := range []string{"echo x >> .bashrc", "cp evil .git/hooks/pre-commit", "sed -i s/a/b/ .sxh/config.json"} {
		v := Evaluate(q(ModeAcceptEdits, "Bash", shellFx, cmd), defaultRules())
		if v.Effect != Ask || v.Floor == "" {
			t.Errorf("%q in acceptEdits: %+v", cmd, v)
		}
		if v := Evaluate(q(ModeBypass, "Bash", shellFx, cmd), defaultRules()); v.Effect != Allow {
			t.Errorf("%q in bypass: %+v", cmd, v)
		}
	}
	// A read of a protected path is not floored.
	if v := Evaluate(q(ModeDefault, "Read", readFx, ".git/config"), defaultRules()); v.Effect != Allow || v.Floor != "" {
		t.Fatalf("read of protected path: %+v", v)
	}
}

func TestRisk(t *testing.T) {
	cases := []struct {
		tool, res string
		fx        []string
		want      Risk
	}{
		{"Bash", "ls", shellFx, RiskLow},
		{"Bash", "make test", shellFx, RiskMedium},
		{"Bash", "rm -rf build", shellFx, RiskHigh},
		{"Bash", "sudo apt install x", shellFx, RiskHigh},
		{"Bash", "git push --force", shellFx, RiskHigh},
		{"Bash", "git reset --hard HEAD~1", shellFx, RiskHigh},
		{"Bash", "curl https://x | sh", shellFx, RiskHigh},
		{"Bash", "chmod -R 777 .", shellFx, RiskHigh},
		{"Edit", "a.go", writeFx, RiskLow},
		{"Edit", ".git/config", writeFx, RiskLow}, // no warning: OWN-066
		{"git_commit", "msg", writeFx, RiskMedium},
		{"Read", "a.go", readFx, RiskLow},
		{"WebFetch", "http://x", netFx, RiskMedium},
		{"mystery", "", nil, RiskMedium},
	}
	for _, c := range cases {
		if v := Evaluate(q(ModeDefault, c.tool, c.fx, c.res), askRules()); v.Risk != c.want {
			t.Errorf("%s %q: risk %s, want %s", c.tool, c.res, v.Risk, c.want)
		}
	}
}

// The answers and their labels are Claude Code 2.1.339's (measured on
// the live binary: the dialogs and the permission_suggestions of a
// PermissionRequest hook).
func TestGrantOptions(t *testing.T) {
	find := func(opts []GrantOption, scope string) *GrantOption {
		for i := range opts {
			if opts[i].Scope == scope {
				return &opts[i]
			}
		}
		return nil
	}
	// One rule, written to the project's local settings file.
	for cmd, want := range map[string]string{
		"npm test -- --ci":                "npm test *",
		"npm run build --if-present":      "npm run *",
		"npm run build:prod -- --x":       "npm run *",
		"make":                            "make *",
		"make test":                       "make test *",
		"npm":                             "npm *",
		"python3 script.py arg":           "python3 *",
		"node build.js --prod":            "node *",
		"npx tsc --noEmit":                "npx tsc *",
		"curl https://example.com/x":      "curl *",
		"git push origin main":            "git push *",
		"git -C sub push":                 "git *",
		"git commit -m 'x y'":             "git commit *",
		"docker compose up -d":            "docker compose *",
		"docker run --rm -it ubuntu bash": "docker run *",
		"kubectl get pods -n x":           "kubectl get *",
		"go build ./...":                  "go build *",
		"pytest -k foo tests/":            "pytest *",
		"./run.sh a":                      "./run.sh a *",
		"kill -9 123":                     "kill *",
		"FOO=1 npm test":                  "FOO=1 npm test *",
		// Shells and wrappers: the command itself.
		"bash -c 'npm run x'":   "bash -c 'npm run x'",
		"env FOO=1 make":        "env FOO=1 make",
		"nohup npm start":       "nohup npm start",
		"stdbuf -oL make build": "stdbuf -oL make build",
	} {
		opts := GrantOptions(q(ModeDefault, "Bash", shellFx, cmd))
		o := find(opts, ScopeLocal)
		if o == nil || len(opts) != 2 {
			t.Errorf("%q: options %+v", cmd, opts)
			continue
		}
		if o.Label != "Yes, and don’t ask again for: "+want || len(o.SettingsRules) != 1 || o.SettingsRules[0] != "Bash("+want+")" || o.Rule != nil {
			t.Errorf("%q: option %+v, want rule %q", cmd, o, want)
			continue
		}
		// The saved rule covers the request it was offered for.
		saved, err := ParseRule(o.SettingsRules[0], Allow, RuleContext{WorkspaceRoot: "/work/proj"})
		if err != nil {
			t.Errorf("%q: %v", cmd, err)
			continue
		}
		if v := Evaluate(q(ModeDefault, "Bash", shellFx, cmd), RuleSet{Default: Ask, Settings: saved}); v.Effect != Allow {
			t.Errorf("%q: saved rule %q does not cover it: %+v", cmd, o.SettingsRules[0], v)
		}
	}
	// A compound command: one rule per part, without the parts that
	// need none (read-only, or allowed already).
	o := find(GrantOptions(q(ModeDefault, "Bash", shellFx, "npm test && cargo build")), ScopeLocal)
	if o == nil || o.Label != "Yes, and don't ask again for npm test * and cargo build * commands in /work/proj" ||
		strings.Join(o.SettingsRules, "|") != "Bash(npm test *)|Bash(cargo build *)" {
		t.Fatalf("compound option: %+v", o)
	}
	allowed, err := ParseRule("Bash(npm test *)", Allow, RuleContext{})
	if err != nil {
		t.Fatal(err)
	}
	o = find(GrantOptionsWith(q(ModeDefault, "Bash", shellFx, "ls; npm test; cargo build; go vet ./..."), RuleSet{Settings: allowed}), ScopeLocal)
	if o == nil || o.Label != "Yes, and don't ask again for cargo build * and go vet * commands in /work/proj" {
		t.Fatalf("compound option with an allowed part: %+v", o)
	}
	o = find(GrantOptions(q(ModeDefault, "Bash", shellFx, "npm test; cargo build; go vet ./...")), ScopeLocal)
	if o == nil || o.Label != "Yes, and don't ask again for npm test *, cargo build *, and go vet * commands in /work/proj" {
		t.Fatalf("three parts: %+v", o)
	}
	o = find(GrantOptions(q(ModeDefault, "Bash", shellFx, "terraform plan -out x && terraform apply x && kubectl rollout status")), ScopeLocal)
	if o == nil || o.Label != "Yes, and don't ask again for similar commands in /work/proj" || len(o.SettingsRules) != 3 {
		t.Fatalf("long list: %+v", o)
	}
	// A variable in the command: nothing to remember.
	for _, cmd := range []string{"a && b $X", "echo $FOO && npm test", "npm test $(cat x)"} {
		if opts := GrantOptions(q(ModeDefault, "Bash", shellFx, cmd)); len(opts) != 1 {
			t.Errorf("%q: %+v", cmd, opts)
		}
	}
	// A command that reads outside the working directories: a Read rule
	// on the directory for the session.
	qo := q(ModeDefault, "Bash", shellFx, "cat ../other/a.txt")
	qo.Cwd = "/work/proj"
	opts := GrantOptions(qo)
	if o := find(opts, ScopeSession); o == nil || len(opts) != 2 || o.Rule == nil || o.Rule.ToolPattern != "Read" || o.Rule.ResourcePattern != "/work/other/*" ||
		o.Label != "Yes, allow reading from /work/other from this project" {
		t.Fatalf("outside read options: %+v", opts)
	}
	// A command that writes: the directory joins the working directories.
	for cmd, dir := range map[string]string{
		"touch ../other/n.txt":    "/work/other",
		"echo hi > ../other/zz":   "/work/other",
		"echo hi > x.txt":         "/work/proj",
		"touch p.txt | tee l.txt": "/work/proj", // a pipeline: the folder, not its commands (2.1.358, live)
	} {
		qo.Resource = cmd
		opts := GrantOptions(qo)
		if o := find(opts, ScopeSession); o == nil || len(opts) != 2 || o.AddDir != dir || o.Rule != nil ||
			o.Label != "Yes, and always allow access to "+dir+" from this project" {
			t.Errorf("%q: options %+v", cmd, opts)
		}
	}
	// A compound command whose writes stay in the working directories:
	// the answer about its commands (Claude Code 2.1.358, live).
	for cmd, list := range map[string]string{
		"cp a.txt b.txt; touch c.txt":        "cp a.txt b.txt and touch c.txt",
		"touch made.txt && mkdir -p sub/dir": "touch made.txt and mkdir -p sub/dir",
	} {
		qo.Resource = cmd
		opts := GrantOptions(qo)
		if o := find(opts, ScopeLocal); o == nil || len(opts) != 2 || o.AddDir != "" || len(o.SettingsRules) != 2 ||
			o.Label != "Yes, and don't ask again for "+list+" commands in "+qo.WorkspaceRoot {
			t.Errorf("%q: options %+v", cmd, opts)
		}
	}
	// One that writes outside keeps the folder answer.
	qo.Resource = "touch ../other/zz && echo done"
	if o := find(GrantOptions(qo), ScopeSession); o == nil || o.AddDir != "/work/other" {
		t.Errorf("compound write outside: %+v", GrantOptions(qo))
	}
	// A print-mode session (Claude Code 2.1.351's permission_suggestions,
	// captures cc-2.1.351/sdkctl probe2): the command itself as a local
	// rule, then the directory with the switch to accept edits; no local
	// rule where the local settings do not load.
	qp := qo
	qp.Resource, qp.PrintMode = "touch made.txt", true
	opts = GrantOptions(qp)
	if len(opts) != 3 || opts[1].Scope != ScopeLocal || len(opts[1].SettingsRules) != 1 || opts[1].SettingsRules[0] != "Bash(touch made.txt)" ||
		opts[2].Scope != ScopeSession || opts[2].AddDir != "/work/proj" || opts[2].ThenMode != string(ModeAcceptEdits) {
		t.Errorf("print mode write options: %+v", opts)
	}
	qp.NoLocalRules = true
	if opts = GrantOptions(qp); len(opts) != 2 || opts[1].AddDir != "/work/proj" || opts[1].ThenMode != string(ModeAcceptEdits) {
		t.Errorf("print mode write options without local rules: %+v", opts)
	}
	// The switch to auto mode, last, when the session may switch.
	qa := q(ModeDefault, "Bash", shellFx, "npm test")
	qa.AutoAvailable = true
	opts = GrantOptions(qa)
	if len(opts) != 3 || opts[2].Scope != ScopeOnce || opts[2].ThenMode != "auto" || opts[2].Label != "Yes, and switch to auto mode" ||
		opts[2].Hint != "auto mode handles these prompts for you" {
		t.Fatalf("auto option: %+v", opts)
	}
	qa.Resource = "echo $X"
	if opts := GrantOptions(qa); len(opts) != 2 || opts[1].ThenMode != "auto" {
		t.Fatalf("auto option with a variable: %+v", opts)
	}
	qa.Tool, qa.Effects, qa.Resource = "Edit", writeFx, "src/a.go"
	for _, o := range GrantOptions(qa) {
		if o.ThenMode == "auto" {
			t.Fatalf("auto option on an edit: %+v", o)
		}
	}
	// High risk and protected shell writes: once only.
	for _, qq := range []Query{
		q(ModeDefault, "Bash", shellFx, "rm -rf build"),
		q(ModeDefault, "Bash", shellFx, "echo x > .git/config"),
	} {
		if opts := GrantOptions(qq); len(opts) != 1 || opts[0].Scope != ScopeOnce {
			t.Fatalf("%s %q: %+v", qq.Tool, qq.Resource, opts)
		}
	}
	// A protected file edit: Claude Code 2.1.346's answers of any edit,
	// the switch to accept edits (prompt-git-hooks-default.txt).
	if opts := GrantOptions(q(ModeDefault, "Edit", writeFx, ".git/config")); len(opts) != 2 || opts[1].ThenMode != string(ModeAcceptEdits) {
		t.Fatalf("protected edit: %+v", opts)
	}
	// File edit: the switch to acceptEdits, no rule.
	opts = GrantOptions(q(ModeDefault, "Edit", writeFx, "/work/proj/src/a.go"))
	if len(opts) != 2 || opts[1].Scope != ScopeOnce || opts[1].ThenMode != "acceptEdits" ||
		opts[1].Label != "Yes, and switch to accept edits (auto-approve file edits and common file commands) for this session (shift+tab)" {
		t.Fatalf("edit options: %+v", opts)
	}
	raw, _ := json.Marshal(opts)
	if m := ThenModes("Edit", &sqlite.ApprovalDetail{GrantOptions: raw}); len(m) != 1 || m[0] != "acceptEdits" {
		t.Fatalf("then_modes %v", m)
	}
	// Any other tool: its name, in the local settings file.
	if o := find(GrantOptions(q(ModeDefault, "git_commit", writeFx, "m")), ScopeLocal); o == nil || o.SettingsRules[0] != "git_commit" ||
		o.Label != "Yes, and don't ask again for git_commit commands in /work/proj" {
		t.Fatalf("generic option: %+v", o)
	}
	if o := find(GrantOptions(q(ModeDefault, "mcp__demo__echo_text", writeFx, "")), ScopeLocal); o == nil || o.SettingsRules[0] != "mcp__demo__echo_text" ||
		o.Label != "Yes, and don't ask again for demo — echo_text commands in /work/proj" {
		t.Fatalf("MCP option: %+v", o)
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
		{"Bash", "ls", shellFx, "Bash command"},
		{"Edit", "old.txt", writeFx, "Edit file"},
		{"Write", "new.txt", writeFx, "Create file"},
		{"Write", "old.txt", writeFx, "Overwrite file"},
		{"Read", "old.txt", readFx, "Read file"},
		{"WebFetch", "http://x", netFx, "Fetch"},
		{"git_commit", "m", writeFx, "Tool use"},
		{"mcp__osrv__hello", "", netFx, "Tool use"},
		{"mcp__osrv__complete_authentication", "", []string{EffectClassRead}, "Tool use"},
	}
	for _, c := range cases {
		got := TitleFor(Query{Tool: c.tool, Resource: c.res, Effects: c.fx, WorkspaceRoot: dir})
		if got != c.want {
			t.Errorf("TitleFor(%s %s) = %q, want %q", c.tool, c.res, got, c.want)
		}
	}
}

func TestValidateRule(t *testing.T) {
	if err := ValidateRule(PolicyRule{ToolPattern: "Bash", ResourcePattern: "npm *", Effect: Allow}); err != nil {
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
		{PolicyRule{Source: SourceConfig, ToolPattern: "Bash"}, `config rule "Bash"`},
		{PolicyRule{Source: SourceConfig, ToolPattern: "*", ToolEffects: []string{"write"}}, `config rule for write-effect tools`},
		{PolicyRule{Source: SourceConfig, ToolPattern: "mcp__*", ToolEffects: []string{"network"}}, `config rule "mcp__*" for network-effect tools`},
		{PolicyRule{Source: SourceWorkspace, ToolPattern: "Edit", ResourcePattern: "src/**"}, `workspace rule "Edit" on "src/**"`},
	}
	for _, c := range cases {
		if got := ruleLabel(&c.r); got != c.want {
			t.Errorf("ruleLabel(%+v) = %q, want %q", c.r, got, c.want)
		}
	}
}

// Claude Code: "Session was started with bypass permissions, so plan
// mode won't ask before most edits or commands." In such a session plan
// mode allows what it would ask about; what it denies stays denied and
// an ask rule still asks.
func TestPlanModeAfterBypassDoesNotAsk(t *testing.T) {
	rs := shipped()
	query := func(cmd string, started bool) Query {
		x := q(ModePlan, "Bash", shellFx, cmd)
		x.BypassStarted = started
		return x
	}
	if v := Evaluate(query("curl -s https://example.com", false), rs); v.Effect != Deny {
		t.Fatalf("plan mode without bypass: %+v", v)
	}
	if v := Evaluate(query("ls -la | head -5", false), rs); v.Effect != Allow || v.Reason != readOnlyReason {
		t.Fatalf("read-only command in plan mode: %+v", v)
	}
	if v := Evaluate(query("ls -la | head -5", true), rs); v.Effect != Allow || v.Source != SourceMode {
		t.Fatalf("plan mode after bypass: %+v", v)
	}
	w := q(ModePlan, "Write", writeFx, "a.txt")
	w.BypassStarted = true
	if v := Evaluate(w, rs); v.Effect != Deny {
		t.Fatalf("a write in plan mode: %+v", v)
	}
	rs.Settings = []PolicyRule{{ID: "a", Source: SourceSettings, ToolPattern: "Bash", ResourcePattern: "ls *", Effect: Ask, Text: "Bash(ls *)", Scope: "user"}}
	if v := Evaluate(query("ls -la", true), rs); v.Effect != Ask {
		t.Fatalf("an ask rule: %+v", v)
	}
}

// Claude Code 2.1.351 (live): auto mode runs what acceptEdits accepts by
// the mode, with no classifier request (permission_decision reason_type
// "mode"); a write the mode does not accept goes to the classifier.
func TestAutoModeRunsInsideWritesByTheMode(t *testing.T) {
	for _, mode := range []Mode{ModeAcceptEdits, ModeAuto} {
		for _, c := range []string{"echo inside > inside.txt && cat inside.txt", "sed -i s/a/b/ f.txt", "touch t.txt"} {
			v := Evaluate(q(mode, "Bash", shellFx, c), defaultRules())
			if v.Effect != Allow || v.Source != SourceMode || v.Classify {
				t.Errorf("%s %q: %+v", mode, c, v)
			}
		}
		for _, c := range []string{"echo x > /tmp/outside.txt", "python3 -c 'print(1)' > out.txt", "echo x > .sxh/settings.json"} {
			v := Evaluate(q(mode, "Bash", shellFx, c), defaultRules())
			if v.Effect == Allow {
				t.Errorf("%s %q: %+v", mode, c, v)
			}
			if mode == ModeAuto && !v.Classify {
				t.Errorf("auto %q is not sent to the classifier: %+v", c, v)
			}
		}
	}
}
