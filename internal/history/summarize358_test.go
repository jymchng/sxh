package history

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers"
)

// The summary request of a conversation that holds an earlier summary,
// as Claude Code 2.1.358 sent it (the second /compact of a session).
func TestSecondSummaryRequestAsClaudeCode358(t *testing.T) {
	raw, err := os.ReadFile("../../docs/cc-parity/captures/cc-2.1.358/automation/second-summary-request.txt")
	if err != nil {
		t.Fatal(err)
	}
	want := string(raw)
	got := summaryGuideFor("", true, true)
	if !strings.HasSuffix(want, got) {
		t.Fatalf("the request does not end with the guide:\n%s", got)
	}
	if lead := strings.TrimSuffix(want, got); len(lead) > 80 {
		t.Fatalf("the guide is missing its start: %q", lead)
	}
	if strings.Contains(summaryGuideFor("", false, false), summaryThisRequest) {
		t.Fatal("the first summary request has the passages of the second")
	}
	// An automatic compaction (live 2.1.358, probes a3, c1 and e1 of
	// 2026-12-30): the passage on the request itself is in the request
	// that reads the kept round too, with or without an earlier summary
	// (551 characters more); the request without that round has the
	// passage on an earlier summary alone.
	plain := guideFor(SummaryRequest{Auto: true})
	whole := guideFor(SummaryRequest{Auto: true, Whole: true})
	if len(whole)-len(plain) != 551 || !strings.Contains(whole, summaryThisRequest) || strings.Contains(whole, summaryEarlierListed) {
		t.Errorf("whole request: %d characters more", len(whole)-len(plain))
	}
	earlier := []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: summaryPreamble + " x"}}}}
	kept := guideFor(SummaryRequest{Auto: true, Messages: earlier})
	if len(kept)-len(plain) != 890 || strings.Contains(kept, summaryThisRequest) || !strings.Contains(kept, summaryEarlierListed) {
		t.Errorf("request after an earlier summary: %d characters more", len(kept)-len(plain))
	}
	if got := guideFor(SummaryRequest{Messages: earlier}); got != summaryGuideFor("", true, true) {
		t.Error("a second /compact lost a passage")
	}
}

// After a compaction the files the session used are named, not attached
// (Claude Code 2.1.358, live): before the summary of an automatic
// compaction, after that of a /compact.
func TestFileNotesBesideTheSummary(t *testing.T) {
	note := `<system-reminder>
Note: the file "/w/a.txt" was read or changed before this conversation was summarized. Its contents are not included here; use the Read tool if you need them.
</system-reminder>`
	for _, auto := range []bool{true, false} {
		it, err := NewCompactionItem("s", "t", Compaction{Summary: "<summary>x</summary>", Automatic: auto, NoteFiles: []string{"/w/a.txt"}})
		if err != nil {
			t.Fatal(err)
		}
		msgs, ok := MapCompaction(*it)
		if !ok || len(msgs) != 1 || len(msgs[0].Blocks) != 2 {
			t.Fatalf("%+v", msgs)
		}
		at := 1
		if auto {
			at = 0
		}
		if got := msgs[0].Blocks[at].(providers.TextBlock).Text; got != note {
			t.Fatalf("automatic %v: %q", auto, got)
		}
	}
	if got := mergeTools([]string{"Read"}, []string{"Bash", "Read"}); strings.Join(got, ",") != "Bash,Read" {
		t.Fatal(got)
	}
}

// After a /compact that kept messages the summary ends with one blank
// line before the sentence on them (Claude Code 2.1.358, live:
// auto-compact-kept once); an automatic one has the resume sentence
// between.
func TestSummaryTextKeptAfterACompactCommand(t *testing.T) {
	manual := SummaryText(Compaction{Summary: "<summary>x</summary>", Kept: true, TranscriptPath: "/h/t.jsonl"})
	if want := "read the full transcript at: /h/t.jsonl\n\nThe messages after this summary are the most recent messages from before compaction, kept verbatim."; !strings.Contains(manual, want) {
		t.Fatalf("after /compact: %q", manual)
	}
	auto := SummaryText(Compaction{Summary: "<summary>x</summary>", Kept: true, Automatic: true, TranscriptPath: "/h/t.jsonl"})
	if want := "do not preface with \"I'll continue\" or similar. Pick up the last task as if the break never happened.\n\nThe messages after this summary"; !strings.Contains(auto, "/h/t.jsonl\nContinue the conversation from where it left off") || !strings.Contains(auto, want) {
		t.Fatalf("automatic: %q", auto)
	}
}

// The conversation as sent opens with the history's messages also when
// the request moved the file notes and added the user context
// (agent: afterCompaction).
func TestStartsWithIgnoresNotesAndUserContext(t *testing.T) {
	text := func(role providers.Role, texts ...string) providers.Message {
		m := providers.Message{Role: role}
		for _, x := range texts {
			m.Blocks = append(m.Blocks, providers.TextBlock{Text: x})
		}
		return m
	}
	note := fileNoteHead + "/w/a.txt\" was read or changed before this conversation was summarized.\n</system-reminder>"
	history := []providers.Message{text(providers.RoleUser, "SUMMARY", note), text(providers.RoleAssistant, "ok"), text(providers.RoleUser, "record", "two")}
	sent := []providers.Message{text(providers.RoleUser, "SUMMARY"), text(providers.RoleAssistant, "ok"), text(providers.RoleUser, note, "CTX\n", "record", "two"),
		text(providers.RoleAssistant, "done")}
	if !startsWith(sent, history, []string{"CTX\n"}) {
		t.Fatal("the sent conversation does not open with the history")
	}
	if startsWith(sent, history, nil) {
		t.Fatal("a block that is no user context was passed over")
	}
	other := []providers.Message{text(providers.RoleUser, "SUMMARY", note), text(providers.RoleAssistant, "other")}
	if startsWith(sent, other, []string{"CTX\n"}) {
		t.Fatal("another conversation counts as the opening")
	}
	if startsWith(sent, nil, nil) || startsWith(sent[:1], history, nil) {
		t.Fatal("an empty or longer prefix counts")
	}
}

// A file read in the kept messages gets no note.
func TestFilesReadInKeptMessages(t *testing.T) {
	mk := func(name, args string) conversation.Item {
		it, err := conversation.New("s", "t", conversation.ToolCall, json.RawMessage(`{"call_id":"c","name":"`+name+`","arguments":`+args+`}`))
		if err != nil {
			t.Fatal(err)
		}
		return *it
	}
	got := filesRead([]conversation.Item{mk("Read", `{"file_path":"/w/other.txt"}`), mk("Bash", `{"command":"cat /w/x"}`), mk("Read", `{}`)})
	if len(got) != 1 || !got["/w/other.txt"] {
		t.Fatalf("%v", got)
	}
}

// The compaction prompt stands before the system messages that end the
// conversation (Claude Code 2.1.358, live: the summary request of
// auto-compact-kept edits ends "…tool result, prompt" and then the
// system message "The user hasn't heard from you in a while. …").
func TestForkSummaryPromptBeforeTrailingSystemMessages(t *testing.T) {
	text := func(role providers.Role, s string) providers.Message {
		return providers.Message{Role: role, Blocks: []providers.ContentBlock{providers.TextBlock{Text: s}}}
	}
	msgs := []providers.Message{text(providers.RoleUser, "go"), text(providers.RoleAssistant, "ok"), text(providers.RoleUser, "more"),
		text(providers.RoleSystem, "The user hasn't heard from you in a while.")}
	r := BuildForkSummaryRequest(SummaryRequest{Model: "m", Messages: msgs}, "sys", nil, nil, "", providers.PromptCache{})
	if n := len(r.Messages); n != 5 || r.Messages[3].Role != providers.RoleUser || !strings.HasPrefix(r.Messages[3].Text(), ForkSummaryMarker) || r.Messages[4].Role != providers.RoleSystem {
		t.Fatalf("%d messages: %+v", len(r.Messages), r.Messages)
	}
	if len(msgs) != 4 {
		t.Fatal("the conversation was changed")
	}
	// A model that gets the system messages as reminders: they join the
	// last tool result, the prompt is last (live, claude-sonnet-4-6,
	// parity run autocompact; OWN-122).
	r = BuildForkSummaryRequest(SummaryRequest{Model: "m", Messages: msgs, PromptLast: true}, "sys", nil, nil, "", providers.PromptCache{})
	if n := len(r.Messages); n != 5 || r.Messages[3].Role != providers.RoleSystem || !strings.HasPrefix(r.Messages[4].Text(), ForkSummaryMarker) {
		t.Fatalf("prompt last: %+v", r.Messages)
	}
	// Nothing but the prompt after a conversation that ends with the
	// model's or the user's words.
	r = BuildForkSummaryRequest(SummaryRequest{Model: "m", Messages: msgs[:2]}, "sys", nil, nil, "", providers.PromptCache{})
	if n := len(r.Messages); n != 3 || !strings.HasPrefix(r.Messages[2].Text(), ForkSummaryMarker) {
		t.Fatalf("%+v", r.Messages)
	}
}
