package memory

import (
	"errors"
	"fmt"
	"strings"
)

// Command is one invocation of the model-facing memory tool. The command
// set and the result texts follow Anthropic's memory tool
// (view, create, str_replace, insert, delete, rename) so models trained
// on it behave as expected; paths live under /memories/<scope>/.
type Command struct {
	Command    string `json:"command"`
	Path       string `json:"path,omitempty"`
	ViewRange  []int  `json:"view_range,omitempty"`
	FileText   string `json:"file_text,omitempty"`
	OldStr     string `json:"old_str,omitempty"`
	NewStr     string `json:"new_str,omitempty"`
	InsertLine *int   `json:"insert_line,omitempty"`
	InsertText string `json:"insert_text,omitempty"`
	OldPath    string `json:"old_path,omitempty"`
	NewPath    string `json:"new_path,omitempty"`
}

// Change operations.
const (
	OpCreated = "created"
	OpUpdated = "updated"
	OpDeleted = "deleted"
	OpRenamed = "renamed"
)

// Change is one file changed by a command.
type Change struct {
	Scope string `json:"scope"`
	Path  string `json:"path"`
	Op    string `json:"op"`
	// FromScope/FromPath are set for OpRenamed.
	FromScope string `json:"from_scope,omitempty"`
	FromPath  string `json:"from_path,omitempty"`
}

// Exec runs one tool command. A failed command returns an error whose
// text is meant for the model (wrapped store errors keep their identity
// for errors.Is); a successful one returns the result text and the files
// it changed.
func (s *Store) Exec(c Command) (string, []Change, error) {
	switch c.Command {
	case "view":
		out, err := s.view(c)
		return out, nil, err
	case "create":
		return s.create(c)
	case "str_replace":
		return s.strReplace(c)
	case "insert":
		return s.insert(c)
	case "delete":
		return s.remove(c)
	case "rename":
		return s.rename(c)
	case "":
		return "", nil, fmt.Errorf("%w: command is required (view, create, str_replace, insert, delete or rename)", ErrInvalidPath)
	}
	return "", nil, fmt.Errorf("%w: unknown command %q (use view, create, str_replace, insert, delete or rename)", ErrInvalidPath, c.Command)
}

func (s *Store) target(p string) (scope, rel string, err error) {
	if p == "" {
		return "", "", fmt.Errorf("%w: path is required", ErrInvalidPath)
	}
	return ParseVirtual(p)
}

// fileTarget is target for commands that need a file path inside a scope.
func (s *Store) fileTarget(p string) (scope, rel string, err error) {
	scope, rel, err = s.target(p)
	if err != nil {
		return "", "", err
	}
	if scope == "" || rel == "" {
		return "", "", fmt.Errorf("%w: %q is a directory; give a file path such as %s/project/notes.md", ErrInvalidPath, p, VirtualRoot)
	}
	return scope, rel, nil
}

func (s *Store) view(c Command) (string, error) {
	scope, rel, err := s.target(c.Path)
	if err != nil {
		return "", err
	}
	if scope == "" {
		return s.viewDir(VirtualRoot, s.Scopes(), "")
	}
	s.mu.Lock()
	entry, err := s.stat(scope, rel)
	s.mu.Unlock()
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return "", fmt.Errorf("%w: the path %s does not exist. Please provide a valid path.", ErrNotFound, c.Path)
		}
		return "", err
	}
	if entry.Dir {
		return s.viewDir(VirtualPath(scope, rel), []string{scope}, rel)
	}
	content, _, err := s.Read(scope, rel)
	if err != nil {
		return "", err
	}
	lines := splitLines(content)
	start, end := 1, len(lines)
	if len(c.ViewRange) > 0 {
		if len(c.ViewRange) != 2 {
			return "", fmt.Errorf("%w: view_range must be [start_line, end_line]", ErrInvalidPath)
		}
		start, end = c.ViewRange[0], c.ViewRange[1]
		if end == -1 || end > len(lines) {
			end = len(lines)
		}
		if start < 1 || start > end && len(lines) > 0 {
			return "", fmt.Errorf("%w: invalid view_range %v for a file of %d lines", ErrInvalidPath, c.ViewRange, len(lines))
		}
	}
	var b strings.Builder
	b.WriteString("Here's the content of " + VirtualPath(scope, rel) + " with line numbers:\n")
	for i := start; i <= end && i <= len(lines); i++ {
		fmt.Fprintf(&b, "%6d\t%s\n", i, lines[i-1])
	}
	return strings.TrimSuffix(b.String(), "\n"), nil
}

// viewDir lists files up to two levels below a directory.
func (s *Store) viewDir(label string, scopes []string, rel string) (string, error) {
	var b strings.Builder
	b.WriteString("Here're the files and directories up to 2 levels deep in " + label + ", excluding hidden items:\n")
	fmt.Fprintf(&b, "%s\t%s\n", "-", label)
	multi := len(scopes) > 1
	for _, scope := range scopes {
		s.mu.Lock()
		entries, err := s.list(scope, true)
		s.mu.Unlock()
		if err != nil {
			return "", err
		}
		if multi {
			fmt.Fprintf(&b, "%s\t%s\n", "-", VirtualPath(scope, ""))
		}
		maxDepth := 2
		if multi {
			maxDepth = 1 // the scope directory is the first level
		}
		for _, e := range entries {
			sub := e.Path
			if rel != "" {
				if !strings.HasPrefix(e.Path, rel+"/") {
					continue
				}
				sub = strings.TrimPrefix(e.Path, rel+"/")
			}
			if strings.Count(sub, "/")+1 > maxDepth {
				continue
			}
			size := "-"
			if !e.Dir {
				size = humanSize(e.Bytes)
			}
			fmt.Fprintf(&b, "%s\t%s\n", size, VirtualPath(scope, e.Path))
		}
	}
	return strings.TrimSuffix(b.String(), "\n"), nil
}

func humanSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1fM", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1fK", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d", n)
}

// splitLines splits content into lines without the trailing empty line a
// final newline would produce.
func splitLines(content string) []string {
	if content == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(content, "\n"), "\n")
}

func (s *Store) create(c Command) (string, []Change, error) {
	scope, rel, err := s.fileTarget(c.Path)
	if err != nil {
		return "", nil, err
	}
	if _, _, err := s.Write(scope, rel, c.FileText, WriteCreate); err != nil {
		if errors.Is(err, ErrExists) {
			return "", nil, fmt.Errorf("%w: file %s already exists; use str_replace or insert to change it, or delete it first", ErrExists, VirtualPath(scope, rel))
		}
		return "", nil, err
	}
	return "File created successfully at: " + VirtualPath(scope, rel), []Change{{Scope: scope, Path: rel, Op: OpCreated}}, nil
}

// edit reads a file, applies fn and writes the result, under one lock.
func (s *Store) edit(scope, rel string, fn func(content string) (string, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	content, _, err := s.read(scope, rel)
	if err != nil {
		return err
	}
	next, err := fn(content)
	if err != nil {
		return err
	}
	_, _, err = s.write(scope, rel, next, WriteReplace)
	return err
}

func (s *Store) strReplace(c Command) (string, []Change, error) {
	scope, rel, err := s.fileTarget(c.Path)
	if err != nil {
		return "", nil, err
	}
	if c.OldStr == "" {
		return "", nil, fmt.Errorf("%w: old_str is required", ErrInvalidPath)
	}
	vp := VirtualPath(scope, rel)
	err = s.edit(scope, rel, func(content string) (string, error) {
		switch n := strings.Count(content, c.OldStr); {
		case n == 0:
			return "", fmt.Errorf("%w: no replacement was performed, old_str `%s` did not appear verbatim in %s", ErrNotFound, clip(c.OldStr), vp)
		case n > 1:
			var at []string
			for i, line := range splitLines(content) {
				if strings.Contains(line, firstLine(c.OldStr)) {
					at = append(at, fmt.Sprint(i+1))
				}
			}
			return "", fmt.Errorf("%w: no replacement was performed. Multiple occurrences of old_str `%s` in lines: %s. Please ensure it is unique",
				ErrExists, clip(c.OldStr), strings.Join(at, ", "))
		}
		return strings.Replace(content, c.OldStr, c.NewStr, 1), nil
	})
	if err != nil {
		return "", nil, notFoundText(err, c.Path)
	}
	return "The memory file has been edited.", []Change{{Scope: scope, Path: rel, Op: OpUpdated}}, nil
}

func (s *Store) insert(c Command) (string, []Change, error) {
	scope, rel, err := s.fileTarget(c.Path)
	if err != nil {
		return "", nil, err
	}
	if c.InsertLine == nil {
		return "", nil, fmt.Errorf("%w: insert_line is required", ErrInvalidPath)
	}
	at := *c.InsertLine
	err = s.edit(scope, rel, func(content string) (string, error) {
		lines := splitLines(content)
		if at < 0 || at > len(lines) {
			return "", fmt.Errorf("%w: invalid `insert_line` parameter: %d. It should be within the range of lines of the file: [0, %d]", ErrInvalidPath, at, len(lines))
		}
		add := strings.Split(strings.TrimSuffix(c.InsertText, "\n"), "\n")
		out := make([]string, 0, len(lines)+len(add))
		out = append(out, lines[:at]...)
		out = append(out, add...)
		out = append(out, lines[at:]...)
		return strings.Join(out, "\n") + "\n", nil
	})
	if err != nil {
		return "", nil, notFoundText(err, c.Path)
	}
	return "The file " + VirtualPath(scope, rel) + " has been edited.", []Change{{Scope: scope, Path: rel, Op: OpUpdated}}, nil
}

func (s *Store) remove(c Command) (string, []Change, error) {
	scope, rel, err := s.fileTarget(c.Path)
	if err != nil {
		return "", nil, err
	}
	removed, err := s.Delete(scope, rel)
	if err != nil {
		return "", nil, notFoundText(err, c.Path)
	}
	changes := make([]Change, 0, len(removed))
	for _, e := range removed {
		if !e.Dir {
			changes = append(changes, Change{Scope: e.Scope, Path: e.Path, Op: OpDeleted})
		}
	}
	return "Successfully deleted " + VirtualPath(scope, rel), changes, nil
}

func (s *Store) rename(c Command) (string, []Change, error) {
	fromScope, fromRel, err := s.fileTarget(c.OldPath)
	if err != nil {
		return "", nil, err
	}
	toScope, toRel, err := s.fileTarget(c.NewPath)
	if err != nil {
		return "", nil, err
	}
	if _, err := s.Rename(fromScope, fromRel, toScope, toRel); err != nil {
		if errors.Is(err, ErrExists) {
			return "", nil, fmt.Errorf("%w: the destination %s already exists", ErrExists, VirtualPath(toScope, toRel))
		}
		return "", nil, notFoundText(err, c.OldPath)
	}
	return "Successfully renamed " + VirtualPath(fromScope, fromRel) + " to " + VirtualPath(toScope, toRel),
		[]Change{{Scope: toScope, Path: toRel, Op: OpRenamed, FromScope: fromScope, FromPath: fromRel}}, nil
}

// notFoundText rewrites a bare not-found error into the tool's wording.
func notFoundText(err error, p string) error {
	if errors.Is(err, ErrNotFound) && !strings.Contains(err.Error(), "old_str") {
		return fmt.Errorf("%w: the path %s does not exist. Please provide a valid path.", ErrNotFound, p)
	}
	return err
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func clip(s string) string {
	if len(s) > 200 {
		return strings.ToValidUTF8(s[:200], "") + "…"
	}
	return s
}

// ModelError renders an Exec error for the model: "Error: " followed by
// the error text without the package prefix.
func ModelError(err error) string {
	msg := strings.TrimPrefix(err.Error(), "memory: ")
	if msg == "" {
		return "Error"
	}
	return "Error: " + msg
}
