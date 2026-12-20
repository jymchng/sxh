package app

import (
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// D352-45 (Claude Code 2.1.352, live on 2.1.353): an exclusion the
// daemon refuses for a reason of its own is answered with that text
// alone; any other failure keeps "✗ Sandbox settings not changed: …".
func TestSandboxExcludeRefusals(t *testing.T) {
	const noProject = "Nothing excluded. This session can't exclude a command for just this project.\nAdd the pattern to sandbox.excludedCommands in --settings, then restart sxh."
	var fail error
	st := map[string]any{"backend": "bwrap", "available": true, "enabled": true, "excluded_commands": []any{}}
	f := cfgFixture(t, nil, withRecords(func(l *daemonlink.FakeLink) {
		l.Handle("sandbox.status", func(any) (any, error) { return st, nil })
		l.Handle("sandbox.update", func(any) (any, error) { return nil, fail })
	}), append([]string{"sandbox", "sandbox_update"}, recFeatures...)...)

	fail = &daemonlink.RPCError{Method: "sandbox.update", Code: -32003, Message: noProject, Data: map[string]any{"reason": "no_project_scope"}}
	f.command(`/sandbox exclude "foo bar"`)
	wantRecord(t, f, "sandbox", `exclude "foo bar"`, noProject, "", true)

	fail = &daemonlink.RPCError{Method: "sandbox.update", Code: -32603, Message: "disk full"}
	f.command(`/sandbox exclude "foo bar"`)
	wantRecord(t, f, "sandbox", `exclude "foo bar"`, "✗ Sandbox settings not changed: .sxh/settings.local.json couldn't be updated (disk full).", "", true)
}
