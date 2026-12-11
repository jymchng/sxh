package permissions

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
)

// AUTH-08 (security review 2026-12-11): the files of the stored API keys
// are never read or written by a file tool, in any mode, whatever the
// rules and the "reads outside" answer say; a search through their
// folder and a command that names them or asks the Keychain or the
// secret service for sxh's items always ask, bypassPermissions
// included.
func TestStoredKeysClosedToTools(t *testing.T) {
	base := t.TempDir()
	home, work := filepath.Join(base, "home"), filepath.Join(base, "work")
	dir := filepath.Join(home, ".sxh")
	for _, d := range []string{dir, work} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	creds, meta := filepath.Join(dir, "credentials.json"), filepath.Join(dir, "credentials-meta.json")
	if err := os.WriteFile(creds, []byte(`{"apiKeys":{"gw":"sk-test-x"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	st := NewDaemonState(nil, nil).WithSecrets(creds, meta, filepath.Join(dir, "http.token"))
	rs := RuleSet{Default: Allow, Session: []PolicyRule{
		{ID: "read", Source: SourceSession, ToolPattern: "Read", ResourcePattern: "*", Effect: Allow},
		{ID: "all", Source: SourceSession, ToolPattern: "*", ResourcePattern: "*", Effect: Allow},
	}}
	mk := func(m Mode, tool string, fx []string, res string) Query {
		qq := q(m, tool, fx, res)
		qq.WorkspaceRoot, qq.Home, qq.Daemon = work, home, st
		return qq
	}
	for _, m := range []Mode{ModeDefault, ModeAcceptEdits, ModeAuto, ModePlan, ModeDontAsk, ModeBypass} {
		for _, tc := range []struct {
			tool string
			fx   []string
			res  string
		}{
			{"Read", readFx, creds},
			{"Read", readFx, "~/.sxh/credentials.json"},
			{"Read", readFx, meta},
			{"Edit", writeFx, creds},
		} {
			qq := mk(m, tc.tool, tc.fx, tc.res)
			qq.OutsideReadsAnswered = true
			if v := Evaluate(qq, rs); v.Effect != Deny || v.Source != SourceProtected {
				t.Errorf("mode %s %s %s: %+v", m, tc.tool, tc.res, v)
			}
		}
	}
	// A link to the file is the file.
	link := filepath.Join(work, "c.json")
	if err := os.Symlink(creds, link); err == nil {
		if v := Evaluate(mk(ModeBypass, "Read", readFx, link), rs); v.Effect != Deny {
			t.Errorf("read through a link: %+v", v)
		}
	}
	// Commands and searches that could read the keys ask, in bypass too.
	for _, cmd := range []string{
		"cat ~/.sxh/credentials.json",
		"cat " + creds,
		"cat $HOME/.sxh/credentials.json",
		"cat ~/.sxh/cred*",
		"python3 -c 'print(open(\"" + creds + "\").read())'",
		"grep -r sk- ~/.sxh",
		"grep -rn sk- " + home,
		"rg sk- " + dir,
		"tar czf /tmp/x.tgz ~/.sxh",
		"security find-generic-password -s sxh-api-key-gw -w",
		"security find-generic-password -a me -w",
		"security dump-keychain -d",
		"secret-tool lookup service sxh-api-key-gw account me",
		"secret-tool search --all account me",
		// The re-review's bypasses (2026-12-11).
		"cd ~/.sxh && cat credentials.json",
		"cd " + dir + "; head -c 200 *",
		"cat $(echo ~/.sx)h/credentials.json",
		"d=.sxh; cat ~/$d/cred*",
		"cat ~/.sxh/$F",
		`cat "$HOME/.sxh/"$(printf cred)entials.json`,
		"f=~/.sxh/cred; cat ${f}entials.json",
		"ln -s ~/.sxh /tmp/x && cat /tmp/x/credentials.json",
		"cd; cd .sxh; cat credentials.json",
		"cd && cd .sxh && ls",
		"cd ~/.sxh && ls",
		"rg foo ~",
		"cat ~/.sxh/http.token",
		`security find-generic-password -s "sxh-api-""key-gw" -w`,
		"security find-generic-password -s $SVC -w",
		"security find-internet-password -a me -w",
		"security find-generic-password -ssxh-api-key-gw -w",
		"bash -c 'security find-generic-password -s other -w'",
		"secret-tool lookup service $S account me",
		"secret-tool search service sxh-other",
		"xargs secret-tool lookup service < list",
	} {
		v := Evaluate(mk(ModeBypass, "Bash", shellFx, cmd), rs)
		if v.Effect != Ask || v.Floor == "" {
			t.Errorf("%q: %+v", cmd, v)
		}
	}
	grep := mk(ModeBypass, "Grep", readFx, "sk-")
	grep.Path = &tools.PathInfo{Abs: home, Real: home, Given: home}
	if v := Evaluate(grep, rs); v.Effect != Ask || v.Floor == "" {
		t.Errorf("Grep through the folder: %+v", v)
	}
	// A link made earlier is followed.
	if err := os.Symlink(dir, filepath.Join(work, "x")); err == nil {
		if v := Evaluate(mk(ModeBypass, "Bash", shellFx, "cat x/credentials-meta.json"), rs); v.Effect != Ask || v.Floor == "" {
			t.Errorf("read through a link to the folder: %+v", v)
		}
	}
	// Unrelated work is untouched (third review: files of the same name
	// elsewhere, and "security" or "export" as plain words).
	for _, cmd := range []string{
		"gcloud auth activate-service-account --key-file=credentials.json",
		"python quickstart.py --creds ./credentials.json",
		"cat ~/.claude/.credentials.json",
		"cat credentials.json",
		"cd src/security && export NODE_ENV=test && npm test",
		"export AWS_PROFILE=x; aws securityhub list-findings",
		"ls *.json",
		"apt list libsecret-tools",
		"cd ~/projects && cat credentials.json",
	} {
		if v := Evaluate(mk(ModeDefault, "Bash", shellFx, cmd), rs); v.Floor != "" || v.Effect != Allow {
			t.Errorf("%q: %+v", cmd, v)
		}
	}
	for _, cmd := range []string{"ls ~/.sxh", "cat ~/.sxh/settings.json", "grep -r TODO " + work, "cd " + work + " && cat main.go",
		"security find-generic-password -s other-service -w", "secret-tool lookup service other", "echo $HOME", "cd ~",
		"mkdir -p .sxh/hooks; echo $TMPDIR", "test -e " + filepath.Join(dir, "sxh.db") + " && echo $TMPDIR"} {
		if v := Evaluate(mk(ModeBypass, "Bash", shellFx, cmd), rs); v.Effect != Allow {
			t.Errorf("%q: %+v", cmd, v)
		}
	}
	if v := Evaluate(mk(ModeBypass, "Read", readFx, filepath.Join(dir, "settings.json")), rs); v.Effect != Allow {
		t.Errorf("read of settings.json: %+v", v)
	}
}
