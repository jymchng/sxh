package permissions

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
)

// OWN-066 (owner decision 2026-12-15, "Match Claude Code fully"): the
// stored credentials of ~/.sxh (the API keys of `sxh auth set`, the salt
// of their ids, the HTTP token, the sign-in tokens) are what Claude
// Code's ~/.claude/.credentials.json is: a read is an ordinary read
// outside the working directories (asked in default and acceptEdits,
// run in bypassPermissions, refused in dontAsk), a write is refused in
// every mode ("Claude Code keeps its sign-in tokens here; tools cannot
// write them"). No command asks for being a possible key read: a
// skill's bundled script gets Claude Code's ordinary Bash handling.
func TestStoredKeysAsClaudeCodesTokens(t *testing.T) {
	base := t.TempDir()
	home, work := filepath.Join(base, "home"), filepath.Join(base, "work")
	dir := filepath.Join(home, ".sxh")
	for _, d := range []string{dir, work} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	creds, meta, token, signin := filepath.Join(dir, "credentials.json"), filepath.Join(dir, "credentials-meta.json"),
		filepath.Join(dir, "http.token"), filepath.Join(dir, ".credentials.json")
	if err := os.WriteFile(creds, []byte(`{"apiKeys":{"gw":"sk-test-x"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	st := NewDaemonState(nil, []string{creds, meta, token, signin})
	rs := RuleSet{Default: Ask}
	file := func(m Mode, tool string, p string, write bool) Query {
		fx := readFx
		if write {
			fx = writeFx
		}
		return Query{Tool: tool, Resource: p, Effects: fx, Mode: m, WorkspaceRoot: work, Home: home, Daemon: st,
			WorkingDirs: []string{work}, Path: &tools.PathInfo{Given: p, Abs: p, Real: p, Write: write, Outside: true}}
	}
	// Reads: ordinary outside reads.
	for _, p := range []string{creds, meta, token, signin} {
		for m, want := range map[Mode]Effect{ModeDefault: Ask, ModeAcceptEdits: Ask, ModeBypass: Allow, ModeDontAsk: Deny} {
			v := Evaluate(file(m, "Read", p, false), rs)
			if v.Effect != want || v.Floor != "" || v.Source == SourceProtected {
				t.Errorf("Read %s in %s: %+v", filepath.Base(p), m, v)
			}
		}
	}
	// Writes: refused in every mode, with Claude Code's reason.
	for _, m := range []Mode{ModeDefault, ModeAcceptEdits, ModeAuto, ModeDontAsk, ModeBypass} {
		for p, why := range map[string]string{
			creds:  "sxh keeps the API keys `sxh auth set` stored here; tools cannot write them",
			meta:   "sxh keeps the API keys `sxh auth set` stored here; tools cannot write them",
			signin: "sxh keeps its sign-in tokens here; tools cannot write them",
		} {
			if v := Evaluate(file(m, "Edit", p, true), rs); v.Effect != Deny || v.Source != SourceProtected || v.Reason != why {
				t.Errorf("Edit %s in %s: %+v", filepath.Base(p), m, v)
			}
		}
		if v := Evaluate(file(m, "Write", token, true), rs); v.Effect != Deny || v.Source != SourceProtected {
			t.Errorf("Write http.token in %s: %+v", m, v)
		}
	}
	shell := func(m Mode, cmd string) Verdict {
		return Evaluate(Query{Tool: "Bash", Resource: cmd, Effects: shellFx, Mode: m, WorkspaceRoot: work, Home: home, Daemon: st,
			WorkingDirs: []string{work}}, RuleSet{Default: Allow})
	}
	// The commands the AUTH-08 guard asked for (in every mode) run in
	// bypassPermissions like any command, and no floor holds them.
	for _, cmd := range []string{
		"cat ~/.sxh/credentials.json",
		"cat " + creds,
		"grep -r sk- ~/.sxh",
		"cd ~/.sxh && cat credentials.json",
		"f=~/.sxh/cred; cat ${f}entials.json",
		"security find-generic-password -s sxh-api-key-gw -w",
		"secret-tool lookup service sxh-api-key-gw account me",
	} {
		if v := shell(ModeBypass, cmd); v.Effect != Allow || v.Floor != "" {
			t.Errorf("bypass %q: %+v", cmd, v)
		}
	}
	// Ordinary skill and plugin use (the owner's report: "It doesn't make
	// much sense to seek approval for using skills"): no floor, no high
	// risk, in default and bypass mode, as in Claude Code.
	skill := filepath.Join(dir, "skills", "design-taste-frontend")
	for _, cmd := range []string{
		"cd /srv/site && SK=" + skill + " && node $SK/scripts/start.mjs css --page software --palette stone-blueprint",
		"SK=~/.sxh/skills/x && node $SK/scripts/start.mjs",
		"SK=~/.sxh/skills/x; node $SK/scripts/start.mjs",
		`SK="$HOME/.sxh/skills/x"; python3 "$SK/scripts/a.py"`,
		"export SKILL_DIR=${HOME}/.sxh/skills/x && bash $SKILL_DIR/run.sh",
		"node ~/.sxh/skills/x/scripts/start.mjs",
		"cd ~/.sxh/skills/x && node scripts/a.mjs",
		"ls ~/.sxh/skills",
		"python3 ~/.sxh/skills/x/scripts/a.py",
		"bash $SKILL_DIR/run.sh",
		"grep -r foo ~/.sxh/skills/x",
		"find ~/.sxh/skills -name SKILL.md",
		"P=~/.sxh/plugins/cache/mkt/p/1.0; node $P/scripts/hook.mjs",
		"node ~/.sxh/plugins/cache/mkt/p/1.0/bin/x.js",
	} {
		for _, m := range []Mode{ModeDefault, ModeBypass} {
			v := shell(m, cmd)
			if v.Floor != "" || v.Risk == RiskHigh || v.Source == SourceProtected {
				t.Errorf("mode %s %q: %+v", m, cmd, v)
			}
			if m == ModeBypass && v.Effect != Allow {
				t.Errorf("bypass %q: %+v", cmd, v)
			}
		}
	}
}
