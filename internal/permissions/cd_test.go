package permissions

import "testing"

func cdRule(text string, e Effect, scope string) PolicyRule {
	rs, err := ParseRule(text, e, RuleContext{WorkspaceRoot: "/w/proj", Home: "/home/u"})
	if err != nil || len(rs) == 0 {
		panic(text)
	}
	rs[0].Scope = scope
	return rs[0]
}

// CMD-41: Claude Code 2.1.337's Cd rules (D7l).
func TestCheckCd(t *testing.T) {
	c := CdContext{WorkspaceRoot: "/w/proj", Cwd: "/w/proj", Home: "/home/u"}
	check := func(dir string, rules ...PolicyRule) CdCheck { return CheckCd(dir, dir, rules, c) }

	if got := check("/anywhere"); got.Result != CdAllowed {
		t.Fatalf("no rules: %+v", got)
	}
	// A rule of another tool is not a Cd rule.
	if got := check("/anywhere", cdRule("Read(//anywhere/**)", Deny, "user")); got.Result != CdAllowed {
		t.Fatalf("Read rule: %+v", got)
	}
	// A bare deny turns /cd off.
	off := check("/anywhere", cdRule("Cd", Deny, "user"))
	if off.Result != CdBlockedByRule {
		t.Fatalf("bare deny: %+v", off)
	}
	if got, want := CdRefusal("/anywhere", off), "Can't move to /anywhere — /cd is turned off by the Cd rule in user settings. Update the rule in /permissions to move between directories again."; got != want {
		t.Fatalf("text %q", got)
	}
	// A deny pattern excludes what it matches: "*" is one segment.
	deny := cdRule("Cd(~/secret/*)", Deny, "project")
	if got := check("/home/u/secret/a", deny); got.Result != CdBlockedByRule {
		t.Fatalf("one segment: %+v", got)
	}
	for _, dir := range []string{"/home/u/secret", "/home/u/secret/a/b", "/home/u/code"} {
		if got := check(dir, deny); got.Result != CdAllowed {
			t.Fatalf("%s: %+v", dir, got)
		}
	}
	ex := check("/home/u/secret/a", deny)
	if got, want := CdRefusal("~/secret/a", ex), "Can't move to ~/secret/a — it's excluded by the Cd(~/secret/*) rule in shared project settings. Pick a directory outside that rule, or update it in /permissions."; got != want {
		t.Fatalf("text %q", got)
	}
	// "/**" is the folder and everything below; case is ignored.
	deep := cdRule("Cd(~/Secret/**)", Deny, "user")
	for _, dir := range []string{"/home/u/secret", "/home/u/secret/a/b"} {
		if got := check(dir, deep); got.Result != CdBlockedByRule {
			t.Fatalf("%s: %+v", dir, got)
		}
	}
	// Any allow rule makes an allowlist.
	allow := []PolicyRule{cdRule("Cd(~/code/**)", Allow, "user"), cdRule("Cd(//srv/*)", Allow, "user")}
	for _, dir := range []string{"/home/u/code", "/home/u/code/x/y", "/srv/app"} {
		if got := check(dir, allow...); got.Result != CdAllowed {
			t.Fatalf("%s: %+v", dir, got)
		}
	}
	out := check("/srv/app/deep", allow...)
	if out.Result != CdOutsideAllowed {
		t.Fatalf("outside: %+v", out)
	}
	if got, want := CdRefusal("/srv/app/deep", out), "Can't move to /srv/app/deep — /cd is limited to directories matching ~/code/**, //srv/*. Pick a matching directory, or add a Cd rule in /permissions."; got != want {
		t.Fatalf("text %q", got)
	}
	// A bare allow rule allows every directory; a deny still wins.
	if got := check("/x", cdRule("Cd", Allow, "user"), allow[0]); got.Result != CdAllowed {
		t.Fatalf("bare allow: %+v", got)
	}
	if got := check("/home/u/code/x", allow[0], cdRule("Cd(~/code/x)", Deny, "local")); got.Result != CdBlockedByRule {
		t.Fatalf("deny over allow: %+v", got)
	}
	// "/x" is rooted at the workspace, a bare pattern at the working
	// directory; ask rules and rules not in effect do not apply.
	if got := check("/w/proj/vendor", cdRule("Cd(/vendor)", Deny, "project")); got.Result != CdBlockedByRule {
		t.Fatalf("workspace-rooted: %+v", got)
	}
	// In user settings "/x" is rooted at the folder of the settings file.
	user := cdRule("Cd(/skills)", Deny, "user")
	user.File = "/home/u/.sxh/settings.json"
	if got := check("/home/u/.sxh/skills", user); got.Result != CdBlockedByRule {
		t.Fatalf("user-settings-rooted: %+v", got)
	}
	if got := check("/w/proj/skills", user); got.Result != CdAllowed {
		t.Fatalf("user-settings rule matched the workspace: %+v", got)
	}
	if got := check("/w/proj/a/b", cdRule("Cd(a/**)", Deny, "project")); got.Result != CdBlockedByRule {
		t.Fatalf("relative: %+v", got)
	}
	if got := check("/elsewhere/a", cdRule("Cd(a/**)", Deny, "project")); got.Result != CdAllowed {
		t.Fatalf("relative outside: %+v", got)
	}
	ask := cdRule("Cd", Ask, "user")
	ignored := cdRule("Cd", Deny, "user")
	ignored.NotInEffect = true
	if got := check("/x", ask, ignored); got.Result != CdAllowed {
		t.Fatalf("ask / not in effect: %+v", got)
	}
	// A deny pattern also covers the path as the user spelled it (a
	// symlink into an excluded folder).
	if got := CheckCd("/home/u/secret/link", "/data/real", []PolicyRule{deny}, c); got.Result != CdBlockedByRule {
		t.Fatalf("requested spelling: %+v", got)
	}
	if got := CheckCd("/home/u/code/link", "/data/real", allow, c); got.Result != CdOutsideAllowed {
		t.Fatalf("allow uses the resolved path: %+v", got)
	}
}
