package extmodule

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/tools"
)

// TestMCPOutputLimit (EXT-08 (3)): Claude Code 2.1.337's limit on an MCP
// tool's output: saved to a file over MAX_MCP_OUTPUT_TOKENS (25,000 by
// default), cut when files are off, a per-tool size from _meta, and the
// middle of a long error left out.
func TestMCPOutputLimit(t *testing.T) {
	dir := t.TempDir()
	tool := mcp.Tool{Name: "big dump"}
	small := tools.Result{Output: strings.Repeat("x", 100_000)} // 25,000 tokens: at the limit
	if got := limitMCPOutput(small, tool, "srv", dir, ""); got.Output != small.Output {
		t.Fatal("an output at the limit was changed")
	}
	large := tools.Result{Output: strings.Repeat("line of output\n", 8000), Data: map[string]any{"server": "srv"}} // 120,000 chars
	got := limitMCPOutput(large, tool, "srv", dir, "")
	path, _ := got.Data["output_file"].(string)
	if path == "" || !strings.HasPrefix(got.Output, "Error: result (120,000 characters across 8,000 lines) exceeds maximum allowed tokens. Output has been saved to "+path+".\nFormat: Plain text\n"+
		"Use offset and limit parameters to read specific portions of the file, search within it for specific content, and jq to make structured queries.\n"+
		"REQUIREMENTS FOR SUMMARIZATION/ANALYSIS/REVIEW:\n- You MUST read the content from the file at "+path+" in sequential chunks until 100% of the content has been read.\n") {
		t.Fatalf("saved message:\n%s", got.Output)
	}
	if !strings.Contains(path, "mcp-srv-big_dump-") || got.Data["server"] != "srv" || large.Data["output_file"] != nil {
		t.Fatalf("path %q data %v", path, got.Data)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != large.Output {
		t.Fatalf("saved file: %v, %d bytes", err, len(b))
	}
	// One long line: Read's offset/limit cannot chunk it.
	one := limitMCPOutput(tools.Result{Output: strings.Repeat("y", 200_000)}, tool, "srv", dir, "")
	if !strings.Contains(one.Output, "(200,000 characters across 1 line)") ||
		!strings.Contains(one.Output, "Search within the file for specific content, and use jq if the content is JSON.\n") ||
		!strings.Contains(one.Output, "- Note: this file's lines are too long for Read's offset/limit chunking.") {
		t.Fatalf("one line:\n%s", one.Output)
	}

	// Files off: cut at four characters a token.
	t.Setenv("ENABLE_MCP_LARGE_OUTPUT_FILES", "false")
	t.Setenv("MAX_MCP_OUTPUT_TOKENS", "1000")
	cut := limitMCPOutput(tools.Result{Output: strings.Repeat("z", 5000)}, tool, "srv", dir, "")
	want := strings.Repeat("z", 4000) + "\n\n[OUTPUT TRUNCATED - exceeded 1000 token limit]\n\nThe tool output was truncated. If this MCP server provides pagination or filtering tools, use them to retrieve specific portions of the data. If pagination is not available, inform the user that you are working with truncated output and results may be incomplete."
	if cut.Output != want || cut.Data["output_truncated"] != true {
		t.Fatalf("cut:\n%.200s…", cut.Output)
	}

	// The tool's own size wins over the token limit, up to 500,000.
	own := mcp.Tool{Name: "t", Meta: map[string]json.RawMessage{"anthropic/maxResultSizeChars": json.RawMessage("900000")}}
	if got := limitMCPOutput(tools.Result{Output: strings.Repeat("a", 450_000)}, own, "srv", dir, ""); len(got.Output) != 450_000 {
		t.Fatal("an output under the tool's own size was changed")
	}
	if got := limitMCPOutput(tools.Result{Output: strings.Repeat("a", 500_001)}, own, "srv", dir, ""); got.Data["output_truncated"] != true {
		t.Fatal("an output over 500,000 characters was kept")
	}

	// Errors keep their first and last 5,000 characters.
	e := limitMCPOutput(tools.Result{Output: strings.Repeat("a", 6000) + strings.Repeat("b", 6000), IsError: true}, tool, "srv", dir, "")
	if e.Output != strings.Repeat("a", 5000)+"\n\n... [2000 characters truncated] ...\n\n"+strings.Repeat("b", 5000) {
		t.Fatalf("error: %d chars", len(e.Output))
	}
	short := strings.Repeat("c", 11_000)
	if e := limitMCPOutput(tools.Result{Output: short, IsError: true}, tool, "srv", dir, ""); e.Output != short {
		t.Fatal("an error inside the slack was cut")
	}
}

// TestMCPOutputPersistAndTaskResult (Claude Code 2.1.346, probed;
// 08-mcp, D346-37): a foreground output over 50,000 characters but
// within the token limit becomes a <persisted-output> block naming
// tool-results/<tool_use_id>.txt, and so does one over the tool's own
// anthropic/maxResultSizeChars; a background call's result over its
// limit keeps 2,000 characters with "… [truncated]" and names the file
// with the complete output; within the tool's own limit it is at most
// 100,000 characters.
func TestMCPOutputPersistAndTaskResult(t *testing.T) {
	dir := t.TempDir()
	tool := mcp.Tool{Name: "dump"}
	if got := limitMCPOutput(tools.Result{Output: strings.Repeat("x", 50_000)}, tool, "srv", dir, "toolu_1"); len(got.Output) != 50_000 {
		t.Fatal("50,000 characters were changed")
	}
	out := strings.Repeat("0123456789", 6000) // 60,000
	got := limitMCPOutput(tools.Result{Output: out}, tool, "srv", dir, "toolu_1")
	path := filepath.Join(dir, "toolu_1.txt")
	if !strings.HasPrefix(got.Output, "<persisted-output>\nOutput too large (58.6KB). Full output saved to: "+path+"\n\nPreview (first 2KB):\n"+out[:2000]+"\n...\n</persisted-output>") || got.Data["output_file"] != path {
		t.Fatalf("persisted block:\n%.300s", got.Output)
	}
	if b, _ := os.ReadFile(path); string(b) != out {
		t.Fatal("the saved file is not the output")
	}
	own := mcp.Tool{Name: "t", Meta: map[string]json.RawMessage{"anthropic/maxResultSizeChars": json.RawMessage("200000")}}
	if got := limitMCPOutput(tools.Result{Output: strings.Repeat("a", 120_000)}, own, "srv", dir, "toolu_2"); len(got.Output) != 120_000 {
		t.Fatal("an output within the tool's own size was changed")
	}
	if got := limitMCPOutput(tools.Result{Output: strings.Repeat("a", 250_000)}, own, "srv", dir, "toolu_3"); !strings.HasPrefix(got.Output, "<persisted-output>\nOutput too large (") {
		t.Fatalf("over the tool's own size:\n%.200s", got.Output)
	}

	// Background results.
	if got := limitMCPTaskResult(strings.Repeat("b", 50_000), tool, "srv", dir); len(got) != 50_000 {
		t.Fatal("a background result of 50,000 characters was changed")
	}
	bg := limitMCPTaskResult(strings.Repeat("b", 60_000), tool, "srv", dir)
	head := strings.Repeat("b", 1987) + "\u2026 [truncated]"
	if !strings.HasPrefix(bg, head+"\n\n[The complete 60000-character output was saved to "+dir+"/mcp-task-result-") ||
		!strings.HasSuffix(bg, ".txt; read or search it for the portion truncated above.]") {
		t.Fatalf("background result:\n%.120s … %s", bg, bg[len(bg)-200:])
	}
	if got := limitMCPTaskResult(strings.Repeat("b", 99_000), own, "srv", dir); len(got) != 99_000 {
		t.Fatal("a background result within the tool's own size was changed")
	}
	if got := limitMCPTaskResult(strings.Repeat("b", 120_000), own, "srv", dir); utf16Units(got) != 100_000 || !strings.Contains(got, "\u2026 [truncated]\n\n[The complete 120000-character output was saved to ") {
		t.Fatalf("background result over 100,000: %d units", utf16Units(got))
	}
	if got := limitMCPTaskResult(strings.Repeat("b", 250_000), own, "srv", dir); !strings.HasPrefix(got, head+"\n\n[The complete 250000-character") {
		t.Fatalf("background result over the tool's own size:\n%.120s", got)
	}
	if got := limitMCPTaskResult(strings.Repeat("line\n", 24_000), tool, "srv", dir); !strings.HasPrefix(got, "Error: result (120,000 characters across 24,000 lines) exceeds maximum allowed tokens.") {
		t.Fatalf("background result over the token limit:\n%.200s", got)
	}
}
