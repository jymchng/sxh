package permissions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
)

// linkTree is a project w beside a folder out: links of the project that
// lead out of it, to a protected path, to a file that is not there and
// to each other (capture cc-2.1.354/paths).
func linkTree(t *testing.T) (w, out string) {
	t.Helper()
	base, _ := followPath(t.TempDir())
	w, out = filepath.Join(base, "w"), filepath.Join(base, "out")
	for _, d := range []string{"w/sub", "w/secret/deep", "w/.git/hooks", "w/.sxh/skills/x", "out/dir/e"} {
		if err := os.MkdirAll(filepath.Join(base, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"w/in.txt", "w/sub/s", "w/secret/s", "w/.git/config", "w/.sxh/skills/x/a.md", "out/target", "out/dir/f"} {
		if err := os.WriteFile(filepath.Join(base, f), []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{
		"link": out + "/target", "dlink": out + "/dir", "dang": out + "/none", "rel": "../out/target", "two": "link",
		"glink": ".git/config", "gdir": ".git", "inlink": "sub/s", "insub": "sub", "loop": "loop",
		"sl": "secret/s", "sdl": "secret", "sklink": ".sxh/skills", "../out/back": w,
	} {
		if err := os.Symlink(target, filepath.Join(w, link)); err != nil {
			t.Fatal(err)
		}
	}
	return w, out
}

func linkQuery(w, cmd string, mode Mode) Query {
	return Query{Tool: "Bash", Resource: cmd, Effects: []string{EffectClassShell}, Mode: mode, WorkspaceRoot: w, WorkingDirs: []string{w}, Home: "/home/u"}
}

func linkRules(t *testing.T, w string, effect Effect, rules ...string) RuleSet {
	t.Helper()
	rs := defaultRules()
	for _, r := range rules {
		p, err := ParseRule(r, effect, RuleContext{WorkspaceRoot: w, Home: "/home/u"})
		if err != nil {
			t.Fatal(err)
		}
		for i := range p {
			p[i].ID = r
		}
		rs.Settings = append(rs.Settings, p...)
	}
	return rs
}

func TestFileCommandsThroughLinksOutsideAsk(t *testing.T) {
	w, out := linkTree(t)
	for cmd, leads := range map[string][2]string{
		"touch link":               {"link", "target"},
		"cp in.txt link":           {"link", "target"},
		"cp in.txt dlink":          {"dlink", "dir"},
		"cp in.txt dlink/new":      {"dlink/new", "dir/new"},
		"cp in.txt dang":           {"dang", "none"},
		"touch rel":                {"rel", "target"},
		"touch two":                {"two", "target"},
		"touch " + w + "/link":     {"link", "target"},
		"mkdir -p dlink/a/b":       {"dlink/a/b", "dir/a/b"},
		"rm dlink/f":               {"dlink/f", "dir/f"},
		"rm -r dlink/":             {"dlink", "dir"},
		"rm link in.txt":           {"link", "target"},
		"rmdir dlink/e":            {"dlink/e", "dir/e"},
		"echo x > link":            {"link", "target"},
		"echo x >> dlink/f":        {"dlink/f", "dir/f"},
		"sed -i s/a/b/ link":       {"link", "target"},
		"sed -i -E s/a/b/ dlink/f": {"dlink/f", "dir/f"},
		"touch dlink/../zz":        {"dlink/../zz", "zz"},
		"timeout 5 touch link":     {"link", "target"},
		"ls && touch link":         {"link", "target"},
	} {
		want := w + "/" + leads[0] + " resolves through a symlink to " + out + "/" + leads[1] + ", which is outside the allowed working directories"
		for _, mode := range []Mode{ModeDefault, ModeAcceptEdits, ModeAuto} {
			for name, rs := range map[string]RuleSet{"no rule": defaultRules(), "bare rule": linkRules(t, w, Allow, "Bash"), "exact rule": linkRules(t, w, Allow, "Bash("+cmd+")")} {
				v := Evaluate(linkQuery(w, cmd, mode), rs)
				if v.Effect != Ask || v.Reason != want || v.Classify {
					t.Errorf("%s %s, %s: %+v", mode, cmd, name, v)
				}
			}
		}
		if v := Evaluate(linkQuery(w, cmd, ModeBypass), defaultRules()); v.Effect != Allow {
			t.Errorf("bypassPermissions %s: %+v", cmd, v)
		}
		if v := Evaluate(linkQuery(w, cmd, ModeDontAsk), linkRules(t, w, Allow, "Bash")); v.Effect != Deny {
			t.Errorf("dontAsk %s: %+v", cmd, v)
		}
	}
}

func TestFileCommandsThroughLinksClassified(t *testing.T) {
	w, _ := linkTree(t)
	for cmd, want := range map[string]string{
		"rm link":     w + "/link is a symbolic link; rm removes the link, not what it points to",
		"rm -r dlink": w + "/dlink is a symbolic link; rm removes the link, not what it points to",
		"rm glink":    w + "/glink is a symbolic link; rm removes the link, not what it points to",
		"cp link got": w + "/link resolves through a symlink to " + filepath.Dir(w) + "/out/target, which is outside the allowed working directories",
	} {
		if v := Evaluate(linkQuery(w, cmd, ModeAcceptEdits), defaultRules()); v.Effect != Ask || v.Reason != want {
			t.Errorf("%s: %+v", cmd, v)
		}
		if v := Evaluate(linkQuery(w, cmd, ModeAuto), defaultRules()); v.Effect != Ask || !v.Classify {
			t.Errorf("auto %s: %+v", cmd, v)
		}
	}
}

func TestFileCommandsThroughLinksToProtectedPaths(t *testing.T) {
	w, _ := linkTree(t)
	for _, cmd := range []string{"touch glink", "cp in.txt gdir/x", "echo x > glink", "sed -i s/a/b/ glink", "touch gdir/y"} {
		for _, mode := range []Mode{ModeDefault, ModeAcceptEdits, ModeAuto} {
			v := Evaluate(linkQuery(w, cmd, mode), linkRules(t, w, Allow, "Bash"))
			if v.Effect != Ask || v.Classify || !strings.Contains(v.Reason, "which is a sensitive file. "+w+"/g") {
				t.Errorf("%s %s: %+v", mode, cmd, v)
			}
		}
	}
	if v := Evaluate(linkQuery(w, "touch loop", ModeAcceptEdits), defaultRules()); v.Effect != Ask || !strings.HasPrefix(v.Reason, "Where "+w+"/loop leads on disk could not be determined") {
		t.Errorf("loop: %+v", v)
	}
}

// Ordinary commands still run without a question.
func TestFileCommandsInsideRunInAcceptEdits(t *testing.T) {
	w, out := linkTree(t)
	for _, cmd := range []string{
		"touch in.txt", "touch " + w + "/new", "cp in.txt sub", "cp in.txt inlink", "echo x > inlink", "touch insub/n",
		"rm inlink", "rm insub/s", "mkdir -p a/b", "rm -rf sub", "sed -i s/a/b/ inlink", "cp sklink/x/a.md got", "touch ./sub/x",
		"cat " + out + "/back/in.txt", "cat inlink", "ls insub",
	} {
		if v := Evaluate(linkQuery(w, cmd, ModeAcceptEdits), defaultRules()); v.Effect != Allow {
			t.Errorf("%s: %+v", cmd, v)
		}
	}
	for _, cmd := range []string{"touch sub/../f", "rm sub/*", "cp -r sub x", "touch -d now in.txt"} {
		if v := Evaluate(linkQuery(w, cmd, ModeAcceptEdits), defaultRules()); v.Effect != Ask {
			t.Errorf("%s: %+v", cmd, v)
		}
		if v := Evaluate(linkQuery(w, cmd, ModeAcceptEdits), linkRules(t, w, Allow, "Bash")); v.Effect != Allow {
			t.Errorf("%s with a rule: %+v", cmd, v)
		}
	}
	for _, cmd := range []string{"touch {link,x}", "touch a{b,c}", "touch 'p{a,b}'", "echo x > y{1..2}", "touch link; echo $X", "touch {link,x}; ls"} {
		for _, rs := range []RuleSet{defaultRules(), linkRules(t, w, Allow, "Bash(touch x)", "Bash(ls *)")} {
			if v := Evaluate(linkQuery(w, cmd, ModeAcceptEdits), rs); v.Effect != Ask {
				t.Errorf("%s: %+v", cmd, v)
			}
		}
	}
	// A project opened through a link, and an additional directory.
	q := linkQuery(out+"/back", "touch in.txt", ModeAcceptEdits)
	if v := Evaluate(q, defaultRules()); v.Effect != Allow {
		t.Errorf("project behind a link: %+v", v)
	}
	q = linkQuery(w, "touch link", ModeAcceptEdits)
	q.WorkingDirs = []string{w, out}
	if v := Evaluate(q, defaultRules()); v.Effect != Allow {
		t.Errorf("additional directory: %+v", v)
	}
}

// An option of cp asks under every rule but one on the whole tool.
func TestCpOptionsAskUnderCommandRules(t *testing.T) {
	w, _ := linkTree(t)
	for rule, want := range map[string]Effect{"Bash(cp:*)": Ask, "Bash(cp -r *)": Ask, "Bash(cp -r sub x)": Ask, "Bash": Allow} {
		v := Evaluate(linkQuery(w, "cp -r sub x", ModeDefault), linkRules(t, w, Allow, rule))
		if v.Effect != want || want == Ask && v.Reason != "With these options, the files cp changes can't be checked before it runs" {
			t.Errorf("%s: %+v", rule, v)
		}
	}
	if v := Evaluate(linkQuery(w, "cp in.txt x", ModeDefault), linkRules(t, w, Allow, "Bash(cp:*)")); v.Effect != Allow {
		t.Errorf("without options: %+v", v)
	}
	for _, cmd := range []string{"python3 -c 1 > link", "python3 -c 1 >> dlink/new"} {
		if v := Evaluate(linkQuery(w, cmd, ModeDefault), linkRules(t, w, Allow, "Bash")); v.Effect != Ask {
			t.Errorf("%s: %+v", cmd, v)
		}
	}
}

// A read is judged, and named, by the file it reaches.
func TestShellReadsThroughLinks(t *testing.T) {
	w, out := linkTree(t)
	where := "cat in '" + out + "/target' was blocked. For security, sxh may only concatenate files from the allowed working directories for this session: '" + w + "'."
	if v := Evaluate(linkQuery(w, "cat link", ModeAcceptEdits), defaultRules()); v.Effect != Ask || shellOutsideReason(linkQuery(w, "cat link", ModeAcceptEdits), defaultRules()) != where {
		t.Errorf("cat link: %+v", v)
	}
	if v := Evaluate(linkQuery(w, "cat loop", ModeAcceptEdits), defaultRules()); v.Effect != Ask {
		t.Errorf("cat loop: %+v", v)
	}
	for rule, want := range map[string]Effect{"Read(/" + out + "/**)": Allow, "Read(link)": Ask, "Edit(/" + out + "/**)": Ask, "Bash": Allow} {
		if v := Evaluate(linkQuery(w, "cat link", ModeAcceptEdits), linkRules(t, w, Allow, rule)); v.Effect != want {
			t.Errorf("cat link with %s: %+v", rule, v)
		}
	}
}

// Edit rules on the link and on its target lift the question; one alone
// does not.
func TestLinkLiftedByEditRules(t *testing.T) {
	w, out := linkTree(t)
	for _, c := range []struct {
		rules []string
		want  Effect
	}{
		{[]string{"Edit(/" + out + "/**)"}, Ask},
		{[]string{"Edit(link)"}, Ask},
		{[]string{"Read(/" + out + "/**)", "Read(link)"}, Ask},
		{[]string{"Edit(/" + out + "/**)", "Edit(link)"}, Allow},
	} {
		if v := Evaluate(linkQuery(w, "touch link", ModeAcceptEdits), linkRules(t, w, Allow, c.rules...)); v.Effect != c.want {
			t.Errorf("%v: %+v", c.rules, v)
		}
	}
}

func linkFileQuery(w, out, tool, p string, mode Mode) Query {
	real, _ := followPath(p)
	write := tool != "Read"
	fx := []string{EffectClassRead}
	if write {
		fx = []string{EffectClassWrite}
	}
	return Query{Tool: tool, Resource: p, Effects: fx, Mode: mode, WorkspaceRoot: w, WorkingDirs: []string{w}, Home: "/home/u",
		Path: &tools.PathInfo{Given: p, Abs: p, Real: real, Write: write, Outside: strings.HasPrefix(real, out)}}
}

func TestFileToolsThroughLinks(t *testing.T) {
	w, out := linkTree(t)
	through := "sxh requested permissions to write to " + w + "/dlink/new, but you haven't granted it yet. " +
		w + "/dlink/new resolves through a symlink to " + out + "/dir/new, which is outside the allowed working directories."
	for _, mode := range []Mode{ModeDefault, ModeAcceptEdits, ModeAuto} {
		for _, rules := range [][]string{nil, {"Edit"}} {
			v := Evaluate(linkFileQuery(w, out, "Write", w+"/dlink/new", mode), linkRules(t, w, Allow, rules...))
			if v.Effect != Ask || v.Reason != through || v.Classify {
				t.Errorf("%s %v: %+v", mode, rules, v)
			}
		}
	}
	both := linkRules(t, w, Allow, "Edit(/"+out+"/**)", "Edit(dlink/**)")
	for _, tool := range []string{"Write", "Read"} {
		if v := Evaluate(linkFileQuery(w, out, tool, w+"/dlink/new", ModeDefault), both); v.Effect != Allow {
			t.Errorf("%s with both rules: %+v", tool, v)
		}
	}
	if v := Evaluate(linkFileQuery(w, out, "Write", w+"/gdir/x", ModeAcceptEdits), defaultRules()); v.Effect != Ask || !strings.Contains(v.Reason, "sensitive file. "+w+"/gdir/x resolves through a symlink to "+w+"/.git/x.") {
		t.Errorf("protected: %+v", v)
	}
	if v := Evaluate(linkFileQuery(w, out, "Write", w+"/insub/n", ModeAcceptEdits), defaultRules()); v.Effect != Allow {
		t.Errorf("inside: %+v", v)
	}
	// The file itself is a link: refused in every mode.
	for link, target := range map[string]string{"link": out + "/target", "inlink": w + "/sub/s", "dang": out + "/none"} {
		for _, mode := range Modes() {
			v := Evaluate(linkFileQuery(w, out, "Edit", w+"/"+link, mode), linkRules(t, w, Allow, "Edit"))
			if v.Effect != Deny || v.Denial != "Refusing to write "+w+"/"+link+": it is a symbolic link. Write to the link's target path instead: "+target+"." {
				t.Errorf("%s %s: %+v", mode, link, v)
			}
		}
	}
}
