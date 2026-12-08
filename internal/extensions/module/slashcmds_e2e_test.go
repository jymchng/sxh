package extmodule_test

import (
	"context"
	"testing"
)

// CONF-141: --disable-slash-commands (session config slash_commands
// "off") hides every skill and custom command of the session; another
// session of the workspace still sees them.
func TestDisableSlashCommands(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{trusted: true, files: map[string]string{
		".sxh/commands/review.md":   "Review $ARGUMENTS\n",
		"~/skills/standup/SKILL.md": "---\ndescription: standup\n---\nbody\n",
	}})
	ctx := context.Background()
	off := e.session(e.c, "controller")
	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": off, "slash_commands": "off"}, nil); err != nil {
		t.Fatal(err)
	}
	list, err := ownCommands(e.c.CommandsList(ctx, off))
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Commands) != 0 {
		t.Fatalf("slash_commands off: %+v", list.Commands)
	}
	on := e.session(e.c, "controller")
	if list, _ := ownCommands(e.c.CommandsList(ctx, on)); len(list.Commands) != 2 {
		t.Fatalf("other session: %+v", list.Commands)
	}
	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": off, "slash_commands": "maybe"}, nil); err == nil {
		t.Fatal("bad value accepted")
	}
}
