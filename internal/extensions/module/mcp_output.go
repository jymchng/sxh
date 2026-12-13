package extmodule

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/tools"
)

// The size limit of an MCP tool's output (EXT-08 (3)), as Claude Code
// 2.1.337 (chunk of Vro, yKo, X2r, xf, Qsd, Pb):
//
//   - the limit is MAX_MCP_OUTPUT_TOKENS, 25,000 by default; tokens are
//     estimated at four characters each (sxh cannot ask the provider for
//     a count, so the estimate decides, as Claude Code does when the
//     count fails);
//   - an output over the limit is saved to the session's tool-results
//     folder and the model gets "Error: result (N characters across M
//     lines) exceeds maximum allowed tokens. Output has been saved to
//     <path>." with the reading instructions;
//   - with ENABLE_MCP_LARGE_OUTPUT_FILES=false, or when the file cannot
//     be written and nothing else can hold it, the output is cut at four
//     characters a token and "[OUTPUT TRUNCATED - exceeded N token
//     limit]" follows;
//   - a tool whose _meta["anthropic/maxResultSizeChars"] is set keeps up
//     to that many characters (at most 500,000) in the conversation
//     instead;
//   - an error longer than 10,000 characters (plus 1,024 of slack) keeps
//     its first and last 5,000 around "... [N characters truncated] ...".
//
// Sizes count UTF-16 code units, as JavaScript string lengths do.
const (
	mcpOutputTokensDefault = 25000
	mcpCharsPerToken       = 4
	mcpMaxResultSizeCap    = 500000
	mcpMetaMaxResultSize   = "anthropic/maxResultSizeChars"
	mcpErrorKeep           = 10000
	mcpErrorSlack          = 1024
	// mcpReadChunkChars is Claude Code's te: 80% of the Read tool's
	// 25,000-token limit, in characters.
	mcpReadChunkChars  = 80000
	mcpTruncatedPrefix = "[OUTPUT TRUNCATED - exceeded "
	// mcpPersistChars is the size over which an output within the token
	// limit is saved to a file (Claude Code 2.1.346, probed: 50,000
	// characters arrive whole, 50,001 as a <persisted-output> block).
	mcpPersistChars = 50000
	// mcpWarnTokens is the estimate over which clients show "Large MCP
	// response (~Nk tokens)" (Claude Code: strictly over 10,000).
	mcpWarnTokens = 10000
	// A background MCP call's result (Claude Code 2.1.346, probed): over
	// its limit (mcpPersistChars, or the tool's maxResultSizeChars) the
	// notification keeps mcpTaskHeadChars characters with the
	// truncation mark; within the limit it is at most mcpTaskMaxChars.
	mcpTaskHeadChars = 2000
	mcpTaskMaxChars  = 100000
	mcpTaskTruncated = "\u2026 [truncated]"
)

// limitMCPTaskResult is what the model reads of a background MCP
// call's result (Claude Code 2.1.346, D346-37): whole within the limit
// (50,000 characters, or the tool's anthropic/maxResultSizeChars up to
// 500,000) and 100,000 characters; otherwise the complete output is
// saved under the session's tool-results folder and the notification
// keeps its head, "… [truncated]" and where the file is. Without the
// tool's own limit an output over the token limit gets the foreground's
// "exceeds maximum allowed tokens" text.
func limitMCPTaskResult(output string, t mcp.Tool, server, dir string) string {
	size := utf16Units(output)
	limit := mcpPersistChars
	if keep := mcpMaxResultSize(t); keep > 0 {
		limit = keep
	} else if (size+mcpCharsPerToken/2)/mcpCharsPerToken > mcpOutputTokens() {
		return limitMCPOutput(tools.Result{Output: output}, t, server, dir, "").Output
	}
	if size <= limit && size <= mcpTaskMaxChars {
		return output
	}
	note := ""
	if dir != "" && mcpLargeOutputFiles() {
		var rnd [3]byte
		_, _ = rand.Read(rnd[:])
		path := filepath.Join(dir, fmt.Sprintf("mcp-task-result-%d-%s.txt", time.Now().UnixMilli(), hex.EncodeToString(rnd[:])))
		if err := os.MkdirAll(dir, 0o700); err == nil {
			if err := os.WriteFile(path, []byte(output), 0o600); err == nil {
				note = fmt.Sprintf("\n\n[The complete %d-character output was saved to %s; read or search it for the portion truncated above.]", size, path)
			}
		}
	}
	total := mcpTaskHeadChars
	if size <= limit {
		// Within the tool's own limit: the whole notification body is
		// mcpTaskMaxChars characters.
		total = mcpTaskMaxChars - utf16Units(note)
	}
	return utf16Head(output, total-utf16Units(mcpTaskTruncated)) + mcpTaskTruncated + note
}

// mcpOutputTokens is Claude Code's Vro.
func mcpOutputTokens() int {
	if n, err := strconv.Atoi(strings.TrimSpace(envx.Get("MAX_MCP_OUTPUT_TOKENS"))); err == nil && n > 0 {
		return n
	}
	return mcpOutputTokensDefault
}

// mcpLargeOutputFiles is false only for ENABLE_MCP_LARGE_OUTPUT_FILES
// set to a false value.
func mcpLargeOutputFiles() bool {
	switch strings.ToLower(strings.TrimSpace(envx.Get("ENABLE_MCP_LARGE_OUTPUT_FILES"))) {
	case "0", "false", "no", "off":
		return false
	}
	return true
}

func utf16Units(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// utf16Head and utf16Tail cut s to its first or last n UTF-16 units,
// never splitting a surrogate pair (Claude Code's oe and Sl).
func utf16Head(s string, n int) string {
	if n <= 0 {
		return ""
	}
	used := 0
	for i, r := range s {
		w := utf16.RuneLen(r)
		if w < 0 {
			w = 1
		}
		if used+w > n {
			return s[:i]
		}
		used += w
	}
	return s
}

func utf16Tail(s string, n int) string {
	total := utf16Units(s)
	if n <= 0 {
		return ""
	}
	if total <= n {
		return s
	}
	skip := total - n
	used := 0
	for i, r := range s {
		if used >= skip {
			return s[i:]
		}
		w := utf16.RuneLen(r)
		if w < 0 {
			w = 1
		}
		used += w
	}
	return ""
}

// mcpTruncationNote is Claude Code's h().
func mcpTruncationNote(limit int) string {
	return fmt.Sprintf("\n\n%s%d token limit]\n\nThe tool output was truncated. If this MCP server provides pagination or filtering tools, use them to retrieve specific portions of the data. If pagination is not available, inform the user that you are working with truncated output and results may be incomplete.", mcpTruncatedPrefix, limit)
}

// mcpErrorText is Claude Code's Pb: the middle of a long error is left
// out.
func mcpErrorText(s string) string {
	n := utf16Units(s)
	if n <= mcpErrorKeep+mcpErrorSlack {
		return s
	}
	head, tail := mcpErrorKeep/2, mcpErrorKeep-mcpErrorKeep/2
	return utf16Head(s, head) + fmt.Sprintf("\n\n... [%d characters truncated] ...\n\n", n-head-tail) + utf16Tail(s, tail)
}

// mcpMaxResultSize reads a tool's _meta["anthropic/maxResultSizeChars"]
// (0 when absent or not a positive number).
func mcpMaxResultSize(t mcp.Tool) int {
	raw, ok := t.Meta[mcpMetaMaxResultSize]
	if !ok {
		return 0
	}
	var f float64
	if json.Unmarshal(raw, &f) != nil || f <= 0 {
		return 0
	}
	return int(min(f, mcpMaxResultSizeCap))
}

func groupThousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

var mcpFileNameUnsafe = regexp.MustCompile(`[^a-zA-Z0-9_-]`)

// mcpSavedMessage is Claude Code's Qsd for a plain-text result (its
// default wording, without MCP_TRUNCATION_PROMPT_OVERRIDE).
func mcpSavedMessage(path, text string) string {
	lines := strings.Split(text, "\n")
	if len(lines) > 1 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	maxLen := 0
	for _, l := range lines {
		maxLen = max(maxLen, utf16Units(l))
	}
	unit := "lines"
	if len(lines) == 1 {
		unit = "line"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Error: result (%s characters across %s %s) exceeds maximum allowed tokens. Output has been saved to %s.\nFormat: Plain text\n",
		groupThousands(utf16Units(text)), groupThousands(len(lines)), unit, path)
	note := ""
	if len(lines) > 1 && maxLen <= mcpReadChunkChars {
		b.WriteString("Use offset and limit parameters to read specific portions of the file, search within it for specific content, and jq to make structured queries.\n")
	} else {
		b.WriteString("Search within the file for specific content, and use jq if the content is JSON.\n")
		note = "- Note: this file's lines are too long for Read's offset/limit chunking. If a shell tool is available, slice by character range (e.g. python read()[A:B], dd, or cut -c) instead.\n"
	}
	b.WriteString("REQUIREMENTS FOR SUMMARIZATION/ANALYSIS/REVIEW:\n")
	b.WriteString("- You MUST read the content from the file at " + path + " in sequential chunks until 100% of the content has been read.\n")
	b.WriteString(note)
	b.WriteString("- If you receive truncation warnings when reading the file, reduce the chunk size until you have read 100% of the content without truncation.\n")
	b.WriteString("- Before producing ANY summary or analysis, you MUST explicitly describe what portion of the content you have read. ***If you did not read the entire content, you MUST explicitly state this.***\n")
	b.WriteString("- If after a few attempts you cannot read the file (file not found, lines too long for Read's offset/limit, no shell access), STOP retrying. Summarize what you were able to read, explicitly state which portion you could not read and why, and proceed.\n")
	return b.String()
}

// limitMCPOutput applies the limit to a call's result. dir is the
// session's tool-results folder ("" = none: the output is cut).
func limitMCPOutput(res tools.Result, t mcp.Tool, server, dir, callID string) tools.Result {
	if res.IsError {
		res.Output = mcpErrorText(res.Output)
		return res
	}
	limit := mcpOutputTokens()
	size := utf16Units(res.Output)
	cutAt := limit * mcpCharsPerToken
	keep := mcpMaxResultSize(t)
	persist := false
	switch {
	case keep > 0:
		// The tool sets its own size: nothing is saved below it, and
		// the token limit does not apply (Claude Code 2.1.346, probed).
		if size <= keep {
			return res
		}
		cutAt, persist = keep, true
	case (size+mcpCharsPerToken/2)/mcpCharsPerToken > limit:
	case size > mcpPersistChars:
		// Under the token limit but over 50,000 characters: the output
		// goes to a file and the model gets its first 2 KB.
		persist = true
	default:
		return res
	}
	data := map[string]any{}
	for k, v := range res.Data {
		data[k] = v
	}
	data["output_chars"] = size
	res.Data = data
	if persist && mcpLargeOutputFiles() && dir != "" && callID != "" {
		path := filepath.Join(dir, mcpFileNameUnsafe.ReplaceAllString(callID, "_")+".txt")
		if err := os.MkdirAll(dir, 0o700); err == nil {
			if err := os.WriteFile(path, []byte(res.Output), 0o600); err == nil {
				res.Output = hooks.PersistedOutput(res.Output, path)
				data["output_file"] = path
				return res
			}
		}
	}
	if persist && keep == 0 {
		return res // within the token limit and nowhere to save it
	}
	cut := func() tools.Result {
		res.Output = utf16Head(res.Output, cutAt) + mcpTruncationNote(limit)
		data["output_truncated"] = true
		return res
	}
	if !mcpLargeOutputFiles() || dir == "" {
		return cut()
	}
	var rnd [3]byte
	_, _ = rand.Read(rnd[:])
	name := fmt.Sprintf("mcp-%s-%s-%d-%s.txt", mcpFileNameUnsafe.ReplaceAllString(server, "_"),
		mcpFileNameUnsafe.ReplaceAllString(t.Name, "_"), time.Now().UnixMilli(), hex.EncodeToString(rnd[:]))
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return cut()
	}
	if err := os.WriteFile(path, []byte(res.Output), 0o600); err != nil {
		res.Output = fmt.Sprintf("Error: result (%s characters) exceeds maximum allowed tokens. Failed to save output to file: %v. If this MCP server provides pagination or filtering tools, use them to retrieve specific portions of the data.",
			groupThousands(size), err)
		return res
	}
	res.Output = mcpSavedMessage(path, res.Output)
	data["output_file"] = path
	return res
}
