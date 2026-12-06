package builtin

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/sxh-io/sxh/internal/tools"
)

// notebookJQHint is Claude Code's pointer to reading part of a large
// notebook with the shell.
const notebookJQHint = `Use execute_shell with jq to read specific portions:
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
		return raw, nil, nil, "Notebook file is not valid JSON (it may be truncated, corrupted, or still being written): " + err.Error()
	}
	cells, ok := notebookCells(nb)
	if !ok {
		return raw, nil, nil, errNotebookShape
	}
	return raw, nb, cells, ""
}

// notebook reads a notebook: its cells with their outputs (images as
// image blocks), offset and limit ignored.
func (r *reader) notebook() (tools.Result, error) {
	raw, nb, cells, msg := loadNotebook(r.abs)
	if msg != "" {
		return r.fail(msg)
	}
	rendered := renderCells(nb, cells)
	// The size and token checks apply to the cells as Claude Code
	// serializes them.
	js, _ := json.Marshal(cellsForSize(rendered))
	maxBytes, maxTokens := r.limits()
	if int64(len(js)) > maxBytes {
		return r.fail(fmt.Sprintf("Notebook content (%s) exceeds maximum allowed size (%s). %s", humanBytes(int64(len(js))), humanBytes(maxBytes), notebookJQHint))
	}
	if tokens := estimateTokens(string(js), ".ipynb"); tokens > maxTokens {
		return r.fail(fmt.Sprintf("File content (%d tokens) exceeds maximum allowed tokens (%d). Use offset and limit parameters to read specific portions of the file, or search for specific content instead of reading the whole file.%s",
			tokens, maxTokens, r.largeHint(0, tokens)))
	}
	r.record(raw, 0, 0, false)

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
	res := tools.Result{
		Output: tools.PartsText(parts),
		Data: map[string]any{"path": r.a.Path, "size": len(raw), "read": map[string]any{
			"type": "notebook", "cells": len(cells),
		}},
	}
	for _, p := range parts {
		if p.Type != tools.PartText {
			res.Parts = parts
			break
		}
	}
	return res, nil
}

// cellsForSize is the rendered cells as Claude Code's JSON (for its size
// check).
func cellsForSize(cells []renderedCell) []map[string]any {
	out := make([]map[string]any, 0, len(cells))
	for _, c := range cells {
		m := map[string]any{"cellType": c.Type, "source": c.Source, "cell_id": c.ID}
		if c.Language != "" {
			m["language"] = c.Language
		}
		if len(c.outputs) > 0 {
			var outs []map[string]any
			for _, o := range c.outputs {
				om := map[string]any{"text": o.text}
				if o.imageData != "" {
					om["image"] = map[string]any{"image_data": o.imageData, "media_type": o.imageType}
				}
				outs = append(outs, om)
			}
			m["outputs"] = outs
		}
		out = append(out, m)
	}
	return out
}
