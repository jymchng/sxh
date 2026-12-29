package transcript

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// WebFetch {url, prompt, offset} and WebSearch {query, ...} (Claude
// Code's WebFetch and WebSearch, docs/cc-parity/web-tools.md):
//
//	● Fetch(https://example.com/docs)
//	  ⎿  Received 12.3KB (200 OK)
//
//	● Web Search("go 1.25 release notes")
//	  ⎿  Did 1 search in 4s
//
// The detailed view (ctrl+o) adds the fetch's answer under its row.
func init() {
	RegisterTool("WebFetch", ToolRenderer{
		Title: "Fetch",
		Arg:   func(a json.RawMessage) string { return argString(a, "url") },
		// The detailed view names both arguments (Claude Code 2.1.358,
		// live, ctrl+o): Fetch(url: "https://…", prompt: "…").
		ArgDetailed: func(a json.RawMessage) string {
			out := "url: " + strconv.Quote(argString(a, "url"))
			if p := argString(a, "prompt"); p != "" {
				out += ", prompt: " + strconv.Quote(p)
			}
			return out
		},
		Body: webFetchBody,
	})
	RegisterTool("WebSearch", ToolRenderer{
		Title: "Web Search",
		Arg: func(a json.RawMessage) string {
			if q := argString(a, "query"); q != "" {
				return `"` + q + `"`
			}
			return ""
		},
		Body: webSearchBody,
	})
}

// webData is the "web" summary of a web tool result.
type webData struct {
	Kind            string  `json:"kind"`
	Bytes           int64   `json:"bytes"`
	Code            int     `json:"code"`
	CodeText        string  `json:"code_text"`
	SearchCount     *int    `json:"search_count"`
	DurationSeconds float64 `json:"duration_seconds"`
	Results         []any   `json:"results"`
}

func webDataOf(result *state.Item) (webData, bool) {
	var c struct {
		Web *webData `json:"web"`
	}
	if result == nil || json.Unmarshal(result.Content, &c) != nil || c.Web == nil {
		return webData{}, false
	}
	return *c.Web, true
}

func webFetchBody(call, result *state.Item, c RenderCtx) []string {
	d, ok := webDataOf(result)
	if !ok {
		return nil
	}
	row := sline{plainSpan("Received "), {text: webFileSize(d.Bytes), sp: theme.Spec{Bold: true}},
		plainSpan(" (" + strconv.Itoa(d.Code) + " " + d.CodeText + ")")}
	rows := fitLines(resultBlock([]sline{row}, c), c.W)
	if c.O.Detailed {
		_, out, _ := toolResult(result)
		rows = append(rows, OutputPreview(out, false, c)...)
	}
	return rows
}

func webSearchBody(call, result *state.Item, c RenderCtx) []string {
	d, ok := webDataOf(result)
	if !ok {
		return nil
	}
	n := 0
	if d.SearchCount != nil {
		n = *d.SearchCount
	} else {
		for _, r := range d.Results {
			if _, isText := r.(string); !isText && r != nil {
				n++
			}
		}
	}
	return fitLines(resultBlock([]sline{{plainSpan(SearchSummary(n, d.DurationSeconds))}}, c), c.W)
}

// SearchSummary is Claude Code's WebSearch result row: "Did 1 search in
// 4s", "Did 3 searches", "Did no searches".
func SearchSummary(n int, seconds float64) string {
	what := "searches"
	if n == 1 {
		what = "search"
	}
	count := "no"
	if n > 0 {
		count = strconv.Itoa(n)
	}
	s := "Did " + count + " " + what
	if seconds >= 1 {
		s += " in " + shortDuration(time.Duration(seconds*float64(time.Second)))
	}
	return s
}

// shortDuration renders 4s, 1m 5s, 2m (Claude Code's formatDuration with
// hideTrailingZeros).
func shortDuration(d time.Duration) string {
	s := int64(d / time.Second)
	switch {
	case s < 60:
		return strconv.FormatInt(s, 10) + "s"
	case s < 3600:
		out := strconv.FormatInt(s/60, 10) + "m"
		if s%60 != 0 {
			out += " " + strconv.FormatInt(s%60, 10) + "s"
		}
		return out
	}
	out := strconv.FormatInt(s/3600, 10) + "h"
	if m := (s % 3600) / 60; m != 0 {
		out += " " + strconv.FormatInt(m, 10) + "m"
	}
	return out
}

// webFileSize is Claude Code's size formatter: "512 bytes", "12.3KB",
// "1.5MB".
func webFileSize(n int64) string {
	fixed := func(v float64) string {
		return strings.TrimSuffix(strconv.FormatFloat(v, 'f', 1, 64), ".0")
	}
	below := func(v float64) bool {
		f, _ := strconv.ParseFloat(strconv.FormatFloat(v, 'f', 1, 64), 64)
		return f < 1024
	}
	kb := float64(n) / 1024
	switch {
	case kb < 1:
		return strconv.FormatInt(n, 10) + " bytes"
	case below(kb):
		return fixed(kb) + "KB"
	case below(kb / 1024):
		return fixed(kb/1024) + "MB"
	}
	return fixed(kb/1024/1024) + "GB"
}
