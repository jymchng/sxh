package permissions

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
)

// Paths outside the working directories (outside.go): asked in the
// modes where Claude Code asks, allowed in bypassPermissions, deny rules
// and protected paths kept, symlink landings checked.

var outDirs = []string{"/work/proj", "/srv/shared"}

func pathQ(tool, given, abs, real string, write, outside bool, mode Mode) Query {
	if real == "" {
		real = abs
	}
	fx := []string{EffectClassRead}
	if write {
		fx = []string{EffectClassWrite}
	}
	return Query{
		Tool: tool, Resource: given, Effects: fx, Mode: mode, WorkspaceRoot: "/work/proj", Home: "/home/u",
		WorkingDirs: outDirs,
		Path:        &tools.PathInfo{Given: given, Abs: abs, Real: real, Write: write, Outside: outside},
	}
}

// shipped is the shipped policy: writes and the shell ask, reads allowed
// by the default effect.
func shipped() RuleSet {
	return RuleSet{Default: Allow, Config: []PolicyRule{
		{ID: "config:0", Source: SourceConfig, ToolPattern: "Bash", Effect: Ask},
		{ID: "config:1", Source: SourceConfig, ToolPattern: "*", ToolEffects: []string{EffectClassWrite}, Effect: Ask},
	}}
}

func TestOutsideReadAsksInsideAllowed(t *testing.T) {
	in := pathQ("Read", "src/a.go", "/work/proj/src/a.go", "", false, false, ModeDefault)
	if v := Evaluate(in, shipped()); v.Effect != Allow {
		t.Fatalf("inside read = %+v", v)
	}
	extra := pathQ("Read", "/srv/shared/x", "/srv/shared/x", "", false, false, ModeDefault)
	if v := Evaluate(extra, shipped()); v.Effect != Allow {
		t.Fatalf("read in an additional root = %+v", v)
	}
	out := pathQ("Read", "/etc/hosts", "/etc/hosts", "", false, true, ModeDefault)
	v := Evaluate(out, shipped())
	if v.Effect != Ask || v.Source != SourceWorkingDirs {
		t.Fatalf("outside read = %+v, want ask (working_dirs)", v)
	}
	want := "sxh requested permissions to read from /etc/hosts, but you haven't granted it yet."
	if v.Reason != want {
		t.Fatalf("reason %q\nwant   %q", v.Reason, want)
	}
	for _, tool := range []string{"Glob", "Grep"} {
		q := pathQ(tool, "/etc", "/etc", "", false, true, ModeDefault)
		q.Resource = "*.conf"
		if v := Evaluate(q, shipped()); v.Effect != Ask {
			t.Fatalf("%s outside = %+v", tool, v)
		}
	}
}

func TestOutsideByMode(t *testing.T) {
	cases := []struct {
		mode  Mode
		write bool
		want  Effect
	}{
		{ModeDefault, false, Ask}, {ModeDefault, true, Ask},
		{ModeAcceptEdits, false, Ask}, {ModeAcceptEdits, true, Ask},
		{ModePlan, false, Ask}, {ModePlan, true, Deny},
		{ModeDontAsk, false, Deny}, {ModeDontAsk, true, Deny},
		{ModeBypass, false, Allow}, {ModeBypass, true, Allow},
	}
	for _, c := range cases {
		tool := "Read"
		if c.write {
			tool = "Write"
		}
		q := pathQ(tool, "/tmp/x.txt", "/tmp/x.txt", "", c.write, true, c.mode)
		if v := Evaluate(q, shipped()); v.Effect != c.want {
			t.Errorf("%s write=%v: %+v, want %s", c.mode, c.write, v, c.want)
		}
	}
	// acceptEdits still allows an edit inside.
	in := pathQ("Edit", "a.go", "/work/proj/a.go", "", true, false, ModeAcceptEdits)
	if v := Evaluate(in, shipped()); v.Effect != Allow {
		t.Fatalf("acceptEdits inside = %+v", v)
	}
	in.Path.Abs, in.Path.Real, in.Resource, in.Path.Given = "/srv/shared/a.go", "/srv/shared/a.go", "/srv/shared/a.go", "/srv/shared/a.go"
	if v := Evaluate(in, shipped()); v.Effect != Allow {
		t.Fatalf("acceptEdits in an additional root = %+v", v)
	}
}

func TestOutsideDenyRuleWins(t *testing.T) {
	rs := shipped()
	rs.Settings = mustParse(t, "Read(//etc/**)", Deny)
	for _, mode := range []Mode{ModeDefault, ModeBypass} {
		q := pathQ("Read", "/etc/shadow", "/etc/shadow", "", false, true, mode)
		if v := Evaluate(q, rs); v.Effect != Deny {
			t.Fatalf("%s: %+v, want deny", mode, v)
		}
	}
	// The deny rule also covers a search below /etc.
	q := pathQ("Grep", "/etc/ssl", "/etc/ssl", "", false, true, ModeBypass)
	q.Resource = "PRIVATE KEY"
	if v := Evaluate(q, rs); v.Effect != Deny {
		t.Fatalf("search below a denied directory = %+v", v)
	}
	// ... and a link inside the workspace that lands in /etc.
	link := pathQ("Read", "notes", "/work/proj/notes", "/etc/shadow", false, true, ModeBypass)
	if v := Evaluate(link, rs); v.Effect != Deny {
		t.Fatalf("link into a denied directory = %+v", v)
	}
}

func TestOutsideSymlinkEscapeAsks(t *testing.T) {
	q := pathQ("Read", "notes", "/work/proj/notes", "/home/u/secret", false, true, ModeDefault)
	v := Evaluate(q, shipped())
	if v.Effect != Ask || v.Reason != "sxh requested permissions to read from /work/proj/notes, but you haven't granted it yet. /work/proj/notes resolves through a symlink to /home/u/secret, which is outside the allowed working directories." {
		t.Fatalf("symlink escape = %+v", v)
	}
	// A grant for the workspace does not cover where the link lands.
	rs := shipped()
	rs.Session = []PolicyRule{{ID: "g1", Source: SourceSession, ToolPattern: "Read", ResourcePattern: "notes", Effect: Allow}}
	if v := Evaluate(q, rs); v.Effect != Ask {
		t.Fatalf("grant on the link name = %+v, want ask", v)
	}
	// A write through such a link to a protected file asks even in
	// acceptEdits; bypassPermissions runs it, as Claude Code's does.
	w := pathQ("Write", "rc", "/work/proj/rc", "/home/u/.bashrc", true, true, ModeAcceptEdits)
	if v := Evaluate(w, shipped()); v.Effect != Ask || v.Floor == "" {
		t.Fatalf("write through a link to .bashrc = %+v", v)
	}
	w.Mode = ModeBypass
	if v := Evaluate(w, shipped()); v.Effect != Allow {
		t.Fatalf("write through a link to .bashrc in bypass = %+v", v)
	}
	if opts := GrantOptions(q); len(opts) != 1 {
		t.Fatalf("a link escape is approved once only: %+v", opts)
	}
}

func TestOutsideAllowRules(t *testing.T) {
	q := pathQ("Read", "/srv/data/a.csv", "/srv/data/a.csv", "", false, true, ModeDefault)
	// The grant offered for the directory lifts the prompt.
	opts := GrantOptions(q)
	if len(opts) != 2 || opts[1].Scope != ScopeSession || opts[1].Rule == nil || opts[1].Rule.ResourcePattern != "/srv/data/*" ||
		opts[1].Label != "Yes, allow reading from /srv/data during this session" {
		t.Fatalf("options %+v", opts)
	}
	rs := shipped()
	rs.Session = []PolicyRule{{ID: "g1", Source: SourceSession, ToolPattern: "Read", ResourcePattern: opts[1].Rule.ResourcePattern, Effect: Allow}}
	if v := Evaluate(q, rs); v.Effect != Allow || v.RuleID != "g1" {
		t.Fatalf("directory grant = %+v", v)
	}
	// The grant matches a relative spelling of the same file.
	rel := q
	rel.Resource, rel.Path = "../../srv/data/a.csv", &tools.PathInfo{Given: "../../srv/data/a.csv", Abs: "/srv/data/a.csv", Real: "/srv/data/a.csv", Outside: true}
	if v := Evaluate(rel, rs); v.Effect != Allow {
		t.Fatalf("relative spelling = %+v", v)
	}
	// A settings Read(//srv/data/**) rule lifts it too, and so does a bare Read.
	for _, text := range []string{"Read(//srv/data/**)", "Read"} {
		rs := shipped()
		rs.Settings = mustParse(t, text, Allow)
		if v := Evaluate(q, rs); v.Effect != Allow {
			t.Fatalf("%s = %+v", text, v)
		}
	}
	// A tool-wide session grant (given for an edit inside) does not.
	w := pathQ("Edit", "/etc/hosts", "/etc/hosts", "", true, true, ModeDefault)
	rs = shipped()
	rs.Session = []PolicyRule{{ID: "g2", Source: SourceSession, ToolPattern: "Edit", Effect: Allow}}
	if v := Evaluate(w, rs); v.Effect != Ask || !strings.HasPrefix(v.Reason, "sxh requested permissions to write to /etc/hosts") {
		t.Fatalf("tool-wide grant outside = %+v", v)
	}
	// A search outside is approved once (its resource is the query).
	s := pathQ("Grep", "/etc", "/etc", "", false, true, ModeDefault)
	s.Resource = "needle"
	if opts := GrantOptions(s); len(opts) != 1 {
		t.Fatalf("search options %+v", opts)
	}
}

func TestOutsideInternalSessionFile(t *testing.T) {
	q := pathQ("Read", "/var/lib/sxh/output/ses_1/x.txt", "/var/lib/sxh/output/ses_1/x.txt", "", false, false, ModeDefault)
	q.Path.Internal = true
	if v := Evaluate(q, shipped()); v.Effect != Allow {
		t.Fatalf("session file = %+v", v)
	}
}

func TestOutsideProtectedRelativeToRoot(t *testing.T) {
	// The components of the workspace root itself do not make a path
	// protected; those below it do.
	q := Query{Tool: "Write", Resource: "/home/u/.claude/worktrees/w/a.go", Effects: []string{EffectClassWrite},
		Mode: ModeBypass, WorkspaceRoot: "/home/u/.claude/worktrees/w"}
	if v := Evaluate(q, shipped()); v.Effect != Allow {
		t.Fatalf("absolute path inside a root under .claude = %+v", v)
	}
	q.Resource = "/home/u/.claude/worktrees/w/.git/config"
	if v := Evaluate(q, shipped()); v.Effect != Allow {
		t.Fatalf(".git below the root in bypass = %+v", v)
	}
	q.Mode = ModeAcceptEdits
	if v := Evaluate(q, shipped()); v.Effect != Ask || v.Floor == "" {
		t.Fatalf(".git below the root = %+v", v)
	}
}

func TestShellOutsidePath(t *testing.T) {
	dirs := []string{"/work/proj"}
	for cmd, want := range map[string]string{
		"cat /etc/passwd":             "/etc/passwd",
		"ls -la /work/proj/src":       "",
		"cat README.md":               "",
		"grep -rn /etc/x src":         "",
		"grep -rn foo /etc":           "/etc",
		"cp a.txt ~/backup/":          "/home/u/backup",
		"echo hi > /tmp/out":          "/tmp/out",
		"ls 2>/dev/null":              "",
		"sed -n 1p --file=/etc/s.sed": "/etc/s.sed",
		"python /opt/x.py":            "",
		// Relative arguments are taken from the shell's directory.
		"cat ../../x.py":            "/x.py",
		"cat ../proj/a.txt":         "",
		"cat sub/../../other/a":     "/work/other/a",
		"wc -l < ../o.txt":          "/work/o.txt",
		"echo hi >> ../o.txt":       "/work/o.txt",
		"cat ../out/*.txt":          "/work/out",
		"cat $HOME/x":               "/home/u/x",
		"env cat ../o.txt":          "/work/o.txt",
		"nohup cat ../o.txt":        "/work/o.txt",
		"grep -f ../pats a.txt":     "/work/pats",
		"cd sub && cat ../a.txt":    "",
		"cd .. && cat a.txt":        "/work",
		"cd sub && cat ../../a.txt": "/work/a.txt",
		"stdbuf -oL cat ../o.txt":   "/work/o.txt",
		"find . | xargs cat ../o":   "/work/o",
		// Claude Code 2.1.339 does not check these commands' paths.
		"du ../out":            "",
		"tree ../out":          "",
		"chmod 600 ../out/o":   "",
		"git -C ../out status": "",
		"less ../out/o":        "",
	} {
		if got, _ := ShellOutsidePath(cmd, dirs, "/home/u", "/work/proj"); got != want {
			t.Errorf("%q: %q, want %q", cmd, got, want)
		}
	}
	rs := shipped()
	rs.Session = []PolicyRule{{ID: "g", Source: SourceSession, ToolPattern: "Bash", ResourcePattern: "cat *", Effect: Allow}}
	q := Query{Tool: "Bash", Resource: "cat /etc/passwd", Effects: []string{EffectClassShell}, Mode: ModeDefault,
		WorkspaceRoot: "/work/proj", WorkingDirs: dirs}
	v := Evaluate(q, rs)
	want := "cat in '/etc/passwd' was blocked. For security, sxh may only concatenate files from the allowed working directories for this session: '/work/proj'."
	if v.Effect != Ask || v.Reason != want {
		t.Fatalf("grant over an outside path = %+v", v)
	}
	q.Resource = "cat src/a.go"
	if v := Evaluate(q, rs); v.Effect != Allow {
		t.Fatalf("inside = %+v", v)
	}
	q.Resource, q.Mode = "cat /etc/passwd", ModeBypass
	if v := Evaluate(q, rs); v.Effect != Allow {
		t.Fatalf("bypass = %+v", v)
	}
	q.Resource, q.Mode = "mkdir build && cat /etc/passwd", ModeAcceptEdits
	if v := Evaluate(q, shipped()); v.Effect != Ask {
		t.Fatalf("acceptEdits with an outside read = %+v", v)
	}
}

// The reasons are Claude Code 2.1.339's, measured on the live binary
// (headless refusals): reads "were blocked" with the command's verb,
// writes and output redirections "need approval", and the working
// directories are listed in quotes.
func TestShellOutsideReasons(t *testing.T) {
	dirs := []string{"/work/proj", "/work/extra"}
	q := Query{Tool: "Bash", Effects: []string{EffectClassShell}, Mode: ModeDefault,
		WorkspaceRoot: "/work/proj", WorkingDirs: dirs, Home: "/home/u", Cwd: "/work/proj/sub"}
	listed := "'/work/proj', '/work/extra'"
	for cmd, want := range map[string]string{
		"cat ../../o.txt":       "cat in '/work/o.txt' was blocked. For security, sxh may only concatenate files from the allowed working directories for this session: " + listed + ".",
		"ls ~":                  "ls in '/home/u' was blocked. For security, sxh may only list files in the allowed working directories for this session: " + listed + ".",
		"sed -n 1p ../../o.txt": "sed in '/work/o.txt' was blocked. For security, sxh may only edit files in the allowed working directories for this session: " + listed + ".",
		"sed -i s/a/b/ /o.txt":  "sed in '/o.txt' needs approval. The path is outside the working directories for this session (" + listed + "). Allowing runs the command as written.",
		"touch ../../zz":        "touch in '/work/zz' needs approval. The path is outside the working directories for this session (" + listed + "). Allowing runs the command as written.",
		"wc -l < /etc/hosts":    "Input redirection from '/etc/hosts' was blocked. For security, sxh may only read files in the allowed working directories for this session: " + listed + ".",
		"echo hi > ../../zz":    "Output redirection to '/work/zz' needs approval. The path is outside the working directories for this session (" + listed + "). Allowing runs the command as written.",
		"cat ../a.txt":          "",
		"cat ../../extra/e.txt": "",
	} {
		q.Resource = cmd
		if got := shellOutsideReason(q, RuleSet{}); got != want {
			t.Errorf("%q:\n got %q\nwant %q", cmd, got, want)
		}
	}
	// A Read rule naming the directory covers a read command there, not
	// a write.
	rs := RuleSet{Session: []PolicyRule{{ID: "g", Source: SourceSession, ToolPattern: "Read", ResourcePattern: "/work/out/*", Effect: Allow}}}
	q.Resource = "cat /work/out/o.txt"
	if got := shellOutsideReason(q, rs); got != "" {
		t.Errorf("read under a Read rule: %q", got)
	}
	q.Resource = "touch /work/out/o.txt"
	if got := shellOutsideReason(q, rs); got == "" {
		t.Error("a Read rule must not cover a write")
	}
}

// A rule on the whole shell tool covers commands naming outside paths
// (Claude Code: a bare Bash allow rule).
func TestShellOutsideToolWideRule(t *testing.T) {
	rs := RuleSet{Default: Ask, Config: []PolicyRule{{ID: "config:0", Source: SourceConfig, ToolPattern: "Bash", Effect: Allow}}}
	q := Query{Tool: "Bash", Resource: "cd / && ls", Effects: []string{EffectClassShell}, Mode: ModeDefault, WorkspaceRoot: "/work/proj"}
	if v := Evaluate(q, rs); v.Effect != Allow {
		t.Fatalf("tool-wide allow = %+v", v)
	}
	rs.Default, rs.Config = Allow, nil
	if v := Evaluate(q, rs); v.Effect != Ask {
		t.Fatalf("default allow = %+v", v)
	}
}

// An edit outside is medium risk; the switch to acceptEdits comes with
// the directory, as one session answer (Claude Code 2.1.339's "Yes, and
// switch to accept edits …; Yes, and always allow access to <dir> for
// this session (shift+tab)"), not as a plain then_mode.
func TestOutsideWriteRiskAndThenModes(t *testing.T) {
	q := pathQ("Write", "/tmp/x", "/tmp/x", "", true, true, ModeDefault)
	v := Evaluate(q, shipped())
	if v.Risk != RiskMedium {
		t.Fatalf("risk %s", v.Risk)
	}
	d := promptDetail("a1", q, v, RuleSet{}, nil)
	if m := ThenModes("Write", d); len(m) != 0 {
		t.Fatalf("then_modes %v", m)
	}
	o := offeredOption(d, ScopeSession)
	want := "Yes, and switch to accept edits (auto-approve file edits and common file commands) for this session; Yes, and always allow access to /tmp for this session (shift+tab)"
	if o == nil || o.AddDir != "/tmp" || o.ThenMode != string(ModeAcceptEdits) || o.Rule != nil || o.Label != want {
		t.Fatalf("outside write option %+v", o)
	}
	// In acceptEdits only the directory is offered.
	qa := pathQ("Write", "/tmp/x", "/tmp/x", "", true, true, ModeAcceptEdits)
	if opts := GrantOptions(qa); len(opts) != 2 || opts[1].ThenMode != "" || opts[1].AddDir != "/tmp" ||
		opts[1].Label != "Yes, and always allow access to /tmp for this session (shift+tab)" {
		t.Fatalf("acceptEdits outside write options %+v", opts)
	}
	in := pathQ("Write", "x", "/work/proj/x", "", true, false, ModeDefault)
	if m := ThenModes("Write", promptDetail("a2", in, Evaluate(in, shipped()), RuleSet{}, nil)); len(m) != 1 {
		t.Fatalf("inside then_modes %v", m)
	}
}

// A command that writes inside the working directories names its path
// (Claude Code 2.1.339's reason when it asks).
func TestShellInsideWriteReason(t *testing.T) {
	q := Query{Tool: "Bash", Effects: []string{EffectClassShell}, Mode: ModeDefault,
		WorkspaceRoot: "/work/proj", WorkingDirs: []string{"/work/proj"}, Home: "/home/u", Cwd: "/work/proj"}
	for cmd, want := range map[string]string{
		"touch a.txt && echo created":      "touch in '/work/proj/a.txt' needs approval. The path is inside the working directories for this session ('/work/proj'), and sxh asks before a shell command creates, changes or removes files there.",
		"rm -rf build":                     "rm in '/work/proj/build' needs approval. The path is inside the working directories for this session ('/work/proj'), and sxh asks before a shell command creates, changes or removes files there.",
		"echo hi > out.txt && cat out.txt": "Output redirection to '/work/proj/out.txt' needs approval. The path is inside the working directories for this session ('/work/proj'), and sxh asks before a shell command creates, changes or removes files there.",
		"echo hi > /dev/null":              "",
		"cat a.txt":                        "",
		"touch /elsewhere/x":               "",
		"make deploy":                      "",
	} {
		q.Resource = cmd
		if got := shellInsideWriteReason(q); got != want {
			t.Errorf("%q:\n got %q\nwant %q", cmd, got, want)
		}
	}
}

// A refusal without a prompt names the path a command would write
// outside the working directories (Claude Code 2.1.351 -p, live:
// docs/cc-parity/captures/cc-2.1.351/sandbox/print, sbx10 pure).
func TestAskMessageNamesOutsideWrite(t *testing.T) {
	q := Query{Tool: "Bash", Effects: []string{EffectClassShell}, Mode: ModeDefault, PrintMode: true,
		WorkspaceRoot: "/work/proj", WorkingDirs: []string{"/work/proj"}, Home: "/home/u", Cwd: "/work/proj"}
	for cmd, want := range map[string]string{
		"touch /elsewhere/x":             "touch in '/elsewhere/x' needs approval. The path is outside the working directories for this session ('/work/proj'). Allowing runs the command as written.",
		"echo hi > /elsewhere/x":         "Output redirection to '/elsewhere/x' needs approval. The path is outside the working directories for this session ('/work/proj'). Allowing runs the command as written.",
		"touch a.txt":                    "touch in '/work/proj/a.txt' needs approval. The path is inside the working directories for this session ('/work/proj'), and sxh asks before a shell command creates, changes or removes files there.",
		"make deploy":                    "This command requires approval", // 2.1.358; the generic sentence before
		"make -C /elsewhere/proj":        "This command requires approval",
		"touch /elsewhere/x; echo rc=$?": VariableReason,
		"echo rc=$?":                     VariableReason,
	} {
		q.Resource = cmd
		if got := askMessage(q, Verdict{Effect: Ask, Reason: "default policy"}); got != want {
			t.Errorf("%q:\n got %q\nwant %q", cmd, got, want)
		}
	}
}

// OWN-122: what Claude Code 2.1.358's print mode tells the model about
// a refused shell command and a refused Write or Edit (live, parity
// runs oddkinds/* and oddsettings/ask-bash, 2026-12-29).
func TestPrintModeRefusalWords358(t *testing.T) {
	q := Query{Tool: "Bash", Effects: []string{EffectClassShell}, Mode: ModeDefault, PrintMode: true,
		WorkspaceRoot: "/work/proj", WorkingDirs: []string{"/work/proj"}, Home: "/home/u", Cwd: "/work/proj"}
	multi := "This Bash command contains multiple operations. The following part requires approval: "
	for cmd, want := range map[string]string{
		"env":                   "This command requires approval",
		"exit 3":                "This command requires approval",
		"python3 -c 'print(1)'": "This command requires approval",
		"FOO=1 echo x":          "This command requires approval",
		"nosuchcommand-xyz":     "This command requires approval",
		"make deploy":           "This command requires approval",
		"echo two; exit 3":      multi + "exit 3",
		"ll notes.txt | wc -l":  multi + "ll notes.txt",
		"tty; test -t 0 && echo in-tty; echo end": multi + "tty",
		"wait; echo waited":                       multi + "wait",
		"yes | head -c 100 | wc -c":               multi + "yes",
		"ulimit -n; umask":                        "This Bash command contains multiple operations. The following parts require approval: ulimit -n, umask",
		// A here-document's lines are not named as operations.
		"cat <<'EOF'\nheredoc $HOME\nEOF": "This command requires approval",
		"true; (exit 7)":                  "A group of commands in parentheses or braces can't be checked before it runs",
		`echo "$(date)"`:                  "Quoted text in this command can't be checked before it runs",
	} {
		q.Resource = cmd
		if got := askMessage(q, Verdict{Effect: Ask, Reason: "default policy"}); got != want {
			t.Errorf("%q:\n got %q\nwant %q", cmd, got, want)
		}
	}
	// Under an ask rule: every operation is named; one operation gets
	// the generic sentence, a variable in it or not.
	rule := Verdict{Effect: Ask, Reason: "Rule Bash from user settings says to ask.\n/permissions to update rules"}
	for cmd, want := range map[string]string{
		"ls /tmp >/dev/null && echo listed": "This Bash command contains multiple operations. The following parts require approval: ls /tmp, echo listed",
		"echo ${FOO:-unset} one":            "sxh requested permissions to use Bash, but you haven't granted it yet.",
	} {
		q.Resource = cmd
		if got := askMessage(q, rule); got != want {
			t.Errorf("ask rule, %q:\n got %q\nwant %q", cmd, got, want)
		}
	}
	// A background job among several operations.
	for cmd, want := range map[string]string{
		"echo a | cat &":             multi + "cat &",
		"sleep 0.1 & echo a | wc -l": multi + "sleep 0.1 & echo a",
		// A background job with no pipe keeps its own question (oddbg).
		"echo a && echo b &":              backgroundText,
		"sleep 0.1 &\necho next":          backgroundText,
		"sleep 0.1 & sleep 0.1; echo end": backgroundText,
	} {
		q.Resource = cmd
		if got := askMessage(q, Verdict{Effect: Ask, Reason: backgroundText}); got != want {
			t.Errorf("background, %q:\n got %q\nwant %q", cmd, got, want)
		}
	}
	// Outside print mode the question stays the generic one.
	q.PrintMode, q.Resource = false, "make deploy"
	if got := askMessage(q, Verdict{Effect: Ask, Reason: "default policy"}); got != "sxh requested permissions to use Bash, but you haven't granted it yet." {
		t.Errorf("not print mode: %q", got)
	}
	// Write and Edit name the file, both as a write.
	for _, tool := range []string{"Write", "Edit"} {
		w := Query{Tool: tool, Resource: "new.txt", Mode: ModeDefault, PrintMode: true, Path: &tools.PathInfo{Given: "new.txt", Abs: "/work/proj/new.txt", Write: true}}
		if got := askMessage(w, Verdict{Effect: Ask, Reason: "default policy"}); got != "sxh requested permissions to write to /work/proj/new.txt, but you haven't granted it yet." {
			t.Errorf("%s: %q", tool, got)
		}
	}
}
