package builtin

import (
	"strings"
	"testing"
	"time"
)

// Claude Code 2.1.339's terminal offers no option previews; a host that
// asks for a preview format gets them (parity harness, 2026-12-09).
func TestAskUserQuestionPreviewOnlyWhenAsked(t *testing.T) {
	const optionPreview = `"preview":{"description":"Optional preview content`
	plain := NewAskUserQuestionWith(nil, AskOptions{}).Definition()
	if strings.Contains(plain.Description, "Preview feature:") || strings.Contains(string(plain.InputSchema), optionPreview) {
		t.Fatalf("default AskUserQuestion offers previews:\n%s\n%s", plain.Description, plain.InputSchema)
	}
	if !strings.Contains(string(plain.InputSchema), `"description":{`) {
		t.Fatalf("option description lost: %s", plain.InputSchema)
	}
	for _, f := range []string{"markdown", "html"} {
		d := NewAskUserQuestionWith(nil, AskOptions{PreviewFormat: f}).Definition()
		if !strings.Contains(d.Description, "Preview feature:") || !strings.Contains(string(d.InputSchema), optionPreview) {
			t.Fatalf("%s: no previews", f)
		}
	}
	// Claude Code 2.1.351's print mode (parity harness permtool): the
	// schema keeps the options' preview, the description has no preview
	// section.
	sdk := NewAskUserQuestionWith(nil, AskOptions{SDK: true}).Definition()
	if strings.Contains(sdk.Description, "Preview feature:") || !strings.Contains(string(sdk.InputSchema), optionPreview) {
		t.Fatalf("print mode:\n%s\n%s", sdk.Description, sdk.InputSchema)
	}
	ext := NewAskUserQuestionWith(nil, AskOptions{Extended: true}).Definition()
	if strings.Contains(string(ext.InputSchema), `"preview":{`) {
		t.Fatalf("extended schema keeps preview: %s", ext.InputSchema)
	}
}

// Write and Edit answer with Claude Code 2.1.339's texts.
func TestWriteEditResultTexts(t *testing.T) {
	_, reg := testWorkspace(t)
	note := " (file state is current in your context — no need to Read it back)"
	if got := run(t, reg, "Write", `{"path":"a.txt","content":"one one\n"}`).Output; got != "File created successfully at: a.txt"+note {
		t.Fatalf("create: %q", got)
	}
	if got := run(t, reg, "Write", `{"path":"a.txt","content":"one one\n"}`).Output; got != "The file a.txt has been updated successfully."+note {
		t.Fatalf("overwrite: %q", got)
	}
	if got := run(t, reg, "Edit", `{"path":"a.txt","old_string":"one","new_string":"two","replace_all":true}`).Output; got != "The file a.txt has been updated. All occurrences were successfully replaced."+note {
		t.Fatalf("replace all: %q", got)
	}
}

// The -p background limit sits in the run_in_background bullet as in
// Claude Code 2.1.339.
func TestBashBackgroundLimit339(t *testing.T) {
	sh := &executeShell{cfg: ShellConfig{Runner: stubRunner{}, BackgroundLimit: 10 * time.Minute, BackgroundMax: 2 * time.Hour}}
	want := "- `run_in_background` runs the command detached: it keeps running across turns and re-invokes you when it exits. With it, `timeout` is how long the command may run in the background (default 600000, max 7200000); at that limit it is stopped and you are re-invoked. No `&` needed."
	if d := sh.Definition().Description; !strings.Contains(d, want) {
		t.Fatalf("description:\n%s", d)
	}
}
