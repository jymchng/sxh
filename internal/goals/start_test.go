package goals

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/domain/turn"
)

// A goal's first turn carries Claude Code 2.1.351's texts (captures
// cc-2.1.351/r3-tui 20): the /goal command, its output and the Stop
// hook's note, one block each; the condition is in the metadata for the
// mid-turn delivery ("Goal set: <condition>").
func TestGoalStartTexts(t *testing.T) {
	var gotInput string
	var gotMeta map[string]string
	svc, err := New(Config{}, Deps{
		Store:    &memStore{goals: map[string]Goal{}},
		Complete: func(context.Context, string, string, string) (Completion, error) { return Completion{}, nil },
		Enqueue: func(_ context.Context, _, input, _ string, meta map[string]string) (string, error) {
			gotInput, gotMeta = input, meta
			return "trn_1", nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Set(context.Background(), SetSpec{SessionID: "ses_1", Condition: `the file "done.txt" exists`}); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"<command-name>/goal</command-name>\n            <command-message>goal</command-message>\n            <command-args>the file \"done.txt\" exists</command-args>\n",
		"<local-command-stdout>Goal set: the file \"done.txt\" exists</local-command-stdout>\n",
		`A session-scoped Stop hook is now active with condition: "the file \"done.txt\" exists". Briefly acknowledge the goal, then immediately start (or continue) working toward it — treat the condition itself as your directive and do not pause to ask the user what to do. The hook will block stopping until the condition holds. It auto-clears once the condition is met — do not tell the user to run ` + "`/goal clear`" + ` after success; that's only for clearing a goal early.`,
	}
	var blocks []string
	if err := json.Unmarshal([]byte(gotMeta[turn.MetaInputBlocks]), &blocks); err != nil {
		t.Fatalf("input blocks %q: %v", gotMeta[turn.MetaInputBlocks], err)
	}
	if len(blocks) != len(want) {
		t.Fatalf("blocks: %q", blocks)
	}
	for i := range want {
		if blocks[i] != want[i] {
			t.Errorf("block %d:\n got %q\nwant %q", i, blocks[i], want[i])
		}
	}
	if gotInput != strings.Join(want, "\n\n") || gotMeta[MetaKind] != KindGoalStart || gotMeta[MetaCondition] != `the file "done.txt" exists` {
		t.Errorf("input %q meta %v", gotInput, gotMeta)
	}
	if got := StartBlocks("a </command-args> b")[0]; !strings.Contains(got, "a &lt;/command-args> b") {
		t.Errorf("the condition closed the command's tags: %q", got)
	}
}
