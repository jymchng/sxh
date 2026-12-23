package history

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

func userItem(seq int64, text string) conversation.Item {
	it, _ := conversation.NewUserMessage("ses_x", "trn_x", text)
	it.Seq = seq
	return *it
}

func compItem(t *testing.T, seq int64, c Compaction) conversation.Item {
	t.Helper()
	it, err := NewCompactionItem("ses_x", "trn_c", c)
	if err != nil {
		t.Fatal(err)
	}
	it.Seq = seq
	return *it
}

func viewShape(items []conversation.Item) string {
	var parts []string
	for _, it := range items {
		if it.Type == ItemCompaction {
			c, _ := DecodeCompaction(it)
			parts = append(parts, "C:"+c.Summary)
			continue
		}
		var c struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(it.Content, &c)
		parts = append(parts, c.Text)
	}
	return strings.Join(parts, " ")
}

func TestViewFullCompactionStartsFromLatest(t *testing.T) {
	items := []conversation.Item{
		userItem(1, "a"), userItem(2, "b"),
		compItem(t, 3, Compaction{Summary: "s1", ThroughSeq: 2}),
		userItem(4, "c"),
		compItem(t, 5, Compaction{Summary: "s2", ThroughSeq: 4}),
		userItem(6, "d"),
	}
	if got := viewShape(View(items)); got != "C:s2 d" {
		t.Fatalf("view = %q", got)
	}
	if got := viewShape(View(items[:4])); got != "C:s1 c" {
		t.Fatalf("view after first compaction = %q", got)
	}
	// Nothing was removed from the input.
	if len(items) != 6 || items[0].Seq != 1 {
		t.Fatal("View must not modify its input")
	}
	if c, it, ok := LatestCompaction(items); !ok || c.Summary != "s2" || it.Seq != 5 {
		t.Fatalf("latest = %+v %v", c, ok)
	}
	if n := SummaryTokens(View(items)); n <= 0 {
		t.Fatalf("summary tokens = %d", n)
	}
}

func TestViewRangedCompactions(t *testing.T) {
	base := []conversation.Item{userItem(1, "a"), userItem(2, "b"), userItem(3, "c"), userItem(4, "d")}
	// "Summarize from here": turn at seq 3 to the end.
	from := append(append([]conversation.Item{}, base...), compItem(t, 5, Compaction{Summary: "tail", FromSeq: 3, ThroughSeq: 4, Scope: ScopeFrom}))
	if got := viewShape(View(from)); got != "a b C:tail" {
		t.Fatalf("from view = %q", got)
	}
	// Later items come after the summary.
	from = append(from, userItem(6, "e"))
	if got := viewShape(View(from)); got != "a b C:tail e" {
		t.Fatalf("from view with later item = %q", got)
	}
	// "Summarize up to here": everything before seq 3.
	upTo := append(append([]conversation.Item{}, base...), compItem(t, 5, Compaction{Summary: "head", ThroughSeq: 2, Scope: ScopeUpTo}))
	if got := viewShape(View(upTo)); got != "C:head c d" {
		t.Fatalf("up_to view = %q", got)
	}
	// A full compaction afterwards folds the ranged summary in.
	both := append(from, compItem(t, 7, Compaction{Summary: "all", ThroughSeq: 6}))
	if got := viewShape(View(both)); got != "C:all" {
		t.Fatalf("full over ranged = %q", got)
	}
	// Range selects the replaced part, earlier summaries included.
	if got := viewShape(Range(View(from), 3, 6)); got != "C:tail e" {
		t.Fatalf("range = %q", got)
	}
	// A malformed compaction item is ignored.
	bad := append(append([]conversation.Item{}, base...), conversation.Item{Type: ItemCompaction, Seq: 5, Content: json.RawMessage(`[1]`)})
	if got := viewShape(View(bad)); got != "a b c d" {
		t.Fatalf("malformed compaction changed the view: %q", got)
	}
}

func TestMapCompaction(t *testing.T) {
	msgs, ok := MapCompaction(compItem(t, 3, Compaction{Summary: " did things ", ThroughSeq: 2, Automatic: true}))
	if !ok || len(msgs) != 1 || msgs[0].Role != providers.RoleUser || !strings.Contains(msgs[0].Text(), "</system-reminder>\ndid things\nContinue the conversation") {
		t.Fatalf("mapped = %+v %v", msgs, ok)
	}
	if _, ok := MapCompaction(compItem(t, 3, Compaction{Summary: "  "})); ok {
		t.Fatal("empty summary must be skipped")
	}
	if _, ok := MapCompaction(userItem(1, "x")); ok {
		t.Fatal("non-compaction item must be skipped")
	}
}

func TestEstimates(t *testing.T) {
	// Claude Code 2.1.353's estimate (tokens_estimate.go), no longer
	// four bytes a token.
	if EstimateText("") != 0 || EstimateText("abcd") != 1 || EstimateText("abcde") != 1 || EstimateText("hello world") != 3 {
		t.Fatal("EstimateText")
	}
	msgs := []providers.Message{
		{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: strings.Repeat("x", 400)}}},
		{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{providers.ToolUseBlock{Name: "Read", Input: json.RawMessage(`{"path":"a"}`)}}},
		{Role: providers.RoleTool, Blocks: []providers.ContentBlock{providers.ToolResultBlock{Content: strings.Repeat("y", 40)}}},
	}
	if n := EstimateMessages(msgs); n < 300 || n > 350 {
		t.Fatalf("EstimateMessages = %d", n)
	}
	if EstimateTools([]providers.ToolDef{{Name: "t", Description: "dddd", InputSchema: json.RawMessage(`{}`)}}) <= 0 {
		t.Fatal("EstimateTools")
	}
	b := Breakdown{System: 1, Instructions: 2, Tools: 3, Messages: 4, CompactionSummary: 5, Memory: 6}
	if b.Total() != 21 {
		t.Fatalf("total = %d", b.Total())
	}
	if !ShouldCompact(80, 100, 0.8) || ShouldCompact(79, 100, 0.8) || ShouldCompact(500, 0, 0.8) || ShouldCompact(500, 100, 0) {
		t.Fatal("ShouldCompact")
	}
	if Threshold(200, 0.5) != 100 || Threshold(0, 0.5) != 0 {
		t.Fatal("Threshold")
	}
}

// scriptedProvider answers every call with fixed text.
type scriptedProvider struct {
	text  string
	err   error
	usage *providers.Usage
	last  providers.Request
}

func (p *scriptedProvider) Name() string     { return "scripted" }
func (p *scriptedProvider) Models() []string { return []string{"m"} }
func (p *scriptedProvider) CreateResponse(_ context.Context, req providers.Request) (providers.Stream, error) {
	p.last = req
	if p.err != nil {
		return nil, p.err
	}
	half := len(p.text) / 2
	msg := providers.Message{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{providers.TextBlock{Text: p.text}}}
	return &sliceStream{evs: []providers.StreamEvent{
		{Kind: providers.EventDelta, Delta: p.text[:half]},
		{Kind: providers.EventDelta, Delta: p.text[half:]},
		{Kind: providers.EventMessageComplete, Message: &msg, Usage: p.usage},
	}}, nil
}

type sliceStream struct {
	evs []providers.StreamEvent
	i   int
}

func (s *sliceStream) Next(ctx context.Context) (providers.StreamEvent, error) {
	if err := ctx.Err(); err != nil {
		return providers.StreamEvent{}, err
	}
	if s.i >= len(s.evs) {
		return providers.StreamEvent{}, providers.ErrStreamClosed
	}
	ev := s.evs[s.i]
	s.i++
	return ev, nil
}
func (s *sliceStream) Close() error { return nil }

func TestSummarize(t *testing.T) {
	prov := &scriptedProvider{text: "  <summary>the summary</summary>  ", usage: &providers.Usage{InputTokens: 10, OutputTokens: 3}}
	var streamed strings.Builder
	msgs := []providers.Message{
		{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "fix the bug"}}},
		{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{
			providers.TextBlock{Text: "looking"},
			providers.ToolUseBlock{CallID: "c1", Name: "Read", Input: json.RawMessage(`{"path":"main.go"}`)}}},
		{Role: providers.RoleTool, Blocks: []providers.ContentBlock{providers.ToolResultBlock{CallID: "c1", Content: strings.Repeat("z", 9000), IsError: true}}},
	}
	sum, usage, err := Summarize(context.Background(), SummaryRequest{
		Provider: prov, Model: "m", Messages: msgs, Instructions: "focus on the API",
		OnDelta: func(d string) { streamed.WriteString(d) },
	})
	if err != nil || sum != "<summary>the summary</summary>" || usage == nil || usage.InputTokens != 10 {
		t.Fatalf("summarize = %q %+v %v", sum, usage, err)
	}
	if streamed.String() != prov.text {
		t.Fatalf("streamed = %q", streamed.String())
	}
	req := prov.last
	if len(req.Tools) != 0 || len(req.Messages) != 1 || req.System != SummarySystem || req.Model != "m" {
		t.Fatalf("request shape wrong: %+v", req)
	}
	body := req.Messages[0].Text()
	for _, want := range []string{SummaryMarker, "focus on the API", "[user]\nfix the bug", "[assistant tool call Read]", "[tool error]", "bytes omitted"} {
		if !strings.Contains(body, want) {
			t.Errorf("request body lacks %q", want)
		}
	}
	if len(body) > 8000+len(summaryGuide("")) {
		t.Errorf("tool result was not shortened: %d bytes", len(body))
	}

	if _, _, err := Summarize(context.Background(), SummaryRequest{Provider: &scriptedProvider{text: "  "}}); !errors.Is(err, ErrEmptySummary) {
		t.Fatalf("empty summary err = %v", err)
	}
	if _, _, err := Summarize(context.Background(), SummaryRequest{Provider: &scriptedProvider{err: errors.New("boom")}}); err == nil {
		t.Fatal("provider error must surface")
	}
	if _, _, err := Summarize(context.Background(), SummaryRequest{}); err == nil {
		t.Fatal("missing provider must fail")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := Summarize(ctx, SummaryRequest{Provider: prov}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled summarize err = %v", err)
	}
}

func TestRenderTranscriptDropsOldest(t *testing.T) {
	var msgs []providers.Message
	for i := 0; i < 50; i++ {
		msgs = append(msgs, providers.Message{Role: providers.RoleUser,
			Blocks: []providers.ContentBlock{providers.TextBlock{Text: strings.Repeat("m", 100)}}})
	}
	msgs = append(msgs, providers.Message{Role: providers.RoleUser,
		Blocks: []providers.ContentBlock{providers.TextBlock{Text: "the newest message"}}})
	out := RenderTranscript(msgs, 1000)
	if !strings.Contains(out, "earlier messages omitted") || !strings.Contains(out, "the newest message") || len(out) > 1200 {
		t.Fatalf("transcript not bounded (%d bytes): %.80q", len(out), out)
	}
	// Clipping never splits a UTF-8 sequence.
	if c := clip(strings.Repeat("é", 1000), 101); !json.Valid([]byte(`"`+strings.ReplaceAll(c, "\n", " ")+`"`)) || strings.ContainsRune(c, '�') {
		t.Fatalf("clip broke UTF-8: %q", c)
	}
}

func exportItems(t *testing.T) []conversation.Item {
	t.Helper()
	mk := func(seq int64, typ conversation.ItemType, content string) conversation.Item {
		return conversation.Item{ID: domain.NewItemID(), SessionID: "ses_x", TurnID: "trn_x", Type: typ, Seq: seq,
			Content: json.RawMessage(content), CreatedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	}
	return []conversation.Item{
		mk(1, conversation.UserMessage, `{"text":"hello\nworld"}`),
		mk(2, conversation.AssistantMessage, `{"text":"hi <there>"}`),
		mk(3, conversation.ToolCall, `{"call_id":"c1","name":"Bash","arguments":{"command":"ls"}}`),
		mk(4, conversation.ToolResult, `{"call_id":"c1","output":"a.txt\n`+"```"+`","is_error":false}`),
		mk(5, conversation.ToolResult, `{"call_id":"c0","output":{"output":"legacy","is_error":true},"is_error":true}`),
		mk(6, conversation.UserMessage, `{"text":"also this","steered":true}`),
		mk(7, ItemCompaction, `{"summary":"short version","through_seq":6}`),
	}
}

func TestExportFormats(t *testing.T) {
	items := exportItems(t)
	md, err := Export(items, ExportOptions{Format: FormatMarkdown, Title: "demo", SessionID: "ses_x", WorkspacePath: "/w"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# demo", "- Session: `ses_x`", "## User\n\nhello\nworld", "## Assistant\n\nhi <there>",
		"### Tool call: Bash", `{"command":"ls"}`, "````\na.txt\n```\n````", "### Tool error\n\n```\nlegacy",
		"## User (sent while the agent was working)", "## Conversation compacted\n\nshort version"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown lacks %q\n%s", want, md)
		}
	}
	noTools, _ := Export(items, ExportOptions{Format: FormatMarkdown, OmitTools: true})
	if strings.Contains(noTools, "Tool") || !strings.Contains(noTools, "# sxh session") {
		t.Errorf("OmitTools markdown wrong:\n%s", noTools)
	}

	txt, err := Export(items, ExportOptions{Format: FormatText, Title: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"demo\n====", "> hello\n  world", `* Bash({"command":"ls"})`, "  | a.txt", "  ! legacy", "--- conversation compacted ---"} {
		if !strings.Contains(txt, want) {
			t.Errorf("text lacks %q\n%s", want, txt)
		}
	}

	jl, err := Export(items, ExportOptions{Format: FormatJSONL})
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(jl, "\n"), "\n")
	if len(lines) != len(items) {
		t.Fatalf("jsonl lines = %d", len(lines))
	}
	var row struct {
		ID, Type, CreatedAt string
		Seq                 int64
		Content             map[string]any
	}
	if err := json.Unmarshal([]byte(lines[1]), &row); err != nil {
		t.Fatal(err)
	}
	if row.Type != "assistant_message" || row.Seq != 2 || row.Content["text"] != "hi <there>" || !strings.Contains(lines[1], "<there>") {
		t.Fatalf("jsonl row = %+v / %s", row, lines[1])
	}

	if _, err := Export(items, ExportOptions{Format: "pdf"}); err == nil {
		t.Fatal("unknown format must fail")
	}
	if !ValidFormat("text") || ValidFormat("") {
		t.Fatal("ValidFormat")
	}
}

func TestOutputTextAndPreview(t *testing.T) {
	cases := map[string]string{
		`"plain"`:                           "plain",
		`{"output":"old","is_error":false}`: "old",
		`{"other":1}`:                       `{"other":1}`,
		``:                                  "",
	}
	for raw, want := range cases {
		if got := OutputText(json.RawMessage(raw)); got != want {
			t.Errorf("OutputText(%s) = %q, want %q", raw, got, want)
		}
	}
	if got := Preview("  fix\n the   bug in main.go ", 12); got != "fix the bug…" {
		t.Fatalf("preview = %q", got)
	}
	if got := Preview("héllo", 5); got != "héllo" {
		t.Fatalf("preview = %q", got)
	}
}

func TestBuildCheckpoints(t *testing.T) {
	mkTurn := func(input string, status turn.Status, meta map[string]string) *turn.Turn {
		tr := turn.New("ses_x", input)
		tr.Status = status
		for k, v := range meta {
			tr.Metadata[k] = v
		}
		return tr
	}
	prompt := mkTurn("fix   the bug\nplease", turn.Completed, nil)
	edits := mkTurn("add tests", turn.Completed, map[string]string{MetaSource: "user", turn.MetaPermissionMode: "plan"})
	compact := mkTurn("(compact)", turn.Completed, map[string]string{MetaKind: KindCompaction})
	monitor := mkTurn("build finished", turn.Completed, map[string]string{MetaSource: "monitor"})
	monitorEdit := mkTurn("lint failed", turn.Completed, map[string]string{MetaSource: "monitor"})
	rewound := mkTurn("hidden", turn.Completed, nil)
	queued := mkTurn("later", turn.Status("QUEUED"), nil)

	bounds := map[string]TurnBounds{
		edits.ID: {First: 5, Last: 9}, prompt.ID: {First: 1, Last: 4}, compact.ID: {First: 10, Last: 10},
		monitor.ID: {First: 11, Last: 12}, monitorEdit.ID: {First: 13, Last: 15}, queued.ID: {First: 16, Last: 16},
	}
	now := time.Now()
	snaps := []*sqlite.FileSnapshot{
		{TurnID: edits.ID, Path: "b.go"}, {TurnID: edits.ID, Path: "a.go"}, {TurnID: edits.ID, Path: "a.go"},
		{TurnID: edits.ID, Path: "big.bin", Skipped: SkipTooLarge},
		{TurnID: monitorEdit.ID, Path: "c.go"},
		{TurnID: prompt.ID, Path: "old.go", RestoredAt: &now},
	}
	cps := BuildCheckpoints([]*turn.Turn{edits, queued, rewound, monitorEdit, compact, monitor, prompt}, bounds, snaps, 16)
	if len(cps) != 3 {
		t.Fatalf("checkpoints = %d: %+v", len(cps), cps)
	}
	if cps[0].TurnID != prompt.ID || cps[0].InputPreview != "fix the bug ple…" || !cps[0].HasPrompt || len(cps[0].FilesChanged) != 0 {
		t.Fatalf("first checkpoint = %+v", cps[0])
	}
	if cps[1].TurnID != edits.ID || strings.Join(cps[1].FilesChanged, ",") != "a.go,b.go,big.bin" ||
		strings.Join(cps[1].Unrestorable, ",") != "big.bin" || cps[1].FirstSeq != 5 ||
		cps[1].PermissionMode != "plan" || cps[0].PermissionMode != "" {
		t.Fatalf("second checkpoint = %+v", cps[1])
	}
	if cps[2].TurnID != monitorEdit.ID || cps[2].HasPrompt || cps[2].Source != "monitor" {
		t.Fatalf("third checkpoint = %+v", cps[2])
	}
}

func TestBuildChanges(t *testing.T) {
	now := time.Now()
	snaps := []*sqlite.FileSnapshot{
		{TurnID: "t1", Path: "new.go", Existed: false, PostState: sqlite.PostFile, PostSHA256: "n1"},
		{TurnID: "t1", Path: "mod.go", Existed: true, SHA256: "m0", ArtifactID: "art_1", Size: 7, PostState: sqlite.PostFile, PostSHA256: "m1"},
		{TurnID: "t1", Path: "mod.go", Existed: true, SHA256: "m1", PostState: sqlite.PostFile, PostSHA256: "m2"},
		{TurnID: "t1", Path: "same.go", Existed: true, SHA256: "s", PostState: sqlite.PostFile, PostSHA256: "s"},
		{TurnID: "t1", Path: "tmp.go", Existed: false, PostState: sqlite.PostAbsent},
		{TurnID: "t2", Path: "gone.go", Existed: true, SHA256: "g", PostState: sqlite.PostAbsent, RestoredAt: &now},
		{TurnID: "t2", Path: "crash.go", Existed: true, SHA256: "c"},
		{TurnID: "t2", Path: "big.bin", Existed: true, Skipped: SkipTooLarge, PostState: sqlite.PostFile, PostSHA256: "b"},
		{TurnID: "t3", Path: "noop.go", Existed: true, SHA256: "s", PostState: sqlite.PostFile, PostSHA256: "s"},
	}
	got := BuildChanges(snaps)
	if len(got) != 2 || got[0].TurnID != "t1" || got[1].TurnID != "t2" {
		t.Fatalf("turns = %+v", got)
	}
	f := got[0].Files
	if len(f) != 2 || f[0].Path != "mod.go" || f[0].Status != ChangeModified || f[0].Calls != 2 ||
		f[0].BeforeSHA256 != "m0" || f[0].AfterSHA256 != "m2" || f[0].BeforeArtifactID != "art_1" || !f[0].Restorable {
		t.Fatalf("t1 files = %+v", f)
	}
	if f[1].Path != "new.go" || f[1].Status != ChangeAdded {
		t.Fatalf("t1 added = %+v", f[1])
	}
	g := got[1].Files
	if len(g) != 3 || g[0].Path != "big.bin" || g[0].Status != ChangeModified || g[0].Restorable || g[0].Skipped != SkipTooLarge {
		t.Fatalf("t2 files = %+v", g)
	}
	if g[1].Path != "crash.go" || g[1].Status != ChangeUnknown || g[2].Path != "gone.go" || g[2].Status != ChangeDeleted || !g[2].Rewound {
		t.Fatalf("t2 files = %+v", g)
	}
}

func TestTailStore(t *testing.T) {
	s := NewTailStore(10, 2)
	s.Append("ses_a", "trn_a", "c1", "Bash", "hello ")
	s.Append("ses_a", "trn_a", "c1", "Bash", "world!")
	tl, ok := s.Get("c1")
	if !ok || tl.Data != "llo world!" || tl.Offset != 2 || tl.Total != 12 || tl.Done || tl.Tool != "Bash" {
		t.Fatalf("tail = %+v %v", tl, ok)
	}
	s.Append("ses_b", "trn_b", "c2", "Bash", "x")
	if run := s.Running("ses_a"); len(run) != 1 || run[0].CallID != "c1" {
		t.Fatalf("running = %+v", run)
	}
	s.Finish("c1")
	if run := s.Running("ses_a"); len(run) != 0 {
		t.Fatalf("finished call still running: %+v", run)
	}
	if tl, _ := s.Get("c1"); !tl.Done {
		t.Fatal("Finish not recorded")
	}
	// A third call evicts the oldest.
	s.Append("ses_b", "trn_b", "c3", "Bash", "y")
	if _, ok := s.Get("c1"); ok {
		t.Fatal("oldest call must be evicted")
	}
	// Multi-byte output is never cut inside a rune.
	s.Append("ses_b", "trn_b", "c3", "Bash", strings.Repeat("é", 9))
	if tl, _ := s.Get("c3"); strings.ContainsRune(tl.Data, '�') || len(tl.Data) > 10 || tl.Offset+int64(len(tl.Data)) != tl.Total {
		t.Fatalf("utf8 tail = %+v", tl)
	}
	s.DropSession("ses_b")
	if _, ok := s.Get("c3"); ok {
		t.Fatal("DropSession left a tail")
	}
	// Ignored inputs and the nil store are safe.
	s.Append("ses_a", "t", "", "x", "data")
	s.Append("ses_a", "t", "c9", "x", "")
	if _, ok := s.Get("c9"); ok {
		t.Fatal("empty chunk created a tail")
	}
	var nilStore *TailStore
	nilStore.Append("s", "t", "c", "x", "d")
	nilStore.Finish("c")
	if _, ok := nilStore.Get("c"); ok || nilStore.Running("s") != nil {
		t.Fatal("nil store must be inert")
	}
}

func TestExportLocalCommandRecords(t *testing.T) {
	items := []conversation.Item{
		{ID: "i1", Seq: 1, Type: "local_command", Content: json.RawMessage(`{"command":"export","args":"notes","stdout":"Conversation exported to /w/notes.txt"}`)},
		{ID: "i2", Seq: 2, Type: "local_command", Content: json.RawMessage(`{"command":"export","args":"","stdout":"Export cancelled"}`)},
	}
	txt, _ := Export(items, ExportOptions{Format: FormatText})
	for _, want := range []string{"> /export notes\n  ⎿  Conversation exported to /w/notes.txt\n", "> /export\n  ⎿  Export cancelled\n"} {
		if !strings.Contains(txt, want) {
			t.Errorf("text lacks %q\n%s", want, txt)
		}
	}
	if strings.Contains(txt, "! export") {
		t.Errorf("a record exported as a shell command:\n%s", txt)
	}
	md, _ := Export(items, ExportOptions{Format: FormatMarkdown})
	if !strings.Contains(md, "## Command\n\n```\n/export notes\n```\n\n```\nConversation exported to /w/notes.txt\n```") {
		t.Errorf("markdown:\n%s", md)
	}
}

// PROMPT: the compaction prompt is Claude Code 2.1.341's, as captured
// live (`/compact keep it short`, docs/cc-parity/captures/cc-2.1.341/):
// no <analysis> draft, and the checks paragraph before the user's
// instructions.
func TestCompactionPromptMatchesClaudeCode(t *testing.T) {
	want, err := os.ReadFile("testdata/compact-prompt.txt")
	if err != nil {
		t.Fatal(err)
	}
	if got := ForkSummaryMarker + "\n\n" + summaryGuide(""); got != string(want) {
		t.Fatalf("compaction prompt drifted:\n got %q\nwant %q", got, want)
	}
	if got := summaryGuide("focus on tests"); !strings.Contains(got, "</example>\n\nThe next context cannot see what happened here, so record in the summary each check that was run and what it showed, pass or fail, and anything you changed that you did not create.\n\nAdditional Instructions:\nfocus on tests\n\nREMINDER: Do NOT call any tools. Respond with plain text only \u2014 a <summary> block.") {
		t.Fatalf("instructions: %q", got[len(got)-300:])
	}
}

// PROMPT: the summary reaches the model as Claude Code's message does.
func TestSummaryTextAsClaudeCode(t *testing.T) {
	got := SummaryText(Compaction{Summary: "<analysis>\nthinking\n</analysis>\n\n<summary>\n1. Primary Request:\n   fix it\n\n\n2. Next\n</summary>", ToolsUsed: []string{"Bash", "Read"}, Kept: true, Automatic: true})
	want := "This session is being continued from a previous conversation that ran out of context. The summary below covers the earlier portion of the conversation.\n\n<system-reminder>\n<tools-used-before-summary>Bash, Read</tools-used-before-summary>\n</system-reminder>\nSummary:\n1. Primary Request:\n   fix it\n\n2. Next\nContinue the conversation from where it left off without asking the user any further questions. Resume directly — do not acknowledge the summary, do not recap what was happening, do not preface with \"I'll continue\" or similar. Pick up the last task as if the break never happened.\n\nThe messages after this summary are the most recent messages from before compaction, kept verbatim. The summary was written without seeing them, so something it says has not happened yet may already have happened in them."
	if got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

// PROMPT-22: the summary message ends as Claude Code's does, with the
// transcript file to read for details (capture 125-after-compaction).
func TestSummaryTextTranscriptPathAsClaudeCode(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "summary-message-125.txt"))
	if err != nil {
		t.Fatal(err)
	}
	want := string(raw)
	tools := want[strings.Index(want, "<tools-used-before-summary>")+len("<tools-used-before-summary>") : strings.Index(want, "</tools-used-before-summary>")]
	body := want[strings.Index(want, "Summary:\n")+len("Summary:\n") : strings.Index(want, summaryTranscript)]
	const marker = "read the full transcript at: "
	rest := want[strings.Index(want, marker)+len(marker):]
	path := rest[:strings.Index(rest, "\n")]
	got := SummaryText(Compaction{Summary: "<summary>\n" + body + "\n</summary>", ToolsUsed: strings.Split(tools, ", "), Kept: true, TranscriptPath: path, Automatic: true})
	if got != want {
		i := 0
		for i < len(got) && i < len(want) && got[i] == want[i] {
			i++
		}
		t.Fatalf("differs at %d:\n got …%q\nwant …%q", i, got[max(0, i-80):min(len(got), i+120)], want[max(0, i-80):min(len(want), i+120)])
	}
}
