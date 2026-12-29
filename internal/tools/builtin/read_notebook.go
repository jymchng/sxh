package builtin

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/sxh-io/sxh/internal/jsjson"
	"io"
	"os"
	"strings"

	"github.com/sxh-io/sxh/internal/tools"
)

// notebookJQHint is Claude Code's pointer to reading part of a large
// notebook with the shell.
const notebookJQHint = `Use Bash with jq to read specific portions:
  cat <notebook_path> | jq '.cells[:20]' # First 20 cells
  cat <notebook_path> | jq '.cells[100:120]' # Cells 100-120
  cat <notebook_path> | jq '.cells | length' # Count total cells
  cat <notebook_path> | jq '.cells[] | select(.cell_type=="code") | .source' # All code sources`

// errNotebookTooLarge is Claude Code's refusal of a notebook over 100 MiB.
var errNotebookTooLarge = fmt.Sprintf("Notebook file exceeds the maximum size this tool can read (%s). %s", humanBytes(notebookMaxBytes), notebookJQHint)

// loadNotebook reads and parses a notebook file, with Claude Code's
// refusals for a file that is too large or is no notebook.
func loadNotebook(p string) (raw []byte, nb any, cells []*jsonObject, msg string) {
	f, err := os.Open(p)
	if err != nil {
		return nil, nil, nil, err.Error()
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, nil, nil, err.Error()
	}
	if !st.Mode().IsRegular() && !st.IsDir() {
		return nil, nil, nil, "Notebook path is not a regular file (device, FIFO, or socket)."
	}
	if st.Size() > notebookMaxBytes {
		return nil, nil, nil, errNotebookTooLarge
	}
	raw, err = io.ReadAll(io.LimitReader(f, notebookMaxBytes+1))
	if err != nil {
		return nil, nil, nil, err.Error()
	}
	if len(raw) > notebookMaxBytes {
		return nil, nil, nil, errNotebookTooLarge
	}
	nb, err = parseOrderedJSON([]byte(strings.TrimPrefix(string(raw), "\ufeff")))
	if err != nil {
		return raw, nil, nil, "Notebook file is not valid JSON (it may be truncated, corrupted, or still being written): " + notebookJSONError(raw, err)
	}
	cells, ok := notebookCells(nb)
	if !ok {
		return raw, nil, nil, errNotebookShape
	}
	return raw, nb, cells, ""
}

// notebook reads a notebook: its cells with their outputs (images as
// image blocks). A notebook that fits is returned whole, offset and
// limit ignored. One that is too large to read whole can be read in
// part (Claude Code 2.1.346, capture cc-2.1.346/notebook): offset is the
// first cell, counted from 1, and limit how many cells; the result then
// ends with "These are cells A to B of N.".
func (r *reader) notebook() (tools.Result, error) {
	raw, nb, cells, msg := loadNotebook(r.abs)
	if msg != "" {
		return r.fail(msg)
	}
	rendered := renderCells(nb, cells)
	// The size and token checks apply to the cells as Claude Code
	// serializes them.
	js := cellsJSON(rendered)
	maxBytes, maxTokens, _ := r.limits()
	total, first, last := len(rendered), 0, 0 // first, last: 1-based, of a partial read
	if int64(len(js)) > maxBytes {
		first = max(r.a.Offset, 1)
		if r.a.Limit <= 0 || first > total {
			return r.fail(fmt.Sprintf("Notebook content (%s) exceeds maximum allowed size (%s). It has %d cells. To read some of them, set offset to the first cell you want, counting from 1, and limit to how many cells. %s",
				humanBytes(int64(len(js))), humanBytes(maxBytes), total, notebookJQHint))
		}
		last = min(first+r.a.Limit-1, total)
		rendered = rendered[first-1 : last]
		js = cellsJSON(rendered)
		if int64(len(js)) > maxBytes {
			return r.fail(fmt.Sprintf("Notebook content (%s) exceeds maximum allowed size (%s). Those cells are too large together. Ask for fewer. %s",
				humanBytes(int64(len(js))), humanBytes(maxBytes), notebookJQHint))
		}
	}
	if tokens := r.tokensOf(string(js), ".ipynb", r.tokenCap()); tokens > maxTokens {
		return r.fail(fmt.Sprintf("File content (%d tokens) exceeds maximum allowed tokens (%d). Use offset and limit parameters to read specific portions of the file, or search for specific content instead of reading the whole file.%s",
			tokens, maxTokens, r.largeHint(0, tokens)))
	}
	r.record(raw, 0, 0, first > 0)

	// Claude Code's blocks: each cell, then its outputs ("\n" + text,
	// an image block); consecutive text blocks joined by "\n".
	var parts []tools.Part
	addText := func(s string) {
		if n := len(parts); n > 0 && parts[n-1].Type == tools.PartText {
			parts[n-1].Text += "\n" + s
			return
		}
		parts = append(parts, tools.Part{Type: tools.PartText, Text: s})
	}
	for _, c := range rendered {
		addText(cellText(c))
		unknown := false
		for _, o := range c.outputs {
			if o.unknown {
				unknown = true
				continue
			}
			if o.text != "" {
				addText("\n" + o.text)
			}
			if o.imageData != "" {
				parts = append(parts, tools.Part{Type: tools.PartImage, MediaType: o.imageType, Data: o.imageData})
			}
		}
		if unknown {
			addText("\nOutputs of an unknown type are not shown.")
		}
	}
	read := map[string]any{"type": "notebook", "cells": len(cells)}
	if first > 0 {
		addText(fmt.Sprintf("\nThese are cells %d to %d of %d.", first, last, total))
		read["first_cell"], read["last_cell"] = first, last
	}
	res := tools.Result{
		Output: tools.PartsText(parts),
		// The cells as Claude Code's tool_use_result lists them (2.1.358,
		// live, parity run oddtools).
		Data: map[string]any{"path": r.a.Path, "size": len(raw), "read": read, tools.DataToolUseResult: map[string]any{
			"type": "notebook", "file": map[string]any{"filePath": r.a.Path, "cells": json.RawMessage(js)}}},
	}
	for _, p := range parts {
		if p.Type != tools.PartText {
			res.Parts = parts
			break
		}
	}
	return res, nil
}

// sizeCell is a rendered cell in Claude Code's JSON, in its key order
// (parity capture read-state, the count_tokens body of a notebook).
type sizeCell struct {
	CellType       string       `json:"cellType"`
	Source         string       `json:"source"`
	ExecutionCount json.Number  `json:"execution_count,omitempty"`
	CellID         string       `json:"cell_id"`
	Language       string       `json:"language,omitempty"`
	Outputs        []sizeOutput `json:"outputs,omitempty"`
}

type sizeOutput struct {
	OutputType string     `json:"output_type,omitempty"`
	Text       string     `json:"text"`
	Image      *sizeImage `json:"image,omitempty"`
}

type sizeImage struct {
	ImageData string `json:"image_data"`
	MediaType string `json:"media_type"`
}

// cellsJSON is the rendered cells as Claude Code's JSON
// (JSON.stringify: no HTML escaping), which it checks for size and
// counts the tokens of.
func cellsJSON(cells []renderedCell) []byte {
	out := make([]sizeCell, 0, len(cells))
	for _, c := range cells {
		m := sizeCell{CellType: c.Type, Source: c.Source, ExecutionCount: c.execCount, CellID: c.ID, Language: c.Language}
		for _, o := range c.outputs {
			so := sizeOutput{OutputType: o.outputType, Text: o.text}
			if o.imageData != "" {
				so.Image = &sizeImage{ImageData: o.imageData, MediaType: o.imageType}
			}
			m.Outputs = append(m.Outputs, so)
		}
		out = append(out, m)
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(out)
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}

// notebookJSONError words a notebook's JSON syntax error as Claude
// Code's runtime does (live 2.1.358: "JSON Parse error: Expected '}'",
// "JSON Parse error: Unexpected EOF" for an empty file).
func notebookJSONError(raw []byte, err error) string {
	if msg := jsjson.ParseError(strings.TrimPrefix(string(raw), "\ufeff")); msg != "" {
		return msg
	}
	return err.Error()
}
