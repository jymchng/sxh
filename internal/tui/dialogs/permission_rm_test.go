package dialogs

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// D353-89, Claude Code 2.1.353 (live, scripted Bash calls; captures
// cc-2.1.353/rm-runs-in): which commands get the " Runs in <cwd>" row.
func TestRmRunsIn(t *testing.T) {
	for _, c := range []string{
		"rm -rf build", "rm -r ./build", "rm -rf build sub/build", "rm -fr build", "rm -R build", "rm -rf -- build",
		"rm -rf ../proj/build", "rm -rf build/*", "rm -r -f build", "rm -rf build/", "rm -rfv build", "rm -f -r build",
		"rm -r .", "rm -rf .git", "rm -rf -v build", "rm -Rf a b", "rm -r -- -x", "rm -ri build", "rm -rf ./a/../b",
		"rm -rf ..", "rm  -rf   build", "rm -rf build/sub.d/x-y_z", "rm -r --force build", "rm -rf --no-preserve-root build",
		"rm -fR build", "rm -vr build",
	} {
		if !rmRunsIn(c) {
			t.Errorf("%q: not shown", c)
		}
	}
	for _, c := range []string{
		"rm -rf /tmp/build", "rm -rf ~/build", "rm -rf $HOME/build", "cd sub && rm -rf build", "rm -rf build; ls",
		"rm build/x", "rm --recursive build", "rmdir build", "sudo rm -rf build", `rm -rf "build"`, "rm -rf 'a b'",
		"/bin/rm -rf build", "rm -rf  build # c", "rm -d build", "FOO=1 rm -rf build", "rm -rf build 2>/dev/null",
		`rm -rf build\ dir`, "rm -rf {a,b}", "command rm -rf build", "rm -rf build &", "rm -rf", "rm -rf build\nls",
		"rm -rf build | cat", "rm -rf `pwd`", "ls -r build",
	} {
		if rmRunsIn(c) {
			t.Errorf("%q: shown", c)
		}
	}
}

// The row stands between the command's box and the question, after a
// blank row, the working directory in bold; other commands have none.
func TestPermissionRmRunsInRow(t *testing.T) {
	prompt := func(cmd, reason string) (Env, []string) {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"call_id": "c1", "name": "Bash", "arguments": map[string]any{"command": cmd, "description": "Remove the build folder"}})
		a := state.Approval{ID: "ap-1", SessionID: "ses-1", TurnID: "turn-1", Tool: "Bash", CallID: "c1", State: state.ApprovalPending, ExpiresAt: now.Add(10 * 60e9),
			ApprovalPrompt: state.ApprovalPrompt{Reason: reason}}
		s := state.New()
		s.Load(state.Snapshot{
			Session:   state.SessionInfo{ID: "ses-1", WorkspacePath: "/var/tmp/proj"},
			Items:     []state.Item{{ID: "it-1", SessionID: "ses-1", TurnID: "turn-1", Type: state.ItemToolCall, Content: raw, Seq: 1}},
			Turns:     []state.Turn{{ID: "turn-1", Status: state.TurnWaitingForApproval}},
			Approvals: []state.Approval{a},
		})
		s.SetConn(state.Conn{State: state.ConnConnected})
		e := env(s)
		return e, NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true}).View(e, 120, 45)
	}
	dashes := strings.Repeat("╌", 120)
	_, rows := prompt("rm -rf build", "")
	raw := strings.Join(rows, "\n") // plain rewrites rows
	got := plain(rows)
	if want := " Remove the build folder\n\n" + dashes + "\n rm -rf build\n" + dashes + "\n\n Runs in /var/tmp/proj\n\n Do you want to proceed?\n"; !strings.Contains(got, want) {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	if !strings.Contains(raw, " Runs in "+TitleSpec.Render("/var/tmp/proj")) {
		t.Fatalf("the path is not bold:\n%q", raw)
	}
	_, rows = prompt("rm -rf /var/tmp/proj/build", "")
	if got := plain(rows); strings.Contains(got, "Runs in") || !strings.Contains(got, dashes+"\n\n Do you want to proceed?\n") {
		t.Fatalf("absolute path:\n%s", got)
	}
	// A reason keeps its row after it.
	_, rows = prompt("rm -rf build", "Hook asks about removals")
	if got := plain(rows); !strings.Contains(got, dashes+"\n\n Runs in /var/tmp/proj\n\n Hook asks about removals\n\n Do you want to proceed?\n") {
		t.Fatalf("with a reason:\n%s", got)
	}
}
