package builtin

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Jupyter notebooks as Claude Code's Read renders them and its
// NotebookEdit changes them (2.1.336). A notebook is kept as an ordered
// JSON value so that an edit writes the other cells and keys back in
// their order, as JSON.stringify(notebook, null, 1) does.

// notebookMaxBytes bounds a notebook read or written (Claude Code: 100 MiB).
const notebookMaxBytes = 100 << 20

// notebookOutputsMax bounds the text and image data of a cell's outputs
// shown by Read (Claude Code: 10000 characters).
const notebookOutputsMax = 10000

// notebookOutputTextMax bounds one output's text (Claude Code: the shell
// output limit, BASH_MAX_OUTPUT_LENGTH, 30000 by default).
const notebookOutputTextMax = 30000

// errNotebookShape is Claude Code's text for JSON that is no notebook.
const errNotebookShape = `Notebook file is not a valid Jupyter notebook (top-level "cells" must be an array of cell objects, each with a string or string-array "source").`

// jsonObject is a JSON object that keeps its key order.
type jsonObject struct {
	keys []string
	vals map[string]any
}

func newJSONObject() *jsonObject { return &jsonObject{vals: map[string]any{}} }

func (o *jsonObject) get(k string) (any, bool) {
	v, ok := o.vals[k]
	return v, ok
}

func (o *jsonObject) set(k string, v any) {
	if _, ok := o.vals[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.vals[k] = v
}

func (o *jsonObject) del(k string) {
	if _, ok := o.vals[k]; !ok {
		return
	}
	delete(o.vals, k)
	for i, kk := range o.keys {
		if kk == k {
			o.keys = append(o.keys[:i], o.keys[i+1:]...)
			break
		}
	}
}

// parseOrderedJSON decodes JSON into *jsonObject, []any, string,
// json.Number, bool and nil.
func parseOrderedJSON(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := decodeOrdered(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("unexpected data after the top-level value")
	}
	return v, nil
}

func decodeOrdered(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			o := newJSONObject()
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				k, _ := kt.(string)
				v, err := decodeOrdered(dec)
				if err != nil {
					return nil, err
				}
				o.set(k, v)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return o, nil
		case '[':
			arr := []any{}
			for dec.More() {
				v, err := decodeOrdered(dec)
				if err != nil {
					return nil, err
				}
				arr = append(arr, v)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return arr, nil
		}
		return nil, fmt.Errorf("unexpected %v", t)
	default:
		return t, nil
	}
}

// stringifyJSON writes v as JSON.stringify(v, null, indent) does.
func stringifyJSON(v any, indent int) string {
	var b strings.Builder
	writeJSON(&b, v, indent, 0)
	return b.String()
}

func writeJSON(b *strings.Builder, v any, indent, depth int) {
	nl := func(d int) {
		if indent > 0 {
			b.WriteByte('\n')
			b.WriteString(strings.Repeat(" ", indent*d))
		}
	}
	switch t := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		b.WriteString(strconv.FormatBool(t))
	case json.Number:
		b.WriteString(jsNumber(t))
	case float64:
		b.WriteString(jsNumber(json.Number(strconv.FormatFloat(t, 'g', -1, 64))))
	case int:
		b.WriteString(strconv.Itoa(t))
	case string:
		writeJSString(b, t)
	case []any:
		if len(t) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteByte('[')
		for i, e := range t {
			if i > 0 {
				b.WriteByte(',')
			}
			nl(depth + 1)
			writeJSON(b, e, indent, depth+1)
		}
		nl(depth)
		b.WriteByte(']')
	case *jsonObject:
		if len(t.keys) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteByte('{')
		for i, k := range t.keys {
			if i > 0 {
				b.WriteByte(',')
			}
			nl(depth + 1)
			writeJSString(b, k)
			b.WriteByte(':')
			if indent > 0 {
				b.WriteByte(' ')
			}
			writeJSON(b, t.vals[k], indent, depth+1)
		}
		nl(depth)
		b.WriteByte('}')
	default:
		raw, _ := json.Marshal(t)
		b.Write(raw)
	}
}

// jsNumber prints a JSON number as JavaScript prints the double it
// parses to (1.0 -> 1, 1e3 -> 1000); integers keep their digits.
func jsNumber(n json.Number) string {
	s := string(n)
	if !strings.ContainsAny(s, ".eE") {
		return s
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return s
	}
	if f == float64(int64(f)) && f < 1e21 && f > -1e21 {
		return strconv.FormatInt(int64(f), 10)
	}
	return strconv.FormatFloat(f, 'g', -1, 64)
}

// writeJSString quotes a string as JSON.stringify does: only '"', '\\'
// and control characters are escaped (lowercase \u00xx).
func writeJSString(b *strings.Builder, s string) {
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				fmt.Fprintf(b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
}

// notebookCells returns the cells of a parsed notebook when it has
// Claude Code's shape: "cells" an array of objects whose "source" is a
// string or an array of strings.
func notebookCells(nb any) ([]*jsonObject, bool) {
	o, ok := nb.(*jsonObject)
	if !ok {
		return nil, false
	}
	raw, ok := o.get("cells")
	arr, isArr := raw.([]any)
	if !ok || !isArr {
		return nil, false
	}
	cells := make([]*jsonObject, 0, len(arr))
	for _, c := range arr {
		co, ok := c.(*jsonObject)
		if !ok {
			return nil, false
		}
		src, _ := co.get("source")
		switch s := src.(type) {
		case string:
		case []any:
			for _, e := range s {
				if _, ok := e.(string); !ok {
					return nil, false
				}
			}
		default:
			return nil, false
		}
		cells = append(cells, co)
	}
	return cells, true
}

// joinSource is a cell's source (or an output's text) as one string.
func joinSource(v any) string {
	switch s := v.(type) {
	case string:
		return s
	case []any:
		var b strings.Builder
		for _, e := range s {
			if t, ok := e.(string); ok {
				b.WriteString(t)
			}
		}
		return b.String()
	}
	return ""
}

func strField(o *jsonObject, k string) string {
	v, _ := o.get(k)
	s, _ := v.(string)
	return s
}

// notebookLanguage is the notebook's language (python by default).
func notebookLanguage(nb any) string {
	if o, ok := nb.(*jsonObject); ok {
		if md, ok := o.vals["metadata"].(*jsonObject); ok {
			if li, ok := md.vals["language_info"].(*jsonObject); ok {
				if n := strField(li, "name"); n != "" {
					return n
				}
			}
		}
	}
	return "python"
}

// cellID is a cell's id, or "cell-<index>" for a cell without one.
func cellID(c *jsonObject, i int) string {
	if id := strField(c, "id"); id != "" {
		return id
	}
	return "cell-" + strconv.Itoa(i)
}

// findCell is Claude Code's cell lookup for NotebookEdit: the index of
// the cell to change (for insert, the index the new cell takes), or its
// refusal. A "cell-N" id names the cell at index N when no cell has that
// id.
func findCell(cells []*jsonObject, id, mode string) (int, string) {
	insert := mode == "insert"
	if id == "" {
		if insert {
			return 0, ""
		}
		return 0, "Cell ID must be specified when not inserting a new cell."
	}
	idx := -1
	for i, c := range cells {
		if strField(c, "id") == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		n, ok := strings.CutPrefix(id, "cell-")
		if !ok || n == "" || strings.Trim(n, "0123456789") != "" {
			return 0, fmt.Sprintf("Cell with ID %q not found in notebook.", id)
		}
		idx, _ = strconv.Atoi(n)
		if idx >= len(cells) {
			return 0, fmt.Sprintf("Cell with index %d does not exist in notebook.", idx)
		}
	}
	if insert {
		return idx + 1, ""
	}
	return idx, ""
}

// nbOutput is one cell output as Read shows it.
type nbOutput struct {
	outputType string // the output's output_type
	text       string
	imageData  string // base64
	imageType  string
	unknown    bool
}

// renderedCell is one cell as Read shows it.
type renderedCell struct {
	ID       string `json:"cell_id"`
	Type     string `json:"cellType"`
	Source   string `json:"source"`
	Language string `json:"language,omitempty"`
	outputs  []nbOutput
	// execCount is a code cell's execution_count when set and not 0
	// (Claude Code: execution_count || undefined).
	execCount json.Number
}

// truncateOutputText cuts an output's text at the shell output limit
// (Claude Code's i1o).
func truncateOutputText(s string) string {
	if len(s) <= notebookOutputTextMax {
		return s
	}
	cut := notebookOutputTextMax
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	n := strings.Count(s[cut:], "\n") + 1
	return fmt.Sprintf("%s\n\n... [%d lines truncated] ...", s[:cut], n)
}

// renderOutput maps one output (Claude Code's Rji).
func renderOutput(v any) nbOutput {
	o, ok := v.(*jsonObject)
	if !ok {
		return nbOutput{unknown: true}
	}
	kind := strField(o, "output_type")
	switch kind {
	case "stream":
		t, _ := o.get("text")
		return nbOutput{outputType: kind, text: truncateOutputText(joinSource(t))}
	case "execute_result", "display_data":
		out := nbOutput{outputType: kind}
		if data, ok := o.vals["data"].(*jsonObject); ok {
			t, _ := data.get("text/plain")
			out.text = truncateOutputText(joinSource(t))
			for _, mt := range []string{"image/png", "image/jpeg"} {
				img, ok := data.vals[mt].(string)
				if !ok {
					continue
				}
				img = strings.Join(strings.Fields(img), "")
				if dec := decodeB64Head(img); imageMediaType(dec) != "" {
					out.imageData, out.imageType = img, imageMediaType(dec)
				}
				break
			}
		}
		return out
	case "error":
		lines := []string{strField(o, "ename") + ": " + strField(o, "evalue")}
		if tb, ok := o.vals["traceback"].([]any); ok {
			for _, l := range tb {
				if s, ok := l.(string); ok {
					lines = append(lines, s)
				}
			}
		}
		return nbOutput{outputType: kind, text: truncateOutputText(strings.Join(lines, "\n"))}
	}
	return nbOutput{outputType: kind, unknown: true}
}

// renderCells maps the cells of a notebook as Claude Code's Read does
// (its L1o): id, type, source, language, and the outputs of code cells
// (replaced by a hint when their text and images pass 10000 characters).
func renderCells(nb any, cells []*jsonObject) []renderedCell {
	lang := notebookLanguage(nb)
	out := make([]renderedCell, 0, len(cells))
	for i, c := range cells {
		src, _ := c.get("source")
		rc := renderedCell{ID: cellID(c, i), Type: strField(c, "cell_type"), Source: joinSource(src)}
		if rc.Type == "code" {
			rc.Language = lang
			if n, ok := c.vals["execution_count"].(json.Number); ok && n.String() != "0" {
				rc.execCount = n
			}
			if outs, ok := c.vals["outputs"].([]any); ok && len(outs) > 0 {
				size := 0
				for _, o := range outs {
					r := renderOutput(o)
					rc.outputs = append(rc.outputs, r)
					size += len(r.text) + len(r.imageData)
				}
				if size > notebookOutputsMax {
					rc.outputs = []nbOutput{{outputType: "stream", text: fmt.Sprintf("Outputs are too large to include. Use Bash with: cat <notebook_path> | jq '.cells[%d].outputs'", i)}}
				}
			}
		}
		out = append(out, rc)
	}
	return out
}

// cellText is a cell's opening and source as Read shows it.
func cellText(c renderedCell) string {
	var meta strings.Builder
	if c.Type != "code" {
		fmt.Fprintf(&meta, "<cell_type>%s</cell_type>", c.Type)
	}
	if c.Type == "code" && c.Language != "python" {
		fmt.Fprintf(&meta, "<language>%s</language>", c.Language)
	}
	return fmt.Sprintf("<cell id=%q>%s%s</cell id=%q>", c.ID, meta.String(), c.Source, c.ID)
}

// decodeB64Head decodes the first bytes of base64 data (enough for the
// magic bytes).
func decodeB64Head(s string) []byte {
	if len(s) > 64 {
		s = s[:64]
	}
	s = s[:len(s)/4*4]
	out := make([]byte, len(s))
	n, _ := base64.StdEncoding.Decode(out, []byte(s))
	return out[:n]
}
