package builtin

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/workspace"
)

// notebookEdit is Claude Code's NotebookEdit (2.1.336): it replaces,
// inserts or deletes one cell of a Jupyter notebook. Like Edit it
// needs a prior Read of the notebook in the session, and refuses a
// notebook that changed on disk since.
type notebookEdit struct {
	ws    *workspace.Workspace
	limit writeLimit
}

// NewNotebookEdit returns the NotebookEdit tool over a workspace.
func NewNotebookEdit(ws *workspace.Workspace) tools.Tool { return &notebookEdit{ws: ws} }

func (t *notebookEdit) Definition() tools.Definition {
	return tools.Definition{
		Name:        "NotebookEdit",
		Description: ClaudeCodeDescription("NotebookEdit"),
		InputSchema: ClaudeCodeSchema("NotebookEdit"),
		Effects:     []tools.Effect{tools.EffectWrite},
		ResourceKey: "notebook_path|path",
	}
}

type notebookArgs struct {
	Path      string  `json:"path"`
	CellID    string  `json:"cell_id"`
	NewSource *string `json:"new_source"`
	CellType  string  `json:"cell_type"`
	EditMode  string  `json:"edit_mode"`
}

func parseNotebookArgs(input json.RawMessage) (notebookArgs, error) {
	var a notebookArgs
	var m map[string]json.RawMessage
	if err := json.Unmarshal(input, &m); err != nil {
		return a, err
	}
	// Claude Code's name of the path.
	if raw, ok := m["notebook_path"]; ok {
		if _, has := m["path"]; !has {
			m["path"] = raw
		}
		delete(m, "notebook_path")
	}
	raw, _ := json.Marshal(m)
	if err := arg(raw, &a); err != nil {
		return a, err
	}
	if a.EditMode == "" {
		a.EditMode = "replace"
	}
	return a, nil
}

// PathScope implements tools.PathScoper.
func (t *notebookEdit) PathScope(_ context.Context, in json.RawMessage) tools.Scope {
	return pathScope(t.ws, in, "notebook_path|path", true)
}

// Validate implements tools.Validator: Claude Code's NotebookEdit checks
// its input, the read state and the notebook before asking for
// permission.
func (t *notebookEdit) Validate(ctx context.Context, input json.RawMessage) string {
	a, err := parseNotebookArgs(input)
	if err != nil || a.Path == "" {
		return ""
	}
	if msg := nulInPath("NotebookEdit", "notebook_path", a.Path); msg != "" {
		return msg
	}
	loc := t.ws.Locate(a.Path)
	if msg := t.limit.refusal(ctx, loc); msg != "" {
		return msg
	}
	_, msg := t.check(ctx, loc, a)
	return msg
}

// loadedNotebook is a notebook checked for an edit.
type loadedNotebook struct {
	raw   []byte
	nb    any
	cells []*jsonObject
	index int
	// positional: the cell was named by its position ("cell-N").
	positional bool
}

// check applies Claude Code's rules in its order: the file must be a
// .ipynb; insert needs cell_type; the session must have read it and it
// must not have changed since; it must exist, be UTF-8 text, parse as a
// notebook, and hold the cell named.
func (t *notebookEdit) check(ctx context.Context, loc workspace.Location, a notebookArgs) (loadedNotebook, string) {
	var ln loadedNotebook
	switch a.EditMode {
	case "replace", "insert", "delete":
	default:
		return ln, fmt.Sprintf("edit_mode must be replace, insert or delete, not %q.", a.EditMode)
	}
	if a.CellType != "" && a.CellType != "code" && a.CellType != "markdown" {
		return ln, fmt.Sprintf("cell_type must be code or markdown, not %q.", a.CellType)
	}
	if a.NewSource == nil {
		return ln, "new_source is required."
	}
	if filepath.Ext(loc.Abs) != ".ipynb" {
		return ln, "File must be a Jupyter notebook (.ipynb file). For editing other file types, use the FileEdit tool."
	}
	if a.EditMode == "insert" && a.CellType == "" {
		return ln, "Cell type is required when using edit_mode=insert."
	}
	if cc, _ := tools.CallFrom(ctx); cc.SessionID != "" {
		r, ok := lastRead(cc.SessionID, loc.Real)
		if !ok {
			return ln, errNotRead
		}
		if st, err := os.Stat(loc.Real); err == nil && mtimeMillis(st.ModTime()) > r.mtime {
			return ln, errModifiedSinceRead
		}
	}
	if _, err := os.Stat(loc.Real); os.IsNotExist(err) {
		return ln, "Notebook file does not exist."
	}
	raw, nb, cells, msg := loadNotebook(loc.Real)
	if msg != "" {
		switch {
		case msg == errNotebookTooLarge || msg == errNotebookShape:
		case strings.HasPrefix(msg, "Notebook file is not valid JSON"):
			msg = "Notebook is not valid JSON."
		}
		return ln, msg
	}
	if kind := notTextKind(raw); kind != "" {
		return ln, notTextRefusal(kind)
	}
	idx, msg := findCell(cells, a.CellID, a.EditMode)
	if msg != "" {
		return ln, msg
	}
	positional := positionalCell(cells, a.CellID)
	if cc, _ := tools.CallFrom(ctx); cc.SessionID != "" && positional {
		if r, ok := lastRead(cc.SessionID, loc.Real); ok && r.renumbered {
			return ln, fmt.Sprintf(errNotebookRenumbered, a.CellID)
		}
	}
	return loadedNotebook{raw: raw, nb: nb, cells: cells, index: idx, positional: positional}, ""
}

// errNotebookRenumbered is Claude Code 2.1.347's refusal of an edit by
// a positional cell id ("cell-N", a notebook without ids) after an
// insert or delete since the notebook was last read (D347-21).
const errNotebookRenumbered = "The notebook was not changed by this call: it has changed since you last read it, so %s may now be another cell. Read the notebook again, then edit it in your next reply with the current cell IDs. To edit several cells in one reply, start with the last one."

// noteRenumbered follows the result of an insert or delete that gave
// the later cells of a notebook without ids new positional ids (Claude
// Code 2.1.347, D347-21).
const noteRenumbered = " (the cells after it have new IDs: read the notebook again before you edit one of them)"

// positionalCell reports a cell id that names a cell by its position
// ("cell-N"), no cell having it as its id.
func positionalCell(cells []*jsonObject, id string) bool {
	if !strings.HasPrefix(id, "cell-") {
		return false
	}
	for _, c := range cells {
		if strField(c, "id") == id {
			return false
		}
	}
	return true
}

// noCellIDs reports a notebook whose cells have no ids.
func noCellIDs(cells []*jsonObject) bool {
	for _, c := range cells {
		if strField(c, "id") != "" {
			return false
		}
	}
	return true
}

// notTextKind is why a file's bytes are not plain UTF-8 text, as
// Read detects it ("" when they are).
func notTextKind(raw []byte) string {
	tf, err := readLines(strings.NewReader(string(raw)), 0, 0, int64(len(raw))+1)
	if err != nil {
		return ""
	}
	return tf.notText
}

// notTextRefusal is Claude Code's refusal to write a file that is not
// plain UTF-8 text.
func notTextRefusal(kind string) string {
	if kind == "utf16le_odd_length" {
		return fmt.Sprintf("File %s. Saving it would drop its last byte, so nothing was written. Fix its length with a shell command, or ask the user, then Read it again.", notTexts[kind])
	}
	// Claude Code 2.1.358's text (live, parity run oddedit2).
	damaged := ""
	if kind == "not_utf8" {
		damaged = "; for damaged UTF-8, a command that works on bytes, such as LC_ALL=C sed"
	}
	return fmt.Sprintf("File %s. These tools write UTF-8 (or UTF-16LE behind its byte-order mark) and never convert a file's encoding on their own, so nothing was written. If the file is text, make the change with a shell command that reads and writes it in its own encoding (iconv, or PowerShell Get-Content/Set-Content -Encoding%s) and keeps its other bytes, or ask the user whether to convert it to UTF-8 or repair it first. To replace the whole file with new UTF-8 text anyway, delete it first, then Write it.", notTexts[kind], damaged)
}

// errCellAttachments is Claude Code's refusal to turn a cell with
// attachments into a code cell.
const errCellAttachments = "The notebook was not changed: this cell has attachments (such as pasted images), and a code cell cannot hold attachments. To add code after this cell, use edit_mode=insert with cell_type=code and the same cell_id. To edit this cell's text, leave out cell_type and keep any `attachment:` links in new_source. Deleting this cell loses the attachments, so do that only if the user agrees."

func hasAttachments(c *jsonObject) bool {
	a, ok := c.vals["attachments"].(*jsonObject)
	return ok && len(a.keys) > 0
}

func (t *notebookEdit) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	a, err := parseNotebookArgs(input)
	if err != nil {
		return tools.Result{}, err
	}
	if a.Path == "" {
		return tools.Result{}, fmt.Errorf("path is required")
	}
	fail := func(msg string) (tools.Result, error) { return tools.Result{Output: msg, IsError: true}, nil }
	loc, err := reach(ctx, t.ws, a.Path)
	if err != nil {
		return fail(err.Error())
	}
	ln, msg := t.check(ctx, loc, a)
	if msg != "" {
		return fail(msg)
	}
	nbObj := ln.nb.(*jsonObject)
	cellsAny := nbObj.vals["cells"].([]any)
	newID := a.CellID
	oldSource, oldType := "", ""
	switch a.EditMode {
	case "delete":
		c := ln.cells[ln.index]
		src, _ := c.get("source")
		oldSource, oldType = joinSource(src), strField(c, "cell_type")
		cellsAny = append(cellsAny[:ln.index], cellsAny[ln.index+1:]...)
	case "insert":
		newID = ""
		if nbformatAtLeast45(nbObj) {
			newID = randomCellID()
		}
		c := newJSONObject()
		c.set("cell_type", a.CellType)
		if newID != "" {
			c.set("id", newID)
		}
		c.set("source", *a.NewSource)
		c.set("metadata", newJSONObject())
		if a.CellType != "markdown" {
			c.set("execution_count", nil)
			c.set("outputs", []any{})
		}
		cellsAny = append(cellsAny[:ln.index], append([]any{c}, cellsAny[ln.index:]...)...)
	default: // replace
		c := ln.cells[ln.index]
		if a.CellType == "code" && strField(c, "cell_type") != "code" && hasAttachments(c) {
			return fail(errCellAttachments)
		}
		src, _ := c.get("source")
		oldSource, oldType = joinSource(src), strField(c, "cell_type")
		c.set("source", *a.NewSource)
		if a.CellType != "" {
			c.set("cell_type", a.CellType)
		}
		switch strField(c, "cell_type") {
		case "code":
			c.set("execution_count", nil)
			c.set("outputs", []any{})
			if !hasAttachments(c) {
				c.del("attachments")
			}
		case "markdown", "raw":
			c.del("execution_count")
			c.del("outputs")
		}
	}
	nbObj.vals["cells"] = cellsAny

	orig := string(ln.raw)
	text := stringifyJSON(nbObj, 1)
	if strings.HasPrefix(orig, "\ufeff") {
		text = "\ufeff" + text
	}
	if strings.HasSuffix(orig, "\n") {
		text += "\n"
	}
	if strings.Count(orig, "\r\n") > strings.Count(orig, "\n")-strings.Count(orig, "\r\n") {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	if len(text) > notebookMaxBytes {
		return fail(fmt.Sprintf("Edit rejected: the updated notebook would exceed the maximum size this tool can read (%s). The file was left unchanged.", humanBytes(notebookMaxBytes)))
	}
	if err := t.ws.WriteFileAt(loc.Real, a.Path, []byte(text)); err != nil {
		return fail(err.Error())
	}
	cc, _ := tools.CallFrom(ctx)
	// Positional ids move when a cell of a notebook without ids is
	// inserted or deleted with cells after it.
	renumbered := false
	switch a.EditMode {
	case "insert":
		renumbered = newID == "" && ln.index < len(cellsAny)-1
	case "delete":
		renumbered = ln.positional && ln.index < len(cellsAny) && noCellIDs(ln.cells)
	}
	prev, _ := lastRead(cc.SessionID, loc.Real)
	recordRead(cc.SessionID, loc.Real, []byte(text), 0, 0, false)
	if renumbered || prev.renumbered {
		withSessionFiles(cc.SessionID, func(s *sessionFiles) {
			if r, ok := s.get(loc.Real); ok {
				r.renumbered = true
				s.set(loc.Real, r)
			}
		})
	}

	var out string
	switch a.EditMode {
	case "insert":
		if newID != "" {
			out = fmt.Sprintf("Inserted cell %s with %s", newID, *a.NewSource)
		} else {
			out = "Inserted a new cell with " + *a.NewSource
		}
	case "delete":
		out = "Deleted cell " + a.CellID
	default:
		out = fmt.Sprintf("Updated cell %s with %s", a.CellID, *a.NewSource)
	}
	if renumbered {
		out += noteRenumbered
	}
	cellType := a.CellType
	if a.EditMode == "delete" {
		cellType = ""
	}
	if cellType == "" {
		cellType = "code"
		if oldType == "markdown" {
			cellType = "markdown"
		}
	}
	nbData := map[string]any{
		"edit_mode": a.EditMode, "cell_id": newID, "cell_type": cellType,
		"language": notebookLanguage(ln.nb), "new_source": *a.NewSource,
	}
	if a.EditMode != "insert" {
		nbData["old_source"] = oldSource
		nbData["old_cell_type"] = oldType
	}
	// The file before and after (Claude Code's tool_use_result has both:
	// 2.1.358, live, parity run oddtools; feature tool_use_result).
	nbData["original_file"], nbData["updated_file"] = orig, text
	return tools.Result{Output: out, Data: map[string]any{"path": a.Path, "notebook": nbData}}, nil
}

// nbformatAtLeast45 reports whether the notebook's format gives cells
// ids (nbformat 4.5 and later).
func nbformatAtLeast45(nb *jsonObject) bool {
	num := func(k string) int {
		v, _ := nb.get(k)
		n, _ := v.(json.Number)
		i, _ := strconv.Atoi(string(n))
		return i
	}
	major, minor := num("nbformat"), num("nbformat_minor")
	return major > 4 || (major == 4 && minor >= 5)
}

// randomCellID is a new cell id: 8 hex digits (Claude Code: the start of
// a random UUID).
func randomCellID() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
