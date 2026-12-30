package builtin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/workspace"
)

// writeFile writes a file atomically.
type writeFile struct {
	ws *workspace.Workspace
	// memoryFile reports a file of the session's memory directories
	// (SetMemoryFiles); nil: none.
	memoryFile func(ctx context.Context, sessionID, path string) bool
	limit      writeLimit
}

func (t *writeFile) Definition() tools.Definition {
	return tools.Definition{
		Name:        "Write",
		Description: ClaudeCodeDescription("Write"),
		InputSchema: ClaudeCodeSchema("Write"),
		Effects:     []tools.Effect{tools.EffectWrite},
		ResourceKey: "file_path|path",
	}
}

type writeArgs struct {
	FilePath string `json:"file_path"`
	Path     string `json:"path"` // sxh 0.1.34's name of file_path
	Content  string `json:"content"`
}

// decodeWrite decodes Write's input (file_path, or the older path).
func decodeWrite(input json.RawMessage) (writeArgs, error) {
	var a writeArgs
	err := arg(input, &a)
	if a.FilePath != "" {
		a.Path = a.FilePath
	}
	a.Content = stripTrailingBlanks(a.Path, a.Content) // textfile.go
	return a, err
}

// InputsEquivalent implements tools.InputComparer (Claude Code's Write:
// the same file and the same content).
func (t *writeFile) InputsEquivalent(_ context.Context, a, b json.RawMessage) bool {
	x, errA := decodeWrite(a)
	y, errB := decodeWrite(b)
	return errA == nil && errB == nil && x.Path == y.Path && x.Content == y.Content
}

// InputsEquivalent implements tools.InputComparer (Claude Code's Edit:
// the same file, and the two edits leave it with the same text).
func (t *editFile) InputsEquivalent(_ context.Context, a, b json.RawMessage) bool {
	x, errA := decodeEdit(a)
	y, errB := decodeEdit(b)
	if errA != nil || errB != nil || x.Path != y.Path {
		return false
	}
	if x.OldString == y.OldString && x.NewString == y.NewString && x.ReplaceAll == y.ReplaceAll {
		return true
	}
	cur, err := os.ReadFile(t.ws.Locate(x.Path).Real)
	if err != nil {
		cur = nil
	}
	apply := func(e editArgs) (string, bool) {
		switch {
		case e.OldString == "":
			return e.NewString, true
		case !strings.Contains(string(cur), e.OldString):
			return "", false
		case e.ReplaceAll:
			return strings.ReplaceAll(string(cur), e.OldString, e.NewString), true
		}
		return strings.Replace(string(cur), e.OldString, e.NewString, 1), true
	}
	ra, okA := apply(x)
	rb, okB := apply(y)
	return okA && okB && ra == rb
}

// Validate implements tools.Validator: Claude Code's Write refuses, before
// asking for permission, to overwrite a file the session has not read or
// that changed since.
func (t *writeFile) Validate(ctx context.Context, input json.RawMessage) string {
	a, err := decodeWrite(input)
	if err != nil || a.Path == "" {
		return "" // Execute reports bad input
	}
	if msg := nulInPath("Write", "file_path", a.Path); msg != "" {
		return msg
	}
	loc := t.ws.Locate(a.Path)
	if msg := t.limit.refusal(ctx, loc); msg != "" {
		return msg
	}
	if msg := t.refusal(ctx, loc, a.Path); msg != errLoadedChanged {
		return msg
	}
	return "" // Execute refuses it, without the tags (as Claude Code)
}

// nulInPath is Claude Code 2.1.358's refusal of a path with a null byte
// (live, 2026-12-30: Read, Write, Edit, NotebookEdit), before anything
// else is looked at; "" for another path.
func nulInPath(tool, param, path string) string {
	if !strings.ContainsRune(path, 0) {
		return ""
	}
	return tool + " " + param + " cannot contain null bytes (\\0). Remove the null byte and try again."
}

// writeLimit says why a session may not write the file at path ("" when
// it may); nil: no session is limited.
type writeLimit func(ctx context.Context, sessionID, path string) string

func (w writeLimit) refusal(ctx context.Context, loc workspace.Location) string {
	cc, _ := tools.CallFrom(ctx)
	if w == nil || cc.SessionID == "" {
		return ""
	}
	return w(ctx, cc.SessionID, loc.Abs)
}

// SetWriteLimit installs on reg's Write, Edit and NotebookEdit the limit
// of a session that works in a worktree of its own: Claude Code 2.1.358
// refuses its writes to the shared checkout and to other worktrees
// before the file is looked at and before permission is asked, in every
// mode (docs/cc-parity/knowledge/03-tools.md).
func SetWriteLimit(reg *tools.Registry, fn func(ctx context.Context, sessionID, path string) string) {
	if reg == nil {
		return
	}
	for _, name := range []string{"Write", "Edit", "NotebookEdit"} {
		t, err := reg.Get(name)
		if err != nil {
			continue
		}
		switch t := t.(type) {
		case *writeFile:
			t.limit = fn
		case *editFile:
			t.limit = fn
		case *notebookEdit:
			t.limit = fn
		}
	}
}

// SetMemoryFiles installs the lookup of a session's memory files on
// reg's Write: Claude Code 2.1.347 (D347-20) refuses to overwrite a
// memory file the session never read, where another file is written
// without a read.
func SetMemoryFiles(reg *tools.Registry, fn func(ctx context.Context, sessionID, path string) bool) {
	if reg == nil {
		return
	}
	if t, err := reg.Get("Write"); err == nil {
		if wf, ok := t.(*writeFile); ok {
			wf.memoryFile = fn
		}
	}
}

// refusal applies Claude Code 2.1.341's Write rules to the file at loc
// (live 2026-12-11): a new file, or one the session never read, needs no
// read; one it read cut at the token cap (a partial view) is refused as
// not read; one it read (whole or a range of lines) must be unchanged since:
// by modification time, or by content when the whole file was read. A
// file an Edit changed unseen is not checked. "" lets the write go on.
func (t *writeFile) refusal(ctx context.Context, loc workspace.Location, shown string) string {
	st, err := os.Stat(loc.Real)
	if err != nil {
		if errors.Is(err, syscall.ENAMETOOLONG) {
			// Live 2.1.358 (parity run oddedit2), in tags.
			msg, _ := nodeFileError(syscall.ENAMETOOLONG, "stat", loc.Abs)
			return "Error calling tool (Write): " + msg
		}
		return ""
	}
	if st.IsDir() {
		return fmt.Sprintf("%s is a directory, not a file. To create a file inside it, include the file name in file_path.", shown)
	}
	cc, _ := tools.CallFrom(ctx)
	if cc.SessionID == "" {
		return ""
	}
	r, ok := lastReadVia(cc.SessionID, loc.Real, loc.Abs)
	if !ok && t.memoryFile != nil && t.memoryFile(ctx, cc.SessionID, loc.Real) {
		// Claude Code 2.1.347: a memory file is not overwritten unread.
		return errNotRead
	}
	if !ok || r.unseen || r.shell {
		return ""
	}
	if r.loaded && !r.partial && mtimeMillis(st.ModTime()) > r.mtime {
		if cur, err := os.ReadFile(loc.Real); err == nil && r.sameText(cur) {
			return ""
		}
		// Lines another session added to MEMORY.md since it was loaded.
		return errLoadedChanged
	}
	if r.partial {
		// A Read cut at the token cap (a partial view): Claude Code
		// 2.1.341 refuses the Write as not read (live 2026-12-11);
		// its Edit goes on.
		return errNotRead
	}
	if mtimeMillis(st.ModTime()) > r.mtime {
		if r.full() {
			if cur, err := os.ReadFile(loc.Real); err == nil && r.sameText(cur) {
				return ""
			}
		}
		return errModifiedSinceRead
	}
	return ""
}

func (t *writeFile) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	a, err := decodeWrite(input)
	if err != nil {
		return tools.Result{}, err
	}
	if a.Path == "" {
		return tools.Result{}, fmt.Errorf("path is required")
	}
	loc, err := reach(ctx, t.ws, a.Path)
	if err == nil {
		if msg := t.refusal(ctx, loc, a.Path); msg != "" {
			err = errors.New(msg)
		}
	}
	existed, wasEmpty := false, false
	var before []byte
	var beforeEnc textFileEnc // how the file before stored its text
	if err == nil {
		_, statErr := os.Stat(loc.Real)
		existed = statErr == nil
		data := []byte(a.Content)
		if existed {
			// Claude Code reads the file it replaces: one it cannot
			// read, or that is not UTF-8 text, is left alone; a
			// byte-order mark and UTF-16LE are kept (textfile.go).
			raw, rerr := os.ReadFile(loc.Real)
			wasEmpty = rerr == nil && len(raw) == 0
			if rerr != nil {
				if msg, ok := nodeFileError(rerr, "open", loc.Abs); ok {
					return tools.Result{Output: msg, IsError: true}, nil
				}
			} else if kind := notTextKind(raw); kind != "" && len(raw) > 0 {
				return tools.Result{Output: notTextRefusal(kind), IsError: true}, nil
			} else {
				text, enc := decodeTextFile(raw)
				beforeEnc = enc
				data = enc.encode(a.Content)
				// The text before: for the notes about rules a settings
				// file gained, and for the diff a client draws of a
				// Write over a file (small files only).
				if filepath.Ext(loc.Real) == ".json" || len(raw) <= maxEditHunkBytes {
					before = []byte(text)
				}
			}
		}
		err = writeFileLikeClaudeCode(t.ws, loc, a.Path, data)
	}
	if err != nil {
		return tools.Result{Output: err.Error(), IsError: true}, nil
	}
	// The written text counts as read (Claude Code records it with the
	// new modification time).
	cc, _ := tools.CallFrom(ctx)
	recordRead(cc.SessionID, loc.Real, []byte(a.Content), 0, 0, false)
	noteVia(cc.SessionID, loc.Real, loc.Abs)
	out := fmt.Sprintf(writeCreated, a.Path)
	if existed && !wasEmpty { // an empty file is "created" (2.1.358, live)
		out = fmt.Sprintf(fileUpdated, a.Path)
	}
	if cc.UserModified {
		// The person changed the text before accepting it (in the
		// editor's diff or the prompt): Claude Code's note, without the
		// "file state is current" one.
		out += writeUserModified
	} else {
		out += noteStateCurrent
	}
	data := map[string]any{"path": a.Path, "size": len(a.Content)}
	// A Write over a file is shown as the edit it amounts to (Claude
	// Code 2.1.358: "Added 2 lines, removed 1 line" and the diff): the
	// file's lines before and after, as one hunk.
	if existed && len(before) > 0 && utf8.Valid(before) && string(before) != a.Content {
		if hunks := editHunks(string(before), string(before), a.Content, false); hunks != nil {
			data["edit"] = editData(a.Path, hunks, 1)
			// Whether the file ended in a newline before (the print
			// stream's originalFile).
			data["file_change"] = map[string]any{"old_newline": bytes.HasSuffix(before, []byte("\n"))}
		}
	}
	if existed && len(before) > 0 {
		// before is the decoded text (no byte-order mark).
		setFileChange(data, beforeEnc, strings.ReplaceAll(string(before), "\r\n", "\n"), a.Content)
	}
	return tools.Result{
		Output: out + permissions.RuleNotes(loc.Real, before, []byte(a.Content)),
		Data:   data,
		Real:   loc.Real,
	}, nil
}

// The results of Write and Edit, as Claude Code 2.1.339 words them
// (parity harness, 2026-12-09).
const (
	writeCreated = "File created successfully at: %s"
	// writeUserModified and editUserModified are Claude Code 2.1.337's
	// notes of a call whose input the approver changed (userModified);
	// the Edit one goes before the sentence's full stop, spaces as
	// there.
	writeUserModified = " The user modified your proposed content before accepting it."
	editUserModified  = ".  The user modified your proposed changes before accepting them. "
	fileUpdated       = "The file %s has been updated successfully."
	fileUpdatedAll    = "The file %s has been updated. All occurrences were successfully replaced."
	// noteStateCurrent ends a successful write: the written text is in
	// the model's context.
	noteStateCurrent = " (file state is current in your context \u2014 no need to Read it back)"
)

// NoteStateCurrent is the note that ends a successful Write: the daemon
// takes it off when it changes the file after the write (a memory file's
// frontmatter stamp), as Claude Code 2.1.351 does (live, D347-20).
const NoteStateCurrent = noteStateCurrent

// editFile performs exact string replacement inside a file.
type editFile struct {
	ws    *workspace.Workspace
	limit writeLimit
}

func (t *editFile) Definition() tools.Definition {
	return tools.Definition{
		Name:        "Edit",
		Description: ClaudeCodeDescription("Edit"),
		InputSchema: ClaudeCodeSchema("Edit"),
		Effects:     []tools.Effect{tools.EffectWrite},
		ResourceKey: "file_path|path",
	}
}

// Claude Code's Edit refusals (2.1.336, word for word).
const (
	errEditNoChange   = "No changes to make: old_string and new_string are exactly the same."
	errEditNotFound   = "String to replace not found in file.\nString: %s"
	errEditRepeated   = "Found %d matches of the string to replace, but replace_all is false. To replace all occurrences, set replace_all to true. To replace only one occurrence, please provide more context to uniquely identify the instance.\nString: %s"
	errEditFileExists = "Cannot create new file - file already exists."
	errEditNotebook   = "File is a Jupyter Notebook. Use the NotebookEdit to edit this file."
)

type editArgs struct {
	FilePath   string `json:"file_path"`
	Path       string `json:"path"` // sxh 0.1.34's name of file_path
	OldString  string `json:"old_string"`
	NewString  string `json:"new_string"`
	ReplaceAll bool   `json:"replace_all"`
}

// decodeEdit decodes Edit's input (file_path, or the older path).
func decodeEdit(input json.RawMessage) (editArgs, error) {
	var a editArgs
	err := arg(input, &a)
	if a.FilePath != "" {
		a.Path = a.FilePath
	}
	a.NewString = stripTrailingBlanks(a.Path, a.NewString) // textfile.go
	return a, err
}

// editPlan is a checked Edit call.
type editPlan struct {
	exists  bool   // the file exists
	content string // its text
	n       int    // occurrences of old_string
	// old and repl are old_string and new_string as the file writes
	// them (curly quotes, \uXXXX escapes: edit_match.go).
	old, repl string
	stale     bool // changed since read, but the edit still applies
	// current: the session holds the whole file as it is on disk (the
	// result says "file state is current").
	current bool
	// unseen: the session has not seen the file (unseenEditNote).
	unseen bool
	// raw is the file's text as stored (content has "\r\n" read as
	// "\n"), enc how it is stored (textfile.go).
	raw string
	enc textFileEnc
}

// Validate implements tools.Validator: Claude Code's Edit checks its input
// and the read state before asking for permission.
func (t *editFile) Validate(ctx context.Context, input json.RawMessage) string {
	a, err := decodeEdit(input)
	if err != nil || a.Path == "" {
		return ""
	}
	if msg := nulInPath("Edit", "file_path", a.Path); msg != "" {
		return msg
	}
	loc := t.ws.Locate(a.Path)
	if msg := t.limit.refusal(ctx, loc); msg != "" {
		return msg
	}
	_, msg := t.plan(ctx, loc, a)
	return msg
}

// plan applies Claude Code's Edit rules, in its order: old_string must
// differ from new_string; a missing file is created by an empty
// old_string only; an empty old_string fills only a blank file; an
// existing file the session read must, when it changed since, take an
// edit that still applies, to a file the session may read without asking
// (Claude Code then adds a note); old_string must be
// found, and be unique unless replace_all. The refusal is "" when the
// edit may go on.
func (t *editFile) plan(ctx context.Context, loc workspace.Location, a editArgs) (editPlan, string) {
	var p editPlan
	if a.OldString == a.NewString {
		return p, errEditNoChange
	}
	st, err := os.Stat(loc.Real)
	if err != nil {
		if !os.IsNotExist(err) {
			return p, err.Error()
		}
		if a.OldString != "" {
			return p, missingFile(t.ws.Root(), loc.Abs)
		}
		return p, ""
	}
	if st.IsDir() {
		// Claude Code 2.1.358 (live): its read of the folder fails.
		return p, "Error calling tool (Edit): EISDIR: illegal operation on a directory, read"
	}
	data, err := t.ws.ReadFileAt(loc.Real, a.Path, 0)
	if err != nil {
		if msg, ok := nodeFileError(err, "open", loc.Abs); ok {
			// Live 2.1.358, a file without read permission.
			return p, "Error calling tool (Edit): " + msg
		}
		return p, err.Error()
	}
	if kind := notTextKind(data); kind != "" && len(data) > 0 {
		// Not UTF-8 text: nothing is written (textfile.go).
		return p, notTextRefusal(kind)
	}
	p.raw, p.enc = decodeTextFile(data)
	p.exists, p.content = true, strings.ReplaceAll(p.raw, "\r\n", "\n")
	if a.OldString == "" {
		if strings.TrimSpace(p.content) != "" {
			return p, errEditFileExists
		}
		// An empty file the session never read is filled as one not
		// seen (Claude Code 2.1.358, live, parity run oddedit step 31:
		// contentNotInModelContext, nearbyLines "").
		if cc, _ := tools.CallFrom(ctx); cc.SessionID != "" {
			if r, ok := lastReadVia(cc.SessionID, loc.Real, loc.Abs); !ok || r.unseen || r.loaded {
				p.unseen = true
			} else {
				p.current = true // written or read before (live, OWN-139)
			}
		}
		return p, ""
	}
	if strings.HasSuffix(loc.Abs, ".ipynb") {
		return p, errEditNotebook
	}
	p.old, p.repl = a.OldString, a.NewString
	if actual := findActualString(p.content, a.OldString); actual != "" && actual != a.OldString {
		p.old, p.repl = actual, adaptNewString(a.OldString, actual, a.NewString)
	}
	if p.repl == "" && !strings.HasSuffix(p.old, "\n") && strings.Contains(p.content, p.old+"\n") {
		// Claude Code: removing text that ends a line removes the line's
		// end with it (live 2.1.358, parity run oddedit2).
		p.old += "\n"
	}
	p.n = strings.Count(p.content, p.old)
	applies := p.n == 1 || (p.n > 1 && a.ReplaceAll)
	// Claude Code 2.1.341 (live 2026-12-11): a file the session never
	// read is edited (after the permission prompt), its result without
	// the "file state is current" note; one it read must be unchanged on
	// disk since, unless the edit still applies (then the result says
	// so). A file an earlier Edit changed unseen takes the note once it
	// changed on disk again.
	if cc, _ := tools.CallFrom(ctx); cc.SessionID != "" {
		if r, ok := lastReadVia(cc.SessionID, loc.Real, loc.Abs); ok {
			bumped := mtimeMillis(st.ModTime()) > r.mtime
			switch {
			case r.shell:
				p.current = true
			case r.loaded:
				p.unseen = true
				// Loaded into the context, not read: edited as a file
				// never read (Claude Code 2.1.351, live, D347-20).
			case r.unseen:
				p.current, p.unseen = bumped, true
			case bumped && !(r.full() && r.sameText(data)):
				if !applies || !loc.Inside {
					return p, errModifiedSinceRead
				}
				p.stale = true
			default:
				p.current = r.full()
			}
		} else {
			p.unseen = true
		}
	} else {
		p.current = true // no read state without a session
	}
	if p.n == 0 {
		return p, fmt.Sprintf(errEditNotFound, a.OldString)
	}
	if !applies {
		return p, fmt.Sprintf(errEditRepeated, p.n, a.OldString)
	}
	return p, ""
}

func (t *editFile) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	a, err := decodeEdit(input)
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
	p, msg := t.plan(ctx, loc, a)
	if msg != "" {
		return fail(msg)
	}
	updated := a.NewString
	if a.OldString != "" {
		updated = strings.Replace(p.content, p.old, p.repl, 1)
		if a.ReplaceAll {
			updated = strings.ReplaceAll(p.content, p.old, p.repl)
		}
	}
	stored := updated
	if p.exists {
		stored = restoreLineEndings(p.raw, p.content, updated)
	}
	if err := writeFileLikeClaudeCode(t.ws, loc, a.Path, p.enc.encode(stored)); err != nil {
		return fail(err.Error())
	}
	cc, _ := tools.CallFrom(ctx)
	out := map[string]any{"path": a.Path}
	ruleNotes := permissions.RuleNotes(loc.Real, []byte(p.content), []byte(updated))
	if !p.exists {
		// Claude Code 2.1.341 (live): an Edit that creates a file says
		// "updated", with the note.
		recordRead(cc.SessionID, loc.Real, []byte(updated), 0, 0, false)
		noteVia(cc.SessionID, loc.Real, loc.Abs)
		setFileChange(out, textFileEnc{}, "", updated)
		if cc.UserModified {
			return tools.Result{Output: strings.TrimSuffix(fmt.Sprintf(fileUpdated, a.Path), ".") + editUserModified + "." + ruleNotes, Data: out, Real: loc.Real}, nil
		}
		return tools.Result{Output: fmt.Sprintf(fileUpdated, a.Path) + noteStateCurrent + ruleNotes, Data: out, Real: loc.Real}, nil
	}
	// An edit that put a "\r\n" into a file with "\n" line ends: Claude
	// Code 2.1.358 no longer counts the file as seen in full afterwards
	// (live, oddedit2 steps 18, 69, 70, 76: this result still has the
	// "file state is current" note, the next Edits have not).
	crInLF := strings.Contains(a.NewString, "\r\n") && !crlfFile(p.raw)
	if (p.current || p.stale) && !crInLF {
		recordRead(cc.SessionID, loc.Real, []byte(updated), 0, 0, false)
	} else {
		// The session has not seen the whole file (never read, or a
		// range of it).
		recordUnseen(cc.SessionID, loc.Real, []byte(updated))
	}
	noteVia(cc.SessionID, loc.Real, loc.Abs)
	if a.OldString != "" {
		if hunks := editHunks(p.content, p.old, p.repl, a.ReplaceAll); hunks != nil {
			out["edit"] = editData(a.Path, hunks, p.n)
		}
	}
	msg = fmt.Sprintf(fileUpdated, a.Path)
	if a.ReplaceAll {
		msg = fmt.Sprintf(fileUpdatedAll, a.Path)
	}
	if cc.UserModified {
		// Claude Code: "…has been updated successfully.  The user
		// modified your proposed changes before accepting them. ."
		msg = strings.TrimSuffix(fmt.Sprintf(fileUpdated, a.Path), ".") + editUserModified + "."
		if a.ReplaceAll {
			msg = "The file " + a.Path + " has been updated" + editUserModified + ". All occurrences were successfully replaced."
		}
	}
	switch {
	case p.stale:
		msg += noteStaleRecovered
	case p.current && cc.UserModified:
	case p.current:
		msg += noteStateCurrent
	case p.unseen && a.OldString != "":
		// The print stream's contentNotInModelContext and nearbyLines.
		change := map[string]any{"unseen": true}
		// The old_string as the model wrote it: one that sxh widened
		// by the line's end ("second line" with an empty new_string)
		// has its lines listed (live, same run).
		if !unseenEditAtEnd(p.content, a.OldString, p.repl) {
			note := unseenEditNote(p.content, p.old, p.repl, a.ReplaceAll)
			msg += note
			change["nearby"] = note
		}
		out["file_change"] = change
	case p.unseen:
		out["file_change"] = map[string]any{"unseen": true, "nearby": ""}
	}
	setFileChange(out, p.enc, p.content, updated)
	return tools.Result{Output: msg + ruleNotes, Data: out, Real: loc.Real}, nil
}

// reach resolves the path of a file tool call for execution. A path
// inside the working directories is always usable; one outside them only
// when the call went through the permission gate, which asked or allowed
// it (Claude Code's file tools reach any path the same way). Without a
// gate the tool keeps to the workspace and reports what Resolve reports.
func reach(ctx context.Context, ws *workspace.Workspace, p string) (workspace.Location, error) {
	loc := ws.Locate(p)
	if loc.Inside || tools.Gated(ctx) {
		return loc, nil
	}
	if _, err := ws.Resolve(p); err != nil {
		return loc, err
	}
	return loc, fmt.Errorf("workspace: path %q is outside the workspace roots", p)
}

// pathScope builds a file tool's scope from the input field key ("" in
// the input means the workspace root); key may list alternatives
// separated by "|" (file_path|path), the first non-empty wins.
func pathScope(ws *workspace.Workspace, input json.RawMessage, key string, write bool) tools.Scope {
	sc := tools.Scope{WorkingDirs: ws.WorkingDirs()}
	var m map[string]json.RawMessage
	if json.Unmarshal(input, &m) != nil {
		return sc
	}
	var given string
	for _, k := range strings.Split(key, "|") {
		if raw, ok := m[k]; ok {
			_ = json.Unmarshal(raw, &given)
			if given != "" {
				break
			}
		}
	}
	loc := ws.Locate(given)
	sc.Path = &tools.PathInfo{Given: given, Abs: loc.Abs, Real: loc.Real, Write: write, Outside: !loc.Inside}
	return sc
}

// PathScope implements tools.PathScoper for the file tools.
func (t *writeFile) PathScope(_ context.Context, in json.RawMessage) tools.Scope {
	return pathScope(t.ws, in, "file_path|path", true)
}

func (t *editFile) PathScope(_ context.Context, in json.RawMessage) tools.Scope {
	return pathScope(t.ws, in, "file_path|path", true)
}

func (t *searchText) PathScope(_ context.Context, in json.RawMessage) tools.Scope {
	return pathScope(t.ws, in, "path", false)
}

// writeFileLikeClaudeCode writes data at loc as the workspace does (a
// new file published over the old one) and, where the folder does not
// let a file be made, in place as Claude Code 2.1.358 does (live,
// parity run oddedit2: a file of a read-only folder is edited; a new
// file there fails with Node's EACCES on the temporary file's name).
func writeFileLikeClaudeCode(ws *workspace.Workspace, loc workspace.Location, shown string, data []byte) error {
	err := ws.WriteFileAt(loc.Real, shown, data)
	if err == nil || !errors.Is(err, syscall.EACCES) {
		return err
	}
	if st, serr := os.Stat(loc.Real); serr == nil && st.Mode().IsRegular() {
		// loc.Real is resolved: a link there now was put there since.
		if f, oerr := os.OpenFile(loc.Real, os.O_WRONLY|os.O_TRUNC|syscall.O_NOFOLLOW, 0); oerr == nil {
			_, werr := f.Write(data)
			if cerr := f.Close(); werr == nil {
				werr = cerr
			}
			return werr
		}
	}
	if msg, ok := nodeFileError(syscall.EACCES, "open", fmt.Sprintf("%s.tmp.%d.%012x", loc.Abs, os.Getpid(), time.Now().UnixNano()&0xffffffffffff)); ok {
		return errors.New(msg)
	}
	return err
}
