package application_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// D346-11 (live 2.1.346, capture cc-2.1.346/changed-files write-346):
// Claude writes f.txt, the user changes line 4, then mentions
// @f.txt#L2-3. The request carries the mention (lines 2-3) and, in the
// system message after the user message, the "changed on disk" note with
// the user's line, so the model does not write its own copy back.
func TestChangedFileNoteAfterRangeMention(t *testing.T) {
	app := newServicesWith(t, func(c *config.Config) {
		c.Permissions.Rules = append(c.Permissions.Rules, config.RuleConfig{Tools: []string{"Write"}, Effect: "allow"})
	})
	f := fakeOf(t, app)
	f.SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "Write", Args: []byte(`{"path":"f.txt","content":"one\ntwo\nthree\nfour\nfive\n"}`)},
		fake.TextStep{Chunks: []string{"written"}},
		fake.TextStep{Chunks: []string{"seen"}},
	)
	ctx := context.Background()
	sess, err := app.SessionCreate(ctx, "changed", filepath.Join(t.TempDir(), "ws"), "")
	if err != nil {
		t.Fatal(err)
	}
	tr, err := app.TurnSubmit(ctx, sess.ID, "write f.txt", "")
	if err != nil {
		t.Fatal(err)
	}
	modsWaitTurn(t, app, sess.ID, tr.ID)
	p := filepath.Join(sess.WorkspacePath, "f.txt")
	if err := os.WriteFile(p, []byte("one\ntwo\nthree\nFOUR by user\nfive\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(p, later, later)
	tr, err = app.TurnSubmit(ctx, sess.ID, "@f.txt#L2-3 make these lines upper case", "")
	if err != nil {
		t.Fatal(err)
	}
	modsWaitTurn(t, app, sess.ID, tr.ID)
	reqs := f.Requests()
	if len(reqs) < 3 {
		t.Fatalf("requests: %d", len(reqs))
	}
	req := reqs[2]
	user := lastUserText(req)
	if !strings.Contains(user, "2\ttwo\n3\tthree") || strings.Contains(user, "FOUR by user") {
		t.Fatalf("mention attachment:\n%s", user)
	}
	last := req.Messages[len(req.Messages)-1]
	if last.Role != providers.RoleSystem {
		t.Fatalf("last message role %q", last.Role)
	}
	var sys strings.Builder
	for _, b := range last.Blocks {
		if tb, ok := b.(providers.TextBlock); ok {
			sys.WriteString(tb.Text)
		}
	}
	real, _ := filepath.EvalSymlinks(p)
	want := "Note: " + real + " changed on disk since you last read it. That's usually deliberate, so take it as the current state rather than reverting it; if the change looks wrong, say so rather than undoing it yourself — otherwise no need to call it out. Here are the relevant changes (shown with line numbers):\n1\tone\n2\ttwo\n3\tthree\n4\tFOUR by user\n5\tfive"
	if !strings.Contains(sys.String(), want) {
		t.Fatalf("system message lacks the note:\n%s", sys.String())
	}
	_ = application.NoticeChangedFiles
}
