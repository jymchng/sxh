package app

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// tui3Scenarios are the approvals, modes, plan, question, permissions and
// todo screens (captures tui/13, tui/27, tui/47, tui/95, cc/27, msg/37).
var tui3Scenarios = []scenario{
	{name: "mode-accept-edits", role: daemonlink.RoleApprover, setup: func(f *fixture) {
		withCaps(f, tui3Features...)
		f.configChanged(ModeAcceptEdits)
	}},
	{name: "permission-edit", role: daemonlink.RoleApprover, setup: func(f *fixture) {
		withCaps(f, tui3Features...)
		editRequested(f)
	}},
	{name: "plan-approval", role: daemonlink.RoleApprover, setup: func(f *fixture) {
		withCaps(f, tui3Features...)
		f.configChanged(ModePlan)
		runningTurn(f)
		planRequested(f, "int-1")
	}},
	{name: "question", role: daemonlink.RoleApprover, setup: func(f *fixture) {
		withCaps(f, tui3Features...)
		runningTurn(f)
		questionRequested(f, "int-q", "ses-1")
	}},
	{name: "permissions-dialog", role: daemonlink.RoleApprover, setup: func(f *fixture) {
		withCaps(f, tui3Features...)
		f.link.CallFn = permissionsCallFn
		f.typeText("/permissions")
		f.key("enter")
	}},
	{name: "todos-running", role: daemonlink.RoleApprover, setup: func(f *fixture) {
		withCaps(f, tui3Features...)
		f.configChanged(ModeAcceptEdits)
		runningTurn(f)
		f.emit(f.ev("todo.updated", map[string]any{"turn_id": "turn-1", "item_id": "it-t", "todos": []map[string]any{
			{"id": "1", "content": "Read calc.py and the tests", "status": "completed"},
			{"id": "2", "content": "Add mod() under div()", "status": "in_progress"},
			{"id": "3", "content": "Run the suite with coverage", "status": "pending"}}}))
	}},
	{name: "plan-mode-idle", role: daemonlink.RoleApprover, setup: func(f *fixture) {
		withCaps(f, tui3Features...)
		f.link.CallFn = func(method string, params, result any) error {
			if method == "plan.get" {
				return json.Unmarshal([]byte(`{"path":"/home/dev/.local/share/sxh/plans/ses-1.md","content":"","exists":false}`), result)
			}
			return nil
		}
		f.configChanged(ModePlan)
		f.emit(f.ev("todo.updated", map[string]any{"turn_id": "turn-0", "item_id": "it-t", "todos": []map[string]any{
			{"id": "1", "content": "Read README and message critic", "status": "pending"},
			{"id": "2", "content": "Write the summary", "status": "pending"}}}))
	}},
}

// TestTUI3Goldens renders the TUI-3 screens at the four reference sizes.
func TestTUI3Goldens(t *testing.T) {
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "")
	for _, sc := range tui3Scenarios {
		for _, sz := range goldenSizes {
			t.Run(fmt.Sprintf("%s/%dx%d", sc.name, sz[0], sz[1]), func(t *testing.T) {
				f := newFixture(t, sc.role)
				f.send(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
				sc.setup(f)
				f.checkFrame()
				lines, _ := f.m.Render(sz[0], sz[1])
				base := fmt.Sprintf("%s_%dx%d", sc.name, sz[0], sz[1])
				golden(t, base+".plain", f.screen()+"\n")
				golden(t, base+".ansi", strings.Join(lines, "\n")+"\n")
			})
		}
	}
}

// TestTrustGoldens renders the launch trust prompt (capture tui/02).
func TestTrustGoldens(t *testing.T) {
	info := dialogs.TrustInfo{Path: "/home/dev/src/calc", Required: true, Loads: []dialogs.TrustLoad{
		{Kind: "instructions", Path: "/home/dev/src/calc/AGENTS.md"},
		{Kind: "permissions", Path: "/home/dev/src/calc/.sxh/permissions.json", Detail: "3 rules"},
		{Kind: "hooks", Path: "/home/dev/src/calc/.sxh/hooks.json", Detail: "2 hook events"},
		{Kind: "mcp", Path: "/home/dev/src/calc/.mcp.json", Detail: "1 server"},
	}, Disclosures: &dialogs.TrustDisclosures{
		AllowRules:  dialogs.TrustGrants{Count: 3, Items: []string{"Bash(go test:*)", "Read", "Edit(src/**)"}, Sources: []string{".sxh/permissions.json"}},
		HookSources: []string{".sxh/hooks.json"},
	}}
	for _, sz := range goldenSizes {
		m := &trustModel{o: TrustOptions{Term: term.Caps{Glyphs: term.Unicode}, Theme: theme.Default(), Keys: keymap.Default()},
			d: dialogs.NewTrust(info, "/home/dev"), w: sz[0], h: sz[1]}
		v := m.View()
		lines := strings.Split(v.Content, "\n")
		if len(lines) > sz[1] {
			t.Fatalf("%dx%d: %d lines", sz[0], sz[1], len(lines))
		}
		plainLines := make([]string, len(lines))
		for i, l := range lines {
			plainLines[i] = strings.TrimRight(ansi.Strip(l), " ")
			if w := term.Width(l); w > sz[0] {
				t.Fatalf("%dx%d: line %d is %d cells", sz[0], sz[1], i, w)
			}
		}
		base := fmt.Sprintf("trust_%dx%d", sz[0], sz[1])
		golden(t, base+".plain", strings.Join(plainLines, "\n")+"\n")
		golden(t, base+".ansi", v.Content+"\n")
	}
}
