package extmodule

import (
	"encoding/json"
	"os"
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
	if got := limitMCPOutput(small, tool, "srv", dir); got.Output != small.Output {
		t.Fatal("an output at the limit was changed")
	}
	large := tools.Result{Output: strings.Repeat("line of output\n", 8000), Data: map[string]any{"server": "srv"}} // 120,000 chars
	got := limitMCPOutput(large, tool, "srv", dir)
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
	one := limitMCPOutput(tools.Result{Output: strings.Repeat("y", 200_000)}, tool, "srv", dir)
	if !strings.Contains(one.Output, "(200,000 characters across 1 line)") ||
		!strings.Contains(one.Output, "Search within the file for specific content, and use jq if the content is JSON.\n") ||
		!strings.Contains(one.Output, "- Note: this file's lines are too long for Read's offset/limit chunking.") {
		t.Fatalf("one line:\n%s", one.Output)
	}

	// Files off: cut at four characters a token.
	t.Setenv("ENABLE_MCP_LARGE_OUTPUT_FILES", "false")
	t.Setenv("MAX_MCP_OUTPUT_TOKENS", "1000")
	cut := limitMCPOutput(tools.Result{Output: strings.Repeat("z", 5000)}, tool, "srv", dir)
	want := strings.Repeat("z", 4000) + "\n\n[OUTPUT TRUNCATED - exceeded 1000 token limit]\n\nThe tool output was truncated. If this MCP server provides pagination or filtering tools, use them to retrieve specific portions of the data. If pagination is not available, inform the user that you are working with truncated output and results may be incomplete."
	if cut.Output != want || cut.Data["output_truncated"] != true {
		t.Fatalf("cut:\n%.200s…", cut.Output)
	}

	// The tool's own size wins over the token limit, up to 500,000.
	own := mcp.Tool{Name: "t", Meta: map[string]json.RawMessage{"anthropic/maxResultSizeChars": json.RawMessage("900000")}}
	if got := limitMCPOutput(tools.Result{Output: strings.Repeat("a", 450_000)}, own, "srv", dir); len(got.Output) != 450_000 {
		t.Fatal("an output under the tool's own size was changed")
	}
	if got := limitMCPOutput(tools.Result{Output: strings.Repeat("a", 500_001)}, own, "srv", dir); got.Data["output_truncated"] != true {
		t.Fatal("an output over 500,000 characters was kept")
	}

	// Errors keep their first and last 5,000 characters.
	e := limitMCPOutput(tools.Result{Output: strings.Repeat("a", 6000) + strings.Repeat("b", 6000), IsError: true}, tool, "srv", dir)
	if e.Output != strings.Repeat("a", 5000)+"\n\n... [2000 characters truncated] ...\n\n"+strings.Repeat("b", 5000) {
		t.Fatalf("error: %d chars", len(e.Output))
	}
	short := strings.Repeat("c", 11_000)
	if e := limitMCPOutput(tools.Result{Output: short, IsError: true}, tool, "srv", dir); e.Output != short {
		t.Fatal("an error inside the slack was cut")
	}
}
