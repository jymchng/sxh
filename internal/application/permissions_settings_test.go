package application

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/observability"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

func newPermissionSettingsServices(t *testing.T) *Services {
	t.Helper()
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.DerivePaths()
	cfg.HTTP.Enabled = false
	cfg.Log.Level = "error"
	s, err := NewWithOptions(context.Background(), &cfg, observability.NewNopLogger(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close(context.Background()) })
	return s
}

// The three keys reach the permissions service and the tool offer:
// denyInsteadOfPrompting and blockWritesOutsideWorkingDirectories from
// --settings (the flag scope), allowManagedPermissionRulesOnly from the
// managed file only.
func TestPermissionSettingsKeys(t *testing.T) {
	managed := filepath.Join(t.TempDir(), "managed-settings.json")
	if err := os.WriteFile(managed, []byte(`{"allowManagedPermissionRulesOnly": true, "permissions": {"allow": ["Bash(git *)"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(settings.EnvManagedFile, managed)
	s := newPermissionSettingsServices(t)
	ctx := context.Background()
	work := t.TempDir()
	sess, err := s.SessionCreateWith(ctx, CreateOptions{Name: "p", WorkspacePath: work, AllowUntrusted: true, Config: map[string]string{
		ConfigSettings:           `{"permissions": {"denyInsteadOfPrompting": true, "blockWritesOutsideWorkingDirectories": true, "allow": ["Bash(make *)"], "deny": ["Bash(wget *)"]}}`,
		ConfigCLIPermissionRules: `{"allow": ["Bash(ls *)"], "deny": ["Bash(curl *)"]}`,
	}})
	if err != nil {
		t.Fatal(err)
	}
	snap, err := s.SettingsForSession(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	var v permissions.SettingsView
	permissionSettings(snap, &v)
	if !v.DenyInsteadOfPrompting || !v.BlockOutsideWrites || v.BlockWritesSource != "flag" || !v.ManagedRulesOnly {
		t.Fatalf("view: %+v", v)
	}

	if !s.DenyInsteadOfPrompting(ctx, sess.ID) {
		t.Error("DenyInsteadOfPrompting is off")
	}

	// The rule set: the flag allow rule is listed, not in effect.
	rs, _, err := s.perms.RuleSetFor(ctx, s.db.SQL(), sess.ID, sess.WorkspacePath)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, r := range rs.Settings {
		seen[r.Text+":"+r.Scope] = r.NotInEffect
	}
	if ne, ok := seen["Bash(make *):flag"]; !ok || !ne {
		t.Errorf("flag allow rule: %v", seen)
	}
	if ne, ok := seen["Bash(git *):managed"]; !ok || ne {
		t.Errorf("managed allow rule: %v", seen)
	}
	// CONF-157: the command line's rules (--allowedTools,
	// --disallowedTools: scope cli) keep their deny rules, the --settings
	// deny rules do not, as Claude Code's cliArg and flagSettings sources.
	if ne, ok := seen["Bash(wget *):flag"]; !ok || !ne {
		t.Errorf("--settings deny rule: %v", seen)
	}
	if ne, ok := seen["Bash(curl *):cli"]; !ok || ne {
		t.Errorf("--disallowedTools rule: %v", seen)
	}
	if ne, ok := seen["Bash(ls *):cli"]; !ok || !ne {
		t.Errorf("--allowedTools rule: %v", seen)
	}

	// The tool offer.
	defs := []tools.Definition{{Name: "Read"}, {Name: builtin.ToolAskUserQuestion}, {Name: builtin.ToolEnterPlanMode},
		{Name: builtin.ToolExitPlanMode}, {Name: builtin.ToolEnterWorktree}, {Name: builtin.ToolExitWorktree}}
	got := s.filterPermissionTools(ctx, agent.TurnInfo{SessionID: sess.ID, WorkspacePath: sess.WorkspacePath}, defs)
	if len(got) != 1 || got[0].Name != "Read" {
		t.Errorf("offered: %+v", got)
	}

	// The gate: a write outside is refused, a command that would ask is
	// denied without a prompt.
	outside := filepath.Join(t.TempDir(), "x.txt")
	ok, reason, err := s.perms.Check(ctx, tools.CheckRequest{SessionID: sess.ID, Tool: "Write", Resource: outside,
		Effects: []tools.Effect{tools.EffectWrite}, Path: &tools.PathInfo{Given: outside, Abs: outside, Real: outside, Write: true, Outside: true}})
	if err != nil || ok || !strings.Contains(reason, "the permissions.blockWritesOutsideWorkingDirectories setting blocks writes outside the working directories") {
		t.Errorf("write outside: %v %q %v", ok, reason, err)
	}
	ok, reason, err = s.perms.Check(ctx, tools.CheckRequest{SessionID: sess.ID, Tool: "Bash", Resource: "make deploy",
		Effects: []tools.Effect{tools.EffectShell}})
	if err != nil || ok || !strings.HasPrefix(reason, tools.NoPromptPrefix) {
		t.Errorf("command: %v %q %v", ok, reason, err)
	}
	ok, _, err = s.perms.Check(ctx, tools.CheckRequest{SessionID: sess.ID, Tool: "Bash", Resource: "git status",
		Effects: []tools.Effect{tools.EffectShell}})
	if err != nil || !ok {
		t.Errorf("managed allow rule: %v %v", ok, err)
	}

	// The session's own files.
	sp := s.permissionSessionPaths(ctx, sess)
	plan := filepath.Join(s.cfg.DataDir, "plans", sess.ID+".md")
	found := false
	for _, p := range sp.WriteExempt {
		found = found || p == plan
	}
	if !found {
		t.Errorf("plan file not exempt: %v", sp.WriteExempt)
	}
	if len(sp.DropInDirs) == 0 || sp.DropInDirs[0] != filepath.Join(filepath.Dir(managed), "managed-settings.d") {
		t.Errorf("drop-in dirs: %v", sp.DropInDirs)
	}
}

// Project settings cannot turn denyInsteadOfPrompting on, nor
// allowManagedPermissionRulesOnly.
func TestPermissionSettingsSources(t *testing.T) {
	s := newPermissionSettingsServices(t)
	work := t.TempDir()
	if err := os.MkdirAll(filepath.Join(work, ".sxh"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, ".sxh", "settings.local.json"),
		[]byte(`{"allowManagedPermissionRulesOnly": true, "permissions": {"denyInsteadOfPrompting": true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	snap := s.settingsMod().store.Snapshot(work, true)
	var v permissions.SettingsView
	permissionSettings(snap, &v)
	if v.DenyInsteadOfPrompting || v.ManagedRulesOnly {
		t.Fatalf("view: %+v", v)
	}
}

// A deny of the whole Bash tool removes Monitor from the tool offer too
// (Claude Code, BG-15); a deny of some commands removes neither.
func TestBashDenyRemovesMonitor(t *testing.T) {
	s := newPermissionSettingsServices(t)
	ctx := context.Background()
	offered := func(rules string) map[string]bool {
		t.Helper()
		work := t.TempDir()
		sess, err := s.SessionCreateWith(ctx, CreateOptions{Name: "m", WorkspacePath: work, AllowUntrusted: true,
			Config: map[string]string{ConfigCLIPermissionRules: rules}})
		if err != nil {
			t.Fatal(err)
		}
		defs := []tools.Definition{{Name: "Bash"}, {Name: "Monitor"}, {Name: "Read"}}
		out := map[string]bool{}
		for _, d := range s.settingsMod().filterDenied(ctx, agent.TurnInfo{SessionID: sess.ID, WorkspacePath: work}, defs) {
			out[d.Name] = true
		}
		return out
	}
	if got := offered(`{"deny": ["Bash"]}`); got["Bash"] || got["Monitor"] || !got["Read"] {
		t.Errorf("deny Bash: offered %v", got)
	}
	if got := offered(`{"deny": ["Bash(curl *)"]}`); !got["Bash"] || !got["Monitor"] {
		t.Errorf("deny Bash(curl *): offered %v", got)
	}
	if got := offered(`{"deny": ["Monitor"]}`); !got["Bash"] || got["Monitor"] {
		t.Errorf("deny Monitor: offered %v", got)
	}
}

// OWN-120: what a Claude Desktop host makes of its `disabledBuiltinTools`
// is a managed `permissions.deny` with bare tool names: those tools are
// not offered. (Claude Code has no disabledBuiltinTools setting of its
// own: docs/cc-parity/knowledge/03-tools.md.)
func TestManagedBareDenyRemovesTools(t *testing.T) {
	managed := filepath.Join(t.TempDir(), "managed-settings.json")
	if err := os.WriteFile(managed, []byte(`{"permissions": {"deny": ["WebSearch", "WebFetch"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(settings.EnvManagedFile, managed)
	s := newPermissionSettingsServices(t)
	ctx := context.Background()
	work := t.TempDir()
	sess, err := s.SessionCreateWith(ctx, CreateOptions{Name: "d", WorkspacePath: work, AllowUntrusted: true,
		Config: map[string]string{ConfigPermissionMode: "bypassPermissions"}})
	if err != nil {
		t.Fatal(err)
	}
	defs := []tools.Definition{{Name: "WebSearch"}, {Name: "WebFetch"}, {Name: "Read"}}
	got := s.settingsMod().filterDenied(ctx, agent.TurnInfo{SessionID: sess.ID, WorkspacePath: work}, defs)
	if len(got) != 1 || got[0].Name != "Read" {
		t.Errorf("offered %v, want Read only", got)
	}
}

// Whose words a print-mode refusal uses: a subagent its caller waits
// for counts as the conversation that waits; a background subagent, a
// teammate, a workflow's agent, and whatever such a one starts, as a
// child (Claude Code 2.1.358 -p, live, parity runs oddprog and
// oddrefuse).
func TestDenySourceChild(t *testing.T) {
	s := newPermissionSettingsServices(t)
	ctx := context.Background()
	work := t.TempDir()
	root, err := s.SessionCreateWith(ctx, CreateOptions{Name: "p", WorkspacePath: work, AllowUntrusted: true,
		Config: map[string]string{ConfigEntrypoint: EntrypointHeadless}})
	if err != nil {
		t.Fatal(err)
	}
	below := func(parent string, kind session.Kind, meta map[string]string) string {
		t.Helper()
		c, err := s.SessionCreateWith(ctx, CreateOptions{Name: "c", WorkspacePath: work, AllowUntrusted: true, Metadata: meta,
			Lineage: session.Lineage{Kind: kind, ParentSessionID: parent, ParentTurnID: "trn_p", ParentCallID: "call_1"}})
		if err != nil {
			t.Fatal(err)
		}
		return c.ID
	}
	fg := below(root.ID, session.KindSubagent, map[string]string{MetaForeground: "1"})
	bg := below(root.ID, session.KindSubagent, nil)
	for _, c := range []struct {
		name, id string
		child    bool
	}{
		{"the main conversation", root.ID, false},
		{"a foreground subagent", fg, false},
		{"a foreground subagent of a foreground one", below(fg, session.KindSubagent, map[string]string{MetaForeground: "1"}), false},
		{"a background subagent", bg, true},
		{"a foreground subagent of a background one", below(bg, session.KindSubagent, map[string]string{MetaForeground: "1"}), true},
		{"a background subagent of a foreground one", below(fg, session.KindSubagent, nil), true},
		{"a workflow's agent", below(root.ID, session.KindSubagent, map[string]string{MetaForeground: "1", MetaWorkflowRunID: "wf_1"}), true},
	} {
		v := permissions.SettingsView{DenyInsteadOfPrompting: true, DenyByPrintMode: true}
		s.denySource(ctx, c.id, &v)
		if v.Child != c.child || !v.DenyByPrintMode || !v.NoApprovalSurface {
			t.Errorf("%s: child %v (want %v), by print mode %v, nobody to ask %v", c.name, v.Child, c.child, v.DenyByPrintMode, v.NoApprovalSurface)
		}
	}
}
