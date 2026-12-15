package application

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/codemode"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// CODEMODE-08: a subagent works in Code Mode when its parent does and
// its tools list names REPL, or it is a fork.
func TestSubagentCodeMode(t *testing.T) {
	on := map[string]string{ConfigCodeMode: "on"}
	cases := []struct {
		parent map[string]string
		fork   bool
		tools  []string
		want   bool
	}{
		{on, false, []string{"Read", "REPL"}, true},
		{on, false, []string{"Read", "Bash"}, false},
		{on, false, nil, false},
		{on, true, nil, true},
		{map[string]string{}, false, []string{"REPL"}, false},
		{map[string]string{ConfigCodeMode: "off"}, true, []string{"REPL"}, false},
	}
	for i, c := range cases {
		if got := subagentCodeMode(c.parent, c.fork, c.tools); got != c.want {
			t.Errorf("case %d: %v, want %v", i, got, c.want)
		}
	}
}

// CODEMODE-08 (OWN-068): the parent's last assistant text before the
// user's message reaches a Code Mode subagent's framing; a user message
// with no assistant text before it answers nothing.
func TestCodeModeSubagentAnswering(t *testing.T) {
	ctx := context.Background()
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.Open(ctx, fmt.Sprintf("file:sxh_cmans_%s?mode=memory&cache=shared", hex.EncodeToString(b[:])), time.Second, 4)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	r := db.SQL()
	if _, err := r.Exec(`INSERT INTO sessions (id, name, workspace_path, status, created_at, updated_at) VALUES('p','p','/tmp','IDLE',1,1)`); err != nil {
		t.Fatal(err)
	}
	seq := int64(0)
	add := func(turn string, typ conversation.ItemType, text string) {
		seq++
		raw, _ := json.Marshal(map[string]string{"text": text})
		if _, err := r.Exec(`INSERT INTO conversation_items (id, session_id, turn_id, type, content, seq, created_at) VALUES(?,?,?,?,?,?,1)`,
			fmt.Sprintf("i%d", seq), "p", turn, string(typ), string(raw), seq); err != nil {
			t.Fatal(err)
		}
	}
	add("t1", conversation.UserMessage, "look at the tests")
	add("t1", conversation.AssistantMessage, "Running them.")
	add("t1", conversation.ToolCall, "")
	add("t1", conversation.AssistantMessage, "Two tests fail. Shall I fix them?")
	add("t1", conversation.AssistantMessage, "")
	add("t2", conversation.UserMessage, "yes")
	add("t3", conversation.UserMessage, "and the docs")

	if got := answeredMessage(ctx, r, "p", "t2"); got != "Two tests fail. Shall I fix them?" {
		t.Fatalf("t2 answered %q", got)
	}
	if got := answeredMessage(ctx, r, "p", "t1"); got != "" {
		t.Fatalf("t1 answered %q", got)
	}
	if got := answeredMessage(ctx, r, "p", "t3"); got != "" {
		t.Fatalf("t3 answered %q (t2 wrote no assistant text)", got)
	}
	task := codemode.SubagentTask("yes", answeredMessage(ctx, r, "p", "t2"), "Fix the two tests.")
	if !strings.Contains(task, codemode.SubagentAnswering+"\nTwo tests fail. Shall I fix them?\n\nFix the two tests.") {
		t.Fatalf("framing: %q", task)
	}
}
