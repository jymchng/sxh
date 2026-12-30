package builtin

import (
	"container/list"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The read state of the file tools, per session, as Claude Code keeps it
// (its readFileState). Claude Code 2.1.341 (live 2026-12-11): Edit and
// Write change a file the session never read (after the permission
// prompt); a file the session read, whole or in part, must not have
// changed on disk since, unless the Edit still applies (then a note
// says so). See docs/cc-parity/edit-grep.md.
//
// Claude Code keeps an LRU cache of at most 5000 files per conversation
// (BD=5000; 25 MiB of content, but it keeps the text of a file only up
// to 4 KiB and a hash beyond, so the entry count is what binds). An
// entry records the read's modification time (floor of mtimeMs), the
// lines read (offset, limit) and whether the read showed only part of
// the file (isPartialView: Read cut the output). A subagent of the
// Agent tool starts with an empty cache (sxh: a child session has its
// own id); a compaction empties it (sxh: ForgetFileReads).

const (
	// fileStateMaxFiles bounds the files remembered per session (Claude
	// Code: 5000, least recently used first out).
	fileStateMaxFiles = 5000
	// fileStateMaxSessions bounds the sessions remembered by the daemon;
	// the least recently used session's reads are forgotten first (its
	// model then reads a file again before changing it).
	fileStateMaxSessions = 1024
)

// fileRead is what the session saw of a file.
type fileRead struct {
	// hash and size are those of the text read (CRLF as LF, without a
	// leading byte-order mark).
	hash [32]byte
	size int
	// mtime is the file's modification time when it was read, in whole
	// milliseconds (Claude Code: Math.floor(mtimeMs)).
	mtime int64
	// offset and limit are the lines read (0: not given).
	offset, limit int
	// partial: the read did not show the whole of what it asked for
	// (Read cut it at max_bytes). Claude Code's isPartialView.
	partial bool
	// unseen: an Edit changed the file while the session had not seen
	// all of it (never read, or read in part). Claude Code 2.1.341
	// (live): the next Edit's result has no "file state is current"
	// note, unless the file changed on disk meanwhile.
	unseen bool
	// shell: the session saw the file through Bash (`cat <file>`).
	// Claude Code 2.1.341 (live): the next Edit's result has the "file
	// state is current" note, whatever changed on disk since, and no
	// staleness check applies.
	shell bool
	// renumbered: a NotebookEdit inserted or deleted a cell of a
	// notebook without cell ids since the last Read, so the positional
	// ids ("cell-N") of the cells after it changed (Claude Code 2.1.347,
	// D347-21).
	renumbered bool
	// noted is the modification time a Bash note last reported the file
	// changed at (changedReadsNote): it is not named again until it
	// changes again.
	noted int64
	// text is the text read when it is at most fileStateKeepBytes
	// (Claude Code keeps the content of an entry up to 4096 bytes and a
	// hash beyond): the changed-files note diffs against it.
	text string
	// fromRead: the entry is a Read (the Read tool, an "@" mention or
	// the changed-files note's own re-read). Claude Code's Read stores
	// an offset, and its changed-files check skips an entry with one:
	// only what Write, Edit or `cat` left is watched (live 2.1.346,
	// capture cc-2.1.346/changed-files).
	fromRead bool
	// via is the path the file tool was given (absolute, links not
	// followed) when a Read, Edit or Write made the entry; "" for an
	// entry made otherwise. Claude Code keeps its read state by the
	// path as given: a file read through a link and edited by its own
	// name, or the other way round, is edited as a file never read
	// (2.1.358, live, parity scenario oddedit step 36).
	via string
	// loaded: the session did not read the file with a tool; its text
	// was loaded into the context (a MEMORY.md index of the automatic
	// memory, Claude Code 2.1.347, D347-20). Write refuses it once it
	// changed on disk (errLoadedChanged); Edit applies to it as to a
	// file never read; the changed-files note does not watch it.
	loaded bool
}

// fileStateKeepBytes is the largest text an entry keeps (Claude Code's
// 4096 bytes, Buffer.byteLength).
const fileStateKeepBytes = 4096

// newFileRead is the entry of text t (normalized) read at mtime.
func newFileRead(t string, mtime int64) fileRead {
	r := fileRead{hash: sha256.Sum256([]byte(t)), size: len(t), mtime: mtime}
	if len(t) <= fileStateKeepBytes {
		r.text = t
	}
	return r
}

// watched reports whether the changed-files check looks at the entry:
// not a Read, and not a partial view.
func (r *fileRead) watched() bool { return !r.fromRead && !r.partial && !r.loaded }

// full reports whether the read showed the whole file (Claude Code KG:
// no offset past the first line, not partial, and no limit or fewer
// lines than the limit).
func (r *fileRead) full() bool {
	return r.offset <= 1 && !r.partial && r.limit == 0 && !r.unseen
}

// sameText reports whether data is the text the session read.
func (r *fileRead) sameText(data []byte) bool {
	t := normText(data)
	return len(t) == r.size && sha256.Sum256([]byte(t)) == r.hash
}

// normText is the text Claude Code compares: without a leading byte-order
// mark, CRLF as LF.
func normText(data []byte) string {
	s := strings.TrimPrefix(string(data), "\ufeff")
	return strings.ReplaceAll(s, "\r\n", "\n")
}

// mtimeMillis is a file's modification time in whole milliseconds.
func mtimeMillis(t time.Time) int64 { return t.UnixMilli() }

// sessionFiles is one session's read state: an LRU of fileRead by
// symlink-free absolute path.
type sessionFiles struct {
	order *list.List // of string (path), most recent at the front
	byKey map[string]*list.Element
	reads map[string]fileRead
}

func newSessionFiles() *sessionFiles {
	return &sessionFiles{order: list.New(), byKey: map[string]*list.Element{}, reads: map[string]fileRead{}}
}

func (s *sessionFiles) get(path string) (fileRead, bool) {
	r, ok := s.reads[path]
	if ok {
		s.order.MoveToFront(s.byKey[path])
	}
	return r, ok
}

func (s *sessionFiles) set(path string, r fileRead) {
	if el, ok := s.byKey[path]; ok {
		s.order.MoveToFront(el)
	} else {
		s.byKey[path] = s.order.PushFront(path)
	}
	s.reads[path] = r
	for s.order.Len() > fileStateMaxFiles {
		last := s.order.Back()
		k := last.Value.(string)
		s.order.Remove(last)
		delete(s.byKey, k)
		delete(s.reads, k)
	}
}

// unset forgets what the session saw of path.
func (s *sessionFiles) unset(path string) {
	if el, ok := s.byKey[path]; ok {
		s.order.Remove(el)
		delete(s.byKey, path)
	}
	delete(s.reads, path)
}

// fileStates holds the read state of every session.
var fileStates = struct {
	mu       sync.Mutex
	order    *list.List // of string (session id), most recent at the front
	bySess   map[string]*list.Element
	sessions map[string]*sessionFiles
}{order: list.New(), bySess: map[string]*list.Element{}, sessions: map[string]*sessionFiles{}}

// withSessionFiles runs fn on the session's read state (created on first
// use) under the lock.
func withSessionFiles(sessionID string, fn func(*sessionFiles)) {
	fileStates.mu.Lock()
	defer fileStates.mu.Unlock()
	s, ok := fileStates.sessions[sessionID]
	if ok {
		fileStates.order.MoveToFront(fileStates.bySess[sessionID])
	} else {
		s = newSessionFiles()
		fileStates.sessions[sessionID] = s
		fileStates.bySess[sessionID] = fileStates.order.PushFront(sessionID)
		for fileStates.order.Len() > fileStateMaxSessions {
			last := fileStates.order.Back()
			id := last.Value.(string)
			fileStates.order.Remove(last)
			delete(fileStates.bySess, id)
			delete(fileStates.sessions, id)
		}
	}
	fn(s)
}

// recordRead remembers that the session saw data of the file at path
// (symlink-free absolute). An empty session id records nothing.
func recordRead(sessionID, path string, data []byte, offset, limit int, partial bool) {
	recordReadAs(sessionID, path, data, offset, limit, partial, false)
}

// recordReadAs is recordRead; fromRead marks a Read (fileRead.fromRead).
func recordReadAs(sessionID, path string, data []byte, offset, limit int, partial, fromRead bool) {
	if sessionID == "" || path == "" {
		return
	}
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return
	}
	r := newFileRead(normText(data), mtimeMillis(st.ModTime()))
	r.offset, r.limit, r.partial, r.fromRead = offset, limit, partial, fromRead
	withSessionFiles(sessionID, func(s *sessionFiles) { s.set(path, r) })
}

// shownFile is the file a Bash command shows, and the range of it
// (offset and limit as Read's; 0, 0: the whole file). Claude Code
// 2.1.354 counts one plain command on one file as a read (live, zview):
// `cat`, `cat -n` and `nl` show it whole; `head`, `tail` and
// `sed -n 'A,Bp'` a range. A pipe, a list, a second file, grep, awk or
// another sed script is not a read; a "; true" at the end is passed
// over.
func shownFile(command, dir string) (path string, offset, limit int) {
	command = strings.TrimSpace(command)
	command = strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(command, "; true"), "|| true"))
	m := shownFileRE.FindStringSubmatch(command)
	if m == nil {
		return "", 0, 0
	}
	name, args, p := m[1], strings.Fields(m[2]), m[3]
	num := func(s string) int { n, _ := strconv.Atoi(s); return n }
	switch name {
	case "cat":
		if len(args) > 1 || len(args) == 1 && args[0] != "-n" {
			return "", 0, 0
		}
	case "nl":
		if len(args) > 0 {
			return "", 0, 0
		}
	case "head", "tail":
		limit = 10
		switch {
		case len(args) == 2 && args[0] == "-n":
			limit = num(args[1])
		case len(args) == 1:
			limit = num(strings.TrimPrefix(strings.TrimPrefix(args[0], "-"), "n"))
		case len(args) != 0:
			return "", 0, 0
		}
		if limit <= 0 {
			return "", 0, 0
		}
		offset = 1
		if name == "tail" {
			offset = 2 // not from the first line; the exact one does not matter
		}
	case "sed":
		r := sedRangeRE.FindStringSubmatch(m[2])
		if r == nil {
			return "", 0, 0
		}
		offset, limit = num(r[1]), 1
		if r[2] != "" {
			limit = num(r[2]) - offset + 1
		}
		if offset < 1 || limit < 1 {
			return "", 0, 0
		}
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(dir, p)
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	return p, offset, limit
}

var (
	shownFileRE = regexp.MustCompile(`^(cat|nl|head|tail|sed)((?: +-[a-zA-Z0-9]+| +[0-9]+| +['"]?[0-9]+(?:,[0-9]+)?p['"]?)*) +([^-\s|&;<>()$\x60'"\\*?\[\]{}~][^\s|&;<>()$\x60'"\\*?\[\]{}~]*)$`)
	sedRangeRE  = regexp.MustCompile(`^ +-n +['"]?([0-9]+)(?:,([0-9]+))?p['"]?$`)
)

// noteShellRead records that the session saw the file a Bash command
// showed (shownFile).
func noteShellRead(sessionID, command, dir string) {
	p, offset, limit := shownFile(command, dir)
	if sessionID == "" || p == "" {
		return
	}
	// A regular file only: reading a pipe again waits for a writer that
	// never comes, and a device such as /dev/zero has no end.
	if st, err := os.Stat(p); err != nil || !st.Mode().IsRegular() {
		return
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return
	}
	if limit > 0 {
		recordReadAs(sessionID, p, data, offset, limit, false, true)
		return
	}
	NoteFileShown(sessionID, p, data, true)
}

// NoteFileShown records that the session saw the whole text (data) of
// the file at path (symlink-free, absolute) without the Read tool: `cat`
// of it, or an instruction file in the context (Claude Code 2.1.354,
// live, zinst and yinstr: a CLAUDE.md of a folder below, and in the
// terminal those of the first message too; under -p those are not
// counted). replace: over an earlier read.
func NoteFileShown(sessionID, path string, data []byte, replace bool) {
	st, err := os.Stat(path)
	if sessionID == "" || err != nil || !st.Mode().IsRegular() {
		return
	}
	r := newFileRead(normText(data), mtimeMillis(st.ModTime()))
	r.shell = true
	withSessionFiles(sessionID, func(s *sessionFiles) {
		if _, ok := s.get(path); ok && !replace {
			return
		}
		s.set(path, r)
	})
}

// recordUnseen remembers that an Edit wrote data to the file at path
// while the session had not seen all of the file.
func recordUnseen(sessionID, path string, data []byte) {
	if sessionID == "" || path == "" {
		return
	}
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return
	}
	r := newFileRead(normText(data), mtimeMillis(st.ModTime()))
	r.unseen = true
	withSessionFiles(sessionID, func(s *sessionFiles) { s.set(path, r) })
}

// FileWasRead reports whether the session holds a read of the file at
// path (symlink-free, absolute).
func FileWasRead(sessionID, path string) bool {
	_, ok := lastRead(sessionID, path)
	return ok
}

// NoteFileWritten records that the session wrote data to the file at
// path (symlink-free, absolute) outside Write and Edit: the daemon
// stamps a memory file after the model wrote it, and the model may edit
// it again without reading it.
func NoteFileWritten(sessionID, path string, data []byte) {
	recordRead(sessionID, path, data, 0, 0, false)
}

// NoteFileLoaded records that the text of the file at path (symlink-free,
// absolute) was loaded into the session's context without a tool (the
// automatic memory's MEMORY.md index): data is the file's text as read
// for it, whole when the context holds all of it. A read through a tool
// is kept: it says more.
func NoteFileLoaded(sessionID, path string, data []byte, whole bool) {
	if sessionID == "" || path == "" {
		return
	}
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return
	}
	r := newFileRead(normText(data), mtimeMillis(st.ModTime()))
	r.loaded, r.partial = true, !whole
	withSessionFiles(sessionID, func(s *sessionFiles) {
		if old, ok := s.get(path); ok && !old.loaded {
			return
		}
		s.set(path, r)
	})
}

// noteVia records the path a file tool was given for the entry of the
// file at real (fileRead.via).
func noteVia(sessionID, real, given string) {
	if sessionID == "" || real == "" {
		return
	}
	withSessionFiles(sessionID, func(s *sessionFiles) {
		if r, ok := s.reads[real]; ok {
			r.via = given
			s.reads[real] = r
		}
	})
}

// lastReadVia is lastRead for a file tool given the path given: an
// entry a file tool made through another path does not count.
func lastReadVia(sessionID, real, given string) (fileRead, bool) {
	r, ok := lastRead(sessionID, real)
	if ok && r.via != "" && r.via != given {
		return fileRead{}, false
	}
	return r, ok
}

// lastRead returns the session's last read of the file at path.
func lastRead(sessionID, path string) (fileRead, bool) {
	var r fileRead
	var ok bool
	withSessionFiles(sessionID, func(s *sessionFiles) { r, ok = s.get(path) })
	return r, ok
}

// ForgetFileReads forgets the files a session has read: after a
// compaction the model must read a file again before Edit or
// Write changes it (Claude Code empties its read state when it
// compacts the conversation).
func ForgetFileReads(sessionID string) {
	fileStates.mu.Lock()
	defer fileStates.mu.Unlock()
	if el, ok := fileStates.bySess[sessionID]; ok {
		fileStates.order.Remove(el)
		delete(fileStates.bySess, sessionID)
		delete(fileStates.sessions, sessionID)
	}
}

// Claude Code's texts for a write the read state refuses (2.1.336,
// word for word; "Read" is its read tool, Read here). errNotRead is left
// to NotebookEdit: Claude Code 2.1.341's Edit and Write change a file
// the session never read (live 2026-12-11).
const (
	errNotRead           = "File has not been read yet. Read it first before writing to it."
	errModifiedSinceRead = "File has been modified since read, either by the user or by a linter. Read it again before attempting to write it."
	// errLoadedChanged refuses a Write of a file loaded into the
	// context (fileRead.loaded) that changed since: Claude Code 2.1.351
	// (live, D347-20) answers it without the <tool_use_error> tags.
	errLoadedChanged = "File content has changed since it was last read. This commonly happens when a linter or formatter run via Bash rewrites the file. Call Read on this file to refresh, then retry the edit."
	// noteStaleRecovered ends an Edit result when the file had
	// changed since it was read but the edit applied cleanly.
	noteStaleRecovered = " (note: the file had been modified on disk since you last read it \u2014 the edit applied cleanly, but the file contains other changes not in your context. Read it before edits that depend on surrounding content.)"
)

// RecentFileReads returns the files the session has read or written,
// the most recently modified first (Claude Code sorts its read state by
// timestamp when it restores files after a compaction).
func RecentFileReads(sessionID string) []string {
	type entry struct {
		path  string
		mtime int64
	}
	var es []entry
	withSessionFiles(sessionID, func(s *sessionFiles) {
		for el := s.order.Front(); el != nil; el = el.Next() {
			p := el.Value.(string)
			es = append(es, entry{p, s.reads[p].mtime})
		}
	})
	sort.SliceStable(es, func(i, j int) bool { return es[i].mtime > es[j].mtime })
	out := make([]string, len(es))
	for i, e := range es {
		out[i] = e.path
	}
	return out
}

// RecentFileUses returns the files the session has read or written, the
// most recently used first (Claude Code 2.1.358 names them so after a
// compaction: live, a file read last comes before one written before
// it, whatever their modification times).
func RecentFileUses(sessionID string) []string {
	var out []string
	withSessionFiles(sessionID, func(s *sessionFiles) {
		for el := s.order.Front(); el != nil; el = el.Next() {
			out = append(out, el.Value.(string))
		}
	})
	return out
}

// RestoreFileRead records that the session saw the whole of data, the
// file at path, again: a file Claude Code attaches after a compaction
// can be edited without a new read.
func RestoreFileRead(sessionID, path string, data []byte) {
	recordReadAs(sessionID, path, data, 0, 0, false, true)
}

// NumberLines is Read's cat -n rendering of content from line 1.
func NumberLines(content string) string { return numberLines(content, 1) }

// FileReadWhole reports whether the session has read the whole file at
// path (symlink-free, absolute) and the file has not changed since:
// Claude Code then attaches an "@" mention of it no more (its
// already_read_file).
func FileReadWhole(sessionID, path string) bool {
	r, ok := lastRead(sessionID, path)
	if !ok || !r.full() {
		return false
	}
	st, err := os.Stat(path)
	return err == nil && mtimeMillis(st.ModTime()) == r.mtime
}

// FormatFileSize is Claude Code's file size text ("73 bytes", "394.5KB").
func FormatFileSize(n int64) string { return humanBytes(n) }

// writeCommandMarkers is Claude Code 2.1.341's WRITE_COMMAND_MARKERS: a
// Bash command that looks like it rewrites files (an in-place edit, a
// formatter or a fixer). After one, the result names the files the
// session read that changed on disk since.
var writeCommandMarkers = regexp.MustCompile(`--write|--fix|--in-place|--auto-correct|\bg?sed\b.*\s-[a-zA-Z]*i|\brun\s+format\b|\brun\s+fix\b|\b(yarn|pnpm)\s+format\b|\blint:file\b|\blint:fix\b|\bblack\b|\bisort\b|\bruff\s+format\b|\bcargo\s+(fmt|fix)\b|\brustfmt\b|\bgo\s+fmt\b|\bterraform\s+fmt\b|\bdprint\s+fmt\b|\bswiftformat\b|\bphpcbf\b`)

// changedReadsNote is the note Claude Code 2.1.341 adds to the result of
// a Bash command matching writeCommandMarkers when files the session read
// changed on disk since (live 2026-12-11):
//
//	[This command modified 2 files you've previously read: sub/q.txt, s1.txt. Call Read before editing.]
//
// The files are listed in the order they were read, relative to dir when
// inside it; a file is named once per change (live: a second rewriting
// command names only the files it changed again). "" when the command does not match or no such file changed.
func changedReadsNote(sessionID, command, dir string) string {
	if sessionID == "" || !writeCommandMarkers.MatchString(command) {
		return ""
	}
	var names []string
	withSessionFiles(sessionID, func(s *sessionFiles) {
		for el := s.order.Back(); el != nil; el = el.Prev() {
			p := el.Value.(string)
			st, err := os.Stat(p)
			if err != nil {
				continue
			}
			r, m := s.reads[p], mtimeMillis(st.ModTime())
			if m <= max(r.mtime, r.noted) {
				continue
			}
			r.noted = m
			s.reads[p] = r
			name := p
			if rel, err := filepath.Rel(dir, p); err == nil && dir != "" && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				name = rel
			}
			names = append(names, name)
		}
	})
	if len(names) == 0 {
		return ""
	}
	files := "files"
	if len(names) == 1 {
		files = "file"
	}
	return fmt.Sprintf("[This command modified %d %s you've previously read: %s. Call Read before editing.]", len(names), files, strings.Join(names, ", "))
}
