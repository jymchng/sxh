package transcript

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// read_file {path, offset, limit, pages}: "● Read(<path>)" then one row
// as Claude Code's Read renders its result (TOOL-20): "Read 23 lines",
// "Read image (3KB)", "Read PDF (1.2MB)", "Read 3 pages (1.2MB)",
// "Read 4 cells" or "No cells found in notebook". The content is for the
// model; ctrl+e in transcript mode (show all) adds a text read's lines.
func init() {
	RegisterTool("read_file", ToolRenderer{
		Title: "Read",
		Arg:   func(a json.RawMessage) string { return argString(a, "path") },
		Body:  readBody,
	})
}

// readSummary is the read data of a read_file result.
type readSummary struct {
	Type  string `json:"type"`
	Lines *int   `json:"lines"`
	Size  int64  `json:"size"`
	Cells int    `json:"cells"`
	Pages int    `json:"pages"`
}

func readBody(call, result *state.Item, c RenderCtx) []string {
	d := resultOf(result)
	out := d.output
	var rs readSummary
	_ = json.Unmarshal(d.read, &rs)
	var head span
	showContent := false
	switch rs.Type {
	case "image":
		head = plainSpan("Read image (" + ccBytes(rs.Size) + ")")
	case "pdf":
		head = plainSpan("Read PDF (" + ccBytes(rs.Size) + ")")
	case "pdf_pages":
		head = plainSpan("Read " + plural(rs.Pages, "page") + " (" + ccBytes(rs.Size) + ")")
	case "notebook":
		if rs.Cells < 1 {
			head = tokSpan(c.O.Theme, theme.Error, "No cells found in notebook")
		} else {
			head = plainSpan("Read " + plural(rs.Cells, "cell"))
		}
		showContent = true
	default:
		// A text read, or a result from before 0.1.9 (no read data):
		// count the lines of the output.
		n := 0
		if rs.Lines != nil {
			n = *rs.Lines
		} else if txt := strings.TrimRight(term.Sanitize(out, term.ToolOutput), "\n"); txt != "" {
			n = strings.Count(txt, "\n") + 1
		}
		head = plainSpan("Read " + plural(n, "line"))
		showContent = n > 0
	}
	rows := fitLines(resultBlock([]sline{{head}}, c), c.W)
	if c.O.ShowAll && showContent && out != "" {
		return append(rows, OutputPreview(out, false, c)...)
	}
	return rows
}

// ccBytes formats a size as Claude Code does ("512 bytes", "3KB",
// "1.2MB"): one decimal, dropped when zero.
func ccBytes(n int64) string {
	if n < 1024 {
		return strconv.FormatInt(n, 10) + " bytes"
	}
	units := []string{"KB", "MB", "GB"}
	v := float64(n) / 1024
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	return strings.TrimSuffix(strconv.FormatFloat(v, 'f', 1, 64), ".0") + units[i]
}
