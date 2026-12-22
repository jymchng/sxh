package application_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers/fake"
)

// D354-134 (live 2.1.354, capture cc-2.1.354/paths): a mention that goes
// through a link of the project to a key outside it is not attached; the
// model gets a note instead. A link to an ordinary file still is.
func TestMentionThroughLinkToSecretNotAttached(t *testing.T) {
	app := newServicesWith(t, nil)
	f := fakeOf(t, app)
	f.SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	ctx := context.Background()
	base := t.TempDir()
	sess, err := app.SessionCreate(ctx, "links", filepath.Join(base, "ws"), "")
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"out/.ssh/id_ed25519": "KEYTEXT", "out/plain.txt": "PLAINTEXT"} {
		p := filepath.Join(base, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{"notes.md": "out/.ssh/id_ed25519", "docs": "out/.ssh", "plain": "out/plain.txt", "gone": "out/none"} {
		if err := os.Symlink(filepath.Join(base, target), filepath.Join(sess.WorkspacePath, link)); err != nil {
			t.Fatal(err)
		}
	}
	tr, err := app.TurnSubmit(ctx, sess.ID, "look at @notes.md @docs @docs/id_ed25519 @plain @gone", "")
	if err != nil {
		t.Fatal(err)
	}
	modsWaitTurn(t, app, sess.ID, tr.ID)
	reqs := f.Requests()
	if len(reqs) == 0 {
		t.Fatal("no request")
	}
	var all strings.Builder
	for _, m := range reqs[0].Messages {
		for _, b := range m.Blocks {
			raw, _ := json.Marshal(b)
			all.Write(raw)
		}
	}
	got := strings.ReplaceAll(all.String(), `\u0026`, "&")
	if strings.Contains(got, "KEYTEXT") || strings.Contains(got, "ls "+sess.WorkspacePath+"/docs") {
		t.Errorf("attached:\n%s", got)
	}
	if !strings.Contains(got, "PLAINTEXT") {
		t.Errorf("ordinary link not attached:\n%s", got)
	}
	for _, name := range []string{"notes.md", "docs", "docs/id_ed25519"} {
		if want := "The user @-mentioned " + name + ". It was not attached, because it goes through a symlink to what looks like a key or another secret outside the project. The link may be a trick: don't open it or its target, and tell the user."; !strings.Contains(got, want) {
			t.Errorf("no note for %s:\n%s", name, got)
		}
	}
	if !strings.Contains(got, "The user @-mentioned gone. It was not attached, because it goes through a symlink that is broken or may lead outside the project. Find out where it leads before you open it.") {
		t.Errorf("no note for the broken link:\n%s", got)
	}
}
